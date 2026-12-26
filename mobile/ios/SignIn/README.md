# Đăng nhập Apple và Google (iOS)

| File | Việc |
|---|---|
| `SignInFlow.swift` | Nonce, PKCE, URL, phản hồi OAuth. Không phụ thuộc UIKit hay React |
| `AppleSignIn.swift` | Hộp thoại Sign in with Apple |
| `GoogleSignIn.swift` | Google qua `ASWebAuthenticationSession`, đổi code lấy ID token ngay trên máy |
| `PendingName.swift` | Giữ tên Apple trả ở lần đầu tới khi server nhận |
| `SignInModule.swift`, `.m` | Cầu nối React Native |
| `Tests/main.swift` | Kiểm thử `SignInFlow.swift`, lệnh chạy ghi ở đầu file |

## Cấu hình

Ba build setting của target `CameraPicture` (Build Settings → User-Defined), hoặc truyền trên
dòng lệnh `xcodebuild`. Mặc định tắt cả hai; nút nào chưa cấu hình thì không hiện.

| Setting | Giá trị |
|---|---|
| `HFOTO_APPLE_SIGN_IN` | `YES` để bật. Khi đó bản dựng mới ký kèm `CameraPicture.entitlements` |
| `HFOTO_GOOGLE_CLIENT_ID` | Client ID loại **iOS**, dạng `…apps.googleusercontent.com`. Không phải bí mật |

`HFOTO_ENTITLEMENTS_YES` chỉ là đường dẫn file entitlement, không cần sửa. Apple mặc định tắt
vì Apple ID miễn phí không ký được entitlement này: bật sẵn là người chưa mua tài khoản nhà
phát triển không build nổi lên máy của mình.

**Bật Google thì phải bật Apple** trước khi nộp App Store (guideline 4.8).

Server cần `APPLE_CLIENT_IDS` = bundle ID của app và `GOOGLE_CLIENT_IDS` có đúng client ID ở
trên. Thiếu một trong hai phía thì nút không hiện.

Không cần khai URL scheme của Google trong Info.plist: `ASWebAuthenticationSession` tự bắt.
