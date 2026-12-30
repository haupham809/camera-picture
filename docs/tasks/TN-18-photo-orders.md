# TN-18 — Bán ảnh & đặt in cho khách

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/photo-orders` |
| Đợt | 6 — thương mại hoá trực tiếp |
| Migration được cấp | `0049_photo_orders.sql` |
| Vùng file chính | backend/internal/gallery (Go + web), store/pg + memory, api, mobile màn hình chia sẻ, preview tests |
| Pull request | #53 |

## Vì sao

Studio muốn khách đặt mua ảnh in/bản số ngay trên link album thay vì nhắn Zalo từng ảnh. Khách chọn
ảnh, cỡ in, số lượng → nhận mã đơn + thông tin chuyển khoản kèm mã VietQR; studio nhận đơn, xác
nhận, xuất file sẵn sàng gửi lab. Đây là nguồn thu bán thêm trực tiếp mà studio không cần phần mềm
khác.

## Phạm vi

- Cấu hình bán hàng theo studio/tài khoản chủ: bật/tắt nhận đơn, danh sách cỡ in + giá **do studio
  tự đặt** (số nguyên VND, không hardcode giá/đơn vị kinh doanh), giá bản số (tuỳ chọn), thông tin
  chuyển khoản (mã ngân hàng/BIN Napas, số tài khoản, tên chủ tài khoản), lời nhắn; validate chặt,
  authz studio (owner/editor sửa, member khác đọc theo quy ước).
- Link album có cờ **nhận đặt ảnh** (mặc định tắt; bật khi tạo link; hiện trong danh sách link) —
  thêm cột vào `gallery_shares` + bảng `photo_orders` / `photo_order_items` (snapshot ảnh + tên file
  + cỡ + số lượng + đơn giá + thành tiền, tổng tiền, mã đơn, tên/SĐT/email/ghi chú khách, trạng
  thái, thời gian) trong migration duy nhất `0049_photo_orders.sql` (additive) + memory + conformance.
  Không lưu IP.
- Trang khách `/g/{token}` (gallery web; **bắt buộc i18n vi/en** theo TM-08 — chuỗi mới có cả hai
  ngôn ngữ; giữ CSP hash + Trusted Types, không innerHTML/script/style ngoài): khi link bật đặt ảnh,
  khách thêm ảnh vào giỏ, chọn cỡ in/số lượng hoặc bản số, xem tạm tính **do server tính** (không
  tin giá từ client), nhập tên + SĐT/email (validate), gửi đơn → nhận mã đơn + thông tin chuyển
  khoản + **mã VietQR (EMVCo/Napas 247)** đúng chuẩn (TLV + CRC16-CCITT, số tiền, nội dung là mã
  đơn; test CRC/trường dữ liệu; tự sinh QR, không thêm thư viện/dịch vụ ngoài); khách xem lại trạng
  thái đơn bằng mã đơn (hoặc giữ trong tab) nếu hợp lý. Chặn link thu hồi/hết hạn/chưa mở mật khẩu;
  ảnh phải thuộc đúng link và lọt bộ lọc; chống thổi phồng (giới hạn số ảnh/đơn, số lượng, body,
  rate limit, idempotency/chống bấm trùng bằng khoá client hoặc tương đương).
- Studio/mobile + API: danh sách/chi tiết đơn của link/buổi chụp (authz studio; người ngoài 404),
  chuyển trạng thái rõ ràng (chờ xác nhận → đã xác nhận → đang chuẩn bị/đã giao → huỷ; chuyển hợp
  lệ, idempotent, lịch sử/thời gian), xác nhận đã nhận tiền (đánh dấu thủ công — không tự động
  xác minh chuyển khoản ngân hàng); xuất **gói file cho lab** (ZIP ảnh đã cắt đúng tỉ lệ cỡ in,
  dpi hợp lý, đặt tên theo đơn/ảnh, không đóng watermark; dùng pipeline render/export hiện có, giới
  hạn đồng thời/TTL) + **phiếu đơn** CSV/PDF để gửi lab/khách; thông báo cho chủ album khi có đơn
  mới qua kênh sự kiện sẵn có nếu gọn.
- Privacy/legal: dữ liệu khách mới (tên/SĐT/email/ghi chú) → cập nhật
  `backend/internal/legal/web/privacy.html` + `legal_test.go`; `store/pg/account_export.go` +
  `account_test.go` (export + xoá tài khoản với bảng đơn); nêu rõ studio tự chịu trách nhiệm thu
  tiền/giao hàng, app chỉ ghi nhận đơn.
- Mobile: cấu hình bán hàng trong Cài đặt; công tắc nhận đặt ảnh khi tạo link; danh sách/chi tiết
  đơn trong màn hình chia sẻ (trạng thái, tổng tiền, liên hệ khách, nút đổi trạng thái/xác nhận
  nhận tiền, tải gói lab/phiếu đơn); state/controller thuần testable không React; i18n vi/en; API
  client; tsc.
- Tài liệu `docs/photo-orders.md`: luồng khách/studio, bảng giá do studio đặt, VietQR, giới hạn
  trung thực (không tự đối soát ngân hàng, không xử lý hoàn tiền tự động, chưa tích hợp cổng thanh
  toán); README 1–2 dòng.
- Test: Go store conformance memory+pg, tính tiền server-side chống sửa giá client, trạng thái
  hợp lệ/idempotent, VietQR payload/CRC, gói lab ZIP/phiếu đơn, handler công khai (token/mật
  khẩu/thu hồi/hết hạn/lọc/rate/idempotency) + owner (authz studio/404), privacy/legal/export,
  preview tests, itest thật (tạo link đặt ảnh → khách đặt → chủ thấy đơn → xác nhận → tải gói
  lab; thu hồi 404). Không thêm dependency.

## Xong khi

- [x] Khách đặt được trên link (chọn ảnh/cỡ/số lượng/bản số), tổng tiền server tính, mã đơn +
      VietQR đúng chuẩn
- [x] Studio quản lý đơn/trạng thái, xác nhận nhận tiền, tải gói file lab + phiếu đơn
- [x] Dữ liệu khách trong privacy + export/xoá tài khoản + legal; chữ trang khách có vi/en
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-30 — làm TN-18 (chờ duyệt)

**Quyết định**

- Cấu hình bán hàng là một dòng mỗi studio (`photo_order_settings`), ghi đè toàn bộ bằng `PUT`,
  validate chặt ở cả Go và app (cùng luật); bật nhận đơn đòi ít nhất một cỡ in hoặc giá bản số và
  đủ BIN/số tài khoản/tên chủ tài khoản. Không hardcode giá nào; mọi giá là số nguyên VND studio tự
  đặt. Link chỉ tạo được với `"orders": true` khi studio đã bật cấu hình.
- Giá và tạm tính do máy chủ tính lại từ bảng giá lúc quote và lúc tạo đơn; request của client
  KHÔNG có trường giá/tổng (gửi kèm bị từ chối do decode nghiêm ngặt). Ảnh phải lọt bộ lọc của link
  qua `Repo.Photo`; dòng đơn là bản chụp, không khoá ngoại tới `images`.
- Mã đơn `DH-XXXXXXXX` (8 ký tự từ bảng chữ bỏ 0/O/1/I, 32^8) duy nhất toàn cục; khoá idempotency
  bắt buộc 8..64 ký tự, duy nhất trong một link (trả lại đơn cũ, `200` thay vì tạo mới).
- Trạng thái: `pending → confirmed → preparing|delivered`; huỷ được từ `pending/confirmed/preparing`;
  cùng trạng thái idempotent (không thêm lịch sử, không đổi `updatedAt`); chuyển sai `409
  order_state`. Xác nhận nhận tiền (`PUT .../paid`) là thao tác thủ công, idempotent, giữ thời điểm
  đầu.
- VietQR EMVCo/Napas 247: `00=01`, `01=12`, `38` (GUID `A000000727`, BIN 6 số + số tài khoản,
  `QRIBFTTA`), `53=704`, `54`=số tiền, `58=VN`, `59`=tên chủ tài khoản ASCII hoá ≤25 ký tự,
  `62/05`=mã đơn, `63`=CRC-16/CCITT-FALSE. Ma trận QR (ISO/IEC 18004 byte mode, mức M, v1–40) được
  port sang Go từ `mobile/src/features/share/qr.ts` — không thêm thư viện/dịch vụ ngoài; trang
  khách vẽ canvas từ ma trận server trả, không innerHTML, CSP hash + Trusted Types giữ nguyên.
- Gói lab ZIP dựng trực tuyến (stream, không file tạm nên không có TTL dọn file): mỗi bản in một
  JPEG, thư mục `<mã đơn>/`, tên `<STT>-<tên>-<rộng>x<cao>mm-<bản>.jpg`, dùng pipeline
  `export.Renderer` hiện có (màu/LUT studio, KHÔNG watermark), cắt giữa đúng tỉ lệ cỡ in, đích
  300 DPI chặn cạnh dài 4500 px. Giới hạn 2 ZIP lab đồng thời/tiến trình, 1 ZIP/đơn, 30 phút/lượt,
  60 giây/ảnh. Bản số không vào ZIP; đơn chỉ bản số `400`, đơn đã huỷ `409`.
- Phiếu đơn CSV (UTF-8 BOM, tiêu đề + tổng theo vi/en qua `Accept-Language`) và PDF A4 dùng lại bộ
  raster hoá phông Be Vietnam Pro của biên nhận (tự xuống trang, ghi chú studio tự chịu trách nhiệm
  thu tiền/giao hàng, app không đối soát ngân hàng).
- Sự kiện: thêm `KindOrder` vào `internal/events` (SSE phát `order` kèm `shareId`); app nghe như
  `feedback` để làm mới danh sách link/đơn.
- Legal/privacy: `privacy.html` thêm mục “Cấu hình bán hàng” (mục 1) và đơn đặt ảnh trong dữ liệu
  khách (mục 3, 6); `legal_test.go` phủ `photo_order_settings`, `photo_orders`, `photo_order_items`;
  `account_export.go` có `photoOrderSettings`, `photoOrders`, `photoOrderItems`; xoá tài khoản/buổi
  chụp xoá theo `ON DELETE CASCADE`; test seed/export/xoá đã cập nhật.
- Mobile: mục “Bán ảnh & đặt in” trong Cài đặt; công tắc nhận đặt ảnh khi tạo link; thẻ link có
  `PhotoOrdersBlock` (trạng thái, tổng tiền, liên hệ khách, nút chuyển trạng thái, xác nhận nhận
  tiền, tải gói lab ZIP + phiếu PDF/CSV qua bảng chia sẻ native); state/controller thuần ở
  `mobile/src/state/photoOrders.ts`; chuỗi vi/en đủ khoá trong `i18n/{vi,en}.ts` và
  `web/{page.go,i18n.js}`.

**Đã thử (trong worktree)**

- `bash .claude/skills/camera-code-check/scripts/check.sh --full` — xem kết quả cuối.
- Go: `gofmt -l .` rỗng, `go vet ./...` sạch. `go test -p 2 -count=1 -race -timeout 20m -v ./...`
  với Postgres `cam_31` + MinIO `127.0.0.1:9110`: 44 package ok, 0 SKIP; duy nhất
  `TestPageLanguageVariants` đỏ vì token `{{ord.lookupPh}}` có chữ hoa (regex token chỉ nhận
  chữ thường) — đã hạ chữ token trong `index.html`/`page.go`, test trang xanh. Sau khi gộp
  `origin/develop` (studio-live) chạy lại `-race` cho `internal/gallery`, `internal/api`,
  `internal/events`, `internal/legal`, `internal/store/pg`: 5/5 ok, 0 FAIL, 0 SKIP.
- Test mới Go: `TestValidateOrderSettings`, `TestCleanCustomer`, `TestPriceOrderServerSide`,
  `TestCRC16CCITT`, `TestVietQRPayload`, `TestQRCodeBasic`, `TestUnsignedOrderState`,
  `TestRepoPhotoOrders` (memory + pg), `TestPhotoOrdersHTTP` (memory + pg: authz/404, cờ orders,
  tạm tính server, chống trường giá client, idempotency, trạng thái + idempotent, nhận tiền,
  gói lab ZIP đúng tên/JPEG, CSV/PDF vi/en, đơn chỉ bản số, đơn huỷ, tắt nhận đơn, mật khẩu,
  thu hồi 404, rate limit/body limit); legal; `TestNoRowSurvivesAccountDeletion`,
  `TestExportCoversEveryTable`, `TestExportIsOwnCompleteAndHasNoSecrets`.
- Preview: `npm test` (gồm `photo-orders-test.ts` nối cuối `scripts.test`), `npm run typecheck`,
  `npx vite build` (đã xoá `preview/dist`); mobile `npx tsc --noEmit`.
- Khởi động lại server (rate limit đăng ký tính trong RAM) giữa các lượt itest; build
  `backend/cmd/api`, chạy cổng 8471 với DB `cam_31`, bucket `cam-31`,
  `ITEST_STRICT=1 API_BASE=http://127.0.0.1:8471 npx tsx itest.ts`: trước gộp 423 đạt/0 hỏng/
  0 bỏ qua; sau gộp develop (có cả studio-live) 440 đạt, 0 hỏng, 0 bỏ qua (gồm tạo link đặt ảnh →
  khách quote/đặt → VietQR/CRC → chủ thấy đơn → trạng thái → xác nhận nhận tiền → tải gói lab ZIP +
  CSV/PDF → người ngoài 404 → thu hồi 404). Server đã tắt sau khi chạy.
