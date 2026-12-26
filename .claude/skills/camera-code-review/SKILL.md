---
name: camera-code-review
description: Review code hoặc diff cho dự án camera theo đúng luật của repo — ba luật bất biến (rẽ nhánh theo capabilities, pixel không qua cầu JS, "Cascable" chỉ trong mobile/ios/CaptureSource), ADR 0001–0003, bất biến sync/revision, ổn định ErrorResponse code, ownership trả 404 không 403, không secret/RAW/SDK, giao dịch/atomicity, migration additive + test, docs/ADR, test đúng tầng và không có --- SKIP. Dùng khi người dùng nói "review code", "review diff", "code review", "rà soát PR", "duyệt pull request", "kiểm tra nhánh này", "review trước khi merge", "tìm lỗi trong diff", "đánh giá thay đổi", hoặc nhờ xử lý/rerun các finding review.
---

# Review code/diff dự án camera

Mục tiêu: tìm lỗi **thật** có kịch bản hỏng cụ thể, đối chiếu luật của repo chứ
không theo sở thích chung. Kết luận phải có bằng chứng (file:line, lệnh đã chạy).
Không bịa finding cho đủ danh sách; nếu không có lỗi thì nói rõ "Không tìm thấy
vấn đề nào" kèm những gì đã kiểm.

Tài liệu gốc cần đọc khi diff chạm vào vùng liên quan:
`CONTRIBUTING.md`, `README.md`, `docs/adr/0001-capture-strategy.md`,
`docs/adr/0002-auth-and-storage.md`, `docs/adr/0003-capture-fallback.md`,
`docs/hald-lut-format.md`, `docs/adjustments.md`, `docs/crop.md`,
`docs/xmp-sidecar.md`, `docs/setup.md`.

## Quy trình review

### 1. Xác định base và head

```bash
git status --short                 # thay đổi chưa commit (nếu review working tree)
git fetch origin                   # nếu cần cập nhật ref
BASE=$(git merge-base HEAD develop)   # hotfix: dùng main; nhánh develop: develop
git log --oneline --decorate "$BASE..HEAD"
git diff --stat "$BASE...HEAD"
git diff --name-only "$BASE...HEAD"
git diff "$BASE...HEAD"
```

- PR/nhánh: dùng `"$BASE...HEAD"` (ba chấm = từ merge-base, không lẫn thay đổi của
  develop). Review một commit: `git show <sha>`.
- Có thay đổi chưa commit: xem thêm `git diff` và `git diff --cached`.
- Ghi lại head SHA (`git rev-parse --short HEAD`) để dùng khi yêu cầu fix/rerun.

### 2. Đọc diff và test đi kèm

- Đọc cả file test bị chạm: `git diff --stat "$BASE...HEAD" -- '*_test.go'
  preview/*-test.ts preview/itest.ts`; xem test mới có thực sự kiểm hành vi mới
  không hay chỉ chạy được.
- Đọc ngữ cảnh quanh hàm bị sửa (comment trong repo thường giải thích **vì sao**
  một dòng không được đổi — đừng đề xuất phá vỡ chúng).
- Xem docs/ADR có được cập nhật khi quyết định thay đổi không.

### 3. Chạy kiểm tra cơ khí

```bash
# Luật quy ước nhanh (gofmt, Cascable, file cấm, HALD, commit, migration)
bash .claude/skills/camera-code-check/scripts/check.sh --full

# Ma trận test đầy đủ như CI (xem camera-testing để biết chi tiết)
cd backend && test -z "$(gofmt -l .)" && go vet ./... && \
  go test -count=1 -race -v ./... > /tmp/review-test.log 2>&1 || { cat /tmp/review-test.log; exit 1; }
grep '^ok' /tmp/review-test.log
grep -A1 -- '--- SKIP' /tmp/review-test.log && echo "CÓ TEST BỊ SKIP"
cd ../mobile && npx tsc --noEmit
cd ../preview && npm test && npm run typecheck
```

