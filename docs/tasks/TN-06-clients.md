# TN-06 — Sổ khách hàng

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/clients` |
| Đợt | 2 |
| Migration được cấp | `0041_clients.sql` |
| Vùng file chính | store, api, SessionsScreen |
| Pull request | #38 |

## Vì sao

Tên khách hiện chỉ là một dòng chữ, không tìm lại được các buổi của cùng một người.

## Phạm vi

- Tên, điện thoại, email, ghi chú; gắn nhiều buổi chụp
- Chuyển tên khách cũ thành khách, không gộp nhầm người trùng tên

## Xong khi

- [x] Xoá khách không xoá buổi chụp
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-28 — Sổ khách hàng, backfill và màn hình điện thoại

**Quyết định**

- Thêm bảng `clients` và cột `sessions.client_id` (additive, FK `ON DELETE SET NULL`).
  Buổi chụp giữ `client_name` tự do như cũ; gắn khách thì đồng bộ tên khách lên buổi,
  sửa tên khách thì đồng bộ lại. Xoá khách chỉ gỡ liên kết, buổi chụp/ảnh còn nguyên và
  giữ tên chữ cũ làm tên tự do.
- Backfill tạo **một khách riêng cho mỗi buổi** có `client_name` khác rỗng, không gộp
  theo tên: chữ gõ tay không có mã định danh, hai người trùng tên rất phổ biến, gộp sai
  sẽ sửa/xoá nhầm người khác; khách dư thì người dùng tự xoá được. Có test Postgres dựng
  lược đồ trước `0041`, gieo hai buổi cùng tên + NULL + rỗng, chạy migration và kiểm
  từng buổi có khách riêng đúng chủ.
- Chuẩn hoá ở một chỗ (`backend/internal/clients`): tên gộp khoảng trắng ≤ 120 ký tự;
  điện thoại nhận số quốc tế/định dạng Việt Nam phổ biến (`+84 912…`, `0912.345.678`,
  `(028) 3822 1234`), bỏ khoảng trắng/dấu ngăn, 7–15 chữ số, `+` chỉ đứng đầu, không tự
  đổi `+84` ↔ `0`; email chữ thường ≤ 254 có dấu chấm ở tên miền; ghi chú giữ xuống dòng
  ≤ 2000, từ chối NUL/ký tự điều khiển. Không cắt HTML: API trả JSON + `nosniff`, app chỉ
  dùng `Text` thuần.
- API `/v1/clients`: list/tìm + phân trang con trỏ, tạo, đọc, sửa (PATCH sửa một phần —
  trường vắng giữ nguyên — và PUT cùng nghĩa), xoá, `/sessions`, PUT/DELETE gắn/gỡ buổi.
  Mọi đường scope theo chủ: id của người khác bị coi như không tồn tại (404), kể cả khi
  gắn buổi vào khách người khác. `POST/PATCH /v1/sessions` thêm `clientId` tuỳ chọn;
  PATCH vắng `clientId` giữ liên kết, `""` gỡ, id khách gắn lại. `Session.ClientID` có
  `omitempty` nên phản hồi cũ vẫn đọc được.
- Xoá tài khoản: `clients.user_id` `ON DELETE CASCADE`; thêm `clients` vào `seedEverything`,
  `exportSections` (file tải dữ liệu), `disclosed` và `privacy.html` (mục Sổ khách hàng,
  xoá khách, xoá tài khoản). Các test FK/export/quyền riêng tư đều phải xanh.
- Mobile: `ClientBook` + `ClientDetail` (Observable, kiểm thử Node), `ClientChooser` trong
  form tạo/sửa buổi, `ClientsScreen`/`ClientDetailScreen`, lối vào từ `SessionsScreen` và
  Cài đặt; API client thêm method và `Session.ClientID?`; không thêm dependency, không sửa Swift.

**Đã thử**

- Backend: `test -z "$(gofmt -l .)" && go vet ./... && TEST_DATABASE_URL=... TEST_MINIO_ENDPOINT=...
  go test -p 2 -count=1 -race -timeout 20m -v ./...` với Postgres và MinIO thật:
  **41 gói `ok`, 0 FAIL, 0 SKIP, 0 data race, EXIT=0** (`internal/api` 551s,
  `internal/store/pg` 243s, `internal/auth` 110s, `auth/memrepo` 191s, `imaging/trace` 181s).
- `mobile`: `npx tsc --noEmit` sạch.
- `preview`: `npm test` (gồm `clients-test.ts` mới nối cuối `scripts.test`: 49 đạt 0 hỏng)
  toàn bộ 0 hỏng; `npm run typecheck` sạch; `npx vite build` xong rồi xoá `preview/dist`.
- Gộp `origin/develop` (`99821dd`, TN-10 share-qr) giữ cả hai tính năng; xung đột duy nhất
  `preview/package.json`, nối `share-qr-test.ts` rồi `clients-test.ts` ở cuối; sau gộp chạy
  lại `mobile` tsc, `preview` `npm test` (20 bộ, 0 hỏng), typecheck và `vite build` đều sạch.
  Backend không đổi ở develop nên kết quả test backend ở trên vẫn áp dụng.
- Live server (build `cmd/api`, cổng 8457, Postgres `cam_17`, bucket `cam-17`):
  `ITEST_STRICT=1 API_BASE=http://127.0.0.1:8457 npx tsx itest.ts`:
  **295 đạt, 0 hỏng, 0 bỏ qua** (gồm 26 check Sổ khách hàng: chuẩn hoá, ownership 404,
  gắn/gỡ buổi, xoá khách giữ buổi); đã kill server theo pid sau khi xong.
- `check.sh --full`: gofmt, go vet, tsc mobile, typecheck preview, luật Cascable, file cấm,
  HALD và 3 commit Conventional Commit đều ĐẠT. Mục **Migration báo lỗi số liên tục**: script
  mong `0039` kế tiếp vì số lớn nhất trên `develop` là `0038`, nhưng nhánh được cấp
  `0041_clients.sql` (0039/0040 thuộc TN-04/TN-05 đang ở nhánh song song chưa gộp), không
  đổi số theo đúng ràng buộc được cấp; cần lead chạy lại sau khi 0039/0040 vào `develop`.

**CHƯA kiểm chứng**

- Chưa bấm tay trên iOS Simulator/máy thật; màn hình mới chỉ qua `tsc`, preview test
  (`ClientBook`/`ClientDetail`/ApiClient) và `vite build`, chưa chụp ảnh màn hình với dữ
  liệu khách thật (Harness không truyền clients mẫu vào `#sessions`).
- Backfill mới kiểm trên schema dựng lại trước 0041 với vài buổi (trùng tên, NULL, rỗng),
  chưa chạy trên bản sao dữ liệu sản xuất thật; thời gian migration với hàng chục nghìn
  buổi cũ chưa đo (vòng lặp tạo khách + nối từng buổi trong một giao dịch).
- Tìm kiếm khách nhiều từ dùng `foldSQL`/`strpos` như sessions; chưa đo hiệu năng với
  nghìn khách.
- Chưa có thao tác gộp hai khách trùng tên sau khi người dùng xác nhận; hiện phải sửa/xoá
  từng khách.

**Việc còn lại**

- Lead cập nhật số PR vào bảng trên khi mở PR; gộp `develop` khi có 0039/0040 để
  `check.sh --full` qua mục migration.
