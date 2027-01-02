# Email thông báo đơn ảnh và đặt lịch

Tận dụng hạ tầng gửi thư ở nền của TM-04 (`backend/internal/mail`: SMTP chuẩn, hàng
đợi trong RAM, `smtptest` trong tiến trình) để gửi thư giao dịch cho khách và chủ
studio khi có sự kiện thương mại ở TN-18 (đơn ảnh) và TN-22 (đặt lịch). Lớp mẫu thư
nằm ở gói mới `backend/internal/notify`; `gallery` và `booking` chỉ gọi vào đó sau
khi thao tác đã thành công.

Đây là **thư thông báo best-effort**: không phải cổng thanh toán, không thay thế thông
báo trong ứng dụng, và không được phép làm hỏng hay đổi mã HTTP của thao tác chính.

## Sự kiện → người nhận

| Sự kiện | Khách (nếu có email hợp lệ) | Chủ studio |
|---|---|---|
| Khách tạo đơn ảnh (TN-18) | Thư xác nhận: mã đơn, tóm tắt ảnh/cỡ/số lượng/tổng tiền, hướng dẫn chuyển khoản + VietQR dạng chữ, cách tra trạng thái bằng mã đơn | Thư báo đơn mới: mã đơn, tóm tắt dòng đơn kèm tên file, tổng tiền, liên hệ + ghi chú khách |
| Studio đổi trạng thái đơn (xác nhận / chuẩn bị / giao / huỷ) | Thư trạng thái mới; chưa thanh toán và chưa huỷ thì kèm hướng dẫn chuyển khoản | Không (studio tự thao tác và thấy trong ứng dụng) |
| Studio xác nhận đã nhận tiền thủ công (`PUT .../paid` true) | Thư đã nhận thanh toán (số tiền nhận và tổng đơn) | Không |
| Đối soát chuyển khoản tự khớp (nhập CSV có áp dụng, webhook có chữ ký) | Thư đã nhận thanh toán + trạng thái sau đối soát | Thư báo hệ thống vừa tự xác nhận thanh toán |
| Studio gắn thủ công giao dịch vào đơn (`match`) | Thư đã nhận thanh toán | Không |
| Khách gửi yêu cầu đặt lịch (TN-22) | Thư xác nhận đã nhận yêu cầu: mã `BK-…`, gói, thời lượng, ngày giờ mong muốn, giá/cọc, hướng dẫn chuyển cọc + VietQR dạng chữ | Thư báo yêu cầu mới: mã, gói, ngày giờ mong muốn, liên hệ + ghi chú khách |
| Studio đổi trạng thái yêu cầu (xác nhận / huỷ / hoàn tất) | Thư trạng thái mới; còn cọc chưa xác nhận và chưa huỷ thì kèm hướng dẫn chuyển cọc | Không |
| Studio xác nhận đã nhận cọc (`PUT .../deposit` true) | Thư đã nhận tiền cọc | Không |

- Thư studio gửi tới **email tài khoản chủ studio** (tài khoản gốc của studio, không
  gửi cho từng thành viên/biên tập viên). Thư studio luôn bằng tiếng Việt.
- Thư không bao giờ gửi lại khi thao tác lặp idempotent: gửi lại cùng khoá idempotency
  của đơn/yêu cầu, đổi sang cùng trạng thái, xác nhận cùng trạng thái/tiền đã xác nhận, hay nhập lại cùng CSV/webhook đều không nhân bản email. Bỏ xác nhận
  thanh toán/cọc không gửi thư.
- Email khách chỉ gửi khi địa chỉ hợp lệ theo `mail.ValidAddress` (dạng trần ASCII
  `a@b`, không tên hiển thị, không ký tự điều khiển). Thiếu hoặc không hợp lệ thì bỏ
  lặng: đơn có SĐT không có email vẫn tạo bình thường và chỉ studio nhận thư.
- Thư khách không lộ tên file ảnh nội bộ; thư studio có tên file để làm gói lab.

## Ngôn ngữ (vi/en)

- Trang công khai gửi kèm `lang=vi|en` khi tạo đơn/yêu cầu
  (`POST /g/{token}/orders?lang=…`, `POST /book/{token}/requests?lang=…`). Thiếu hoặc
  giá trị khác `en` thì dùng tiếng Việt. Giao diện trang công khai tự gửi ngôn ngữ
  đang xem (`galleryI18n.lang` / `bookingI18n.lang`).
