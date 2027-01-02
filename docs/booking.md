# Đặt lịch chụp & cọc VietQR

Studio cấu hình gói dịch vụ và tạo link công khai `/book/{token}`. Khách chọn gói,
ngày giờ mong muốn (hoặc **khung giờ còn trống** khi studio bật lịch làm việc — xem
[docs/booking-availability.md](booking-availability.md)), để lại tên + số điện
thoại (+ email, ghi chú) rồi gửi yêu cầu; khách nhận **mã yêu cầu** (`BK-XXXXXXXX`),
thông tin chuyển khoản và **mã VietQR** (EMVCo / Napas 247) cho tiền cọc. Studio
xem yêu cầu, xác nhận, tự đánh dấu đã nhận cọc, huỷ/hoàn tất, và **tạo khách hàng +
buổi chụp** từ yêu cầu để đưa vào sổ khách (TN-06).

> **Giới hạn trung thực.** Mặc định link chạy chế độ tự do (như TN-22): khách chỉ
> nêu ngày giờ *mong muốn*, studio tự xem và xác nhận. Khi studio bật chế độ chọn
> khung (TN-25), khách thấy khung còn trống theo lịch tuần + ngày nghỉ, sức chứa và
> thời gian giữ chỗ, server giữ chỗ nguyên tử; nhưng đây vẫn **không phải hệ thống
> lịch chuyên dụng**: không đồng bộ Google Calendar, không nhắc hẹn, không gửi
> email/SMS. App **không tự đối soát ngân hàng** (chưa nối TN-20), **không hoàn tiền
> tự động**, **chưa tích hợp cổng thanh toán**; studio tự gửi link (sao chép từ Cài
> đặt) và tự liên hệ khách. Xác nhận đã nhận cọc là thao tác thủ công.

## Mô hình dữ liệu (migration `0052_booking_deposit.sql` + `0053_booking_availability.sql`)

TN-22 thêm các bảng mới:

| Bảng | Ý nghĩa |
|---|---|
| `booking_settings` | Một dòng mỗi chủ studio: `bank_bin` (BIN Napas 6 chữ số), `bank_account` (6..19 chữ số), `bank_account_name`, `message` (≤ 300 ký tự), `updated_at`. |
| `booking_packages` | Gói dịch vụ: tên (≤ 80), mô tả (≤ 500), `duration_minutes` 15..1440, `price_vnd` 0..100.000.000, `deposit_vnd` 0..giá, `active`. Không có giá mặc định trong mã. |
| `booking_links` | Link đặt lịch: tiêu đề tuỳ chọn (≤ 120), **`token_hash` SHA-256** (token thô 256 bit chỉ trả đúng một lần lúc tạo), `enabled`, `expires_at`, `revoked_at`. |
| `booking_requests` | Yêu cầu đặt lịch: mã `BK-XXXXXXXX` duy nhất, `link_id`, `idempotency_key` (duy nhất trong link), **bản chụp gói** (tên/mô tả/thời lượng/giá/cọc), liên hệ khách, `desired_date` + `desired_time` (`HH:MM` hoặc rỗng), `status`, `deposit_paid`/`deposit_paid_at`/`deposit_reference`, `history` JSONB, `client_id`/`session_id` (`ON DELETE SET NULL`), `created_at`, `updated_at`. **Không lưu IP.** |

TN-25 thêm `booking_availability` (lịch studio), `booking_working_hours` (khung
làm việc theo thứ), `booking_blackouts` (ngày/khung giờ nghỉ) và bốn cột nullable
trên `booking_requests` (`slot_start`, `slot_end`, `slot_timezone`,
`hold_expires_at`); chi tiết ở [docs/booking-availability.md](booking-availability.md).
Yêu cầu cũ giữ nguyên và vẫn là yêu cầu tự do.