- Cần Postgres/MinIO thật: `docker compose up -d --wait` (xem `camera-testing` cho
  biến cổng `CAMERA_*`/`TEST_*`). Một `--- SKIP` = test tích hợp không chạy.
- Nếu diff chạm API client/server, chạy thêm `itest` với server thật
  (`ITEST_STRICT=1`).
- Nếu chỉ sửa docs/thông báo: `check.sh` + test liên quan là đủ; nói rõ đã bỏ
  qua gì và vì sao.

## Checklist review

### Ba luật (ADR 0001) — vi phạm là chặn merge

1. **Rẽ nhánh theo `capabilities`, không theo hãng máy/SDK.**
   - Tầng trên phải dùng `can(camera, 'liveView')`,
     `capabilities.includes('previewWithoutFullDownload')`... Không được
     `if (camera.manufacturer === 'Nikon')`, không branch theo `model`, không
     kiểm tra tên SDK/backend trong JS.
   - `CameraCapability` mới phải được thêm ở `mobile/src/capture/types.ts`, giải
     mã ở `createNativeCaptureSource.ts` (`decodeCapabilities`) và native Swift
     tương ứng; UI ẩn/hiện theo capability, không suy từ hãng.
   - Go: `capabilities` chỉ lưu/truyền lại, không suy capability từ manufacturer.
   - Quét cơ khí, rồi đọc từng kết quả (fixtures/tests có thể chứa tên hãng):
     ```bash
     git grep -nE "(manufacturer|model)\s*[=!]==?|'Nikon'|\"Nikon\"|'Canon'|\"Canon\"|'Sony'|\"Sony\"" \
       -- mobile/src backend/internal
     git grep -nE "Cascable|cascable" -- mobile/src backend/internal preview/src mobile/ios ':!mobile/ios/CaptureSource'
     ```
2. **Pixel không đi qua cầu JS.** Ảnh luôn là `ImageHandle` (`uri` native); một
   NEF 50–60MB.
   - Diff không được thêm byte ảnh/RAW base64 hoặc `ArrayBuffer`/`FileReader`
     vào JS cho ảnh lớn. Ngoại lệ đã chấp nhận: logo studio (native thu về ≤1024
     px, PNG/JPEG ≤2MB, gửi `pngBase64`), ảnh xuất JPEG đã render trên máy
     (`export/render.ts` trả base64 cho native ghi), preview web/`data:` nhỏ.
   - API Go không stream file ảnh trừ ngoại lệ album (chỉ thumb + preview trên
     Drive, ≤20MB/file, 6 lượt cùng lúc, 30s/lượt, cache RAM). Upload đi thẳng
     qua presigned URL; xem nhanh:
     ```bash
     git grep -nE "base64|FileReader|readAsDataURL|Uint8Array|arrayBuffer\(" -- mobile/src
     git diff "$BASE...HEAD" -- backend/internal/api | grep -nE "io\.Copy|ServeContent|Write\(" || true
     ```
3. **Chữ "Cascable" không xuất hiện ngoài native module iOS.**
   - Chạy `bash .claude/skills/camera-code-check/scripts/check.sh --no-commits`.
     Script bỏ comment/heredoc/tài liệu (repo cố ý nhắc trong chú thích và ADR)
     nhưng bắt chuỗi/identifier thật trong code.
   - Thấy "Cascable" ở tầng JS/Go không phải comment → phát hiện rò rỉ trừu tượng;
     sửa bằng cách dùng capability/interface, hoặc đưa code vào
     `mobile/ios/CaptureSource/`.

### Khớp ADR (0001–0003)

Diff chạm capture, auth, lưu trữ, billing, share/album, export → đọc ADR tương ứng
và kiểm các ràng buộc cứng:

