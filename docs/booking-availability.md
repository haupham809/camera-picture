# Lịch làm việc, khung giờ trống & giữ chỗ đặt lịch (TN-25)

Mở rộng đặt lịch chụp (TN-22) để studio khai báo lịch làm việc theo tuần, ngày
nghỉ, sức chứa và thời gian giữ chỗ; khách chọn đúng **khung giờ còn trống**
theo múi giờ studio và server giữ chỗ nguyên tử. Đặt lịch tự do (flexible) như
TN-22 vẫn là mặc định và vẫn chạy nguyên vẹn.

> **Giới hạn trung thực.** Đây không phải hệ thống lịch chuyên dụng: **không
> đồng bộ Google Calendar/CalDAV**, **không gửi email/SMS nhắc hẹn hay thông
> báo trạng thái**, **không tự đối soát ngân hàng**, chỉ một tiến trình server
> giữ bộ đếm hạn tốc độ (nhiều bản sao không chia sẻ), và lịch chỉ là các khung
> giờ cố định theo tuần chứ không phải hệ thống đặt chỗ tổng quát nhiều tài
> nguyên. Không có cron dọn dữ liệu: hạn giữ chỗ được tính động theo thời điểm.

## Mô hình dữ liệu (migration `0053_booking_availability.sql`)

Migration additive, không sửa bảng cũ ngoài việc thêm cột nullable/mặc định:

| Bảng / cột | Ý nghĩa |
|---|---|
| `booking_availability` | Một dòng mỗi studio: `timezone` (IANA, mặc định `Asia/Ho_Chi_Minh`, validate bằng `time.LoadLocation`; `time/tzdata` nhúng vào binary), `step_minutes` (bước giờ, bội của 15, 15..240; ví dụ 30/60/90), `capacity` (số yêu cầu đồng thời mỗi khung, 1..20), `hold_hours` (giữ chỗ yêu cầu chờ, 1..168, mặc định 24), `days_ahead` (số ngày tới hiện khung, 1..60, mặc định 14), `slots_enabled` (mặc định `false`), `updated_at`. |
| `booking_working_hours` | Nhiều khoảng/ngày: `weekday` ISO 1 = thứ Hai … 7 = Chủ nhật, `start_minute`/`end_minute` (phút trong ngày, 0..1440). Tối đa 50 khoảng/tuần; các khoảng cùng ngày không được chồng nhau. |
| `booking_blackouts` | Ngày hoặc khung giờ nghỉ theo múi giờ studio: `day`, `start_minute`/`end_minute` (NULL = nghỉ cả ngày), `reason` (≤ 120 ký tự, tuỳ chọn). Tối đa 200. |
| `booking_requests.slot_start` / `slot_end` / `slot_timezone` / `hold_expires_at` | Khung giờ khách chọn (UTC), múi giờ studio lúc đặt, hạn giữ chỗ của yêu cầu chờ xác nhận. Yêu cầu cũ và yêu cầu tự do để NULL (`slot_timezone` = `''`), tiếp tục chạy như TN-22. |

Không thêm dữ liệu cá nhân mới của khách. Lịch làm việc, ngày nghỉ và cột mới
trên yêu cầu được xuất trong file dữ liệu cá nhân (`bookingAvailability`,
`bookingWorkingHours`, `bookingBlackouts`, `bookingRequests`) và xoá theo tài
khoản nhờ khoá ngoại `ON DELETE CASCADE`; `privacy.html` + `legal_test.go` nêu
các bảng mới.

## Chế độ tự do (flexible) và chế độ chọn khung (slots)

- `slots_enabled = false` (mặc định, kể cả khi chưa có dòng cấu hình): mọi link
  của studio chạy đúng như TN-22 — khách nhập ngày/giờ mong muốn (`desiredDate`
  + `desiredTime`), server không kiểm lịch, không giữ chỗ, không đếm sức chứa.
  Gửi `slotStart` trong chế độ này bị từ chối `invalid_input`.
- `slots_enabled = true`: **mọi link đang hoạt động của studio** chuyển sang chế
  độ chọn khung (cấu hình theo studio, không theo từng link). Khách phải gửi
  `slotStart` (RFC3339, UTC hoặc có offset); gửi thiếu bị `invalid_input`.
