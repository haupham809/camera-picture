# Giữ phiên đăng nhập trong Keychain (iOS)

| File | Việc |
|---|---|
| `KeychainItem.swift` | Đọc, ghi, xoá một mục Keychain. Không phụ thuộc React |
| `SecureStoreModule.swift` | Cầu nối React Native |
| `SecureStoreModule.m` | Khai báo cầu nối |

Thêm cả ba file vào target của app trong Xcode. Không cần thư viện hay entitlement nào.
Thiếu chúng thì app vẫn chạy, nhưng mỗi lần mở lại phải đăng nhập.

**Trạng thái:** mới kiểm tra kiểu bằng `swiftc`, chưa chạy trên máy thật. Cần thử:

1. Đăng nhập, tắt hẳn app, mở lại: vẫn đăng nhập.
2. Đăng xuất, mở lại: ở màn hình đăng nhập.
3. Gỡ app, cài lại: ở màn hình đăng nhập, dù Keychain vẫn còn mục cũ.
4. Khởi động lại máy rồi mở app ngay: vẫn đăng nhập.
