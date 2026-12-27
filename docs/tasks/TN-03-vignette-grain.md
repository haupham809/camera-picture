# TN-03 — Tối góc và hạt phim

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/vignette-grain` |
| Đợt | 2 |
| Migration được cấp | — |
| Vùng file chính | imaging, mobile/src/color |
| Pull request | #32 |

## Vì sao

Hai hiệu ứng làm nên chất phim, bán được preset.

## Phạm vi

- Tính theo khung SAU khi cắt
- Hạt cố định theo ảnh: xuất lại ra đúng ảnh cũ, không phụ thuộc kích thước

## Xong khi

- [x] Bản xuất và bản xem trước khớp nhau trong dung sai
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### Gộp develop (TN-02, TM-01, TN-11) — 2026-12-27

- Gộp `origin/develop` (PR #29 đường cong tông màu, `20327f1`, có fix CI `-timeout 20m`)
  vào nhánh; giữ **cả hai** tính năng, không bỏ phía nào.
- Sau đó `origin/develop` tiến thêm 19 commit (PR #30 xoá tài khoản TM-01, PR #31 album
  trực tiếp TN-11); gộp tiếp (`b581c90`). Xung đột duy nhất là `preview/package.json`:
  giữ cả bộ test cũ, `tone-curve-test.ts`, `live-test.ts` lẫn `vignette-grain-test.ts`.
  Các file khác tự gộp vẫn giữ `Payload.ImageID`, `RenderOptions.ImageID`, prop
  `imageId` của `GradedImage`/`renderGraded` và 2 check xuất tối góc/hạt trong itest.
- Năm file xung đột, cách xử lý:
  - `backend/internal/imaging/adjust/adjust.go`: giữ 4 trường `ToneCurve*` của TN-02 và
    nhúng `VignetteGrain`; `FromOverrides`/`Tone`/`IsNeutral`/`Limit` phục vụ cả hai
    (đường cong trong `Tone` trước LUT, tối góc/hạt sau `dst`).
  - `mobile/src/color/adjust.ts`: import cả `toneCurve` và `vignetteGrain`; `NEUTRAL`
    có 4 đường cong rỗng và 7 khoá mới; `isNeutral` xét cả `vignetteGrainKeyInactive`
    lẫn đường cong danh tính; giữ `sameAdjustments` của TN-02 (so `ADJUST_KEYS` đã có
    nhóm khoá mới cộng `TONE_CURVE_KEYS`).
  - `mobile/src/features/adjust/AdjustPanel.tsx`: sau HSL giữ cả `ToneCurveSection`
    và `VignetteGrainSection`; hai bảng đặt lại riêng và "Đặt lại hết" dùng
    `sameAdjustments`.
  - `preview/package.json`: `scripts.test` nối các bộ mới (`tone-curve-test.ts`,
    `live-test.ts`, `vignette-grain-test.ts`) sau toàn bộ bộ test cũ (17 bộ).
  - `docs/adjustments.md`: giữ cả mục “Đường cong tông màu” và “Tối góc và hạt phim
    (TN-03)” ở cuối; sửa thứ tự tổng thể cho khớp code: màu bước 1–6 → đường cong
    tông màu (bước 7) → LUT mix → tối góc → hạt phim → clamp `[0,1]` (bước 9–10 thêm
    vào bảng thứ tự của TN-02).
  - `preview/vignette-grain-test.ts`: đếm khoá đối chiếu NEUTRAL gồm cả
    `TONE_CURVE_KEYS`; `preview/itest.ts` auto-merge giữ cả check đường cong của TN-02
    và 2 check xuất tối góc/hạt của TN-03.
- Kiểm lại trên cây đã gộp lần đầu (TN-02, `8776d88`): `check.sh --full` ĐẠT;
  `gofmt -l .` rỗng, `go vet ./...` sạch; `go test -p 2 -count=1 -race -v ./...` với
  Postgres/MinIO thật — **38 gói `ok`, 0 FAIL, 0 SKIP, 0 DATA RACE**, exit 0 (log
  `t10/test-tn03-merge-tn02.log`); `mobile` `npx tsc --noEmit` sạch; `preview`
  `npm test` 16/16 bộ `0 hỏng`, `npm run typecheck` sạch, `vite build` exit 0 (đã xoá
  `dist`); `ITEST_STRICT=1` cổng 8440: **234 đạt, 0 hỏng, 0 bỏ qua**.
- Kiểm lại trên cây cuối (`b581c90`): `gofmt -l .` rỗng, `go vet ./...` sạch;
  `mobile` `npx tsc --noEmit` sạch; `preview` `npm test` 17/17 bộ `0 hỏng`
  (tone-curve 109, live 18, adjust 123, vignette-grain 65, app 312…), `npm run
  typecheck` sạch, `vite build` exit 0 (đã xoá `dist`); `ITEST_STRICT=1` cổng 8440
  (server dựng từ cây cuối): **266 đạt, 0 hỏng, 0 bỏ qua**.
- Go trên cây cuối: chạy đúng lệnh với timeout mặc định 10 phút (`t10/test-tn03-final.log`)
  — 38 gói `ok`, **0 FAIL, 0 SKIP**, riêng `internal/api` chạm trần 10m0s (máy nhiều
  worktree cùng chạy `-race`). Chạy lại với `-timeout 20m` (đúng fix CI của develop,
  `t10/test-tn03-final-20m.log`): `internal/api` `ok` 726,5 giây; giữa chừng container
  dùng chung `camera-r3-postgres-1`/`camera-r3-minio-1` bị dừng từ bên ngoài lúc
  15:16:28 (không phải do nhánh; không tự bật lại theo quy định), nên
  `internal/culling/pgrepo` báo `connection refused` và 195 test cần Postgres/MinIO bị
  SKIP; các gói còn lại `ok` (gồm `imaging/adjust`, `export`, `look`, `preset`, và
  `culling/pgrepo` đã `ok` ở lần chạy trước khi dịch vụ dừng). Cần chạy lại đủ Postgres/
  MinIO khi duyệt.
- Lưu ý: `check.sh --full` trên cây cuối báo 1 lỗi ở bước 6 (`0038_live_album.sql` phải
  liền mạch từ 0035) là do ref `develop` CỤC BỘ còn ở `20327f1` trong khi
  `origin/develop` (`7d21e33`) đã có `0035_account_deletion.sql` và
  `0038_live_album.sql`; nhánh không thêm migration nào (`git diff --name-only
  origin/develop..HEAD -- backend/migrations` rỗng). Các bước còn lại của check.sh đều
  ĐẠT.

### 2026-12-27

**Quyết định**

- Bảy khoá phẳng trong `Edit.overrides`: `vignetteAmount`, `vignetteMidpoint`,
  `vignetteRoundness`, `vignetteFeather` ([-1, 1]); `grainAmount` ([0, 1]); `grainSize`,
  `grainRoughness` ([-1, 1]). Mặc định 0, kẹp ngoài khoảng, NaN/vô cực/sai kiểu về 0.
  Thêm `adjust.Range` cho khoảng lệch; `look.Check` và preset Basic dùng nó.
- Công thức ở `backend/internal/imaging/adjust/vignette_grain.go` (Go) và
  `mobile/src/color/vignetteGrain.ts` (TS CPU + SkSL); đặc tả đầy đủ ở cuối
  `docs/adjustments.md`. Tối góc là ellipse bám khung, `roundness = +1` là đường tròn
  chạm cạnh dài; hạt là nhiễu giá trị hai octave, cộng theo phép nhân nên đen tuyệt
  đối ở lại đen. Cả hai đặt SAU màu và LUT (server: sau `dst` đã cắt/xoay, trước logo/chữ;
  shader: sau `mix(c, lut, amount)`, trước nhân alpha), kẹp [0,1] một lần cuối.
- Toạ độ và tần số tính theo khung SAU cắt, chuẩn hoá theo cạnh ngắn; `1000px` và
  `3000px` cùng tỉ lệ cho đúng một hệ số tại cùng `(u, v)`. Trên máy, `vgMapX/vgMapY`
  đưa toạ độ pixel ảnh gốc (chỗ shader chạy) về toạ độ khung sau cắt cho cả đường
  xuất (`render.ts`) lẫn xem (`GradedImage`, kể cả hộp hiển thị cover lệch tỉ lệ).
- Seed hạt = FNV-1a 32-bit của **id ảnh** (không dùng thời gian, ngẫu nhiên hay nội
  dung file vì preview/thumb và bản gốc server có thể khác byte). Server nhận id qua
  `Payload.ImageID` (worker lấy `job.ImageID`, album lấy `RenderRequest.ImageID`),
  thiết bị qua prop `imageId` của `GradedImage` và đối số của `renderGraded`; cùng một
  id nên preview rồi export ra cùng mẫu hạt.
- Hàm băm dùng số nguyên nhỏ (< 2²⁴) vì SkSL không có `uint`/bitwise và `sin` float32
  lệch float64; nhờ vậy Go, JS và GPU cho cùng mẫu hạt từng bit, không chỉ gần đúng.
- UI: mục "Tối góc" và "Hạt phim" trong `AdjustPanel` dùng `AdjustSlider` (mỗi thanh có
  ↺ riêng, "Đặt lại hết" về `NEUTRAL`); đi qua hoàn tác, preset Basic, chép/dán look,
  màu buổi chụp và lịch sử mà không cần thêm đường riêng. Bản xem trước web vẫn xấp xỉ
  bằng CSS và bỏ qua hai hiệu ứng (đã ghi ở `docs/adjustments.md`).
- Không sửa `testdata/golden.json`; số vàng riêng ở
  `testdata/vignette_grain_golden.json`. Không migration, không thêm dependency.

**Đã thử / kiểm chứng**

- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: ĐẠT (gofmt, go vet,
  tsc mobile, typecheck preview, Cascable, file cấm, hằng HALD, migration).
- Go: `go test -p 2 -count=1 -race -v ./...` với Postgres/MinIO thật — 37 gói `ok`,
  0 FAIL, **0 SKIP**; sau khi gộp `origin/develop` (11 commit, quên mật khẩu) chạy lại
  — 38 gói `ok`, 0 FAIL, 0 SKIP; chạy lại `-race` riêng `imaging/adjust`, `export`,
  `look`, `preset` sau khi trả `golden.json` về nguyên trạng — `ok`.
- Golden Go↔TS CPU: lệch < 1e-6 (cả hệ số vignette, grain và màu ra).
- SkSL biên dịch và chạy thật bằng CanvasKit (`preview/vignette-grain-test.ts`):
  mọi ca khớp Go < 1 mức 8-bit (đo được tối đa ~0,24 mức, do `half` 16-bit của đường
  màu); đúng thứ tự màu → tối góc → hạt (< 1,5 mức); cắt + concat ma trận khớp CPU
  (< 1 mức); alpha giữ nguyên; cả hai cường độ 0 giữ nguyên từng bit (< 0,01 mức).
- Go export: tắt hết cho file giống từng byte; tối góc bám tâm khung sau cắt; xuất
  lại cùng ảnh ra đúng từng byte, khác id khác hạt; ảnh xuất thật khớp công thức
  trong 4 mức 8-bit (JPEG 100 + lượng tử 8-bit trước bước pha).
- `preview`: `npm test` (gồm `vignette-grain-test.ts`, 65 ca) xanh; `npm run typecheck`
  và `vite build` xong (đã xoá `dist`). `mobile`: `npx tsc --noEmit` sạch.
- `itest.ts` với server thật cổng 8440 (`ITEST_STRICT=1`): 223 đạt trước khi gộp
  `origin/develop`, 228 đạt sau khi gộp, 0 hỏng, 0 bỏ qua, gồm lưu tối góc/hạt rồi
  xuất server hai lần ra đúng từng byte.

**CHƯA kiểm chứng**

- Chưa chạy trên iPhone/Android thật: SkSL mới chạy qua CanvasKit trong Node; chưa
  nhìn hạt/tối góc bằng mắt trên màn hình thiết bị, chưa thử cùng LUT màu và ảnh có
  ICC/highlights mạnh.
- Chưa so từng pixel JPEG xuất server với JPEG xuất trên máy (hai bộ mã hoá JPEG và
  kích thước khác nhau); mới so công thức và ảnh phẳng.
- Chưa đo thời gian thêm của lượt quét tối góc/hạt trên ảnh 45–61MP (thêm một phép
  `sqrt` và tối đa 8 lần băm mỗi pixel, chỉ chạy khi bật hiệu ứng).
- Chưa xem album/trang khách thật bằng mắt với ảnh có tối góc/hạt (chỉ kiểm qua test
  `api`/`gallery` và Go export).

**Việc còn lại / ghi chú cho lead**

- Đã gộp TN-02 trong nhánh (xem mục “Gộp TN-02” ở trên), các file dùng chung giữ cả
  hai tính năng: `adjust.go`/`adjust.ts`, `gradeShader.ts`, `AdjustPanel.tsx`,
  `preview/adjust-test.ts`, `preview/package.json` (cả `tone-curve-test.ts` và
  `vignette-grain-test.ts`), `preview/itest.ts`, `docs/adjustments.md`.
- `go test ./internal/imaging/adjust -update` hiện sinh cả hai file golden vì
  `Adjustments` nhúng thêm trường; PR này không đụng `golden.json` (đã trả nguyên trạng).
- `README.md` không sửa; `docs/adjustments.md` là nơi mô tả công thức.
