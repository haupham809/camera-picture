---
name: camera-testing
description: Chạy và viết test cho dự án camera (Go backend + React Native TS + preview harness) — ma trận test đầy đủ như CI, gofmt/go vet/go test -race -count=1, Postgres + MinIO thật bằng docker compose, vì sao SKIP bị coi là hỏng, cổng CAMERA_PG_PORT/CAMERA_MINIO_PORT và TEST_DATABASE_URL/TEST_MINIO_ENDPOINT, mobile tsc, preview npm test/typecheck/build, itest client↔server thật, storetest hai bản memory+pg, golden testdata, drift test Go↔TS, viết API handler test và preview harness test. Dùng khi người dùng nói "chạy test", "viết test", "test matrix", "go test", "test backend/mobile/preview", "itest", "kiểm thử", "TDD", "test bị SKIP", "golden", "test tích hợp", "kiểm tra test", "CI".
---

# Chạy và viết test cho dự án camera

Bối cảnh: phần lớn test ở repo này là **test bắt trôi dạt** (drift) — hằng số LUT
Go↔TS, công thức chỉnh màu/crop giữa thiết bị và server, idempotent đồng bộ,
hợp đồng JSON client↔server. Loại lỗi đó không làm gãy build, không crash; nó chỉ
lộ ra qua khiếu nại của khách hàng sau nhiều tháng. Vì vậy test phải chạy thật với
Postgres/MinIO thật, và một test bị SKIP nghĩa là nó **chưa chạy**.

Đọc thêm khi cần: `.github/workflows/ci.yml`, `CONTRIBUTING.md`,
`docs/setup.md`, `docs/adr/0001-capture-strategy.md`,
`docs/hald-lut-format.md`, `docs/crop.md`.

## Ma trận test (khớp CI)

| Lớp | Lệnh (chạy từ gốc repo) | Cần gì | Bắt gì |
|---|---|---|---|
| Go format | `cd backend && gofmt -l .` (phải rỗng) | Go | Format |
| Go vet | `cd backend && go vet ./...` | Go | Lỗi tĩnh |
| Go test | `cd backend && go test -count=1 -race -v ./...` | Postgres + MinIO | Unit, storetest memory+pg, tích hợp thật, drift |
| Mobile typecheck | `cd mobile && npx tsc --noEmit` | `mobile/node_modules` | Kiểu API Skia/RN |
| Preview harness | `cd preview && npm test` | `preview/node_modules` **và** `mobile/node_modules` | Capture adapter, tether, app, adjust, crop, features, events, metadata |
| Preview typecheck | `cd preview && npm run typecheck` | `preview/node_modules` | TS của preview |
| Preview build | `cd preview && npm run build` | `preview/node_modules` | Vite bundle |
| itest client↔server | `cd preview && ITEST_STRICT=1 npm run itest` | Backend thật + Postgres + MinIO + `PUBLIC_BASE_URL` | Trôi dạt Go↔TS: tên trường JSON, mã lỗi, mã HTTP, con trỏ sync, SSE, TOTP, export/share |

### 1. Dựng Postgres và MinIO thật

```bash
docker compose up -d --wait     # postgres + minio, --wait chờ healthcheck
docker compose ps
```

Từ gốc repo. **Không sửa `docker-compose.yml`** khi cổng bị chiếm; đổi bằng biến
môi trường (xem dưới). CI dựng bằng đúng file này.

Cổng mặc định: Postgres `5433` (trong container 5432), MinIO API `9100` (trong
container 9000), MinIO console `9101` (trong container 9001). Trên máy dev,
`5433` có thể đã bị Postgres khác chiếm (README ghi rõ). Khi đó đặt biến cho
**cả compose lẫn test**:

```bash
export CAMERA_PG_PORT=5434
export CAMERA_MINIO_PORT=9200
export CAMERA_MINIO_CONSOLE_PORT=9201
docker compose up -d --wait

# Test Go đọc các biến này (không đọc CAMERA_*):
export TEST_DATABASE_URL="postgres://camera:camera@127.0.0.1:${CAMERA_PG_PORT}/camera?sslmode=disable"
export TEST_MINIO_ENDPOINT="127.0.0.1:${CAMERA_MINIO_PORT}"
# tuỳ chọn nếu đổi credential:
# export TEST_MINIO_ACCESS_KEY=devkey
# export TEST_MINIO_SECRET_KEY=devsecret123
```

