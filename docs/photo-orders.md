# Bán ảnh & đặt in cho khách

Studio bật **nhận đặt ảnh** trên link album: khách mở `/g/{token}`, thêm ảnh vào giỏ,
chọn cỡ in kèm số lượng hoặc bản số, nhập tên + số điện thoại/email rồi gửi đơn.
Khách nhận **mã đơn**, thông tin chuyển khoản và **mã VietQR** (EMVCo/Napas 247)
với số tiền và nội dung là mã đơn. Studio xem đơn trong màn hình chia sẻ của app,
chuyển trạng thái, tự xác nhận đã nhận tiền, rồi tải **gói file cho lab** (ZIP ảnh in)
hoặc **phiếu đơn** CSV/PDF để gửi lab/khách.

> **Giới hạn trung thực.** Đây không phải cổng thanh toán. App chỉ ghi nhận đơn, in
> thông tin chuyển khoản và mã VietQR; studio có thể đối soát sao kê CSV hoặc webhook
> có chữ ký theo cách tuỳ chọn ([docs/photo-payments.md](photo-payments.md)), app
> **không tự kết nối ngân hàng**, **không xử lý hoàn tiền tự động**, **chưa tích hợp
> cổng thanh toán** nào. Studio tự chịu trách nhiệm thu tiền, đối chiếu và giao hàng.

## Cấu hình bán hàng (theo studio)

Một dòng mỗi tài khoản chủ trong `photo_order_settings` (migration duy nhất
`0049_photo_orders.sql`, chỉ thêm cột có mặc định và bảng mới):

| Trường | Ý nghĩa |
|---|---|
| `enabled` | Bật/tắt nhận đơn toàn studio. Tắt thì link đang bật cũng không nhận đơn mới (`409 orders_closed`), `/info` không trả cấu hình bán. |
| `sizes` | Danh sách cỡ in do studio tự đặt: `{key, label, widthMm, heightMm, price}`. `key` chữ thường/số/gạch ngang tối đa 16 ký tự, không trùng; `label` 1..40 ký tự; kích thước 20..2000 mm; **giá số nguyên VND** 1..100.000.000. Tối đa 20 cỡ. Không có giá mặc định nào trong mã nguồn. |
| `digitalPrice` | Giá bản số (VND); `0` là không bán bản số. |
| `bankBin`, `bankAccount`, `bankAccountName` | Mã ngân hàng/BIN Napas (đúng 6 chữ số), số tài khoản (6..19 chữ số), tên chủ tài khoản. Bắt buộc đủ khi bật. |
| `message` | Lời nhắn hiện trên trang khách, tối đa 300 ký tự. |

Ghi bằng cách gửi thay thế toàn bộ (`PUT`); máy chủ kiểm chặt, trường lạ bị từ chối.
Quyền dùng chung lớp studio của album: chủ và biên tập viên sửa được, thành viên
chỉ xem đọc được, ghi nhận `403 forbidden`; không có dữ liệu của studio khác.

## Link album và dữ liệu đơn

- `gallery_shares.orders_enabled` (mặc định `false`): bật khi tạo link
  (`"orders": true`); chỉ tạo được khi studio đã bật cấu hình bán hàng. Danh sách link
  trả `orders: true`.
- `photo_orders`: `id`, `code` (`DH-XXXXXXXX`, duy nhất), `share_id`, khoá
  `idempotency_key` (duy nhất trong một link), tên/SĐT/email/ghi chú khách, `total`,
  `status` (`pending` → `confirmed` → `preparing` → `delivered`; huỷ được từ
  `pending`/`confirmed`/`preparing`), `paid`/`paid_at` (thủ công hoặc từ đối soát),
  `paid_amount` (số tiền thực nhận ghi từ đối soát, xem
  [photo-payments.md](photo-payments.md)), `history` JSONB các lần đổi trạng thái,
  `created_at`, `updated_at`. **Không lưu IP.**
