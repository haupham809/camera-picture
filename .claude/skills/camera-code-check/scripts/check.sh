#!/usr/bin/env bash
#
# Kiểm tra nhanh quy ước code của dự án camera trước khi commit hoặc mở PR.
#
# Chạy từ gốc repo (hoặc bất kỳ worktree nào):
#   bash .claude/skills/camera-code-check/scripts/check.sh
#   bash .claude/skills/camera-code-check/scripts/check.sh --full
#
# Mặc định chỉ chạy các kiểm tra nhanh (gofmt + 4 luật quy ước). --full chạy
# thêm go vet, tsc của mobile và typecheck của preview (cần node_modules).
#
# Mã thoát: 0 = đạt, 1 = có vi phạm, 2 = lỗi cách dùng / không tìm thấy repo.
#
# Tương thích bash 3.2 (macOS mặc định) — không dùng mapfile, associative array.

set -u

FULL=0
CHECK_COMMITS=1

usage() {
  cat <<'EOF'
Cách dùng: bash .claude/skills/camera-code-check/scripts/check.sh [tùy chọn]

  --full        chạy thêm go vet (backend), npx tsc --noEmit (mobile),
                npm run typecheck (preview). Cần node_modules ở mobile/ và preview/.
  --no-commits  bỏ qua kiểm tra tiêu đề Conventional Commit của các commit
                mới trên nhánh hiện tại so với develop/main.
  -h, --help    in hướng dẫn này.

Script tự tìm gốc git worktree chứa nó, nên chạy được từ thư mục con.
EOF
}

for arg in "$@"; do
  case "$arg" in
    --full) FULL=1 ;;
    --no-commits) CHECK_COMMITS=0 ;;
    -h|--help) usage; exit 0 ;;
    *)
      printf 'Tham số không hợp lệ: %s\n\n' "$arg" >&2
      usage >&2
      exit 2
      ;;
  esac
done

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
ROOT=$(git -C "$SCRIPT_DIR" rev-parse --show-toplevel 2>/dev/null || true)
if [ -z "$ROOT" ]; then
  echo "Không tìm thấy git repo chứa script ($SCRIPT_DIR)." >&2
  exit 2
fi
cd "$ROOT" || exit 2

FAILS=0
SKIPS=0

section() { printf '\n== %s ==\n' "$1"; }
ok() { printf '  [OK] %s\n' "$1"; }
fail() {
  FAILS=$((FAILS + 1))
  printf '  [LỖI] %s\n' "$1"
}
skip() {
  SKIPS=$((SKIPS + 1))
  printf '  [BỎ QUA] %s\n' "$1"
}
indent() { sed 's/^/    /'; }

