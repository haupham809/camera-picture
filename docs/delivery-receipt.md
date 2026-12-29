# Biên nhận giao ảnh có chữ ký khách

Khi giao ảnh, studio cần bằng chứng khách đã xem và chấp nhận danh sách ảnh đã
giao. Link album có thể bật **biên nhận giao ảnh** (mặc định tắt): khách mở trang
`/g/{token}`, nhập họ tên, ghi chú (tuỳ chọn), vẽ chữ ký rồi xác nhận. Máy chủ chốt
một bản chụp danh sách ảnh tại thời điểm đó, ký HMAC-SHA256 và cho cả khách lẫn chủ
album tải PDF A4 mang thương hiệu studio.

> **Đây là bằng chứng nội bộ, không phải chữ ký số hợp pháp.** Khoá ký HMAC nằm ở
> máy chủ và do chính studio/vận hành giữ; biên nhận không có chứng thư của bên thứ
> ba, không chứng minh danh tính pháp lý của người ký, và chưa thay thế chữ ký
> điện tử có chứng thực theo quy định. Muốn dùng trước Toà hoặc bên thứ ba cần luật
> sư rà soát thêm.

## Dữ liệu lưu

Migration duy nhất `0048_delivery_receipts.sql` (chỉ thêm cột có mặc định và bảng mới):

- `gallery_shares.receipt_enabled boolean NOT NULL DEFAULT false` — cờ bật khi tạo link.
- `gallery_receipts`:

| Cột | Ý nghĩa |
|---|---|
| `id` | UUID biên nhận |
| `share_id` | FK `gallery_shares(id) ON DELETE CASCADE` |
| `name`, `note` | Họ tên và ghi chú khách tự nhập (đã chuẩn hoá như nhận xét) |
| `photos` | JSONB `[{imageId, filename}]` — **bản chụp** danh sách ảnh lọt bộ lọc của link lúc xác nhận, theo thứ tự chụp |
| `photo_count` | Tổng số ảnh trong bản chụp (CHECK khớp `jsonb_array_length`) |
| `signature_png` | Chữ ký đã chuẩn hoá thành PNG 8-bit (mất metadata), tối đa 1 MB sau chuẩn hoá |
| `signature_mac` | HMAC-SHA256 (32 byte) trên nội dung đã chuẩn |
| `key_id` | 8 byte đầu SHA-256 của khoá đã ký (nhãn chọn khoá khi xoay) |
| `code_hash` | SHA-256 của mã xác nhận; **không lưu mã thô** |
| `confirmed_at`, `reopened_at` | Thời điểm xác nhận; có `reopened_at` nghĩa là bản cũ đã được chủ mở lại |

Index `gallery_receipts_current` unique theo `share_id` với `WHERE reopened_at IS NULL`
bảo đảm mỗi link chỉ có một biên nhận hiện hành. **Không có cột địa chỉ mạng và
không lưu IP**; bộ đếm chống spam dùng cùng cơ chế băm `gallery_hits` như các route
khách khác.

Snapshot là dữ liệu chép, không dùng khoá ngoại tới `images`: ảnh bị loại, xoá,
đổi tên hay thêm sau này không làm đổi biên nhận cũ. Xoá link/buổi chụp/tài khoản
xoá biên nhận theo `ON DELETE CASCADE`; file xuất tài khoản có mục `clientReceipts`
(kèm ảnh chữ ký base64) và `shares[].receiptEnabled`.

## Luồng

1. App tạo link với `"receipt": true` (công tắc “Biên nhận giao ảnh” trong SharePanel).
   Thiếu khoá `RECEIPT_KEY` thì tạo link bật biên nhận bị từ chối `400 invalid_input`,
   không bao giờ ký bằng khoá bịa.
2. `/info` của link bật biên nhận trả thêm `receipt: true`; nếu đã có biên nhận hiện
   hành trả `receiptConfirmed: {id, name, confirmedAt, count, code}`.
3. Trang khách vẽ mục “Xác nhận đã nhận ảnh” (vi/en): họ tên, ghi chú, canvas chữ
   ký vẽ bằng pointer (nền trắng, nét đen), gửi PNG nhỏ dạng base64 tới
   `POST /g/{token}/receipt`. Chữ ký trắng trơn bị từ chối.
4. Máy chủ kiểm link còn hiệu lực + đã mở mật khẩu (`h.open`), cờ biên nhận, dữ
   liệu, giới hạn tốc độ (20 lượt/15 phút/địa chỉ+link), rồi trong **cùng giao dịch**
   với khoá dòng link: kiểm chưa có biên nhận hiện hành, chụp danh sách ảnh đang lọt
   bộ lọc (giống hệt định nghĩa ảnh khách thấy), ký HMAC, lưu.
