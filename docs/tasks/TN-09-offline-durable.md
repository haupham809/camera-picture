# TN-09 — Chụp không mạng, không mất gì

| | |
|---|---|
| Trạng thái | Chưa nhận |
| Nhánh | `feature/offline-durable` |
| Đợt | 2 |
| Migration được cấp | — |
| Vùng file chính | mobile/src/state/sessionSync, uploadQueue, native lưu file |
| Pull request | — |

## Vì sao

Tiệc cưới hay mất sóng. Hàng đợi hiện nằm trong RAM: app bị iOS tắt là mất chỉnh sửa chưa gửi.

## Phạm vi

- Ghi hàng đợi chỉnh sửa, metadata và tải lên xuống đĩa
- Mở lại app thì gửi tiếp đúng thứ tự; đổi tài khoản không gửi nhầm

## Xong khi

- [ ] Tắt app giữa chừng rồi mở lại: không mất và không trùng
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