# Nhánh nền để so sánh: hotfix tách từ main; còn lại tách từ develop.
# Nếu chưa có nhánh nền nào thì fallback HEAD.
CURRENT_BRANCH=$(git symbolic-ref --short -q HEAD 2>/dev/null || true)
BASE_REF=""
case "$CURRENT_BRANCH" in
  main|hotfix/*) CANDIDATES="main origin/main" ;;
  develop) CANDIDATES="develop origin/develop" ;;
  *) CANDIDATES="develop origin/develop main origin/main" ;;
esac
for cand in $CANDIDATES; do
  if git rev-parse --verify --quiet "$cand^{commit}" >/dev/null 2>&1; then
    BASE_REF="$cand"
    break
  fi
done

# ===========================================================================
# 1. Định dạng code
# ===========================================================================
section "1. Định dạng code"

if [ ! -d "$ROOT/backend" ]; then
  fail "thiếu thư mục backend/ — script phải chạy trong repo camera"
else
  if ! command -v gofmt >/dev/null 2>&1; then
    fail "không tìm thấy gofmt — cài Go (gofmt đi kèm)"
  else
    gofmt_out=$(cd "$ROOT/backend" && gofmt -l . 2>&1) || true
    if [ -n "$gofmt_out" ]; then
      printf '%s\n' "$gofmt_out" | indent
      fail "các file Go chưa được gofmt (sửa: cd backend && gofmt -w .)"
    else
      ok "gofmt sạch (backend/)"
    fi
  fi
fi

if [ "$FULL" -eq 1 ]; then
  if [ -d "$ROOT/backend" ]; then
    if ! command -v go >/dev/null 2>&1; then
      fail "không tìm thấy go — cần để chạy go vet"
    elif vet_out=$(cd "$ROOT/backend" && go vet ./... 2>&1); then
      ok "go vet sạch (backend/)"
    else
      printf '%s\n' "$vet_out" | indent
      fail "go vet có lỗi (backend/)"
    fi
  fi

  if [ -e "$ROOT/mobile/node_modules" ]; then
    if tsc_out=$(cd "$ROOT/mobile" && npx tsc --noEmit 2>&1); then
      ok "npx tsc --noEmit sạch (mobile/)"
    else
      printf '%s\n' "$tsc_out" | indent
      fail "npx tsc --noEmit có lỗi (mobile/)"
    fi
  else
    skip "mobile/node_modules chưa có — bỏ qua tsc (symlink node_modules hoặc npm ci)"
  fi

  if [ -e "$ROOT/preview/node_modules" ]; then
    if tc_out=$(cd "$ROOT/preview" && npm run typecheck 2>&1); then
      ok "npm run typecheck sạch (preview/)"
    else
      printf '%s\n' "$tc_out" | indent
      fail "npm run typecheck có lỗi (preview/)"
    fi
  else
    skip "preview/node_modules chưa có — bỏ qua typecheck (symlink node_modules hoặc npm ci)"
  fi
else
  printf '  (bỏ qua go vet + tsc — dùng --full để chạy)\n'
fi

# ===========================================================================
# 2. Luật "Cascable" không rò rỉ ra ngoài mobile/ios/CaptureSource/
# ===========================================================================
#
# Quét các file mã nguồn trong backend/, mobile/src/, preview/src/, mobile/ios/
# (trừ CaptureSource/) mà git nhìn thấy (đã track + file mới chưa ignored).
# Bỏ qua COMMENT và HEREDOC vì repo cố ý giải thích luật này trong chú thích,
# ADR và lời nhắn của bootstrap.sh; thứ bị cấm là mã thật (import, tên kiểu, giá
# trị chuỗi, tên file) nhắc tới SDK ở tầng trên.
section "2. Luật 'Cascable' ngoài mobile/ios/CaptureSource/"

# Hàm riêng thay vì đặt `case` thẳng trong $(...) vì bash 3.2 (macOS) parse
# lỗi `case ... ;;` bên trong command substitution.
find_cascable_hits() {
  git -c core.quotepath=false ls-files --cached --others --exclude-standard -- \
    backend mobile/src preview/src mobile/ios 2>/dev/null |
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    if [ "${f#mobile/ios/CaptureSource/}" != "$f" ]; then
      continue
    fi
    case "$f" in
      */node_modules/*|node_modules/*|*/Pods/*|*/build/*|*/DerivedData/*|*/dist/*) continue ;;
    esac
    [ -f "$f" ] || continue
    case "$f" in
      *.go|*.ts|*.tsx|*.js|*.jsx|*.mjs|*.cjs|*.swift|*.m|*.mm|*.h|*.kt|*.java|*.pbxproj|*.xcconfig|*.plist|*.json|*.yml|*.yaml) style=c ;;
      *.sql) style=sql ;;
      *.sh|*.bash) style=sh ;;
      *.rb|*.podspec) style=hash ;;
      *) continue ;;
    esac

    awk -v style="$style" '
      BEGIN { block = 0; heredoc = "" }
      {
        line = $0

        # Với shell: bỏ phần thân heredoc (<<DONE ... DONE, <<'\''HELP'\'' ... HELP).
        if (style == "sh" && heredoc != "") {
          t = line
          gsub(/^[ \t]+|[ \t]+$/, "", t)
          if (t == heredoc) heredoc = ""
          next
        }

        out = ""
        i = 1
        n = length(line)
        instr = ""
        while (i <= n) {
          c = substr(line, i, 1)
          c2 = (i < n) ? substr(line, i, 2) : ""

          if (block) {
            if (c2 == "*/") { block = 0; i += 2 } else { i++ }
            continue
          }
          if (instr != "") {
            # Giữ nguyên nội dung chuỗi — chuỗi chứa Cascable vẫn là rò rỉ.
            if (c == "\\") {
              out = out substr(line, i, 2)
              i += 2
              continue
            }
            out = out c
            if (c == instr) instr = ""
            i++
            continue
          }
          if (c == "\"" || c == "'\''" || c == "`") {
            instr = c
            out = out c
            i++
            continue
          }
          if (style == "c" && c2 == "//") break
          if (style == "c" && c2 == "/*") { block = 1; i += 2; continue }
          if (style == "sql" && c2 == "--") break
          if (style == "sql" && c2 == "/*") { block = 1; i += 2; continue }
          if (style == "hash" && c == "#") break
          if (style == "sh" && c == "#") break
          if (style == "sh" && c2 == "<<" && substr(line, i, 3) != "<<<") {
            rest = substr(line, i + 2)
            if (substr(rest, 1, 1) == "-") rest = substr(rest, 2)
            sub(/^[ \t]+/, "", rest)
            q = substr(rest, 1, 1)
            if (q == "'\''" || q == "\"") rest = substr(rest, 2)
            if (match(rest, /^[A-Za-z_][A-Za-z0-9_]*/)) heredoc = substr(rest, 1, RLENGTH)
            out = out c
            i++
            continue
          }

          out = out c
          i++
        }

        if (index(tolower(out), "cascable") > 0) {
          printf "%s:%d: %s\n", FILENAME, FNR, line
        }
      }
    ' "$f"
  done
}