- Mọi mẫu thư khách có bản `vi` và `en`; thư studio chỉ `vi`.
- **Giới hạn:** không lưu ngôn ngữ khách đã chọn (không thêm cột/bảng, không
  migration theo TN-24). Vì vậy thư xác nhận ngay sau khi khách gửi dùng đúng `lang`
  đã gửi; các thư phát sinh sau đó từ thao tác của studio (xác nhận, chuẩn bị, giao,
  huỷ, nhận tiền/cọc) gửi khách bằng tiếng Việt. Tiêu đề/trạng thái tiếng Anh của các
  thư đó vẫn có trong mẫu và được test ở tầng `notify`.

## Cách bật/tắt

Dùng chung cấu hình SMTP hiện có:

```
SMTP_HOST=...        # thiếu thì tắt im lặng toàn bộ gửi thư
SMTP_PORT=...
SMTP_TLS=starttls|tls|none
SMTP_USERNAME=...
SMTP_PASSWORD=...
SMTP_FROM=hfoto <no-reply@example.com>
```

Thêm công tắc riêng cho thư thương mại:

| Biến | Ý nghĩa |
|---|---|
| `NOTIFY_EMAILS` | Mặc định **bật** khi đã có `SMTP_HOST`. Đặt `0`, `false`, `off` hoặc `no` để tắt thư thông báo đơn ảnh/đặt lịch; thư quên mật khẩu/xác minh email không bị ảnh hưởng. |

- Không có `SMTP_HOST` hoặc `NOTIFY_EMAILS` tắt → mọi route vẫn chạy như cũ, không
  gửi gì, không đổi mã HTTP, không có thông báo lỗi cho khách.
- Cấu hình SMTP sai (ví dụ `SMTP_FROM` không phải địa chỉ) vẫn làm server từ chối
  khởi động như TM-04 để người vận hành thấy sớm, không đợi tới người dùng.
- Hàng đợi thư nằm trong RAM (256 thư, 4 worker, thử lại lỗi tạm 2s/10s/30s); đầy
  hàng đợi hoặc lỗi SMTP chỉ ghi log loại thư, thao tác đơn/đặt lịch đã trả thành
  công trước đó không bị ảnh hưởng và không trả lỗi cho client.

## Bảo mật, escape, dữ liệu

- Mẫu thư nằm ở `backend/internal/notify/{notify,render,order,booking}.go`, dùng
  `html/template` cho bản HTML. Mọi nội dung người dùng nhập (tên khách, ghi chú, tên
  gói/mô tả, tên studio, tên cỡ in, tên file, lời nhắn chuyển khoản) chỉ truyền dưới
  dạng chuỗi thường và được tự động escape; không có `template.HTML`, không ghép
  chuỗi HTML thủ công. Bản chữ (text/plain) không cần escape HTML.
- Tiêu đề thư bỏ mọi ký tự điều khiển, gộp khoảng trắng, giới hạn 200 ký tự và không
  chứa mã bí mật/mật khẩu; `mail.build` cũng từ chối tiêu đề có ký tự điều khiển và
  địa chỉ không hợp lệ như lớp chặn thứ hai.
- Thư **không** chứa token link album/link đặt lịch, token phiên, mật khẩu, khoá ký
  hay mã nội bộ. Thay vào đó thư hướng dẫn khách mở lại link studio đã gửi và nhập mã
  đơn/yêu cầu. VietQR chỉ là chuỗi EMVCo dạng chữ (và ma trận QR không nằm trong thư).
- Không lưu thêm dữ liệu: không bảng/cột mới, không migration, không thêm địa chỉ thư
  ngoài `customer_email` của đơn/yêu cầu và email tài khoản chủ studio đã có; không
  ghi IP, không lưu lịch sử gửi thư. Vì vậy không cần cập nhật privacy/account export.
- Log chỉ có loại thư (`order-created-customer`, `booking-status-customer`, …), số
  lần thử và mã lỗi SMTP đã lọc; không có địa chỉ email, mã đơn/yêu cầu, tên khách,
  ghi chú hay nội dung thư (kể cả khi hàng đợi đầy hoặc SMTP trả lỗi).
