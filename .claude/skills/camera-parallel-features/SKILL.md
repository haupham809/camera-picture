---
name: camera-parallel-features
description: Chạy nhiều tính năng song song cho dự án camera bằng nhiều git worktree + nhiều subagent rồi test và merge --no-ff tuần tự vào develop — đồng bộ baseline develop, tạo worktree/nhánh mỗi feature, symlink node_modules, cấp cổng API/preview và MINIO_BUCKET riêng, dùng chung Postgres (schema mỗi test) và MinIO (bucket mỗi test), giao việc cho general-purpose subagent với ràng buộc chặt, tránh conflict file dùng chung và số migration, kiểm tra từng nhánh, xử lý conflict rồi chạy lại test trên cây đã merge, dọn worktree, báo cáo. Dùng khi người dùng nói "chạy nhiều tính năng song song", "parallel features", "nhiều worktree", "nhiều subagent", "song song hóa", "orchestrate", "lead nhiều agent", "merge --no-ff nhiều nhánh", "tách feature song song", "worktree song song", "dispatch subagent".
---

# Orchestration: nhiều tính năng song song bằng worktree + subagent

Mô hình: **lead** (một agent/người) làm baseline, chia phạm vi, giao cho mỗi
tính năng một worktree + một nhánh + một subagent riêng. Các subagent chạy độc
lập, tự test, commit; lead kiểm tra lại, merge **tuần tự** bằng `--no-ff` vào
`develop`, chạy lại test trên cây đã merge, dọn dẹp và báo cáo.

Dùng khi các tính năng tương đối độc lập. Nếu hai tính năng sửa cùng một file
lớn/API lõi, hãy làm tuần tự hoặc gộp thành một worktree để giảm conflict.

Quy ước nhánh/commit/worktree chi tiết: `camera-git-flow`. Test: `camera-testing`.
Review: `camera-code-review`. Kiểm tra nhanh: `camera-code-check`.

## Giai đoạn 0 — Chuẩn bị kế hoạch (lead tự làm)

1. Chốt danh sách feature, thứ tự phụ thuộc (feature nào cần merge trước).
2. Xác định file dùng chung **không** giao cho nhánh nào:
   `README.md`, `CONTRIBUTING.md`, `.gitignore`, `preview/package.json`
   (`scripts.test`), `mobile/package.json`/lockfile, `docs/adr/*` hiện có,
   `backend/migrations/` số thứ tự. Lead ghép chúng **sau** khi merge.
3. Cấp tài nguyên khác nhau cho từng feature (bảng mẫu):

   | Feature | Nhánh / worktree | API port | Preview port | `MINIO_BUCKET` | Migration | Docs riêng |
   |---|---|---|---|---|---|---|
   | alpha | `feature/alpha` · `../camera-worktrees/alpha` | `8431` | `5201` | `camera-alpha` | `0017_alpha_*.sql` | `docs/alpha.md` |
   | beta | `feature/beta` · `../camera-worktrees/beta` | `8432` | `5202` | `camera-beta` | `0018_beta_*.sql` | `docs/beta.md` |

   - Số migration tiếp theo tính từ số lớn nhất trên `develop` (hiện là `0016`;
     `0011` trống và cặp `0003` là lịch sử). Cấp trước để hai nhánh không cùng
     chọn `0017`.
   - Cổng API mặc định app dùng `8420`; trong song song mỗi nhánh dùng cổng riêng
     (vd. `8431`, `8432`...) và truyền `API_BASE`/`VITE_API_BASE` tương ứng.
     Preview dev mặc định cố định `5199` trong `preview/vite.config.ts`; chạy
     `npm run dev -- --port 5201`.
   - `MINIO_BUCKET` riêng vì các server dùng chung một MinIO; server tự
     `EnsureBucket` lúc khởi động.
   - Docs riêng theo tên file để tránh conflict; không hai nhánh cùng sửa
     `docs/crop.md` chẳng hạn.

## Giai đoạn 1 — Đồng bộ baseline