cascable_hits=$(find_cascable_hits)

if [ -n "$cascable_hits" ]; then
  printf '%s\n' "$cascable_hits" | indent
  cascable_count=$(printf '%s\n' "$cascable_hits" | grep -c .)
  fail "thấy 'Cascable' trong code ($cascable_count dòng) — chỉ được phép trong mobile/ios/CaptureSource/ hoặc comment/tài liệu"
else
  ok "không có 'Cascable' trong code ngoài mobile/ios/CaptureSource/ (đã bỏ comment)"
fi

# ===========================================================================
# 3. Không commit file cấm (RAW, secret, model weights, binary SDK)
# ===========================================================================
#
# Quét index/HEAD bằng git ls-files. File bị .gitignore chặn sẽ không xuất hiện;
# thứ lọt qua đây nghĩa là đã bị git add -f. File chưa track cũng không bị báo
# (như .env local — đúng như mong đợi).
section "3. File không được commit (RAW / secret / model / CascableCore)"

forbidden_report=""
while IFS= read -r f; do
  [ -n "$f" ] || continue
  base=${f##*/}
  base_lower=$(printf '%s' "$base" | tr '[:upper:]' '[:lower:]')
  reason=""

  case "$base_lower" in
    *.nef|*.nrw|*.cr2|*.cr3|*.arw|*.raf|*.dng|*.orf|*.rw2|*.pef|*.srw|*.x3f)
      reason="file RAW" ;;
    *.pem|*.p12|*.mobileprovision|*.provisionprofile|*.p8|*.cer|*.key|*.keystore|*.jks)
      reason="secret/chứng thư" ;;
    *.ipa|*.xcarchive)
      reason="gói build/ký" ;;
    *.onnx|*.pt|*.pth|*.safetensors)
      reason="model weights" ;;
    .env)
      reason="file .env" ;;
    .env.*)
      if [ "$base_lower" != ".env.example" ]; then
        reason="file .env"
      fi ;;
  esac

  if [ -z "$reason" ]; then
    case "$f" in
      backend/config.local.*) reason="secret config.local" ;;
      mobile/ios/CascableCore*) reason="thư mục/binary CascableCore" ;;
    esac
  fi

  if [ -z "$reason" ]; then
    case "$base" in
      *CascableCore*|*.cascable-license)
        case "$base" in
          *.md|*.mdx|*.txt) ;;
          *) reason="binary/license CascableCore" ;;
        esac
        ;;
    esac
  fi

  if [ -n "$reason" ]; then
    forbidden_report="${forbidden_report}  - $reason: $f
"
  fi
done < <(git -c core.quotepath=false ls-files 2>/dev/null)

if [ -n "$forbidden_report" ]; then
  printf '%s' "$forbidden_report"
  fail "có file không được commit trong index/HEAD (gỡ bằng: git rm --cached <file> rồi xoá file)"
else
  ok "không có RAW / secret / model / CascableCore bị track"
fi

