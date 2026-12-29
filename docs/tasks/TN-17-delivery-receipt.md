# TN-17 — Biên nhận giao ảnh có chữ ký khách

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/delivery-receipt` |
| Đợt | 5 — thương mại hoá |
| Migration được cấp | `0048_delivery_receipts.sql` |
| Vùng file chính | backend/internal/gallery (Go + web), api, mobile SharePanel, preview tests |
| Pull request | #49 |

## Vì sao

Khi giao ảnh cho khách, studio cần bằng chứng khách đã xem và chấp nhận danh sách ảnh đã
giao để tránh tranh chấp. Trang album khách có nút xác nhận + ký tên và sinh biên nhận PDF mang
thương hiệu studio là giá trị bán thêm cho gói studio.

## Phạm vi

- Link album có cờ **biên nhận** (mặc định tắt; bật khi tạo link trong mobile; hiện trong danh sách
  link). Migration duy nhất được phép: `0048_delivery_receipts.sql` (additive: cột cờ trên
  `gallery_shares` + bảng `gallery_receipts` lưu biên nhận) + bộ nhớ + conformance memory+pg.
- Trang khách `/g/{token}` (gallery web; **bắt buộc i18n vi/en** theo TM-08 — mọi chuỗi mới phải có
  cả hai ngôn ngữ theo cơ chế `web/i18n.js`/pageTexts; giữ CSP hash + Trusted Types, không
  innerHTML/script/style ngoài): khi link bật biên nhận, khách có mục "Xác nhận đã nhận ảnh": nhập
  họ tên, ghi chú (tuỳ chọn), vẽ chữ ký bằng canvas/pointer (lưu nét/serialized hoặc PNG nhỏ có
  giới hạn kích thước), xác nhận; chặn khi link thu hồi/hết hạn/chưa mở mật khẩu; chặn biên nhận
  trùng (quyết định rõ: một biên nhận hiện hành mỗi link, có thể tạo lại khi chủ mở lại hoặc giữ
  lịch sử — nêu cách xử lý và test).
- Snapshot lúc khách xác nhận: danh sách ảnh đã giao (id + tên file ảnh còn lọt bộ lọc của link tại
  thời điểm đó — gồm cả ảnh bị bỏ qua sau này không làm thay đổi biên nhận cũ), tổng số, thời gian,
  tên/signature; ký HMAC-SHA256 (hoặc Ed25519, thư viện chuẩn) bằng khoá server để phát hiện sửa
  biên nhận; lưu hash mã xác nhận. Không lưu IP.
- API + PDF: chủ album xem biên nhận của link (owner/authz studio) và tải PDF A4 có thương hiệu
  studio (album branding nếu có), tên khách, thời gian, danh sách ảnh, hình chữ ký, mã xác thực;
  khách tải được PDF qua token link (chỉ khi có biên nhận và link còn hiệu lực). PDF hợp lệ (dùng
  cách đơn giản không thêm dependency; nếu dựng bằng ảnh raster để có tiếng Việt đủ dấu thì dùng
  font nhúng sẵn của dự án — ghi rõ cấu trúc, kiểm tra file hợp lệ/giải mã ảnh được); người ngoài
  404 như cũ; link thu hồi/hết hạn 404.
- Privacy/legal: bảng dữ liệu mới chứa tên khách/chữ ký/ghi chú → cập nhật
  `backend/internal/legal/web/privacy.html` + `legal_test.go` (TestPrivacyCoversEveryTable); cập
  nhật `backend/internal/store/pg/account_export.go` + `account_test.go` (export và xoá tài khoản
  với `gallery_receipts`/cờ mới); nêu rõ biên nhận là bằng chứng nội bộ, không phải chữ ký số hợp
  pháp đã xác thực.
- Mobile: công tắc "Biên nhận giao ảnh" khi tạo link; màn hình quản lý link hiện trạng thái biên
  nhận (tên khách, thời gian), nút tải PDF; state/controller testable không React; i18n vi/en; API
  client; tsc.
- Tài liệu `docs/delivery-receipt.md`: luồng, dữ liệu lưu, cách ký/kiểm, giá trị pháp lý & giới hạn
  trung thực, cách mở lại/tạo lại; README 1–2 dòng.
- Test: Go repo conformance memory+pg (tạo/đọc/theo link, xoá dây chuyền theo link/tài khoản,
  snapshot ổn định), handler (công khai: token/expires/revoked/password/validation/rate limit;
  owner: authz studio/ownership 404; PDF), PDF hợp lệ, legal/account export, preview tests, itest
  thật (tạo link receipt → khách xác nhận → chủ đọc/tải PDF → thu hồi 404).

## Xong khi

- [x] Khách xác nhận được, biên nhận chốt snapshot danh sách ảnh và không đổi khi link/ảnh đổi sau đó
- [x] Chủ album xem/tải PDF đúng thương hiệu; khách tải được PDF; người ngoài/link thu hồi 404
- [x] Dữ liệu mới trong privacy + export/xoá tài khoản + legal test; chữ trên trang có cả vi/en
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-29

**Quyết định**

- Migration additive `0048_delivery_receipts.sql`: thêm `gallery_shares.receipt_enabled`
  (mặc định false) và bảng `gallery_receipts` (name, note, photos JSONB, photo_count,
  signature_png, signature_mac, key_id, code_hash, confirmed_at, reopened_at; FK
  `share_id ON DELETE CASCADE`; unique index `gallery_receipts_current` cho
  `WHERE reopened_at IS NULL`). Không có cột IP.
- Snapshot lấy `[{imageId, filename}]` theo đúng định nghĩa ảnh khách thấy (`visibleFrom`
  ở Postgres / `memShare.visible` ở bộ nhớ), trong CÙNG giao dịch khoá dòng link với bước
  kiểm biên nhận hiện hành và chèn (Postgres có thêm unique partial index chặn hai lượt
  song song). Lưu JSONB không FK tới `images` nên loại/xoá/đổi tên/ảnh mới sau đó không
  đổi biên nhận cũ; xoá link/buổi chụp/tài khoản cascade theo.
- **Trùng/mở lại:** một biên nhận hiện hành mỗi link (giống chốt ảnh). Khách xác nhận
  lần hai nhận `409 receipt_exists`. Chủ album mở lại bằng
  `POST /v1/shares/{shareID}/receipts/{receiptID}/reopen` (idempotent): bản hiện hành
  có `reopened_at`, thành lịch sử, guest xác nhận lại tạo biên nhận mới với snapshot mới.
  `GET /v1/shares/{shareID}/receipts` trả lịch sử mới nhất trước; PDF chủ mặc định bản
  hiện hành, `?id=` lấy bản lịch sử; khách chỉ tải bản hiện hành (sau mở lại 404 tới khi
  xác nhận lại).
- **Ký/kiểm:** HMAC-SHA256 trên payload có tiền tố độ dài (miền
  `hfoto-delivery-receipt-v1`, id, shareId, sessionId, ownerId, name, note,
  confirmedAt RFC3339Nano UTC, SHA-256 PNG chữ ký, count, từng cặp imageId/filename).
  Khoá `RECEIPT_KEY` (base64 32 byte; để trống thì đọc `PROVENANCE_KEY`), khoá cũ
  `RECEIPT_KEY_PREVIOUS` (danh sách phân tách dấu phẩy) chỉ để kiểm; `key_id` = 8 byte
  đầu SHA-256 khoá để chọn khoá. Thiếu khoá: tạo link bật biên nhận bị từ chối
  `400 invalid_input`; xác nhận/đọc/PDF trả `501 not_configured` — không bịa chữ ký.
  Mã xác nhận 12 hex (`XXXX-XXXX-XXXX`) suy lại từ id + HMAC; DB chỉ lưu `code_hash`.
  Mỗi lần đọc kiểm lại HMAC + code_hash (`verified`); PDF từ bản sai trả
  `409 receipt_invalid`.
- **Chữ ký khách:** canvas pointer 800×240 nền trắng nét đen trong cửa sổ xác nhận,
  gửi PNG base64 (body route riêng ≤ 2 MB); server chuẩn hoá bằng
  `watermark.NormalizeImage`, từ chối ảnh rỗng/trắng trơn/không phải PNG-JPEG, PNG sau
  chuẩn hoá ≤ 1 MB; giới hạn 20 lượt/15 phút/link+IP băm.
- **PDF:** tự viết PDF 1.4 trong `receiptpdf.go`, không thêm dependency: A4
  `/MediaBox [0 0 595.28 841.89]`, mỗi trang là ảnh JPEG 1240×1754 (150 DPI) nhét dạng
  XObject `/DCTDecode` `/DeviceRGB`; chữ raster hoá bằng Be Vietnam Pro nhúng sẵn nên
  tiếng Việt đủ dấu không phụ thuộc phông hệ thống. Nội dung: thương hiệu studio hiện
  tại (tên, logo, màu nhấn; mặc định `hfoto`/`#4c8dff`), tên khách, thời gian UTC, tổng
  số ảnh, ghi chú (tối đa 10 dòng trên PDF), hình chữ ký, mã biên nhận, mã xác thực,
  danh sách ảnh (STT, tên file, mã ảnh) tự sang trang, ghi chú “bằng chứng nội bộ, không
  phải chữ ký số hợp pháp”. Nhãn vi/en theo `Accept-Language` như trang khách.
