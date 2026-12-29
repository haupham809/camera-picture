# Sổ tay vận hành server

Một máy chủ, Docker Compose, bốn container: **Caddy** (TLS tự động) → **API** → **Postgres**
và **MinIO**. Mọi lệnh dưới đây chạy trong thư mục `deploy/` trên máy chủ.

```
điện thoại, khách ──443──> Caddy ──> api:8080        api.example.com
                             └─────> minio:9000      files.example.com (chỉ URL đã ký)
```

Một máy chủ nghĩa là **không có dự phòng**: máy hỏng thì dịch vụ dừng cho tới khi khôi phục
xong từ bản sao lưu. Đủ để bắt đầu, và là lý do phần sao lưu không được bỏ qua.

## 1. Triển khai lần đầu

Cần:

- Máy Linux có Docker Engine và Compose v2, `git`, `openssl`. RAM từ 4 GB: xuất ảnh giải mã
  JPEG lớn trong bộ nhớ. Đĩa ít nhất **gấp ba** dung lượng ảnh dự kiến nếu sao lưu ngay trên
  máy (ảnh, vùng đệm sao lưu, kho sao lưu).
- Hai tên miền có bản ghi **A** trỏ về máy chủ. **Đừng tạo bản ghi AAAA**: Caddy chỉ mở IPv4,
  lý do ở `compose.yml`.
- Tường lửa chỉ mở 80, 443 (cả TCP và UDP) và SSH. Lưu ý cổng do Docker mở **đi vòng qua
  `ufw`**; bộ compose này chỉ mở 80/443 ra ngoài, đừng thêm `ports:` cho dịch vụ khác.

```bash
git clone https://github.com/haupham809/camera-picture.git hfoto && cd hfoto/deploy
./init-env.sh api.example.com files.example.com ban@example.com
```