```bash
MAIN=$(git worktree list --porcelain | awk 'NR==1{sub(/^worktree /,""); print}')
cd "$MAIN"
git status --short
git fetch origin
git switch develop
git merge --ff-only origin/develop

# Dịch vụ dùng chung: dựng MỘT LẦN từ cây chính (không down giữa chừng)
docker compose up -d --wait

# Baseline phải xanh trước khi tách nhánh:
bash .claude/skills/camera-code-check/scripts/check.sh --full
(cd backend && test -z "$(gofmt -l .)" && go vet ./... && go test -count=1 -race -v ./... > /tmp/baseline-backend.log 2>&1 || { cat /tmp/baseline-backend.log; exit 1; })
grep '^ok' /tmp/baseline-backend.log
grep -A1 -- '--- SKIP' /tmp/baseline-backend.log && { echo "Baseline có SKIP — sửa dịch vụ trước"; exit 1; }
(cd mobile && npx tsc --noEmit)
(cd preview && npm test && npm run typecheck)
```

- **Cây chính có thể đang bẩn** (`git status --short` hiện thay đổi người dùng
  hoặc `?? mobile/node_modules`...). Không `reset --hard`, không `switch`/merge
  đè lên thay đổi chưa commit. Nếu bẩn thật: dừng, báo lead/người dùng, hoặc tạo
  một worktree tích hợp sạch (`git worktree add ../camera-worktrees/integrate
  develop`) để làm việc — nhưng vẫn cần một nơi sạch để merge.
- `?? mobile/node_modules`/`?? preview/node_modules` xuất hiện khi worktree dùng
  symlink; ở cây chính thường là thư mục thật đã bị ignore. Đừng `git add -A`.
- Baseline phải **không có SKIP**. Nếu `docker compose` fail vì cổng bị chiếm,
  dùng `CAMERA_PG_PORT`/`CAMERA_MINIO_PORT` + đặt `TEST_DATABASE_URL`/
  `TEST_MINIO_ENDPOINT` (xem `camera-testing`), rồi ghi lại giá trị dùng chung
  cho các subagent.
- (Tuỳ chọn) chạy baseline `itest` với server cây chính để chắc chắn Postgres +
  MinIO + API hoạt động trước khi fan-out.

## Giai đoạn 2 — Tạo worktree + nhánh + symlink (tuần tự)

```bash
cd "$MAIN"
git worktree add -b feature/alpha ../camera-worktrees/alpha develop
git worktree add -b feature/beta  ../camera-worktrees/beta  develop

# Mỗi worktree dùng chung node_modules của cây chính (đường dẫn tuyệt đối):
for w in ../camera-worktrees/alpha ../camera-worktrees/beta; do
  ln -s "$MAIN/mobile/node_modules" "$w/mobile/node_modules"
  ln -s "$MAIN/preview/node_modules" "$w/preview/node_modules"
done

git worktree list
```

- Tạo worktree **lần lượt** (tranh khoá ref nếu bắn song song).
- Nếu `mobile/node_modules`/`preview/node_modules` ở cây chính chưa có, `npm ci`
  một lần ở cây chính trước, hoặc để subagent `npm ci` trong worktree.
- Symlink là untracked (`?? mobile/node_modules`) — nhắc subagent không stage.

## Giai đoạn 3 — Vì sao dùng chung Postgres/MinIO an toàn

- **Postgres**: test Go tạo schema riêng cho từng test (`store/pg`,
  `culling/pgrepo`, `migrate`, `gallery`, `export`: `CREATE SCHEMA t<unixnano>`
  hoặc `test_<unixnano>` + `search_path` + `migrate.Run` + `DROP SCHEMA ... CASCADE`).
  `events/pg_test.go` dùng session id duy nhất với LISTEN/NOTIFY. Nhiều `go test`
  chạy song song trên cùng Postgres không giẫm nhau.
- **Migration lúc server khởi động** dùng `pg_advisory_lock` nên nhiều API server
  khởi động cùng lúc vẫn an toàn (README).
- **MinIO**: test `miniostore` tạo bucket `test-<UnixNano>` + `EnsureBucket`; an
  toàn khi dùng chung MinIO. Các API server dùng `MINIO_BUCKET` riêng theo bảng
  phân vai ở trên.
- **itest**: tạo email ngẫu nhiên `it-<timestamp>-<rand>@example.test`, mỗi test
  một user/session; nhiều server khác cổng/bucket dùng chung DB vẫn an toàn.
- **Không** drop database, không xoá volume `pg-data`/`minio-data`, không chạy
  `docker compose down` khi còn feature đang test, không `docker compose up` trong
  từng worktree (compose đặt tên project theo thư mục → stack trùng và đụng cổng
  host). Chỉ lead chạy compose ở cây chính một lần.
