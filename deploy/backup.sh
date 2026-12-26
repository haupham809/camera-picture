#!/bin/sh
# Sao lưu Postgres và toàn bộ kho file vào kho restic (luôn mã hoá). App vẫn chạy.
# Dùng: ./backup.sh      Khôi phục: ./restore.sh
set -eu
cd "$(dirname "$0")"

run() { docker compose --progress quiet run --rm -T --quiet-pull "$@"; }
conf() { sed -n "s/^$1=//p" .env | tail -1; }

# Hai lượt chồng nhau sẽ ghi đè vùng đệm của nhau.
lock="${TMPDIR:-/tmp}/hfoto-backup.lock"
if ! mkdir "$lock" 2>/dev/null; then
	echo "Đang có lượt sao lưu khác. Nếu chắc chắn không có: rmdir $lock" >&2
	exit 1
fi
cleanup() {
	# Bản dump là dữ liệu chưa mã hoá, không để nằm lại.
	run pgtools 'rm -f /staging/db.dump' >/dev/null 2>&1 || true
	rmdir "$lock"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

echo "1/4 Postgres"
# Database trước, kho file sau: object chỉ bị dọn sau một giờ kể từ lúc hết người dùng, nên
# mọi file mà bản dump nhắc tới vẫn còn khi chép.
run pgtools '
	rm -f /staging/db.dump /staging/counts.txt
	psql -qX -f /sql/dump.sql
	pg_restore --list /staging/db.dump >/dev/null
	# Dấu của khoá, không phải khoá: để restore.sh biết .env đang dùng có đúng khoá không.
	printf %s "$STORAGE_SECRET_KEY" | sha256sum | cut -c1-16 > /staging/key-fingerprint
'

echo "2/4 Kho file"
bucket=$(conf MINIO_BUCKET)
run rclone sync "kho:${bucket:-hfoto}" /staging/objects --metadata --use-server-modtime \
	--fast-list

echo "3/4 Ghi vào kho sao lưu"
rc=0
run restic cat config >/dev/null 2>&1 || rc=$?
if [ "$rc" -eq 10 ]; then # 10: chưa có kho
	run restic init
elif [ "$rc" -ne 0 ]; then
	echo "Không mở được kho sao lưu:" >&2
	run restic cat config >/dev/null
fi
run restic backup /staging --host hfoto --tag hfoto

echo "4/4 Dọn bản cũ và kiểm tra kho"
daily=$(conf BACKUP_KEEP_DAILY) weekly=$(conf BACKUP_KEEP_WEEKLY) monthly=$(conf BACKUP_KEEP_MONTHLY)
run restic forget --host hfoto --tag hfoto --prune \
	--keep-daily "${daily:-7}" --keep-weekly "${weekly:-4}" --keep-monthly "${monthly:-6}"
run restic check
echo "Sao lưu xong."
