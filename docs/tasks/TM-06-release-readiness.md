# TM-06 — Cấu hình phát hành và trang pháp lý

| | |
|---|---|
| Trạng thái | Đang làm |
| Nhánh | `fix/release-readiness` |
| Đợt | 1 |
| Migration được cấp | — |
| Vùng file chính | mobile/ios/CameraPicture, CaptureSourceModule.swift, mobile/index.js, backend/internal/legal (mới) |
| Pull request | — |

## Vì sao

Bản Release hiện gọi `127.0.0.1` và hiện máy ảnh GIẢ. Nộp bản này là bị từ chối, và khách sẽ tưởng app hỏng.

## Phạm vi

- Địa chỉ server theo cấu hình build; Release thiếu địa chỉ thì build hỏng
- Máy ảnh giả chỉ có ở Debug, hoặc ở chế độ dùng thử người dùng tự bật và có nhãn rõ
- Trang điều khoản và quyền riêng tư phục vụ từ server, mở được từ màn hình đăng nhập và Cài đặt; ghi rõ là BẢN NHÁP cần luật sư duyệt
- `PrivacyInfo.xcprivacy` khai đúng dữ liệu thu thập; bỏ quyền không dùng; URL scheme để quay lại app sau khi liên kết Drive

## Xong khi

- [ ] Build Release không chứa máy ảnh giả ngoài chế độ dùng thử
- [ ] Danh sách dữ liệu trong chính sách khớp với code
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
