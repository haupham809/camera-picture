# Báo cáo doanh thu & kinh doanh studio (TN-23)

Báo cáo tổng hợp số liệu của một studio từ ba nguồn đã có: đơn ảnh & dòng đơn
(TN-18, `photo_orders`/`photo_order_items`), đối soát chuyển khoản (TN-20,
`paid_amount` trên đơn và `photo_payments`) và đặt lịch cọc (TN-22,
`booking_requests`). Chỉ **chủ studio** xem được. Không có bảng mới, không
migration, không thêm dependency.

> **Giới hạn trung thực.** Đây là báo cáo quản trị nội bộ, **không phải kế toán
> chính thức** và không dùng để kê khai thuế. Số liệu chỉ phản ánh những gì studio
> đã ghi trong app: **chưa có thuế, phí ngân hàng/cổng thanh toán, hoàn tiền/đảo
> chi, chiết khấu, tiền mặt hay chuyển khoản ngoài luồng**. App không kết nối ngân
> hàng; "đã thu" nghĩa là đơn đã được studio xác nhận nhận tiền hoặc đã khớp đối
> soát (TN-20), không phải bằng chứng ngân hàng. Mọi mốc thời gian và gom nhóm
> dùng **UTC**.

## Bộ lọc thời gian

`GET /v1/studios/{studioID}/reports` và `.../reports.csv` nhận cùng bộ lọc:

| Tham số | Ý nghĩa |
|---|---|
| `from` | Đầu kỳ, **tính vào** (nửa mở `[from, to)`). RFC3339 (mọi múi giờ, đổi về UTC) hoặc ngày `YYYY-MM-DD` (= 00:00 UTC ngày đó). Thiếu: 30 ngày trước `to`. |
| `to` | Cuối kỳ, **không tính vào**. RFC3339 hoặc `YYYY-MM-DD`. Ngày ở `to` được hiểu là **hết ngày đó theo UTC** (tức 00:00 UTC ngày kế tiếp), nên `from=2026-12-01&to=2026-12-31` gồm trọn tháng 12 UTC. Thiếu: thời điểm hiện tại (UTC). |
| `groupBy` | `day` (mặc định) hoặc `month`; gom theo ngày `YYYY-MM-DD` / tháng `YYYY-MM` UTC. |

- `from` phải ≤ `to`; `from == to` hợp lệ và cho báo cáo rỗng (0 bucket).
- Kỳ dài tối đa **366 ngày**; dài hơn hoặc sai định dạng trả `400 invalid_input`.
- Theo giờ Việt Nam (UTC+7), một ngày UTC bắt đầu lúc 07:00 sáng: đơn tạo lúc
  23:00 ngày 31/12 giờ Việt Nam rơi vào bucket `2026-12-31` UTC. App chọn khoảng
  nhanh (tháng này/tháng trước/quý) theo **ngày UTC** để khớp với máy chủ.
- Bucket không có số liệu vẫn được trả về với mọi giá trị 0 để vẽ biểu đồ liền mạch.

## Định nghĩa chỉ số

Mọi số tiền là số nguyên **VND**. Đơn ảnh có `status = cancelled` bị loại khỏi
**mọi** số liệu (kể cả đơn đã trả tiền rồi mới huỷ). "Đơn còn mở" là
`pending`/`confirmed`/`preparing` (chưa giao, chưa huỷ) — cùng định nghĩa "còn
chờ thanh toán" của TN-20.

### Doanh thu đã thu (`summary.revenueReceived`, `revenueOrders`)

- Gồm các đơn **không huỷ** có `paid = true` và `paid_at` nằm trong kỳ (thời điểm
  studio ghi nhận đã nhận tiền, không phải lúc khách chuyển).
- Số tiền của mỗi đơn là `paid_amount` nếu có (số tiền **thực nhận** do đối soát
  TN-20 ghi vào đơn, có thể lớn hơn tổng đơn) hoặc `total` nếu studio tự xác nhận
  thủ công (`paid_amount` NULL).
- **Không đếm trùng**: doanh thu lấy từ chính đơn, mỗi đơn đúng một lần; ràng buộc
  `photo_payments_one_per_order` bảo đảm một đơn không nhận hai giao dịch khớp.
  Giao dịch `unmatched`/`ambiguous`/`underpaid`/`duplicate` (kể cả dòng trùng nghi
  ngờ do nhập lại sao kê) không bao giờ được cộng vào doanh thu. Nhập lại sao kê
  hay gọi webhook lặp lại không làm đổi số vì không đổi đơn/giao dịch khớp.
