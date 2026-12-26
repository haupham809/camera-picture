# TM-05 — Đóng gói và vận hành server

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `chore/production-deploy` |
| Đợt | 1 |
| Migration được cấp | — |
| Vùng file chính | deploy/ (mới), backend/Dockerfile (mới), cmd/api/main.go, .github/workflows, docs |
| Pull request | #21 |

## Vì sao

Chưa có cách nào chạy server cho người dùng thật.

## Phạm vi

- Dockerfile nhiều tầng, chạy không quyền root; compose production có TLS tự động, Postgres, MinIO
- `/healthz` (sống) tách khỏi `/readyz` (Postgres và kho file)
- Số đo dạng Prometheus trên cổng riêng, không lộ ra ngoài
- Script sao lưu VÀ khôi phục, có chạy thử khôi phục
- Từ chối khởi động ở chế độ production khi thiếu bí mật bắt buộc
- Sổ tay: triển khai, xoay khoá, sự cố, hạ phiên bản

## Xong khi

- [x] Dựng từ con số 0 bằng tài liệu và đăng ký được tài khoản
- [x] Khôi phục bản sao lưu sang cơ sở dữ liệu trống thành công
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-25

Quyết định:

- Một VPS, Docker Compose, Caddy. Hai tên miền: API và kho file. Kho file chỉ mở `GET`/`HEAD`/`PUT`
  trên bucket khi URL có chữ ký; API quản trị của MinIO trả 404 từ bên ngoài.
- `MINIO_PUBLIC_URL` tách khỏi `MINIO_ENDPOINT` vì host nằm trong chữ ký.
- `CLIENT_IP_HEADER=X-Real-IP`, Caddy ghi đè. Cổng API không mở ra máy chủ.
- Chỉ mở IPv4: Docker có thể chuyển tiếp IPv6 qua proxy riêng, làm mọi khách IPv6 chung một địa chỉ.
- Số đo tự viết, không thêm phụ thuộc Go.
- Sao lưu bằng restic và rclone, chạy trong container. `restore.sh` tự so số dòng và mã băm.
- `STORAGE_SECRET_KEY` **chưa xoay được**: chỉ có một khoá, không có công cụ mã hoá lại. Sổ tay
  ghi rõ cái giá khi đổi.

Đã thử trên máy Mac với Docker Desktop, chứng thư tự ký, theo đúng `docs/van-hanh.md`: dựng từ
số 0, cả bộ `itest.ts` qua Caddy, ZIP kéo dài 371 giây và SSE 380 giây không đứt, nâng cấp có
migration mới, hạ phiên bản, khôi phục sang máy trống và lên máy đang có dữ liệu, đổi mật khẩu
Postgres/MinIO/restic, Postgres chết.

Chưa kiểm chứng: Let's Encrypt và tên miền thật, máy chủ Linux thật (địa chỉ IP thật của khách),
kho sao lưu S3 bên ngoài, tải thật, ngưỡng cảnh báo, URL kho file trên iPhone thật.

Còn lại: xoay `STORAGE_SECRET_KEY`; tài khoản MinIO chỉ đủ quyền một bucket; WAL archiving.
