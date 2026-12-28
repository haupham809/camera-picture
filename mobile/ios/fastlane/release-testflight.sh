#!/usr/bin/env bash
#
# Archive, export IPA và (khi được yêu cầu) đẩy TestFlight bằng công cụ Apple.
#
#   bash mobile/ios/fastlane/release-testflight.sh --dry-run   # kiểm tra điều kiện, in lệnh
#   bash mobile/ios/fastlane/release-testflight.sh             # archive + export IPA, KHÔNG upload
#   bash mobile/ios/fastlane/release-testflight.sh --upload    # thêm bước đẩy TestFlight
#
# Mặc định KHÔNG upload. Script dừng trước archive nếu chưa có chứng thư ký
# (báo tiếng Việt, không gọi Apple Developer portal). Không bao giờ in mật khẩu
# hay nội dung khoá; không commit chứng chỉ/khoá — xem .gitignore và check.sh.
#
# Biến môi trường (bắt buộc khi build thật):
#   TEAM_ID                   Team ID 10 ký tự của Apple Developer
#   HFOTO_API_BASE_URL        https:// công khai của API (check-release-config.sh kiểm)
# Biến tuỳ chọn:
#   PROVISIONING_PROFILE_SPECIFIER  dùng ký thủ công với profile này
#   CODE_SIGN_IDENTITY              mặc định "Apple Distribution"
#   ASC_API_KEY_PATH, ASC_API_KEY_ID, ASC_API_ISSUER_ID
#                             khoá API App Store Connect (.p8) cho ký tự động và upload
#                             (file phải tên AuthKey_<ASC_API_KEY_ID>.p8)
#   APPLE_ID, APP_SPECIFIC_PASSWORD  phương án upload thứ hai (mật khẩu app-specific)
#   HFOTO_APPLE_SIGN_IN       YES|NO, mặc định YES khi phát hành
#   HFOTO_GOOGLE_CLIENT_ID    client ID iOS của Google nếu có
#   BUILD_NUMBER, MARKETING_VERSION  ghi đè số build / phiên bản (mặc định lấy từ project)
#   EXPORT_METHOD             mặc định app-store-connect
#   ARCHIVE_PATH, EXPORT_DIR  nơi ghi archive/IPA (mặc định mobile/ios/build/...)
#   XCODE_LOCK_DIR            khoá một xcodebuild trên máy (mặc định /tmp/hfoto-xcode.lock)
#
# Mã thoát: 0 xong/kiểm tra đạt, 1 archive/export/upload hỏng, 2 thiếu điều kiện.

set -o pipefail

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(cd "$SCRIPT_DIR/../../.." && pwd)
IOS_DIR="$ROOT/mobile/ios"
META="$SCRIPT_DIR/store-metadata.json"

MODE="build"
UPLOAD=0
while [ $# -gt 0 ]; do
  case "$1" in
    --dry-run) MODE="dry-run" ;;
    --upload) UPLOAD=1 ;;
    -h|--help)
      awk 'NR > 1 { if ($0 ~ /^#/) { sub(/^# ?/, ""); print } else exit }' "${BASH_SOURCE[0]}"
      exit 0
      ;;
    *) echo "Tham số không hợp lệ: $1 (xem --help)" >&2; exit 2 ;;
  esac
  shift
done

ERRORS=0
WARNINGS=0
ok()   { printf '  [OK]    %s\n' "$1"; }
warn() { WARNINGS=$((WARNINGS + 1)); printf '  [CẢNH BÁO] %s\n' "$1"; }
err()  { ERRORS=$((ERRORS + 1)); printf '  [THIẾU] %s\n' "$1" >&2; }
die_pre() { printf '\nLỗi: %s\n' "$1" >&2; exit 2; }

TEAM_ID="${TEAM_ID:-}"
HFOTO_API_BASE_URL="${HFOTO_API_BASE_URL:-}"
HFOTO_APPLE_SIGN_IN="${HFOTO_APPLE_SIGN_IN:-YES}"
HFOTO_GOOGLE_CLIENT_ID="${HFOTO_GOOGLE_CLIENT_ID:-}"
PROVISIONING_PROFILE_SPECIFIER="${PROVISIONING_PROFILE_SPECIFIER:-}"
CODE_SIGN_IDENTITY="${CODE_SIGN_IDENTITY:-Apple Distribution}"
ASC_API_KEY_PATH="${ASC_API_KEY_PATH:-}"
ASC_API_KEY_ID="${ASC_API_KEY_ID:-}"
ASC_API_ISSUER_ID="${ASC_API_ISSUER_ID:-}"
APPLE_ID="${APPLE_ID:-}"
APP_SPECIFIC_PASSWORD="${APP_SPECIFIC_PASSWORD:-}"
BUILD_NUMBER="${BUILD_NUMBER:-}"
MARKETING_VERSION="${MARKETING_VERSION:-}"
EXPORT_METHOD="${EXPORT_METHOD:-app-store-connect}"
ARCHIVE_PATH="${ARCHIVE_PATH:-$IOS_DIR/build/hfoto.xcarchive}"
EXPORT_DIR="${EXPORT_DIR:-$IOS_DIR/build/export}"
LOCK_DIR="${XCODE_LOCK_DIR:-/tmp/hfoto-xcode.lock}"
SCHEME="CameraPicture"
BUNDLE_ID="com.hfoto.app"