# ===========================================================================
# 4. Hằng số HALD Go ↔ TypeScript
# ===========================================================================
#
# hald.go: HaldSize, HaldTiles, HaldDim
# gradeShader.ts: HALD_SIZE, HALD_TILES, HALD_DIM
# Lệch một bên làm màu trên máy khác màu file xuất, không có thông báo lỗi.
section "4. Hằng số HALD khớp nhau (Go ↔ TypeScript)"

HALD_GO="backend/internal/imaging/lut/hald.go"
HALD_TS="mobile/src/color/gradeShader.ts"

go_rhs() {
  awk -v name="$1" '
    $1 == name && $2 == "=" {
      s = $0
      sub(/^[^=]*=[ \t]*/, "", s)
      sub(/[ \t]*\/\/.*$/, "", s)
      gsub(/[ \t]+$/, "", s)
      print s
      exit
    }
  ' "$ROOT/$HALD_GO"
}

ts_rhs() {
  awk -v name="$1" '
    $1 == "export" && $2 == "const" && $3 == name && $4 == "=" {
      s = $0
      sub(/^[^=]*=[ \t]*/, "", s)
      sub(/;.*$/, "", s)
      sub(/[ \t]*\/\/.*$/, "", s)
      gsub(/[ \t]+$/, "", s)
      print s
      exit
    }
  ' "$ROOT/$HALD_TS"
}

# Nhân các số nguyên cách nhau bởi dấu *; từ chối mọi thứ khác.
eval_mul() {
  e="$1"
  if ! printf '%s' "$e" | grep -Eq '^[0-9]+([[:space:]]*\*[[:space:]]*[0-9]+)*$'; then
    return 1
  fi
  awk -v e="$e" 'BEGIN {
    n = split(e, a, "*")
    r = 1
    for (i = 1; i <= n; i++) {
      gsub(/[ \t]/, "", a[i])
      r *= a[i]
    }
    printf "%d\n", r
  }'
}

if [ ! -f "$ROOT/$HALD_GO" ] || [ ! -f "$ROOT/$HALD_TS" ]; then
  fail "không tìm thấy $HALD_GO hoặc $HALD_TS — kiểm tra lại đường dẫn hằng số HALD"
else
  go_size_expr=$(go_rhs HaldSize)
  go_tiles_expr=$(go_rhs HaldTiles)
  go_dim_expr=$(go_rhs HaldDim)
  ts_size_expr=$(ts_rhs HALD_SIZE)
  ts_tiles_expr=$(ts_rhs HALD_TILES)
  ts_dim_expr=$(ts_rhs HALD_DIM)

  go_size=$(eval_mul "$go_size_expr" || true)
  go_tiles=$(eval_mul "$go_tiles_expr" || true)
  ts_size=$(eval_mul "$ts_size_expr" || true)
  ts_tiles=$(eval_mul "$ts_tiles_expr" || true)

  hald_bad=0
  if [ -z "$go_size" ] || [ -z "$go_tiles" ] || [ -z "$ts_size" ] || [ -z "$ts_tiles" ]; then
    fail "không đọc được HaldSize/HaldTiles hoặc HALD_SIZE/HALD_TILES (Go: '$go_size_expr'/'$go_tiles_expr', TS: '$ts_size_expr'/'$ts_tiles_expr')"
    hald_bad=1
  else
    if [ "$go_size" != "$ts_size" ]; then
      fail "HaldSize = $go_size (Go) nhưng HALD_SIZE = $ts_size (TS) — sửa cả hai bên và docs/hald-lut-format.md"
      hald_bad=1
    fi
    if [ "$go_tiles" != "$ts_tiles" ]; then
      fail "HaldTiles = $go_tiles (Go) nhưng HALD_TILES = $ts_tiles (TS) — sửa cả hai bên và docs/hald-lut-format.md"
      hald_bad=1
    fi

    go_dim_resolved=$(printf '%s' "$go_dim_expr" | sed -e "s/HaldSize/$go_size/g" -e "s/HaldTiles/$go_tiles/g")
    ts_dim_resolved=$(printf '%s' "$ts_dim_expr" | sed -e "s/HALD_SIZE/$ts_size/g" -e "s/HALD_TILES/$ts_tiles/g")
    go_dim=$(eval_mul "$go_dim_resolved" || true)
    ts_dim=$(eval_mul "$ts_dim_resolved" || true)

    if [ -z "$go_dim" ] || [ -z "$ts_dim" ]; then
      fail "không đọc được HaldDim/HALD_DIM (Go: '$go_dim_expr', TS: '$ts_dim_expr')"
      hald_bad=1
    else
      if [ "$go_dim" != "$ts_dim" ]; then
        fail "HaldDim = $go_dim (Go) nhưng HALD_DIM = $ts_dim (TS)"
        hald_bad=1
      fi
      if [ "$go_dim" -ne $((go_size * go_tiles)) ]; then
        fail "Go: HaldDim = $go_dim nhưng HaldSize * HaldTiles = $((go_size * go_tiles))"
        hald_bad=1
      fi
      if [ "$ts_dim" -ne $((ts_size * ts_tiles)) ]; then
        fail "TS: HALD_DIM = $ts_dim nhưng HALD_SIZE * HALD_TILES = $((ts_size * ts_tiles))"
        hald_bad=1
      fi
    fi

    if [ "$hald_bad" -eq 0 ]; then
      ok "hald khớp: N=$go_size, T=$go_tiles, DIM=$go_dim (Go và TS)"
    fi
  fi
