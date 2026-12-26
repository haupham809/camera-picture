---
name: camera-code-check
description: Kiểm tra nhanh quy ước code của dự án camera trước khi commit hoặc mở pull request — gofmt, luật "Cascable" không rò rỉ ngoài mobile/ios/CaptureSource, file RAW/secret/model/SDK không được commit, hằng số HALD Go↔TS khớp nhau, tiêu đề Conventional Commit, tên migration NNNN_sql. Dùng khi người dùng nói "kiểm tra code", "check quy ước", "chạy check", "trước khi commit", "pre-commit", "lint repo", "kiểm tra nhanh", "convention check", "review nhanh" hoặc trước khi tạo PR.
---

# Kiểm tra quy ước code trước khi commit/PR

Script duy nhất nằm ở `.claude/skills/camera-code-check/scripts/check.sh`. Chạy từ
gốc repo hoặc từ bất kỳ worktree/thư mục con nào — script tự tìm gốc git worktree
chứa nó:

```bash
bash .claude/skills/camera-code-check/scripts/check.sh
```

- Mặc định: nhanh (~vài giây), không cần Postgres/MinIO/Node modules.
- `--full`: chạy thêm `go vet ./...` (backend), `npx tsc --noEmit` (mobile),
  `npm run typecheck` (preview). Cần `mobile/node_modules` và `preview/node_modules`;
  thiếu thì script **bỏ qua** kèm cảnh báo (không báo lỗi).
- `--no-commits`: bỏ qua kiểm tra tiêu đề commit (khi đang ở nhánh có commit cũ
  chưa chuẩn, hoặc kiểm tra nhanh chỉ trên thay đổi chưa commit).
- `-h` / `--help`: in hướng dẫn.

Mã thoát: `0` = đạt, `1` = có vi phạm, `2` = tham số sai / không tìm thấy repo.

## Sáu kiểm tra

### 1. Định dạng code

- Luôn chạy `cd backend && gofmt -l .`; file nào chưa format sẽ in ra và fail.
  Sửa: `cd backend && gofmt -w .`.
- Với `--full`: `go vet ./...` (backend), `npx tsc --noEmit` (mobile),
  `npm run typecheck` (preview). Đây đúng là các bước CI chạy cho phần tĩnh.

### 2. Luật "Cascable" ngoài `mobile/ios/CaptureSource/`

Quét file mã nguồn trong `backend/**`, `mobile/src/**`, `preview/src/**`,
`mobile/ios/**` (trừ `mobile/ios/CaptureSource/`), gồm cả file đã track lẫn file
mới chưa bị `.gitignore` chặn (để bắt được ngay trước khi `git add`). Bỏ qua
`node_modules`, `Pods`, `build`, `DerivedData`, `dist`.

Script có bộ tách chuỗi/comment nhỏ trong `awk`:

- **Bỏ qua comment** (`//`, `/* */`, `--` cho SQL, `#` cho shell/Ruby/podspec) và
  **heredoc** của shell. Repo cố ý giải thích luật này trong comment của
  `mobile/src/capture/types.ts`, `backend/...`, ADR, tài liệu và lời nhắn cuối của
  `mobile/ios/bootstrap.sh`; những chỗ đó không phải rò rỉ trừu tượng.
- **Vẫn bắt chuỗi** trong code: `const x = "CascableCore"` hay `import ... from
  'CascableCore'` là vi phạm, kể cả khi nằm trong dấu nháy.
- Tài liệu (`*.md`, `docs/**`, `README.md`, `.claude/skills/**`) không nằm trong
  đường quét nên được phép nhắc Cascable.

Nếu cần nhắc SDK thật ở tầng native iOS, đặt code trong
`mobile/ios/CaptureSource/` (native module duy nhất được biết tới SDK). Không
thêm điều kiện theo SDK/hãng ở tầng JS: rẽ nhánh theo `capabilities`
(ADR 0001). Xem thêm `camera-code-review` để hiểu ba luật.

### 3. File không được commit

Quét **tracked + staged** bằng `git ls-files` (file bị `.gitignore` chặn không
xuất hiện; file lọt qua nghĩa là đã bị `git add -f`). File untracked như `.env`
trên máy bạn không bị báo — đúng như mong đợi.

Chặn:

- RAW: `.nef .nrw .cr2 .cr3 .arw .raf .dng .orf .rw2 .pef .srw .x3f`
- Secret: `.pem .p12 .mobileprovision .key .keystore .jks`, `.env` và `.env.*`
  (trừ `.env.example`), `backend/config.local.*`
- Model weights: `.onnx .pt .pth .safetensors`
- CascableCore: đường dẫn `mobile/ios/CascableCore*`, tên file chứa
  `CascableCore` (trừ tài liệu `.md/.mdx/.txt`), `*.cascable-license`

