# TM-07 — Kết nối Nikon thật qua Wi-Fi

| | |
|---|---|
| Trạng thái | Đang làm |
| Nhánh | `feature/nikon-ptpip` |
| Đợt | 1 |
| Migration được cấp | — |
| Vùng file chính | mobile/ios/CaptureSource (file mới), docs/adr |
| Pull request | — |

## Vì sao

Tính năng cốt lõi hiện chỉ chạy với máy ảnh giả. Tự viết PTP/IP không cần ai cấp phép và không vướng giới hạn USB của Apple (ADR 0003).

## Phạm vi

- PTP/IP trên TCP 15740: bắt tay hai kênh, phiên, giao dịch, sự kiện; tự viết từ đặc tả, KHÔNG chép từ libgphoto2 (LGPL)
- Tìm máy bằng Bonjour `_ptp._tcp` và nhập IP tay; ghép đôi có GUID bền
- Danh sách ảnh có phân trang, thumbnail, JPEG nhúng đọc từng phần, sự kiện ảnh mới
- Cài đúng giao thức `CameraBackend`; năng lực báo theo những gì máy thật sự hỗ trợ
- Máy ảnh PTP/IP giả lập để test, gồm rớt mạng, máy bận, gói bị cắt

## Xong khi

- [ ] Test chạy trên macOS không cần thiết bị
- [ ] Ghi rõ: CHƯA thử với máy Nikon thật cho tới khi có người thử
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
