# Hồ sơ App Store và TestFlight

Phần không cần tài khoản Apple Developer đã làm và kiểm chứng: metadata hồ sơ, ảnh chụp màn hình,
script chạy thử trên simulator, script archive/ký/đẩy TestFlight ở chế độ dry-run và dừng ở bước
ký. **Bị chặn phần còn lại: cần tài khoản Apple Developer của chủ dự án** để ký, tạo bản TestFlight
và điền hồ sơ trên App Store Connect.

Tài liệu liên quan: [release.md](release.md) (cấu hình build, trang pháp lý, nhãn riêng tư),
[mobile/ios/Store/README.md](../mobile/ios/Store/README.md) (StoreKit), task
[TM-09](tasks/TM-09-store-submission.md).

## Tệp trong repo

| Tệp | Việc |
|---|---|
| `mobile/ios/fastlane/store-metadata.json` | Nguồn sự thật: tên, mô tả, từ khoá, ghi chú duyệt, phân loại tuổi, nhãn riêng tư, danh sách ảnh |
| `mobile/ios/fastlane/validate-metadata.mjs` | Kiểm giới hạn App Store Connect, route `/legal/*`, PrivacyInfo, chữ ký ảnh, không secret/PII |
| `mobile/ios/fastlane/screenshots.mjs` | Sinh ảnh 6.9-inch 1320×2868 từ preview (Chrome headless) |
| `mobile/ios/fastlane/screenshots/6.9-inch/vi-VN/` | 5 ảnh App Store đã sinh (dữ liệu demo tổng hợp, không có ảnh/thông tin thật) |
| `mobile/ios/fastlane/capture-simulator.sh` | Build Release simulator + chạy app thật + `simctl io screenshot` |
| `mobile/ios/fastlane/seed-demo-account.sh` | Tạo tài khoản thử + 3 buổi chụp mẫu trên máy chủ **local** |
| `mobile/ios/fastlane/release-testflight.sh` | Archive, export IPA, upload TestFlight bằng `xcodebuild` + `xcrun altool` |

Không thêm fastlane/Ruby hay dependency mới: máy có đủ `xcodebuild`, `xcrun altool`, Node 20+ của
project, và shell script kiểm được bằng `bash -n` + dry-run.

## Việc chủ dự án phải làm tay

### Apple Developer / App Store Connect

1. Tạo/kiểm tra Team ID (10 ký tự) ở Membership Details → đặt `TEAM_ID`.
2. App ID `com.hfoto.app` trong Certificates, Identifiers & Profiles. Bật capability:
   - **Sign in with Apple** nếu `HFOTO_APPLE_SIGN_IN=YES` (bắt buộc trước khi nộp nếu có Google —
     guideline 4.8).
   - **In-App Purchase** cho ba sản phẩm tháng `storage_100gb_monthly`, `storage_1tb_monthly`,
     `storage_2tb_monthly` (đúng id ở `backend/internal/billing/billing.go` và
     `mobile/ios/Store/hfoto-test.storekit`).
3. Tạo chứng thư **Apple Distribution** và đưa vào Keychain máy build (Xcode › Settings › Accounts,
   hoặc import `.p12`), hoặc tạo App Store Connect API Key (role App Manager/Admin), tải
   `AuthKey_<KEY_ID>.p8` về máy. Không commit `.p12`, `.p8`, `.mobileprovision`.
4. Nếu ký thủ công: tạo provisioning profile App Store cho `com.hfoto.app` (có các capability trên),
   cài vào máy rồi đặt `PROVISIONING_PROFILE_SPECIFIER`.
5. Tạo bản ghi app trên App Store Connect: nền tảng iOS, bundle `com.hfoto.app`, ngôn ngữ chính
   `vi-VN`, SKU tuỳ chủ dự án, quyền truy cập.