Xoá link xoá yêu cầu của link (`ON DELETE CASCADE`); xoá tài khoản xoá toàn bộ bảng
trên; xoá gói chỉ gỡ `package_id` (`SET NULL`) vì yêu cầu đã có bản chụp. Xoá khách
hoặc buổi chụp chỉ gỡ liên kết trên yêu cầu, không xoá yêu cầu. Bộ đếm chống spam
nằm trong bộ nhớ tiến trình (không ghi DB, nhiều bản sao server không chia sẻ).

## Trạng thái yêu cầu

```
pending ──► confirmed ──► completed
   │             │
   └─────────────┴────────► cancelled
```

- `pending → confirmed | cancelled`; `confirmed → completed | cancelled`; `cancelled`
  và `completed` là trạng thái cuối. Cùng trạng thái là idempotent (không đổi gì).
- Chuyển sai trả `409 booking_state`; trạng thái lạ `400 invalid_input`.
- **Huỷ yêu cầu không xoá khách hàng hay buổi chụp đã tạo tự động**; liên kết
  `clientId`/`sessionId` trên yêu cầu vẫn còn. Yêu cầu đã huỷ mà *chưa* tạo
  khách/buổi thì không tạo được nữa (`409 booking_state`), nhưng yêu cầu đã tạo
  rồi thì bấm lại vẫn trả nguyên khách/buổi cũ (idempotent).

## Luồng khách (`/book/{token}`)

1. `GET /book/{token}` trả trang HTML riêng (vi/en theo `Accept-Language`; JS +
   CSS nhúng cùng cơ chế **CSP hash + Trusted Types**, không `innerHTML`, không
   script/style ngoài). Link sai, hết hạn, đã thu hồi hoặc đang tắt đều trả **cùng
   một trang 404**; mọi API dưới `/book/` cũng trả `404 not_found` giống hệt nhau.
2. `GET /book/{token}/info` trả tiêu đề link, lời nhắn, thông tin ngân hàng, các
   gói đang bật (trường `active`) và `slots: {enabled, timezone, daysAhead,
   holdHours, stepMinutes}`.
3. Trang sinh khoá idempotency ngẫu nhiên 32 hex cho một lượt gửi; khách chọn gói,
   ngày (bắt buộc, không quá khứ, không xa quá 365 ngày), giờ (`HH:MM`, không bắt
   buộc), nhập tên + số điện thoại (bắt buộc), email (tuỳ chọn), ghi chú, bấm gửi
   `POST /book/{token}/requests`. Khi studio bật chế độ chọn khung, trang gọi
   `GET /book/{token}/slots?packageId=…` để liệt kê khung còn trống trong
   `daysAhead` ngày theo múi giờ studio (ghi rõ giờ địa phương + tên múi giờ), ẩn
   ô ngày/giờ và gửi `slotStart` (RFC3339) thay cho `desiredDate`/`desiredTime`.
4. Máy chủ kiểm chặt, chụp gói vào yêu cầu và lưu trong giao dịch có khoá link
   (chế độ khung còn khoá studio và kiểm sức chứa: xem docs/booking-availability.md).
   Trả `201` (gửi lại cùng khoá: `200` cùng yêu cầu) gồm mã yêu cầu, trạng thái,
   khung giờ + trạng thái giữ chỗ nếu có và **payment** khi tiền cọc > 0: ngân
   hàng, số tài khoản, tên chủ tài khoản, số tiền = cọc, nội dung = mã yêu cầu,
   chuỗi VietQR và ma trận QR để vẽ bằng canvas. **Tiền cọc = 0 thì không có
   payment/VietQR.**
5. Trang hiện mã yêu cầu + QR + thông tin chuyển khoản (kèm khung giờ + hạn giữ
   chỗ nếu có) và lưu mã vào `localStorage` của trình duyệt đó; khách tra cứu lại
   bằng mã qua `GET /book/{token}/requests/{code}` (yêu cầu đã huỷ hoặc tiền cọc 0
   thì không trả payment). Khách không có nút “đã chuyển khoản”: studio tự xác nhận.

### Chống spam

