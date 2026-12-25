# TM-04 — Quên mật khẩu và xác minh email

| | |
|---|---|
| Trạng thái | Đang làm |
| Nhánh | `feature/email-recovery` |
| Đợt | 1 |
| Migration được cấp | `0031_email_tokens.sql` |
| Vùng file chính | backend/internal/mail (mới), backend/internal/auth, SignInScreen |
| Pull request | — |

## Vì sao

Khách trả tiền mà quên mật khẩu hiện không có cách nào vào lại.

## Phạm vi

- Gửi mail qua SMTP bằng thư viện chuẩn; không cấu hình thì trả 501 và app ẩn mục đó
- Mã dùng một lần, chỉ lưu hash, hết hạn; giới hạn lượt gửi
- Trả lời giống hệt nhau dù email có tồn tại hay không
- Đổi mật khẩu thì thu hồi mọi phiên; tài khoản bật TOTP vẫn phải qua bước hai

## Xong khi

- [ ] Test bằng máy chủ SMTP giả chạy trong tiến trình
- [ ] Không ghi mã vào log
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