- `TEST_DATABASE_URL`: mặc định `postgres://camera:camera@127.0.0.1:5433/camera?sslmode=disable`
  ở hầu hết test; riêng `backend/internal/culling/pgrepo/pgrepo_test.go` **không có
  mặc định** — thiếu biến là nó skip. CI đặt biến này cho bước `go test`.
- `TEST_MINIO_ENDPOINT`: mặc định `127.0.0.1:9100` (`TEST_MINIO_ACCESS_KEY` =
  `devkey`, `TEST_MINIO_SECRET_KEY` = `devsecret123`, khớp compose).
- Đặt `TEST_MINIO_ENDPOINT=127.0.0.1:9200` khi đổi `CAMERA_MINIO_PORT`; đặt
  `TEST_DATABASE_URL` khi đổi `CAMERA_PG_PORT`. Quên một trong hai thì test tích
  hợp **tự skip** và `go test` vẫn báo `ok`.
- `SKIP_MINIO_TESTS` (nếu có trong môi trường) làm mọi test MinIO skip — chỉ dùng
  khi thử cục bộ, đừng để set khi kiểm tra ngang CI.

### 2. `go test` đúng như CI

```bash
cd backend
gofmt_out=$(gofmt -l .)
if [ -n "$gofmt_out" ]; then echo "Chưa gofmt:"; echo "$gofmt_out"; exit 1; fi
go vet ./...

# Ghi ra file: nối ống sẽ làm mất mã thoát của go test.
go test -count=1 -race -v ./... > /tmp/backend-test.log 2>&1 || { cat /tmp/backend-test.log; exit 1; }
grep '^ok' /tmp/backend-test.log

# Test tích hợp tự skip khi thiếu Postgres/MinIO, go test vẫn ok.
# Ở CI, một SKIP nghĩa là test đã không chạy -> fail.
if grep -A1 -- '--- SKIP' /tmp/backend-test.log; then
  echo "Các test ở trên bị bỏ qua — thiếu Postgres hoặc MinIO?"
  exit 1
fi
```

Vì sao từng cờ:

- **`-count=1`**: cache của Go không theo dõi file nằm ngoài module. Có test đọc
  chéo file bên `mobile/`: `TestConstantsMatchMobile` trong
  `backend/internal/imaging/lut/consistency_test.go` đọc
  `../../../../mobile/src/color/gradeShader.ts`. Sửa file TS mà không có
  `-count=1` thì Go có thể trả `ok (cached)` của lần chạy cũ.
- **`-race`**: store có mutex và bị nhiều request gọi đồng thời
  (`QuotaHoldsUnderConcurrency`, `EditHistoryConcurrentPuts`). Lỗi tranh chấp
  gần như không tái hiện thủ công.
- **`-v`**: cần để thấy dòng `--- SKIP`. Không có `-v` thì `go test` chỉ in `ok`
  cho package bị skip một phần.
- **Ghi log rồi `cat`** thay vì `go test ... | tee`: pipeline làm mất mã thoát
  (trừ khi bật `pipefail`). CI làm đúng vậy.

Các chỗ dễ `SKIP` cần nhớ: `internal/store/pg`, `internal/culling/pgrepo`,
`internal/migrate`, `internal/events/pg_test.go`, `internal/export/repo_test.go`,
`internal/gallery/repo_test.go`, `internal/storage/miniostore`;
`TestConstantsMatchMobile` cũng skip nếu thiếu cây `mobile/` (layout lạ). Trong
worktree bình thường, hai nguyên nhân chính là **Postgres** và **MinIO**.

### 3. Mobile và preview

```bash
cd mobile && npm ci && npx tsc --noEmit
cd preview && npm ci && npm test && npm run typecheck && npm run build
```

- CI dùng Node 22, Go 1.26 (go.mod ghi `go 1.25.0`). Máy dev cần Go 1.23+, Node 20+.
- `preview/package.json` `scripts.test` là một chuỗi nối 8 file:
  `capture-test.ts && tether-test.ts && app-test.ts && adjust-test.ts &&
  crop-test.ts && features-test.ts && events-test.ts && export-meta-test.ts`.
  Chạy lẻ: `cd preview && npx tsx capture-test.ts`.