6. Điền trang thông tin app từ `store-metadata.json`:
   - Tên `hfoto`, phụ đề, văn bản quảng bá, mô tả, từ khoá, ghi chú phát hành (vi-VN).
   - URL hỗ trợ `https://<PUBLIC_BASE_URL>/legal/support`, quyền riêng tư
     `https://<PUBLIC_BASE_URL>/legal/privacy`, điều khoản `/legal/terms` (cùng route server
     `backend/internal/legal`).
   - Danh mục Photo & Video, bản quyền `2026 PTH-IT`.
   - Phân loại tuổi: trả lời biểu mẫu App Store Connect theo mục `ageRating` (đề xuất `4+`).
   - Nhãn quyền riêng tư: giống `privacyLabels` / `mobile/ios/CameraPicture/PrivacyInfo.xcprivacy`
     / bảng trong [release.md](release.md).
   - Tải ảnh ở `mobile/ios/fastlane/screenshots/6.9-inch/vi-VN/*.png` vào mục 6.9-inch.
7. Tạo **tài khoản thử trên máy chủ production** (email/mật khẩu thật do chủ dự án giữ), tạo sẵn vài
   buổi chụp nếu muốn; điền vào **App Review Information** cùng họ tên/email/số điện thoại liên hệ
   và ghi chú duyệt (`review.notes` trong metadata). Không đưa các thông tin này vào repo.
8. Trước khi nộp: luật sư duyệt ba trang `/legal/*`; đặt `LEGAL_*` và `PUBLIC_BASE_URL` trên server
   production; xác nhận `PrivacyInfo.xcprivacy` + câu trả lời nhãn riêng tư khớp nhau; tắt nhãn
   "BẢN NHÁP" chỉ sau khi luật sư duyệt.
9. Cấu hình máy chủ cho hoá đơn: tải Apple Root CA - G3, đặt `APPLE_ROOT_CERT_FILE`,
   `APPLE_BUNDLE_ID=com.hfoto.app`, `APPLE_ENVIRONMENT=Production`; thêm tài khoản sandbox vào
   `APPLE_SANDBOX_USER_IDS` để App Review/TestFlight mua thử được.
10. Gửi bản build lên TestFlight (mục dưới), trả lời Export Compliance
    (`ITSAppUsesNonExemptEncryption=false` đã có trong Info.plist), thêm người thử/nội bộ; nộp App
    Review khi sẵn sàng.

### Tài khoản thử

- **Local (đã tạo được bằng script, dữ liệu tổng hợp):** `demo@hfoto.example` /
  `hfoto-demo-local-2026` (nằm trong `store-metadata.json` mục `review.demoAccount.localDev`). Chỉ
  chạy trên `127.0.0.1`/`localhost`: `seed-demo-account.sh` từ chối địa chỉ khác.
- **Duyệt App Store:** tài khoản thật trên production, truyền qua biến môi trường
  `APP_REVIEW_DEMO_EMAIL` và `APP_REVIEW_DEMO_PASSWORD` khi chạy
  `validate-metadata.mjs --strict`; điền trực tiếp trong App Store Connect. Không commit.
- Ghi chú duyệt có hướng dẫn bật **Chế độ dùng thử** → **Buổi chụp mới** → **Kết nối**; ảnh giả có
  chữ "DÙNG THỬ" về mỗi vài giây, không cần máy ảnh Nikon.

## Máy chủ local và tài khoản demo

App simulator đọc `HFOTO_API_BASE_URL`; script mặc định build với `http://127.0.0.1:8464`.

```bash
cd backend && API_ADDR=127.0.0.1:8464 \
  API_BASE=http://127.0.0.1:8464 PUBLIC_BASE_URL=http://127.0.0.1:8464 \
  DATABASE_URL="postgres://camera:camera@127.0.0.1:5435/<db>?sslmode=disable" \
  MINIO_ENDPOINT=127.0.0.1:9110 MINIO_BUCKET=<bucket> \
  MINIO_ACCESS_KEY=devkey MINIO_SECRET_KEY=devsecret123 \
  STORAGE_SECRET_KEY="$(openssl rand -base64 32)" \
  go run ./cmd/api

API_BASE=http://127.0.0.1:8464 bash mobile/ios/fastlane/seed-demo-account.sh
```

