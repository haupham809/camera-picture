#!/usr/bin/env bash
#
# Build bản Release cho simulator rồi chụp màn hình THẬT bằng simctl.
#
#   bash mobile/ios/fastlane/capture-simulator.sh
#   XCODE_LOCK_DIR=/tmp/hfoto-xcode.lock bash mobile/ios/fastlane/capture-simulator.sh \
#     --device "iPhone 18 Pro Max" --output /tmp/hfoto-shots
#
# Mặc định chỉ chụp được màn hình đầu (đăng nhập): muốn đi sâu vào trong cần
# điều khiển giao diện (XCUITest/Appium), repo chưa có. Các ảnh App Store nhiều
# màn hình sinh bằng screenshots.mjs từ preview (cùng mã nguồn mobile/src).
# Script này để xác nhận app THẬT build được và chạy trên simulator, và chụp
# màn hình đúng kích thước điểm ảnh của simulator.
#
# Chạy nền app cần máy chủ local (xem docs/store-submission.md):
#   API_ADDR=127.0.0.1:8464 DATABASE_URL=... go run ./backend/cmd/api
#
# Biến môi trường:
#   XCODE_LOCK_DIR  thư mục khoá để không chạy xcodebuild/pod song song (mặc định /tmp/hfoto-xcode.lock)
#   WAIT_SECONDS    chờ sau khi mở app trước khi chụp (mặc định 10)
set -uo pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../../.." && pwd)
IOS_DIR="$ROOT/mobile/ios"

DEVICE="${SIM_DEVICE:-iPhone 18 Pro Max}"
OUT_DIR="$SCRIPT_DIR/screenshots/simulator"
API_BASE="${HFOTO_API_BASE_URL:-http://127.0.0.1:8464}"
APP_PATH=""
SKIP_BUILD=0
LOCK_DIR="${XCODE_LOCK_DIR:-/tmp/hfoto-xcode.lock}"
WAIT_SECONDS="${WAIT_SECONDS:-10}"

usage() {
  cat <<'EOF'
Cách dùng: bash mobile/ios/fastlane/capture-simulator.sh [tuỳ chọn]

  --device <tên>     thiết bị simulator (mặc định "iPhone 18 Pro Max")
  --output <thư mục> nơi ghi ảnh PNG (mặc định mobile/ios/fastlane/screenshots/simulator)
  --api-base <url>   địa chỉ máy chủ build vào app (mặc định http://127.0.0.1:8464)
  --skip-build       không build, dùng app đã có (cần --app hoặc build trước đó)
  --app <đường dẫn>  dùng CameraPicture.app có sẵn
  -h, --help         in hướng dẫn này

Biến môi trường: XCODE_LOCK_DIR (khoá xcodebuild/pod), WAIT_SECONDS (mặc định 10)
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --device) [ $# -ge 2 ] || { echo "Thiếu giá trị cho --device" >&2; exit 2; }; DEVICE="$2"; shift 2 ;;
    --output) [ $# -ge 2 ] || { echo "Thiếu giá trị cho --output" >&2; exit 2; }; OUT_DIR="$2"; shift 2 ;;
    --api-base) [ $# -ge 2 ] || { echo "Thiếu giá trị cho --api-base" >&2; exit 2; }; API_BASE="$2"; shift 2 ;;
    --app) [ $# -ge 2 ] || { echo "Thiếu giá trị cho --app" >&2; exit 2; }; APP_PATH="$2"; SKIP_BUILD=1; shift 2 ;;
    --skip-build) SKIP_BUILD=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Tham số không hợp lệ: $1" >&2; usage >&2; exit 2 ;;
  esac
done

case "$API_BASE" in
  http://?*|https://?*) ;;
  *) echo "Lỗi: --api-base phải bắt đầu bằng http:// hoặc https://, đang là: $API_BASE" >&2; exit 2 ;;
esac

command -v xcrun >/dev/null || { echo "Lỗi: không thấy xcrun — cài Xcode đầy đủ." >&2; exit 2; }
xcrun --find simctl >/dev/null 2>&1 || { echo "Lỗi: không thấy simctl (đi kèm Xcode)." >&2; exit 2; }

UDID=$(xcrun simctl list devices available | awk -v name="$DEVICE" '
  BEGIN { prefix = "    " name " (" }
  index($0, prefix) == 1 { s = substr($0, length(prefix) + 1); sub(/\).*$/, "", s); print s; exit }
')
if [ -z "$UDID" ]; then
  echo "Lỗi: không tìm thấy simulator '$DEVICE' đang khả dụng." >&2
  echo "Thiết bị có sẵn:" >&2
  xcrun simctl list devices available | sed -n 's/^    \(.*\) ([0-9A-F-]*) (\(Booted\|Shutdown\))$/  - \1/p' >&2
  exit 2
fi

