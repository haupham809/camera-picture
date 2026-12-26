# Nhật ký hoạt động tài khoản

Chủ tài khoản xem được những thao tác quan trọng đã diễn ra trên tài khoản của mình:
đăng nhập, xác thực hai lớp, xoá dữ liệu, đổi nơi lưu và preset. Nhật ký nằm trong
`audit_events` (migration [0018_audit_log.sql](../backend/migrations/0018_audit_log.sql)),
ghi ở `backend/internal/audit`, đọc qua `GET /v1/audit`.

Tính năng này **chỉ đọc**: không có endpoint sửa hay xoá từng sự kiện. Xoá tài khoản
thì nhật ký của tài khoản đó đi theo (khoá ngoại `ON DELETE CASCADE`).

## Sự kiện được ghi

Mã hoạt động là chuỗi ổn định, không đổi sau khi phát hành; app dịch mã sang nhãn
tiếng Việt, mã lạ hiển thị nguyên văn.

| Mã | Khi nào | `targetKind` | `targetId` | Metadata |
|---|---|---|---|---|
| `auth.signup` | Đăng ký bằng email + mật khẩu thành công | `user` | id người dùng | — |
| `auth.signin` | Đăng nhập email + mật khẩu xong (có token) | `user` | id người dùng | — |
| `auth.signin_totp` | Đổi phiếu MFA + mã lấy phiên | `user` | id người dùng | `factor`: `totp` hoặc `backup_code` |
| `auth.signin_oidc` | Đăng nhập bằng Apple/Google thành công | `user` | id người dùng | `provider`: `apple` hoặc `google` |
| `auth.signout_everywhere` | Thu hồi mọi phiên | `user` | id người dùng | — |
| `auth.totp_enable` | Xác nhận mã, bật xác thực hai lớp | `user` | id người dùng | — |
| `auth.totp_disable` | Tắt xác thực hai lớp | `user` | id người dùng | — |
| `auth.totp_backup_codes` | Tạo lại mã dự phòng | `user` | id người dùng | — |
| `session.delete` | Xoá hẳn một buổi chụp | `session` | id buổi chụp | — |
| `image.delete` | Xoá mềm một ảnh | `image` | id ảnh | — |
| `preset.create` | Tạo preset màu | `preset` | id preset | `kind`: `lut` hoặc `basic` |
| `preset.delete` | Xoá mềm preset | `preset` | id preset | — |
| `storage.select` | Đổi nơi lưu ảnh | `storage` | tên nhà cung cấp (`device`, `managed`, `google_drive`, ...) | — |

Chỉ ghi khi thao tác **thành công**. Đăng nhập sai mật khẩu, nhập mã TOTP sai, hay
đăng nhập mới đi tới bước hỏi mã (chưa có token) đều không tạo sự kiện.

## Những gì KHÔNG được ghi

Nguyên tắc: nhật ký chứa **id và loại**, không chứa nội dung hay bí mật. Cụ thể:

- **Không bao giờ ghi:** mật khẩu, mã TOTP, mã dự phòng, ticket MFA, token phiên,
  ID token Apple/Google, bí mật TOTP, khoá mã hoá.
- **Không ghi dữ liệu người dùng nhập:** email, tên, tên buổi chụp, tên khách, tên
  preset, ghi chú. Chỉ có id do server cấp.
- **Không ghi nội dung ảnh** hay metadata EXIF; ảnh vẫn nằm trên thẻ (ADR 0001).
- **Không ghi:** đọc dữ liệu, đồng bộ ảnh, chấm sao/gắn cờ, chỉnh màu, xuất ảnh, tạo
  link album cho khách, tải lên/tải xuống, đăng xuất một thiết bị (`POST /v1/auth/signout`),
  địa chỉ IP hay thiết bị.
- **Tạo/thu hồi link album cho khách** chưa được ghi vì handler nằm ở package
  `internal/gallery` chứ không ở `internal/api`; nếu sau này cần, nối qua callback
  trong `gallery.Deps` thay vì chọc vào package đó.

Metadata đi qua **danh sách trắng** `audit.SanitizeMetadata`: chỉ ba khoá `provider`,
`factor`, `kind` được lưu; mọi khoá khác bị bỏ, giá trị bị cắt còn tối đa 64 ký tự và
bỏ giá trị rỗng hoặc chứa ký tự điều khiển. Nhờ vậy một lời gọi quên kiểm tra cũng
không thể vô tình ghi email hay token xuống kho.

## Chính sách lỗi: ghi nhật ký không bao giờ làm hỏng thao tác

`audit.Service.Record` không trả lỗi và không panic:

- Chưa cấu hình `audit.Service` hoặc repo `nil` → ghi cảnh báo, đi tiếp.
- `repo.Add` lỗi (Postgres chết, khoá ngoại, mất kết nối) → ghi cảnh báo kèm mã hoạt
  động và lỗi, đi tiếp. Người dùng vẫn đăng nhập được, vẫn xoá được ảnh.
- Thiếu `userID` → bỏ qua và cảnh báo, không tạo sự kiện mồ côi.