- Với preview trên trình duyệt: mỗi nhánh chạy
  `VITE_API_BASE=http://127.0.0.1:8431 npm run dev -- --port 5201`; nhớ thêm
  origin preview vào `CORS_ORIGINS` của server nhánh đó (mặc định chỉ có
  `http://127.0.0.1:5199`). Test harness Node không cần trình duyệt nên không bị
  ảnh hưởng.

## Giai đoạn 4 — Giao việc cho subagent (một general-purpose mỗi worktree)

Có thể dispatch nhiều subagent trong cùng một lượt (chạy song song). Mỗi prompt
phải tự chứa đủ ngữ cảnh, đường dẫn tuyệt đối, và ràng buộc rõ:

```text
Bạn làm MỘT feature trong worktree riêng. Đọc CONTRIBUTING.md, README.md và các ADR
liên quan trong worktree trước khi code.

WORKTREE (tuyệt đối): <MAIN>/../camera-worktrees/<slug>
NHÁNH: feature/<slug> (đã checkout, base develop <sha>)
KHÔNG được sửa: <MAIN> (cây chính) hay bất kỳ worktree khác.

FEATURE: <mô tả người dùng yêu cầu, hành vi mong muốn, tiêu chí nghiệm thu>
PHẠM VI dự kiến: <thư mục/file chính; đừng chạm ra ngoài nếu không cần>
MIGRATION được cấp: <0017_<slug>_*.sql> (nếu cần; không dùng số khác, không sửa migration cũ)
DOCS được phép sửa: <docs/<slug>.md> (và docs chuyên đề không có nhánh khác chạm)
KHÔNG sửa file dùng chung: README.md, CONTRIBUTING.md, .gitignore,
  preview/package.json (kể cả scripts.test), mobile/package.json, package-lock.json,
  docs/adr/* hiện có. Nếu bắt buộc cần, báo lead sau khi xong; lead sẽ ghép.
  Nếu thêm file test mới ở preview/, ghi rõ đường dẫn để lead thêm vào scripts.test.

TÀI NGUYÊN dùng chung (đã dựng sẵn, KHÔNG chạy docker compose up/down):
  Postgres: postgres://camera:camera@127.0.0.1:<pg-port>/camera?sslmode=disable
  MinIO: 127.0.0.1:<minio-port> (devkey / devsecret123)
  Cổng API nhánh này: 127.0.0.1:<api-port>  → API_ADDR=127.0.0.1:<api-port>, API_BASE=http://127.0.0.1:<api-port>
  Preview port: <preview-port> → npm run dev -- --port <preview-port>
  MINIO_BUCKET=camera-<slug>
  PUBLIC_BASE_URL=http://127.0.0.1:<api-port>; STORAGE_SECRET_KEY='YWFhYWFh...'

RÀNG BUỘC BẮT BUỘC:
- Mọi lệnh Bash: `cd <worktree-tuyệt-đối> && ...`. Không dùng đường dẫn tương đối từ nơi khác.
- Không push, không merge, không đổi nhánh, không amend/rebase commit của nhánh khác.
- Không commit node_modules symlink, .env, RAW, secret, binary SDK (check.sh kiểm).
- Tuân ba luật ADR 0001: rẽ nhánh theo capabilities; pixel không qua cầu JS;
  "Cascable" chỉ trong mobile/ios/CaptureSource. Giữ ErrorResponse codes,
  ownership trả 404 không 403, bất biến revision/idempotent, giao dịch atomic,
  migration additive, docs cập nhật khi hành vi/quyết định đổi.
- Viết test đúng tầng: storetest (memory + pg) cho store, api handler test cho HTTP,
  preview/*-test.ts cho TS, itest.ts khi đổi hợp đồng Go↔TS, golden Go+TS cùng commit.
- Commit Conventional Commits tiếng Việt: subject viết thường, không dấu chấm cuối,
  body giải thích VÌ SAO; kết thúc bằng dòng trống +
  Co-Authored-By: Claude Code <noreply@anthropic.com>.
- Trước khi báo xong, chạy trong worktree:
  1) bash .claude/skills/camera-code-check/scripts/check.sh --full
  2) cd backend && test -z "$(gofmt -l .)" && go vet ./... &&
     go test -count=1 -race -v ./... > /tmp/<slug>-test.log 2>&1 || { cat ...; exit 1; }
     (grep '^ok'; grep -A1 -- '--- SKIP' → KHÔNG được có SKIP)
  3) cd mobile && npx tsc --noEmit
  4) cd preview && npm test && npm run typecheck
  5) nếu đổi API: build backend/cmd/api, chạy server với API_ADDR/MINIO_BUCKET/cổng
     được cấp, chạy `API_BASE=http://127.0.0.1:<api-port> ITEST_STRICT=1 npm run itest`
     (nhớ kill server sau khi xong), rồi đọc /tmp/<slug>-api.log nếu fail.