fi

# ===========================================================================
# 5. Tiêu đề Conventional Commit cho commit mới trên nhánh hiện tại
# ===========================================================================
section "5. Conventional Commit (commit mới so với nhánh nền)"

if [ "$CHECK_COMMITS" -eq 0 ]; then
  skip "bỏ qua theo --no-commits"
elif [ -z "$BASE_REF" ]; then
  skip "không tìm thấy nhánh develop/main để so sánh"
else
  MB=$(git merge-base HEAD "$BASE_REF" 2>/dev/null || true)
  if [ -z "$MB" ]; then
    skip "không có tổ tiên chung giữa HEAD và $BASE_REF"
  else
    commit_total=0
    commit_bad=0
    while IFS=$'\t' read -r sha subj; do
      [ -n "$sha" ] || continue
      commit_total=$((commit_total + 1))
      short=$(printf '%s' "$sha" | cut -c1-7)
      reason=""
      if ! printf '%s' "$subj" | grep -Eq '^(feat|fix|docs|chore|refactor|test|perf|build|ci)(\([a-z0-9/_-]+\))?: .+'; then
        reason="sai dạng <type>(<scope>): <mô tả> (type phải là feat|fix|docs|chore|refactor|test|perf|build|ci; scope chữ thường)"
      fi
      case "$subj" in
        *.) [ -n "$reason" ] || reason="mô tả không được kết thúc bằng dấu chấm" ;;
      esac
      if [ -n "$reason" ]; then
        commit_bad=$((commit_bad + 1))
        printf '    %s  %s\n' "$short" "$subj"
        fail "commit $short: $reason"
      fi
    done < <(git log --no-merges --reverse --format='%H%x09%s' "$MB..HEAD")

    if [ "$commit_total" -eq 0 ]; then
      ok "không có commit mới so với $BASE_REF"
    elif [ "$commit_bad" -eq 0 ]; then
      ok "$commit_total commit mới hợp lệ ($BASE_REF..HEAD)"
    fi
  fi
fi

# ===========================================================================
# 6. Tên file migration
# ===========================================================================
#
# Quy ước: backend/migrations/NNNN_slug.sql, 4 chữ số, số tăng dần.
# Lịch sử đã có sẵn hai migration cùng số 0003 (camera_registry + preset_lut)
# và thiếu 0011 — các file đó được giữ nguyên và script cho phép đúng cặp 0003.
# Migration mới phải đánh số lớn hơn số lớn nhất trên nhánh nền, liên tục, và
# không được sửa/xoá migration đã áp dụng.
section "6. Migration (backend/migrations/NNNN_*.sql)"

if [ ! -d "$ROOT/backend/migrations" ]; then
  fail "thiếu backend/migrations/"
