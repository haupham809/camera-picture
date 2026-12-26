#!/bin/sh
#
# Chặn bản Release trỏ nhầm máy chủ. Xcode gọi file này ở đầu mỗi lần build target app.
#
# Mọi cấu hình không phải Debug đều tính là phát hành. Release cho máy thật PHẢI có địa chỉ https công khai: thiếu thì app gọi 127.0.0.1 của
# chính chiếc iPhone, người dùng chỉ thấy "không kết nối được máy chủ", và App Review từ
# chối. Simulator được miễn, vì chủ dự án chạy Release ở đó với server trên máy Mac.
#
# preview/release-test.ts chạy file này.

url="${HFOTO_API_BASE_URL:-}"

fail() {
  # "error:" ở đầu dòng để Xcode hiện nó thành lỗi build chứ không chìm trong log.
  echo "error: $1 Ví dụ: xcodebuild … HFOTO_API_BASE_URL=https://api.ten-mien-cua-ban.vn (xem docs/release.md)" >&2
  exit 1
}

if [ "${CONFIGURATION:-}" != Debug ] && [ "${PLATFORM_NAME:-}" != iphonesimulator ]; then
  [ -n "$url" ] || fail "Bản Release cho máy thật thiếu HFOTO_API_BASE_URL."
  case "$url" in
    *[[:space:]\"\\\?\#@]*) fail "HFOTO_API_BASE_URL có ký tự không hợp lệ: $url." ;;
    https://?*) ;;
    *) fail "HFOTO_API_BASE_URL phải bắt đầu bằng https://, đang là: $url." ;;
  esac
  host="${url#https://}"
  host="${host%%/*}"
  host="${host%%:*}"
  case "$host" in
    localhost | *.local | *.localhost | 127.* | 10.* | 192.168.* | 172.1[6-9].* | 172.2[0-9].* | 172.3[01].* | 0.0.0.0 | "" | \[*)
      fail "HFOTO_API_BASE_URL trỏ về mạng nội bộ, khách không tới được: $url." ;;
    *.*) ;;
    *) fail "HFOTO_API_BASE_URL thiếu tên miền đầy đủ: $url." ;;
  esac
  exit 0
fi

case "$url" in
  http://?* | https://?*) ;;
  *) fail "HFOTO_API_BASE_URL phải bắt đầu bằng http:// hoặc https://, đang là: '$url'." ;;
esac

if [ "${PLATFORM_NAME:-}" = iphoneos ]; then
  case "$url" in
    *://127.0.0.1* | *://localhost*)
      echo "warning: 127.0.0.1 trên iPhone là chính chiếc iPhone. Đặt HFOTO_API_BASE_URL=http://<IP máy Mac trong Wi-Fi>:8420" ;;
  esac
fi
exit 0
