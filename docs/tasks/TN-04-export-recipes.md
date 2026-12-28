# TN-04 — Công thức xuất nhiều bản

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/export-recipes` |
| Đợt | 2 |
| Migration được cấp | `0044_export_recipes.sql` |
| Vùng file chính | backend/internal/export, ExportPanel |
| Pull request | #39 |

## Vì sao

Một lần bấm ra bản in, bản Facebook và bản gửi khách.

## Phạm vi

- Lưu công thức: cạnh dài, chất lượng, đóng dấu, mẫu tên file
- Chạy nhiều công thức một lượt, tải về thành ZIP

## Xong khi

- [x] Các bản không ghi đè lên nhau
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-28

#### Quyết định

- Gói mới `backend/internal/recipe`: công thức lưu tên (1..80 ký tự, không ký tự điều khiển),
  cạnh dài (0 = giữ nguyên; 64..20 000; gửi 0 tường minh là lỗi), chất lượng (1..100, mặc định
  90), chữ đóng dấu (`watermark.Clean`, tối đa 60 ký tự có glyph), logo studio
  (`watermark.CleanLogoConfig`, cùng mặc định/khoảng với link album) và mẫu tên file (`{goc}`,
  `{ten}`, `{ngay}`, `{so}`, `{{`/`}}`; từ chối ký tự cấm/đường dẫn, placeholder lạ, ngoặc hở,
  tên quá 200 ký tự; đuôi luôn `.jpg`, tên gốc lạ được lọc `_`). Migration duy nhất
  `0044_export_recipes.sql` (đổi từ `0039` khi gộp PR #37 vì develop đã dùng `0043_guest_insights.sql`)
  thêm bảng `export_recipes` (`ON DELETE CASCADE` theo users, index theo user). `Repo` có `MemRepo` + `PGRepo` (giới hạn 20/tài khoản, đếm-rồi-chèn khoá dòng
  user), cùng bộ test tuân thủ `recipetest`; `MemRepo.DeleteUser` nối vào xoá tài khoản memory.
- HTTP đặt trong `internal/export`: `GET/POST /v1/export-recipes`, `PUT/DELETE
  /v1/export-recipes/{id}`, `POST /v1/images/{id}/export-recipes` và
  `/v1/sessions/{id}/export-recipes` (bộ lọc sao/cờ như xuất thường; `skipped` đếm ảnh không có
  nguồn), `GET /v1/export-runs/{id}/zip`. Mọi query scope theo owner; công thức/buổi/ảnh/lượt
  của người khác trả 404. Giới hạn mỗi lượt: 10 công thức × 100 ảnh × 300 bản (vượt → 400
  `invalid_input`); id công thức trùng trong yêu cầu được gộp. Tham số công thức được chụp lại
  vào payload từng job nên sửa/xoá sau đó không đổi lượt đang chạy.
- Tận dụng hàng đợi export (`jobs` kind `export`, thêm `runId`/`recipeId`/`folder`/`outputName`
  vào payload, giữ nguyên Claim/Heartbeat/Retry). Worker ghi bản công thức vào khoá riêng
  `<session>/<image>/recipe-<jobID>.jpg` qua `PutVariant` vào kho managed (không đè asset
  `export`, không đổ sang Drive), kết quả có `storageKey`; object được dọn sau 24 giờ
  (`ArtifactTTL`). ZIP stream từ kho, không kết xuất trong HTTP: còn job queued/running → 409;
  job hỏng/file thiếu/file >100 MB ghi vào `THIEU.txt`; tối đa 2 ZIP cùng lúc (429
  `rate_limited` + `Retry-After`), tổng ≤2 GB.
- Mỗi công thức một thư mục lọc ký tự cấm (rỗng → `cong-thuc`); trùng tên không phân biệt
  hoa/thường (kể cả sau lọc) nhận ` (2)`, ` (3)`; tên file trùng trong thư mục nhận `-2`, `-3`
  trước đuôi; so không phân biệt hoa/thường để Windows/macOS không ghi đè nhau.
- Logo đóng dấu đọc logo studio hiện tại lúc kết xuất (`Logos` interface, `gallery.PGRepo`);
  thiếu logo thì job hỏng rõ ràng ("bạn chưa tải logo studio lên"), không lặng lẽ bỏ. Hồ sơ
  giao ảnh vẫn nhúng vào mọi bản xuất như trước.
- Pháp lý/dữ liệu: thêm câu `Công thức xuất:` vào `legal/web/privacy.html` + dòng `disclosed`
  trong `legal_test.go`; thêm mục `exportRecipes` vào `/v1/me/export` (`account_export.go`) và
  seed `account_test.go` để `TestExportCoversEveryTable` xanh.
- Mobile: thẻ `ExportRecipesCard` trong `ExportPanel` (chỉ cho cả buổi chụp hoặc một ảnh; ẩn ở
  phạm vi chọn lẻ vì server chưa có lệnh theo danh sách): tạo/sửa/xoá, chọn nhiều, tiến độ, tải
  ZIP qua `DeviceExporter.saveRecipeZip` (native `files.download`, không qua JS). State/controller
  `ExportRecipeStore`, `RecipeRunTracker`, `recipeProblem`, `uniqueRecipeFolders` ở
  `mobile/src/state/exportRecipes.ts`; test `preview/export-recipes-test.ts` (61/61) nối cuối
  `scripts.test` trong `preview/package.json` (cuối chuỗi sau `share-qr-test.ts` và
  `insights-test.ts` khi gộp develop hai lần); thêm CRUD + nguồn ZIP vào `ApiClient`, 2 lệnh chạy
  vào `features/api.ts`, tracker giữ theo buổi chụp ở `useSessionTools`.

#### Đã thử

- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: đạt (gofmt, go vet, tsc
  mobile/preview, luật Cascable, không RAW/secret, HALD, Conventional Commit, migration 0044).
- Backend: `gofmt -l .` rỗng, `go vet ./...` sạch; `go test -p 2 -count=1 -race -timeout 20m -v
  ./...` với Postgres `cam_15` + MinIO thật: 41 gói `ok`, 0 `--- SKIP`, 0 FAIL, 0 DATA
  RACE (`GO_TEST_EXIT=0`).
- Store: `TestRecipeConformance` (memory+pg), `TestRecipeMigration`; `RunJobs` thêm vào
  `TestRepoConformance` (memory+pg); `internal/recipe` kiểm validation/mẫu/thư mục.
- API/export: `TestRecipesHTTP` (CRUD, validate, giới hạn 20 → 409, 404 chéo, 501),
  `TestRecipeRunAndZip` (snapshot payload, tên công thức trùng → thư mục `(2)`, ảnh trùng tên →
  `-2`, ZIP 9 mục JPEG, 404 chéo), `TestWorkerRecipeVariant` (khoá riêng, không ghi asset, logo),
  `TestWorkerRecipeMissingLogoFailsPermanently`, `TestExportRecipesWiringAndZip` (store memory +
  worker + ZIP thật), `TestPrivacyCoversEveryTable`, `TestExportCoversEveryTable`,
  `TestEveryProtectedRouteRequiresAuth`, `TestDisabledFeaturesReturn501`.
- Preview: `npm test` (gồm `export-recipes-test.ts` 61/61, `share-qr-test.ts` và `insights-test.ts`
  29/29 sau khi gộp develop), `npm run typecheck`, `npx vite build` rồi xoá `preview/dist`; mobile
  `npx tsc --noEmit`.
- Server thật cổng 8455 sau khi gộp `origin/develop` (PR #36 mã QR và PR #37 thấu hiểu khách xem):
  `ITEST_STRICT=1 API_BASE=http://127.0.0.1:8455 npx tsx itest.ts` → 286 đạt, 0 hỏng, 0 bỏ qua;
  gồm tạo/sửa/xoá công thức, chạy 2 công thức cho buổi chụp, ZIP có thư mục `Bản in` và
  `bản in (2)`, mọi bản là JPEG đúng cỡ, 404 chéo, và thống kê khách xem của PR #37 vẫn chạy.