- Không sửa test/check để né lỗi; không bỏ qua SKIP.

BÁO CÁO LẠI (ngắn gọn): tóm tắt thay đổi, danh sách file, commit hash, lệnh test +
kết quả (kể cả đếm SKIP), file dùng chung cần lead ghép (vd. đường dẫn test mới cần
thêm vào preview/package.json), giả định/rủi ro còn lại.
```

- Giao **một feature mỗi subagent**; không để hai subagent cùng worktree.
- Nếu subagent báo xong nhưng thiếu test/commit, gửi tiếp qua SendMessage cùng
  worktree thay vì tự sửa lén hay tạo agent mới (giữ context).
- Lead không sửa song song vào cùng worktree trong lúc subagent chạy.

## Giai đoạn 5 — Kiểm tra từng nhánh (verification loop)

Trước khi merge bất kỳ nhánh nào, lead kiểm:

```bash
cd "$MAIN"
for slug in alpha beta; do
  dir="../camera-worktrees/$slug"
  echo "=== feature/$slug ==="
  git -C "$dir" status --short
  git -C "$dir" log --oneline "develop..feature/$slug"
  git -C "$dir" diff --stat "develop...feature/$slug"
  bash "$dir/.claude/skills/camera-code-check/scripts/check.sh" --full
done
```

- `git status --short` chỉ được có `?? mobile/node_modules` / `?? preview/node_modules`
  (symlink) và không có thay đổi chưa commit khác.
- Xem diff thật (`git -C "$dir" diff "develop...feature/$slug"`) theo checklist
  `camera-code-review`; đặc biệt: không chạm file dùng chung, migration đúng số
  đã cấp, không secret/RAW/SDK, test có ở đúng tầng, docs riêng.
- Tin báo cáo test của subagent nhưng **kiểm dấu vết** (log/commit); khi nghi ngờ
  hoặc trước merge cuối, chạy lại test trong worktree với đúng biến tài nguyên:
  ```bash
  (cd "$dir/backend" && TEST_DATABASE_URL=... TEST_MINIO_ENDPOINT=... \
     go test -count=1 -race -v ./... )
  ```
- Phát hiện vấn đề: gửi finding cụ thể (file:line, kịch bản, hướng sửa) cho
  subagent/write lại trong worktree; chỉ đánh dấu "sẵn sàng merge" khi
  check.sh + test xanh và không SKIP.

## Giai đoạn 6 — Merge tuần tự `--no-ff` theo thứ tự phụ thuộc

Nếu hai nhánh chạm nhau hoặc khác nhau về nền, **merge lần lượt** để cây develop
luôn xanh và conflict lộ ra từng cái:

```bash
cd "$MAIN"
git status --short                 # phải sạch (đừng merge đè lên việc chưa commit)
git switch develop
git fetch origin
git merge --ff-only origin/develop

# Nhánh phụ thuộc/độc lập: chọn thứ tự (nền trước)
git merge --no-ff feature/alpha -m "Merge branch 'feature/alpha'"
# kiểm tra ngay trên cây đã merge:
bash .claude/skills/camera-code-check/scripts/check.sh --full
(cd backend && go test -count=1 -race ./...)
(cd preview && npm test && npm run typecheck)   # nếu chạm preview/mobile