- **Trang khách:** `receipt.js` thêm luật thuần (test được), nối vào `appJS` nên CSP
  hash tự tính lại; giữ Trusted Types, không `innerHTML`/style/script ngoài; mọi chuỗi
  mới có cả vi/en trong `pageTexts` và `MESSAGES`; chặn link thu hồi/hết hạn (404) và
  chưa mở mật khẩu (`401 password_required`) bằng `h.open`; tự hỏi `/info` khi quay lại
  tab để thấy mở lại/xác nhận từ máy khác.
- **Mobile:** công tắc “Biên nhận giao ảnh” trong SharePanel; thẻ link hiện
  `receiptSummary` (tên khách, thời gian, số ảnh), nút “Tải biên nhận PDF” qua
  `ApiClient.receiptPdfSource` + `DeviceExporter.saveReceiptPdf` (native tải/share, bytes
  không qua JS) và nút “Cho khách xác nhận lại”; `ShareReceiptController` không React; mọi
  chuỗi mới qua `i18n/{vi,en}.ts`; test `preview/share-receipt-test.ts` nối cuối
  `scripts.test` của `preview/package.json`.
- **Privacy/legal:** thêm bullet biên nhận vào `privacy.html` + `disclosed["gallery_receipts"]`;
  `account_export.go` thêm `clientReceipts` và `shares[].receiptEnabled`; seed account test
  thêm dòng `gallery_receipts`. Ghi rõ trong privacy, PDF, trang khách và docs: biên nhận
  là bằng chứng nội bộ giữa khách và nhiếp ảnh gia, **không phải chữ ký số hợp pháp đã
  được xác thực**.
