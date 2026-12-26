#!/bin/sh
# Sinh deploy/.env với bí mật ngẫu nhiên.
# Dùng: ./init-env.sh api.example.com files.example.com ban@example.com
set -eu
cd "$(dirname "$0")"

if [ $# -ne 3 ]; then
	echo "Dùng: $0 <tên miền API> <tên miền kho file> <email>" >&2
	exit 2
fi
if [ -e .env ]; then
	# Ghi đè là mất STORAGE_SECRET_KEY và RESTIC_PASSWORD, không lấy lại được.
	echo "deploy/.env đã có, không ghi đè." >&2
	exit 1
fi
case "$1$2$3" in *[!A-Za-z0-9.@_+-]*)
	echo "Tên miền hoặc email chứa ký tự lạ (chỉ ghi tên miền, không kèm https://)." >&2
	exit 2 ;;
esac

umask 077
# hex vì mật khẩu Postgres đi vào URL; ký tự như / hay @ sẽ làm hỏng nó.
hex() { openssl rand -hex 24; }
pg=$(hex) minio=$(hex) restic=$(hex) key=$(openssl rand -base64 32)
version=$(git rev-parse --short HEAD)

sed -e "s|^API_DOMAIN=.*|API_DOMAIN=$1|" \
	-e "s|^FILES_DOMAIN=.*|FILES_DOMAIN=$2|" \
	-e "s|^ACME_EMAIL=.*|ACME_EMAIL=$3|" \
	-e "s|^HFOTO_VERSION=.*|HFOTO_VERSION=$version|" \
	-e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$pg|" \
	-e "s|^MINIO_ROOT_PASSWORD=.*|MINIO_ROOT_PASSWORD=$minio|" \
	-e "s|^STORAGE_SECRET_KEY=.*|STORAGE_SECRET_KEY=$key|" \
	-e "s|^RESTIC_PASSWORD=.*|RESTIC_PASSWORD=$restic|" \
	.env.example > .env.tmp
mv .env.tmp .env
echo "Đã tạo deploy/.env. Cất một bản vào trình quản lý mật khẩu NGAY BÂY GIỜ."