- Thân JSON tối đa 16 KB, trường lạ bị từ chối (`DisallowUnknownFields`).
- Tên ≤ 80, SĐT hợp lệ 7..15 chữ số sau khi bỏ khoảng trắng/dấu, email ≤ 254 và
  đúng dạng, ghi chú ≤ 500, ngày/giờ đúng dạng; gói phải tồn tại và đang bật.
- Rate limit trong bộ nhớ theo **link + địa chỉ (đã băm)**: 20 lượt tạo yêu cầu và
  120 lượt tra cứu mỗi 15 phút → `429 rate_limited` kèm `Retry-After`.
- Giới hạn theo link: tối đa 500 yêu cầu tổng và 30 yêu cầu đang mở
  (`pending`/`confirmed`) trong cùng ngày UTC → `429 rate_limited` (`Retry-After`).
- Khoá idempotency bắt buộc (8..64 ký tự `A-Za-z0-9_-`); bấm trùng/gửi lại cùng khoá
  trả lại đúng yêu cầu cũ.

## Luồng studio (Cài đặt → Đặt lịch chụp)

| Method | Đường dẫn | Quyền | Ghi chú |
|---|---|---|---|
| GET | `/v1/me/booking/settings` | xem | Luôn 200; chưa đặt trả rỗng |
| PUT | `/v1/me/booking/settings` | quản lý | Kiểm BIN/số tài khoản; có một trường ngân hàng thì phải đủ ba |
| GET | `/v1/me/booking/availability` | xem | Lịch làm việc + khoảng giờ + ngày nghỉ; luôn 200, chưa đặt trả mặc định (chế độ tự do) |
| PUT | `/v1/me/booking/availability` | quản lý | Ghi đè toàn bộ lịch; kiểm múi giờ IANA, bước giờ, sức chứa, giữ chỗ, ngày nhận trước, khung giờ không chồng nhau, blackout (docs/booking-availability.md) |
| GET | `/v1/booking/packages` | xem | Kể cả gói đang tắt |
| POST | `/v1/booking/packages` | quản lý | `201`; gói bật có cọc > 0 cần thông tin ngân hàng |
| PUT | `/v1/booking/packages/{packageID}` | quản lý | Thay toàn bộ |
| DELETE | `/v1/booking/packages/{packageID}` | quản lý | `204`; yêu cầu cũ giữ bản chụp |
| GET | `/v1/booking/links` | xem | Không bao giờ trả token/token hash |
| POST | `/v1/booking/links` | quản lý | `{title?, expiresInDays?, enabled?}` → `201` kèm `url` + `token` (một lần) |
| PATCH | `/v1/booking/links/{linkID}` | quản lý | `{title?, enabled?}` bật/tắt |
| DELETE | `/v1/booking/links/{linkID}` | quản lý | Thu hồi idempotent, giữ thời điểm đầu |
| GET | `/v1/booking/requests?linkId=&clientId=&sessionId=` | xem | Mới nhất trước |
| GET | `/v1/booking/requests/{requestID}` | xem | Chi tiết + lịch sử |
| POST | `/v1/booking/requests/{requestID}/status` | quản lý | `{"status"}`; cùng trạng thái idempotent |
| PUT | `/v1/booking/requests/{requestID}/deposit` | quản lý | `{"paid":bool,"reference"?}`; thủ công, idempotent, giữ thời điểm đầu |
| POST | `/v1/booking/requests/{requestID}/convert` | quản lý | Tạo khách + buổi chụp, idempotent |

Authz dùng chung lớp studio (`internal/authz` qua `Resolve` của API): owner/editor
quản lý, viewer chỉ đọc, thành viên thiếu quyền `403 forbidden`, người ngoài và id
không tồn tại `404 not_found`. Tài nguyên luôn thuộc studio đang thao tác.

### Tạo khách + buổi chụp từ yêu cầu (`convert`)

