# TN-01 — Khách chốt danh sách ảnh

| | |
|---|---|
| Trạng thái | Đang làm |
| Nhánh | `feature/final-selection` |
| Đợt | 1 |
| Migration được cấp | `0033_final_selection.sql` |
| Vùng file chính | backend/internal/gallery, SharePanel |
| Pull request | — |

## Vì sao

Việc nhiếp ảnh gia chờ nhất: khách chọn đúng số ảnh trong gói rồi bấm chốt, thay vì nhắn từng tên file qua Zalo.

## Phạm vi

- Đặt số ảnh được chọn cho mỗi link (ví dụ 30)
- Trang khách đếm số đã chọn, chốt kèm lời nhắn; sau khi chốt thì khoá
- Nhiếp ảnh gia nhận báo ngay, mở lại được, lọc ảnh đã chốt trong lưới và xuất đúng danh sách đó

## Xong khi

- [ ] Hai khách cùng chốt một lúc thì chỉ một bản được ghi
- [ ] Vượt số ảnh bị chặn ở server
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
