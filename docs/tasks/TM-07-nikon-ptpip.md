# TM-07 — Kết nối Nikon thật qua Wi-Fi

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/nikon-ptpip` |
| Đợt | 1 |
| Migration được cấp | — |
| Vùng file chính | mobile/ios/CaptureSource (file mới), docs/adr |
| Pull request | #22 |

## Vì sao

Tính năng cốt lõi hiện chỉ chạy với máy ảnh giả. Tự viết PTP/IP không cần ai cấp phép và không vướng giới hạn USB của Apple (ADR 0003).

## Phạm vi

- PTP/IP trên TCP 15740: bắt tay hai kênh, phiên, giao dịch, sự kiện; tự viết từ đặc tả, KHÔNG chép từ libgphoto2 (LGPL)
- Tìm máy bằng Bonjour `_ptp._tcp` và nhập IP tay; ghép đôi có GUID bền
- Danh sách ảnh có phân trang, thumbnail, JPEG nhúng đọc từng phần, sự kiện ảnh mới
- Cài đúng giao thức `CameraBackend`; năng lực báo theo những gì máy thật sự hỗ trợ
- Máy ảnh PTP/IP giả lập để test, gồm rớt mạng, máy bận, gói bị cắt

## Xong khi

- [x] Test chạy trên macOS không cần thiết bị
- [x] Ghi rõ: CHƯA thử với máy Nikon thật cho tới khi có người thử
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

**2026-12-27 — viết xong, CHƯA thử với máy Nikon thật nào.** Mọi kết quả là với máy ảnh giả của dự án.

Quyết định:

- Chỉ dùng thao tác PTP chuẩn và chỉ khi máy khai trong DeviceInfo. Không có mã riêng của Nikon, vì
  không tìm được tài liệu công khai cho chúng.
- Id ảnh = mã băm thân máy + khe thẻ + thư mục + tên file + giờ chụp. Có giờ chụp để ảnh sau khi
  format thẻ (máy đánh số lại) không ghi đè ảnh cũ trên máy chủ.
- RAW+JPEG và bản sao ở khe thẻ thứ hai chỉ hiện một ảnh, ưu tiên RAW. File đã báo lên app thì giữ id.
- Không nhận video. File trên 4 GB không tải được (offset 32 bit của `GetPartialObject`).
- Lần duyệt thẻ đầu đọc thông tin từng file, nên thẻ vài nghìn tấm mất nhiều giây; ảnh mới vẫn chen vào.
- GUID giữ trong UserDefaults: gỡ app là phải ghép đôi lại.

Chưa kiểm chứng: danh sách giả định ở cuối [docs/thu-may-anh.md](../thu-may-anh.md), nhất là việc thân máy
có đòi bước ghép đôi riêng hay không; quyền Mạng cục bộ bị từ chối (simulator không áp quyền này).

Sửa kèm: thay thẻ trong lúc MẤT KẾT NỐI thì `tetherController` từng tự nhập mọi ảnh trên thẻ mới, kể cả
của khách khác. Lộ ra khi thử trong simulator; nay chỉ nhận ảnh chụp từ sau tấm đầu tiên của buổi.
