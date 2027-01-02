# TN-25 — Lịch trống & giữ chỗ cho đặt lịch chụp

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/booking-availability` |
| Đợt | 8 — thương mại hoá |
| Migration được cấp | `0053_booking_availability.sql` |
| Vùng file chính | backend/internal/booking (Go + web), store/pg + memory, api, mobile BookingSection, preview tests |
| Pull request | [#60](https://github.com/haupham809/camera-picture/pull/60) |

## Vì sao

TN-22 cho khách ghi ngày giờ mong muốn tự do; studio vẫn phải tự đối chiếu lịch và có thể nhận hai
yêu cầu trùng giờ. Thêm lịch làm việc theo tuần + khung giờ + sức chứa + ngày nghỉ, khách chọn
đúng khung giờ còn trống, server giữ chỗ nguyên tử — đặt lịch mới dùng được thật ngoài tiệm.

## Phạm vi

- Studio cấu hình lịch: múi giờ (IANA, ví dụ `Asia/Ho_Chi_Minh`, validate; dùng `time.LoadLocation`
  — thêm `time/tzdata` nếu cần để chạy không phụ thuộc zoneinfo máy), khung làm việc theo thứ
  trong tuần (nhiều khoảng/ngày), độ dài bước giờ (ví dụ 30/60/90 phút), sức chứa mỗi khung giờ
  (số yêu cầu đồng thời), thời gian giữ chỗ cho yêu cầu chờ xác nhận (ví dụ mặc định 24 giờ), và
  ngày/khung giờ nghỉ (blackout). Giữ tương thích ngược: link cũ chế độ tự do (flexible) như TN-22;
  link chuyển sang chế độ chọn khung (slots) khi studio bật lịch cho link/studio — ghi rõ mô hình.
- Trang công khai `/book/{token}` (vi/en, CSP hash + Trusted Types, không innerHTML/script ngoài):
  khi bật chế độ khung giờ, hiển thị các khung giờ **còn trống** trong N ngày tới theo múi giờ
  studio (kèm tên múi giờ/giờ địa phương rõ ràng), khách chọn khung giờ + gói → gửi yêu cầu; server
  kiểm khung giờ có trong lịch làm việc, không vào blackout, còn sức chứa (đếm yêu cầu còn hiệu
  lực: chờ xác nhận chưa hết hạn giữ chỗ + đã xác nhận), chống ghi đè đồng thời bằng giao dịch/khoá
  hoặc unique index đúng cách để hai khách tranh khung cuối chỉ một người thắng (người kia nhận lỗi
  rõ ràng, khung đầy). Mã yêu cầu + VietQR cọc giữ như TN-22; tra cứu trạng thái như cũ.
- Yêu cầu chờ hết hạn giữ chỗ tự giải phóng khung (không cần cron nếu tính động theo thời điểm;
  hoặc cơ chế dọn gọn — chọn cách đơn giản, tất định, có test): khung đầy do yêu cầu chờ hết hạn
  lại chọn được; đã xác nhận thì giữ chỗ đến khi huỷ/hoàn tất. Studio huỷ/xác nhận/hoàn tất như
  TN-22, tạo khách + buổi chụp từ yêu cầu vẫn idempotent, giờ buổi chụp = khung đã chọn.
- Migration duy nhất `0053_booking_availability.sql` (additive: cấu hình lịch/khung làm việc/blackout
  và cột khung giờ + hạn giữ chỗ trên yêu cầu; mặc định tương thích dữ liệu cũ) + memory +
  conformance memory+pg. Nếu thêm dữ liệu cá nhân mới → cập nhật privacy.html + legal_test.go;
  cập nhật store/pg/account_export.go + account_test.go cho bảng/cột mới (export + xoá tài khoản).
- API + mobile: cấu hình lịch làm việc/blackout trong khu “Đặt lịch chụp” (Cài đặt), bật/tắt chế độ
  khung giờ cho link, danh sách yêu cầu hiện khung giờ đã chọn + trạng thái giữ chỗ; state/controller
  thuần testable không React; **i18n vi/en** (mobile/src/i18n/{vi,en}.ts, en.ts đủ khoá cho tsc);
  API client; tsc.
- Tài liệu `docs/booking.md` (cập nhật phần lịch trống/giữ chỗ) + `docs/booking-availability.md`
  nếu cần: mô hình lịch, múi giờ, quy tắc sức chứa/giữ chỗ/hết hạn/blackout, giới hạn trung thực
  (không đồng bộ Google Calendar, không nhắc hẹn, một tiến trình server chưa phải hệ thống lịch
  chuyên dụng); README 1–2 dòng.
- Test: Go sinh khung giờ (thứ trong tuần, khoảng làm việc nhiều đoạn, múi giờ, DST nếu chọn tz có
  DST, blackout, khung quá khứ bị loại, độ dài gói), giữ chỗ/đồng thời (2 khách tranh khung cuối,
  chạy race; hết hạn giữ chỗ mở lại; huỷ mở lại; xác nhận giữ), validation/authz 4 vai trò, link
  cũ chế độ tự do vẫn chạy, trang công khai vi/en + CSP hash + rate limit, privacy/legal/export,
  preview tests, itest thật (cấu hình lịch → trang liệt kê khung → hai khách tranh khung cuối →
  một thắng one bị từ chối đầy → xác nhận → tạo khách/buổi đúng giờ; huỷ mở lại khung). Không thêm
  dependency.

## Xong khi

- [x] Studio cấu hình lịch tuần/giờ/blackout/múi giờ/sức chứa/giữ chỗ; link cũ vẫn hoạt động
- [x] Khách thấy đúng khung còn trống theo múi giờ studio, đặt được; tranh khung cuối chỉ một thắng
- [x] Hết hạn giữ chỗ/huỷ mở lại khung; xác nhận giữ chỗ; tạo khách + buổi đúng giờ khung
- [x] Dữ liệu mới trong privacy + export/xoá tài khoản + legal (nếu có); mobile i18n vi/en
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2027-01-02

- **Quyết định**
  - Migration duy nhất `0053_booking_availability.sql` additive: thêm bảng `booking_availability`
    (múi giờ IANA, bước giờ, sức chứa, giờ giữ chỗ, số ngày nhận trước, `slots_enabled`),
    `booking_working_hours` (nhiều khoảng/ngày theo ISO 1..7), `booking_blackouts` (cả ngày hoặc
    khoảng giờ + lý do) và 4 cột nullable trên `booking_requests` (`slot_start`, `slot_end`,
    `slot_timezone`, `hold_expires_at`); yêu cầu cũ giữ nguyên và là yêu cầu tự do.
  - Mô hình chế độ: `slots_enabled` là cấu hình **theo studio** (mặc định `false` nên link cũ chạy
    đúng như TN-22); khi bật, mọi link đang hoạt động của studio chuyển sang chọn khung và server
    đòi `slotStart`. Ghi rõ trong `docs/booking-availability.md`; chưa làm cờ riêng từng link.
  - Sinh khung theo lưới bước giờ từ đầu mỗi khoảng làm việc, cộng dần theo thời gian thực để qua
    DST không sinh giờ ma/trùng; nhúng `time/tzdata`; cả buổi phải nằm trọn khoảng làm việc, không
    chồng blackout, không quá khứ/ngoài `days_ahead`, và đếm yêu cầu còn hiệu lực chồng lấn
    (`confirmed` hoặc `pending` còn hạn giữ chỗ) theo `capacity`.
  - Hết hạn giữ chỗ tính **động** theo thời điểm (không cron): `pending` quá `hold_expires_at`
    không chiếm khung. Xác nhận chuyển thành `confirmed` thì giữ tới khi huỷ/hoàn tất; huỷ/hoàn tất
    giải phóng. Xác nhận yêu cầu chờ đã hết hạn kiểm lại sức chứa trong cùng giao dịch.
  - Chống ghi đè: trong giao dịch `CreateRequest` khoá dòng `users` của studio (`FOR UPDATE`, không
    chỉ dòng link) rồi đếm/chèn; `SetRequestStatus` xác nhận cũng khoá studio + đếm trừ chính nó;
    `PutAvailability` khoá studio. Người thua nhận `409 slot_full`, khung không thuộc lịch/blackout/
    quá khứ nhận `409 slot_unavailable`; gửi lại cùng khoá idempotency trả yêu cầu cũ (`200`) trước
    khi kiểm khung (thêm `RequestByKey`).
  - Buổi chụp tạo từ yêu cầu theo khung dùng `started_at = slot_start` (UTC); yêu cầu tự do giữ
    cách cũ. Không thêm dependency; không thêm dữ liệu cá nhân mới của khách (chỉ cấu hình studio),
    nhưng vẫn cập nhật `privacy.html` + `legal_test.go` cho 3 bảng mới và export/xoá tài khoản
    `bookingAvailability`, `bookingWorkingHours`, `bookingBlackouts`, thêm cột khung vào
    `bookingRequests`, seed `account_test.go`.
  - Trang công khai `/book/{token}` vi/en giữ nguyên CSP hash + Trusted Types, không `innerHTML`;
    bật slots thì ẩn ô ngày/giờ, gọi `GET /book/{token}/slots?packageId=…`, hiện giờ địa phương +
    tên múi giờ studio, hiện hạn giữ chỗ/trạng thái sau khi gửi; mã lỗi mới `slot_full`,
    `slot_unavailable` được map sang câu vi/en ở cả trang khách lẫn mobile.
  - Mobile: thêm mục “Lịch làm việc & khung giờ” trong `BookingSection` (bật/tắt slots, múi giờ,
    bước, sức chứa, giữ chỗ, ngày trước, thêm/xoá khoảng giờ theo thứ, thêm/xoá blackout), luật
    kiểm `bookingAvailabilityProblem` khớp Go, controller thuần testable, i18n đủ khoá vi/en, danh
    sách yêu cầu hiện khung + trạng thái giữ chỗ. Chạm file dùng chung nhỏ: `App.tsx` (+7 dòng nối
    state/actions), `api/client.ts` (+2 mã lỗi), `features/api.ts` (kiểu + 2 method), `i18n/{vi,en}`,
    `state/messages.ts` (2 case lỗi), `preview/itest.ts` (thêm hàm test cuối), `README.md` (2 dòng).
- **Đã thử**
  - `bash .claude/skills/camera-code-check/scripts/check.sh --full` → **ĐẠT** (gofmt/vet/tsc/typecheck,
    luật Cascable, file cấm, HALD, migration 0053 đúng số).
  - Backend với `cam_40` + MinIO 9110: `gofmt -l` rỗng, `go vet ./...` sạch,
    `go test -p 2 -count=1 -race -timeout 20m -v ./...` → **47 ok, 0 FAIL, 0 SKIP, 0 DATA RACE**,
    exit 0 (`r3/t40/test.log`; gói `internal/api` 840s do chạy race cùng hai agent khác).
  - Test mới: sinh khung (thứ, nhiều khoảng/ngày, múi giờ VN, DST xuân/thu `America/New_York`,
    blackout cả ngày/khoảng giờ, quá khứ, `days_ahead`, độ dài gói, sức chứa/chồng lấn); conformance
    memory+Postgres cho cấu hình lịch, `SlotBookings`, `RequestByKey`, tranh khung cuối đồng thời
    giữa hai link cùng studio (`-race`), gửi lại cùng khoá khi đầy, xác nhận hết hạn kiểm lại sức
    chứa; HTTP công khai vi/en + CSP hash + Trusted Types, chế độ tự do cũ vẫn chạy, các lý do
    `slot_unavailable`, hai khách tranh khung cuối qua HTTP, xác nhận/giữ/huỷ/hết hạn mở lại, giờ
    buổi chụp đúng khung, múi giờ studio khác, rate limit `/slots`; authz 4 vai trò; legal + export
    + xoá tài khoản có bảng/cột mới.
  - `cd mobile && npx tsc --noEmit` sạch; `cd preview && npm test` đạt toàn bộ (booking-test **151
    đạt, 0 hỏng**; english-test 55 đạt; các file khác đều đạt), `npm run typecheck` sạch,
    `npx vite build` OK rồi xoá `preview/dist`.
  - Server thật cổng `127.0.0.1:8480` (DB `cam_40`, bucket `cam-40`, thêm `RECEIPT_KEY` +
    `PAYMENT_WEBHOOK_KEY` giả base64 32 byte cho itest):
    `ITEST_STRICT=1 API_BASE=http://127.0.0.1:8480 RECEIPT_KEY=… PAYMENT_WEBHOOK_KEY=… npx tsx itest.ts`
    → **548 đạt, 0 hỏng, 0 bỏ qua** (`r3/t40/itest.log`); luồng mới: lưu lịch → trang có khối chọn
    khung → liệt kê khung theo múi giờ studio → blackout cả ngày loại ngày đó → hai khách tranh
    khung cuối (một 201, một 409 `slot_full`) → tra cứu `held` → xác nhận `confirmed` vẫn giữ khung
    → tạo khách + buổi đúng `slot_start` → convert lần hai không nhân bản → huỷ mở lại khung →
    khách thua đặt lại được. Server đã tắt theo pid.