- Trước khi mở PR đã gộp `origin/develop` (TN-14 chữ ký nguồn gốc, TN-16 khớp màu ảnh
  mẫu): conflict `mobile/src/App.tsx` (giữ import provenance + `ShareSummary`),
  `mobile/src/i18n/{vi,en}.ts` (giữ cả cụm khoá receipt và reference_look),
  `preview/package.json` (giữ đủ chuỗi, `share-receipt-test.ts` cuối cùng); `main.go` tự
  gộp cạnh phần khoá provenance; `itest.ts` giữ cả nhóm mới.
- File dùng chung đã chạm (additive, nhỏ): `backend/cmd/api/main.go` (đọc khoá),
  `backend/internal/api/features.go` + test (route tắt), `README.md`, `docs/van-hanh.md`,
  `.env.example`, `preview/package.json` (thêm test cuối chuỗi), `preview/itest.ts`
  (thêm nhóm Biên nhận), mobile `App.tsx`/`api/client.ts`/`i18n`/`SessionTools`.

**Đã thử**

- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: **ĐẠT** (gofmt, go vet,
  tsc mobile, typecheck preview, luật Cascable/RAW/HALD, migration `0048` liên tục).
- Mobile `npx tsc --noEmit`; preview `npm run typecheck`, `npm test` (thêm
  `share-receipt-test.ts`: 36 đạt, 0 hỏng), `npx vite build` rồi xoá `preview/dist`.
- Backend `gofmt`/`go vet` sạch; trên cây ĐÃ GỘP develop: `go test -p 2 -count=1 -race
  -timeout 20m -v ./...` với Postgres (5435) + MinIO (9110) thật: **44 gói `ok`, 0 FAIL,
  0 SKIP** (api 680s, gallery 63s, store/pg 249s, refmatch 16s, provenance 1.4s).