- Đơn được ghi nhận đã nhận tiền rồi mới huỷ **không** được tính là doanh thu (app
  chưa theo dõi hoàn tiền).

### Đơn tạo mới (`summary.newOrders`, `newOrderValue`, `avgOrderValue`)

- Đơn **không huỷ** có `created_at` trong kỳ: số đơn, tổng `total` lúc khách đặt.
- `avgOrderValue = round(newOrderValue / newOrders)` (làm tròn nửa lên tới đồng);
  `0` khi không có đơn.

### Đơn chưa thu & còn nợ (`summary.unpaidOrders`, `unpaidNotPaid`, `unpaidPartial`, `amountDue`)

- Xét đơn **còn mở** (`pending`/`confirmed`/`preparing`) **tạo trong kỳ**.
- `unpaidNotPaid`: chưa trả (`paid = false`) — còn nợ `total`.
- `unpaidPartial`: đã nhận tiền nhưng thiếu (`paid = true` và số tiền thực nhận
  `< total`, ví dụ giao dịch lệch thiếu được studio gắn thủ công) — còn nợ
  `total − paid_amount`.
- `unpaidOrders = unpaidNotPaid + unpaidPartial`; `amountDue` = tổng còn nợ.
- Đơn đã giao (`delivered`) hoặc đã huỷ không nằm trong công nợ, kể cả khi chưa
  đánh dấu đã nhận tiền.

### Đặt lịch & cọc (`bookings`, `summary.deposits*`, `bookingExpectedRemaining`)

| Chỉ số | Định nghĩa |
|---|---|
| `bookings.byStatus` | Yêu cầu đặt lịch `created_at` trong kỳ, đếm theo trạng thái `pending`/`confirmed`/`completed`/`cancelled` và `total`. |
| `bookings.deposits` (`summary.depositsReceived`, `depositsCount`) | Yêu cầu **không huỷ**, `deposit_paid = true`, `deposit_paid_at` trong kỳ: số cọc đã nhận (`deposit_vnd` chụp lúc khách gửi) và số yêu cầu. Xác nhận cọc là thao tác thủ công của studio — app không tự đối soát ngân hàng cho booking. |
| `bookings.expectedRemaining` | Yêu cầu **còn mở** (`pending`/`confirmed`) tạo trong kỳ: tổng `price − (đã nhận cọc ? deposit : 0)` của gói (bản chụp trong yêu cầu). Yêu cầu đã huỷ/hoàn tất không tính. |
| `summary.bookingRequests` | Tổng yêu cầu tạo trong kỳ (mọi trạng thái). |

Cọc đã nhận tính theo `deposit_paid_at`, còn số yêu cầu/giá trị dự kiến tính theo
`created_at` — cùng nguyên tắc "tiền vào theo ngày nhận, đơn/việc theo ngày tạo"
như phần đơn ảnh.

### Breakdown (theo bản chụp trong đơn/yêu cầu)

- `bySize`: các dòng **in** (`kind = print`) của đơn không huỷ **tạo trong kỳ**,
  gom theo `(size_key, size_label, width_mm, height_mm)` đã chụp vào dòng đơn —
  studio sửa tên/giá cỡ in sau đó không đổi báo cáo cũ; hai nhãn khác nhau của
  cùng một mã cỡ là hai dòng. Gồm `quantity` và `amount` (tổng `line_total`).
- `byService`: cùng các đơn đó gom theo `kind` (`print` = Bản in, `digital` = Bản
  số).
- `byPackage`: yêu cầu đặt lịch **không huỷ tạo trong kỳ** gom theo `package_name`
  chụp trong yêu cầu: số yêu cầu và tổng giá gói (`price_vnd`). Gói bị xoá/đổi
  tên sau đó không ảnh hưởng; hai gói trùng tên được gộp chung.
- Mọi bảng sắp xếp theo số tiền giảm dần rồi tới khoá/tên để kết quả ổn định.

### Dòng thời gian (`series`)

Mỗi bucket (ngày/tháng UTC) gồm: `revenue`, `revenueOrders` (đơn nhận tiền theo
`paid_at`), `newOrders`, `newOrderValue` (đơn tạo theo `created_at`), `deposits`,
`depositCount` (cọc nhận theo `deposit_paid_at`).

## Ví dụ JSON