# rồi nhánh tiếp theo
git merge --no-ff feature/beta -m "Merge branch 'feature/beta'"
```

- Luôn `--no-ff` (không fast-forward, không squash/rebase) — xem `camera-git-flow`
  về lý do và `revert -m 1`.
- **Khi conflict**: giải quyết **trong cây đã merge** (đang ở trạng thái
  `MERGING`), không `--ours`/`--theirs` mù. Sau khi sửa, `git add` file đã giải
  quyết, **chạy lại test** trên cây đã merge (bắt buộc: backend test + preview test
  nếu có chạm), rồi `git commit` hoàn tất merge. Không merge nhánh kế tiếp cho tới
  khi cây xanh.
- Conflict thường gặp và cách xử lý:
  - **Số migration trùng** (cả hai cùng `0017`): đổi tên file migration của nhánh
    sau thành số lớn hơn liền kề (vd. `0018_*`), giữ nguyên nội dung; chạy
    `go test ./internal/migrate ./internal/store/pg -count=1 -race`. Không gộp
    hai migration làm một.
  - **`preview/package.json` `scripts.test`**: ghép **cả hai** file test vào chuỗi
    (`tsx ... && tsx ...`), không bỏ file nào; chạy `cd preview && npm test`.
  - **docs** cùng file: giữ cả hai phần thông tin, sửa mâu thuẫn nhỏ; tốt nhất
    thiết kế từ đầu mỗi nhánh một file docs.
  - **`backend/migrations/embed.go`** thường không conflict (glob `*.sql`).
  - Conflict code thật: đọc comment/ADR của cả hai bên; nếu hai bên mâu thuẫn
    luật (vd. một bên branch theo hãng), sửa theo luật và ghi lại trong merge
    commit body/PR.
- Nếu một nhánh phụ thuộc vào thay đổi của nhánh trước (vd. API mới), sau khi
  merge nhánh trước nên cập nhật nhánh sau bằng `git merge --no-ff develop` trong
  worktree nhánh sau rồi chạy lại test trước khi merge tiếp.

## Giai đoạn 7 — Kiểm tra cuối trên develop đã merge

```bash
cd "$MAIN"
docker compose up -d --wait
bash .claude/skills/camera-code-check/scripts/check.sh --full

(cd backend && test -z "$(gofmt -l .)" && go vet ./... && \
  go test -count=1 -race -v ./... > /tmp/final-backend.log 2>&1 || { cat /tmp/final-backend.log; exit 1; })
grep '^ok' /tmp/final-backend.log
if grep -A1 -- '--- SKIP' /tmp/final-backend.log; then echo "Có SKIP — không đạt"; exit 1; fi

(cd mobile && npx tsc --noEmit)
(cd preview && npm test && npm run typecheck && npm run build)
rm -rf preview/dist          # preview/dist không bị .gitignore

# (Tuỳ chọn nhưng nên) itest trên server thật từ develop:
# build /tmp/camera-api, chạy với API_ADDR=127.0.0.1:8420, DATABASE_URL, MINIO_*,
# MINIO_BUCKET=camera, PUBLIC_BASE_URL, STORAGE_SECRET_KEY; rồi:
#   cd preview && API_BASE=http://127.0.0.1:8420 ITEST_STRICT=1 npm run itest
# đọc đếm đạt/hỏng/bỏ qua; kill server.
```

- Kiểm `git status --short` sạch sau khi dọn `preview/dist`; xem
  `git log --graph --oneline -10` thấy từng merge commit bao nhánh.
- Cập nhật các file dùng chung mà lead giữ lại (README, `preview/package.json`
  test mới, docs index...) thành một commit riêng trên develop,
  `chore(docs): ...` / `test(preview): ...`, rồi chạy lại check/test liên quan.
- Chỉ `git push origin develop` khi người dùng/lead yêu cầu.

## Giai đoạn 8 — Dọn worktree và nhánh

```bash
cd "$MAIN"
for slug in alpha beta; do
  dir="../camera-worktrees/$slug"
  rm -f "$dir/mobile/node_modules" "$dir/preview/node_modules"
  git -C "$dir" status --short          # phải rỗng
  git worktree remove "$dir"
  git branch -d "feature/$slug"         # phải remove worktree trước