- ADR 0001: không thiết bị trung gian/hot-folder; iOS tether phase 1; kiến trúc
  "để ảnh trên thẻ" (duyệt thẻ → chỉ preview → RAW chỉ khi chọn → chỉ upload thứ
  cần); `previewWithoutFullDownload` là capability, không giả định; không decode
  RAW để hiển thị preview (chỉ đọc JPEG nhúng — `internal/imaging/rawpreview`).
- ADR 0002: Google Drive scope **`drive.file`** (mở rộng scope → CASA, phải có
  quyết định mới); có đăng nhập Google thì **bắt buộc** Sign in with Apple
  (guideline 4.8); bán dung lượng `managed` ngoài storefront Hoa Kỳ cần IAP;
  ID token xác minh server + **nonce**; token phiên dạng mờ (thu hồi được), không
  JWT; ghép tài khoản chỉ khi **cả hai** email đã xác minh; refresh token/TOTP
  secret mã hoá AES-GCM gắn `userID` + ngữ cảnh; `google_drive`/`icloud` server
  không có bytes thì không render RAW server; xem Drive của khách là ngoại lệ duy
  nhất file qua API.
- ADR 0003: nếu có thay đổi chiến lược capture (PTP/IP, USB, fallback), cập nhật
  ADR và ghi rõ đánh đổi; không chép code LGPL từ libgphoto2.
- Nếu diff **thay đổi quyết định kiến trúc**, phải có ADR mới/sửa ADR (kèm trạng
  thái, ngày, liên kết) và docs liên quan — không chỉ đổi code.

### Đồng bộ và revision (bất biến dễ vỡ âm thầm)

Kiểm `backend/internal/store/storetest/` và `store/pg` khi diff chạm đồng bộ:

- **Mỗi bản ghi thay đổi có revision riêng, tăng nghiêm ngặt.** Không dùng chung
  revision cho cả lô/trang; `Changes` trả `revision > since` tăng dần, phân trang
  không mất bản ghi. Subtest khoá trong `storetest.Run`: `DeltaSyncLosesNothing`,
  `ChangesIsIncremental`, `EditsAndImagesShareRevisionSpace`.
- **`BatchUpsertImages` idempotent theo `clientId`** (trong session): retry mù
  không tạo ảnh mới, không bump revision khi no-op, id ổn định; cập nhật thật
  bump revision; `DuplicateClientIDInOneBatch`, `EmptyClientIDRejected`; ảnh mới
  nhận màu buổi chụp lúc tạo, gửi lại ảnh cũ không đổi màu (`SessionLook`).
- **`PutEdit`**: mỗi lần ghi thành công cấp revision mới; trạng thái giống hệt
  bản đang có vẫn tăng revision nhưng **không** thêm bản lịch sử trùng
  (`EditHistorySkipsIdenticalState`); lịch sử mới nhất trước, giữ 50 bản
  (`EditHistoryPruneLimit`); restore đi qua `PutEdit` nên có revision mới và
  bản thân nó cũng là một mục lịch sử (`EditHistoryRestoreIsNewPut`); xoá
  ảnh/buổi chụp cascade lịch sử.
- **Revision khi đổi trạng thái khác**: `ConfirmAsset` bump revision
  (`ConfirmAssetBumpsRevision`); `SoftDeleteImage` bump revision một lần, xoá
  lần hai no-op; sửa metadata ảnh bump revision.
- **SSE chỉ mang lời nhắc, không mang dữ liệu.** Sự kiện revision/feedback/job
  chỉ là tín hiệu; quyền kiểm ở endpoint dữ liệu; luồng chỉ chủ buổi chụp mở
  được; token thu hồi bị 401. Đừng thêm dữ liệu ảnh/feedback vào payload NOTIFY.
- Quét vùng dính líu:
  ```bash
  git diff "$BASE...HEAD" -- backend/internal/store backend/internal/events backend/internal/api/events.go backend/internal/api/api.go
  git grep -n "Revision\|revision" -- backend/internal/store/pg | head -40
  ```

### Ổn định mã lỗi (`ErrorResponse.code`)

