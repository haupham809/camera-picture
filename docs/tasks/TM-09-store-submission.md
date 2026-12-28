# TM-09 — Hồ sơ App Store và TestFlight

| | |
|---|---|
| Trạng thái | Bị chặn: cần tài khoản Apple Developer |
| Nhánh | `chore/store-submission` |
| Đợt | 3 |
| Migration được cấp | — |
| Vùng file chính | mobile/ios/fastlane, docs |
| Pull request | #44 |

## Vì sao

Cần tài khoản Apple Developer của chủ dự án mới chạy được tới cuối.

## Phạm vi

- Ảnh chụp màn hình tự động từ simulator
- Mô tả, từ khoá, ghi chú và tài khoản thử cho người duyệt
- Script build, ký và đẩy TestFlight

## Xong khi

- [x] Chạy được tới bước ký khi chưa có chứng chỉ
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là) — không đổi code sản phẩm; `check.sh --full` đạt; build simulator thật đạt

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

**2026-12-28**

Quyết định:

- Metadata hồ sơ nằm một chỗ ở `mobile/ios/fastlane/store-metadata.json`, kiểm bằng
  `validate-metadata.mjs` (giới hạn App Store Connect, route `/legal/*` có thật trong server,
  nhãn riêng tư khớp `PrivacyInfo.xcprivacy` + `docs/release.md`, ảnh đúng 1320×2868, không
  secret/PII). Không thêm fastlane/Ruby: dùng shell + Node có sẵn và công cụ Apple
  (`xcodebuild`, `xcrun simctl`, `xcrun altool`).
- Ảnh App Store sinh bằng `screenshots.mjs` từ preview (cùng mã nguồn `mobile/src`, hash chọn
  màn hình, dữ liệu demo tổng hợp) ở 440×956 @3x = 1320×2868 (6.9-inch), 5 ảnh: tether, sessions,
  thống kê, preset, đăng nhập. Ghi rõ hạn chế preview (màu CSS xấp xỉ, không có thanh trạng thái,
  nút Apple/Google luôn hiện, màn hình cài đặt có giá giả nên không dùng). `capture-simulator.sh`
  build Release simulator thật và chụp bằng `simctl`, nhưng chỉ tự tới được màn hình đăng nhập.
- `release-testflight.sh`: mặc định chỉ archive+export, không upload; `--dry-run` in lệnh; chạy
  thật không có chứng thư `Apple Distribution` dừng ở bước ký, không gọi Apple Developer portal;
  nhận `TEAM_ID`, `HFOTO_API_BASE_URL`, `ASC_API_KEY_*` hoặc `APPLE_ID` +
  `APP_SPECIFIC_PASSWORD`, `PROVISIONING_PROFILE_SPECIFIER`.
- Tài khoản duyệt App Store không lưu trong repo (điền trong App Review Information, truyền qua
  `APP_REVIEW_DEMO_EMAIL/PASSWORD` lúc kiểm `--strict`). Tài khoản local tổng hợp
  `demo@hfoto.example` tạo bằng `seed-demo-account.sh`, từ chối địa chỉ ngoài loopback.
- `.gitignore` + `check.sh` chặn thêm `.p8`, `.cer`, `.provisionprofile`, `.ipa`, `.xcarchive`.

Đã kiểm chứng: `bash -n` cả 3 script; `validate-metadata.mjs` (67 đạt; `--strict` với biến giả 70
đạt, 0 lỗi); `screenshots.mjs` ra 5 PNG 1320×2868; `pod install` + `xcodebuild` Release simulator
BUILD SUCCEEDED, cài và mở `com.hfoto.app` trên iPhone 18 Pro Max, `simctl io screenshot` ra
1320×2868; `capture-simulator.sh --skip-build` đạt; `seed-demo-account.sh` tạo tài khoản + 3 buổi
chụp trên backend local 8464 (chạy lại không nhân bản); `release-testflight.sh --dry-run` thiếu
biến thoát 2, đủ biến giả thoát 0, `--upload` thiếu xác thực thoát 2, chạy thật không chứng thư
dừng ở bước ký thoát 2; `check.sh --full` đạt.

Chưa kiểm chứng (cần tài khoản Apple Developer): archive cho `generic/platform=iOS` có ký, export
IPA, upload TestFlight/altool, ký tự động/thủ công với profile thật, App Store Connect nhận metadata
và ảnh. Chưa có ảnh 6.5-inch/13-inch iPad (ghi rõ kích thước cần bổ sung trong
`docs/store-submission.md`). Gặp lỗi có sẵn ngoài phạm vi: `PhotoScreen.tsx` dùng trùng
`key={shot.id}` cho hai component anh em làm preview lặp nút 12 lần — chưa sửa, đã tránh màn hình
này trong ảnh.

Cần chủ dự án: tạo App ID + capability, chứng thư `.p12`/API key `.p8`, App Store Connect record,
tài khoản duyệt production, điền metadata/ảnh/phân loại tuổi/nhãn riêng tư, luật sư duyệt
`/legal/*`, `PUBLIC_BASE_URL` + `LEGAL_*` production, xác nhận device family (iPhone-only hay bổ
sung ảnh iPad), rồi chạy `release-testflight.sh --upload`.
