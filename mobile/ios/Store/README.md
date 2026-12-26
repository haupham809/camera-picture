# Mua gói bằng StoreKit 2 (iOS)

| File | Việc |
|---|---|
| `PurchaseStore.swift` | Giá, mua, khôi phục, nghe `Transaction.updates`. Không phụ thuộc React |
| `StoreModule.swift`, `StoreModule.m` | Cầu nối React Native |
| `hfoto-test.storekit` | Cửa hàng giả để thử trong Xcode. **Giá trong đó là giá bịa** |
| `Store.podspec` | Đưa module vào app qua `pod install`, đã khai trong Podfile |

Phía JavaScript: `mobile/src/platform/purchases.ts` (cầu nối), `mobile/src/state/purchases.ts`
(mua, gửi hoá đơn, thử lại), `mobile/src/screens/PlansSection.tsx` (màn hình gói).

## Luật không được phá

1. **`finish` chỉ gọi sau khi máy chủ nhận hoá đơn.** Đóng sớm mà máy chủ hỏng thì StoreKit
   không giao lại: khách mất tiền mà không có dung lượng.
2. **`PurchaseStore.shared.start()` nằm trong AppDelegate**, không đợi JavaScript.
3. **Mua luôn kèm `appAccountToken` là id người dùng.** Đó là thứ khiến hoá đơn không dùng
   được cho tài khoản khác.
4. **Giá chỉ lấy từ cửa hàng lúc chạy.** Không ghi giá thật vào repo.

## Thử trên máy phát triển

1. Mở `CameraPicture.xcworkspace`, Product → Scheme → Edit Scheme → Run → Options →
   StoreKit Configuration, chọn `Store/hfoto-test.storekit`. Đừng commit thay đổi của scheme.
2. Mở file `.storekit` trong Xcode, Editor → Save Public Certificate, rồi đổi sang PEM:
   `openssl x509 -inform der -in StoreKitTestCertificate.cer -out storekit-test.pem`
3. Chạy server với `APPLE_ROOT_CERT_FILE=storekit-test.pem`, `APPLE_BUNDLE_ID=com.hfoto.app`,
   `APPLE_ENVIRONMENT=Xcode`. **Chỉ trên máy phát triển**: ai giữ khoá của chứng thư đó cũng
   ký được hoá đơn.

Thử hoàn tiền, gia hạn, Ask to Buy trong Debug → StoreKit → Manage Transactions. Xcode không
gọi webhook, nên ân hạn chỉ thử được bằng Sandbox thật.