- Go test riêng: `TestRepoReceiptSnapshot` (memory + pg: tạo/đọc theo link, chặn trùng,
  snapshot ổn định khi loại/xoá/đổi tên/thêm ảnh, mở lại giữ lịch sử, ownership 404, xoá
  link cascade không còn dòng mồ côi), `TestReceiptSigningAndValidation` (HMAC, sửa
  từng trường bị phát hiện, xoay khoá, chữ ký trắng/hỏng bị từ chối),
  `TestReceiptPDFValidAndBranded` + `TestReceiptPDFMultiPage` (parse xref/offset, đếm
  `/Page` = `/Count`, MediaBox A4, mọi ảnh JPEG giải mã đúng 1240×1754, dải màu nhấn
  đúng màu thương hiệu, nhiều trang), `TestReceiptRules`/`TestReceiptFlow` (link cũ
  không đổi, password 401 trước mở khoá, validation/body size/rate limit/CSRF,
  snapshot, danh sách link, PDF khách/chủ/vi-en, mở lại, thu hồi 404, người ngoài/không
  token 401/404), `TestReceiptKeyMissingAndRotation`, `TestReceiptTamperPG` (sửa DB ->
  `verified:false`, PDF `409 receipt_invalid`); `TestUniform404` thêm route receipt;
  `internal/legal` + `internal/store/pg` account export/delete phủ bảng/cờ mới.
- Itest thật trên cây đã gộp develop (server cổng 8469, Postgres + MinIO, `RECEIPT_KEY`
  + `PROVENANCE_KEY` giả): **393 đạt, 0 hỏng, 0 bỏ qua**, gồm nhóm Biên nhận giao ảnh (tạo link bật cờ, trang khách en + CSP hash +
  Trusted Types, thiếu tên 400, xác nhận 201, trùng 409, snapshot giữ ảnh đã loại, chủ
  đọc verified, PDF khách/chủ/vi-en hợp lệ, người khác 404, mở lại + xác nhận lại + lịch
  sử, thu hồi 404).
- Script Node/curl kiểm `/g/{token}` vi/en: CSP khớp hash script/style thật, không
  `unsafe`, Trusted Types, mục ký có ở cả hai ngôn ngữ; xác nhận 201, trùng 409, PDF
  `%PDF-1.4` A4 + `/DCTDecode` (107998 byte), HEAD 200 `application/pdf`, chủ đọc
  `verified:true` + tải PDF, thu hồi thì PDF/xác nhận 404 (12/12 đạt); đã kill server
  theo pid.

**CHƯA kiểm chứng**

- Chưa mở PDF bằng trình đọc/Acrobat hay in thử giấy; mới kiểm cấu trúc xref/MediaBox/
  `/Count`, giải mã từng ảnh JPEG, màu nhấn và byte size. Bố cục thực tế nên xem mắt
  thường một lần.
- Mục ký canvas/pointer trên trình duyệt thật và điện thoại thật chưa vẽ thử bằng tay;
  mới kiểm luật JS thuần, CSP hash qua script và lưu ý canvas 800×240 + PNG chuẩn hoá
  qua test Go/itest. Nét chữ ký trên PDF chưa xem bằng mắt.
- Nút “Tải biên nhận PDF” trên app iOS thật (ImageExport.download/share) chưa chạy
  simulator/máy thật; chỉ typecheck và dùng lại đường native đã có, bytes không qua JS.
- Xoay khoá mới kiểm hai khoá trong unit/HTTP; chưa chạy quy trình vận hành nhiều khoá
  trên server thật (đã ghi cách làm trong `docs/delivery-receipt.md`).
- Chưa có bên pháp lý rà soát; biên nhận là bằng chứng nội bộ, không phải chữ ký số hợp
  pháp đã chứng thực.

**Việc còn lại**

- Reviewer xem lại quyết định mở lại + lịch sử, giới hạn ghi chú 10 dòng trên PDF và việc
  PDF luôn in tên file dù link tắt `showFilenames` (đã ghi trong docs).
- Xem PDF/chữ ký thực tế trên máy và trình duyệt thật trước khi phát hành.
- (tuỳ chọn) endpoint tra mã xác nhận công khai nếu cần đối chiếu nhanh; hiện mã suy lại
  từ id + HMAC và DB chỉ giữ hash.