- Gộp `origin/develop` (e90800e, feature/studio-live): xung đột README, `i18n/vi.ts`,
  `i18n/en.ts`, `preview/package.json` — giữ cả hai phía; chuỗi `scripts.test` có cả
  `studio-live-test.ts` rồi `photo-orders-test.ts` ở cuối.

**CHƯA kiểm chứng**

- Chưa quét mã VietQR bằng app ngân hàng thật / thiết bị thật; chỉ kiểm cấu trúc TLV, CRC và ma
  trận QR bằng test (bộ vẽ canvas mới chạy trên trình duyệt thật được dùng qua itest fetch HTML,
  chưa bấm tay trên trang khách).
- Chưa chạy trên iOS/Android thật: form cấu hình bán hàng, thẻ đơn trong SharePanel, tải gói lab/
  phiếu qua bảng chia sẻ native (chỉ `tsc` + preview Node, chưa xcodebuild vì không sửa Swift).
- Chưa thử với ảnh RAW lớn/ảnh hỏng trong gói lab; mới thử ảnh preview JPEG nhỏ trên MinIO thật.
- PDF phiếu đơn mới kiểm header/%%EOF kích thước trong itest và render qua test Go; chưa mở bằng
  trình đọc PDF thật để soi bố cục từng dòng (chữ dài có thể bị cắt).
- Chưa thử đồng thời nhiều ZIP lab để chạm `429 download_busy` thật.

**Việc còn lại**

- Quét thử VietQR bằng app ngân hàng hỗ trợ Napas 247 và đặt hàng thử trên trang `/g/{token}` bằng
  trình duyệt thật (vi và en), đặc biệt vẽ canvas QR và luồng lưu mã đơn trong localStorage.
- Rà bố cục PDF phiếu đơn khi đơn nhiều dòng/nhiều trang; cân nhắc thêm màn hình danh sách đơn
  theo cả buổi chụp trong app (API đã có).
- Xem xét cơ chế giao bản số tự động sau khi studio xác nhận (hiện studio gửi thủ công).