echo "== Kiểm tra điều kiện phát hành ($MODE) =="

# --- Công cụ -----------------------------------------------------------------
for tool in xcodebuild xcrun node security; do
  if command -v "$tool" >/dev/null 2>&1; then
    ok "có $tool"
  else
    err "thiếu $tool"
  fi
done
xcrun --find altool >/dev/null 2>&1 && ok "có xcrun altool" || err "thiếu xcrun altool (đi kèm Xcode)"
[ -d "$IOS_DIR/CameraPicture.xcworkspace" ] && ok "có workspace CameraPicture.xcworkspace" || err "thiếu $IOS_DIR/CameraPicture.xcworkspace"
if [ -f "$IOS_DIR/Pods/Pods.xcodeproj/project.pbxproj" ]; then
  ok "đã có Pods"
else
  if command -v pod >/dev/null 2>&1; then
    warn "chưa có Pods — khi build script sẽ chạy pod install"
  else
    err "chưa có Pods và không có lệnh pod (cài CocoaPods hoặc chạy mobile/ios/bootstrap.sh)"
  fi
fi

# --- Định danh & địa chỉ API -------------------------------------------------
case "$TEAM_ID" in
  [A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9][A-Z0-9]) ok "TEAM_ID đúng dạng 10 ký tự" ;;
  "") err "thiếu TEAM_ID (Team ID 10 ký tự trong Apple Developer › Membership Details)" ;;
  *) err "TEAM_ID phải gồm đúng 10 ký tự chữ in hoa/số, đang có ${#TEAM_ID} ký tự" ;;
esac

if [ -n "$HFOTO_API_BASE_URL" ]; then
  cfg_out=$(CONFIGURATION=Release PLATFORM_NAME=iphoneos HFOTO_API_BASE_URL="$HFOTO_API_BASE_URL" \
    /bin/sh "$IOS_DIR/check-release-config.sh" 2>&1)
  cfg_rc=$?
  if [ $cfg_rc -eq 0 ]; then
    ok "HFOTO_API_BASE_URL hợp lệ cho Release máy thật: $HFOTO_API_BASE_URL"
  else
    err "HFOTO_API_BASE_URL bị check-release-config.sh từ chối: $cfg_out"
  fi
else
  err "thiếu HFOTO_API_BASE_URL (địa chỉ https:// công khai của API, xem docs/release.md)"
fi

case "$HFOTO_APPLE_SIGN_IN" in
  YES|NO) ok "HFOTO_APPLE_SIGN_IN=$HFOTO_APPLE_SIGN_IN" ;;
  *) err "HFOTO_APPLE_SIGN_IN phải là YES hoặc NO" ;;
esac
if [ -n "$HFOTO_GOOGLE_CLIENT_ID" ] && [ "$HFOTO_APPLE_SIGN_IN" != "YES" ]; then
  err "đã bật Google thì phải bật Apple (HFOTO_APPLE_SIGN_IN=YES) — App Store guideline 4.8"
fi
if [ "$HFOTO_APPLE_SIGN_IN" = "YES" ]; then
  warn "bật Sign in with Apple: App ID và provisioning profile phải có capability này"
fi

# --- Metadata hồ sơ ----------------------------------------------------------
if command -v node >/dev/null 2>&1; then
  meta_out=$(node "$SCRIPT_DIR/validate-metadata.mjs" 2>&1)
  if [ $? -eq 0 ]; then
    ok "metadata hợp lệ ($(printf '%s\n' "$meta_out" | tail -n 1))"
  else
    printf '%s\n' "$meta_out" >&2
    err "metadata không hợp lệ — sửa mobile/ios/fastlane/store-metadata.json (xem lỗi ở trên)"
  fi
else
  err "thiếu node nên không kiểm được metadata"
fi

