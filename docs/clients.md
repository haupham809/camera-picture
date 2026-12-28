# Sổ khách hàng

Mỗi nhiếp ảnh gia có một sổ khách riêng: tên, điện thoại, email, ghi chú, và các
buổi chụp đã gắn với khách đó. Tên khách trên buổi chụp cũ (chữ tự do) vẫn được
giữ nguyên — tính năng mới là **tuỳ chọn additive**, không phá buổi chụp hay app
đã cài.

## Mô hình dữ liệu

Bảng `clients` (migration `0046_clients.sql`):

| Cột | Ý nghĩa |
|---|---|
| `id` | UUID do server cấp |
| `user_id` | chủ sổ; `ON DELETE CASCADE` theo `users` |
| `name` | bắt buộc, tối đa 120 ký tự sau khi gộp khoảng trắng |
| `phone` | có thể rỗng; lưu dạng gọn (bỏ khoảng trắng, `.`, `-`, `(`, `)`) |
| `email` | có thể rỗng; chữ thường |
| `note` | có thể rỗng; văn bản thuần, tối đa 2000 ký tự |
| `created_at`, `updated_at` | thời điểm tạo/sửa |

Buổi chụp có thêm cột `sessions.client_id` trỏ tới `clients(id) ON DELETE SET NULL`
và chỉ mục `sessions_client`. `sessions.client_name` vẫn tồn tại như trước:

- Buổi chưa gắn khách: `client_id` rỗng, `client_name` là tên tự do người dùng gõ.
- Buổi gắn khách: `client_id` trỏ tới khách; `client_name` giữ tên khách (đồng bộ
  khi gắn và khi sửa tên khách) để tìm kiếm/danh sách buổi chụp cũ vẫn hoạt động.
- Ghi chú, điện thoại, email chỉ nằm trong `clients`; giao diện vẽ chúng bằng
  component `Text` thuần, không render HTML.

## Chuẩn hoá và kiểm tra

Luật nằm ở `backend/internal/clients` và chạy trước khi lưu (app có bản kiểm tra
nhẹ hơn để báo lỗi tại chỗ):

- Tên: bỏ khoảng trắng đầu/cuối, gộp khoảng trắng giữa, 1–120 ký tự.
- Điện thoại: nhận số quốc tế và cách ghi Việt Nam phổ biến (`+84 912 345 678`,
  `0912.345.678`, `090-123-4567`, `(028) 3822 1234`). Chỉ cho chữ số và `+ - . ( )`;
  `+` chỉ đứng đầu; sau khi bỏ dấu ngăn phải có 7–15 chữ số. Không tự đổi `+84`
  thành `0` hay ngược lại.
- Email: chữ thường, tối đa 254 ký tự, phải có tên miền có dấu chấm.
- Ghi chú: giữ xuống dòng, bỏ khoảng trắng hai đầu, tối đa 2000 ký tự; từ chối
  ký tự điều khiển/NUL.
- Không cắt hoặc escape HTML: dữ liệu là văn bản thuần; API luôn trả JSON và header
  `X-Content-Type-Options: nosniff`, còn màn hình chỉ dùng `Text`.

## API

Mọi route đều cần xác thực và đi qua **lớp phân quyền studio** (`internal/authz`) như
mọi tài nguyên khác: owner/editor đọc và ghi (tạo/sửa/xoá khách, gắn/gỡ buổi), viewer
chỉ đọc (danh sách, chi tiết, buổi chụp của khách), thành viên thiếu vai trò nhận `403
forbidden`, người ngoài studio và id không tồn tại nhận cùng một `404 not_found`. Khách
do thành viên tạo thuộc **chủ studio** (`clients.user_id`), không thuộc tài khoản cá
nhân của người tạo; khách và buổi chụp gắn nhau phải cùng một studio. Ma trận đầy đủ ở
[docs/studio-team.md](studio-team.md).

