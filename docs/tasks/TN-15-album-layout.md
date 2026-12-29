# TN-15 — Tự dàn trang album in

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/album-layout` |
| Đợt | 5 — thương mại hoá |
| Migration được cấp | — (tính theo yêu cầu, không lưu DB) |
| Vùng file chính | backend/internal/imaging (gói mới), backend/internal/export, api, mobile SessionTools/ExportPanel, preview tests |
| Pull request | #50 |

## Vì sao

Studio bán album in cho khách nhưng trước đây phải dàn trang ở phần mềm khác. Tự dàn trang từ ảnh
khách đã chốt/đánh sao và xuất PDF sẵn sàng in là dịch vụ bán thêm trực tiếp của hfoto.

## Phạm vi

- Gói mới (ví dụ `backend/internal/albumlayout`): nhận danh sách ảnh của một buổi chụp (theo bộ lọc
  chọn ảnh có sẵn như chốt/sao/cờ/thường), tham số khổ trang/spread (ví dụ 20×20, 30×30, 30×20 cm),
  bìa, số ảnh mỗi trang (tự động hoặc 1–4), lề an toàn/bleed/gutter, thứ tự và trang trống; tính
  được bố cục tất định.
- Thuật toán dàn trang: chọn khung ảnh theo tỉ lệ ảnh để hạn chế cắt quá nhiều (tận dụng
  geometry/crop hiện có), phân trang cân đối, không chồng lấn, không đặt trùng ảnh, mọi ảnh nằm
  trong vùng an toàn, tôn trọng bleed/gutter; ảnh thiếu/mất/hỏng báo rõ, không âm thầm bỏ.
- Xuất PDF sẵn sàng in: mỗi trang đúng kích thước vật lý (mm) với bleed, ảnh nhúng JPEG chất lượng
  cao theo dpi mục tiêu (ví dụ 300 dpi theo cỡ in), cắt đúng khung; PDF hợp lệ (header/xref/trailer,
  độ dài stream chính xác, giải mã được bằng công cụ chuẩn; không thêm dependency — PDF đơn giản
  nhúng JPEG DCTDecode là đủ). Quyết định rõ ảnh in dùng bản đã chỉnh màu của buổi chụp, không
  đóng dấu watermark (ghi tài liệu).
- API + job nền/tải file tận dụng hạ tầng export job/ZIP hiện có: tạo lượt dàn trang + tải PDF
  (giới hạn đồng thời, hết hạn file tạm, ownership/authz studio: owner/editor tạo; viewer/người
  ngoài theo quy ước hiện có — người ngoài 404).
- Mobile: khu vực trong SessionTools/ExportPanel: chọn khổ, bìa, số ảnh/trang, bộ lọc ảnh, xem tóm
  tắt bố cục (số trang, cảnh báo ảnh bị cắt nhiều), tải PDF; state/controller thuần testable không
  cần React; chuỗi UI đi qua i18n vi/en (TM-08 đã có: thêm khoá cả hai bảng, en.ts đủ khoá —
  thiếu khoá là lỗi tsc); API client; tsc.
- Tài liệu `docs/album-layout.md`: quy ước khổ/bleed/gutter/dpi, template, cách tính, giới hạn
  trung thực (chưa phải chuẩn nhà in cụ thể nào; chưa thử in thật); README 1–2 dòng.
- Test: Go layout (tất định, không trùng/chồng lấn, trong vùng an toàn, tỉ lệ crop, golden bố cục
  nhiều trường hợp), PDF (cấu trúc hợp lệ, số trang, JPEG nhúng giải mã được), API/job/authz/
  ownership/limits, preview tests cho controller, itest xuất thật PDF (magic %PDF, đúng trang,
  ảnh nhúng). Không migration.

## Xong khi

- [x] Bố cục tất định, không chồng lấn/đặt trùng, không âm thầm mất ảnh, cảnh báo crop nhiều
- [x] PDF hợp lệ, đúng kích thước trang, ảnh nhúng đúng độ phân giải mục tiêu
- [x] Authz/ownership đúng vai trò studio; giới hạn kích thước/đồng thời rõ ràng
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-29 — Gộp develop (TN-14, TN-16, TN-17) trước khi cập nhật PR #50

- Gộp `origin/develop` (chữ ký nguồn gốc ảnh xuất, khớp màu theo ảnh mẫu, biên nhận giao ảnh
  TN-17 với migration `0048_delivery_receipts.sql`); giữ cả hai phía ở `App.tsx`, `api/client.ts`,
  `deviceExport.ts`, i18n vi/en, `preview/package.json` (album-layout-test vẫn cuối `scripts.test`).
  Nhánh TN-15 không thêm migration.
- Chạy lại trên cây đã gộp: `check.sh --full` ĐẠT; `gofmt`/`go vet`/`go build`; `go test -p 2
  -count=1 -race -timeout 20m -v ./...` với Postgres + MinIO thật: 0 SKIP/FAIL/RACE; mobile `tsc`;
  preview `npm test`, `typecheck`, `vite build` (đã xoá `preview/dist`); itest strict cổng 8467,
  DB `cam_27`, bucket `cam-27`, có `PROVENANCE_KEY` + `RECEIPT_KEY` giả: **412 đạt, 0 hỏng, 0 bỏ
  qua** (gồm Dàn trang album, Chữ ký nguồn gốc, Biên nhận giao ảnh).

### 2026-12-29 — Chờ duyệt

**Quyết định**

- Gói `backend/internal/albumlayout` gồm phần thuần (spec/layout/pdf, không DB/storage) và phần
  job/handler/repo. Gói thuần tất định từng byte: thứ tự ảnh, thứ tự duyệt mẫu khung/hoán vị cố
  định, PDF không có thời gian/id ngẫu nhiên.
- Khổ đặt tên `20x20`, `30x30`, `30x20`, `20x30` cm cho **một trang vật lý**; `spread` ghép hai
  trang thành một trang PDF (gáy ở giữa, mỗi bên lùi thêm nửa gutter). Bìa luôn là một trang đơn ở
  đầu, lấy ảnh đầu (hoặc `coverImageId`, phải thuộc bộ lọc) và đưa ảnh đó ra khỏi nội dung.
- Mẫu khung cho 1–4 ảnh (1 phủ vùng an toàn; 2 cột/hàng; 3: 4 kiểu một lớn + hai nhỏ; 4: lưới
  2×2). Chọn mẫu + cách gán ảnh có tổng phần diện tích bị cắt nhỏ nhất; giữ crop người dùng đã đặt,
  chỉ thu thêm giữa-cạnh bằng `geometry.Crop`. `perPage=0` thử 1..4, chọn ít cắt nhất, hoà thì ít
  trang nhất rồi số ảnh/trang nhỏ nhất. Phân trang chia đều lệch ≤ 1.
- Cảnh báo crop từ 30% diện tích; ảnh thiếu file/chưa rõ kích thước/ảnh hỏng thì **vẫn giữ khung
  và in khung giữ chỗ `THIEU ANH`** trong PDF, đồng thời báo trong `missing`/`result` (mã ổn định
  `no_source`, `no_dimensions`, `not_found`, `render`) — không âm thầm bỏ ảnh hay bỏ trang.
- Ảnh in đi qua `export.Renderer` với snapshot `presetId`/`overrides` lúc bấm (cùng đường đã chỉnh
  màu của buổi chụp), `Watermark` rỗng và không có `Delivery`, tức không đóng watermark, không
  nhúng hồ sơ giao ảnh. Đích pixel theo cạnh dài khung: `ceil(mm/25.4 × dpi)`; server không phóng
  to nguồn nhỏ hơn. Ảnh chỉ có RAW chưa có preview JPEG thành `no_source` (không tráng RAW).
- PDF 1.4 tự viết: header/xref/trailer/`Length` đúng, MediaBox = trim + 2×bleed, TrimBox vùng cắt,
  ảnh JPEG `DCTDecode`, content stream không nén, Helvetica chuẩn chỉ cho khung giữ chỗ. Không
  thêm dependency, không migration.
- Hàng đợi dùng bảng `jobs` sẵn có với `kind='album_layout'`, `image_id` NULL (repo PG + memory
  riêng trong gói, cùng ngữ nghĩa lease/attempts/heartbeat/retry/recover như export). Worker mặc
  định 1 việc cùng lúc; tối đa 150 ảnh, 200 trang; PDF ghi khoá riêng
  `<session>/album-layout-<job>.pdf`, xoá sau 24 giờ bằng `DeferObjectDelete` (cùng TTL công thức
  xuất); tải PDF tối đa 2 lượt cùng lúc mỗi tiến trình, vượt trả 429 `rate_limited`.
- Authz: xem trước là `ActionRead` (viewer xem được), tạo việc là `ActionExport` (owner/editor,
  viewer 403), trạng thái/tải PDF `ActionRead` theo chủ studio; người ngoài 404. Trạng thái việc
  có route riêng `GET /v1/album-layouts/{id}` (không phụ thuộc `/v1/jobs/{id}` của export để chạy
  được với repo memory trong test).
- Mobile: `AlbumLayoutCard` trong `ExportPanel` (phạm vi cả buổi chụp), `AlbumLayoutController`
  thuần ở `state/albumLayout.ts` (xem trước có chống kết quả muộn, theo dõi việc, đổi lựa chọn thì
  bỏ theo dõi lượt cũ); tải PDF qua `DeviceExporter.saveAlbumPdf` (native tải file, mở bảng chia
  sẻ). Thêm khoá i18n vi/en cho mọi chuỗi mới.

**Đã thử**

- `go test ./internal/albumlayout` (gồm golden bố cục, PDF, worker, handler, PG repo thật với
  `TEST_DATABASE_URL`), `go test ./internal/api -run AlbumLayout` (end-to-end HTTP, dpi ảnh bìa
  ≈150, quyền 4 vai trò, TTL 24 giờ, giới hạn 150 ảnh).
- `gofmt`, `go vet ./...`, `go build ./...`, toàn bộ `go test -p 2 -count=1 -race -timeout 20m ./...`
  với Postgres + MinIO thật: không SKIP.
- `cd mobile && npx tsc --noEmit`; `cd preview && npm test && npm run typecheck`; `npx vite build`
  rồi xoá `preview/dist`.
- Server thật (port 8467, Postgres + MinIO) + `ITEST_STRICT=1 API_BASE=... npx tsx itest.ts`:
  371 đạt, 0 hỏng, 0 bỏ qua; phần dàn trang tạo PDF thật: `%PDF-1.4`, 2 trang, 2 ảnh nhúng giải
  mã được, ảnh RAW thiếu JPEG thành khung giữ chỗ, người ngoài 404.
- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: ĐẠT.

**CHƯA kiểm chứng**

- Chưa in thật, chưa đối chiếu chuẩn nhà in cụ thể (không ICC/FOGRA/PDF-X, không đường cắt, không
  nhúng font cho chữ nghiệp vụ); màu in phụ thuộc trình xem/nhà in.
- Chưa thử locale en trên app iOS thật (mới tsc, preview test và quét chữ Việt của english-test);
  không sửa Swift nên chưa build Xcode.
- Chưa thử album rất lớn ở 600 dpi (chỉ chặn 512 MB PDF, 150 ảnh, 200 trang); chưa đo thời gian
  kết xuất trên máy yếu.
- Thẻ app chưa nối danh sách khách đã chốt vào `imageIds`; API đã hỗ trợ `imageIds` cho danh sách
  chốt nhưng UI mới có lọc sao/cờ.
- Chưa có xem trước trang PDF trực quan trong app (chỉ tóm tắt số trang, cảnh báo crop, ảnh thiếu).

**Việc còn lại**

- Thử in thật một cuốn và hiệu chỉnh dpi/lề/bleed/ICC theo nhà in khách chọn.
- Nối danh sách khách đã chốt (`submission`) thành lựa chọn nhanh cho `imageIds` trong thẻ app.
- (Tuỳ nhu cầu) xem trước ảnh thu nhỏ để bố cục và gợi ý thay ảnh bị cắt nhiều.