WE_BOOTED=0
LOCK_HELD=0
APP_LAUNCHED=0
cleanup() {
  if [ "$APP_LAUNCHED" = 1 ]; then
    xcrun simctl terminate "$UDID" com.hfoto.app >/dev/null 2>&1 || true
  fi
  if [ "$WE_BOOTED" = 1 ]; then
    xcrun simctl shutdown "$UDID" >/dev/null 2>&1 || true
  fi
  if [ "$LOCK_HELD" = 1 ]; then
    rmdir "$LOCK_DIR" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT INT TERM

if [ "$SKIP_BUILD" = 0 ]; then
  command -v xcodebuild >/dev/null || { echo "Lỗi: không thấy xcodebuild — cài Xcode đầy đủ." >&2; exit 2; }
  [ -d "$IOS_DIR/CameraPicture.xcworkspace" ] || { echo "Lỗi: thiếu $IOS_DIR/CameraPicture.xcworkspace" >&2; exit 2; }

  # Metro không resolve được node_modules nằm ngoài cây dự án qua symlink; bản
  # Release cần bundle JS nên sẽ hỏng. Nói rõ thay vì để lỗi khó hiểu.
  if [ -L "$ROOT/mobile/node_modules" ]; then
    echo "Lỗi: mobile/node_modules là symlink ($(readlink "$ROOT/mobile/node_modules"))." >&2
    echo "Bản Release cho simulator cần bundle JS bằng Metro và Metro không thấy node_modules qua symlink." >&2
    echo "Chạy 'cd mobile && npm ci' (thư mục thật) hoặc dùng --skip-build với app đã build." >&2
    exit 2
  fi

  echo "Chờ khoá xcodebuild: $LOCK_DIR"
  until mkdir "$LOCK_DIR" 2>/dev/null; do sleep 10; done
  LOCK_HELD=1
  export LANG="${LANG:-en_US.UTF-8}"
  export LC_ALL="${LC_ALL:-$LANG}"

  if [ ! -f "$IOS_DIR/Pods/Pods.xcodeproj/project.pbxproj" ]; then
    command -v pod >/dev/null || { echo "Lỗi: chưa có Pods và không thấy lệnh pod (CocoaPods)." >&2; exit 2; }
    echo "Cài CocoaPods (pod install) ..."
    if ! (cd "$IOS_DIR" && pod install) > "$IOS_DIR/build-pod-install.log" 2>&1; then
      echo "Lỗi: pod install thất bại — xem $IOS_DIR/build-pod-install.log" >&2
      exit 1
    fi
  fi

  echo "Build Release cho simulator '$DEVICE' (HFOTO_API_BASE_URL=$API_BASE) ..."
  mkdir -p "$IOS_DIR/build"
  if ! xcodebuild -workspace "$IOS_DIR/CameraPicture.xcworkspace" -scheme CameraPicture \
      -configuration Release -sdk iphonesimulator -destination "platform=iOS Simulator,name=$DEVICE" \
      -derivedDataPath "$IOS_DIR/build/DerivedData" \
      "HFOTO_API_BASE_URL=$API_BASE" \
      build > "$IOS_DIR/build/simulator-build.log" 2>&1; then
    echo "Lỗi: xcodebuild thất bại — xem $IOS_DIR/build/simulator-build.log" >&2
    grep -E "error:|BUILD FAILED" "$IOS_DIR/build/simulator-build.log" | tail -20 >&2
    exit 1
  fi
  APP_PATH="$IOS_DIR/build/DerivedData/Build/Products/Release-iphonesimulator/CameraPicture.app"
  rmdir "$LOCK_DIR" >/dev/null 2>&1 || true
  LOCK_HELD=0
  echo "Build xong."
fi

[ -n "$APP_PATH" ] || APP_PATH="$IOS_DIR/build/DerivedData/Build/Products/Release-iphonesimulator/CameraPicture.app"
if [ ! -d "$APP_PATH" ]; then
  echo "Lỗi: không thấy app tại $APP_PATH. Chạy không có --skip-build để build trước." >&2
  exit 2
fi

if ! xcrun simctl list devices booted | grep -q "$UDID"; then
  echo "Bật simulator '$DEVICE' ..."
  xcrun simctl boot "$UDID" || { echo "Lỗi: không bật được simulator $UDID" >&2; exit 1; }
  WE_BOOTED=1
fi
xcrun simctl bootstatus "$UDID" -b >/dev/null || { echo "Lỗi: simulator không sẵn sàng." >&2; exit 1; }

xcrun simctl install "$UDID" "$APP_PATH" || { echo "Lỗi: không cài được app lên simulator." >&2; exit 1; }
xcrun simctl launch "$UDID" com.hfoto.app >/dev/null || { echo "Lỗi: không mở được com.hfoto.app." >&2; exit 1; }
APP_LAUNCHED=1
echo "Đã mở app, chờ ${WAIT_SECONDS}s ..."
sleep "$WAIT_SECONDS"

mkdir -p "$OUT_DIR"
SLUG=$(printf '%s' "$DEVICE" | tr '[:upper:]' '[:lower:]' | tr ' ' '-')
SHOT="$OUT_DIR/$SLUG-signin.png"
if ! xcrun simctl io "$UDID" screenshot "$SHOT" >/dev/null 2>&1; then
  echo "Lỗi: simctl io screenshot thất bại." >&2
  exit 1
fi
xcrun simctl terminate "$UDID" com.hfoto.app >/dev/null 2>&1 || true
APP_LAUNCHED=0

if command -v sips >/dev/null; then
  W=$(sips -g pixelWidth "$SHOT" 2>/dev/null | awk '/pixelWidth/{print $2}')
  H=$(sips -g pixelHeight "$SHOT" 2>/dev/null | awk '/pixelHeight/{print $2}')
  echo "Đã lưu: $SHOT (${W}×${H})"
  if [ "$W" != "1320" ] || [ "$H" != "2868" ]; then
    echo "Lưu ý: App Store 6.9-inch cần 1320×2868 hoặc 1290×2796; bổ sung kích thước tương ứng nếu dùng ảnh này để nộp."
  fi
else
  echo "Đã lưu: $SHOT"
fi
echo "Lưu ý: app thật chỉ tự mở tới màn hình đăng nhập; ảnh nhiều màn hình sinh bằng screenshots.mjs."
