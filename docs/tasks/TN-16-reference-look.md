# TN-16 — Học look từ ảnh tham chiếu

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/reference-look` |
| Đợt | 5 — thương mại hoá |
| Migration được cấp | — (dùng preset/LUT sẵn có) |
| Vùng file chính | backend/internal/imaging (gói mới), lut/preset, api, mobile preset/adjust, preview tests |
| Pull request | #48 |

## Vì sao

Khách hay gửi ảnh mẫu "em muốn màu như thế này". Studio cần biến ảnh mẫu thành LUT/preset áp được
cho cả buổi chụp một cách tất định, không cần dịch vụ AI bên ngoài. Đây là tính năng nâng cao để bán
gói chuyên nghiệp.

## Phạm vi

- Gói mới (ví dụ `backend/internal/imaging/refmatch`): nhận **ảnh nguồn** (ảnh gốc trong buổi) và
  **ảnh tham chiếu** (ảnh mẫu khách thích), giới hạn dung lượng/kích thước/pixel, giải mã JPEG/PNG
  an toàn, không lưu ảnh gốc, không log ảnh.
- Thuật toán khớp màu tất định (không ML): chuyển không gian màu tuyến tính hoá/OKLab hoặc Lab,
  thống kê phân bố màu có kiểm soát (ví dụ histogram/lưới 3D + quantile theo kênh hoặc sliced
  optimal transport), xây ánh xạ màu mượt thành LUT 3D đúng định dạng LUT/HALD của dự án (xem
  docs/hald-lut-format.md, mobile/src/color/haldLut.ts, Go lut package) hoặc .cube; giữ điểm xám
  trung tính không lệch màu rõ rệt, không làm cháy/đen mất chi tiết, có tham số cường độ 0..1
  (0 = LUT danh tính, ảnh không đổi một bit), kẹp [0,1]. Ghi rõ công thức và quy ước trong tài liệu.
- Tạo preset LUT của người dùng qua store preset hiện có (không migration, không thêm dependency);
  API xác thực nhận ảnh (base64 hoặc multipart — giới hạn dung lượng/kiểu, rate limit, chống DoS),
  trả preset LUT đã lưu (hoặc file LUT + tuỳ chọn lưu preset), kèm tóm tắt độ lệch màu trước/sau
  trên ảnh nguồn; scope theo owner/authz studio (người ngoài 404); khi ảnh tham chiếu/nguồn không
  phù hợp (quá nhỏ, ảnh trơn, không giải mã được) trả lỗi rõ ràng, không treo.
- Mobile: mục "Khớp màu theo ảnh mẫu" trong khu vực preset/chỉnh màu: chọn ảnh nguồn + ảnh tham
  chiếu bằng cơ chế chọn ảnh hiện có, chọn cường độ, gửi, nhận preset LUT, áp/dùng ngay và áp cho
  ảnh chụp tiếp; state/controller thuần testable không cần React; chuỗi UI qua i18n vi/en (TM-08:
  thêm khoá cả hai bảng); API client; tsc.
- Tài liệu `docs/reference-look.md`: thuật toán, định dạng LUT, giới hạn trung thực (không phải
  AI/nhận diện bối cảnh; ảnh mẫu lệch sáng/màu mạnh có thể cho kết quả bất ngờ; không đọc RAW trực
  tiếp); README 1–2 dòng.
- Test: Go unit/golden (tất định SHA, strength=0 là LUT danh tính không đổi bit, giữ trung tính,
  giảm khoảng cách màu Lab/histogram trên ảnh tổng hợp, ảnh nhiễu/màu trơn/quá nhỏ), LUT tương
  thích pipeline hiện có (áp LUT lên điểm màu kiểm tra khớp), handler (401/400/413/429, ownership
  preset, không lộ dữ liệu người khác), preview tests cho controller/LUT, itest thật (khớp màu →
  tạo preset → có trong danh sách preset → áp xuất ảnh nếu hợp lý). Không migration.

## Xong khi

- [x] Cùng ảnh nguồn + ảnh tham chiếu + cường độ → cùng LUT byte-for-byte; strength 0 không đổi bit
- [x] LUT hợp lệ với pipeline preset/LUT hiện có và làm giảm khác biệt màu rõ rệt trên ảnh tổng hợp
- [x] API/handler: giới hạn, lỗi rõ ràng, authz/ownership 404, không lưu/log ảnh
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-29

**Quyết định**

- Gói `backend/internal/imaging/refmatch`: thuật toán tất định không ML. OKLab (công thức
  Ottosson); khớp phân vị 1D cho trục sáng L (32 điểm phân vị); sliced optimal transport 24 hướng
  trong mặt phẳng a-b cho sắc độ; pha 15% giá trị gốc để độ dốc ánh xạ sáng luôn ≥ 15% (không
  làm cháy/đen mất chi tiết); tắt dịch sắc độ cho chroma OKLab dưới 0.018 và đủ từ 0.045 để xám
  trung tính không bị nhuộm (ngưỡng dưới trên chroma ô lưới kề đường xám); giảm chroma khi ra
  ngoài gamut sRGB; cường độ 0 ghi thẳng LUT danh tính (không đổi bit). LUT 33³ `.cube`, lưu
  qua `preset.Service.CreateFromCube` (dùng chung đường hald PNG 64³ của `preset.Convert`),
  không migration, không thêm dependency. Công thức đầy đủ: `docs/reference-look.md`.
- API `POST /v1/presets/reference-look`: JSON base64 hai ảnh + `name` + `strength` (mặc định
  0.85); qua `requireAuth` + `withPresets(ActionPresetManage)` (authz studio) nên preset thuộc
  đúng chủ studio; trả 201 `{preset, metrics{before,after,reduced}}`. 400 (ảnh nhỏ/trơn/hỏng,
  strength ngoài 0..1, tên), 413 (thân > 24MB, ảnh > 8MB, > 12MP), 429 (6 lượt/15 phút/tài
  khoản, 2 lượt đồng thời), 401/409/501. Ảnh chỉ nằm trong RAM, không lưu, không log. Độ lệch
  màu là Wasserstein-1 phân vị trung bình trên trục L + 12 hướng sắc độ OKLab cố định.
- Mobile: `ReferenceLookController` (`state/referenceLook.ts`, thuần testable) +
  `ReferenceLookSection` trong màn hình preset; chọn ảnh nguồn/tham chiếu qua `tracePicker`
  (`ImageExport.pickImage`) sẵn có; slider cường độ; gửi; nhận preset; nút "Áp cho ảnh đang mở"
  và "Dùng cho ảnh chụp tiếp" (áp `amount = 1` vì cường độ đã nằm trong LUT). Mọi chuỗi mới qua
  i18n vi/en; preset vào `PresetStore.adopt` ngay và tải LUT PNG.

**Đã thử (đạt)**

- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: ĐẠT (gofmt, go vet, tsc
  mobile/preview, không rò "Cascable", hald khớp, không migration).
- Backend `go test -p 2 -count=1 -race -timeout 20m -v ./...` với Postgres 5435/cam_28 + MinIO
  9110: EXIT 0, 43 gói ok, 0 FAIL, 0 SKIP. Gồm golden SHA refmatch, strength 0 danh tính từng
  bit, xám trung tính không nhuộm, giảm khoảng cách Lab/phân vị trên ảnh tổng hợp (~34%),
  ảnh nhiễu/PNG alpha/ảnh nhỏ/trơn/hỏng/quá lớn, LUT qua `lut.ParseCube`/`preset.Convert`/
  `SampleHald`/`Apply`, handler 201 + PNG 512×512, 400/401/413/429/501, ownership 404.
- `cd mobile && npx tsc --noEmit`: sạch. `cd preview && npm run typecheck && npm test`: sạch
  (gồm `reference-look-test.ts` 28 đạt cho controller/API/adopt). `npx vite build`: thành công,
  đã xoá `preview/dist`.
- Build `cmd/api`, chạy server 8468 với Postgres/MinIO thật, `ITEST_STRICT=1 ... npx tsx
  itest.ts`: 361 đạt, 0 hỏng, 0 bỏ qua trước khi merge — gồm khớp màu từ 2 JPEG thật → tạo
  preset → có trong danh sách → LUT PNG 512×512 → áp vào ảnh; cường độ 0 giữ nguyên màu; ảnh
  hỏng báo lỗi rõ; người khác không thấy preset/LUT (404). Đã kill server theo pid.
- Sau merge `origin/develop` (PR #47): `go test -race` lại `./internal/api ./internal/preset
  ./internal/imaging/refmatch ./internal/provenance` = 4 gói ok, 0 FAIL, 0 SKIP; `npm test`
  preview vẫn đạt; build lại `cmd/api` + chạy server 8468 + `ITEST_STRICT=1`: 362 đạt, 0 hỏng,
  0 bỏ qua (thêm test nguồn gốc của develop); `check.sh --full` ĐẠT; `vite build` ok, đã xoá
  `preview/dist`. Đã kill server theo pid.

**CHƯA kiểm chứng**

- Chưa thử ảnh chụp thật/RAW thật (RAW không đọc trực tiếp, chỉ JPEG/PNG), chưa thử trên thiết
  bị iOS/Android thật (không sửa Swift; chọn ảnh dùng `ImageExport.pickImage` thu tối đa
  1024px, có thể rơi 640px); bản xem trước trên trình duyệt dùng `tracePicker.web.ts` mới kiểm
  chức năng, chưa đánh giá bằng mắt trên nhiều cặp ảnh thật.
- Chưa đo thời gian/CPU trên ảnh 12MP thật hoặc dưới tải đồng thời (chỉ có trần 2 lượt đồng
  thời và test ảnh nhỏ/tổng hợp); chưa đo thẩm mỹ LUT trên ảnh chân dung thật. `metrics` là
  phân bố màu, không phải đánh giá thẩm mỹ hay so khớp từng pixel.
- Chưa test 429 do đầy 2 slot đồng thời trong test HTTP (chỉ test 429 do trần 6 lượt/tài
  khoản); chưa test riêng vai trò editor/viewer của studio qua route này (dùng chung
  `withPresets(ActionPresetManage)` đã có test authz của preset).

**Việc còn lại**

- Thử vài cặp ảnh chân dung/ảnh cưới thật (JPEG) để xem ngưỡng trung tính 0.018..0.045 và 15%
  identity có phù hợp không; đổi thì sinh lại golden `-update` và cập nhật
  `docs/reference-look.md`.
- Cân nhắc ô đặt tên preset ở UI (hiện tự đặt "Màu mẫu HH:MM").
