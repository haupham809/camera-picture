# Đối soát chuyển khoản cho đơn ảnh (TN-20)

TN-18 ghi nhận đơn ảnh và in mã VietQR có mã đơn `DH-XXXXXXXX` trong nội dung chuyển
khoản. TN-20 giúp studio chốt đơn nhanh hơn: dán/nhập **sao kê CSV** hoặc để **cổng
thanh toán gọi webhook có chữ ký**, xem trước kết quả rồi mới áp dụng. Giao dịch khớp
đơn chờ đủ tiền thì đơn được đánh dấu **đã nhận tiền** (ghi số tiền thực nhận) và
chuyển `pending → confirmed` đúng luồng trạng thái của TN-18.

> **Giới hạn trung thực.** Ứng dụng **không tự kết nối ngân hàng**, **không xác minh
> số dư** và **không đọc được tài khoản của bạn**. CSV do chính studio nhập (hoặc dán
> từ sao kê ngân hàng), nội dung có thể bị sửa trước khi nhập; webhook chỉ đáng tin
> bằng khoá bí mật — **ai giữ `PAYMENT_WEBHOOK_KEY` có thể giả một giao dịch hợp lệ**.
> Đây là điểm ghi nhận nội bộ giữa studio và khách, không phải chứng từ pháp lý, không
> hoàn tiền tự động. Webhook là **adapter chung**, chưa gắn nhà cung cấp cổng thanh
> toán cụ thể nào; tích hợp thật phải tự đặt tên trường theo tài liệu nhà cung cấp.

## Dữ liệu (migration `0050_photo_payments.sql`, additive)

- `photo_orders.paid_amount` (nullable): số tiền **thực nhận** ghi từ đối soát, có thể
  lớn hơn tổng đơn. `NULL` khi studio tự xác nhận nhận tiền bằng tay.
- `photo_payments`: `id`, `owner_id` (chủ studio, `ON DELETE CASCADE`), `source`
  (`csv`/`webhook`), `external_id` (mã giao dịch ngân hàng/cổng, duy nhất theo
  `(owner_id, source, external_id)`), `amount`, `content` (nội dung chuyển khoản),
  `occurred_at`, `match_status` (`unmatched`/`ambiguous`/`underpaid`/`matched`/
  `duplicate`), `order_id` (`photo_orders`, `ON DELETE CASCADE`, duy nhất — một đơn
  không nhận hai giao dịch), `match_method` (`auto`/`manual`), `matched_at`, `created_at`.
- **Không lưu địa chỉ mạng, không lưu thông tin thẻ.** Nội dung chuyển khoản có thể
  chứa tên người chuyển (do ngân hàng ghi) → đã nêu trong `privacy.html`, được xuất
  trong `GET /v1/me/export` (`photoPayments`) và xoá theo tài khoản/đơn.

## Nhập sao kê CSV

Một tệp CSV UTF-8 (có BOM cũng được), dòng đầu là tiêu đề. Dấu phân cách tự đoán giữa
`,` `;` tab `|` (lấy loại xuất hiện nhiều nhất ở dòng tiêu đề). Ô có thể đặt trong ngoặc
kép (nội dung có dấu phẩy/xuống dòng). Cột lạ bị bỏ qua; cột bắt buộc: **ngày**, **số
tiền**, **nội dung**, **mã giao dịch**.

Tên cột nhận diện linh hoạt (không phân biệt dấu/hoa-thường, có thể kèm đơn vị/thêm chữ):

| Trường | Từ khoá nhận diện (ví dụ) |
|---|---|
| Ngày | `ngày`, `ngày giao dịch`, `thời gian giao dịch`, `date`, `transaction date`, `posting date` |
| Số tiền | `số tiền`, `số tiền ghi có`, `tiền vào`, `credit`, `amount`, `giá trị`, `amount (vnd)` |
| Nội dung | `nội dung`, `nội dung chuyển khoản`, `mô tả`, `diễn giải`, `description`, `content`, `memo`, `chi tiết` |
| Mã giao dịch | `mã giao dịch`, `mã gd`, `số tham chiếu`, `mã tham chiếu`, `reference`, `transaction id`, `số chứng từ` |

- **Số tiền**: số nguyên VND dương; nhận dấu phân cách nghìn `.`/`,`/khoảng trắng
  (`105.000`, `105,000`, `1 234 567`), phần thập phân toàn số 0 (`15000.00`,
  `1.234.567,00`), đơn vị `VND`, `VNĐ`, `đ`, `₫`, `đồng`, dấu `+`. Số âm, 0, có phần
  lẻ khác 0 hoặc chữ là dòng lỗi.
- **Ngày**: `dd/mm/yyyy`, `d/m/yyyy`, `yyyy-mm-dd`, `dd-mm-yyyy`, `yyyy/mm/dd`, kèm
  giờ `HH:MM[:SS]` tuỳ chọn, hoặc RFC3339. Ngày không ghi múi giờ hiểu là UTC.