# --- Chứng thư, profile, khoá API -------------------------------------------
IDENTITY_FOUND=$(security find-identity -v -p codesigning 2>/dev/null | grep -F "$CODE_SIGN_IDENTITY" | head -n 1 || true)
if [ -n "$IDENTITY_FOUND" ]; then
  ok "có chứng thư ký '$CODE_SIGN_IDENTITY' trong Keychain"
else
  if [ "$MODE" = "dry-run" ]; then
    warn "chưa có chứng thư '$CODE_SIGN_IDENTITY' trong Keychain — build thật sẽ dừng ở bước ký (Xcode › Settings › Accounts hoặc import .p12)"
  else
    die_pre "Dừng ở bước ký: chưa có chứng thư '$CODE_SIGN_IDENTITY' trong Keychain. Mở Xcode › Settings › Accounts để tải chứng thư, hoặc import .p12 của team $TEAM_ID. Chưa có chứng thư thì không nên gọi Apple Developer portal."
  fi
fi

if [ -n "$PROVISIONING_PROFILE_SPECIFIER" ]; then
  SIGN_STYLE="manual"
  ok "ký thủ công với profile '$PROVISIONING_PROFILE_SPECIFIER'"
  warn "profile phải đã cài trên máy (thư mục ~/Library/MobileDevice/Provisioning Profiles) hoặc tải bằng ASC API key"
else
  SIGN_STYLE="automatic"
  if [ -z "$ASC_API_KEY_PATH" ]; then
    warn "ký tự động không có ASC API key — cần tài khoản Apple đã đăng nhập trong Xcode › Settings › Accounts"
  fi
fi

API_KEY_SET=0
if [ -n "$ASC_API_KEY_PATH" ] || [ -n "$ASC_API_KEY_ID" ] || [ -n "$ASC_API_ISSUER_ID" ]; then
  if [ -z "$ASC_API_KEY_PATH" ] || [ -z "$ASC_API_KEY_ID" ] || [ -z "$ASC_API_ISSUER_ID" ]; then
    err "đặt đủ cả ASC_API_KEY_PATH, ASC_API_KEY_ID, ASC_API_ISSUER_ID (hoặc bỏ trống cả ba)"
  elif [ ! -f "$ASC_API_KEY_PATH" ] || [ ! -r "$ASC_API_KEY_PATH" ]; then
    err "không đọc được file khoá API: $ASC_API_KEY_PATH"
  else
    want="AuthKey_${ASC_API_KEY_ID}.p8"
    got=$(basename "$ASC_API_KEY_PATH")
    if [ "$got" != "$want" ]; then
      err "tên file khoá API phải là $want (đang là $got) — altool tìm đúng tên này"
    else
      API_KEY_SET=1
      ok "có khoá API App Store Connect (${ASC_API_KEY_ID}, issuer ${ASC_API_ISSUER_ID})"
    fi
  fi
fi
if [ -n "$APPLE_ID" ] || [ -n "$APP_SPECIFIC_PASSWORD" ]; then
  if [ -z "$APPLE_ID" ] || [ -z "$APP_SPECIFIC_PASSWORD" ]; then
    err "đặt đủ cả APPLE_ID và APP_SPECIFIC_PASSWORD (hoặc dùng ASC_API_* thay thế)"
  else
    ok "có APPLE_ID + APP_SPECIFIC_PASSWORD cho upload"
  fi
fi
UPLOAD_AUTH=0
[ "$API_KEY_SET" = 1 ] && UPLOAD_AUTH=1
if [ -n "$APPLE_ID" ] && [ -n "$APP_SPECIFIC_PASSWORD" ]; then UPLOAD_AUTH=1; fi
if [ "$UPLOAD" = 1 ] && [ "$UPLOAD_AUTH" = 0 ]; then
  err "cần khoá API (ASC_API_*) hoặc APPLE_ID + APP_SPECIFIC_PASSWORD để --upload"
elif [ "$UPLOAD_AUTH" = 0 ]; then
  if [ "$MODE" = "dry-run" ]; then
    warn "chưa cấu hình xác thực upload (ASC_API_* hoặc APPLE_ID + APP_SPECIFIC_PASSWORD)"
  else
    warn "chưa cấu hình xác thực upload — script sẽ dừng sau khi xuất IPA"
  fi
fi

if [ "$ERRORS" -gt 0 ]; then
  printf '\nCòn %d điều kiện thiếu. Xem docs/store-submission.md và biến môi trường ở --help.\n' "$ERRORS" >&2
  exit 2
fi

# --- Lệnh sẽ chạy ------------------------------------------------------------
API_KEY_ARGS=()
if [ "$API_KEY_SET" = 1 ]; then
  API_KEY_ARGS=(-authenticationKeyPath "$ASC_API_KEY_PATH" -authenticationKeyID "$ASC_API_KEY_ID" -authenticationKeyIssuerID "$ASC_API_ISSUER_ID")