- Yêu cầu cũ (tạo trước khi bật hoặc ở chế độ tự do) vẫn giữ nguyên, xem/sửa
  trạng thái bình thường; chúng **không chiếm sức chứa** khung giờ vì không có
  `slot_start`. Studio tự đối chiếu nếu muốn.

## Sinh khung giờ

Với mỗi ngày địa phương trong `days_ahead` ngày kể từ hôm nay theo múi giờ
studio, mỗi khoảng làm việc của thứ đó:

1. Khung bắt đầu từ đầu khoảng làm việc, cộng dần `step_minutes` theo **thời gian
   thực** (qua DST giờ tường bị nhảy: ngày xuân thiếu giờ, ngày thu có giờ lặp với
   hai thời điểm UTC khác nhau).
2. Cả buổi (`duration_minutes` của gói) phải nằm trọn trong khoảng làm việc.
3. Bỏ khung bắt đầu trước thời điểm hiện tại.
4. Bỏ khung chồng lên blackout (cả ngày hoặc khoảng giờ, theo múi giờ studio).
5. Bỏ khung nếu số yêu cầu còn hiệu lực chồng lấn lên `[slot_start, slot_end)`
   đã đủ `capacity`.

Khung trả về kèm giờ địa phương của studio (`date`, `startTime`, `endTime`,
`weekday`) và thời điểm UTC (`start`, `end`) để khách gửi lại đúng khung.

## Giữ chỗ, sức chứa và đồng thời

- Yêu cầu theo khung (trạng thái `pending`) giữ chỗ đến
  `hold_expires_at = created_at + hold_hours`. **Hết hạn được tính động**: yêu cầu
  `pending` có `hold_expires_at <= now` không còn tính vào sức chứa và không chặn
  người khác đặt; không cần cron dọn.
- Khi studio xác nhận (`confirmed`), khung được giữ đến khi huỷ (`cancelled`) hoặc
  hoàn tất (`completed`), không phụ thuộc hạn giữ chỗ cũ. Huỷ/hoàn tất giải phóng
  khung.
- Yêu cầu tính vào sức chứa khi `status = 'confirmed'` hoặc (`status = 'pending'`
  và `hold_expires_at > now`). Hai khoảng chồng lấn nếu `a.start < b.end` và
  `a.end > b.start`.
- **Tranh khung cuối**: khi tạo yêu cầu theo khung, server kiểm lại lịch/blackout/
  quá khứ/quá `days_ahead` ngoài giao dịch, rồi trong giao dịch **khoá dòng studio**
  (`users ... FOR UPDATE` — khoá theo studio nên hai link khác nhau của cùng studio
  cũng xếp hàng), đếm yêu cầu còn hiệu lực chồng lấn, chỉ chèn nếu còn dưới
  `capacity`. Người thua nhận `409 slot_full` ("khung giờ đã đầy"); khung không
  thuộc lịch/blackout/quá khứ/quá hạn nhận `409 slot_unavailable`. Gửi lại cùng
  khoá idempotency trả yêu cầu cũ (`200`) kể cả khi khung đã đầy/hết hạn.
- Xác nhận yêu cầu chờ đã hết hạn giữ chỗ kiểm lại sức chứa trong cùng giao dịch
  (trừ chính nó): nếu khung đã bị người khác chiếm đủ thì trả `409 slot_full`;
  nếu còn chỗ thì xác nhận và giữ chỗ vĩnh viễn.
- Tạo khách + buổi chụp từ yêu cầu: `started_at` của buổi chụp = `slot_start`
  (đúng thời điểm UTC của khung). Yêu cầu tự do giữ cách cũ (ngày + giờ hiểu theo
  UTC).

## API

