# TM-02 — Đăng nhập Apple và Google trên iOS

| | |
|---|---|
| Trạng thái | Đang làm |
| Nhánh | `feature/native-sign-in` |
| Đợt | 1 |
| Migration được cấp | — |
| Vùng file chính | mobile/ios/SignIn (mới), mobile/src/account, SignInScreen |
| Pull request | — |

## Vì sao

Server đã xong nhưng hai nút đang mờ. Có Google thì phải có lựa chọn riêng tư tương đương (App Store 4.8).

## Phạm vi

- Module Swift: `ASAuthorizationController` cho Apple, `ASWebAuthenticationSession` + PKCE cho Google, không thêm SDK
- Nonce do app sinh, server kiểm như hiện tại; lưu tên Apple trả ở lần đầu
- Client ID đọc từ cấu hình build; thiếu thì ẩn nút thay vì hiện nút mờ
- Entitlement Sign in with Apple, URL scheme cho Google

## Xong khi

- [ ] Build được trên simulator
- [ ] Luồng huỷ, lỗi mạng, nonce sai đều có câu báo tiếng Việt
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
