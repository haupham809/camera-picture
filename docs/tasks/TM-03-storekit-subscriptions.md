# TM-03 — Mua gói bằng StoreKit 2

| | |
|---|---|
| Trạng thái | Đang làm |
| Nhánh | `feature/storekit-subscriptions` |
| Đợt | 1 |
| Migration được cấp | `0032_billing_plans.sql` (chỉ khi cần) |
| Vùng file chính | mobile/ios/Store (mới), mobile/src/state/purchases.ts, StorageScreen, backend/internal/billing |
| Pull request | — |

## Vì sao

Chưa có đường thu tiền nào chạy trong app. Bán dịch vụ số ở Việt Nam phải qua IAP (ADR 0002).

## Phạm vi

- Module Swift StoreKit 2: lấy giá từ cửa hàng, mua, khôi phục, `Transaction.updates`, chỉ `finish` sau khi server xác nhận
- Màn hình gói: giá, chu kỳ, dung lượng nhận được, tự gia hạn, link điều khoản và quyền riêng tư, nút khôi phục và quản lý gói
- Server: gia hạn, hoàn tiền, hết hạn, ân hạn từ App Store Server Notifications
- File `.storekit` để thử trong Xcode không cần App Store Connect

## Xong khi

- [ ] Hoá đơn dùng lại hoặc của người khác bị từ chối
- [ ] Mất mạng sau khi trả tiền thì lần mở sau vẫn được cấp gói
- [ ] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
