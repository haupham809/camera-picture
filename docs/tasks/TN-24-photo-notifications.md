# TN-24 — Email thông báo đơn ảnh & đặt lịch

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/photo-notifications` |
| Đợt | 8 — thương mại hoá |
| Migration được cấp | — |
| Vùng file chính | backend/internal/mail (mẫu thư), gallery (đơn ảnh), booking, api, preview/itest |
| Pull request | [#59](https://github.com/haupham809/camera-picture/pull/59) |

## Vì sao

Khách đặt ảnh/đặt lịch xong không nhận được xác nhận, studio cũng không được báo ngay khi có đơn
mới — dễ sót đơn, khách không biết đã gửi thành công hay chưa. Tận dụng hạ tầng SMTP/hàng đợi thư
đã có (TM-04) để gửi email giao dịch cho cả hai phía, hoàn thiện trải nghiệm bán hàng.

## Phạm vi

- Dùng gói `backend/internal/mail` hiện có (SMTP chuẩn, hàng đợi nền, `smtptest` trong tiến trình)
  — thêm lớp mẫu thư giao dịch (ví dụ `backend/internal/notify` hoặc trong mail) cho:
  * Đơn ảnh (TN-18): khách nhận email xác nhận đơn khi đặt thành công (nếu có email hợp lệ) gồm mã
    đơn, tóm tắt ảnh/cỡ/số lượng/tổng tiền, thông tin chuyển khoản/mã VietQR dạng chữ/hướng dẫn tra
    cứu trạng thái bằng mã đơn, link album (không lộ token ngoài phạm vi đã có); studio (email chủ
    tài khoản) nhận báo có đơn mới (mã đơn, tóm tắt, liên hệ khách). Khi đơn được xác nhận đã nhận
    tiền/đổi trạng thái (xác nhận/chuẩn bị/giao/huỷ) → email khách (nếu có) + studio khi phù hợp.
  * Đặt lịch (TN-22): khách nhận email xác nhận đã gửi yêu cầu (mã `BK-…`, gói, ngày giờ mong
    muốn, cọc/VietQR hướng dẫn), studio nhận báo yêu cầu mới; khi studio xác nhận/đã nhận cọc/huỷ/
    hoàn tất → email khách + studio theo trạng thái.
  * Email gửi **best-effort ở nền**: lỗi SMTP/hàng đợi đầy/không cấu hình SMTP KHÔNG được làm hỏng
    hay đổi mã HTTP của thao tác tạo đơn/đặt lịch/xác nhận; không gửi trùng khi thao tác lặp lại
    idempotent/replay (ví dụ gửi lại cùng mã đơn/receipt không nhân bản email; chuyển trạng thái
    lặp lại cùng trạng thái không gửi lần nữa).
- Nội dung mẫu thư: có cả **tiếng Việt và tiếng Anh** (trang công khai gửi kèm ngôn ngữ đang xem
  `lang=vi|en`; mặc định vi nếu thiếu/không hợp lệ; studio nhận tiếng Việt); mọi nội dung người
  dùng nhập (tên khách, ghi chú, tên gói/dịch vụ, tên studio) phải **escape HTML** trong bản HTML,
  tiêu đề không chứa ký tự điều khiển, địa chỉ email phải hợp lệ theo `mail.ValidAddress`; không
  đưa mật khẩu/mã bí mật/token nội bộ vào thư; không ghi email/mã/nội dung thư vào log; không gửi
  tới địa chỉ không hợp lệ.
- Cấu hình: tận dụng `SMTP_*` hiện có (không cấu hình → tắt im lặng, endpoint vẫn thành công như
  cũ); có công tắc tắt/bật thông báo (ví dụ biến môi trường `NOTIFY_EMAILS` hoặc tương đương, mặc
  định bật khi có SMTP; ghi vào `.env.example`/docs). Không lưu địa chỉ thư mới ngoài dữ liệu
  khách đã có (TN-18/22) — không cần migration; nếu thật sự cần bảng/trường mới thì dừng, ghi rõ
  và tuân thủ privacy/legal/account export.
- Tài liệu `docs/notifications.md`: danh sách sự kiện → người nhận, mẫu thư, cách bật/tắt SMTP/công
  tắc, bảo mật/escape, giới hạn trung thực (không đảm bảo tới hộp thư đến, không nhắc hẹn theo
  lịch chưa có scheduler, email không đồng bộ có thể chậm, không thay thế thông báo trong app);
  README 1–2 dòng.
- Test: Go với `smtptest` trong tiến trình (gửi thật qua socket) cho từng sự kiện vi/en: tạo đơn →
  khách + studio; đơn không có email → chỉ studio; xác nhận/đổi trạng thái/paid; đặt lịch tạo/xác
  nhận/cọc/huỷ; idempotent không gửi trùng; SMTP tắt/lỗi → thao tác vẫn thành công; HTML injection
  trong tên/ghi chú được escape; không ghi PII/mã vào log; email không hợp lệ bị từ chối lặng.
  Preview tests nếu có thay đổi state; itest thật với `ITEST_SMTP_PORT` nhận thư cho đơn + đặt lịch.
  Không thêm dependency, không migration.

## Xong khi

- [x] Các sự kiện đơn ảnh/đặt lịch gửi đúng email cho khách (nếu có) và studio, vi/en đúng
- [x] Thao tác thương mại không bao giờ hỏng vì lỗi/thiếu SMTP; không gửi trùng khi idempotent
- [x] Escape HTML/địa chỉ hợp lệ/không log PII; không thêm dữ liệu lưu trữ
- [x] Test smtptest + itest thật; docs rõ giới hạn
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2027-01-02 — bản đầu, chờ duyệt

**Quyết định**

- Gói mới `backend/internal/notify` dựng thư từ dữ liệu trung tính (`Order`/`Booking`),
  `html/template` tự escape và bản chữ song song; `gallery`/`booking` chỉ gọi sau khi
  thao tác đã thành công, qua `mail.Queue` sẵn có — không thêm dependency, không
  migration, không bảng/cột mới, không lưu ngôn ngữ hay nội dung thư.
- Sự kiện: đơn ảnh tạo mới (khách + studio), đổi trạng thái xác nhận/chuẩn bị/giao/huỷ
  (khách; studio tự thao tác nên không nhận), xác nhận đã nhận tiền thủ công (khách),
  đối soát CSV/webhook tự khớp (khách + studio) và gắn thủ công (khách); đặt lịch tạo
  mới (khách + studio), xác nhận/huỷ/hoàn tất (khách), xác nhận cọc (khách). Thư
  studio luôn tiếng Việt, gửi email tài khoản chủ studio (không gửi từng thành viên).
- Chống trùng: chỉ gửi khi `!replayed` (tạo đơn/yêu cầu), khi trạng thái/tiền thực sự
  đổi (đọc bản trước + `UpdatedAt.Equal(at)` loại lượt thua khi hai request song song)
  và chỉ dòng đối soát `Inserted` (nhập lại CSV/webhook không gửi lại). Bỏ xác nhận
  thanh toán/cọc không gửi thư.
- Ngôn ngữ: trang công khai gửi `?lang=vi|en` khi POST tạo đơn/yêu cầu
  (`galleryI18n.lang`/`bookingI18n.lang`); thiếu/sai mặc định vi. Không lưu ngôn ngữ
  khách nên thư trạng thái sau đó do studio thao tác gửi bằng tiếng Việt; mẫu tiếng
  Anh của mọi thư vẫn có và được test ở tầng `notify` (ghi rõ trong docs).
- Cấu hình: dùng chung `SMTP_*`; thêm `NOTIFY_EMAILS` (chỉ tắt khi `0`/`false`/`off`/
  `no`; mặc định bật khi có `SMTP_HOST`). Thiếu SMTP hoặc tắt → notifier nil, im lặng,
  không đổi mã HTTP. Hàng đợi giữ nguyên 256 thư, 4 worker, thử lại 2s/10s/30s.
- Bảo mật: kiểm `mail.ValidAddress` trước khi xếp hàng (sai bị bỏ lặng), tiêu đề bỏ
  ký tự điều khiển/gộp khoảng trắng/chặn 200 ký tự, không đưa token link/mật khẩu/khoá
  vào thư, thư khách bỏ tên file ảnh; log chỉ có loại thư, số lần thử và mã lỗi SMTP
  đã lọc. `PaymentResultRow` thêm `ShareID` nội bộ (không đổi JSON API) để tải đơn gửi
  thư sau đối soát.
- Nối dây: `api.Server.SetNotifier`, `SetGallery`/`SetBooking` tự điền `Notify` +
  `OwnerEmail` (email chủ studio qua `auth.UserByID`); `main.go` tạo notifier sau khi
  có queue và bật theo `NOTIFY_EMAILS`.
- Tài liệu: `docs/notifications.md` (sự kiện → người nhận, mẫu, công tắc, bảo mật,
  giới hạn trung thực), README (bảng tài liệu, 1 dòng tính năng, biến môi trường),
  `.env.example`, cập nhật giới hạn ở `docs/photo-orders.md`/`docs/booking.md`.

**Đã thử**

- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: ĐẠT (gofmt, go vet,
  mobile tsc, preview typecheck, Cascable, file cấm, HALD, migration).
- Backend: `TEST_DATABASE_URL=.../cam_39 TEST_MINIO_ENDPOINT=127.0.0.1:9110 go test -p 2
  -count=1 -race -timeout 20m -v ./...`: 48 dòng `ok`, 0 FAIL, 0 `--- SKIP`, EXIT=0
  (gồm `internal/notify`, `internal/gallery` memory + Postgres, `internal/booking`,
  `internal/api` 839s).
- `mobile`: `npx tsc --noEmit` sạch. `preview`: `npm test` đạt (105 đạt, 0 hỏng ở bộ
  cuối), `npm run typecheck` sạch, `npx vite build` xong rồi xoá `dist`.
- Server thật cổng 8479 (Postgres cam_39, MinIO cam-39, `SMTP_HOST=127.0.0.1
  SMTP_PORT=2539 SMTP_TLS=none SMTP_FROM=...`, `NOTIFY_EMAILS` mặc định) và
  `ITEST_SMTP_PORT=2539 ITEST_STRICT=1 PAYMENT_WEBHOOK_KEY=... npx tsx itest.ts`:
  **551 PASS, 0 FAIL, 0 SKIP**, gồm 4 check mới nhận thư thật qua hộp thư giả (đơn en +
  studio vi, lặp trạng thái/paid không gửi trùng; đặt lịch en + studio vi, lặp
  trạng thái/cọc không gửi trùng). Lần chạy dừng ở bước đăng ký cuối phần "Đăng xuất"
  vì **giới hạn có sẵn của develop**: 32 lượt `POST /v1/auth/signup` (29×201, 1×400
  mật khẩu ngắn, 1×409 email trùng, 1×429); `maxSignUpsClient=30` tính cả lượt 409 nên
  lượt thứ 31 bị 429. Nhánh này không thêm lượt đăng ký nào (HEAD cũng có 32 lời gọi
  `signUp`); hai check cuối (`signOutEverywhere`) chưa chạy tới trong lần này.
- `internal/notify`: gửi thật qua `smtptest` cho từng mẫu vi/en, escape HTML, tiêu đề
  không ký tự điều khiển, địa chỉ sai bị bỏ lặng, hàng đợi đầy/nil, log sạch PII.
  `gallery`/`booking`: HTTP handler thật + `smtptest` (memory + Postgres cho đơn ảnh):
  tạo → khách + studio, không email → chỉ studio, `lang=en`/lang lạ, trạng thái/paid/
  cọc, idempotent, đối soát CSV không nhân bản thư, SMTP 550/hàng đợi đầy → thao tác
  vẫn thành công và log sạch email/mã/nội dung.

**Chưa kiểm chứng**

- Gửi qua nhà cung cấp SMTP thật: chứng thư TLS thật, SPF/DKIM/DMARC, thư vào hộp thư
  đến hay thư rác (mới test với `smtptest` và hộp thư giả của itest).
- Trình duyệt thật bấm gửi đơn/yêu cầu để xác nhận `app.js` gửi kèm `?lang=` (mới kiểm
  qua preview tests và gọi itest trực tiếp với `?lang=en`).
- Thư trạng thái tiếng Anh phát sinh từ thao tác studio: mẫu có và test ở `notify`,
  nhưng handler gửi tiếng Việt vì không lưu ngôn ngữ khách.
- Toàn bộ itest xanh trên develop hiện tại: xem giới hạn đăng ký 30/15 phút ở trên.

**Việc còn lại**

- Lead xem giới hạn đăng ký của itest trên develop (32 lời gọi `signUp`, 1 lượt 409 bị
  tính vào trần 30): có thể nâng trần hoặc gộp bớt tài khoản trong itest ở task khác.
- Đặt SMTP thật + SPF/DKIM/DMARC trước khi bật thư thông báo cho người dùng thật.

