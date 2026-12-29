# Dàn trang album in

Studio chọn ảnh của một buổi chụp (theo sao, cờ hoặc danh sách ảnh cụ thể), chọn khổ trang,
bìa và số ảnh mỗi trang; máy chủ tính bố cục tất định rồi dựng **PDF sẵn sàng in**. Ảnh in là
bản JPEG đã chỉnh màu của buổi chụp (cùng đường kết xuất với xuất ảnh), **không đóng dấu
watermark** và không nhúng hồ sơ giao ảnh.

## Endpoint

```
POST /v1/sessions/{id}/album-layout/preview    xem trước bố cục (không kết xuất ảnh)
POST /v1/sessions/{id}/album-layout            xếp việc dàn trang
GET  /v1/album-layouts/{id}                     trạng thái việc + result
GET  /v1/album-layouts/{id}/pdf                 tải PDF khi việc xong
```

Mọi route cần phiên đăng nhập và đi qua lớp authz studio:

| Vai trò | Xem trước | Tạo việc | Trạng thái / tải PDF |
|---|---|---|---|
| Chủ, editor | 200 | 202 | 200 / 200 |
| Viewer cùng studio | 200 | 403 `forbidden` | 200 / 200 |
| Người ngoài studio | 404 `not_found` | 404 `not_found` | 404 `not_found` |

Chưa bật lưu trữ `managed` (`MINIO_ENDPOINT` + `DATABASE_URL`) thì các route trả `501
not_configured`; app ẩn thẻ dàn trang. Ảnh thiếu file đọc được hay chưa rõ kích thước vẫn
được giữ khung và báo trong `missing`, không âm thầm bỏ.

## Tham số

Thân JSON cho `preview` và tạo việc (bỏ trống lấy mặc định). Trường lạ bị từ chối.

| Trường | Mặc định | Khoảng | Ý nghĩa |
|---|---|---|---|
| `size` | `20x20` | `20x20`, `30x30`, `30x20`, `20x30` | Khổ **một trang vật lý**, cm, rộng × cao |
| `spread` | `false` | — | Mỗi trang PDF là hai trang vật lý cạnh nhau (in trải), gáy ở giữa |
| `perPage` | `0` | `0..4` | Số ảnh mỗi trang vật lý; `0` = tự động |
| `cover` | `false` | — | Thêm trang bìa riêng ở đầu (một trang đơn, không ghép spread) |
| `coverImageId` | ảnh đầu | phải nằm trong bộ lọc | Ảnh làm bìa; lấy khỏi phần nội dung |
| `marginMm` | `8` | `0..40` | Lề an toàn từ mép cắt vào vùng nội dung |
| `bleedMm` | `3` | `0..10` | Vùng tràn ra ngoài mép cắt |
| `gutterMm` | `4` | `0..30` | Khe giữa các khung; in trải còn cộng thêm nửa khe phía gáy mỗi bên |
| `order` | `capture` | `capture`, `filename`, `rating` | Thứ tự ảnh (hoà thì theo tên file, id) |
| `blankPages` | `0` | `0..20` | Số trang vật lý trống thêm cuối nội dung |
| `minRating` | `0` | `0..5` | Chỉ lấy ảnh từ số sao này trở lên |
| `flaggedOnly` | `false` | — | Chỉ lấy ảnh có cờ |
| `imageIds` | — | id thuộc buổi chụp | Chỉ lấy đúng danh sách ảnh này (dùng cho danh sách khách đã chốt); id lạ trả 400 |
| `dpi` | `300` | `100..600` | Độ phân giải mục tiêu của ảnh nhúng theo khung in |

Ảnh đã bị loại luôn bị bỏ; `excluded` trong tóm tắt nói rõ đã bỏ bao nhiêu ảnh. Không có ảnh
nào khớp: `preview` trả 200 với `photoCount: 0`; tạo việc trả `409 conflict`.

Giới hạn: tối đa **150 ảnh**, **200 trang**, thân request 64 KB; vượt trả `400 invalid_input`.

## Thuật toán dàn trang

Toàn bộ nằm ở `backend/internal/albumlayout` (thuần, không DB/storage) — cùng đầu vào luôn ra
cùng bố cục và cùng từng byte PDF.

