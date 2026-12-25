#!/bin/sh
# Khôi phục bản sao lưu vào database TRỐNG, rồi tự kiểm: số dòng từng bảng và mã băm từng
# file phải khớp bản sao lưu.
# Dùng: ./restore.sh [mã snapshot]     (mặc định: latest)
set -eu
cd "$(dirname "$0")"
snapshot=${1:-latest}

run() { docker compose --progress quiet run --rm -T --quiet-pull "$@"; }
conf() { sed -n "s/^$1=//p" .env | tail -1; }
bucket=$(conf MINIO_BUCKET)
bucket=${bucket:-hfoto}

echo "1/5 Dừng API, bật Postgres và MinIO"
docker compose stop api
docker compose up -d --wait postgres minio

tables=$(run pgtools "psql -qXAtc \"SELECT count(*) FROM pg_tables WHERE schemaname = 'public'\"")
if [ "$tables" != 0 ]; then
	echo "Database đang có $tables bảng. Script này không bao giờ ghi đè." >&2
	echo "Xem \"Khôi phục lên máy đang có dữ liệu\" trong docs/van-hanh.md." >&2
	exit 1
fi

echo "2/5 Lấy bản sao lưu $snapshot"
run restic restore "$snapshot:/staging" --host hfoto --tag hfoto --target /staging --delete

if ! run pgtools '[ "$(printf %s "$STORAGE_SECRET_KEY" | sha256sum | cut -c1-16)" = "$(cat /staging/key-fingerprint)" ]'; then
	echo "STORAGE_SECRET_KEY trong .env KHÁC khoá lúc sao lưu." >&2
	echo "Liên kết Drive và xác thực hai lớp sẽ không giải mã được. Hãy tìm lại khoá cũ." >&2
	if [ "${ALLOW_KEY_MISMATCH:-}" != 1 ]; then
		echo "Chấp nhận mất: ALLOW_KEY_MISMATCH=1 $0 $snapshot" >&2
		exit 1
	fi
fi

echo "3/5 Postgres"
run pgtools 'pg_restore --exit-on-error --single-transaction --no-owner --dbname="$PGDATABASE" /staging/db.dump'

echo "4/5 Kho file"
run rclone mkdir "kho:$bucket"
run rclone copy /staging/objects "kho:$bucket" --metadata

echo "5/5 Kiểm tra"
run pgtools '
	psql -qX -v ON_ERROR_STOP=1 -f /sql/counts.sql > /tmp/counts.txt
	diff /staging/counts.txt /tmp/counts.txt
	echo "Số dòng khớp ở $(wc -l < /tmp/counts.txt) bảng."
	rm -f /staging/db.dump
'
run rclone check /staging/objects "kho:$bucket" --one-way

echo "Khôi phục xong và đã khớp. Bật lại: docker compose up -d --wait"