Không gửi dữ liệu ra ngoài, không dùng tài khoản dịch vụ thật.

## Ảnh chụp màn hình

```bash
# Tự khởi động preview (Vite) nếu chưa chạy; dùng Chrome cài trên máy (hoặc CHROME_PATH)
node mobile/ios/fastlane/screenshots.mjs
```

- Kích thước: viewport `440×956`, `deviceScaleFactor=3` → PNG **1320×2868** (6.9-inch App Store yêu
  cầu; Apple cũng nhận 1290×2796 cho 6.9-inch).
- Nguồn là **bản xem trước** `preview/` (react-native-web nạp đúng `mobile/src`), không phải ảnh
  chụp màn hình iOS native. Lý do: preview có hash chọn màn hình + dữ liệu demo tổng hợp nên chụp
  lại được nhiều màn hình không cần điều khiển giao diện; simulator hiện chỉ tự tới được màn hình
  đăng nhập. Ghi rõ hạn chế: màu ảnh là xấp xỉ bằng CSS filter (không phải LUT Skia), không có
  thanh trạng thái iOS, nút Apple/Google luôn hiện trong preview dù bản build chưa cấu hình OIDC;
  preview cũng có màn hình cài đặt với **giá giả** nên cố ý không đưa vào ảnh App Store.
- Màn hình đã chọn: tether, sessions, thống kê, preset, đăng nhập (5 ảnh). Chạy lại an toàn, ảnh là
  dữ liệu tổng hợp ("Minh & Lan — Tiệc cưới", `demo@hfoto.example`...).
- **Kích thước cần bổ sung nếu App Store Connect yêu cầu:**
  - 6.5-inch: 1284×2778 hoặc 1242×2688 (hiện chưa sinh; sửa `screenshots.viewport/widthPx/heightPx`
    trong metadata rồi chạy lại).
  - iPad 13-inch (nếu app được khai hỗ trợ iPad): 2064×2752 hoặc 2048×2732. Project chưa đặt
    `TARGETED_DEVICE_FAMILY`; chủ dự án nên đặt `1` (chỉ iPhone) hoặc bổ sung ảnh iPad.
- Kiểm kích thước/định dạng: `sips -g pixelWidth -g pixelHeight <file>` hoặc
  `validate-metadata.mjs` (đọc IHDR PNG).

### Simulator thật

```bash
bash mobile/ios/fastlane/capture-simulator.sh \
  --device "iPhone 18 Pro Max" --api-base http://127.0.0.1:8464
```

Script dùng khoá `XCODE_LOCK_DIR` (mặc định `/tmp/hfoto-xcode.lock`; trong môi trường song song đặt
thành đường dẫn khoá chung), chạy `pod install` nếu chưa có Pods, build Release simulator, bật đúng
một thiết bị (tắt lại nếu nó tự bật), cài/mở app, chụp bằng `xcrun simctl io screenshot` vào
`mobile/ios/fastlane/screenshots/simulator/` (đã ignore). Trong worktree có symlink
`mobile/node_modules` ra ngoài cây thì Metro không bundle được (script báo lỗi rõ); dùng `npm ci`
trong worktree hoặc `--skip-build --app <app đã build>`.

## Kiểm hồ sơ

```bash
node mobile/ios/fastlane/validate-metadata.mjs          # CI/local, cho phép cảnh báo chưa điền
PUBLIC_BASE_URL=https://api.ten-mien.vn \
APP_REVIEW_DEMO_EMAIL=... APP_REVIEW_DEMO_PASSWORD=... \
node mobile/ios/fastlane/validate-metadata.mjs --strict # lúc nộp thật
```

Kiểm: giới hạn ký tự App Store Connect, bundle id khớp project, route `/legal/*` có trong
`backend/internal/legal`, phân loại tuổi, nhãn riêng tư khớp `PrivacyInfo.xcprivacy` +
`docs/release.md`, không secret/email thật/số điện thoại, đủ ảnh đúng 1320×2868.

## Build, ký và đẩy TestFlight