5. Khách tải PDF qua `GET /g/{token}/receipt/pdf` (chỉ khi link còn hiệu lực, đúng
   mật khẩu nếu có, và có biên nhận hiện hành). Chủ album xem/tải qua API có xác
   thực + authz studio.

## Xác nhận trùng và mở lại — quyết định

**Một biên nhận hiện hành mỗi link, giữ lịch sử các lần trước** (cùng mô hình với
chốt danh sách ảnh):

- Khách xác nhận lần hai khi đã có biên nhận hiện hành nhận `409 receipt_exists`.
- Chủ album gọi `POST /v1/shares/{shareID}/receipts/{receiptID}/reopen` để mở lại:
  bản hiện hành có `reopened_at` và trở thành lịch sử; khách xác nhận lại sẽ tạo
  biên nhận mới với snapshot mới tại thời điểm đó. Gọi lại idempotent, không đổi
  thời điểm mở lại lần đầu; mở lại bằng id cũ không huỷ bản mới.
- `GET /v1/shares/{shareID}/receipts` trả mọi lần, mới nhất trước.
  `GET /v1/shares/{shareID}/receipt/pdf` dựng PDF của bản hiện hành; thêm `?id=`
  để lấy bản lịch sử. Khách chỉ tải được bản hiện hành nên sau khi mở lại trả 404
  cho tới khi khách xác nhận lại.

## API

| Method | Đường dẫn | Quyền | Ghi chú |
|---|---|---|---|
| POST | `/v1/sessions/{id}/shares` | quản lý link | Thêm `"receipt": true` để bật |
| GET | `/v1/sessions/{id}/shares` | xem | Mỗi link có `receipt` (khi bật) và `receiptSummary` hiện hành |
| GET | `/v1/shares/{shareID}/receipts` | xem studio | `{receipts: [{id, shareId, name, note, confirmedAt, reopenedAt, count, photos, signaturePngBase64, code, verified}]}` |
| POST | `/v1/shares/{shareID}/receipts/{receiptID}/reopen` | quản lý link | 204; người ngoài/khác chủ 404 |
| GET | `/v1/shares/{shareID}/receipt/pdf[?id=]` | xem studio | `application/pdf`; mặc định bản hiện hành |
| POST | `/g/{token}/receipt` | token link | `{name, note, signaturePngBase64}` → 201 `{id, name, note, confirmedAt, count, code}` |
| GET | `/g/{token}/receipt/pdf` | token link | PDF bản hiện hành; chưa có 404 |

Mã lỗi ổn định mới: `receipt_exists` (409), `receipt_invalid` (409 — chữ ký HMAC
không khớp nội dung đã lưu). Thiếu khoá biên nhận ở các thao tác đọc/ký trả
`501 not_configured`. Link sai, hết hạn, thu hồi đều 404 giống nhau; link có mật
khẩu chưa mở khoá trả `401 password_required`.

## Ký và kiểm

- Khoá: `RECEIPT_KEY` (base64 đúng 32 byte). Nếu để trống, server đọc
  `PROVENANCE_KEY` cùng định dạng. Không có khoá thì tính năng tắt rõ ràng: tạo link
  bật biên nhận 400, xác nhận/PDF/đọc biên nhận 501 `not_configured`.
- Payload chuẩn (`ReceiptPayload`): chuỗi miền `hfoto-delivery-receipt-v1` rồi các
  trường có tiền tố độ dài 4 byte: id, shareId, sessionId, ownerId, name, note,
  confirmedAt (RFC3339Nano UTC), SHA-256 của PNG chữ ký, số ảnh, từng cặp
  imageId/filename theo thứ tự snapshot. `signature_mac = HMAC-SHA256(RECEIPT_KEY,
  payload)`.
- Mã xác nhận (`code`, dạng `XXXX-XXXX-XXXX` hiển thị trên PDF) suy lại được từ
  `id + signature_mac` bằng SHA-256 theo miền riêng; cơ sở dữ liệu chỉ giữ
  `code_hash = SHA-256(domain + code)`.
- Mỗi lần đọc, máy chủ kiểm lại HMAC (thử khoá hiện hành và các khoá cũ có
  `key_id` khớp) và `code_hash`. Biên nhận bị sửa trả `verified: false`; dựng PDF
  từ bản không hợp lệ bị từ chối `409 receipt_invalid` thay vì in ra bằng chứng sai.

### Xoay khoá

1. Sinh khoá mới: `openssl rand -base64 32`, đặt vào `RECEIPT_KEY`.
2. Chuyển khoá cũ sang `RECEIPT_KEY_PREVIOUS` (một hoặc nhiều khoá base64, phân tách bằng
   dấu phẩy). Server vẫn kiểm được biên nhận cũ đã ký bằng khoá trong danh sách này.
