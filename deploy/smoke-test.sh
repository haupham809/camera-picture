#!/bin/sh
# Dựng cả bộ production từ con số 0, đi một vòng như người dùng thật, rồi sao lưu, XOÁ SẠCH
# và khôi phục. CI chạy script này; chạy tay trên máy phát triển cũng được.
#
# Tự tạo và tự xoá deploy/.env cùng mọi volume, nên từ chối chạy khi đã có .env.
set -eu
cd "$(dirname "$0")"
if [ -e .env ]; then
	echo "deploy/.env đã có. Script này xoá sạch dữ liệu, không chạy trên máy đang dùng." >&2
	exit 1
fi

export COMPOSE_PROJECT_NAME="${SMOKE_PROJECT:-hfoto-smoke}"
port=${SMOKE_HTTPS_PORT:-18443}
api=https://api.localhost:$port
tmp=$(mktemp -d)
say() { printf '\n== %s\n' "$*"; }
die() { echo "HỎNG: $*" >&2; exit 1; }

finish() {
	rc=$?
	if [ "$rc" != 0 ]; then docker compose logs --tail 40 api caddy || true; fi
	# Kho restic do root trong container ghi, người dùng thường không xoá được.
	docker compose --progress quiet run --rm -T --entrypoint sh restic -c 'rm -rf /repo/*' || true
	docker compose --profile tools down -v --remove-orphans >/dev/null 2>&1 || true
	docker image rm "hfoto-api:$version" >/dev/null 2>&1 || true
	rm -rf "$tmp" .env
	exit "$rc"
}

./init-env.sh api.localhost files.localhost ops@example.com
version=smoke-$$
trap finish EXIT
trap 'exit 130' INT TERM
mkdir "$tmp/backups"
cat >> .env <<ENV
HFOTO_VERSION=$version
HTTP_PORT=${SMOKE_HTTP_PORT:-18080}
HTTPS_PORT=$port
METRICS_PORT=${SMOKE_METRICS_PORT:-19120}
CADDY_GLOBAL=local_certs
PUBLIC_BASE_URL=$api
MINIO_PUBLIC_URL=https://files.localhost:$port
BACKUP_DIR=$tmp/backups
ENV

up() {
	docker compose up -d --wait
	docker compose cp caddy:/data/caddy/pki/authorities/local/root.crt "$tmp/ca.crt" 2>/dev/null
}
req() { curl -sS --fail-with-body --cacert "$tmp/ca.crt" "$@"; }
# post <đường dẫn> <json>: gọi API bằng token đang có.
post() { req -X POST -H "Authorization: Bearer ${token:-}" -H 'Content-Type: application/json' -d "$2" "$api$1"; }
field() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p" | sed 's/\\u0026/\&/g'; }
sha() { openssl dgst -sha256 "$1" | sed 's/.* //'; }

say "Dựng từ con số 0"
docker compose build -q
up

say "Từ chối khởi động khi cấu hình không an toàn"
for bad in STORAGE_SECRET_KEY= DATABASE_URL= MINIO_SECRET_KEY=devsecret123 PUBLIC_BASE_URL=http://api.example.com APP_ENV=prod; do
	if docker compose --progress quiet run --rm -T --no-deps -e "$bad" api > "$tmp/refuse" 2>&1; then
		die "server vẫn chạy với $bad"
	fi
	grep -q "từ chối khởi động" "$tmp/refuse" || { cat "$tmp/refuse"; die "$bad: dừng vì lý do khác"; }
done

say "Đăng ký, tải ảnh lên và tải về qua tên miền kho file"
[ "$(req "$api/readyz")" = ready ] || die "/readyz"
email=smoke@example.com password=mat-khau-chay-thu
token=$(post /v1/auth/signup "{\"email\":\"$email\",\"password\":\"$password\"}" | field token)
[ -n "$token" ] || die "đăng ký không trả token"
post /v1/storage/select '{"provider":"managed"}' >/dev/null
sid=$(post /v1/sessions '{"name":"Chạy thử","startedAt":"2026-01-01T00:00:00Z"}' | field ID)
[ -n "$sid" ] || die "không tạo được buổi chụp"
image=$(post "/v1/sessions/$sid/images/batch" '{"images":[{"clientId":"c1","filename":"A.JPG","format":"jpeg","byteSize":1,"capturedAt":"2026-01-01T00:00:00Z","isRaw":false}]}' | field c1)
[ -n "$image" ] || die "không đẩy được metadata"
openssl rand 300000 > "$tmp/photo"
ticket=$(post "/v1/images/$image/assets/upload-url" '{"tier":"original","byteSize":300000}')
req -X PUT -H 'Content-Type: image/jpeg' --data-binary "@$tmp/photo" "$(echo "$ticket" | field url)"
post "/v1/images/$image/assets/confirm" "{\"tier\":\"original\",\"storageKey\":\"$(echo "$ticket" | field storageKey)\",\"byteSize\":300000}" >/dev/null

# Tải ảnh về bằng URL mà điện thoại sẽ nhận, so mã băm và Content-Type.
check_photo() {
	url=$(req -H "Authorization: Bearer $token" "$api/v1/images/$image/assets/original/download-url" | field url)
	type=$(req -o "$tmp/got" -w '%{content_type}' "$url")
	[ "$(sha "$tmp/got")" = "$(sha "$tmp/photo")" ] || die "ảnh tải về khác ảnh đã tải lên"
	[ "$type" = image/jpeg ] || die "Content-Type của ảnh thành $type"
}
check_photo
code=$(curl -s -o /dev/null -w '%{http_code}' --cacert "$tmp/ca.crt" "https://files.localhost:$port/minio/health/live")
[ "$code" = 404 ] || die "API quản trị MinIO lộ ra ngoài ($code)"

say "Số đo và log không chứa token"
curl -sS "http://127.0.0.1:${SMOKE_METRICS_PORT:-19120}/metrics" > "$tmp/metrics"
grep -q '^hfoto_queue_scrape_ok 1$' "$tmp/metrics" || die "không đọc được số đo"
curl -s -o /dev/null --cacert "$tmp/ca.crt" "$api/g/token-bi-mat-cua-khach"
docker compose logs > "$tmp/logs" 2>&1
grep -q '"route":"/g/{token}"' "$tmp/logs" || die "thiếu log request"
if grep -qE "token-bi-mat-cua-khach|$email|$token|X-Amz-Signature" "$tmp/logs" "$tmp/metrics"; then
	die "log hoặc số đo chứa bí mật"
fi

say "Sao lưu, xoá sạch, khôi phục"
./backup.sh
if ./restore.sh >/dev/null 2>&1; then die "restore.sh ghi đè database đang có dữ liệu"; fi
docker compose --profile tools down -v
./restore.sh
up
token=$(post /v1/auth/signin "{\"email\":\"$email\",\"password\":\"$password\"}" | field token)
[ -n "$token" ] || die "không đăng nhập được sau khi khôi phục"
check_photo

say "Đạt"
