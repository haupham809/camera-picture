---
name: camera-git-flow
description: Quy tắc nhánh, commit, PR, worktree của dự án camera theo CONTRIBUTING.md — Git Flow rút gọn (main/develop/feature/fix/docs/chore/release/hotfix), slug lowercase gạch ngang mô tả kết quả, vì sao merge --no-ff và revert -m 1, Conventional Commits với thân giải thích vì sao, những thứ không được commit, checklist trước PR, quy trình tạo nhánh, giữ nhánh cập nhật bằng merge, merge trả về develop, release/hotfix, sửa commit sai, lệnh git worktree và symlink node_modules. Dùng khi người dùng nói "git flow", "quy tắc nhánh", "tạo nhánh", "đặt tên nhánh", "commit message", "Conventional Commits", "tạo PR", "merge --no-ff", "worktree", "tách nhánh", "release", "hotfix", "sửa commit", "amend", "rebase", "revert", "xoá nhánh", "xử lý nhánh".
---

# Quy tắc nhánh, commit, PR (Git Flow rút gọn)

Nguồn sự thật: `CONTRIBUTING.md`. Skill này tóm tắt và thêm các lệnh cụ thể cho
repo (có worktree). Khi mâu thuẫn, `CONTRIBUTING.md` thắng.

## Bảng nhánh

| Nhánh | Vai trò | Tách từ | Xoá sau khi merge |
|---|---|---|---|
| `main` | Luôn deployable. Chỉ nhận merge từ `release/*` và `hotfix/*`. | — | Không |
| `develop` | Nhánh tích hợp; mọi việc thường ngày đổ về đây. | — | Không |
| `feature/<slug>` | Tính năng mới. | `develop` | Có |
| `fix/<slug>` | Sửa lỗi chưa lên production. | `develop` | Có |
| `docs/<slug>` | Tài liệu, ADR. | `develop` | Có |
| `chore/<slug>` | Hạ tầng, config, dependency. | `develop` | Có |
| `release/<version>` | Đóng băng chuẩn bị phát hành. | `develop` | Có |
| `hotfix/<slug>` | Sửa gấp trên production. | **`main`** | Có |

**Slug**: viết thường, phân cách bằng gạch ngang, **mô tả kết quả** chứ không mô
tả hành động: `feature/capture-contract` (đúng), không phải
`feature/add-capture-stuff` (sai). Có mã issue thì đặt trước slug:
`feature/42-capture-contract`.

**Ba nhánh đầu tiên ngoài quy ước**: `chore/repo-setup`, `docs/capture-research`,
`docs/adr-0001-capture-strategy` được merge thẳng vào `main` trước khi `develop`
tồn tại. Cố ý không viết lại lịch sử; từ `develop` trở đi quy ước áp dụng đủ.

### Vì sao mọi merge dùng `--no-ff`

```bash
git switch develop
git merge --no-ff feature/capture-contract
git branch -d feature/capture-contract
```

Fast-forward (và squash/rebase-merge) làm mất ranh giới tính năng trong lịch sử.
Sáu tháng sau, merge commit là thứ duy nhất trả lời "những commit nào thuộc về
tính năng này", và `git revert -m 1 <merge-commit>` gỡ được cả tính năng bằng
một lệnh. Khi merge PR trên GitHub: chọn **Create a merge commit**, không chọn
squash hay rebase. Lịch sử repo có cả "Merge pull request #17 from
haupham809/feature/..." (PR) và "merge: release/0.7.0" (merge nội bộ) — đều là
merge commit.

## Commit

