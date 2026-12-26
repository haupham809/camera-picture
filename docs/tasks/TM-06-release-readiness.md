# TM-06 — Cấu hình phát hành và trang pháp lý

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `fix/release-readiness` |
| Đợt | 1 |
| Migration được cấp | — |
| Vùng file chính | mobile/ios/CameraPicture, CaptureSourceModule.swift, mobile/index.js, backend/internal/legal (mới) |
| Pull request | #26 |

## Vì sao

Bản Release hiện gọi `127.0.0.1` và hiện máy ảnh GIẢ. Nộp bản này là bị từ chối, và khách sẽ tưởng app hỏng.

## Phạm vi

- Địa chỉ server theo cấu hình build; Release thiếu địa chỉ thì build hỏng
- Máy ảnh giả chỉ có ở Debug, hoặc ở chế độ dùng thử người dùng tự bật và có nhãn rõ
- Trang điều khoản và quyền riêng tư phục vụ từ server, mở được từ màn hình đăng nhập và Cài đặt; ghi rõ là BẢN NHÁP cần luật sư duyệt
- `PrivacyInfo.xcprivacy` khai đúng dữ liệu thu thập; bỏ quyền không dùng; URL scheme để quay lại app sau khi liên kết Drive

## Xong khi

- [x] Build Release không chứa máy ảnh giả ngoài chế độ dùng thử
- [x] Danh sách dữ liệu trong chính sách khớp với code
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

**2026-12-27**

Quyết định:

- Release cho máy thật thiếu `https://` công khai thì build hỏng. Release trên simulator vẫn
  dùng `http://127.0.0.1:8420`, vì đó là cách chủ dự án chạy thử. Xem [release.md](../release.md).
- Bản phát hành chỉ dùng máy ảnh thật (PTP/IP, TM-07). Máy giả nằm sau công tắc Chế độ dùng
  thử; ảnh in sẵn chữ "DÙNG THỬ" vì chúng đi tiếp tới album và bản xuất.
- Chính sách được test đối chiếu với lược đồ: migration tạo bảng mới mà chính sách chưa nói tới
  thì `TestPrivacyCoversEveryTable` hỏng.
- Google không nhận scheme riêng cho client có secret, nên đường về app đi qua một trang trên
  server.
- Bỏ `NSCameraUsageDescription` và khoá vị trí rỗng: không có code nào dùng.
- Sửa thêm một lỗi có từ trước: app văng mỗi khi trở lại từ nền, vì AppDelegate thiếu `window`.

Chưa kiểm chứng:

- iPhone thật; máy Nikon thật; liên kết Drive với tài khoản Google thật (mới thử tới bước server
  từ chối `state` sai); archive có ký.
- App Store Connect có chấp nhận `PrivacyInfo.xcprivacy` và việc bỏ khoá camera hay không.

Cần chủ dự án:

- Luật sư duyệt ba trang; điền `LEGAL_*`; quyết có khai `PreciseLocation` hay không.
- Tên miền API cho `HFOTO_API_BASE_URL`; khai redirect URI của Drive trong Google Cloud Console.
- TM-01, TM-04 vào `develop` thì sửa mục xoá tài khoản và thêm dịch vụ gửi email vào chính sách.