- Test `adjust-test.ts` và `crop-test.ts` nạp `@shopify/react-native-skia` từ
  **`mobile/node_modules`** (`createRequire(resolve(here, '../mobile/package.json'))`)
  để chạy CanvasKit. Vì vậy cần cả `mobile/node_modules` lẫn `preview/node_modules`.
  Trong worktree mới, symlink hai thư mục này từ cây chính (xem
  `camera-git-flow`) hoặc `npm ci`.
- `npm run build` sinh `preview/dist/` — thư mục này **không** nằm trong
  `.gitignore`; đừng commit, xoá bằng `rm -rf preview/dist` nếu cần.

### 4. itest client ↔ server thật

`preview/itest.ts` **không mock fetch**: nó dựng `ApiClient` thật, gọi HTTP/SSE
tới backend thật (`go build ./cmd/api`), có XHR tối thiểu trên `node:http` để chạy
luồng sự kiện. Thứ dễ sai là chỗ Go và TS khớp/không khớp với nhau (tên trường,
mã lỗi, mã HTTP, con trỏ đồng bộ), mock chỉ khẳng định lại giả định của mình.

Quy trình giống CI:

```bash
docker compose up -d --wait
cd backend && go build -o /tmp/camera-api ./cmd/api

API_ADDR=127.0.0.1:8420 \
DATABASE_URL='postgres://camera:camera@127.0.0.1:5433/camera?sslmode=disable' \
MINIO_ENDPOINT=127.0.0.1:9100 MINIO_ACCESS_KEY=devkey MINIO_SECRET_KEY=devsecret123 \
PUBLIC_BASE_URL=http://127.0.0.1:8420 \
STORAGE_SECRET_KEY='YWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWFhYWE=' \
/tmp/camera-api > /tmp/api.log 2>&1 &
API_PID=$!

curl -fsS --retry 30 --retry-connrefused --retry-delay 1 http://127.0.0.1:8420/healthz

cd preview
API_BASE=http://127.0.0.1:8420 ITEST_STRICT=1 npm run itest
# xong:
kill "$API_PID"
```

- `API_ADDR` cho server, `API_BASE` cho `itest.ts` (mặc định
  `http://127.0.0.1:8420`). Cổng 8420 bị chiếm thì đổi cả hai (vd. 8430).
- `DATABASE_URL` + `MINIO_ENDPOINT` bật provider `managed` (upload/download thật).
  `MINIO_ACCESS_KEY`/`MINIO_SECRET_KEY` phải khớp compose. `MINIO_BUCKET` mặc định
  `camera`; chạy song song nhiều feature thì đặt bucket riêng (xem
  `camera-parallel-features`).
- `PUBLIC_BASE_URL` bật tính năng chia sẻ album; thiếu nó `itest` in `SKIP` cho
  phần share.
- `STORAGE_SECRET_KEY` (base64 32 byte) bật TOTP/Google Drive trong lần chạy thử;
  CI dùng khoá giả cố định ở trên.
- **`ITEST_STRICT=1`**: biến mọi `skip()` thành exit 1. Không có nó, thiếu MinIO
  hay `PUBLIC_BASE_URL` vẫn `PASS` với vài dòng `SKIP`. Luôn đặt khi kiểm tra thật.
- Server tự chạy migration lúc khởi động (có advisory lock); dùng lại DB dev được,
  `itest` tạo email ngẫu nhiên `it-<timestamp>-<rand>@example.test` nên chạy nhiều
  lần/nhiều tiến trình trên cùng DB vẫn an toàn.
- `itest` in tổng kết `<passed> đạt, <failed> hỏng, <skipped> bỏ qua`; đọc kỹ dòng
  bỏ qua. Có lỗi thì `cat /tmp/api.log` (CI làm vậy khi `npm run itest` fail).

## Viết test trong repo này

### A. Store conformance test (memory + pg chạy cùng một bộ)

Hợp đồng nằm ở `backend/internal/store/storetest/` (các file `conformance.go`,
`assets.go`, `edits.go`, `look.go`, `sessions.go`). `storetest.Run` chạy cùng bộ
test cho hai bản:

