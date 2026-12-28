# TN-06 — Sổ khách hàng

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/clients` |
| Đợt | 2 |
| Migration được cấp | `0046_clients.sql` (gốc `0041`, đổi số khi gộp PR #37) |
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

### 2026-12-28 — gộp develop PR #40 (studio team): sổ khách đi qua authz studio

**Quyết định**

- Gộp `origin/develop` (`1629649`, PR #40 TN-05 studio team, migration
  `0045_studio_team.sql`) giữ cả bốn tính năng: sổ khách hàng + studio team/authz +
  công thức xuất + guest insights/share QR. Xung đột nội dung ở 7 file, đều giữ cả hai:
  - `backend/internal/api/api.go`: `createSession` dùng `ownerID` studio từ `authorizeActive`;
    `renameSession` lấy `sess.UserID` từ `authorizeSession`; client gắn vào buổi phải cùng
    `ownerID`/`sess.UserID` (khác 404); `CreateSessionWithClient` nhận `ownerID`.
  - `backend/internal/legal/web/privacy.html`: giữ liên hệ khách hàng (Sổ khách hàng) cạnh
    Thành viên studio + Lời mời vào studio.
  - `backend/internal/store/memory/memory.go`: map `clients` + `studioMembers`/`studioInvites`;
    `DeleteUser` xoá clients và `deleteUserStudioRows`.
  - `backend/internal/store/pg/account_test.go`: id map có `client` + `invite`; seed giữ
    clients + session có `client_id` + studio + `export_recipes` + `gallery_insights`.
  - `mobile/src/App.tsx`, `mobile/src/screens/StorageScreen.tsx`: truyền cả `clients` và
    `studio`; Cài đặt hiện cả Sổ khách hàng lẫn nhóm Studio.
  - `preview/package.json`: `scripts.test` giữ đủ test cũ + `share-qr-test.ts` +
    `insights-test.ts` + `export-recipes-test.ts` + `studio-test.ts` + `clients-test.ts`.
- **Clients đi qua lớp phân quyền studio `authz`**: bỏ `ownsClient` tự so `UserID` người
  gọi; `listClients`/`createClient` dùng `authorizeActive` (ActionRead/ActionWrite, khách
  tạo ra thuộc `ownerID` của studio, không thuộc tài khoản editor); các route theo id dùng
  `authorizeClient` → `authz.Authorize(actor, cl.UserID, action)`: owner/editor đọc+ghi,
  viewer chỉ đọc (ghi nhận `403 forbidden`), người ngoài studio `404 not_found`; gắn/gỡ buổi
  kiểm quyền cả khách lẫn buổi qua `authorizeSession` và bắt cùng studio (khác studio 404).
- Thêm `TestClientStudioRoles` (owner/editor/viewer/người ngoài cho mọi route clients, khách
  do editor tạo thuộc chủ studio, cross-studio 404); cập nhật ma trận quyền
  `docs/studio-team.md` và mục phân quyền `docs/clients.md`.
- Migration giữ nguyên `0046_clients.sql`, nối tiếp `0045_studio_team.sql`; `check.sh` mục
  migration giờ ĐẠT.

**Đã thử sau khi gộp PR #40**

- `check.sh --full`: **ĐẠT toàn bộ** — gofmt, go vet, tsc mobile, typecheck preview, luật
  Cascable, file cấm, HALD, Conventional Commit, và migration `0046_clients.sql` đúng số liên
  tục sau `0045_studio_team.sql` (0043–0046).
- `mobile`: `npx tsc --noEmit` sạch.
- `preview`: `npm test` 23 bộ 0 hỏng (gồm `studio-test.ts`, `share-qr-test.ts`,
  `insights-test.ts`, `export-recipes-test.ts`, `clients-test.ts` 49 đạt); `npm run typecheck`
  sạch; `npx vite build` xong rồi xoá `preview/dist`.
- Live server cổng 8457 (dựng lại schema `public` DB `cam_17` sạch, bucket `cam-17`,
  27 migration gồm `0043`–`0046`): `ITEST_STRICT=1 API_BASE=http://127.0.0.1:8457 npx tsx
  itest.ts` → **328 đạt, 0 hỏng, 0 bỏ qua** (gồm Sổ khách hàng, studio, insights, export
  recipes); đã kill server theo pid.
- Backend full `go test -p 2 -count=1 -race -timeout 20m -v ./...` với Postgres/MinIO thật:
  **42 gói `ok`, 0 FAIL, 0 SKIP, 0 data race, EXIT=0** (`internal/api` 551s,
  `internal/store/pg` 248s, `internal/auth` 106s, `auth/memrepo` 181s, `gallery` 38s,
  `export` 25s, `recipe` 1s).

**CHƯA kiểm chứng sau khi gộp PR #40**

- Các mục "CHƯA kiểm chứng" của ba mục dưới vẫn nguyên (iOS thật, dữ liệu sản xuất, hiệu
  năng tìm kiếm, gộp khách trùng tên, nâng cấp từ DB đã chạy `0041` cũ).
- Giao diện mobile chưa ẩn nút ghi cho viewer studio (server vẫn chặn bằng 403); chưa thử
  màn hình Sổ khách hàng dưới vai trò editor/viewer trên máy thật.

### 2026-12-28 — gộp develop PR #39 (công thức xuất nhiều bản) giữ cả sổ khách hàng

**Quyết định**

- Gộp `origin/develop` (`98f03ab`, PR #39 TN-04 export recipes, migration
  `0044_export_recipes.sql`) giữ cả ba phía: sổ khách hàng + công thức xuất nhiều bản +
  guest insights/share QR. Xung đột nội dung ở 3 file, đều giữ cả hai:
  - `backend/internal/store/pg/account_export.go`: giữ cả section `clients` và `exportRecipes`.
  - `backend/internal/store/pg/account_test.go`: `seedEverything` giữ dòng khách + buổi chụp
    có `client_id`, thêm dòng `export_recipes` của TN-04.
  - `preview/package.json`: `scripts.test` giữ đủ test cũ + `share-qr-test.ts` +
    `insights-test.ts` + `export-recipes-test.ts` + `clients-test.ts`.
- Các file auto-merge đã kiểm giữ cả hai phía: README, `privacy.html` (Sổ khách hàng + công
  thức xuất + mức xem), `legal_test.go` (`clients`, `export_recipes`, `gallery_insights`),
  `api.go`/`features.go`, `mobile/src/App.tsx` + `api/client.ts` + `state/store.ts`
  (`useClientBook`/`useClientDetail` cạnh `useExportRecipes`), `SessionsScreen.tsx`,
  `StorageScreen.tsx`, `preview/itest.ts` (Sổ khách hàng + insights + export recipes).
- Migration của nhánh giữ nguyên `0046_clients.sql`; develop đã có `0044_export_recipes.sql`,
  còn `0045` của TN-05 chưa gộp, nên `check.sh` mục migration còn báo tới khi TN-05 vào.
  Không đổi số, không tự thêm 0045.

**Đã thử sau khi gộp PR #39**

- `mobile`: `npx tsc --noEmit` sạch.
- `preview`: `npm test` 22 bộ 0 hỏng (gồm `export-recipes-test.ts`, `share-qr-test.ts`,
  `insights-test.ts`, `clients-test.ts` 49 đạt); `npm run typecheck` sạch; `npx vite build`
  xong rồi xoá `preview/dist`.
- Live server cổng 8457 (dựng lại schema `public` của DB `cam_17` sạch, bucket `cam-17`,
  26 migration gồm `0044` + `0046`): `ITEST_STRICT=1 API_BASE=http://127.0.0.1:8457 npx tsx
  itest.ts` → **312 đạt, 0 hỏng, 0 bỏ qua** (gồm Sổ khách hàng, insights, export recipes);
  đã kill server theo pid.
- Backend full `go test -p 2 -count=1 -race -timeout 20m -v ./...` với Postgres/MinIO thật:
  **42 gói `ok`, 0 FAIL, 0 SKIP, 0 data race, EXIT=0** (`internal/api` 539s,
  `internal/store/pg` 253s, `internal/auth` 106s, `auth/memrepo` 182s, `gallery` 38s,
  `export` 24s, `recipe` 1s).
- `check.sh --full`: gofmt, go vet, tsc mobile, typecheck preview, luật Cascable, file cấm,
  HALD và Conventional Commit đều ĐẠT; mục **Migration báo lỗi số liên tục** vì `develop` mới
  tới `0044` nên script mong `0045` kế tiếp, còn nhánh có `0046_clients.sql` (0045 thuộc
  TN-05 chưa gộp). Lead gộp PR #40 (TN-05) rồi chạy lại `check.sh` là 0045, 0046 liên tục.

**CHƯA kiểm chứng sau khi gộp PR #39**

- Các mục "CHƯA kiểm chứng" của hai mục dưới vẫn nguyên (iOS thật, dữ liệu sản xuất, hiệu
  năng tìm kiếm, gộp khách trùng tên, nâng cấp từ DB đã chạy `0041` cũ).

### 2026-12-28 — gộp develop PR #37 (thấu hiểu khách xem) và đổi số migration thành 0046

**Quyết định**

- Gộp `origin/develop` (`3df19a4`, PR #37 TN-13 guest insights). Xung đột nội dung duy nhất ở
  `preview/package.json` và `backend/internal/legal/web/privacy.html`: giữ cả hai phía —
  `scripts.test` chạy đủ `... leak-trace-test.ts && share-qr-test.ts && insights-test.ts &&
  clients-test.ts`; chính sách giữ mục Sổ khách hàng / xoá khách của TN-06 và câu "thống kê
  mức xem" của TN-13 (cả mục xoá buổi chụp, xoá ảnh). Các file auto-merge đã kiểm giữ cả hai:
  README, `legal_test.go` (`clients` + `gallery_insights`), `account_export.go`/`account_test.go`
  (`clients` + `gallery_insights` trong export/seed), `preview/itest.ts` (Sổ khách hàng + thấu
  hiểu khách xem); `App.tsx`, `api/client.ts`, `SessionsScreen.tsx`, `StorageScreen.tsx`,
  `state/*` không xung đột.
- Đánh lại `0041_clients.sql` → `0046_clients.sql` theo thứ tự chốt TN-04 0044, TN-05 0045,
  TN-06 0046 (develop đã có `0043_guest_insights.sql`); nội dung migration giữ nguyên, cập
  nhật test backfill và tài liệu, commit riêng `chore(clients)`.
- Trước khi chạy itest live, dựng lại schema `public` của DB `cam_17` vì lần chạy trước đã
  ghi version `0041` vào `schema_migrations`; migration file đổi tên nên cần trạng thái sạch.
  Server live chạy 25 migration (gồm 0043 và 0046).

**Đã thử sau khi gộp**

- `mobile`: `npx tsc --noEmit` sạch.
- `preview`: `npm test` 21 bộ 0 hỏng (gồm `share-qr-test.ts`, `insights-test.ts`,
  `clients-test.ts` 49 đạt); `npm run typecheck` sạch; `npx vite build` xong rồi xoá `preview/dist`.
- Live server cổng 8457 (DB `cam_17`, bucket `cam-17`):
  `ITEST_STRICT=1 API_BASE=http://127.0.0.1:8457 npx tsx itest.ts` → **298 đạt, 0 hỏng,
  0 bỏ qua** (gồm Sổ khách hàng và thấu hiểu khách xem); đã kill server theo pid.
- Backend full `go test -p 2 -count=1 -race -timeout 20m -v ./...` với Postgres/MinIO thật:
  **41 gói `ok`, 0 FAIL, 0 SKIP, 0 data race, EXIT=0** (`internal/api` 561s,
  `internal/store/pg` 242s, `internal/auth` 109s, `auth/memrepo` 188s, `gallery` 39s).
- `check.sh --full`: gofmt, go vet, tsc mobile, typecheck preview, luật Cascable, file cấm,
  HALD và 6 commit Conventional Commit đều ĐẠT. Mục **Migration vẫn báo lỗi số liên tục**:
  script mong `0044` kế tiếp vì `develop` mới tới `0043`, còn nhánh có `0046_clients.sql`
  theo đúng thứ tự chốt TN-04 0044, TN-05 0045, TN-06 0046; TN-04/TN-05 chưa gộp vào
  `develop` (PR #39 đang mở). Không tự thêm 0044/0045 vì chúng thuộc nhánh khác; lead cần
  gộp hai nhánh đó rồi chạy lại `check.sh` — khi đó 0044, 0045, 0046 liên tục và ĐẠT.

**CHƯA kiểm chứng sau khi gộp**

- Các mục "CHƯA kiểm chứng" của mục trước vẫn nguyên (iOS thật, dữ liệu sản xuất, hiệu năng,
  gộp khách trùng tên). Chưa thử migration trên database đã áp dụng bản `0041` cũ: production
  chưa từng chạy nhánh này nên không cần đường nâng từ 0041 lên 0046; nếu có môi trường thử
  nào đã chạy `0041_clients.sql` thì phải dựng lại/đổi tên version trong `schema_migrations`.

### 2026-12-28 — Sổ khách hàng, backfill và màn hình điện thoại

**Quyết định**

- Thêm bảng `clients` và cột `sessions.client_id` (additive, FK `ON DELETE SET NULL`).
  Buổi chụp giữ `client_name` tự do như cũ; gắn khách thì đồng bộ tên khách lên buổi,
  sửa tên khách thì đồng bộ lại. Xoá khách chỉ gỡ liên kết, buổi chụp/ảnh còn nguyên và
  giữ tên chữ cũ làm tên tự do.
- Backfill tạo **một khách riêng cho mỗi buổi** có `client_name` khác rỗng, không gộp
  theo tên: chữ gõ tay không có mã định danh, hai người trùng tên rất phổ biến, gộp sai
  sẽ sửa/xoá nhầm người khác; khách dư thì người dùng tự xoá được. Có test Postgres dựng
  lược đồ trước `0046`, gieo hai buổi cùng tên + NULL + rỗng, chạy migration và kiểm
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
- `check.sh --full` ở lần đầu: mọi mục ĐẠT trừ mục migration báo lỗi số liên tục vì khi đó
  nhánh được cấp `0041` còn `develop` dừng ở `0038` (TN-04/TN-05 chưa gộp). Sau gộp PR #37
  đã đổi số thành `0046`; kết quả kiểm tra cuối ở mục gộp develop bên trên.

**CHƯA kiểm chứng**

- Chưa bấm tay trên iOS Simulator/máy thật; màn hình mới chỉ qua `tsc`, preview test
  (`ClientBook`/`ClientDetail`/ApiClient) và `vite build`, chưa chụp ảnh màn hình với dữ
  liệu khách thật (Harness không truyền clients mẫu vào `#sessions`).
- Backfill mới kiểm trên schema dựng lại trước 0046 với vài buổi (trùng tên, NULL, rỗng),
  chưa chạy trên bản sao dữ liệu sản xuất thật; thời gian migration với hàng chục nghìn
  buổi cũ chưa đo (vòng lặp tạo khách + nối từng buổi trong một giao dịch).
- Tìm kiếm khách nhiều từ dùng `foldSQL`/`strpos` như sessions; chưa đo hiệu năng với
  nghìn khách.
- Chưa có thao tác gộp hai khách trùng tên sau khi người dùng xác nhận; hiện phải sửa/xoá
  từng khách.

**Việc còn lại**

- Không còn vướng migration: TN-04 `0044`, TN-05 `0045` đã vào `develop`, nhánh mang
  `0046_clients.sql`; `check.sh --full` ĐẠT toàn bộ sau khi gộp PR #40.