- `photo_order_items`: bản chụp `image_id`, `filename`, `kind` (`print`/`digital`),
  `size_key`, `size_label`, `width_mm`, `height_mm`, `quantity`, `unit_price`,
  `line_total` (= `quantity × unit_price`). Không có khoá ngoại tới `images`: ảnh
  bị loại/xoá/đổi tên hay studio sửa bảng giá sau đó không làm đổi đơn cũ.

Xoá link/buổi chụp/tài khoản xoá đơn theo `ON DELETE CASCADE`. File xuất dữ liệu cá
nhân có `photoOrderSettings`, `photoOrders`, `photoOrderItems`.

## Luồng khách (`/g/{token}`)

1. `/info` trả `orders` (cỡ in + giá, giá bản số, thông tin ngân hàng, lời nhắn) khi
   link bật cờ, studio đang bật và link đã mở mật khẩu (nếu có).
2. Khách chạm nút “+” trên ảnh (hoặc “Đặt ảnh” trong trình xem), chọn cỡ in/bản số và
   số lượng (bản số mỗi ảnh một bản, tối đa 50/lượt in). Giỏ hiển thị **tạm tính do
   máy chủ tính** qua `POST /orders/quote`; trình duyệt không tự nhân giá và yêu cầu
   gửi lên không có trường giá nào (gửi kèm `price`/`total` bị từ chối `400`).
3. Khách nhập tên, SĐT hoặc email (bắt buộc ít nhất một, có kiểm định dạng), ghi chú
   tuỳ chọn, bấm gửi. Trang sinh khoá idempotency ngẫu nhiên 32 ký tự hex cho đơn
   đang soạn; bấm trùng/gửi lại cùng khoá trả lại đúng đơn cũ.
4. Máy chủ tính lại toàn bộ giá từ bảng studio, kiểm từng ảnh còn lọt bộ lọc của link
   (ảnh bị loại/không thuộc link bị từ chối), chụp ảnh/tên file/cỡ/đơn giá vào dòng
   đơn, lưu đơn + dòng đơn trong một giao dịch có khoá link. Trả `201` kèm mã đơn,
   thông tin chuyển khoản và ma trận VietQR. Link sai/hết hạn/thu hồi `404`; có mật
   khẩu chưa mở `401 password_required`; studio tắt nhận đơn `409 orders_closed`.
5. Màn hình kết quả hiện mã đơn, số tiền, nội dung chuyển khoản, thông tin ngân hàng
   và **mã VietQR vẽ bằng canvas** từ ma trận do máy chủ trả (không innerHTML, không
   script/style ngoài; CSP hash + Trusted Types giữ nguyên). Mã đơn lưu trong
   `localStorage` của trình duyệt đó để xem lại trạng thái; khách cũng tra được bằng mã
   đơn (ô nhập mã). Không đánh dấu “đã chuyển khoản”: studio tự xác nhận.

Chống thổi phồng: tối đa 40 dòng đơn, 50 bản in/dòng, 150 món/đơn, tổng tối đa
500.000.000 VND, thân JSON tối đa 32 KB (trường lạ bị từ chối), 20 lượt tạo đơn và
120 lượt tạm tính mỗi 15 phút cho mỗi địa chỉ + link (bộ đếm băm như các route khách
khác, không lưu IP), tối đa 300 đơn/link, khoá idempotency bắt buộc (8..64 ký tự).
Tên file trong phản hồi khách bị bỏ khi link tắt `showFilenames`.

## VietQR (EMVCo / Napas 247)

`backend/internal/gallery/photo_orders.go` dựng chuỗi TLV:

| Trường | Giá trị |
|---|---|
| `00` | `01` |
| `01` | `12` (QR động) |
| `38` | `00` = `A000000727`; `01` = `00` BIN ngân hàng + `01` số tài khoản; `02` = `QRIBFTTA` |
| `53` | `704` (VND) |
| `54` | số tiền, số nguyên VND |
| `58` | `VN` |
| `59` | tên chủ tài khoản đã bỏ dấu/viết hoa ASCII, tối đa 25 ký tự |
| `62` | `05` = mã đơn (`DH-XXXXXXXX`) |
| `63` | CRC-16/CCITT-FALSE (đa thức `0x1021`, khởi tạo `0xFFFF`) trên toàn bộ chuỗi trước `63`, gồm cả `6304` |