Theo [Conventional Commits](https://www.conventionalcommits.org/):

```text
<type>(<scope>): <mô tả ngắn, viết thường, không dấu chấm cuối>

<thân commit: giải thích VÌ SAO, không phải LÀM GÌ — diff đã nói làm gì>
```

- Type được dùng trong dự án: `feat`, `fix`, `docs`, `chore`, `refactor`, `test`,
  `perf`, `build`, `ci`.
- Scope tuỳ chọn, chữ thường + số + `/_-`: `feat(mobile)`, `fix(store)`,
  `test(export)`, `docs(adr)`, `chore(skills)`.
- Tiêu đề không kết thúc bằng dấu chấm. `check.sh` kiểm tự động mẫu
  `^(feat|fix|docs|chore|refactor|test|perf|build|ci)(\([a-z0-9/_-]+\))?: .+`.
- **Thân commit là chỗ quan trọng nhất.** Diff nói code đổi thế nào; chỉ thân
  commit nói vì sao chọn cách đó thay vì phương án khác (nhất là khi đã loại
  phương án nào). Ví dụ trong repo:
  - `test(export): nới dung sai so màu của golden crop giữa các kiến trúc` — thân
    giải thích FMA Linux amd64 vs macOS arm64.
  - `docs: hợp đồng cắt và xoay thẳng, vì sao crop không phải màu` — thân nói
    chép look chỉ chép màu để người sau không "sửa" thành chép cả crop.
- Commit do AI hỗ trợ kết thúc bằng dòng trống rồi
  `Co-Authored-By: Claude Code <noreply@anthropic.com>` (theo quy ước của môi
  trường hiện tại).

### Không được commit

- File RAW (`.NEF`, `.CR3`, `.ARW`...) — 50–60MB/file, có thể là ảnh khách.
- Binary hoặc file license của CascableCore — SDK thương mại.
- Model weights (`.onnx`, `.pt`, `.safetensors`) — dùng Git LFS/object storage.
- Secret: `.env`, `.pem`, `.p12`, `.mobileprovision` (và `.pem`/`.p12`/config.local).

`.gitignore` đã chặn nhưng `git add -f` vượt qua được — **đừng**. Trước khi commit
chạy `bash .claude/skills/camera-code-check/scripts/check.sh` (kiểm cả mục file
cấm).

### Checklist trước khi mở PR (CONTRIBUTING)

- [ ] Nhánh tách từ `develop` (trừ `hotfix/*` tách từ `main`)
- [ ] Commit theo Conventional Commits, thân commit giải thích vì sao
- [ ] Không có secret, file RAW, hay binary SDK trong diff
- [ ] Nếu thay đổi một quyết định kiến trúc, ADR tương ứng đã được cập nhật

Thực hành thêm: chạy `check.sh --full` và ma trận test trong `camera-testing`
(không có `--- SKIP`); PR mô tả ngắn gọn vì sao + test đã chạy.

## Công thức thực hành

### 1. Bắt đầu feature (không dùng worktree)

```bash
git status --short                 # phải sạch (hoặc cất riêng)
git switch develop
git fetch origin
git merge --ff-only origin/develop # develop không nhận commit tay; nếu fail, xử lý riêng
git switch -c feature/<slug>
git log --oneline -1               # xác nhận điểm xuất phát
```

Làm việc, commit theo Conventional Commits. Nhánh `fix/`, `docs/`, `chore/` làm
y hệt (đổi tiền tố `feature/`).

### 2. Bắt đầu feature bằng git worktree

```bash
cd /Users/hau/Desktop/PJ/person/camera   # cây chính đã có node_modules
MAIN=$(pwd)
git worktree add -b feature/<slug> ../camera-worktrees/<slug> develop
cd ../camera-worktrees/<slug>

# Dùng chung node_modules thay vì npm ci lần nữa:
ln -s "$MAIN/mobile/node_modules" mobile/node_modules
ln -s "$MAIN/preview/node_modules" preview/node_modules

ls -ld mobile/node_modules preview/node_modules   # cả hai phải trỏ tới cây chính
```

- Đường dẫn trên giả định worktree nằm cạnh repo (`../camera-worktrees/<slug>`
  khi đứng ở `/Users/.../person/camera` → `/Users/.../person/camera-worktrees/<slug>`).
  Dùng **đường dẫn tuyệt đối** cho symlink để không tính sai số `../`.
- Cây chính phải đã `npm ci` ở `mobile` và `preview` (ít nhất một lần), nếu không
  symlink trỏ vào chỗ trống; khi đó chạy `npm ci` trong worktree.
- **Symlink `node_modules` hiện là untracked** (`?? mobile/node_modules`,
  `?? preview/node_modules`) vì `.gitignore` có `node_modules/` chỉ khớp thư mục,
  không khớp symlink. Đừng bao giờ `git add -A` / `git add .` trong worktree —
  sẽ stage symlink. Stage đường dẫn cụ thể.
- Worktree dùng chung refs/objects với cây chính; không checkout cùng một nhánh ở
  hai worktree. `git worktree add` nên chạy tuần tự (không bắn song song cùng lúc
  để tránh tranh khoá ref).

Liệt kê / xoá worktree:

```bash
git worktree list                         # cây chính + các worktree
# Khi xong (đã merge, không còn gì cần):
cd "$MAIN"
rm -f <worktree>/mobile/node_modules <worktree>/preview/node_modules
git -C <worktree> status --short          # phải rỗng trước khi remove
git worktree remove <worktree>            # từ chối nếu còn file thay đổi/untracked
git worktree prune                        # dọn metadata khi thư mục đã bị xoá tay
```

`git worktree remove --force` chỉ dùng sau khi đã tự kiểm tra không có việc chưa
commit bị mất. Muốn xoá nhánh đang được checkout trong worktree thì phải remove
worktree trước — `git branch -d` sẽ từ chối. (Ngược lại, `git merge --no-ff
feature/<slug>` từ cây chính **được** dù nhánh đang checkout ở worktree khác.)

### 3. Giữ nhánh cập nhật: merge `develop`, không rebase

Repo dùng **merge** để đưa `develop` mới vào nhánh feature (lịch sử có các commit
`Merge remote-tracking branch 'origin/develop' into feature/...`), không rebase
nhánh đã công khai:

```bash
git fetch origin
git merge origin/develop
# giải quyết conflict nếu có, rồi:
git add <file-đã-sửa>
git commit                       # giữ thông điệp merge mặc định
# chạy lại test bị ảnh hưởng (và check.sh --full)
```

- Conflict hay gặp: `preview/package.json` (chuỗi `scripts.test` một dòng dài),
  `docs/*` (hai bên cùng thêm), `backend/migrations/` (cùng số migration — xem
  `camera-parallel-features`), file `.pbxproj`/podspec khi thêm native.
- Không `git rebase origin/develop` lên nhánh đã push/shared; không rewrite
  `develop`/`main`. Rebase chỉ dành cho commit riêng chưa công khai của bạn.

### 4. Merge trả về `develop`

Cách A — local:

```bash
git switch develop
git fetch origin
git merge --ff-only origin/develop
git merge --no-ff feature/<slug> -m "Merge branch 'feature/<slug>'"
# kiểm tra lại sau merge:
bash .claude/skills/camera-code-check/scripts/check.sh --full
# chạy test liên quan / ma trận test
git branch -d feature/<slug>
# git push origin develop   # chỉ khi người dùng/lead yêu cầu
```

Cách B — PR trên GitHub: mở PR `feature/<slug>` → `develop`, chọn **Create a merge
commit**, đợi CI xanh, merge, xoá nhánh (có thể từ giao diện). Không squash/rebase.

Sau merge nên kiểm `git log --graph --oneline -5` thấy merge commit bao trọn
nhánh. Nếu tính năng chưa đạt hoặc revert sau này:
`git revert -m 1 <merge-commit-sha>` (parent 1 là `develop`/nhánh đích, parent 2
là nhánh feature).

### 5. Release

```bash
git switch develop
git fetch origin && git merge --ff-only origin/develop
git switch -c release/0.8.0          # version theo tag hiện có (v0.1.0 … v0.7.0)
# chỉ sửa ổn định/docs/version; không thêm feature mới vào release
git commit -am "chore(release): chuẩn bị phát hành 0.8.0"

# Đưa lên main bằng merge commit (PR release/0.8.0 -> main hoặc local):
git switch main
git fetch origin && git merge --ff-only origin/main
git merge --no-ff release/0.8.0 -m "merge: release/0.8.0"
git tag -a v0.8.0 -m "v0.8.0"
# git push origin main --tags     # khi được yêu cầu

# Đưa các sửa lỗi trong release ngược về develop:
git switch develop
git merge --no-ff main -m "merge: main vào develop"
git branch -d release/0.8.0
```

- `main` **chỉ** nhận merge từ `release/*` và `hotfix/*` (CONTRIBUTING).
- Tag theo mẫu `v<major>.<minor>.<patch>` như repo đang dùng (`v0.7.0`).
- Back-merge `main` vào `develop` để không mất fix đã làm trên release (lịch sử
  có commit "merge: main vào develop").
- Xoá `release/*` sau khi merge cả hai nhánh.

### 6. Hotfix (sửa gấp trên production)

```bash
git switch main
git fetch origin && git merge --ff-only origin/main
git switch -c hotfix/<slug> main     # TÁCH TỪ MAIN, không phải develop
# sửa lỗi + test; commit Conventional Commits
git switch main
git merge --no-ff hotfix/<slug> -m "fix: <mô tả ngắn>"
git tag -a v0.7.1 -m "v0.7.1"
# đưa fix về develop:
git switch develop
git merge --no-ff main -m "merge: main vào develop"
git branch -d hotfix/<slug>
```

Lưu ý: hotfix dựa trên `main` có thể thiếu tính năng/commit mới trên `develop`;
khi back-merge vào develop có thể conflict — giải quyết ở nhánh develop và chạy
lại test. `check.sh` tự so commit hotfix với `main` (không so với `develop`).

### 7. Sửa commit đã có trên nhánh feature

- **Commit gần nhất, chưa push hoặc chỉ nằm trên nhánh riêng:**
  ```bash
  git commit --amend                    # thêm file vào commit vừa rồi
  git commit --amend -m "feat(store): ..." # sửa tiêu đề (và body)
  ```
- **Commit cũ hơn, nhánh chưa chia sẻ:** tạo commit sửa rồi gộp/sửa tiêu đề bằng
  rebase interactive **chỉ trên phần commit của bạn**:
  ```bash
  git log --oneline --graph -10         # chọn điểm bắt đầu; tránh vượt qua merge commit của develop
  git rebase -i <sha-truoc-commit-can-sua>
  # đổi pick -> reword (sửa tiêu đề) / edit (sửa nội dung) / squash/fixup
  ```
  Nếu nhánh đã có commit merge `origin/develop` ở giữa, đừng rebase xuyên qua nó
  theo mặc định (rebase làm phẳng/drop merge); chỉ rebase đoạn commit sau merge
  gần nhất, hoặc dùng follow-up commit cho an toàn.
- **Nhánh đã push (cá nhân, chưa ai kéo):** sau khi sửa lịch sử,
  `git push --force-with-lease origin feature/<slug>`. **Không bao giờ** force-push
  `develop`, `main`, `release/*`, `hotfix/*` hay nhánh chung.
- **Nhánh đã merge vào `develop`/shared:** không rewrite nữa — thêm commit sửa
  (fix-up) hoặc `git revert -m 1 <merge-sha>` rồi làm lại; phối hợp lead.
- Commit sai kiểu/tiêu đề: sửa như trên; `check.sh` mục 5 chỉ ra commit sai trước
  khi merge.
- Lỡ commit secret/RAW: xoá khỏi index/commit, **xoay secret**, kiểm tra lịch sử
  cục bộ; nếu đã push thì thông báo lead để lọc lịch sử trước khi merge.

## Tránh nhầm lẫn

- `git switch` hiện đại thay `git checkout` cho nhánh; repo dùng cả hai lệnh trong
  lịch sử, đều đúng.
- Nhánh ở worktree khác hiện trong `git branch -a` với dấu `+` — đừng xoá/switch
  nhầm.
- `git pull --ff-only` chỉ dùng cho `develop`/`main` khi local không có commit
  riêng; nếu fail vì local lệch, dừng và hỏi thay vì tự `--force`/reset.
- Không `git push`/merge thay người dùng trừ khi được yêu cầu rõ; quy ước vẫn áp
  dụng cho mọi commit đã tạo.