- **Thứ tự** theo `order`, hoà thì theo tên file rồi id; không phụ thuộc thứ tự ảnh tới máy chủ.
- **Bìa**: trang đơn đầu tiên, một khung phủ vùng an toàn; ảnh bìa không xuất hiện lại.
- **Phân trang cân đối**: với `perPage` cố định, số trang vật lý là `ceil(n/perPage)` và số ảnh
  chia đều lệch nhau tối đa 1 (ví dụ 5 ảnh, 4 ảnh/trang → 3, 2 thay vì dồn 4, 1; trang cuối dùng
  mẫu khung theo đúng số ảnh còn lại).
- **Tự động (`perPage = 0`)**: thử 1..4 ảnh/trang, chọn cách có phần diện tích bị cắt trung bình
  thấp nhất; hoà thì ít trang hơn, vẫn hoà thì số ảnh/trang nhỏ hơn.
- **Mẫu khung** (trong vùng an toàn, trừ `gutterMm` quanh mọi cạnh tiếp giáp):
  - 1 ảnh: phủ vùng an toàn.
  - 2 ảnh: hai cột hoặc hai hàng.
  - 3 ảnh: một ảnh lớn bên trái/phải/trên/dưới + hai ảnh nhỏ (tỉ lệ 0,6 / 0,4).
  - 4 ảnh: lưới 2×2.
  Với mỗi trang, máy chủ thử tất cả mẫu và mọi cách gán ảnh vào khung (≤ 24), chọn tổng tỉ lệ
  cắt nhỏ nhất; hoà theo thứ tự mẫu và thứ tự hoán vị cố định.
- **Tỉ lệ ảnh**: tỉ lệ hiệu dụng sau crop sẵn có của ảnh (`overrides["crop"]`), đọc từ kích
  thước asset trên máy chủ. Crop người dùng đã đặt được **giữ nguyên**; máy chủ chỉ thu thêm
  giữa-cạnh để vừa tỉ lệ khung (`geometry.Crop`, cùng công thức với `docs/crop.md`).
- **Cảnh báo cắt**: khung nào cắt từ 30% diện tích ảnh trở lên có mục trong `warnings`
  (`imageId`, `filename`, `page`, `cropPercent`).
- **Vùng an toàn**: mọi khung nằm trong vùng trim trừ `marginMm` mỗi cạnh; in trải thì phía gáy
  lùi thêm `gutterMm/2` mỗi bên nên ảnh không bao giờ chạm gáy. Không chồng lấn, không ảnh nào
  xuất hiện hai lần.
- **Trang trống / spread**: mỗi trang PDF in trải chứa hai trang vật lý; lẻ thì bên phải trống.
  `blankPages` thêm trang vật lý trống sau nội dung.
- **Ảnh thiếu/hỏng**: vẫn giữ khung và **thành khung giữ chỗ xám ghi `THIEU ANH - <tên>`**
  trong PDF, kèm mục `missing` (`code`: `no_source`, `no_dimensions`, `not_found`, `render` và
  `reason` để đọc). Không ảnh nào biến mất im lặng khỏi số trang.

## Xuất PDF

- PDF 1.4 tự viết (không thêm dependency): header, bảng xref, trailer, `/Length` của mọi stream
  đúng từng byte; content stream không nén.
- Mỗi trang: `MediaBox` = trim + 2×`bleed`, `TrimBox` là vùng cắt, `BleedBox` = `MediaBox`.
  Nền trắng phủ cả bleed. Khung clip đúng vùng khung ảnh (`re W n`) rồi vẽ ảnh.
- Ảnh nhúng là JPEG `DCTDecode` (RGB hoặc xám), kích thước tính theo `dpi` mục tiêu của cạnh dài
  khung: `ceil(mm / 25.4 × dpi)`, rồi cấp cho `export.Renderer` như một lần kết xuất bình thường
  (áp LUT + chỉnh màu + crop/xoay của ảnh, **không watermark**, không hồ sơ giao ảnh). Server
  **không phóng to**: nguồn nhỏ hơn đích thì ảnh nhúng nhỏ hơn, dpi hiệu dụng thấp hơn mục tiêu.
- Nguồn ảnh giống xuất ảnh: JPEG gốc (nếu là JPEG) → proxy → preview, lớn nhất server đọc được;
  ảnh chỉ có RAW không được tráng, thành `missing` (`no_source`). Ảnh đã xoá sau lúc xếp hàng
  thành `not_found`.
- Không có ngày giờ hay id ngẫu nhiên trong PDF nên đầu ra tất định từng byte.
- PDF dùng thư viện font chuẩn Helvetica chỉ cho chữ của khung giữ chỗ (ASCII, ký tự khác thay
  `?`); không nhúng ICC vào PDF — màu in phụ thuộc trình xem/nhà in.