Ma trận QR (ISO/IEC 18004, byte mode, mức sửa lỗi M, phiên bản 1–40, chọn mask theo
điểm phạt) sinh ngay trong Go (`backend/internal/gallery/qr.go`, port từ
`mobile/src/features/share/qr.ts`) — **không thêm thư viện, không gọi dịch vụ ngoài**.
Khách chọn ngân hàng nào hỗ trợ VietQR/Napas 247 bằng BIN 6 chữ số do studio nhập.
Chưa quét thử trên app ngân hàng thật; test chỉ kiểm cấu trúc TLV, CRC và ma trận.

## Studio: API và app

| Method | Đường dẫn | Quyền | Ghi chú |
|---|---|---|---|
| GET | `/v1/me/photo-orders` | xem | Luôn 200; chưa đặt trả giá trị mặc định |
| PUT | `/v1/me/photo-orders` | quản lý link | Ghi đè cấu hình, kiểm chặt |
| GET | `/v1/sessions/{sessionID}/photo-orders` | xem | Đơn của mọi link trong buổi chụp |
| GET | `/v1/shares/{shareID}/photo-orders` | xem | Đơn của một link, mới nhất trước |
| GET | `/v1/shares/{shareID}/photo-orders/{orderID}` | xem | Chi tiết + lịch sử |
| POST | `/v1/shares/{shareID}/photo-orders/{orderID}/status` | quản lý link | `{"status"}`; cùng trạng thái idempotent; chuyển sai `409 order_state` |
| PUT | `/v1/shares/{shareID}/photo-orders/{orderID}/paid` | quản lý link | `{"paid":true\|false}`; thủ công, idempotent, giữ thời điểm đầu |
| GET | `/v1/shares/{shareID}/photo-orders/{orderID}/lab.zip` | xem | Gói ảnh in cho lab |
| GET | `/v1/shares/{shareID}/photo-orders/{orderID}/sheet.csv` / `sheet.pdf` | xem | Phiếu đơn (vi/en theo `Accept-Language`) |
| POST | `/g/{token}/orders/quote` | token link | Tạm tính phía máy chủ |
| POST | `/g/{token}/orders` | token link | Gửi đơn; `201`, gửi lại cùng khoá `200` |
| GET | `/g/{token}/orders/{code}` | token link | Trạng thái đơn + thông tin thanh toán |

Người ngoài studio nhận `404 not_found` như mọi tài nguyên khác. Mã lỗi ổn định mới:
`order_state` (409), `orders_closed` (409), `order_not_found` (404 qua `not_found`).
Có đơn mới, máy chủ phát sự kiện `order` (kèm `shareId`) trên kênh SSE sẵn có của
buổi chụp để app tải lại danh sách link.

### Gói file cho lab (ZIP)

Dựng trực tuyến (stream, không ghi file tạm nên không cần TTL dọn file): mỗi dòng
`print` × `quantity` là một file JPEG, thư mục `<mã đơn>/`, tên
`<STT>-<tên file gốc không đuôi>-<rộng>x<cao>mm-<bản>.jpg`, ví dụ
`DH-AB12CD34/01-DSC_4000-100x150mm-1.jpg`. Ảnh dựng từ pipeline kết xuất hiện có
(màu/LUT của studio, **không đóng watermark**), cắt giữa về đúng tỉ lệ cỡ in, đích
300 DPI theo cạnh dài cỡ in nhưng chặn cạnh dài 4500 px (cỡ 30×45 cm vẫn ≈ 254 DPI).
Bản số không vào gói lab. Ảnh lỗi được ghi vào `THIEU.txt` ở gốc ZIP. Tối đa 2 ZIP
lab cùng lúc mỗi tiến trình và 1 ZIP mỗi đơn (`429 download_busy`); một lượt tối đa
30 phút, mỗi ảnh 60 giây. Đơn không có ảnh in trả `400 invalid_input`; đơn đã huỷ trả
`409 order_state`.