- Chuỗi trong `protocol.ErrCode*` (`backend/internal/protocol/sync.go`) là hợp
  đồng với client (`mobile/src/api/client.ts`, `state/messages.ts`). **Không đổi
  giá trị đã có**; cần mã mới thì thêm hằng mới + xử lý ở client + test.
- Giữ ánh xạ HTTP status ↔ code (`failStore`, `TestValidation`); lỗi không nhận
  diện được trả 500 `internal` với thông báo chung, không lộ SQL/chi tiết
  (`TestInternalErrorsDoNotLeak`).
- Feature chưa cấu hình trả 501 `not_configured` (client ẩn nút); giới hạn tần
  suất trả 429 `rate_limited`/`busy` kèm `Retry-After`; quota 507
  `quota_exceeded`; xung đột 409 `conflict`.
- Kiểm diff:
  ```bash
  git diff -U0 "$BASE...HEAD" -- backend/internal/protocol | grep -E '^[+-].*(ErrCode|code|Code)' || true
  git grep -nE "ErrCode[A-Za-z]+" -- backend/internal/api | sort -u
  ```

### Ownership: 404, không 403

- Tài nguyên riêng tư của người khác phải trả **404 `not_found`**, giống hệt id
  không tồn tại; 403 xác nhận "id này có thật". Dùng `ownsSession`/`ownsImage`
  (`backend/internal/api/api.go`) hoặc helper tương đương; không tự viết nhánh
  403 cho session/image/preset/share của người khác. Test: `TestCannotAccessOtherUsersData`,
  `TestNonexistentAndForeignLookAlike`, `edit_history_http_test` so thân phản hồi
  foreign vs missing.
- Ngoại lệ có chủ ý nằm ở `backend/internal/gallery/http.go` (403 `forbidden` cho
  yêu cầu sai origin CSRF và khi link tắt download). Đừng nhầm với ownership.
- Quét:
  ```bash
  git grep -nE "StatusForbidden|\b403\b|ErrCodeForbidden" -- backend/internal/api backend/internal/gallery
  git grep -n "ownsSession\|ownsImage\|requireOwner" -- backend/internal/api
  ```

### Không có secret / RAW / binary SDK

- `check.sh` mục 3 kiểm tracked/staged: RAW, `.env` (trừ `.env.example`), `.pem`,
  `.p12`, `.mobileprovision`, model weights, `CascableCore*`, `*.cascable-license`.
- Nhìn thêm diff vì `check.sh` chỉ nhìn tên file: hardcode secret/key/token trong
  code/config/CI, thêm dependency chưa cần, đổi `MINIO_SECRET_KEY`/khoá test thành
  giá trị thật. `.gitignore` chặn được `git add` thường nhưng không chặn
  `git add -f`.

### Mutation, giao dịch, atomicity

- `ConfirmAsset`: cập nhật asset **và** dung lượng trong **cùng một giao dịch**;
  delta = mới − cũ (retry cộng 0, thay tier không cộng dồn); vượt hạn mức trả
  `storage.ErrQuotaExceeded` và giữ asset cũ, trừ khi ghi đè cùng khoá; khoá theo
  thứ tự cố định để tránh deadlock; ảnh đã xoá trả `ErrNotFound`. Xem đầu file
  `backend/internal/store/pg/assets.go` và các subtest `QuotaHoldsUnderConcurrency`,
  `QuotaRejectionKeepsOldAsset`, `UsageFollowsTierReplacement`.
- `SoftDeleteImage`: giữ bia mộ, trả dung lượng ngay, lên lịch `storage_gc`, file
  Drive người dùng không đụng; `DeleteSession` xoá hẳn + cascade + trả dung lượng.
- Mọi thao tác ghi nhiều bảng/dòng ở `store/pg` phải nằm trong một `pgx.Tx`; lỗi
  giữa chừng phải rollback toàn bộ (không để usage lệch). Bản `store/memory` phải
  phản chiếu cùng hành vi và qua `storetest`.