```json
{
  "from": "2026-12-01T00:00:00Z",
  "to": "2027-01-01T00:00:00Z",
  "groupBy": "month",
  "timezone": "UTC",
  "currency": "VND",
  "generatedAt": "2027-01-02T03:00:00Z",
  "summary": {
    "revenueReceived": 235000,
    "revenueOrders": 4,
    "newOrders": 6,
    "newOrderValue": 410000,
    "avgOrderValue": 68333,
    "unpaidOrders": 4,
    "unpaidNotPaid": 2,
    "unpaidPartial": 2,
    "amountDue": 155000,
    "depositsCount": 3,
    "depositsReceived": 1600000,
    "bookingExpectedRemaining": 5500000,
    "bookingRequests": 5
  },
  "series": [
    {
      "bucket": "2026-12",
      "revenue": 235000,
      "revenueOrders": 4,
      "newOrders": 6,
      "newOrderValue": 410000,
      "deposits": 1600000,
      "depositCount": 3
    }
  ],
  "bookings": {
    "byStatus": { "pending": 2, "confirmed": 1, "completed": 1, "cancelled": 1, "total": 5 },
    "deposits": { "count": 3, "amount": 1600000 },
    "expectedRemaining": 5500000
  },
  "bySize": [
    { "key": "13x18", "label": "13×18 cm", "widthMm": 130, "heightMm": 180, "quantity": 5, "amount": 125000 }
  ],
  "byService": [
    { "kind": "print", "quantity": 12, "amount": 230000 },
    { "kind": "digital", "quantity": 4, "amount": 180000 }
  ],
  "byPackage": [
    { "name": "Cưới căn bản", "requests": 2, "value": 5000000 }
  ]
}
```

Báo cáo **không chứa** tên, email hay số điện thoại khách: chỉ số tổng hợp,
không có danh sách đơn hay top khách.

## CSV

Cùng bộ lọc, `GET /v1/studios/{studioID}/reports.csv`:

- UTF-8 **có BOM**, dấu phẩy, một dòng tiêu đề `Nhóm,Mục,Kỳ,Số lượng,Số tiền (VND)`
  (tiếng Việt cho Excel tiếng Việt).
- Số tiền là **số nguyên VND không dấu phân cách nghìn** (`235000`) để Excel mọi
  miền đọc thành số, không nhầm dấu chấm/dấu phẩy thập phân.
- Các nhóm dòng: `Tổng quan`, `Đặt lịch` (đếm theo trạng thái), `Theo ngày` /
  `Theo tháng` (doanh thu, đơn tạo mới, cọc đã nhận từng kỳ), `Theo cỡ in`,
  `Theo dịch vụ`, `Theo gói`. Ô chứa dấu phẩy/nháy được bọc theo chuẩn CSV.
- `Content-Disposition: attachment; filename="bao-cao-doanh-thu-<from>-<to>.csv"`.

```csv
﻿Nhóm,Mục,Kỳ,Số lượng,Số tiền (VND)
Tổng quan,Doanh thu đã thu,,4,235000
Tổng quan,Đơn tạo mới,,6,410000
...
Theo tháng,Doanh thu đã thu,2026-12,4,235000
Theo cỡ in,13×18 cm,,5,125000
Theo gói,Cưới căn bản,,2,5000000
```

## API và quyền

| Method | Đường dẫn | Quyền | Ghi chú |
|---|---|---|---|
| GET | `/v1/studios/{studioID}/reports` | chủ studio | `studioID` là `studioOwnerId` (tài khoản chủ studio, lấy từ `GET /v1/studio`); JSON như trên. |
| GET | `/v1/studios/{studioID}/reports.csv` | chủ studio | Cùng bộ lọc, tải CSV. |

- Xác thực bắt buộc (`401 unauthorized`). Quyền đi qua lớp `authz` studio với hành
  động mới **`finance_read`** (`ActionFinanceRead`): chỉ `owner` được phép.
- **Editor và viewer** là thành viên thật nhưng không phải chủ → `403 forbidden`.
- **Người ngoài** studio (hoặc `studioID` không tồn tại / sai định dạng) →
  `404 not_found` như tài nguyên không có; không lộ studio có dữ liệu hay không.
- Máy chủ chưa bật báo cáo → `501 not_configured`.
- Hạn tốc độ nhẹ: **120 lượt / 15 phút cho mỗi tài khoản** (bộ đếm trong RAM,
  nhiều bản sao không chia sẻ) → `429 rate_limited` kèm `Retry-After`.