## Việc nền và file tạm

- Việc nằm ở bảng `jobs` có sẵn với `kind = 'album_layout'`, `image_id` NULL — **không cần
  migration**. Hàng đợi dùng chung ngữ nghĩa với export: claim có vé `attempts`, heartbeat,
  thu hồi việc bỏ rơi, tối đa 3 lần thử, backoff 1×/4×, timeout mỗi việc 10 phút.
- Worker mặc định **1** việc cùng lúc trong một tiến trình (mỗi album giữ nhiều ảnh đã giải mã).
- Tham số, thứ tự, tỉ lệ, màu (`presetId`, `overrides`) và tên file được **chụp lại** vào payload
  lúc bấm; sửa ảnh sau đó không đổi album đang chạy.
- PDF ghi vào kho `managed` tại khoá `<session>/album-layout-<job>.pdf`, hết hạn sau **24 giờ**
  (`DeferObjectDelete`, cùng `export.ArtifactTTL` với công thức xuất); không ghi đè asset nào.
- Tải PDF: chưa xong hoặc việc hỏng → `409 conflict` (kèm câu lỗi); file đã hết hạn → `404`;
  tối đa **2** lượt tải cùng lúc mỗi tiến trình, vượt thì `429 rate_limited` + `Retry-After: 60`.
  `GET /v1/album-layouts/{id}` trả `{id, kind, status, error?, result?}` với `result` gồm
  `storageKey`, `byteSize`, `pageCount`, `physicalPages`, `perPage`, `missing`, `warnings`.

## Phía ứng dụng

Thẻ **Dàn trang album in** trong `ExportPanel` (chỉ ở phạm vi cả buổi chụp, khi máy chủ đã bật):
chọn khổ, bìa, số ảnh/trang, lọc sao/cờ; xem tóm tắt (số trang, ảnh bị cắt nhiều, ảnh thiếu)
do máy chủ tính; tạo PDF rồi **Tải PDF** qua bảng chia sẻ của iOS (native tải file, pixel/PDF
không qua cầu JS). State và `AlbumLayoutController` ở `mobile/src/state/albumLayout.ts` (không
import React, test bằng `preview/album-layout-test.ts`); API ở `features/api.ts` và
`ApiClient.albumLayoutPdfSource`; chuỗi UI đi qua i18n vi/en.

## Giới hạn đã biết, chưa kiểm chứng

- **Chưa phải chuẩn nhà in cụ thể nào** (không theo ICC/FOGRA/PDF-X); PDF đơn giản, không có
  profile màu, không có đường cắt/xén, không font nhúng cho chữ nghiệp vụ. **Chưa thử in thật**;
  hãy in thử một cuốn trước khi giao khách.
- PDF không nén content stream; album 150 ảnh ở 600 dpi có thể rất lớn (chặn ở 512 MB).
- Ảnh chỉ có RAW trên máy chủ chưa có bản xem trước JPEG sẽ thành khung giữ chỗ — không tráng
  RAW phía server.
- Thẻ trong app chưa nối danh sách khách đã chốt vào `imageIds`; API đã nhận `imageIds` cho
  danh sách chốt đó.
- Chưa có xem trước trang PDF trực quan trong app (chỉ tóm tắt số trang và cảnh báo crop).

## Kiểm tra

- `go test ./internal/albumlayout` — chuẩn hoá tham số, lọc ảnh, thứ tự, phủ invariant nhiều
  khổ/spread/bìa/trang trống (không trùng/chồng lấn, trong vùng an toàn, tất định), golden bố
  cục (`testdata/album-layout-golden.json`, sinh lại bằng `-run TestLayoutGolden -update`), cấu
  trúc PDF + JPEG nhúng giải mã được, worker (DPI, crop ghép, ảnh hỏng thành giữ chỗ, retry),
  handler (400/404/409/429/501), repo Postgres.
- `go test ./internal/api -run AlbumLayout` — end-to-end qua HTTP: preview/tạo/theo dõi/tải PDF
  thật, dpi ảnh nhúng, quyền owner/editor/viewer/người ngoài, TTL 24 giờ, giới hạn ảnh.
- `cd preview && npx tsx album-layout-test.ts` — controller, API client, DeviceExporter.
- `preview/itest.ts` (với server thật) — tạo album và tải PDF thật: `%PDF`, đúng số trang, ảnh
  nhúng giải mã được, khung giữ chỗ, người ngoài 404.
