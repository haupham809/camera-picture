# Bảng việc

Mỗi việc một file. **Trạng thái nằm trong file của việc đó**, không nằm ở đây: nhiều
agent cùng sửa một bảng thì pull request nào cũng xung đột. Xem nhanh:

```bash
grep -H "^| Trạng thái\|^| Pull request" docs/tasks/T*.md
```

`TM` là việc để bán được app, `TN` là tính năng mới.

## Đợt 1

| Mã | Việc | Nhánh | Migration |
|---|---|---|---|
| [TM-01](TM-01-account-deletion.md) | Xoá tài khoản trong app | `feature/account-deletion` | 0035 |
| [TM-02](TM-02-native-sign-in.md) | Đăng nhập Apple và Google trên iOS | `feature/native-sign-in` | — |
| [TM-03](TM-03-storekit-subscriptions.md) | Mua gói bằng StoreKit 2 | `feature/storekit-subscriptions` | 0032 |
| [TM-04](TM-04-email-recovery.md) | Quên mật khẩu và xác minh email | `feature/email-recovery` | 0034 |
| [TM-05](TM-05-production-deploy.md) | Đóng gói và vận hành server | `chore/production-deploy` | — |
| [TM-06](TM-06-release-readiness.md) | Cấu hình phát hành và trang pháp lý | `fix/release-readiness` | — |
| [TM-07](TM-07-nikon-ptpip.md) | Kết nối Nikon thật qua Wi-Fi | `feature/nikon-ptpip` | — |
| [TN-01](TN-01-final-selection.md) | Khách chốt danh sách ảnh | `feature/final-selection` | 0033 |

## Đợt 2

| Mã | Việc | Nhánh | Migration |
|---|---|---|---|
| [TN-02](TN-02-tone-curve.md) | Đường cong tông màu | `feature/tone-curve` | — |
| [TN-03](TN-03-vignette-grain.md) | Tối góc và hạt phim | `feature/vignette-grain` | — |
| [TN-04](TN-04-export-recipes.md) | Công thức xuất nhiều bản | `feature/export-recipes` | 0044 |
| [TN-05](TN-05-studio-team.md) | Làm việc nhóm trong studio | `feature/studio-team` | 0045 |
| [TN-06](TN-06-clients.md) | Sổ khách hàng | `feature/clients` | 0046 |
| [TN-07](TN-07-album-branding.md) | Thương hiệu riêng cho album | `feature/album-branding` | 0047 |
| [TN-08](TN-08-session-stats.md) | Thống kê buổi chụp | `feature/session-stats` | — |
| [TN-09](TN-09-offline-durable.md) | Chụp không mạng, không mất gì | `feature/offline-durable` | — |
| [TN-10](TN-10-share-qr.md) | Mã QR cho link album | `feature/share-qr` | — |

Số `0036`–`0037` để trống (TN-11 đã dùng `0038` trước khi TN-04–07 được nhận). Dãy đã gộp: `0034`–`0035`, `0038`, `0043`–`0052`. Số migration mới tiếp theo là `0053`.

## Đợt 3

| Mã | Việc | Nhánh | Migration |
|---|---|---|---|
| [TM-08](TM-08-english.md) | Giao diện tiếng Anh | `feature/english` | — |
| [TM-09](TM-09-store-submission.md) | Hồ sơ App Store và TestFlight | `chore/store-submission` | — |

## Đợt 4 — tính năng nâng cao

| Mã | Việc | Nhánh | Migration |
|---|---|---|---|
| [TN-11](TN-11-live-album.md) | Album trực tiếp và trình chiếu cho khách | `feature/live-album` | 0038 |
| [TN-12](TN-12-leak-trace.md) | Dấu chìm truy vết rò rỉ ảnh | `feature/leak-trace` | — |
| [TN-13](TN-13-guest-insights.md) | Thấu hiểu khách xem ảnh | `feature/guest-insights` | 0043 |
| [TN-14](TN-14-provenance.md) | Chữ ký nguồn gốc ảnh | `feature/provenance` | — |

## Đợt 5 — thương mại hoá

| Mã | Việc | Nhánh | Migration |
|---|---|---|---|
| [TN-15](TN-15-album-layout.md) | Tự dàn trang album in | `feature/album-layout` | — |
| [TN-16](TN-16-reference-look.md) | Học look từ ảnh tham chiếu | `feature/reference-look` | — |
| [TN-17](TN-17-delivery-receipt.md) | Biên nhận giao ảnh có chữ ký khách | `feature/delivery-receipt` | 0048 |

## Đợt 6 — thương mại hoá trực tiếp

| Mã | Việc | Nhánh | Migration |
|---|---|---|---|
| [TN-18](TN-18-photo-orders.md) | Bán ảnh & đặt in cho khách | `feature/photo-orders` | 0049 |
| [TN-19](TN-19-studio-live.md) | Theo dõi buổi chụp trực tiếp cho thành viên studio | `feature/studio-live` | — |

## Đợt 7 — thương mại hoá trực tiếp

| Mã | Việc | Nhánh | Migration |
|---|---|---|---|
| [TN-20](TN-20-photo-payments.md) | Đối soát chuyển khoản cho đơn ảnh | `feature/photo-payments` | 0050 |
| [TN-21](TN-21-studio-presets.md) | Thư viện preset/LUT dùng chung trong studio | `feature/studio-presets` | 0051 |
| [TN-22](TN-22-booking-deposit.md) | Đặt lịch buổi chụp & cọc VietQR | `feature/booking-deposit` | 0052 |

## Nhận việc

1. `git fetch`, rồi xem nhánh của việc đã tồn tại chưa (`git branch -a`). Có rồi nghĩa là
   có người đang làm.
2. Tách nhánh từ `origin/develop` trong một worktree riêng. Không làm trong thư mục chính.
3. Đổi trạng thái trong file của việc: `Chưa nhận` → `Đang làm` → `Chờ duyệt` (kèm số PR) →
   `Xong`. Vướng thì ghi `Bị chặn: <vì sao>`.
4. Chỉ dùng số migration đã cấp. Hai nhánh cùng chọn một số là chuyện đã xảy ra. Số từ
   0017 tới 0029 dành cho các phiên khác.
5. Sửa ngoài vùng file chính thì giữ thật nhỏ: nhánh khác đang sửa cùng chỗ.

## Xong nghĩa là

- `gofmt`, `go vet`, test Go với Postgres và MinIO thật, không test nào bị bỏ qua
- `tsc` ở `mobile` và `preview`, `npm test`, `vite build`
- Sửa file Swift thì phải build được bằng `xcodebuild` cho simulator
- Dữ liệu của người khác luôn trả 404, có test
- Pull request vào `develop`, nói rõ phần **chưa** kiểm chứng