- memory: `backend/internal/store/memory/conformance_test.go`
- Postgres: `backend/internal/store/pg/pg_test.go` (`TestConformance`)

Thêm hành vi mới cho store:

1. Viết `func testX(t *testing.T, s store.Store)` trong package `storetest`, dùng
   `s.TestUserID(t)` để lấy user mới (pg có FK, memory cũng tạo user mới), thời
   gian giả cố định, `longAgo` khi cần.
2. Đăng ký tên vào danh sách `tests` trong `Run` (`conformance.go`). **Không**
   viết test riêng cho từng bản — mục đích của storetest là ép memory và pg hành
   xử giống nhau; lệch hành vi là loại lỗi tệ nhất vì mọi test tầng trên xanh
   trong khi production sai.
3. Chạy `cd backend && go test -count=1 -race ./internal/store/...`.

Các subtest hiện có để tham khảo (tên trong `tests` của `Run` / hàm tương ứng):
`BatchUpsertIsIdempotent` (`testBatchUpsertIsIdempotent`),
`DeltaSyncLosesNothing` (`testDeltaSyncLosesNothing`),
`ChangesIsIncremental` (`testChangesIsIncremental`),
`SoftDeletePropagates`, `EditHistorySkipsIdenticalState`,
`EditHistoryPruneLimit`, `QuotaHoldsUnderConcurrency`...

### B. Golden files trong `backend/internal/**/testdata/`

Bộ số vàng dùng chung Go ↔ TS, luôn sinh từ Go (trừ `delivery_golden.json` cập
nhật đồng bộ tay cả hai phía):

| Golden | Go sinh/kiểm | TS kiểm | Cách sinh lại |
|---|---|---|---|
| `internal/imaging/adjust/testdata/golden.json` | `TestGolden` | `preview/adjust-test.ts` (chạy `GRADE_SKSL` thật bằng CanvasKit) | `cd backend && go test ./internal/imaging/adjust -update` |
| `internal/imaging/geometry/testdata/crop-golden.json` + `orient6.jpg` | `TestCropGolden`, `TestOrientationFixtureUpToDate` (`internal/export/crop_golden_test.go`) | `preview/crop-test.ts` | `go test ./internal/export -run TestCropGolden -update` (và `TestOrientationFixtureUpToDate`; lệnh gộp ở dưới) |
| `internal/imaging/jpegmeta/testdata/delivery_golden.json` | `TestDeliveryGolden` | `preview/export-meta-test.ts` (so từng byte XMP/IPTC) | Không có `-update`: sửa Go + TS + file golden trong cùng một commit |

Lệnh sinh lại crop golden (đổi cả hai bên hình học):

```bash
cd backend
go test ./internal/export -run 'TestCropGolden|TestOrientationFixtureUpToDate' -update
```

Quy tắc: đổi công thức có chủ đích → đổi Go trước, chạy lệnh `-update`, sửa bản
TS cho xanh, commit **cùng nhau** kèm cập nhật docs (`docs/adjustments.md`,
`docs/crop.md`, `docs/hald-lut-format.md`...). Đừng sửa tay golden; đừng đổi
dung sai cho có (commit `test(export): nới dung sai so màu...` là ngoại lệ có lý
do kiến trúc FMA Linux/macOS, phải ghi lý do trong thân commit).

### C. Drift test Go ↔ TS và thiết bị ↔ server

- Go ↔ TS hằng số: `TestConstantsMatchMobile` trong
  `backend/internal/imaging/lut/consistency_test.go` đọc thẳng
  `mobile/src/color/gradeShader.ts` và so `HALD_SIZE`/`HALD_TILES` (HaldDim kiểm
  gián tiếp). Khi thêm hằng số dùng chung ngôn ngữ mới, viết test đọc chéo tương
  tự — dự án **không có codegen** giữa Go và TS.
- Thiết bị ↔ server màu: `TestDeviceServerParity` (lut), `adjust-test.ts` (biên
  dịch `GRADE_SKSL` bằng CanvasKit), `crop-test.ts` (ma trận Skia + màu),
  `export-meta-test.ts` (byte XMP/IPTC). Đây là loại test phải chạy cả `go test`
  lẫn `preview npm test`; sửa một bên thì bên kia phải xanh lại.