### Phiếu đơn CSV / PDF

CSV UTF-8 có BOM (Excel đọc đúng tiếng Việt), một dòng mỗi món kèm cột đơn, dòng cuối
`TỔNG CỘNG`/`TOTAL`. PDF A4 dựng thủ công bằng cùng bộ raster hoá phông Be Vietnam Pro
của biên nhận giao ảnh (không thêm dependency, tự xuống trang), ghi chú rõ studio tự
chịu trách nhiệm thu tiền/giao hàng và app không đối soát ngân hàng.

### Mobile

- **Cài đặt → Bán ảnh & đặt in** (`PhotoOrderSettingsSection`): bật/tắt nhận đơn, sửa
  danh sách cỡ in + giá VND, giá bản số, BIN/số tài khoản/tên chủ tài khoản, lời nhắn;
  kiểm tra ngay trên máy (cùng luật với Go), máy chủ vẫn là phán quyết cuối.
- **SharePanel**: công tắc “Nhận đặt ảnh in / bản số” khi tạo link; thẻ link hiện mục
  **Đơn khách đặt** (`PhotoOrdersBlock`) với trạng thái, tổng tiền, liên hệ khách, dòng
  đơn, nút chuyển trạng thái hợp lệ, nút xác nhận/bỏ nhận tiền, tải gói lab ZIP, phiếu
  PDF/CSV (qua bảng chia sẻ native, file không qua cầu JS).
- Trạng thái/controller thuần ở `mobile/src/state/photoOrders.ts` (không import React,
  test ở `preview/photo-orders-test.ts`); mọi chuỗi mới có trong
  `mobile/src/i18n/{vi,en}.ts` và `web/{i18n.js,page.go}` cả hai ngôn ngữ.

## Quyền riêng tư và pháp lý

- Dữ liệu khách mới (tên, SĐT, email, ghi chú, dòng đơn, trạng thái) nêu trong
  `backend/internal/legal/web/privacy.html` (mục 1 Cấu hình bán hàng và mục 3 Người
  xem album), `legal_test.go` buộc chính sách nhắc bảng mới; `account_export.go` xuất
  và xoá tài khoản/xoá buổi chụp dọn đơn theo `ON DELETE CASCADE`.
- Xoá/thu hồi link: khách không xem/đặt được nữa; đơn còn lại cho studio tới khi xoá
  buổi chụp.
- Studio tự chịu trách nhiệm thu tiền, giao hàng, hoàn tiền và nghĩa vụ hoá đơn của
  mình; app chỉ ghi nhận đơn và tạo thông tin chuyển khoản.

## Giới hạn đã biết

- Email xác nhận cho khách (nếu có email hợp lệ), báo đơn mới cho studio, trạng thái
  và xác nhận thanh toán gửi best-effort ở nền: xem [docs/notifications.md](notifications.md).

- Không tự kết nối ngân hàng và không xác minh số dư; đối soát chuyển khoản là tuỳ
  chọn qua CSV/webhook có chữ ký (xem [docs/photo-payments.md](photo-payments.md)),
  không hoàn tiền tự động, chưa có cổng thanh toán (thẻ/ví).
- VietQR chỉ chuyển khoản vào tài khoản nội địa theo BIN Napas 6 chữ số studio nhập;
  chưa hỗ trợ QR thẻ/ví khác.
- Bản số chỉ ghi nhận đơn: chưa có cơ chế tự giao file bản số cho khách sau khi
  studio xác nhận (studio gửi thủ công hoặc dùng biên nhận giao ảnh).
- Gói lab dựng từ JPEG máy chủ có (RAW không được tráng, lấy JPEG nhúng/proxy/preview
  như xuất ảnh thường), không phải từ dữ liệu RAW.
- Chưa có màn hình danh sách đơn theo cả buổi chụp trên app (API có
  `GET /v1/sessions/{id}/photo-orders`; app hiện xem theo từng link trong SharePanel).
- Chưa quét VietQR bằng app ngân hàng thật trong CI; mới kiểm TLV/CRC/ma trận bằng test.