- **Dòng lỗi** không làm hỏng cả tệp: mỗi dòng lỗi trả `line`, `reason`
  (`missing_external_id`, `long_external_id`, `bad_external_id`, `missing_date`,
  `bad_date`, `missing_amount`, `bad_amount`, `bad_content`, `bad_row`) và `message`
  tiếng Việt; các dòng lành vẫn được xử lý. Tệp trống, không phải UTF-8, thiếu cột bắt
  buộc hoặc quá 2000 dòng / 400 KB bị từ chối `400 invalid_input` cả tệp.

### Xem trước (dry-run) và áp dụng

`POST /v1/me/photo-payments/import` với `{"csv": "...", "apply": false | true}`.
`apply` mặc định `false`. Xem trước **không ghi gì, không đổi đơn**; mỗi dòng trả
`status`:

| `status` | Ý nghĩa | Áp dụng làm gì |
|---|---|---|
| `matched` | Đúng một mã đơn của studio, đơn còn chờ thanh toán, tiền ≥ tổng đơn | Ghi giao dịch, đánh dấu đơn đã nhận tiền + số tiền thực nhận, `pending → confirmed` |
| `underpaid` | Đúng một đơn chờ nhưng tiền < tổng đơn | Ghi giao dịch ở trạng thái `underpaid`, **không** tự xác nhận đơn; studio gắn thủ công nếu muốn |
| `ambiguous` | Nội dung có nhiều mã đơn khác nhau | Ghi `ambiguous`, không gán |
| `not_found` | Không có mã, mã không thuộc studio này, đơn đã thanh toán/huỷ/đã giao, hoặc đơn đã được gán ở dòng trước | Ghi `unmatched`, không gán |
| `duplicate` | Trùng mã giao dịch đã nhập (cùng nguồn → bỏ qua, không ghi thêm); khác nguồn hoặc nghi trùng cùng số tiền + nội dung + thời điểm → ghi `duplicate`, không tự gán | Nhập lại không nhân bản |
| `invalid` | Dòng lỗi đọc CSV | Không ghi |

Khoá chống trùng là `(nguồn, mã giao dịch)` trong một studio: nhập lại cùng tệp không
nhân bản. Giao dịch **khác mã** nhưng cùng số tiền, nội dung và thời điểm (đến micro
giây) bị đánh dấu nghi trùng (`reason: suspected_duplicate`) và không tự gán.

### Quy tắc khớp

- Trích mã đơn dạng `DH-XXXXXXXX` từ nội dung, chịu hoa-thường và khoảng trắng/dấu
  phân cách giữa `DH` và 8 ký tự: `dh-ab12cd34`, `DH - AB12CD34`, `DH.AB12CD34`,
  `DH_AB12CD34`. Nhiều mã khác nhau → `ambiguous`.
- Chỉ xét đơn của **chính studio**; mã của studio khác coi như không tồn tại.
- Chỉ đơn **còn chờ thanh toán**: `paid = false` và trạng thái `pending`/`confirmed`/
  `preparing`. Đơn `delivered`/`cancelled` hoặc đã `paid` bị bỏ qua.
- **Một giao dịch không gán hai đơn; một đơn không nhận hai giao dịch** (ràng buộc cả ở
  index duy nhất `photo_payments_one_per_order`). Hai dòng cùng đơn trong một lượt:
  dòng đầu khớp, dòng sau `order_claimed`.
- Đơn khớp được ghi `paid=true`, `paid_at=thời điểm đối soát`, `paid_amount=số tiền
  chuyển`, thêm mục `confirmed` vào `history`, `updated_at` cập nhật. Bỏ xác nhận nhận
  tiền thủ công (`PUT …/paid {"paid":false}`) gỡ luôn giao dịch về `unmatched`.

### Gắn thủ công

`POST /v1/me/photo-payments/{paymentID}/match` với `{"orderId": "..."}`: gắn một giao
dịch **chưa khớp** của studio vào một đơn **còn chờ thanh toán** của cùng studio và
đánh dấu đơn đã nhận tiền (ghi đúng số tiền giao dịch, kể cả khi ít hơn tổng đơn).
Giao dịch đã khớp/nghi trùng, đơn đã thanh toán/huỷ/đã giao, hoặc đơn đã có giao dịch
khác trả `409 payment_state`. Giao dịch/đơn của người khác trả `404 not_found`.

## Webhook cổng thanh toán (tuỳ chọn)

`POST /v1/payment-webhook` là route công khai, xác thực bằng **HMAC-SHA256** trên
**đúng byte thân yêu cầu** với khoá `PAYMENT_WEBHOOK_KEY` (tối thiểu 16 ký tự; đặt
trong biến môi trường máy chủ). Thiếu khoá → `501 not_configured`, không nhận bừa.
Chữ ký gửi ở header `X-Payment-Signature`: hex thường hoặc có tiền tố `sha256=`.

