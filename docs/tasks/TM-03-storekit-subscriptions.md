# TM-03 — Mua gói bằng StoreKit 2

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/storekit-subscriptions` |
| Đợt | 1 |
| Migration được cấp | `0032_billing_plans.sql` (chỉ khi cần) |
| Vùng file chính | mobile/ios/Store (mới), mobile/src/state/purchases.ts, StorageScreen, backend/internal/billing |
| Pull request | #24 |

## Vì sao

Chưa có đường thu tiền nào chạy trong app. Bán dịch vụ số ở Việt Nam phải qua IAP (ADR 0002).

## Phạm vi

- Module Swift StoreKit 2: lấy giá từ cửa hàng, mua, khôi phục, `Transaction.updates`, chỉ `finish` sau khi server xác nhận
- Màn hình gói: giá, chu kỳ, dung lượng nhận được, tự gia hạn, link điều khoản và quyền riêng tư, nút khôi phục và quản lý gói
- Server: gia hạn, hoàn tiền, hết hạn, ân hạn từ App Store Server Notifications
- File `.storekit` để thử trong Xcode không cần App Store Connect

## Xong khi

- [x] Hoá đơn dùng lại hoặc của người khác bị từ chối
- [x] Mất mạng sau khi trả tiền thì lần mở sau vẫn được cấp gói
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

**Quyết định**

- Hoá đơn gắn với id người dùng qua `appAccountToken`. Mua ngoài app (không có mã) thì tài
  khoản đầu tiên gửi hoá đơn nhận gói. Mã của tài khoản đã xoá thì coi như không có.
- Trong một nhóm thuê bao chỉ tính MỘT gói. Trước đó hai mã thuê bao của cùng nhóm bị cộng.
- Mỗi thuê bao giữ mốc bắt đầu kỳ và mốc ký: kỳ mới thắng, cùng kỳ thì bản ký sau thắng.
  Trước đó người đã hoàn tiền gửi lại hoá đơn cũ là có lại dung lượng.
- Mua lại bằng tài khoản hfoto khác trên cùng Apple ID thì gói chuyển sang người vừa trả tiền,
  vì Apple giữ nguyên mã thuê bao. Khi gói cũ còn hạn thì app chặn trước lúc trừ tiền.
- Chứng thư phải mang dấu App Store của Apple, không chỉ bắt nguồn từ gốc của Apple.
- App hỏi máy chủ trước khi trừ tiền; chưa xác minh được hoá đơn thì không bán.
- Hết gói không xoá gì: chỉ ngừng nhận ảnh mới khi vượt mức, và app nói rõ điều đó.

**Đã kiểm**

- StoreKitTest trên simulator iOS 27.3: giá, mua, chờ duyệt, gia hạn, nâng gói, hoàn tiền.
- App thật trên simulator với cửa hàng giả của Xcode và server thật: mua, nâng, hạ gói, và bị
  từ chối khi dùng tài khoản hfoto khác.

**Chưa kiểm**

- Chưa mua lần nào qua Sandbox của Apple, chưa nhận webhook thật, chưa chạy trên máy thật.
- Ân hạn, chia sẻ gia đình và thứ tự thông báo mới kiểm bằng dữ liệu tự ký theo tài liệu Apple.
- Bảng gói mới xem trên trình duyệt; trang Quản lý gói và hộp khôi phục của Apple chưa mở thử.
- Link điều khoản và quyền riêng tư cần TM-06 (`/legal/terms`, `/legal/privacy`).

**Chủ dự án phải làm ở App Store Connect**

1. Ký Paid Apps Agreement, khai thuế và ngân hàng.
2. Tạo MỘT subscription group với ba gói `storage_100gb_monthly`, `storage_1tb_monthly`,
   `storage_2tb_monthly`, kỳ một tháng, xếp hạng 2 TB trên cùng; đặt giá, tên tiếng Việt, ảnh
   chụp để duyệt.
3. Chưa bật Family Sharing (mỗi thành viên nhận đủ dung lượng, và bật rồi không tắt được) và
   chưa đặt giá ưu đãi đầu kỳ (màn hình gói chưa hiện giá đó).
4. Bật Billing Grace Period.
5. Đặt App Store Server Notifications **V2** trỏ tới `https://<server>/v1/billing/apple/notifications`.
6. Trên server: `APPLE_ROOT_CERT_FILE` (Apple Root CA - G3, dạng PEM), `APPLE_BUNDLE_ID`,
   `APPLE_ENVIRONMENT=Production`, và `APPLE_SANDBOX_USER_IDS` gồm tài khoản đưa cho App Review.
7. Mua thử bằng tài khoản Sandbox trên máy thật trước khi nộp.