```bash
# 1. Kiểm điều kiện, in lệnh sẽ chạy, không build/không gọi mạng
TEAM_ID=XXXXXXXXXX HFOTO_API_BASE_URL=https://api.ten-mien.vn \
  bash mobile/ios/fastlane/release-testflight.sh --dry-run

# 2. Archive + export IPA, KHÔNG upload (mặc định)
TEAM_ID=XXXXXXXXXX HFOTO_API_BASE_URL=https://api.ten-mien.vn \
ASC_API_KEY_PATH=~/private_keys/AuthKey_XXXXXXXXXX.p8 \
ASC_API_KEY_ID=XXXXXXXXXX ASC_API_ISSUER_ID=xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx \
  bash mobile/ios/fastlane/release-testflight.sh

# 3. Thêm bước đẩy TestFlight (chỉ khi muốn)
... bash mobile/ios/fastlane/release-testflight.sh --upload
```

| Biến | Bắt buộc/ý nghĩa |
|---|---|
| `TEAM_ID` | Bắt buộc. 10 ký tự chữ hoa/số |
| `HFOTO_API_BASE_URL` | Bắt buộc. `https://` công khai; kiểm bằng `check-release-config.sh` |
| `HFOTO_APPLE_SIGN_IN` | Mặc định `YES`; `NO` chỉ khi bỏ hẳn Apple sign-in (khi đó không được bật Google) |
| `HFOTO_GOOGLE_CLIENT_ID` | Tuỳ chọn; client ID iOS, không phải bí mật |
| `PROVISIONING_PROFILE_SPECIFIER` | Ký thủ công với profile này; bỏ trống = ký tự động |
| `CODE_SIGN_IDENTITY` | Mặc định `Apple Distribution` |
| `ASC_API_KEY_PATH`, `ASC_API_KEY_ID`, `ASC_API_ISSUER_ID` | Khoá API App Store Connect; file phải tên `AuthKey_<ID>.p8`. Dùng cho ký tự động (`-allowProvisioningUpdates`) và upload |
| `APPLE_ID`, `APP_SPECIFIC_PASSWORD` | Phương án upload khác (dùng `-p @env:...`, không lộ trên dòng lệnh) |
| `BUILD_NUMBER`, `MARKETING_VERSION` | Ghi đè số build / phiên bản (mặc định lấy project: 1 / 1.0) |
| `EXPORT_METHOD` | Mặc định `app-store-connect` |
| `ARCHIVE_PATH`, `EXPORT_DIR` | Mặc định `mobile/ios/build/hfoto.xcarchive`, `mobile/ios/build/export` (đã ignore) |
| `XCODE_LOCK_DIR` | Khoá một `xcodebuild`/`pod install` trên máy lúc một thời |

- Mặc định **không upload**; cần cờ `--upload`.
- Chạy thật không có chứng thư `Apple Distribution` trong Keychain sẽ **dừng ở bước ký** bằng thông
  báo tiếng Việt, trước khi gọi Apple Developer portal. `--dry-run` chỉ cảnh báo.
- Thiếu `TEAM_ID`, URL sai, thiếu khoá API/`APPLE_ID` khi `--upload`, metadata lỗi → thoát mã 2 kèm
  lý do; archive/export/upload lỗi → mã 1, log ở `mobile/ios/build/{archive,export}.log`.
- Ký thủ công: `ExportOptions.plist` gọi `signingStyle=manual`, `signingCertificate`, và map
  `provisioningProfiles[com.hfoto.app] = PROVISIONING_PROFILE_SPECIFIER`.
- Upload dùng `xcrun altool --upload-app --file <IPA>`: với API key đặt
  `API_PRIVATE_KEYS_DIR=<thư mục chứa AuthKey_<ID>.p8>`; với Apple ID dùng
  `--username "$APPLE_ID" --password @env:APP_SPECIFIC_PASSWORD`.