Thân JSON (trường lạ bị từ chối):

```json
{
  "studioId": "<uuid tài khoản chủ studio>",
  "transactionId": "FT26123000123",
  "amount": 105000,
  "content": "DH-AB12CD34 chuyen tien don hang",
  "occurredAt": "2026-12-30T09:00:00Z"
}
```

Ví dụ ký thử bằng `openssl`:

```bash
BODY='{"studioId":"…","transactionId":"FT1","amount":105000,"content":"DH-AB12CD34","occurredAt":"2026-12-30T09:00:00Z"}'
SIG=$(printf '%s' "$BODY" | openssl dgst -sha256 -hmac "$PAYMENT_WEBHOOK_KEY" -hex | sed 's/^.* //')
curl -X POST "$API_BASE/v1/payment-webhook" -H 'Content-Type: application/json' \
  -H "X-Payment-Signature: sha256=$SIG" --data-binary "$BODY"
```

- Giao dịch mới: `201 {"accepted":true,"duplicate":false,"status":"matched",…}` (hoặc
  `underpaid`/`ambiguous`/`not_found` — vẫn được ghi lại để studio xem).
- Phát lại cùng `transactionId`: `200 {"accepted":true,"duplicate":true,…}`, idempotent,
  không đánh dấu đơn lần hai.
- Lỗi: thiếu/sai chữ ký `401 invalid_signature`; JSON sai/thiếu trường `400
  invalid_input`; thân > 8 KB `413 payload_too_large`; studio không tồn tại `404
  not_found`; quá 120 lượt/15 phút cho mỗi địa chỉ `429 rate_limited` (có `Retry-After`,
  bộ đếm trong RAM). Không ghi log thân/chữ ký.

## Studio API và quyền

Đi qua lớp `authz` studio như mọi route khác (owner/editor thao tác, viewer đọc, người
ngoài 404 trên id; route `/v1/me/*` của người ngoài chỉ đụng studio của họ):

| Method | Đường dẫn | Quyền | Ghi chú |
|---|---|---|---|
| POST | `/v1/me/photo-payments/import` | quản lý link (owner/editor) | `{"csv","apply"}`; xem trước/áp dụng |
| GET | `/v1/me/photo-payments` | xem | `?status=all\|unmatched\|matched\|duplicate&limit=`; mới nhất trước |
| GET | `/v1/me/photo-payments/orders` | xem | Đơn còn chờ thanh toán của studio (chọn khi gắn thủ công) |
| POST | `/v1/me/photo-payments/{paymentID}/match` | quản lý link | `{"orderId"}` |
| POST | `/v1/payment-webhook` | công khai + chữ ký | Xem trên |

Ghi nhận người/thời điểm: mỗi giao dịch khớp có `matchMethod` (`auto`/`manual`) và
`matchedAt`; áp dụng nhập và gắn thủ công ghi nhật ký hoạt động (`payment.import`,
`payment.match`) cho người thao tác; đơn có mục lịch sử `confirmed`.

## Mobile và i18n

Cài đặt → **Đối soát chuyển khoản** (`PhotoPaymentsSection`): dán CSV → **Xem trước**
(bảng đếm + từng dòng kèm trạng thái, mã đơn, lý do) → **Áp dụng**; danh sách giao dịch
lọc Tất cả / Chưa khớp / Đã khớp / Trùng; nút **Gắn vào đơn** mở danh sách đơn chờ để
gắn thủ công. State/controller thuần ở `mobile/src/state/photoPayments.ts` (không
import React), test ở `preview/photo-payments-test.ts`; mọi chuỗi mới có trong
`mobile/src/i18n/{vi,en}.ts`.

## Giới hạn đã biết

- Không đối soát hai chiều với sao kê ngân hàng thật, không phát hiện giao dịch hoàn
  tiền/đảo chi; không xác minh số dư tài khoản.
- Webhook dùng **một khoá chung** cho mọi studio (`studioId` nằm trong thân đã ký) —
  chưa có khoá riêng từng studio hay xoay khoá nhiều phiên bản; ai giữ khoá có thể giả
  giao dịch.
- Nhập CSV rất lớn (hàng nghìn dòng/ngày) hoặc nhiều studio cùng nhập đồng thời: giới
  hạn 2000 dòng, 400 KB mỗi lượt; một lượt nhập là một giao dịch cơ sở dữ liệu.
- So khớp nghi trùng dựa trên đúng số tiền + nội dung + thời điểm; ngân hàng làm tròn
  thời điểm khác giây hoặc đổi định dạng nội dung giữa hai lần xuất sẽ không bị coi là
  nghi trùng.
- Chưa tự gắn giao dịch thiếu tiền (underpaid) vào đơn — studio phải chủ động gắn thủ
  công.