- Hợp đồng dây Go ↔ TS (tên trường JSON, mã lỗi, HTTP status): không có codegen,
  nên `preview/itest.ts` là chỗ bắt drift. Thêm endpoint/field/mã lỗi thì thêm
  check vào `itest.ts` (dùng `check`, `expectError`), không mock fetch.

### D. API handler test

Nằm ở `backend/internal/api/*_test.go`, chạy với memory store + `httptest`, không
cần mạng/DB:

```go
c := newAuthed(t)                      // server memory + user đã đăng nhập
sid := mkSession(t, c)
rec := c.do(t, "PUT", "/v1/images/"+imgID+"/edit", protocol.PutEditRequest{Rating: 5})
if rec.Code != http.StatusOK { t.Fatalf("code = %d, muốn 200 (%s)", rec.Code, rec.Body) }
got := decodeInto[protocol.EditRecord](t, rec)
```

- Helper sẵn có trong `api_test.go`: `newTestServer()` (memory + `memory.New` id/thời
  gian xác định), `newAuthed(t)`, `signUpAs(t, h, email)`, `mkSession`, `doAuth`,
  `decodeInto[T]`, `do`; một số file có helper riêng (`wantError` trong
  `preset_http_test.go`, `newPresetServer` cho repo giả).
- Luôn kiểm:
  - Lỗi dùng **mã ổn định** trong `protocol.ErrCode*` (không so `Message`).
  - Tài nguyên của người khác trả **404 `not_found`**, không 403, và thân phản hồi
    giống id không tồn tại (`TestCannotAccessOtherUsersData`,
    `TestNonexistentAndForeignLookAlike`).
  - Feature chưa cấu hình trả **501 `not_configured`**; lỗi nội bộ không lộ chi
    tiết (`TestInternalErrorsDoNotLeak`).
  - Mọi route cần auth vẫn nằm trong `TestEveryProtectedRouteRequiresAuth`.
- Handler test không cần Postgres; hành vi store thật kiểm ở storetest/pg và
  drift client↔server kiểm ở `itest.ts`.

### E. Preview harness test (TS chạy trong Node)

Các file ở gốc `preview/`: `capture-test.ts`, `tether-test.ts`, `app-test.ts`,
`adjust-test.ts`, `crop-test.ts`, `features-test.ts`, `events-test.ts`,
`export-meta-test.ts`, và `itest.ts`. Không cần trình duyệt, không cần máy ảnh;
import mã nguồn thật qua alias `@app/...` (trỏ `mobile/src`). Đồ giả dùng đồng hồ
giả, `Spec`/emitter giả, server giả cho `ApiClient`; `tsx` chạy trực tiếp.

Phong cách assertion (chép từ file sẵn có):

```ts
let passed = 0;
let failed = 0;

function check(name: string, ok: boolean, detail = '') {
  if (ok) {
    passed++;
    console.log(`  PASS  ${name}`);
  } else {
    failed++;
    console.log(`  FAIL  ${name}${detail ? ' — ' + detail : ''}`);
  }
}

function eq(name: string, got: unknown, want: unknown) {
  const [g, w] = [JSON.stringify(got), JSON.stringify(want)];
  check(name, g === w, `nhận ${g}, mong đợi ${w}`);
}

// ... gọi check/eq ...

console.log(`\n${passed} đạt, ${failed} hỏng`);
process.exit(failed === 0 ? 0 : 1);
```

Một số file bọc trong `main()` rồi `main().catch(e => { console.error(...); process.exit(1); })`.
Thêm file test mới:

1. Tạo `preview/<ten>-test.ts`, chạy `cd preview && npx tsx <ten>-test.ts`.
2. Thêm vào chuỗi `scripts.test` trong `preview/package.json` (để CI chạy). Đây là
   file dùng chung hay conflict khi nhiều nhánh song song — xem
   `camera-parallel-features`.
3. Nếu cần CanvasKit (`@shopify/react-native-skia`), dùng `createRequire` từ
   `mobile/package.json` như `adjust-test.ts`/`crop-test.ts`.

### F. Khi nào thêm migration test