- Gộp `origin/develop` lần hai (PR #37 / TN-13 `0043_guest_insights.sql`): conflict `README.md` và
  `preview/package.json` giữ cả hai phía (đủ `share-qr-test.ts`, `insights-test.ts`,
  `export-recipes-test.ts`); `privacy.html`, `legal_test.go`, `account_export.go`/`account_test.go`,
  `SessionTools.tsx`, `features/api.ts`, `itest.ts` tự ghép và đều còn cả `exportRecipes` lẫn
  `clientInsights` / `gallery_insights`. Migration đổi số `0039_export_recipes.sql` →
  `0044_export_recipes.sql` (develop đã dùng 0043). CSDL live `cam_15` còn bảng + dòng
  `schema_migrations` của bản 0039 thử nghiệm trước; đã xoá đúng bảng/record đó rồi server tự áp
  0044 trên schema sạch (các schema test mới đều chạy 0044 bình thường).
- Tạo ZIP thật từ server 8455 (2 ảnh gốc trùng tên, 2 công thức trùng tên): `unzip -t` không lỗi;
  giải nén bằng `ditto`/Python ra `Bản in/` và `bản in (2)/` × 2 JPEG, tên trùng thành `-2`, đúng
  byte đầu JPEG. Apple `unzip` 6.0 trên macOS lỗi tên UTF-8 khi giải nén (cùng hạn chế ZIP album
  hiện có); `ditto`/Archive Utility, Python `zipfile`, `bsdtar` đều đúng.

#### CHƯA kiểm chứng, giới hạn thật

- Chưa chạy giao diện trên iOS/Android thật (không sửa Swift): thẻ mới chỉ qua `tsc`, test logic
  Node và build preview; nút tải ZIP dùng `ImageExport.download` sẵn có nhưng chưa thử trên máy thật.
- Chạy theo tập ảnh chọn lẻ chưa có (chỉ cả buổi chụp có bộ lọc, hoặc một ảnh); thẻ ẩn ở phạm vi
  `selection`.
- Chưa có test riêng cho nhánh 429 khi 2 ZIP đồng thời, trần 100 MB/file, 2 GB/ZIP, hay
  `THIEU.txt` khi job hỏng thật; chưa đo ZIP lớn/thật (mới ảnh tổng hợp nhỏ).
- Logo chưa được chụp vào công thức lúc lưu: đổi/xoá logo sau đó thay đổi bản xuất lại; thiếu logo
  thì job hỏng.
- File bản công thức trong kho managed bị dọn sau 24 giờ; chưa có cách gia hạn khi tải ZIP muộn.

#### Việc còn lại

- Thêm chạy công thức cho danh sách ảnh chọn lẻ (cần endpoint nhận `imageIds`) nếu người dùng cần.
- Chụp logo vào payload công thức để đổi logo độc lập với bản đã lưu; bổ sung test 429/`THIEU.txt`
  và một lượt lớn thật.
- Cân nhắc gia hạn thời hạn file bản công thức khi người dùng tải ZIP gần mốc 24 giờ.
