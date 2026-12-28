# Làm việc nhóm trong studio

Studio là một nhóm người dùng chung buổi chụp, ảnh, preset, link album và việc xuất
ảnh. Tài liệu này mô tả vai trò, ma trận quyền, luồng mời và các giới hạn đã cài.

## Mô hình

- Mỗi tài khoản có **studio cá nhân** (không cần tạo): tài khoản đó là tài khoản
  gốc (`studioOwnerId`) và giữ vai trò `owner`.
- Tài nguyên (buổi chụp, ảnh, preset, album, việc xuất) luôn thuộc **tài khoản gốc**
  của studio. Thành viên thao tác trong studio sẽ tạo tài nguyên dưới tài khoản gốc,
  không phải dưới tài khoản cá nhân của họ.
- Một tài khoản có thể tham gia studio của người khác với vai trò `editor` hoặc
  `viewer`. Một tài khoản chỉ tham gia được một studio của người khác tại một thời
  điểm; tài khoản đang neo một studio riêng có thành viên khác cũng không nhận lời
  mời mới để tránh bỏ rơi nhóm đó.
- "Studio đang thao tác" của một người là studio họ đã tham gia (nếu có), ngược lại
  là studio cá nhân. Danh sách buổi chụp, preset và thao tác tạo mới dùng studio
  đang thao tác.
- Tài khoản gốc là **neo dữ liệu**: không ai xoá được nó khỏi studio (kể cả sau khi
  đã chuyển quyền chủ); vai trò của nó có thể được đổi khi studio còn chủ khác.

## Vai trò và ma trận quyền

| Thao tác | owner | editor | viewer |
|---|---|---|---|
| Xem danh sách/nội dung buổi chụp, changes, XMP, bảng ghép, thống kê buổi chụp | ✓ | ✓ | ✓ |
| Xem lịch sử chỉnh sửa, tải ảnh (download-url) | ✓ | ✓ | ✓ |
| Xem preset, tải LUT; xem feedback, submissions, logo studio | ✓ | ✓ | ✓ |
| Tạo/đổi tên/xoá buổi chụp, đặt màu buổi chụp | ✓ | ✓ | ✗ |
| Đẩy metadata ảnh, đổi tên hàng loạt, xoá ảnh | ✓ | ✓ | ✗ |
| Chỉnh sửa ảnh, khôi phục lịch sử, upload/confirm asset | ✓ | ✓ | ✗ |
| Tạo/đổi tên/xoá preset của studio | ✓ | ✓ | ✗ |
| Tạo/thu hồi link album, mở lại bản chốt, đổi logo, truy vết | ✓ | ✓ | ✗ |
| Xếp việc xuất ảnh (ảnh/buổi chụp) | ✓ | ✓ | ✗ |
| Xem trạng thái việc xuất | ✓ | ✓ | ✓ |
| Xem công thức xuất, trạng thái việc xuất và tải ZIP bản xuất | ✓ | ✓ | ✓ |
| Tạo/sửa/xoá công thức xuất, xếp lượt xuất theo công thức | ✓ | ✓ | ✗ |
| Xem sổ khách hàng (danh sách, chi tiết, buổi chụp của khách) | ✓ | ✓ | ✓ |
| Tạo/sửa/xoá khách, gắn/gỡ buổi chụp với khách | ✓ | ✓ | ✗ |
| Xem thành viên studio | ✓ | ✓ | ✓ |
| Tạo/thu hồi lời mời, đổi vai trò, xoá thành viên, chuyển quyền chủ | ✓ | ✗ | ✗ |

Giao dịch mua/gói, nơi lưu trữ, hồ sơ giao ảnh và tài khoản cá nhân vẫn theo từng
tài khoản; không chia sẻ qua studio. Khi thành viên tải ảnh lên, kho file dùng lựa
chọn nơi lưu của tài khoản gốc và tiền tố `users/<ownerID>/`.

### Mã lỗi

- **Người ngoài studio** nhận `404 not_found` như tài nguyên không tồn tại — không
  lộ id hợp lệ hay dữ liệu của studio khác.
- **Thành viên thật nhưng vai trò không đủ** nhận `403 forbidden`
  (`protocol.ErrCodeForbidden`, mã đã có sẵn). Họ đã biết tài nguyên tồn tại trong
  studio nên 403 nói đúng lý do; không dùng 404 để tránh gây hiểu nhầm là mất dữ
  liệu.