done
git worktree prune
git worktree list
```

- `git worktree remove` từ chối thư mục còn file thay đổi/untracked (kể cả symlink
  node_modules); xoá symlink trước. Chỉ dùng `--force` sau khi đã xác nhận không
  mất việc chưa commit.
- `git branch -d` sẽ fail nếu nhánh chưa merge hoặc còn checkout ở worktree khác.
- Nếu có worktree bị xoá tay ngoài git, `git worktree prune` dọn metadata.

## Báo cáo cuối (lead gửi lại)

- Danh sách feature, nhánh, commit hash, thứ tự merge (kèm merge commit hash).
- Tài nguyên đã cấp (cổng/bucket/số migration) và file dùng chung lead đã ghép.
- Kết quả test cuối: check.sh, backend (đếm SKIP = 0), mobile tsc, preview
  test/typecheck/build, itest (đạt/hỏng/bỏ qua, `ITEST_STRICT=1`).
- Conflict đã xử lý (file + cách giải quyết) và lý do nếu đổi số migration.
- Worktree đã dọn; trạng thái `git status --short`; việc còn lại/rủi ro.
- Không giấu test đỏ/SKIP; nếu chưa chạy bước nào (vd. itest), nói rõ lý do.

## Known traps (tổng hợp nhanh)

1. **Cổng dịch vụ**: 5433/9100/9101 (compose), 8420 (app/itest), 5199 (preview
   dev) dễ bị chiếm. Dùng `CAMERA_PG_PORT`/`CAMERA_MINIO_PORT`/`CAMERA_MINIO_CONSOLE_PORT`
   + `TEST_DATABASE_URL`/`TEST_MINIO_ENDPOINT`; API mỗi nhánh một cổng
   (`API_ADDR`/`API_BASE`); preview `--port`; chỉ `docker compose up` một lần ở
   cây chính, không `down` giữa chừng.
2. **`--- SKIP` trong test**: `go test` vẫn `ok` khi thiếu Postgres/MinIO hoặc
   thiếu `TEST_DATABASE_URL` (culling/pgrepo) hay `SKIP_MINIO_TESTS` được set;
   `itest` in `SKIP` khi thiếu managed storage/`PUBLIC_BASE_URL` nếu không có
   `ITEST_STRICT=1`. Luôn grep SKIP và đặt `ITEST_STRICT=1`.
3. **Force-add secret/RAW**: `.gitignore` không chặn `git add -f`; `check.sh` mục
   3 kiểm index. `git add -A` trong worktree cũng stage symlink `node_modules`
   (pattern `node_modules/` không khớp symlink) — stage đường dẫn cụ thể.
4. **Xung đột số migration**: hai nhánh cùng chọn `0017`; hiện max `0016` (có
   `0011` trống và cặp `0003` lịch sử). Lead cấp số trước, subagent không đổi số;
   khi conflict thì đánh lại số file mới thành max+1 và chạy lại test pg/migrate.
5. **`preview/package.json` `scripts.test` conflict**: chuỗi nối một dòng; nhiều
   nhánh cùng thêm file test sẽ conflict. Lead giữ file này, ghép danh sách sau
   merge, rồi chạy `npm test` (CI chạy đúng chuỗi đó).
6. **`preview/dist/`**: `npm run build` sinh thư mục này nhưng `.gitignore` không
   chặn; đừng commit, dọn trước khi báo xong.
7. **Worktree/branch**: tạo worktree tuần tự; branch đang checkout ở worktree
   không xoá được (`branch -d` fail) — remove worktree trước; `worktree remove`
   từ chối khi còn symlink/untracked — xoá symlink trước; không dùng chung branch
   giữa hai worktree.
8. **Dùng chung DB/MinIO**: test Go dùng schema riêng, MinIO test bucket riêng,
   itest email riêng → song song an toàn; nhưng đừng drop DB/volume/`compose down`
   hay dùng chung `MINIO_BUCKET` giữa các API server.
9. **Cache Go**: luôn `-count=1` (test đọc file ngoài module như
   `mobile/src/color/gradeShader.ts`).
10. **Cây chính bẩn**: không `reset --hard`, không merge/switch đè; kiểm
    `git status --short` trước khi dùng cây chính làm nơi tích hợp.
11. **Thứ tự phụ thuộc**: merge xong nhánh nền phải chạy lại test nhánh sau
    (hoặc merge develop vào nhánh sau) trước khi merge tiếp; xanh trước merge
    không đảm bảo xanh sau merge.
12. **Subagent viết ngoài phạm vi**: prompt phải nhắc file dùng chung + đường
    dẫn tuyệt đối; lead luôn đọc diff và chạy check.sh trước khi merge.