- `Cache-Control: no-store` trên mọi phản hồi. Lỗi dùng `ErrorResponse` sẵn có:
  `invalid_input`, `forbidden`, `not_found`, `rate_limited`, `unauthorized`,
  `internal`, `not_configured`.

## Hiệu năng

- Postgres tổng hợp bằng **5 truy vấn aggregate cố định** cho mỗi báo cáo (tổng
  quan đơn, dòng thời gian, dòng đơn theo cỡ/loại, đặt lịch, gói) — không kéo
  từng dòng về Go, không N+1 dù studio có bao nhiêu đơn. Dùng chỉ mục sẵn có
  (`gallery_shares(owner_id)`, `photo_order_items(order_id, position)`,
  `photo_payments(owner_id, …)`, `booking_requests(user_id, …)`); **không thêm
  migration**. Đo trên máy test: 5.000 đơn + 10.000 dòng đơn + 500 yêu cầu đặt
  lịch ≈ 23 ms.
- Bản bộ nhớ (`reports.MemRepo`) tính cùng ngữ nghĩa trong Go; bộ kiểm conformance
  so khớp từng trường giữa hai bản trên bộ dữ liệu nhiều tháng/trạng thái/giao
  dịch trùng.

## Mobile

**Cài đặt → Báo cáo doanh thu** (`StudioReportsSection`), chỉ hiện với tài khoản
có vai trò `owner` của studio đang thao tác:

- Chọn khoảng nhanh **Tháng này / Tháng trước / Quý này** hoặc **Tuỳ chọn** (từ
  ngày – đến ngày, `YYYY-MM-DD`, cùng luật kiểm với máy chủ); tự gom theo ngày
  cho kỳ ≤ 32 ngày, theo tháng cho kỳ dài hơn.
- Tổng quan: đã thu, chưa thu (còn nợ), cọc đặt lịch, số đơn mới, trung bình/đơn,
  giá trị đặt lịch dự kiến còn lại và số yêu cầu theo trạng thái.
- Biểu đồ cột doanh thu đã thu theo bucket vẽ bằng `View` (không thêm thư viện).
- Bảng theo cỡ in, theo dịch vụ (bản in/bản số) và theo gói; nút **Tải CSV** (tải
  file qua module native rồi mở bảng chia sẻ, như phiếu đơn/gói lab).
- State/controller thuần ở `mobile/src/state/studioReports.ts` (không import
  React), test trong `preview/studio-reports-test.ts`. Mọi chuỗi mới có trong
  `mobile/src/i18n/{vi,en}.ts`.

## Giới hạn đã biết

- **Không phải kế toán chính thức**: chưa gồm thuế/VAT, phí ngân hàng/cổng, hoàn
  tiền/đảo chi, chiết khấu, tiền mặt, công nợ nhà cung cấp hay giá vốn.
- Chỉ ghi nhận tiền qua app: chuyển khoản chưa được studio xác nhận/đối soát sẽ
  không vào "đã thu"; chuyển khoản ngoài luồng hoặc tiền mặt không có trong báo
  cáo.
- "Đã thu" dựa trên `paid_at` (lúc studio ghi nhận), không phải `occurred_at`
  của giao dịch ngân hàng; lệch múi giờ UTC có thể đẩy một đơn sang ngày/tháng
  kế bên theo giờ Việt Nam.
- Đơn trả thiếu được gắn thủ công nằm ở cả "đã thu" (phần thực nhận) và "còn nợ"
  (phần thiếu) cho tới khi ghi nhận thêm; app không có cơ chế thu nốt một phần.
- Đơn đã giao mà chưa đánh dấu nhận tiền không vào công nợ; đơn đã trả rồi huỷ
  không vào doanh thu (không theo dõi hoàn tiền).
- Yêu cầu đặt lịch đã hoàn tất không còn trong "giá trị dự kiến còn lại" dù khách
  chưa trả phần còn lại (studio không đánh dấu đã thu đủ cho booking).
- Báo cáo theo UTC; chưa có lựa chọn múi giờ studio hay ngày bắt đầu tuần.
- Hạn tốc độ nằm trong RAM một tiến trình; nhiều bản sao server không chia sẻ bộ
  đếm.
- Chưa có top khách hàng, so sánh kỳ trước, dự báo hay xuất PDF; chưa có màn hình
  chi tiết theo từng đơn trong báo cáo.