- Sửa bất biến trong `store.Store` interface → cập nhật comment hợp đồng và test
  conformance, không chỉ sửa một implementation.

### Migration additive và có test

- Không sửa/xoá migration đã áp dụng; thêm file mới. `check.sh` kiểm tên
  `NNNN_slug.sql`, không trùng số (trừ cặp 0003 lịch sử), số mới nối tiếp max+1
  (hiện max 0016; `0011` trống là lịch sử), không `M`/`D`/`R`.
- Migration tự chạy trong `migrate_test.go` và mọi test pg (schema riêng); thêm
  bảng/cột dùng ở tầng trên thì cập nhật `TestMigrationsApply` (`wantTables`).
- Migration biến đổi dữ liệu cũ phải có test hồi quy kiểu
  `TestMigration0004RebuildsUsage` (`backend/internal/store/pg/assets_test.go`).
- Thêm khái niệm vào store: cập nhật cả `store/pg`, `store/memory` và `storetest`
  (parity); chạy `cd backend && go test -count=1 -race ./internal/migrate ./internal/store/...`.
- Migration chạy trong giao dịch (xem `internal/migrate/migrate.go`); tránh DDL
  khoá bảng lâu, thêm cột có default an toàn; không xoá dữ liệu âm thầm.

### Docs/ADR cập nhật khi quyết định đổi

- API/endpoint/field mới → `README.md` (bảng endpoint) hoặc docs tương ứng; hành
  vi người dùng thấy → README/docs.
- Công thức màu → `docs/adjustments.md`; hald/constant → `docs/hald-lut-format.md`;
  crop/hình học → `docs/crop.md`; sidecar XMP → `docs/xmp-sidecar.md`; quy ước
  nhánh/commit → `CONTRIBUTING.md` (hạn chế sửa trong nhánh feature, xem
  `camera-parallel-features`).