Gỡ file lỡ track: `git rm --cached <file>` rồi xoá file khỏi đĩa; nếu là secret
thật thì **xoay khoá/secret** vì nó đã nằm trong lịch sử cục bộ.

### 4. Hằng số HALD Go ↔ TypeScript

So giá trị hai bên (không dùng codegen nối):

| Go (`backend/internal/imaging/lut/hald.go`) | TS (`mobile/src/color/gradeShader.ts`) |
|---|---|
| `HaldSize = 64` | `HALD_SIZE = 64` |
| `HaldTiles = 8` | `HALD_TILES = 8` |
| `HaldDim = HaldSize * HaldTiles` (512) | `HALD_DIM = HALD_SIZE * HALD_TILES` (512) |

Script tự thay tên hằng rồi nhân các số nguyên đơn giản. Lệch là fail. Khi cố ý
đổi: sửa cả `hald.go`, `gradeShader.ts`, `docs/hald-lut-format.md`; chạy
`cd backend && go test ./internal/imaging/lut -count=1` và
`cd preview && npx tsx adjust-test.ts`.

### 5. Conventional Commit

Xem các commit **không phải merge** trên nhánh hiện tại kể từ `merge-base` với
nhánh nền (`develop`; riêng `main` và `hotfix/*` so với `main`; fallback
`origin/develop`, `origin/main`). Commit merge của PR/`Merge remote-tracking...`
được bỏ qua.

Mẫu bắt buộc (theo `CONTRIBUTING.md`):

```text
^(feat|fix|docs|chore|refactor|test|perf|build|ci)(\([a-z0-9/_-]+\))?: .+
```

và **không** kết thúc bằng dấu chấm. Script chỉ kiểm tiêu đề; thân commit (giải
thích **vì sao**) là việc của người viết và review. Xem `camera-git-flow` để có
quy trình sửa commit sai.

### 6. Migration

Kiểm mọi file `backend/migrations/*.sql` (kể cả file mới chưa track):

- Tên đúng `NNNN_slug.sql`: 4 chữ số, slug chữ thường + số + gạch dưới.
- Không trùng số tiền tố, **trừ cặp lịch sử** `0003_camera_registry.sql` và
  `0003_preset_lut.sql` (đã nằm trên `develop`; repo cũng đã có khoảng trống
  `0011`, được giữ nguyên).
- Migration mới (không có trên nhánh nền `develop`/`main`) phải đánh số **liên
  tục từ số lớn nhất hiện có + 1**. Ở base hiện tại max là `0016`, nên migration
  mới đầu tiên phải là `0017_<slug>.sql`. Khi nhiều nhánh chạy song song, lead
  phải cấp trước số khác nhau (xem `camera-parallel-features`).
- Không được sửa/xoá migration đã có so với `merge-base` (trạng thái `M`, `D`,
  `R`). Migration đã áp dụng là bất biến; hãy thêm file mới. Test lại bằng
  `cd backend && go test ./internal/migrate ./internal/store/pg -count=1 -race`.

## Cách mở rộng script

- Mỗi kiểm tra là một section trong `scripts/check.sh`; dùng `fail "..."`,
  `ok "..."`, `skip "..."` để đếm và in kết quả tiếng Việt.
- Giữ tương thích **bash 3.2** (macOS mặc định): không dùng `mapfile`, mảng
  associative, hay `case ... ;;` đặt trực tiếp trong `$(...)` (bash 3.2 parse
  lỗi — đặt trong hàm như `find_cascable_hits`).
- Script tự tìm root bằng `git -C "$SCRIPT_DIR" rev-parse --show-toplevel`, nên
  chạy được trong worktree; mọi lệnh `git` nên chạy sau khi đã `cd "$ROOT"`.
- Khi thêm ngoại lệ, ghi rõ lý do ngay trong script và ghi lại ở đây.

## Quan hệ với CI

`check.sh` là tập con **nhanh, cục bộ** của `.github/workflows/ci.yml`. CI vẫn
chạy và nghiêm hơn:

- `gofmt -l`, `go vet`, `go test -count=1 -race -v ./...` với Postgres + MinIO
  thật; **mọi `--- SKIP` bị coi là hỏng** (thiếu service là test tích hợp không
  chạy).
- `preview`: `npm test`, `npm run typecheck`, `npm run build`.
- `mobile`: `npx tsc --noEmit`.
- `itest` client ↔ server thật (`preview/itest.ts`).

Script này **không thay thế test**. Trước PR hãy chạy `check.sh --full` rồi chạy
ma trận test đầy đủ trong `camera-testing`. Repo không cài git hook sẵn; chạy
script thủ công (hoặc gọi từ subagent) trước khi commit/PR.
