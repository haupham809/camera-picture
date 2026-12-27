# TN-02 — Đường cong tông màu

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/tone-curve` |
| Đợt | 2 |
| Migration được cấp | — |
| Vùng file chính | imaging/adjust, mobile/src/color, AdjustPanel |
| Pull request | #29 |

## Vì sao

Công cụ người dùng Lightroom tìm đầu tiên; hợp đồng preset đã chừa sẵn chỗ (`toneCurve`).

## Phạm vi

- Đường tổng và ba kênh R, G, B; nội suy đơn điệu để không gãy
- Cùng công thức ở Go, TypeScript và SkSL, đối chiếu bằng golden.json

## Xong khi

- [x] Đường thẳng thì ảnh không đổi một bit
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-27 — PR #29

- **Quyết định:** nội suy PCHIP (Fritsch–Carlson) cho đường tổng + R/G/B vì
  không vọt giữa điểm điều khiển và giữ đơn điệu; tối đa 8 điểm/kênh để shader
  SkSL dùng uniform `float4` cố định, không cần mảng index động. Khoá overrides
  và trường preset cùng tên `toneCurve`, `toneCurveRed/Green/Blue` (thêm ba
  trường kênh bên cạnh `toneCurve` đã có trong `protocol.Preset`). Đường thẳng
  `y = x` chuẩn hoá thành rỗng để bỏ qua hoàn toàn. Golden riêng
  `adjust/testdata/tone_curve_golden.json`, không sửa `testdata/golden.json`.
  Không migration, không thêm dependency.
- **Đã thử:** `bash .claude/skills/camera-code-check/scripts/check.sh --full`
  đạt; `go vet ./...` + `go test -p 2 -count=1 -race -v ./...` (Postgres + MinIO
  thật) đạt, 0 SKIP; `mobile npx tsc --noEmit`; `preview npm test` (gồm
  `tone-curve-test.ts`: Go↔TS 1e-6, SkSL CanvasKit 0,25 mức 8-bit, đường thẳng
  từng bit, thao tác UI/state không React), `npm run typecheck`, `vite build`
  (đã xoá `preview/dist`); `ITEST_STRICT=1` `itest.ts` với server thật đạt 227,
  0 hỏng, 0 bỏ qua. Đã kiểm cả preset chỉ có đường cong và lưu Postgres.
- **Chưa kiểm chứng:** chưa bấm thử UI trên iOS/Android thật hay trình duyệt
  (mới typecheck/build và test logic thuần; không sửa Swift nên không chạy
  xcodebuild). Bản xem trước web dùng CSS filter bỏ qua đường cong; sidecar
  XMP/CSV chưa map `crs:ToneCurve*` (đã ghi trong docs/adjustments.md).
- **Việc còn lại cho lead:** ghép các hook nhỏ đã chạm ở file dùng chung với
  TN-03 nếu conflict (`adjust.go`, `adjust.ts`, `AdjustPanel.tsx` — chỉ thêm
  dòng/import), `preview/package.json` đã nối `tsx tone-curve-test.ts` ở cuối
  `scripts.test`, `preview/itest.ts` thêm vài check đường cong. Chưa sửa
  README.md.