3. Biên nhận mới ký bằng khoá hiện hành (`key_id` mới). Sau khi mọi biên nhận cũ
   không còn cần đọc (hết hạn link/xoá dữ liệu theo chính sách lưu giữ), bỏ
   `RECEIPT_KEY_PREVIOUS`. Biên nhận ký bằng khoá đã bỏ sẽ `verified: false` và PDF bị
   từ chối — hãy giữ khoá cũ ít nhất bằng thời hạn lưu giữ biên nhận dự kiến.
4. Mất `RECEIPT_KEY` và mọi khoá cũ nghĩa là không kiểm/dựng PDF cho biên nhận cũ
   được nữa (dữ liệu vẫn còn nhưng không chứng minh được nguyên vẹn).

## PDF

Không thêm dependency: `backend/internal/gallery/receiptpdf.go` dựng PDF 1.4 thủ công.
Mỗi trang A4 (`/MediaBox [0 0 595.28 841.89]`) là một ảnh JPEG 1240×1754 px (150 DPI)
nhét dạng XObject `/DCTDecode` / DeviceRGB. Chữ được raster hoá bằng phông
**Be Vietnam Pro** nhúng sẵn của dự án (`internal/imaging/watermark`) nên tiếng Việt
đủ dấu không phụ thuộc phông trong máy chủ hay trình đọc. Nội dung gồm: tên studio,
logo và màu nhấn từ thương hiệu album hiện tại (nếu có; không có thì dùng `hfoto` /
`#4c8dff`), tên khách, thời gian xác nhận (UTC), tổng số ảnh, ghi chú (tối đa 10 dòng trên PDF, bản đầy đủ vẫn nằm trong API/export),
hình chữ ký, mã biên nhận, mã xác thực, danh sách ảnh (STT, tên file, mã ảnh; tự sang trang) và
dòng ghi chú “bằng chứng nội bộ, không phải chữ ký số hợp pháp”. Nhãn PDF tiếng
Việt/Anh theo `Accept-Language` của yêu cầu (cùng quy tắc trang khách).

Lưu ý: snapshot PDF luôn ghi tên file ảnh kể cả khi link tắt `showFilenames`, vì
biên nhận là bằng chứng danh sách đã giao — khách xác nhận xong thấy tên file trong
PDF của chính họ.

## Trang khách và mobile

- Web (`backend/internal/gallery/web`): chuỗi mới có cả vi/en trong `pageTexts`
  (`page.go`) và `MESSAGES` (`i18n.js`); luật thuần ở `receipt.js`; CSP hash tự tính
  lại vì `receipt.js` nối vào `appJS`; vẫn không `innerHTML`/script/style ngoài,
  `require-trusted-types-for 'script'`. Chữ ký vẽ bằng pointer trên canvas 800×240
  (CSS co giãn), xuất PNG data URL. Trang tự hỏi lại `/info` khi quay lại tab để thấy
  mở lại/xác nhận từ máy khác.
- Mobile: `SharePanel` có công tắc “Biên nhận giao ảnh”; thẻ link hiện
  `receiptSummary` (tên khách, thời gian, số ảnh), nút “Tải biên nhận PDF” (qua
  `ApiClient.receiptPdfSource` + `DeviceExporter.saveReceiptPdf`, bytes không đi qua
  cầu JS) và nút “Cho khách xác nhận lại”; trạng thái ở `state/shareReceipt.ts`
  (không import React, test ở `preview/share-receipt-test.ts`). Mọi chuỗi mới có
  trong `i18n/{vi,en}.ts`.

## Giới hạn trung thực

- Máy chủ là bên tạo và giữ khoá; chủ album có quyền mở lại, thêm bớt ảnh giữa các
  lần xác nhận. Biên nhận chứng minh *máy chủ đã thấy khách bấm xác nhận với dữ
  liệu này tại thời điểm này*, không chứng minh khách đã xem từng ảnh hay đúng là
  người đó ngoài đời.
- Chữ ký là ảnh nét vẽ do khách gửi, có thể là bất kỳ hình gì; không có OTP/CCCD.
- Không lưu IP; chỉ có bộ đếm chống spam băm như các route khách khác.
- Khoá HMAC nằm trên máy chủ: người đọc được khoá và sửa được DB cùng lúc có thể
  tạo biên nhận giả. Sao lưu DB phải đi kèm quản lý khoá như `STORAGE_SECRET_KEY`.
- Ảnh chữ ký là dữ liệu cá nhân của khách, được nêu trong chính sách quyền riêng tư,
  xuất theo file dữ liệu tài khoản và xoá cùng link/buổi chụp/tài khoản.
