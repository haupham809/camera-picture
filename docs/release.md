# Phát hành

Những thứ phải đúng trước khi một bản build tới tay người dùng. Ảnh chụp màn hình, mô tả
và đẩy TestFlight thuộc [TM-09](tasks/TM-09-store-submission.md); script và việc phải làm tay:
[store-submission.md](store-submission.md).

## Địa chỉ máy chủ

Build setting `HFOTO_API_BASE_URL` → `Info.plist` (`HFOTOApiBaseURL`) → module `AppInfo` →
prop `baseUrl` của `App`. `mobile/ios/check-release-config.sh` chạy ở đầu mỗi lần build.

| Build | Địa chỉ | Thiếu hoặc sai |
|---|---|---|
| Debug, simulator | `http://127.0.0.1:8420` | — |
| Debug, iPhone thật | Tự đặt IP của máy Mac | Cảnh báo |
| Release, simulator | `http://127.0.0.1:8420` | — |
| Release, iPhone thật và archive | **Bắt buộc `https://` công khai** | **Build hỏng** |

Mọi cấu hình không tên là `Debug` đều bị kiểm như Release.

```bash
cd mobile/ios

# Release trên simulator với server ở máy này (server nghe cổng 8420)
xcodebuild -workspace CameraPicture.xcworkspace -scheme CameraPicture -configuration Release \
  -sdk iphonesimulator -destination 'platform=iOS Simulator,name=iPhone 18 Pro' build

# Bản cho máy thật
xcodebuild -workspace CameraPicture.xcworkspace -scheme CameraPicture -configuration Release \
  -destination 'generic/platform=iOS' -archivePath build/hfoto.xcarchive \
  HFOTO_API_BASE_URL=https://<tên miền API> archive

# Debug trên iPhone, server ở máy Mac cùng Wi-Fi
xcodebuild -workspace CameraPicture.xcworkspace -scheme CameraPicture -configuration Debug \
  -destination 'platform=iOS,name=<tên iPhone>' \
  HFOTO_API_BASE_URL="http://$(ipconfig getifaddr en0):8420" build
```

Archive bằng giao diện Xcode thì đặt `HFOTO_API_BASE_URL` của cấu hình Release trong Build
Settings của target. Địa chỉ này không phải bí mật.

Với iPhone thật, server phải nghe mọi địa chỉ (`API_ADDR=:8420`), và `MINIO_ENDPOINT` cũng
phải là IP của máy Mac: điện thoại tải ảnh thẳng từ đó.

## Chế độ dùng thử

Bản phát hành **không** tự hiện máy ảnh giả. Người dùng bật trong **Cài đặt → Chế độ dùng
thử**; buổi chụp hiện nhãn, máy tên "Máy ảnh dùng thử", file tên `DUNGTHU_…`, và chữ
"DÙNG THỬ" in thẳng lên ảnh nên bản xuất và album cũng nhận ra. Debug mặc định bật.

Tắt chế độ này thì bản phát hành chỉ tìm máy ảnh thật qua PTP/IP, đường **chưa được thử với
máy Nikon thật nào** ([phiếu thử](thu-may-anh.md)). Chọn backend nằm ở một chỗ:
`CaptureBackendFactory.swift`.

Người duyệt App Store không có máy ảnh. Ghi chú cho họ (điền tài khoản thử lúc nộp, không
ghi vào repo):

> The app receives photos from a Nikon camera over Wi-Fi. To review without a camera: sign in,
> open Settings (gear icon), turn on "Chế độ dùng thử" (demo mode), go back, create a session
> with "Buổi chụp mới", then tap "Kết nối" (Connect). Simulated photos marked "DÙNG THỬ" arrive
> every few seconds.

## Trang pháp lý

`GET /legal/terms`, `/legal/privacy`, `/legal/support`, nằm trong binary của server
(`backend/internal/legal`). App mở chúng từ màn hình đăng nhập và Cài đặt. App Store Connect
cần địa chỉ công khai của trang quyền riêng tư và trang hỗ trợ.

> **BẢN NHÁP.** Luật sư phải duyệt trước khi phát hành. Các ô "Cần luật sư" trên trang là
> phần chưa có kết luận. Chỉ bỏ nhãn nháp trong `web/layout.html` sau khi đã duyệt.

| Biến | Thiếu thì |
|---|---|
| `LEGAL_COMPANY_NAME`, `LEGAL_COMPANY_ADDRESS` | Trang hiện `[CHƯA CÓ: …]`, server cảnh báo lúc khởi động |
| `LEGAL_SUPPORT_EMAIL` | Như trên; địa chỉ sai cú pháp cũng tính là thiếu |
| `LEGAL_DATA_LOCATION` | Như trên. Nơi đặt máy chủ và kho ảnh |

Chính sách phải khớp code. `TestPrivacyCoversEveryTable` hỏng khi có migration tạo bảng mà
trang quyền riêng tư chưa nói tới: thêm câu vào `web/privacy.html`, khai trong `disclosed`,
rồi xem lại bảng dưới đây. Test chỉ bắt được **bảng** mới; thêm cột, thêm dịch vụ bên ngoài
(gửi email, đo lỗi) hay đổi thời hạn giữ (kể cả `BACKUP_KEEP_*`, trang đang ghi tối đa khoảng 6 tháng) thì phải tự nhớ sửa.

## Nhãn quyền riêng tư

`PrivacyInfo.xcprivacy` và câu trả lời trong App Store Connect phải giống nhau. Tất cả đều
gắn với danh tính, chỉ để ứng dụng hoạt động, và không dùng để theo dõi.

| Loại | Là gì |
|---|---|
| `Name` | Tên từ Apple hoặc Google; tên trong hồ sơ giao ảnh |
| `EmailAddress` | Email tài khoản |
| `UserID` | Id tài khoản |
| `PhotosorVideos` | Ảnh xem trước và bản xuất |
| `OtherUserContent` | Buổi chụp, tên khách, chỉnh sửa, preset, hồ sơ giao ảnh, logo |
| `PurchaseHistory` | Mã giao dịch và gói đã mua |
| `OtherDataTypes` | Hãng, đời máy và firmware của máy ảnh |

Cần chủ dự án quyết: ảnh xem trước do máy ảnh tạo có thể mang toạ độ GPS nếu máy ghi vào.
App không đọc vị trí của điện thoại nên hiện **không** khai `PreciseLocation`.

`ITSAppUsesNonExemptEncryption = false`: app chỉ dùng HTTPS và Keychain của iOS.

App không khai `NSCameraUsageDescription` vì không dùng camera của điện thoại. Đường USB qua
ImageCaptureCore có thể cần lại khoá này.

## Quay lại app sau khi liên kết Google Drive

Google không nhận scheme tự đặt cho loại client có secret, nên đường về là: Google →
`GET /v1/storage/drive/callback` trên server → `hfoto://drive?…` → app gọi
`POST /v1/storage/drive/link`. Trang ở giữa không đổi mã lấy token.

Cần làm một lần: đặt `GOOGLE_DRIVE_REDIRECT_URI=https://<tên miền API>/v1/storage/drive/callback`
và thêm đúng địa chỉ đó vào Authorized redirect URIs của client trong Google Cloud Console.
Mã uỷ quyền nằm trong địa chỉ trang này, nên reverse proxy không được ghi địa chỉ vào nhật ký
(`deploy/Caddyfile` đã bỏ trường đó). Mã chỉ dùng một lần và cần client secret mới đổi được.