| Method | Đường dẫn | Quyền | Ghi chú |
|---|---|---|---|
| GET | `/v1/me/booking/availability` | xem | Luôn 200; chưa cấu hình trả mặc định (chế độ tự do). |
| PUT | `/v1/me/booking/availability` | quản lý | Ghi đè toàn bộ lịch + khoảng giờ + ngày nghỉ; trả ID mới cho từng khoảng/ngày nghỉ. |
| GET | `/book/{token}/info` | công khai | Thêm `slots: {enabled, timezone, daysAhead, holdHours, stepMinutes}`. |
| GET | `/book/{token}/slots?packageId={id}` | công khai | Khung còn trống cho gói trong `daysAhead` ngày; `enabled=false` thì `slots` rỗng. Hạn tốc độ 120 lượt/15 phút theo link + địa chỉ băm như tra cứu. |
| POST | `/book/{token}/requests` | công khai | Chế độ slots nhận `slotStart`; trả yêu cầu kèm `slotStart`, `slotEnd`, `slotTimezone`, `holdExpiresAt`, `holdExpiresLocal`, `holdState`. |

Payload yêu cầu phía studio và khách thêm `slotStart`, `slotEnd`,
`slotTimezone`, `holdExpiresAt`, `holdExpiresLocal` (giờ studio dạng
`YYYY-MM-DD HH:MM`) và `holdState` (`held` | `expired` | `confirmed` | `released`;
yêu cầu tự do không có). Mã lỗi mới, ổn định: `slot_full` (409), `slot_unavailable`
(409). Trang công khai map hai mã này sang câu vi/en trong `i18n.js` theo đúng
cơ chế TN-22.

PUT lịch kiểm: múi giờ IANA (không dùng `Local`), bước 15..240 bội 15, sức chứa
1..20, giữ chỗ 1..168 giờ, số ngày 1..60, tối đa 50 khoảng giờ/tuần (cùng ngày
không chồng nhau, kết thúc sau bắt đầu), tối đa 200 blackout (ngày `YYYY-MM-DD`,
khung giờ có đủ bắt đầu/kết thúc hoặc để trống cả hai cho cả ngày, lý do ≤ 120).
Mọi trường sai trả `400 invalid_input`; authz dùng chung lớp studio (owner/editor
quản lý, viewer chỉ đọc 403, người ngoài không thấy dữ liệu studio khác).

## Mobile

Khu “Đặt lịch chụp” trong Cài đặt có mục **Lịch làm việc & khung giờ**: bật/tắt
chế độ chọn khung cho link, múi giờ, bước giờ, sức chứa, giữ chỗ, số ngày nhận
đặt trước, thêm/xoá khoảng giờ theo từng thứ, thêm/xoá ngày/khung giờ nghỉ. Luật
kiểm trên máy khớp `ValidateAvailability` phía Go; máy chủ vẫn phán quyết cuối.
Danh sách yêu cầu hiện khung giờ đã chọn kèm múi giờ và trạng thái giữ chỗ. Toàn
bộ câu chữ qua `mobile/src/i18n/{vi,en}.ts`.

## Kiểm thử

- `backend/internal/booking/availability_test.go`: validate lịch, sinh khung theo
  thứ/nhiều khoảng/múi giờ, DST mùa xuân & mùa thu (`America/New_York`), quá khứ,
  blackout cả ngày/khoảng giờ, `days_ahead`, độ dài gói, sức chứa/chồng lấn.
- `availability_repo_test.go`: conformance memory + Postgres cho cấu hình lịch,
  `slot bookings`, `RequestByKey`, tranh khung cuối đồng thời (2 link cùng studio,
  `-race`), gửi lại cùng khoá khi đầy, xác nhận hết hạn kiểm lại sức chứa.
- `availability_http_test.go`: trang công khai vi/en + CSP hash + Trusted Types,
  chế độ tự do cũ vẫn chạy, các lý do `slot_unavailable`, tranh khung cuối qua
  HTTP, xác nhận giữ chỗ, huỷ mở lại, hết hạn mở lại, giờ buổi chụp đúng khung,
  múi giờ studio khác, hạn tốc độ `/slots`.
- `backend/internal/api/booking_http_test.go`: authz 4 vai trò cho cấu hình lịch.
- `preview/booking-test.ts`, `preview/english-test.ts`: luật kiểm + controller +
  API client + rules.js + SSR màn hình vi/en.
- `preview/itest.ts`: cấu hình lịch → trang liệt kê khung → blackout → hai khách
  tranh khung cuối → một thắng một `slot_full` → xác nhận → tạo khách/buổi đúng
  giờ → huỷ mở lại khung.