fi

ARCHIVE_ARGS=(
  -workspace "$IOS_DIR/CameraPicture.xcworkspace"
  -scheme "$SCHEME"
  -configuration Release
  -destination "generic/platform=iOS"
  -archivePath "$ARCHIVE_PATH"
  "DEVELOPMENT_TEAM=$TEAM_ID"
  "CODE_SIGN_STYLE=$SIGN_STYLE"
  "HFOTO_API_BASE_URL=$HFOTO_API_BASE_URL"
  "HFOTO_APPLE_SIGN_IN=$HFOTO_APPLE_SIGN_IN"
  "HFOTO_GOOGLE_CLIENT_ID=$HFOTO_GOOGLE_CLIENT_ID"
)
if [ "$SIGN_STYLE" = "manual" ]; then
  ARCHIVE_ARGS+=("CODE_SIGN_IDENTITY=$CODE_SIGN_IDENTITY" "PROVISIONING_PROFILE_SPECIFIER=$PROVISIONING_PROFILE_SPECIFIER")
fi
if [ -n "$BUILD_NUMBER" ]; then ARCHIVE_ARGS+=("CURRENT_PROJECT_VERSION=$BUILD_NUMBER"); fi
if [ -n "$MARKETING_VERSION" ]; then ARCHIVE_ARGS+=("MARKETING_VERSION=$MARKETING_VERSION"); fi

EXPORT_ARGS=(
  -archivePath "$ARCHIVE_PATH"
  -exportPath "$EXPORT_DIR"
  -exportOptionsPlist "$EXPORT_DIR/ExportOptions.plist"
)

print_cmd() {
  printf '  '
  printf '%q ' "$@"
  printf '\n'
}

echo
echo "== Lệnh sẽ chạy =="
print_cmd xcodebuild "${ARCHIVE_ARGS[@]}" archive
echo "  (xuất ExportOptions.plist: method=$EXPORT_METHOD, signingStyle=$SIGN_STYLE, teamID=$TEAM_ID, bundle=$BUNDLE_ID)"
print_cmd xcodebuild "${EXPORT_ARGS[@]}" -allowProvisioningUpdates
if [ "$API_KEY_SET" = 1 ]; then print_cmd "${API_KEY_ARGS[@]}"; fi
if [ "$UPLOAD" = 1 ]; then
  if [ "$API_KEY_SET" = 1 ]; then
    echo "  API_PRIVATE_KEYS_DIR=$(dirname "$ASC_API_KEY_PATH") xcrun altool --upload-app --file <IPA> --api-key $ASC_API_KEY_ID --api-issuer $ASC_API_ISSUER_ID"
  else
    echo "  xcrun altool --upload-app --file <IPA> --username <APPLE_ID> --password @env:APP_SPECIFIC_PASSWORD"
  fi
else
  echo "  (không upload — thêm --upload nếu muốn đẩy TestFlight)"
fi

if [ "$MODE" = "dry-run" ]; then
  echo
  if [ "$WARNINGS" -gt 0 ]; then
    echo "Dry-run đạt phần điều kiện không cần tài khoản ($WARNINGS cảnh báo ở trên cần chủ dự án xử lý)."
  else
    echo "Dry-run đạt: đủ điều kiện để archive và ký."
  fi
  exit 0
fi

# --- Archive + export --------------------------------------------------------
echo
echo "== Bắt đầu build =="
LOCK_HELD=0
cleanup_lock() { if [ "$LOCK_HELD" = 1 ]; then rmdir "$LOCK_DIR" >/dev/null 2>&1 || true; fi; }
trap cleanup_lock EXIT INT TERM
echo "Chờ khoá xcodebuild: $LOCK_DIR"
until mkdir "$LOCK_DIR" 2>/dev/null; do sleep 10; done
LOCK_HELD=1
export LANG="${LANG:-en_US.UTF-8}"
export LC_ALL="${LC_ALL:-$LANG}"

if [ ! -f "$IOS_DIR/Pods/Pods.xcodeproj/project.pbxproj" ]; then
  echo "Cài CocoaPods (pod install) ..."
  (cd "$IOS_DIR" && pod install) || die_pre "pod install thất bại"
fi

