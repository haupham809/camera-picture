# TN-05 — Làm việc nhóm trong studio

| | |
|---|---|
| Trạng thái | Chưa nhận |
| Nhánh | `feature/studio-team` |
| Đợt | 2 |
| Migration được cấp | `0035_studio_team.sql` |
| Vùng file chính | store, api (phân quyền), Cài đặt |
| Pull request | — |

## Vì sao

Studio trả tiền theo nhóm; đây là lý do lên gói cao hơn.

## Phạm vi

- Mời bằng link, vai trò chủ, chỉnh ảnh, chỉ xem
- Quyền kiểm ở MỘT chỗ dùng chung
- Người ngoài nhóm vẫn nhận 404 như cũ

## Xong khi

- [ ] Test từng route với từng vai trò
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