else
  TREE_REF="$BASE_REF"
  if [ -z "$TREE_REF" ] || ! git rev-parse --verify --quiet "$TREE_REF^{commit}" >/dev/null 2>&1; then
    TREE_REF="HEAD"
  fi

  MIG_MB=$(git merge-base HEAD "$TREE_REF" 2>/dev/null || true)

  old_max=0
  if git rev-parse --verify --quiet "$TREE_REF^{commit}" >/dev/null 2>&1; then
    old_nums=$(git ls-tree --name-only "$TREE_REF:backend/migrations" 2>/dev/null |
      sed -n 's/^\([0-9][0-9][0-9][0-9]\)_.*\.sql$/\1/p')
    for n in $old_nums; do
      n_dec=$((10#$n))
      if [ "$n_dec" -gt "$old_max" ]; then
        old_max=$n_dec
      fi
    done
  fi

  mig_bad=0
  mig_new=""
  reported_dups=" "

  for f in "$ROOT"/backend/migrations/*.sql; do
    [ -e "$f" ] || continue
    name=${f##*/}

    if ! printf '%s' "$name" | grep -Eq '^[0-9]{4}_[a-z0-9_]+\.sql$'; then
      fail "tên migration sai quy ước NNNN_slug.sql (chữ thường, gạch dưới): $name"
      mig_bad=1
      continue
    fi

    num=${name%%_*}
    num_dec=$((10#$num))

    # Trùng số với file khác trong thư mục.
    case "$reported_dups" in
      *" $num "*) ;;
      *)
        same=""
        same_count=0
        for g in "$ROOT"/backend/migrations/*.sql; do
          [ -e "$g" ] || continue
          gn=${g##*/}
          if [ "${gn%%_*}" = "$num" ]; then
            same="$same $gn"
            same_count=$((same_count + 1))
          fi
        done
        if [ "$same_count" -gt 1 ]; then
          reported_dups="$reported_dups$num "
          case "$same" in
            " 0003_camera_registry.sql 0003_preset_lut.sql") ;;
            *)
              fail "trùng số migration $num:$same (chỉ cặp 0003 lịch sử được phép)"
              mig_bad=1
              ;;
          esac
        fi
        ;;
    esac

    # File mới = không có trong cây của nhánh nền (develop/main).
    if ! git cat-file -e "$TREE_REF:backend/migrations/$name" 2>/dev/null; then
      mig_new="${mig_new}${num_dec} ${name}
"
    fi
  done

  if [ -n "$mig_new" ]; then
    first_expected=$((old_max + 1))
    expected="$first_expected"
    while IFS=' ' read -r n name; do
      [ -n "$n" ] || continue
      if [ "$n" -ne "$expected" ]; then
        fail "migration mới phải đánh số liên tục từ $(printf '%04d' "$first_expected") (số lớn nhất trên $TREE_REF là $(printf '%04d' "$old_max")): $name có số $(printf '%04d' "$n")"
        mig_bad=1
      fi
      expected=$((expected + 1))
    done < <(printf '%s' "$mig_new" | sort -n)
    if [ "$mig_bad" -eq 0 ]; then
      ok "migration mới đánh số đúng (bắt đầu từ $(printf '%04d' "$first_expected"))"
    fi
  fi

  # Không sửa/xoá migration đã có so với điểm tách nhánh.
  if [ -n "$MIG_MB" ]; then
    changed_mig=$(git diff --name-status "$MIG_MB" -- backend/migrations 2>/dev/null |
      awk '$1 ~ /^[MDR]/ { print $1 " " $2 }')
    if [ -n "$changed_mig" ]; then
      printf '%s\n' "$changed_mig" | indent
      fail "không được sửa/xoá migration đã áp dụng — hãy thêm file migration mới"
      mig_bad=1
    fi
  fi

  if [ "$mig_bad" -eq 0 ] && [ -z "$mig_new" ]; then
    ok "không có migration mới; tên file hiện có đều hợp lệ"
  fi
fi

# ===========================================================================
# Tổng kết
# ===========================================================================
printf '\n----------------------------------------\n'
if [ "$FAILS" -gt 0 ]; then
  printf 'KẾT QUẢ: %d LỖI' "$FAILS"
  [ "$SKIPS" -gt 0 ] && printf ' (%d mục bỏ qua)' "$SKIPS"
  printf '\n'
  exit 1
fi
printf 'KẾT QUẢ: ĐẠT'
[ "$SKIPS" -gt 0 ] && printf ' (%d mục bỏ qua)' "$SKIPS"
printf '\n'
exit 0