- Chỉ gửi tới địa chỉ hợp lệ theo `mail.ValidAddress`; địa chỉ sai bị bỏ lặng trước
  khi xếp hàng, không sinh lỗi SMTP rác.

## Giới hạn trung thực

- **Không đảm bảo thư vào hộp thư đến.** Phụ thuộc máy chủ SMTP thật, SPF/DKIM/DMARC
  của tên miền gửi và bộ lọc thư rác của người nhận. Mới test với máy chủ SMTP giả
  trong tiến trình (`smtptest` Go và hộp thư giả của `preview/itest.ts`), chưa gửi
  qua nhà cung cấp thư thật.
- **Không nhắc hẹn theo lịch.** Chưa có scheduler/nền tác vụ định kỳ: không có thư
  nhắc ngày chụp, nhắc quá hạn thanh toán hay nhắc giao hàng. Chỉ gửi khi có sự kiện
  (tạo đơn/yêu cầu, đổi trạng thái, xác nhận tiền/cọc).
- **Có thể chậm hoặc mất.** Gửi bất đồng bộ ở nền nên thư tới sau phản hồi HTTP, có
  thể chậm vài giây tới vài chục giây khi SMTP chậm/lỗi tạm (thử lại tối đa 3 lần).
  Hàng đợi nằm trong RAM: tiến trình khởi động lại là mất thư đang chờ; không có hàng
  đợi bền, không có thư chết để gửi lại thủ công, không đảm bảo gửi đúng một lần khi
  tiến trình chết giữa chừng. Hàng đợi đầy (256 thư) thì thư mới bị bỏ.
- **Không thay thế thông báo trong ứng dụng.** App vẫn là nơi xem chi tiết, đổi trạng
  thái, đối soát; email chỉ là bản sao thông báo. Studio không nhận thư cho thao tác
  trạng thái/nhận tiền thủ công do chính mình thực hiện.
- Đơn/yêu cầu có khách chỉ để lại số điện thoại (không có email) thì khách không nhận
  được thư nào — chỉ studio được báo.
- Khách chọn ngôn ngữ tiếng Anh chỉ áp cho thư xác nhận đầu tiên; thư trạng thái sau
  đó là tiếng Việt do không lưu ngôn ngữ (xem mục Ngôn ngữ).
- App không tự xác minh chuyển khoản; thư "đã nhận thanh toán/cọc" phản ánh thao tác
  thủ công của studio hoặc kết quả đối soát CSV/webhook (TN-20) — vẫn có thể sai nếu
  dữ liệu đối soát sai. Không có hoàn tiền tự động.

## Kiểm thử

- `backend/internal/notify/notify_test.go`: gửi thật qua socket tới `smtptest` cho
  từng mẫu thư vi/en (đơn, trạng thái, nhận tiền, đặt lịch tạo/xác nhận/cọc/huỷ/hoàn
  tất), escape HTML + tiêu đề không ký tự điều khiển, địa chỉ sai bị bỏ lặng, hàng
  đợi đầy/nil không panic, log không lọt email/mã/nội dung.
- `backend/internal/gallery/photo_notify_test.go` và
  `backend/internal/booking/notify_test.go`: đi qua HTTP handler thật (mem + Postgres
  cho đơn ảnh, mem cho đặt lịch) với `smtptest`: tạo đơn/yêu cầu → khách + studio,
  không email → chỉ studio, `?lang=en` + lang lạ rơi về vi, trạng thái/paid/đặt cọc,
  idempotent không gửi trùng, đối soát CSV không nhân bản thư, SMTP lỗi 550/hàng đợi
  đầy → thao tác vẫn thành công và log sạch PII.
- `preview/itest.ts`: khi đặt `ITEST_SMTP_PORT` (server chạy với `SMTP_HOST=127.0.0.1
  SMTP_PORT=<cổng> SMTP_TLS=none SMTP_FROM=...`), mở hộp thư giả trong tiến trình và
  nhận thư thật cho đơn ảnh + đặt lịch (khách en + studio vi), kiểm không gửi trùng
  khi lặp trạng thái/paid/cọc.