```
GET    /v1/clients?q=&limit=&before=      danh sách/tìm (tên, SĐT, email, ghi chú)
POST   /v1/clients                        {name, phone, email, note} -> 201
GET    /v1/clients/{clientID}             chi tiết
PATCH  /v1/clients/{clientID}             sửa; trường vắng giữ nguyên, gửi "" để xoá (PUT cùng nghĩa)
DELETE /v1/clients/{clientID}             204; buổi chụp vẫn còn, chỉ gỡ liên kết
GET    /v1/clients/{clientID}/sessions    các buổi chụp của khách, mới nhất trước
PUT    /v1/clients/{clientID}/sessions/{sessionID}      gắn buổi vào khách
DELETE /v1/clients/{clientID}/sessions/{sessionID}      gỡ buổi (204, gọi lại vẫn 204)
```

API buổi chụp chỉ thêm trường tuỳ chọn, không đổi hình dạng cũ:

- `POST /v1/sessions` nhận thêm `clientId`; nếu có thì buổi gắn khách đó và lấy tên
  khách từ sổ. Không có `clientId` thì như cũ (`clientName` tự do).
- `PATCH /v1/sessions/{id}` nhận thêm `clientId`:
  - vắng mặt: giữ liên kết hiện có;
  - `""`: gỡ liên kết, dùng `clientName` tự do gửi kèm;
  - id khách của chính mình: gắn khách, tên lấy theo sổ.
- Response `Session` có thêm `ClientID` (bỏ trống khi rỗng) và app cũ vẫn đọc được các trường cũ.

Tìm kiếm không phân biệt hoa thường/dấu, mỗi từ có thể khớp ở bất kỳ cột nào
(giống `q` của danh sách buổi chụp), tối đa 200 byte từ khoá. Phân trang bằng con
trỏ mờ `(created_at, id)`.

## Backfill tên khách cũ: không gộp theo tên

Migration `0046_clients.sql` chuyển mỗi buổi chụp cũ có `client_name` (sau khi bỏ
khoảng trắng) khác rỗng thành **một khách riêng**, rồi nối đúng buổi đó vào khách
vừa tạo. Hai buổi cùng ghi "Chị Lan" tạo ra **hai** khách khác nhau.

Vì sao không gộp theo tên: `client_name` chỉ là chữ gõ tay, không có mã định danh,
và trùng tên là chuyện rất bình thường. Gộp nhầm hai người khác nhau thì sửa tên,
xoá hay xem lịch sử một khách sẽ đụng nhầm người kia; còn tạo dư một khách thì
người dùng thấy và tự gộp lại được. Không có cách nào phân biệt hai người trùng tên
từ dữ liệu cũ, nên chọn phía không làm hỏng dữ liệu.

Buổi có `client_name` NULL hoặc chỉ khoảng trắng không được tạo khách. `client_name`
cũ được giữ nguyên (không viết lại), nên app phiên bản cũ vẫn thấy như trước.

## Xoá khách

`DELETE /v1/clients/{id}` xoá dòng `clients`; khoá ngoại `sessions.client_id` là
`ON DELETE SET NULL` nên:

- Không buổi chụp, ảnh, chỉnh sửa hay link album nào bị xoá.
- Các buổi đã gắn mất `ClientID` nhưng giữ `ClientName` như tên chữ tự do; tìm kiếm
  buổi chụp vẫn thấy tên cũ.
- Xoá tài khoản (`users`) thì `clients` đi theo `ON DELETE CASCADE`; bảng `clients`
  có trong file tải dữ liệu cá nhân (`/v1/me/export`) và trong chính sách quyền
  riêng tư (`backend/internal/legal/web/privacy.html`).

## Điện thoại

- `SessionsScreen` có nút **Khách** mở `ClientsScreen`; form tạo/sửa buổi dùng
  `ClientChooser` để chọn khách trong sổ, tạo khách mới ngay tại đó, hoặc vẫn nhập
  tên tự do như cũ.
- `ClientsScreen` tìm/tạo khách; `ClientDetailScreen` xem/sửa tên, điện thoại, email,
  ghi chú, danh sách buổi chụp của khách, gỡ từng buổi và xoá khách (có cảnh báo
  rằng buổi chụp không bị xoá). Cài đặt cũng có lối vào sổ khách.
- Logic tải/tìm/tạo/sửa/xoá và chi tiết khách nằm ở `mobile/src/state/clientBook.ts`,
  kiểm thử được trong Node (`preview/clients-test.ts`).