mkdir -p "$IOS_DIR/build" "$EXPORT_DIR"
rm -rf "$EXPORT_DIR"/* 2>/dev/null || true

ARCHIVE_EXTRA=()
if [ "$SIGN_STYLE" = "automatic" ] || [ "$API_KEY_SET" = 1 ]; then ARCHIVE_EXTRA=(-allowProvisioningUpdates); fi
if [ "$API_KEY_SET" = 1 ]; then ARCHIVE_EXTRA+=("${API_KEY_ARGS[@]}"); fi

echo "Archive ($SIGN_STYLE) ..."
if ! xcodebuild "${ARCHIVE_ARGS[@]}" "${ARCHIVE_EXTRA[@]}" archive > "$IOS_DIR/build/archive.log" 2>&1; then
  echo "Lỗi: archive thất bại — xem $IOS_DIR/build/archive.log" >&2
  grep -E "error:|Code signing|Provisioning|BUILD FAILED|ARCHIVE FAILED" "$IOS_DIR/build/archive.log" | tail -25 >&2
  exit 1
fi
echo "Archive xong: $ARCHIVE_PATH"

xml_escape() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g'; }
{
  printf '%s\n' '<?xml version="1.0" encoding="UTF-8"?>'
  printf '%s\n' '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">'
  printf '%s\n' '<plist version="1.0"><dict>'
  printf '  <key>method</key><string>%s</string>\n' "$(xml_escape "$EXPORT_METHOD")"
  printf '%s\n' '  <key>destination</key><string>export</string>'
  printf '  <key>teamID</key><string>%s</string>\n' "$(xml_escape "$TEAM_ID")"
  printf '  <key>signingStyle</key><string>%s</string>\n' "$SIGN_STYLE"
  printf '%s\n' '  <key>uploadSymbols</key><true/>'
  printf '%s\n' '  <key>manageAppVersionAndBuildNumber</key><false/>'
  if [ "$SIGN_STYLE" = "manual" ]; then
    printf '  <key>signingCertificate</key><string>%s</string>\n' "$(xml_escape "$CODE_SIGN_IDENTITY")"
    printf '  <key>provisioningProfiles</key><dict><key>%s</key><string>%s</string></dict>\n' \
      "$BUNDLE_ID" "$(xml_escape "$PROVISIONING_PROFILE_SPECIFIER")"
  fi
  printf '%s\n' '</dict></plist>'
} > "$EXPORT_DIR/ExportOptions.plist"

echo "Xuất IPA ($EXPORT_METHOD) ..."
EXPORT_EXTRA=(-allowProvisioningUpdates)
if [ "$API_KEY_SET" = 1 ]; then EXPORT_EXTRA+=("${API_KEY_ARGS[@]}"); fi
if ! xcodebuild "${EXPORT_ARGS[@]}" "${EXPORT_EXTRA[@]}" > "$IOS_DIR/build/export.log" 2>&1; then
  echo "Lỗi: exportArchive thất bại — xem $IOS_DIR/build/export.log" >&2
  grep -E "error:|BUILD FAILED|exportArchive|Code signing" "$IOS_DIR/build/export.log" | tail -25 >&2
  exit 1
fi
IPA=$(find "$EXPORT_DIR" -maxdepth 1 -name '*.ipa' | head -n 1)
if [ -z "$IPA" ] || [ ! -f "$IPA" ]; then
  echo "Lỗi: không thấy file .ipa trong $EXPORT_DIR" >&2
  exit 1
fi
echo "Đã xuất IPA: $IPA"
rmdir "$LOCK_DIR" >/dev/null 2>&1 || true
LOCK_HELD=0

if [ "$UPLOAD" != 1 ]; then
  echo "Dừng ở đây (chưa upload). Chạy lại với --upload hoặc mở Transporter để đẩy $IPA lên TestFlight."
  exit 0
fi

echo
echo "== Upload TestFlight =="
if [ "$API_KEY_SET" = 1 ]; then
  KEY_DIR=$(cd "$(dirname "$ASC_API_KEY_PATH")" && pwd)
  if ! API_PRIVATE_KEYS_DIR="$KEY_DIR" xcrun altool --upload-app --file "$IPA" \
      --api-key "$ASC_API_KEY_ID" --api-issuer "$ASC_API_ISSUER_ID"; then
    echo "Lỗi: altool upload thất bại. Kiểm tra khoá API, issuer và trạng thái app trên App Store Connect." >&2
    exit 1
  fi
else
  if ! xcrun altool --upload-app --file "$IPA" \
      --username "$APPLE_ID" --password "@env:APP_SPECIFIC_PASSWORD"; then
    echo "Lỗi: altool upload thất bại. Kiểm tra APPLE_ID và mật khẩu app-specific." >&2
    exit 1
  fi
fi
echo "Đã gửi $IPA lên App Store Connect. Mở App Store Connect › TestFlight để chờ xử lý và thêm người thử."