- Quyết định kiến trúc thay đổi → ADR (mới hoặc sửa ADR cũ kèm ghi chú "đã sửa
  đổi bởi"). Luật/không-làm gì đó thay đổi thì ghi rõ lý do bị loại.

### Test đúng tầng, có test mới, không có `--- SKIP`

- Hành vi store mới → test trong `storetest` (cả memory + pg).
- HTTP handler/validation/ownership/mã lỗi → `backend/internal/api/*_test.go`.
- TS logic/capture adapter → `preview/*-test.ts` (đăng ký vào `scripts.test`).
- Công thức màu/crop dùng chung → cập nhật golden Go + chạy `preview` harness
  (adjust/crop/export-meta) cùng commit.
- Hợp đồng Go↔TS (JSON/mã lỗi/con trỏ sync) → thêm vào `preview/itest.ts`.
- Migration/BE thật → test pg/MinIO thật; không mock dây client↔server.
- Kiểm tra test mới có chạy thật trong CI: `go test -v` không có `--- SKIP`,
  `ITEST_STRICT=1` không có `SKIP`, test mới đã nằm trong `scripts.test` hoặc
  `*_test.go` (Go tự chạy). Diff thiếu test cho hành vi mới là finding (nêu rõ
  tầng nào thiếu).

## Định dạng báo cáo

Sắp finding theo mức độ, mỗi finding ghi `file:line`, **cái gì**, **vì sao**, **kịch
bản hỏng cụ thể**, **cần kiểm tra/sửa gì**:

```text
[Chặn merge] backend/internal/store/pg/assets.go:212 — Xoá ảnh không giải phóng usage
  Vì sao: SoftDeleteImage xoá image_assets nhưng quên addUsage(-size) trong cùng tx; luật "xoá ảnh trả dung lượng ngay".
  Kịch bản: user dùng 100MB, xoá ảnh 60MB, gọi GET /v1/me (hoặc confirm ảnh mới 80MB) → bị từ chối quota_exceeded dù chỉ còn 40MB thật.
  Cần kiểm: thêm addUsage âm trong tx, subtest DeleteFreesUsage phải chạy pg lẫn memory; chạy go test -count=1 -race ./internal/store/...

[Cao] mobile/src/state/tetherController.ts:420 — Branch theo manufacturer
  Vì sao: vi phạm luật 1 (ADR 0001); Android/libgphoto2 sau này cùng body khác capabilities.
  Kịch bản: body Nikon Z8 qua libgphoto2 không có liveView nhưng code vẫn bật nút vì manufacturer === 'Nikon' → gọi unsupportedOperation.
  Cần kiểm: dùng can(camera, 'liveView'); thêm ca vào capture-test/tether-test.

[Trung bình] backend/internal/api/new.go:88 — Trả 403 cho preset người khác
  ...
  Cần kiểm: dùng ErrCodeNotFound/404, thêm case vào TestCannotAccessOtherUsersData.

[Thấp / Gợi ý] ...
```

- Dùng mức: **Chặn merge**, **Cao**, **Trung bình**, **Thấp**, **Gợi ý** (đặt tối
  đa 1 mức rõ). Chỉ nêu nit khi liên quan quy ước repo hoặc dễ sửa; bỏ nit vặt.
- Cuối báo cáo thêm:
  - **Đã chạy**: lệnh + kết quả tóm tắt (check.sh, go test, SKIP=0, tsc, preview
    test, itest nếu có), base/head SHA.
  - **Không tìm thấy vấn đề nào** nếu findings rỗng — nói rõ phạm vi đã đọc và
    kiểm tra, để người đọc biết sự "sạch" có căn cứ.
  - **Câu hỏi mở / giả định** nếu quyết định sản phẩm chưa rõ (đừng tự bịa).

## Yêu cầu fix và rerun review

Khi chuyển finding cho người/agent sửa, gửi đủ ngữ cảnh để họ không đoán:

```text
Review fixes cho <branch> (base <base-sha>, head <head-sha>):

1. [Chặn merge] backend/internal/store/pg/assets.go:212 — <mô tả + hướng sửa>,
   test tại backend/internal/store/storetest/assets.go (chạy cả memory + pg).
2. [Cao] mobile/src/state/tetherController.ts:420 — <mô tả + hướng sửa>,
   thêm ca vào preview/tether-test.ts.

Ràng buộc:
- Chỉ sửa trong worktree <đường dẫn tuyệt đối> (nhánh <branch>); không sửa cây chính/other worktrees.
- Không push, không merge, không đổi nhánh.
- Chạy: bash .claude/skills/camera-code-check/scripts/check.sh --full;
  cd backend && test -z "$(gofmt -l .)" && go vet ./... && go test -count=1 -race -v ./... (không có --- SKIP);
  cd mobile && npx tsc --noEmit; cd preview && npm test && npm run typecheck.
- Commit Conventional Commits tiếng Việt, body giải thích vì sao (không dấu chấm cuối subject).
- Báo lại: finding nào đã xử lý, commit hash, lệnh + kết quả test.
```

Sau khi nhận fix:

1. Lấy diff mới (`git fetch`/`git diff`) và xác nhận chỉ chạm phạm vi cần sửa;
   không có file lạ, secret, hay thay đổi ngoài finding.
2. Chạy lại `check.sh --full` và test liên quan (với fix hành vi: chạy full matrix
   + itest nếu chạm API). Kiểm `--- SKIP` và `ITEST_STRICT=1`.
3. Đối chiếu từng finding: **đã xử lý** (dẫn file:line mới + test chứng minh) hay
   **còn lại**; nêu finding mới phát sinh nếu có.
4. Kết luận rõ: "Đã xử lý N/N finding; không còn vấn đề chặn merge" hoặc liệt kê
   phần còn lại. Nếu sửa bằng follow-up commit, không cần rewrite lịch sử; nếu
   fix làm lệch head cũ, ghi head mới.