**Cất `deploy/.env` vào trình quản lý mật khẩu ngay.** File đó không nằm trong bản sao lưu.
Mất `RESTIC_PASSWORD` là mất mọi bản sao lưu; mất `STORAGE_SECRET_KEY` thì xem [mục 5](#5-khoá-và-mật-khẩu).

Điền thêm các mục tuỳ chọn trong `.env` (đăng nhập Apple/Google, Drive, hoá đơn App Store), rồi:

```bash
docker compose build
docker compose up -d --wait
curl https://api.example.com/readyz        # ready
```

Lần đầu Caddy mất vài chục giây để xin chứng thư. Kiểm tra bằng cách đăng ký một tài khoản
trên app, tải một ảnh lên và mở một album bằng điện thoại **dùng mạng di động**, không phải
Wi-Fi của máy chủ: đó là cách duy nhất chắc rằng `files.example.com` mở được từ bên ngoài.

Địa chỉ API được đóng vào app lúc build, nên app phải build với `https://api.example.com`.

### Server không chịu khởi động

`APP_ENV=production` làm server từ chối chạy khi cấu hình thiếu hoặc yếu, và kể mọi lỗi một
lần: `docker compose logs api`. Những thứ bị từ chối: thiếu Postgres hoặc kho file, mật khẩu
ngắn hay là mật khẩu mẫu trong repo, `STORAGE_SECRET_KEY` sai cỡ hoặc không ngẫu nhiên, địa
chỉ công khai không phải `https`, thiếu `CLIENT_IP_HEADER`.

### Chạy thử trên máy phát triển

```bash
./smoke-test.sh
```

Script dựng cả bộ với chứng thư tự ký, đi một vòng như người dùng, sao lưu, xoá sạch, khôi
phục, rồi tự dọn. Nó từ chối chạy khi đã có `deploy/.env`. CI chạy đúng script này.

## 2. Sao lưu

```bash
./backup.sh
```

Chạy khi app đang hoạt động. Mỗi bản gồm dump Postgres và mọi object trong kho file, ghi vào
kho [restic](https://restic.net): **luôn mã hoá**, phần không đổi chỉ lưu một lần, giữ 7 ngày,
4 tuần, 6 tháng (đổi bằng `BACKUP_KEEP_*`).

**Sao lưu nằm cùng máy thì chưa phải sao lưu.** Trước khi có khách thật, trỏ kho ra ngoài
bằng một bucket S3 ở nhà cung cấp khác:

```
RESTIC_REPOSITORY=s3:https://s3.example.com/ten-bucket
BACKUP_S3_ACCESS_KEY=...
BACKUP_S3_SECRET_KEY=...
```

Chạy mỗi đêm bằng cron của người dùng có quyền Docker:

```cron
15 3 * * * cd /home/deploy/hfoto/deploy && ./backup.sh >> backups.log 2>&1 || echo "hfoto: sao luu HONG"
```

Cron gửi dòng `HONG` qua email nếu máy có cài gửi thư. Chắc hơn là dùng một dịch vụ kiểu
"dead man's switch": nó báo cả khi cron không chạy.

Xem các bản đang có: `docker compose run --rm restic snapshots`.

Người dùng xoá ảnh hay xoá tài khoản thì dữ liệu của họ **vẫn còn trong bản sao lưu cũ** cho
tới khi bản đó hết hạn giữ, tối đa khoảng 6 tháng. Chính sách quyền riêng tư phải nói đúng điều này.

## 3. Khôi phục

`restore.sh` chỉ ghi vào database trống và **tự kiểm** trước khi báo xong: số dòng của từng
bảng và mã băm của từng file phải khớp bản sao lưu. Diễn tập ba tháng một lần trên máy khác.

### Sang máy mới

1. Làm mục 1 tới hết bước `git clone`. **Không** chạy `init-env.sh`.
2. Chép `.env` cũ từ trình quản lý mật khẩu vào `deploy/.env`, rồi `chmod 600 .env`. Lấy đúng
   mã nguồn của bản đó: `git switch --detach <HFOTO_VERSION trong .env>`.
3. Kho sao lưu nằm trong thư mục thì chép thư mục đó vào `deploy/backups/`.
4. Chạy:

```bash
docker compose build
./restore.sh               # bản mới nhất; hoặc ./restore.sh <mã snapshot>
docker compose up -d --wait
```

5. Trỏ DNS sang máy mới.

Nếu script báo `STORAGE_SECRET_KEY` khác khoá lúc sao lưu thì hãy dừng lại tìm khoá cũ, đừng
bỏ qua.

### Khôi phục lên máy đang có dữ liệu

Đổi tên database hiện tại thay vì xoá, để còn quay lại được:

```bash
docker compose stop api
docker compose exec postgres psql -U hfoto -d postgres \
  -c 'ALTER DATABASE hfoto RENAME TO hfoto_cu' -c 'CREATE DATABASE hfoto'
./restore.sh <mã snapshot>
docker compose up -d --wait
```

Object trong kho file chỉ được thêm và ghi đè, không bị xoá, nên những file tải lên sau bản
sao lưu nằm lại mà không ai dùng: tốn đĩa, không gây lỗi. Khi đã chắc chắn:
`docker compose exec postgres psql -U hfoto -d postgres -c 'DROP DATABASE hfoto_cu'`.

## 4. Nâng cấp và hạ phiên bản

```bash
./backup.sh
git fetch && git switch --detach <commit hoặc tag>
sed -i "s/^HFOTO_VERSION=.*/HFOTO_VERSION=$(git rev-parse --short HEAD)/" .env
docker compose build api
docker compose up -d --wait
```

API vắng mặt vài giây; Caddy giữ request mới lại chờ (tối đa 20 giây) thay vì trả lỗi. SSE
đứt và app tự nối lại. Khách đang tải ZIP dài hơn 20 giây sẽ bị ngắt và phải tải lại, nên
hãy nâng cấp lúc vắng.

Migration tự chạy lúc khởi động, mỗi file trong một giao dịch. Hỏng thì file đó được hoàn
tác và server không lên; đọc `docker compose logs api` rồi hạ phiên bản.

### Hạ phiên bản

Migration **chỉ đi tới, không có đường lùi**. Bản cũ bỏ qua những migration nó không biết,
nên có hạ được chỉ bằng đổi image hay không là tuỳ migration đã thêm gì:

```bash
git diff --stat <bản cũ> <bản mới> -- backend/migrations
```

| Khác biệt | Cách làm |
|---|---|
| Không có migration mới | Đổi image |
| Chỉ thêm bảng, thêm cột có mặc định hoặc cho phép NULL | Đổi image; dữ liệu mới nằm yên |
| Xoá, đổi tên, đổi kiểu, thêm ràng buộc | Đổi image **và** khôi phục bản sao lưu trước nâng cấp. Mất mọi thứ ghi sau đó |

Đổi image, dùng lại image cũ còn trên máy:

```bash
docker image ls hfoto-api
git switch --detach <bản cũ>
sed -i "s/^HFOTO_VERSION=.*/HFOTO_VERSION=<bản cũ>/" .env
docker compose up -d --wait
```

Vì vậy đừng xoá image ngay sau khi nâng cấp, và đừng chạy `docker system prune -a`.

Nâng Postgres lên phiên bản chính mới (16 → 17) **không** làm bằng cách đổi tag: định dạng
đĩa khác nhau. Sao lưu, dựng volume mới, rồi khôi phục.

## 5. Khoá và mật khẩu

| | Mất thì sao | Đổi được không |
|---|---|---|
| `STORAGE_SECRET_KEY` | Mọi liên kết Drive và TOTP không giải mã được nữa | **Chưa hỗ trợ**, xem dưới |
| `RECEIPT_KEY` | Biên nhận giao ảnh cũ không kiểm/ra PDF được nếu cũng mất khoá trong `RECEIPT_KEY_PREVIOUS` | Được: chuyển khoá cũ vào `RECEIPT_KEY_PREVIOUS` rồi thay `RECEIPT_KEY`, xem `docs/delivery-receipt.md` |
| `RESTIC_PASSWORD` | Mất toàn bộ bản sao lưu | Có |
| `POSTGRES_PASSWORD` | Đặt lại được từ trong container | Có |
| `MINIO_ROOT_PASSWORD` | Đặt lại được bằng `.env` | Có |

**`STORAGE_SECRET_KEY` hiện không xoay được.** Server chỉ biết một khoá, và không có công cụ
mã hoá lại dữ liệu cũ. Đổi khoá nghĩa là chấp nhận: người dùng Drive phải liên kết lại, và
người đã bật xác thực hai lớp **không đăng nhập bằng mật khẩu được** cho tới khi TOTP của họ bị
xoá. Chỉ đổi khi khoá đã lộ hoặc đã mất:

```bash
# 1. Đặt khoá mới (openssl rand -base64 32) vào .env
# 2. Tắt TOTP của mọi người, vì bí mật cũ không đọc được nữa:
docker compose exec postgres psql -U hfoto -c 'DELETE FROM auth_totp'
# 3. Khởi động lại
docker compose up -d --wait
# 4. Báo người dùng bật lại xác thực hai lớp và liên kết lại Drive
```

Khoá **lộ** cùng với database thì làm thêm: tạo lại client secret ở Google Cloud để vô hiệu
hoá các refresh token cũ, vì kẻ cầm bản sao database cũ vẫn giải mã được chúng.

Mật khẩu Postgres (biến môi trường chỉ có tác dụng ở lần khởi tạo đầu, nên phải đổi cả hai nơi):

```bash
docker compose exec postgres psql -U hfoto -c '\password hfoto'
# sửa POSTGRES_PASSWORD trong .env, dùng: openssl rand -hex 24
docker compose up -d --wait
```

MinIO: sửa `MINIO_ROOT_PASSWORD` trong `.env` rồi `docker compose up -d --wait`. URL ảnh đã
cấp hỏng ngay, nên ai đang mở album phải tải lại trang.

Restic: `docker compose run --rm restic key passwd`, rồi sửa `RESTIC_PASSWORD` trong `.env`.

## 6. Theo dõi

| | |
|---|---|
| `https://api.example.com/healthz` | Tiến trình còn sống |
| `https://api.example.com/readyz` | Postgres và kho file trả lời. Kết quả giữ 5 giây. Hỏng gì thì xem log, trang này cố ý không nói |
| `http://127.0.0.1:9090/metrics` | Số đo Prometheus, chỉ mở trên chính máy chủ |

Đặt một dịch vụ kiểm tra **từ bên ngoài** gọi `/readyz` mỗi phút. Đó là cảnh báo quan trọng nhất.

Số đo đáng đặt cảnh báo:

| Số đo | Ngưỡng gợi ý (chưa hiệu chỉnh với tải thật) |
|---|---|
| `hfoto_http_requests_total{status=~"5.."}` | Trên 1% trong 5 phút |
| `hfoto_http_request_duration_seconds` | p95 trên 2 giây. Bỏ các route `/events` và `/download`: chúng vốn dài |
| `hfoto_queue_oldest_seconds{status="queued"}` | Trên 600: worker đứng hoặc quá tải |
| `hfoto_queue_scrape_ok` | Bằng 0 |
| `hfoto_db_acquire_waits_total` | Tăng đều: thiếu kết nối Postgres |

Đĩa đầy không có trong số đo: theo dõi `df -h` ở cấp máy chủ, cảnh báo ở 80%.

Log: `docker compose logs -f api`. Mỗi request một dòng JSON với **mẫu** route, không có đường
dẫn thật, token, email hay địa chỉ IP. Phản hồi mang `X-Request-Id`; người dùng gửi mã đó là
tìm được đúng dòng log. Log lỗi của Caddy có địa chỉ IP nhưng đã bỏ đường dẫn. Đừng bật access
log của Caddy: đường dẫn album chứa token.

## 7. Khi có sự cố

Luôn bắt đầu bằng ba lệnh, và **chép log ra trước khi khởi động lại bất cứ thứ gì**:

```bash
docker compose ps -a
docker compose logs --since 30m > /tmp/su-co-$(date +%F-%H%M).log
df -h && free -h
```

| Triệu chứng | Kiểm tra | Xử lý |
|---|---|---|
| App và album đều không vào được | `docker compose logs caddy`: lỗi chứng thư? DNS còn trỏ đúng? | Cổng 80 và 443 phải mở từ Internet thì mới gia hạn được chứng thư |
| `/healthz` tốt, `/readyz` 503 | `docker compose logs api \| grep "phụ thuộc"` nói thứ nào hỏng | Sửa thứ đó. Khởi động lại API không giúp gì |
| 502 từ Caddy | `docker compose logs api`: từ chối khởi động? migration lỗi? | Sửa `.env`, hoặc hạ phiên bản |
| Đăng nhập được nhưng ảnh không hiện | Mở một URL ảnh trên điện thoại. 403 `SignatureDoesNotMatch`: tên miền không khớp `FILES_DOMAIN`, hoặc có proxy khác đổi Host | Sửa DNS, `.env` |
| Ai cũng bị báo "thử quá nhiều lần" | Có CDN hay proxy đứng trước Caddy: mọi người chung một địa chỉ | Bỏ proxy đó, hoặc cấu hình `trusted_proxies` trong Caddyfile và đổi `{remote_host}` thành `{client_ip}` |
| Xuất ảnh đứng yên | `hfoto_queue_oldest_seconds`, log có `export:` | Khởi động lại API; việc dở tự quay lại hàng đợi |
| Đĩa đầy | `docker system df`, `du -sh backups` | Giảm `BACKUP_KEEP_*` rồi chạy lại backup; `docker builder prune`. **Không** xoá volume |
| `backup.sh` báo đang có lượt khác | Lượt trước bị giết giữa chừng | `rmdir` thư mục mà nó in ra; còn báo khoá thì `docker compose run --rm restic unlock` |

**Nghi bị xâm nhập:** ngắt mạng trước (`docker compose stop caddy`), giữ nguyên máy để điều
tra, dựng máy mới từ bản sao lưu với **mọi** bí mật mới, và đăng xuất tất cả:
`docker compose exec postgres psql -U hfoto -c 'DELETE FROM sessions_auth'`. Lộ dữ liệu cá nhân
kéo theo nghĩa vụ thông báo có thời hạn; hỏi luật sư ngay trong ngày đầu.

Sau mỗi sự cố, ghi lại: lúc nào, ai thấy trước (người dùng hay cảnh báo), nguyên nhân, và một
việc cụ thể để lần sau biết sớm hơn.

## 8. Giới hạn đã biết

- Một máy chủ, không có dự phòng. Số lượt đoán sai mật khẩu đếm trong RAM của API, nên khởi
  động lại là đếm lại từ đầu.
- API dùng tài khoản gốc của MinIO, chưa có tài khoản riêng chỉ đủ quyền trên một bucket.
- Sao lưu theo đêm: hỏng máy có thể mất tới một ngày dữ liệu. Chưa có WAL archiving.
- `backup.sh` chép kho file ra vùng đệm trước khi ghi vào restic, nên tốn thêm một lần dung
  lượng ảnh trên đĩa.
