# TN-20 — Đối soát chuyển khoản cho đơn ảnh

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/photo-payments` |
| Đợt | 7 — thương mại hoá trực tiếp |
| Migration được cấp | `0050_photo_payments.sql` |
| Vùng file chính | backend/internal/gallery (orders) + gói đối soát mới, api, mobile khu đơn ảnh, preview tests |
| Pull request | #57 |

## Vì sao

TN-18 đã cho khách đặt ảnh và chuyển khoản qua VietQR có mã đơn trong nội dung, nhưng studio vẫn phải
tự mở sao kê, dò từng dòng rồi bấm xác nhận tay. Đối soát tự động (dán/nhập sao kê ngân hàng hoặc
webhook cổng thanh toán có chữ ký) giúp chốt đơn ngay, giảm sót tiền và hoàn thiện vòng bán ảnh.

## Phạm vi

- Nhập sao kê: chấp nhận CSV (và/hoặc dán từng dòng) với cột ngày, số tiền, nội dung/chuyển khoản,
  mã giao dịch — nhận diện tiêu đề linh hoạt các cách gọi phổ biến vi/en, xử lý số tiền có dấu phân
  cách/đơn vị, mã hoá UTF-8/(có thể BOM), dòng lỗi báo rõ; có **chế độ xem trước (dry-run)** trả:
  giao dịch khớp đơn, khớp mơ hồ/nhiều mã, lệch tiền, không tìm thấy đơn, trùng giao dịch đã nhập;
  chỉ áp dụng khi studio xác nhận. Idempotent theo mã giao dịch ngân hàng (nhập lại không nhân bản),
  giao dịch trùng/đã dùng không tự gán lần nữa; cho phép gắn thủ công một giao dịch vào một đơn
  đang chờ trong phạm vi studio.
- Quy tắc khớp: trích mã đơn (dạng `DH-XXXXXXXX` của TN-18, chịu khoảng trắng/hoa-thường/dấu phân
  cách) từ nội dung; chỉ xét đơn của CHÍNH studio, trạng thái còn chờ thanh toán; số tiền chuyển
  **≥ tổng đơn** mới tự đánh dấu đã nhận tiền (đánh dấu kèm số tiền thực nhận, lệch thiếu không tự
  xác nhận mà xếp vào danh sách xem xét); một giao dịch không được gán cho hai đơn; một đơn không
  nhận hai giao dịch tự động. Ghi nhận người/thời điểm/thao tác (audit hoặc cột reconciled).
- Webhook cổng thanh toán (tuỳ chọn, cho triển khai thật sau này): endpoint công khai nhận JSON
  giao dịch (số tiền, nội dung, mã giao dịch, thời gian), xác thực chữ ký HMAC-SHA256 bằng khoá cấu
  hình (`PAYMENT_WEBHOOK_KEY`; thiếu khoá → 501, không nhận bừa), chống replay/idempotent theo mã
  giao dịch, giới hạn dung lượng/tần suất, trả lỗi rõ ràng; không gọi dịch vụ ngoài thật trong test
  (dùng httptest/signature tự sinh). Ghi rõ trong tài liệu đây là adapter chung, chưa gắn nhà cung
  cấp cụ thể nào.
- Migration duy nhất `0050_photo_payments.sql` (additive): bảng giao dịch ngân hàng/cổng thanh toán
  theo studio (mã giao dịch ngoài duy nhất theo nguồn+chủ, số tiền, nội dung, thời điểm, nguồn,
  trạng thái khớp) + liên kết với `photo_orders` (không lưu IP, không lưu thông tin thẻ); bộ nhớ +
  conformance memory+pg. Nội dung chuyển khoản có thể chứa tên người chuyển → cập nhật
  `backend/internal/legal/web/privacy.html` + `legal_test.go`; `store/pg/account_export.go` +
  `account_test.go` (export + xoá tài khoản, cascade theo chủ studio/đơn).
- API + mobile: import CSV (dry-run/apply), danh sách giao dịch (lọc chưa khớp/đã khớp/trùng), gắn
  thủ công, lịch sử; qua lớp `authz` studio (owner/editor thao tác; viewer đọc theo quy ước; người
  ngoài 404); mobile thêm khu “Đối soát chuyển khoản” trong Cài đặt/màn hình đơn ảnh: dán/nhập CSV,
  xem trước kết quả, xác nhận áp dụng, danh sách giao dịch + đơn đã thanh toán; state/controller
  thuần testable không React; **i18n vi/en** cho mọi chuỗi mới; API client; tsc.
- Tài liệu `docs/photo-payments.md`: định dạng CSV/tiêu đề chấp nhận, quy tắc khớp/lệch tiền, ví dụ
  webhook + chữ ký, giới hạn trung thực (không tự kết nối ngân hàng, chưa xác minh số dư, người
  giữ khoá có thể giả giao dịch). README 1–2 dòng.
- Test: Go unit parser/khớp (nhiều định dạng CSV, dấu tiếng Việt, số tiền, mã đơn biến thể, lệch
  tiền, trùng, hai studio không lẫn), store conformance memory+pg, webhook signature/replay/501,
  handler authz/ownership/rate/size, privacy/legal/export, preview tests, itest thật (tạo đơn TN-18
  → import CSV → tự khớp đã nhận tiền/trạng thái → nhập lại idempotent; webhook ký đúng → khớp).
  Không thêm dependency.

## Xong khi

- [x] Nhập CSV dry-run/apply đúng (khớp/lệch/trùng/mơ hồ), idempotent theo mã giao dịch, không gán
      chéo đơn/studio
- [x] Webhook xác thực chữ ký, idempotent, thiếu khoá 501; không lộ dữ liệu studio khác
- [x] Đơn tự chuyển sang đã nhận tiền/trạng thái đúng; gắn thủ công hoạt động; audit/lịch sử rõ
- [x] Dữ liệu mới trong privacy + export/xoá tài khoản + legal; mobile i18n vi/en
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