- Trong **một giao dịch** khoá dòng yêu cầu: nếu đã có `client_id`/`session_id` thì
  trả nguyên khách/buổi cũ (`created: false`) — bấm lại hoặc gọi song song không
  nhân bản. Chưa có thì chèn vào đúng bảng `clients` + `sessions` của TN-06 (cùng
  chuẩn hoá `internal/clients`: tên/SĐT/email/ghi chú điền sẵn từ yêu cầu; tên buổi
  chụp `<tên gói> · <tên khách>`; yêu cầu theo khung thì **ngày chụp = `slot_start`**
  (UTC); yêu cầu tự do giữ **ngày mong muốn + giờ nếu có**, hiểu theo UTC), rồi ghi
  `client_id`/`session_id` vào yêu cầu.
- Liên kết hai chiều: yêu cầu trả `clientId`/`sessionId`; sổ khách (`GET
  /v1/clients/{id}`, `/sessions`) và lọc `GET /v1/booking/requests?clientId=…` /
  `?sessionId=…` tìm lại được từ phía khách/buổi chụp.
- Trạng thái yêu cầu không tự đổi khi tạo khách/buổi; studio tự xác nhận.
- Huỷ yêu cầu sau đó không xoá khách/buổi.

## VietQR cọc

Dùng chung gói `backend/internal/vietqr` (tách từ phần TN-18 đã làm, không đổi
hành vi TN-18): TLV EMVCo/Napas 247 với `00=01`, `01=12`, khối `38`
(`A000000727`, BIN 6 chữ số + số tài khoản, `QRIBFTTA`), `53=704` (VND), `54`=tiền
cọc, `58=VN`, `59`=tên chủ tài khoản ASCII hoa ≤ 25 ký tự, `62.05`=mã yêu cầu,
CRC-16/CCITT-FALSE ở `63`. Ma trận QR ISO/IEC 18004 sinh trong Go (byte mode, mức
M), trang khách vẽ bằng canvas; không thêm thư viện, không gọi dịch vụ ngoài.
Chưa quét thử bằng app ngân hàng thật; test chỉ kiểm cấu trúc TLV, CRC, ma trận.

## Quyền riêng tư

`backend/internal/legal/web/privacy.html` nêu các bảng mới (mục 1 và mục 3) và
`legal_test.go` buộc chính sách nhắc mọi bảng; `store/pg/account_export.go` xuất
`bookingSettings`, `bookingAvailability`, `bookingWorkingHours`, `bookingBlackouts`,
`bookingPackages`, `bookingLinks` (không có token hash), `bookingRequests` (kèm
khung giờ + hạn giữ chỗ); xoá tài khoản xoá theo `ON DELETE CASCADE`. Không lưu IP.

## Giới hạn đã biết

- Chế độ tự do (mặc định) vẫn không chống trùng giờ: studio tự quyết. Chế độ chọn
  khung (TN-25) chỉ quản lý lịch tuần cố định + ngày nghỉ + sức chứa theo một múi
  giờ studio, không phải hệ thống lịch chuyên dụng; không đồng bộ Google Calendar,
  không nhắc hẹn, không chia sẻ bộ đếm hạn tốc độ hay khoá giữa nhiều tiến trình
  ngoài cơ sở dữ liệu (khoá giữ chỗ nằm trong Postgres nên nhiều bản sao dùng chung
  một DB vẫn đúng; bộ đếm rate limit mới là trong bộ nhớ).
- Yêu cầu tự do cũ không chiếm sức chứa khung giờ; xác nhận yêu cầu chờ đã hết hạn
  giữ chỗ có thể bị từ chối `slot_full` nếu khung đã kín.
- Không tự đối soát ngân hàng/webhook, không hoàn tiền tự động, chưa nối TN-20.
- Chưa gửi email/SMS nhắc hẹn hay thông báo trạng thái cho khách.
- Rate limit nằm trong bộ nhớ một tiến trình; nhiều bản sao không chia sẻ.
- Ngày/giờ mong muốn của yêu cầu tự do lưu không kèm múi giờ (hiểu là giờ studio
  tự đọc); yêu cầu theo khung lưu thời điểm UTC + múi giờ studio, buổi chụp tạo ra
  dùng đúng `slot_start`.
- Chưa quét VietQR bằng app ngân hàng thật trong CI.
