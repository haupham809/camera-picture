# TN-02 — Đường cong tông màu

| | |
|---|---|
| Trạng thái | Chưa nhận |
| Nhánh | `feature/tone-curve` |
| Đợt | 2 |
| Migration được cấp | — |
| Vùng file chính | imaging/adjust, mobile/src/color, AdjustPanel |
| Pull request | — |

## Vì sao

Công cụ người dùng Lightroom tìm đầu tiên; hợp đồng preset đã chừa sẵn chỗ (`toneCurve`).

## Phạm vi

- Đường tổng và ba kênh R, G, B; nội suy đơn điệu để không gãy
- Cùng công thức ở Go, TypeScript và SkSL, đối chiếu bằng golden.json

## Xong khi

- [ ] Đường thẳng thì ảnh không đổi một bit
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