- Vi phạm bất biến (xoá tài khoản gốc, xoá/hạ chủ cuối, nhận lời mời hết lượt hoặc
  đã ở studio khác) trả `409 conflict`; dữ liệu sai trả `400 invalid_input`.

### Một chỗ kiểm quyền

Toàn bộ kiểm quyền nằm ở `backend/internal/authz` (`Allowed`, `Authorizer`). Handler
API gọi `authorizeSession`, `authorizeImage`, `authorizeActive`; các package
`gallery`, `export` (kể cả công thức xuất và ZIP lượt xuất), `culling` nhận hook
`Resolve` để API kiểm quyền rồi trả về tài khoản gốc trước khi repo lọc dữ liệu. Mọi thao tác kho file dùng `ownerID` (chủ
studio) chứ không dùng người gọi, để file nằm đúng tiền tố `users/<ownerID>/`.

## Lời mời

1. Chủ studio gọi `POST /v1/studio/invites` với `role` (`editor` hoặc `viewer`),
   `expiresInDays` (mặc định 7, 1..30) và `maxUses` (mặc định 1, 1..100).
2. Server sinh token ngẫu nhiên 256 bit (base64url, 43 ký tự). **Chỉ lưu SHA-256 của
   token**; token thô trả đúng một lần cùng link
   `<PUBLIC_BASE_URL>/studio/invite/<token>` (không có `PUBLIC_BASE_URL` thì trả
   đường dẫn tương đối).
3. Người nhận đăng nhập rồi gửi `POST /v1/studio/invites/accept` với `token` (app
   tự tách token từ link, gồm cả deep link dạng `hfoto://studio/invite/<token>`).
4. Server tiêu một lượt và thêm thành viên trong cùng giao dịch; đã là thành viên
   của studio đó thì trả thành viên hiện có (idempotent, không tốn lượt).

Giới hạn và thu hồi:

- Tối đa 20 lời mời còn hiệu lực cho mỗi studio; tối đa 50 thành viên (tính cả
  tài khoản gốc).
- Thu hồi (`DELETE /v1/studio/invites/{id}`) idempotent, giữ nguyên thời điểm thu
  hồi lần đầu; lời mời đã thu hồi/hết hạn trả `404` khi nhận.
- Hết lượt dùng trả `409 conflict`.
- Hạn tốc độ nhận lời mời (bộ đếm trong bộ nhớ, cửa sổ 15 phút): tối đa 20 lượt
  mỗi địa chỉ người gọi và 30 lượt mỗi token; vượt trần trả `429 rate_limited` kèm
  `Retry-After`.

## Chuyển quyền chủ và bất biến

- `TransferStudioOwnership(studioOwnerID, actorID, targetID)` chạy nguyên tử: người
  nhận thành `owner`, người chuyển thành `editor`. Không có khoảnh khắc studio không
  có chủ.
- Không xoá được tài khoản gốc (`409`), nên dữ liệu không bị mồ côi.
- Không hạ/xoá chủ cuối cùng (`409`); chủ không tự đổi vai trò mình (dùng chuyển
  quyền chủ).
- Khi studio không còn thành viên nào khác ngoài tài khoản gốc và tài khoản gốc là
  chủ, dòng thành viên tường minh của tài khoản gốc được gỡ để trở về studio cá
  nhân.

## API

| Method | Đường dẫn | Quyền |
|---|---|---|
| GET | `/v1/studio` | thành viên (thêm `invites` cho chủ) |
| GET | `/v1/studio/members` | thành viên |
| PATCH | `/v1/studio/members/{userID}` | chủ |
| DELETE | `/v1/studio/members/{userID}` | chủ |
| POST | `/v1/studio/transfer-owner` | chủ |
| GET/POST | `/v1/studio/invites` | chủ |
| DELETE | `/v1/studio/invites/{inviteID}` | chủ |
| POST | `/v1/studio/invites/accept` | người dùng đã đăng nhập |

## Giới hạn đã biết

- Bộ đếm hạn tốc độ nhận lời mời nằm trong bộ nhớ tiến trình; nhiều bản sao server
  không chia sẻ bộ đếm (giống bộ đếm mật khẩu của album).
- Lời mời chưa gửi email; chủ studio gửi link thủ công.
- Đặt lại nơi lưu trữ, gói dung lượng và hồ sơ giao ảnh vẫn theo tài khoản cá nhân.