Đánh đổi có chủ ý: khi kho nhật ký lỗi thì **có thể mất sự kiện** của thao tác đó.
Không có hàng đợi ghi lại, và thao tác người dùng quan trọng hơn bằng chứng kiểm tra.
Cảnh báo trong log máy chủ là tín hiệu để vận hành xử lý.

Chiều đọc thì ngược lại: `GET /v1/audit` trả lỗi thật (500) nếu không đọc được; máy
chủ chưa gắn `audit.Service` trả `501 not_configured`.

## Hợp đồng đọc nhật ký

```
GET /v1/audit?limit=50&before=<con trỏ>
Authorization: Bearer <token phiên>
```

- Yêu cầu xác thực. **Chỉ trả sự kiện của chính người gọi** — lọc theo `user_id` ngay
  trong truy vấn, không có đường đọc của người khác kể cả khi đoán đúng id hay dùng
  con trỏ của người khác.
- Thứ tự **mới nhất trước**: `(created_at DESC, id DESC)`. Bộ đôi `(created_at, id)` là
  khoá toàn phần nên hai hoạt động trùng thời điểm không lặp hay bị bỏ sót ở ranh giới trang.
- `limit`: mặc định **50**, trần **100**. Thiếu/rỗng → 50; lớn hơn 100 bị kẹp về 100;
  không phải số nguyên hoặc âm → `400 invalid_input`.
- `before`: con trỏ mờ do máy chủ cấp ở trường `nextBefore` của trang trước (base64 của
  `thời điểm RFC3339Nano | id`). Chỉ trả các sự kiện **cũ hơn** con trỏ. Con trỏ hỏng,
  thiếu phần, sai định dạng giờ, hoặc id không hợp lệ với kho Postgres → `400 invalid_input`.
  App không được tự dựng hay phân tích con trỏ.
- Phản hồi:
  ```json
  {
    "events": [
      {
        "id": "…uuid…",
        "userId": "…uuid…",
        "action": "auth.signin",
        "targetKind": "user",
        "targetId": "…uuid…",
        "metadata": { "provider": "google" },
        "createdAt": "2026-12-25T09:00:00Z"
      }
    ],
    "nextBefore": "…"
  }
  ```
  `events` luôn là mảng (`[]` khi rỗng, không bao giờ `null`). `nextBefore` chỉ có khi
  trang đầy (có thể còn nữa); vắng nghĩa là đã hết. Trang vừa khít có thể tốn thêm một
  lượt gọi trả về rỗng — rẻ hơn bỏ sót. Response có `Cache-Control: no-store`.
- Lỗi trả theo mã chung của API: `401 unauthorized`, `400 invalid_input`,
  `501 not_configured`, `500 internal`.

## Migration

`0018_audit_log.sql` tạo bảng `audit_events`:

```sql
CREATE TABLE audit_events (
    id          uuid PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    action      text NOT NULL,
    target_kind text NOT NULL DEFAULT '',
    target_id   text NOT NULL DEFAULT '',
    metadata    jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at  timestamptz NOT NULL
);
CREATE INDEX audit_events_user_time ON audit_events (user_id, created_at DESC, id DESC);
```

Chỉ mục khớp đúng truy vấn đọc (lọc chủ, mới nhất trước, phân trang theo bộ đôi).
Migration chạy tự động lúc khởi động như các migration khác; thiếu `DATABASE_URL` thì
API dùng kho trong bộ nhớ (mất khi tắt).

## Phía app

Mở **Cài đặt** (`StorageScreen`), phần **NHẬT KÝ HOẠT ĐỘNG** hiện sau mục xác thực hai lớp:

- `mobile/src/state/audit.ts`: bảng nhãn tiếng Việt (`auditLabel`), dòng phụ
  (`auditDetail`), định dạng `HH:mm dd/mm/yyyy` (`formatAuditTime`) và `AuditLog` tải
  theo trang (`reload`, `loadMore`, chống nhân đôi id, bỏ kết quả cũ về muộn).
- `mobile/src/screens/AuditSection.tsx`: phần trình bày, nút **Tải thêm**, trạng thái
  rỗng và trạng thái lỗi + **Thử lại**. Máy chủ trả 404/501 thì ẩn cả phần.
- `ApiClient.listAudit({ limit, before })` gọi `GET /v1/audit`.
- Cài đặt mở lại thì tải lại trang đầu để thao tác vừa làm (đổi nơi lưu, bật TOTP) có mặt.

## Kiểm thử

- `backend/internal/audit/audittest/conformance.go`: bộ tuân thủ dùng chung cho kho
  bộ nhớ (`audit/memrepo_test.go`) và Postgres (`store/pg/audit_test.go`) — thứ tự,
  trùng giờ, phân trang không lặp/sót, giới hạn trang, cách ly người dùng, ghi song song.
- `backend/internal/api/audit_http_test.go`: ghi nhận đủ hành động qua HTTP (gồm TOTP,
  OIDC, preset, xoá ảnh/buổi chụp, đổi nơi lưu), phân trang, cách ly, kiểm tra đầu vào,
  kho nhật ký lỗi/chưa cấu hình không làm hỏng thao tác, không lọt bí mật hay chữ người
  dùng nhập.
- `preview/audit-test.ts`: nhãn, định dạng giờ, trạng thái tải theo trang, URL client.