- **CHƯA kiểm chứng**
  - Chưa mở `/book/{token}` bằng trình duyệt thật để bấm tay chọn khung/blackout (mới kiểm HTML/JS
    qua Go test, Node `rules.js`, Vite SSR và fetch HTTP); chưa chạy app iOS/Android thật cho mục
    lịch làm việc (chỉ `tsc` + preview SSR), không sửa Swift nên không xcodebuild.
  - Chưa thử đồng hồ/DST trên máy chủ thật ở múi giờ có DST (chỉ test hàm thuần Go với
    `America/New_York`); chưa thử nhiều bản sao server cùng lúc (khoá giữ chỗ nằm ở Postgres nên
    đúng, nhưng rate limit trong RAM từng tiến trình không chia sẻ).
  - Chưa quét VietQR bằng app ngân hàng thật (giữ nguyên TN-22); chưa có đồng bộ Google Calendar,
    nhắc hẹn email/SMS hay thông báo trạng thái cho khách (ngoài phạm vi, đã ghi trong docs).
- **Việc còn lại**
  - Thử tay mục “Lịch làm việc & khung giờ” trên app thật và trang `/book` vi/en trên trình duyệt
    + điện thoại (chọn khung, hết khung, tranh khung, hạn giữ chỗ).
  - Cân nhắc cờ chọn khung theo từng link nếu sản phẩm cần (hiện theo studio), đồng bộ lịch ngoài
    và nhắc hẹn ở task sau.
