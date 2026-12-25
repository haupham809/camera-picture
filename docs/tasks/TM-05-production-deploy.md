# TM-05 — Đóng gói và vận hành server

| | |
|---|---|
| Trạng thái | Đang làm |
| Nhánh | `chore/production-deploy` |
| Đợt | 1 |
| Migration được cấp | — |
| Vùng file chính | deploy/ (mới), backend/Dockerfile (mới), cmd/api/main.go, .github/workflows, docs |
| Pull request | — |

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

- [ ] Dựng từ con số 0 bằng tài liệu và đăng ký được tài khoản
- [ ] Khôi phục bản sao lưu sang cơ sở dữ liệu trống thành công
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