- **Mọi migration mới** tự chạy trong `TestMigrationsApply`
  (`backend/internal/migrate/migrate_test.go`) và trong mỗi test pg (chúng gọi
  `migrate.Run` trên schema riêng). Nếu migration thêm bảng/cột mà tầng trên dùng,
  thêm tên bảng/cột vào `wantTables`/assertion trong `migrate_test.go`.
- **Migration biến đổi dữ liệu cũ** (backfill, ràng buộc mới trên dữ liệu đã có):
  viết test hồi quy chạy schema cũ rồi áp migration mới và kiểm dữ liệu. Xem mẫu
  `TestMigration0004RebuildsUsage` trong `backend/internal/store/pg/assets_test.go`
  (tạo schema `truoc_0004`, chạy migration cũ, chèn dữ liệu, chạy migration mới).
- **Hành vi store mới** (kể cả đọc/ghi bảng mới): viết vào `storetest` để cả
  memory lẫn pg phải qua (mục A), không chỉ test pg.
- Migration phải additive: không sửa file cũ; `check.sh` kiểm tên/số.

## Cạm bẫy

- **Test đọc file ngoài Go module**: `TestConstantsMatchMobile` đọc
  `../../../../mobile/src/color/gradeShader.ts`. Cache Go không theo dõi file đó
  → luôn `-count=1`; layout thiếu `mobile/` thì test skip thay vì fail (đừng nhầm
  `ok` là đã kiểm chéo).
- **MinIO bucket mỗi test**: `miniostore` tạo bucket `test-<UnixNano>` rồi
  `EnsureBucket`, không dùng bucket cố định. Nhiều test/nhiều worktree dùng chung
  một MinIO vẫn an toàn; đừng đặt tên bucket cố định trong test mới.
- **Postgres schema mỗi test**: `store/pg`, `culling/pgrepo`, `migrate`,
  `gallery`, `export` tạo schema `t<UnixNano>`/`test_<UnixNano>`, đặt
  `search_path`, `migrate.Run`, cleanup `DROP SCHEMA ... CASCADE`. Không dùng
  schema `public`, không drop database; test song song an toàn.
  `events/pg_test.go` dùng LISTEN/NOTIFY với session id duy nhất nên cũng an toàn.
- **`node_modules`**: `mobile/node_modules` cần cho `tsc` và cho CanvasKit của
  preview; `preview/node_modules` cần cho `tsx`/Vite. Trong worktree mới phải
  symlink hoặc `npm ci`; `npx tsx` không tìm thấy nếu thiếu.
- **Đừng mock dây thật**: test tích hợp Go chạy Postgres/MinIO thật (presigned PUT
  có ràng buộc kích thước; DDL chỉ Postgres kiểm được); `itest` chạy server thật
  (Go↔TS không codegen). Mock chỉ dùng ở biên đơn vị: memory store + `httptest`
  cho handler, đồng hồ/emitter giả cho preview harness.
- **SKIP = chưa test**: kiểm `grep -A1 -- '--- SKIP'`; `ITEST_STRICT=1`; thiếu
  `TEST_DATABASE_URL` làm `culling/pgrepo` skip; `SKIP_MINIO_TESTS` làm toàn bộ
  test MinIO skip; thiếu MinIO/Postgres thì test tích hợp skip mà `go test` vẫn
  `ok`.
- **Cổng bị chiếm**: 5433/9100/9101 (compose), 8420 (app/itest), 5199 (preview
  dev). Đổi cổng thì phải đổi cả phía service lẫn phía test
  (`CAMERA_*` ↔ `TEST_*`; `API_ADDR` ↔ `API_BASE`). Tuyệt đối không sửa
  `docker-compose.yml` cho riêng máy mình.
- **Pipeline làm mất mã thoát**: `go test ... | tee` có thể báo thành công dù test
  đỏ; dùng log file hoặc `set -o pipefail`.
- **`preview/dist/`**: `npm run build` sinh ra và nó không bị `.gitignore`;
  đừng commit, dọn đi trước khi báo xong.
- **Chạy nhiều thứ song song**: `go test` + `npm test` + `itest` có thể chạy cùng
  lúc trên cùng Postgres/MinIO nếu mỗi cái dùng schema/bucket/email riêng; đừng
  `docker compose down` khi việc khác còn chạy (xem `camera-parallel-features`).
