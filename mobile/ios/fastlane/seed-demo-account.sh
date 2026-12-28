#!/usr/bin/env bash
#
# Tạo tài khoản thử và vài buổi chụp mẫu trên máy chủ LOCAL để chạy app/preview.
# Tài khoản lấy từ store-metadata.json (mục review.demoAccount.localDev) — chỉ
# là dữ liệu tổng hợp cho máy dev, KHÔNG phải tài khoản duyệt App Store.
#
#   API_BASE=http://127.0.0.1:8464 bash mobile/ios/fastlane/seed-demo-account.sh
#
# Cố ý từ chối địa chỉ không phải loopback: tránh vô tình đẩy mật khẩu demo lên
# máy chủ thật hoặc gửi dữ liệu ra ngoài.
set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
META="$SCRIPT_DIR/store-metadata.json"
API_BASE="${API_BASE:-http://127.0.0.1:8464}"
API_BASE="${API_BASE%/}"

case "$API_BASE" in
  http://127.0.0.1|http://127.0.0.1:*|http://localhost|http://localhost:*) ;;
  *)
    echo "Lỗi: seed-demo-account.sh chỉ chạy với máy chủ local (127.0.0.1/localhost). API_BASE=$API_BASE" >&2
    exit 2
    ;;
esac

command -v curl >/dev/null || { echo "Lỗi: thiếu curl" >&2; exit 2; }
command -v node >/dev/null || { echo "Lỗi: thiếu node" >&2; exit 2; }

CREDS=$(node -e '
  const m = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"));
  const l = m.review.demoAccount.localDev;
  process.stdout.write(l.email + "\n" + l.password + "\n");
' "$META")
EMAIL=$(printf '%s\n' "$CREDS" | sed -n '1p')
PASSWORD=$(printf '%s\n' "$CREDS" | sed -n '2p')
[ -n "$EMAIL" ] && [ -n "$PASSWORD" ] || { echo "Lỗi: metadata thiếu localDev email/password" >&2; exit 2; }

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
BODY="$TMP/body.json"

json_field() {
  node -e 'try{const j=JSON.parse(require("fs").readFileSync(process.argv[1],"utf8"));const v=j[process.argv[2]];process.stdout.write(typeof v==="string"?v:"")}catch{}' "$BODY" "$1"
}

auth_payload=$(node -e '
  const email = process.argv[1], password = process.argv[2], withName = process.argv[3] === "1";
  const body = { email, password };
  if (withName) body.name = "App Review Demo";
  process.stdout.write(JSON.stringify(body));
' "$EMAIL" "$PASSWORD" 1)

status=$(curl -sS -m 15 -o "$BODY" -w '%{http_code}' \
  -H 'Content-Type: application/json' -d "$auth_payload" "$API_BASE/v1/auth/signup" || echo 000)
TOKEN=$(json_field token)
if [ "$status" = "201" ] && [ -n "$TOKEN" ]; then
  echo "Đã tạo tài khoản demo local: $EMAIL"
else
  # Đã tồn tại (lần chạy trước) thì đăng nhập.
  signin_payload=$(node -e '
    process.stdout.write(JSON.stringify({ email: process.argv[1], password: process.argv[2] }));
  ' "$EMAIL" "$PASSWORD")
  status=$(curl -sS -m 15 -o "$BODY" -w '%{http_code}' \
    -H 'Content-Type: application/json' -d "$signin_payload" "$API_BASE/v1/auth/signin" || echo 000)
  TOKEN=$(json_field token)
  if [ "$status" != "200" ] || [ -z "$TOKEN" ]; then
    echo "Lỗi: không tạo/đăng nhập được tài khoản demo local (HTTP $status)." >&2
    echo "Kiểm tra máy chủ có nghe $API_BASE và DATABASE_URL đúng chưa." >&2
    node -e 'try{const j=JSON.parse(require("fs").readFileSync(process.argv[1],"utf8"));process.stderr.write((j.code||"")+" "+(j.message||"")+"\n")}catch{}' "$BODY" >&2
    exit 1
  fi
  echo "Đã đăng nhập tài khoản demo local: $EMAIL"
fi

# Có buổi chụp rồi thì thôi, để chạy lại không nhân bản dữ liệu.
status=$(curl -sS -m 15 -o "$BODY" -w '%{http_code}' -H "Authorization: Bearer $TOKEN" "$API_BASE/v1/sessions" || echo 000)
if [ "$status" != "200" ]; then
  echo "Lỗi: không đọc được danh sách buổi chụp (HTTP $status)." >&2
  exit 1
fi
COUNT=$(node -e '
  try {
    const j = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"));
    const list = j.sessions ?? j.Sessions ?? [];
    process.stdout.write(String(list.length));
  } catch { process.stdout.write("0"); }
' "$BODY")

if [ "$COUNT" -gt 0 ]; then
  echo "Tài khoản đã có $COUNT buổi chụp, giữ nguyên."
else
  for name in "Minh & Lan — Tiệc cưới" "Ảnh cưới ngoại cảnh — Đà Lạt" "Studio — Áo dài"; do
    payload=$(node -e 'process.stdout.write(JSON.stringify({ name: process.argv[1] }))' "$name")
    status=$(curl -sS -m 15 -o "$BODY" -w '%{http_code}' \
      -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
      -d "$payload" "$API_BASE/v1/sessions" || echo 000)
    if [ "$status" != "201" ] && [ "$status" != "200" ]; then
      echo "Lỗi: không tạo được buổi chụp '$name' (HTTP $status)." >&2
      exit 1
    fi
  done
  echo "Đã tạo 3 buổi chụp mẫu."
fi

echo "Xong. Đăng nhập trên app local bằng $EMAIL (mật khẩu trong store-metadata.json mục localDev)."
