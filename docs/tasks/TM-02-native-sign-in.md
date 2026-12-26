# TM-02 — Đăng nhập Apple và Google trên iOS

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/native-sign-in` |
| Đợt | 1 |
| Migration được cấp | — |
| Vùng file chính | mobile/ios/SignIn (mới), mobile/src/account, SignInScreen |
| Pull request | [#23](https://github.com/haupham809/camera-picture/pull/23) |

## Vì sao

Server đã xong nhưng hai nút đang mờ. Có Google thì phải có lựa chọn riêng tư tương đương (App Store 4.8).

## Phạm vi

- Module Swift: `ASAuthorizationController` cho Apple, `ASWebAuthenticationSession` + PKCE cho Google, không thêm SDK
- Nonce do app sinh, server kiểm như hiện tại; lưu tên Apple trả ở lần đầu
- Client ID đọc từ cấu hình build; thiếu thì ẩn nút thay vì hiện nút mờ
- Entitlement Sign in with Apple, URL scheme cho Google

## Xong khi

- [x] Build được trên simulator
- [x] Luồng huỷ, lỗi mạng, nonce sai đều có câu báo tiếng Việt (huỷ thì im lặng, có chủ ý)
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-27 — bản đầu, chờ duyệt

**Quyết định**

- Nonce: hợp đồng ở client nói gửi bản băm cho nhà cung cấp và bản gốc cho server, nhưng server
  lại so bản gốc với token. Sửa server để so SHA-256 (hex) cho CẢ Apple và Google. Token chứa
  bản gốc thì người chặn được token đọc luôn được nonce, việc so không chặn được gì.
- Google không dùng SDK: `ASWebAuthenticationSession` + PKCE S256 + `state`, app tự đổi code với
  Google (client loại iOS không có secret). Phiên dùng chung cookie với Safari để khỏi gõ lại mật
  khẩu giữa buổi chụp, kèm `prompt=select_account` để không vào nhầm tài khoản trên máy chung.
- KHÔNG khai URL scheme của Google trong Info.plist: phiên trên tự bắt URL gọi lại.
- Entitlement chỉ được ký khi `HFOTO_APPLE_SIGN_IN = YES`, mặc định `NO`, vì Apple ID miễn phí
  không ký được. Cả hai nút mặc định ẩn. Cách bật: `mobile/ios/SignIn/README.md`.
- Tên Apple được ghi vào Keychain trước khi trả về JavaScript, gửi kèm mọi lần thử sau, và chỉ
  xoá khi server đã nhận.
- Hai nút Apple và Google cùng kiểu, cùng cỡ, Apple đứng trên.

- Sửa kèm: `AppDelegate` thiếu `window` nên app văng mỗi lần trở lại từ một hộp thoại hệ thống,
  kể cả khi vừa huỷ đăng nhập. TM-06 có cùng bản sửa trên nhánh của họ.

**Đã thử trên simulator iPhone 17e (iOS 27.3)**

- Không cấu hình: app mở được, hai nút ẩn, bản dựng không có entitlement Apple.
- Có cấu hình, với Google GIẢ chạy trên máy và server thật trỏ JWKS vào đó: đăng nhập xong vào
  được app; huỷ và từ chối quyền thì im lặng; sai `state` thì báo lỗi.
- Apple: máy chưa đăng nhập Tài khoản Apple thì hệ thống hỏi, đóng lại thì app báo cần làm gì.

**Chưa kiểm chứng**

- Đăng nhập với Apple và Google THẬT, và mọi thứ trên máy thật.
- Tên Apple sống sót qua mất mạng: mới thử với module native giả, chưa thử với Keychain.
- Biểu tượng Google đang là chữ "G", chưa phải logo theo quy định thương hiệu của Google.

**Chủ dự án phải làm**

Apple (cần tài khoản Apple Developer trả phí):

1. developer.apple.com → Certificates, Identifiers & Profiles → Identifiers → App ID
   `com.hfoto.app` → bật **Sign in with Apple** (primary App ID).
2. Trong Xcode chọn đúng Team, đặt `HFOTO_APPLE_SIGN_IN = YES` cho Debug và Release.
3. Server: `APPLE_CLIENT_IDS=com.hfoto.app`.

Google (console.cloud.google.com):

1. Cấu hình màn hình xin quyền (OAuth consent screen): tên app, email hỗ trợ, scope `openid`,
   `email`, `profile`. Khi còn ở chế độ Testing thì thêm tài khoản thử vào danh sách.
2. Credentials → Create credentials → OAuth client ID → loại **iOS**, bundle ID `com.hfoto.app`.
3. Đặt client ID đó vào `HFOTO_GOOGLE_CLIENT_ID` cho Debug và Release.
4. Server: thêm đúng client ID đó vào `GOOGLE_CLIENT_IDS`.
5. Chuyển màn hình xin quyền sang **In production** trước khi phát hành.

Rồi thử trên máy thật: đăng nhập lần đầu bằng Apple (tên phải hiện trong Cài đặt), huỷ giữa
chừng, tắt mạng ngay sau hộp thoại Apple rồi thử lại (tên vẫn phải còn), đăng nhập Google. Muốn
Apple trả tên lại để thử: Cài đặt → tên bạn → Đăng nhập bằng Apple → hfoto → Ngừng sử dụng.

**Việc còn lại cho task khác**

- Xoá tài khoản (TM-01): Apple yêu cầu thu hồi token khi xoá tài khoản đăng nhập bằng Apple. Việc
  đó cần `authorizationCode`, module này chưa trả về.
- Liên kết Apple vào tài khoản có sẵn không cập nhật tên của tài khoản.