- Không commit chứng chỉ, `.p12`, `.p8`, `.mobileprovision`, `.cer`, `.ipa`, `.xcarchive`, Apple ID,
  mật khẩu app-specific hay thông tin liên hệ: `.gitignore` đã chặn và `check.sh` mục 3 báo
  `secret/chứng thư` / `gói build/ký`.

## Đã kiểm chứng

Ngày 2026-12-28, trên Xcode 27.3 / iOS 27.3 simulator, macOS 27.3:

- `bash -n` đạt cho `capture-simulator.sh`, `seed-demo-account.sh`, `release-testflight.sh`.
- `node mobile/ios/fastlane/validate-metadata.mjs`: 67 đạt, 0 lỗi (2 cảnh báo placeholder chưa
  điền); `--strict` với biến môi trường giả: 70 đạt, 0 lỗi, 0 cảnh báo.
- `node mobile/ios/fastlane/screenshots.mjs`: sinh 5 PNG 1320×2868 vào
  `mobile/ios/fastlane/screenshots/6.9-inch/vi-VN/`.
- `pod install` + `xcodebuild ... -configuration Release -sdk iphonesimulator` thành công (BUILD
  SUCCEEDED); cài lên `iPhone 18 Pro Max`, mở `com.hfoto.app`, `simctl io screenshot` ra PNG
  1320×2868, chữ ký `capture-simulator.sh --skip-build` chạy đạt.
- `seed-demo-account.sh` tạo `demo@hfoto.example` + 3 buổi chụp trên backend local cổng 8464
  (Postgres `cam_24`, MinIO bucket `cam-24`), chạy lại lần hai không nhân bản dữ liệu.
- `release-testflight.sh --dry-run` thiếu biến → thoát 2, thông báo tiếng Việt; với `TEAM_ID` +
  URL giả → in lệnh, cảnh báo thiếu chứng thư/upload, thoát 0; `--dry-run --upload` thiếu xác thực
  → thoát 2; chạy thật không có chứng thư → dừng ở bước ký, thoát 2, không chạy xcodebuild.

## Chưa kiểm chứng

- Archive cho `generic/platform=iOS` có ký, export IPA, upload `altool` lên TestFlight và xử lý
  App Store Connect (chưa có tài khoản Apple Developer/chứng thư/API key).
- Ký tự động/tải profile qua `-allowProvisioningUpdates` với API key thật; ký thủ công với profile
  thật; capability Sign in with Apple/In-App Purchase trên App ID.
- App Store Connect có chấp nhận metadata, ảnh preview, ghi chú duyệt, tài khoản thử, phân loại
  tuổi và nhãn riêng tư hay không.
- Nội dung `review.notes`/mô tả với người duyệt tiếng Anh; bản tiếng Anh của hồ sơ (app hiện
  tiếng Việt).
- Chạy app thật trên iPhone (không chỉ simulator); màn hình sau đăng nhập trên simulator thật chỉ
  kiểm qua preview/code, không tự động bấm được.

## Ghi chú kỹ thuật gặp trong lúc kiểm chứng

- Trong worktree dùng **symlink `mobile/node_modules`**, Metro không tìm thấy `react` khi bundle
  Release (`Unable to resolve module react`). Đã build kiểm bằng cấu hình Metro tạm thêm
  `watchFolders` + `resolver.nodeModulesPaths` trỏ realpath của `node_modules`, rồi khôi phục
  nguyên trạng (không commit thay đổi đó). Trên máy có `node_modules` thật hoặc sau `npm ci` trong
  worktree thì không gặp lỗi này; `capture-simulator.sh` từ chối symlink với thông báo rõ.
- Màn hình `photo` của preview hiện lặp 12 lần nút "Dùng màu này cho ảnh chụp tiếp": hai component
  anh em trong `PhotoScreen.tsx` cùng dùng `key={shot.id}` (`UseForNewShots` và `TagEditor`), React
  19 báo trùng key và nhân bản node. Lỗi có sẵn ngoài phạm vi TM-09, chưa sửa; đã tránh màn hình
  này trong ảnh App Store và `screenshots.mjs` sẽ báo lỗi nếu thấy cảnh báo trùng key.
