# TM-01 — Xoá tài khoản trong app

| | |
|---|---|
| Trạng thái | Đang làm |
| Nhánh | `feature/account-deletion` |
| Đợt | 1 |
| Migration được cấp | `0030_account_deletion.sql` |
| Vùng file chính | backend/internal/auth, api/auth_http.go, store; màn hình Cài đặt |
| Pull request | — |

## Vì sao

App Store 5.1.1(v): app cho tạo tài khoản thì phải cho xoá ngay trong app. Thiếu là bị từ chối. Luật Bảo vệ dữ liệu cá nhân cũng cho người dùng quyền này.

## Phạm vi

- Người dùng xác nhận lại danh tính (mật khẩu, hoặc mã TOTP, hoặc đăng nhập Apple/Google lại) rồi mới xoá
- Vô hiệu mọi phiên và link chia sẻ ngay; xoá dữ liệu và file `managed` qua hàng đợi dọn sẵn có; gỡ liên kết Drive nhưng KHÔNG xoá file trong Drive của họ
- Nói rõ gói đăng ký App Store không tự huỷ, kèm đường tới trang quản lý
- Tải về dữ liệu của tôi (JSON) trước khi xoá

## Xong khi

- [ ] Sau khi xoá, không bảng nào còn dòng của người đó, có test quét toàn bộ khoá ngoại tới `users`
- [ ] Worker chết giữa chừng thì chạy tiếp được
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
