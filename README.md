# hfoto

App nhiếp ảnh: lấy ảnh trực tiếp từ máy ảnh Nikon, áp màu riêng, hiển thị ngay, cộng tính năng AI.

## Quyết định đã chốt

| | |
|---|---|
| Hãng máy ảnh | **Nikon**, gần như toàn bộ dòng Z |
| Thiết bị trung gian | **Không** — không laptop, không mini-PC tại buổi chụp |
| Nền tảng phase 1 | **iOS** (tether), Android chỉ xem/chỉnh/AI |
| Tầng capture | **CascableCore** (iOS) → libgphoto2 NDK (Android, phase sau) |
| Backend | Go |
| Mobile | React Native |
| AI | Python sidecar qua gRPC |

Lý do đầy đủ, các phương án đã loại, và rủi ro mở: **[ADR 0001](docs/adr/0001-capture-strategy.md)**.
Phương án nếu không dùng được CascableCore: **[ADR 0003](docs/adr/0003-capture-fallback.md)**.

Quy ước nhánh, commit, và những thứ không được commit: **[CONTRIBUTING.md](CONTRIBUTING.md)**.

## Ba luật không được vi phạm

Vi phạm bất kỳ luật nào sẽ khiến việc thêm Android trở thành viết lại app, chứ không phải thêm một implementation.

1. **Rẽ nhánh theo `capabilities`, không theo hãng máy hay SDK.** libgphoto2 không có live view với Nikon; CascableCore thì có. Cùng một body, hai đường capture, hai tập khả năng.
2. **Pixel không đi qua cầu JS.** Ảnh tham chiếu bằng `ImageHandle` (URI phía native). Một NEF là 50–60MB.
3. **Chữ "Cascable" không xuất hiện ngoài native module iOS.** Thấy nó ở tầng trên là rò rỉ trừu tượng.

## Kiến trúc lưu trữ: để ảnh trên thẻ

Hệ quả quan trọng nhất của việc bỏ laptop. NEF từ Z8 ≈ 50–60MB; một đám cưới 2000 shot là **hơn 100GB** — điện thoại không chứa nổi, upload qua mạng cũng không.

```
duyệt thẻ (không tải)  →  chỉ lấy preview nhúng  →  chỉ tải RAW cho ảnh đã chọn
                                                  →  chỉ upload thứ cần render/AI
```

Máy ảnh là ổ lưu trữ; điện thoại là màn hình và bộ não.

## Cấu trúc

```
mobile/src/capture/     Hợp đồng capture — ranh giới quan trọng nhất
  types.ts              CaptureSource, CameraCapability, ImageHandle
  NativeCaptureSource.ts Spec Turbo Module (lớp vận chuyển, cố ý nghèo nàn)
  createNativeCaptureSource.ts  Adapter: kiểm tra và mở gói payload native
  index.ts              Xử lý trường hợp Android chưa có tether
mobile/src/color/       Áp LUT và chỉnh màu trên GPU
  haldLut.ts            Shader SkSL + factory runtime effect
  adjust.ts             Bảy thanh chỉnh tay + bộ HSL 8 dải, công thức ở docs/adjustments.md
  LutImage.tsx          Component hiển thị ảnh đã áp LUT
mobile/src/account/     Hợp đồng xác thực + lựa chọn lưu trữ
mobile/src/ui/          Hệ thiết kế: màu, khoảng cách, thành phần dùng chung
mobile/src/i18n/         Bảng chữ vi/en có kiểu và hàm t(key, params)
mobile/src/screens/     Các màn hình (thuần trình bày, nhận dữ liệu qua props)
mobile/src/api/         Client gọi backend
mobile/src/export/      Kết xuất trên máy và đưa sang bảng chia sẻ của iOS
mobile/src/state/       Hook nối API và máy ảnh vào màn hình
mobile/src/features/    Chỉnh màu, chọn ảnh, so sánh, xuất, chia sẻ
mobile/ios/CaptureSource/  Native module tầng capture (Swift) + podspec
mobile/ios/AppInfo/        Địa chỉ máy chủ và phiên bản của bản build (Swift) + podspec
mobile/ios/ImageExport/    Ghi file ảnh xuất (Swift) + podspec
mobile/ios/SecureStore/    Giữ phiên đăng nhập trong Keychain (Swift) + podspec
mobile/assets/icon/     Icon app: icon.svg là nguồn, make-icons.sh sinh bộ cỡ
mobile/ios/bootstrap.sh    Cài pod; sinh dự án Xcode nếu chưa có
preview/                Xem giao diện trên trình duyệt (công cụ dev)
backend/
  cmd/api/              HTTP server
  cmd/lutconv/          .cube -> hald PNG (nguồn sinh LUT duy nhất)
  internal/api/         Handler + validation + xác thực + phân quyền
  internal/auth/        Xác minh ID token Apple/Google, mật khẩu, phiên
  internal/secrets/     Mã hoá refresh token khi lưu (AES-GCM)
  internal/storage/     Nhà cung cấp lưu trữ cắm được
    miniostore/         MinIO / S3 — provider `managed`
    gdrive/             Google Drive của người dùng, scope drive.file
  internal/billing/     Mua dung lượng qua IAP, quyền lợi, hạn mức
    appstore/           Xác minh JWS và chuỗi chứng thư của Apple
  internal/legal/       Trang điều khoản, quyền riêng tư, hỗ trợ (bản nháp)
  internal/xmp/         Sidecar XMP và CSV để làm tiếp trên máy tính
  internal/store/       Interface lưu trữ; store/memory cho test và chạy thử
  internal/imaging/     LUT (.cube, hald), chỉnh màu, đóng dấu phía server
  internal/protocol/    Hợp đồng dữ liệu, phản chiếu của TS
  internal/ids/         UUID v7
  internal/migrate/     Chạy migration lúc khởi động
  internal/store/pg/    Bản Postgres của mọi repo
  internal/store/storetest/  Bộ test tuân thủ dùng chung
  migrations/           Lược đồ Postgres (nhúng vào binary)
docs/adr/               Architecture decision records
deploy/                 Production trên một máy chủ: compose, Caddy, sao lưu, khôi phục
docs/van-hanh.md        Sổ tay triển khai và xử lý sự cố
docs/tasks/             Bảng việc: ai làm gì, nhánh nào, số migration nào
docs/release.md         Cấu hình phát hành, trang pháp lý, nhãn riêng tư
docs/store-submission.md Hồ sơ App Store, ảnh chụp màn hình, đẩy TestFlight
docs/hald-lut-format.md Hợp đồng layout LUT giữa thiết bị và server
docs/reference-look.md  Khớp màu theo ảnh mẫu: thuật toán tất định, LUT 33³, giới hạn
docs/tags.md            Hợp đồng thẻ ảnh và luật chuẩn hoá
docs/contact-sheet.md   Bảng ghép ảnh (contact sheet) do server dựng
docs/audit-log.md       Nhật ký hoạt động tài khoản
docs/batch-rename.md    Đổi tên hàng loạt ảnh theo mẫu
docs/leak-trace.md      Dấu chìm truy vết ảnh rò rỉ theo link album
docs/share-qr.md        Mã QR cho link album và phiếu in A6
docs/live-album.md      Album trực tiếp và trình chiếu cho khách
docs/guest-insights.md  Thấu hiểu khách xem ảnh: mức chú ý và khách đang xem
docs/export-recipes.md  Công thức xuất nhiều bản và tải ZIP
docs/album-layout.md    Dàn trang album in và xuất PDF sẵn sàng in
docs/offline-durable.md Hàng đợi đồng bộ bền trên đĩa, chống mất/trùng khi tắt app
docs/english.md         Giao diện tiếng Anh: bảng chữ có kiểu, ngôn ngữ máy, trang album theo trình duyệt
docs/delivery-receipt.md Biên nhận giao ảnh có chữ ký khách: snapshot, HMAC, PDF A4, giới hạn pháp lý
docs/photo-orders.md    Bán ảnh & đặt in: giỏ khách, giá studio tự đặt, VietQR, gói lab ZIP, phiếu đơn
docs/booking.md         Đặt lịch chụp có cọc: gói dịch vụ, link công khai, VietQR cọc, tạo khách + buổi chụp
docs/notifications.md   Email thông báo đơn ảnh & đặt lịch: sự kiện → người nhận, mẫu vi/en, công tắc, giới hạn
docs/photo-payments.md  Đối soát chuyển khoản đơn ảnh: CSV dry-run/áp dụng, khớp mã đơn DH-xxxxxxxx, lệch tiền, webhook HMAC, giới hạn
docs/studio-reports.md  Báo cáo doanh thu & kinh doanh studio: đã thu/còn nợ/cọc/đặt lịch, UTC, CSV, giới hạn không phải kế toán
docs/studio-live.md     Thành viên studio theo dõi buổi chụp trực tiếp: kênh SSE, quyền, giới hạn
.claude/skills/photo-tether-app/   Kiến thức miền đã kiểm chứng
.claude/skills/camera-*/           Skill test, review, check quy ước, git flow, chạy song song
```

`.claude/skills/photo-tether-app/` chứa nghiên cứu đã kiểm chứng về Nikon SDK, libgphoto2, CascableCore, pipeline màu, và model AI. Claude Code tự đọc khi cần; con người cũng đọc được.

## Pipeline màu

Đã implement và kiểm chứng. Sinh LUT cho app:

```bash
cd backend && go run ./cmd/lutconv -v -out ../mobile/assets/luts ../luts/*.cube
```

Luôn dùng lệnh này, đừng chuyển đổi bằng công cụ khác — layout có thể khác và màu
sẽ lệch mà không có thông báo lỗi nào.

Test đối chiếu thiết bị/server (`go test ./internal/imaging/lut/ -v`) đo lệch lớn
nhất **0,58 mức trên thang 8-bit** qua các LUT 17³/32³/33³/64³/65³ — dưới ngưỡng
nhìn thấy được. Quy ước layout và lý do từng dòng công thức:
[docs/hald-lut-format.md](docs/hald-lut-format.md).

## Chỉnh màu

Bảng màu (LUT) là **look** dùng chung; bảy thanh trượt và bộ pha màu HSL (8 dải màu ×
tông màu / độ đậm / độ sáng) là **hiệu chỉnh riêng của từng tấm**: phơi sáng, tương
phản, bão hoà, nhiệt độ, sắc, vùng sáng, vùng tối. Hiệu chỉnh chạy trước, LUT phủ lên
sau. Công thức và đơn vị: [docs/adjustments.md](docs/adjustments.md).

Trên thiết bị tất cả nằm trong một shader Skia; mạng chỉ bị chạm khi **nhả tay**. Máy
chủ có bản Go của cùng công thức (`internal/imaging/adjust`), và cả hai bị ép khớp
nhau bằng chung một bộ số `testdata/golden.json`.

### Ba loại look, đừng gộp

| | Dựng sẵn | Preset `.cube` | Preset thanh chỉnh |
|---|---|---|---|
| Là gì | LUT đi kèm app | LUT người dùng tải lên | Bộ thanh trượt người dùng lưu lại |
| Tạo bằng | — | `POST /v1/presets {name, cube}` | `POST /v1/presets {name, basic}` |
| Lưu vào ảnh | Id không phải uuid, không gửi lên server | `presetId` | Chép giá trị vào `overrides` |

Xoá preset là xoá mềm: ảnh đã chỉnh còn trỏ tới nó. Id do máy chủ cấp, và preset của
người khác trả **404 chứ không 403** — 403 xác nhận rằng id đó có thật.

Khớp màu theo ảnh mẫu (`POST /v1/presets/reference-look`) tạo preset LUT 33³ tất định từ ảnh nguồn + ảnh mẫu (sliced OT trong OKLab, không ML, không lưu ảnh): [docs/reference-look.md](docs/reference-look.md).

### Cắt và xoay thẳng

Cắt/xoay cũng **không phá hoại**, lưu trong `overrides["crop"] = {x, y, w, h, angle}`
(vùng cắt chuẩn hoá 0..1 trên ảnh đã xoay theo EXIF, góc ±45°, dương = xoay theo
chiều kim đồng hồ). Đây là hình học chứ không phải màu: preset, thanh chỉnh và màu
cho ảnh chụp tiếp giữ nguyên crop; chép/dán look chỉ chép màu, không chép crop. Hình
học dùng chung giữa Go (`internal/imaging/geometry`) và thiết bị (`mobile/src/color/crop.ts`),
ép khớp bằng bộ số vàng; hợp đồng đầy đủ ở [docs/crop.md](docs/crop.md).

### Màu cho ảnh chụp tiếp

Nhiếp ảnh gia đặt một màu cho buổi chụp, và mỗi ảnh nhận màu đó **vào lúc máy chủ thấy nó
lần đầu** (`images.look`). Đổi hay tắt màu giữa buổi không đổi ảnh đã chụp; gửi lại ảnh cũ
cũng không. Ảnh chụp lúc mất mạng nhận màu đang đặt khi nó tới được máy chủ.

Màu này chỉ có hiệu lực khi ảnh **chưa được chỉnh màu riêng**, tính lúc đọc: chấm sao, gắn cờ
vẫn giữ nó; `overrides` có bất kỳ khoá màu nào, kể cả bằng 0, là màu riêng — đó là cách nói
"tấm này để màu gốc". Luật nằm ở `internal/look` và `effectiveLook` trong `state/look.ts`.

Preset dựng sẵn chỉ có trong app nên không đặt được cho ảnh chụp tiếp: máy chủ trả 400 cho
id không phải uuid, còn app báo rõ thay vì âm thầm bỏ preset rồi gắn màu gốc. "Gốc" cho ảnh
chụp tiếp chính là tắt màu (DELETE) — mặc định vốn đã là màu gốc nên không có gì để phân biệt.

## Xuất ảnh

| | Trên máy chủ | Lưu về máy |
|---|---|---|
| Kết xuất | Go, chạy nền, áp LUT + chỉnh màu + cắt/xoay + đóng dấu | GPU thiết bị, đúng shader đang hiển thị (kể cả cắt/xoay) |
| Đi đâu | Kho `managed`, tầng `export` | Bảng chia sẻ của iOS |
| Cần gì | Ảnh đã đồng bộ, có MinIO | Bản iOS có `ImageExport` |

Cả hai lấy nguồn là **JPEG**, với RAW thường là preview nhúng (~2MP): đủ gửi khách xem,
không phải bản in. RAW vẫn nằm trên thẻ nhớ (ADR 0001) và giao diện nói rõ điều đó.

Lưu về máy đi qua **bảng chia sẻ** thay vì ghi thẳng vào thư viện ảnh, vì cách sau đòi
quyền xem toàn bộ ảnh của người dùng.

**Thông tin giao ảnh:** hồ sơ trong Cài đặt (tác giả, bản quyền, credit, email, website,
điều khoản, giấy phép, mô tả ngắn) được nhúng vào mọi bản xuất JPEG — EXIF + XMP + IPTC-IIM,
cả bản máy chủ kết xuất lẫn bản xuất ngay trên máy. Để trống thì file giữ nguyên như trước.
Ảnh xem trước trong album cho khách **không** mang hồ sơ này, để email liên hệ của nhiếp ảnh
gia không lộ cho người mở link. Tạo bản xuất trên máy ghi thêm XMP + IPTC (không ghi EXIF).

**Làm tiếp trên máy tính:** bảng xuất của buổi chụp lấy được gói sidecar XMP mang sao, cờ
và (tuỳ chọn, chỉ gần đúng) chỉnh màu. Ánh xạ và giới hạn: [docs/xmp-sidecar.md](docs/xmp-sidecar.md).

## Đồng bộ

Giao thức được tối ưu cho đúng một việc: **đẩy hàng nghìn bản ghi metadata rẻ và
idempotent**, vì phần lớn ảnh không bao giờ lên server.

```
POST   /v1/sessions
GET    /v1/sessions?q=                   tìm theo từng từ, không phân biệt dấu
PATCH  /v1/sessions/{id}                 đổi tên buổi chụp và tên khách
DELETE /v1/sessions/{id}                 xoá hẳn, kèm ảnh, chỉnh sửa và link
PUT|DELETE /v1/sessions/{id}/look        đặt / tắt màu cho ảnh chụp tiếp
POST   /v1/cameras                       ghi nhận thân máy, trả id bền do server cấp
POST   /v1/sessions/{id}/images/batch    đẩy metadata, idempotent theo clientId
GET    /v1/sessions/{id}/changes?since=  kéo delta bằng con trỏ revision
GET    /v1/sessions/{id}/events          lời nhắc SSE khi buổi chụp đổi (chỉ chủ, token trong header)
GET    /v1/sessions/{id}/xmp             ZIP sidecar XMP và CSV cho Lightroom, Capture One
GET    /v1/sessions/{id}/stats           thống kê buổi chụp (một truy vấn tổng hợp)
PUT    /v1/images/{id}/edit              chỉnh sửa không phá huỷ
GET    /v1/images/{id}/edits?limit=      lịch sử chỉnh sửa, mới nhất trước (giữ 50 bản/ảnh)
POST   /v1/images/{id}/edits/{entryID}/restore  khôi phục một phiên bản (ghi thành revision mới)
POST   /v1/images/{id}/assets/upload-url     xin chỗ tải lên, khoá do server đặt
POST   /v1/images/{id}/assets/confirm    báo upload xong
DELETE /v1/images/{id}                   xoá mềm
```

Hai quyết định đáng chú ý:

- **Con trỏ đồng bộ là số nguyên logic do server cấp, không phải timestamp.** Đồng
  hồ máy ảnh, điện thoại và server đều lệch nhau, và hai thay đổi trong cùng một
  mili giây sẽ khiến con trỏ kiểu timestamp bỏ sót bản ghi một cách âm thầm.
- **Mỗi bản ghi thay đổi mang một revision riêng biệt.** Nếu dùng chung revision
  cho cả lô, phân trang sẽ bỏ sót: client lấy nửa nhóm, đặt con trỏ bằng revision
  đó, nửa còn lại vĩnh viễn không thoả `> since`. Ảnh biến mất mà không có lỗi nào.
  `TestDeltaSyncLosesNothing` ép buộc điều này.
- **Hàng đợi không mất khi tắt app:** chỉnh sửa, metadata và preview tải lên được ghi nguyên tử xuống đĩa, tách theo tài khoản; mở lại app gửi tiếp đúng thứ tự, không mất/không trùng. Mô hình, giới hạn và phần còn lại: [docs/offline-durable.md](docs/offline-durable.md).
- **Luồng sự kiện chỉ mang lời nhắc, không mang dữ liệu.** Mọi server nối một kênh
  LISTEN/NOTIFY của Postgres rồi phát lời nhắc revision/feedback/job cho app đang mở buổi
  chụp; app nhận nhắc thì kéo qua `changes`. Lời nhắc được phép mất hay trùng nên app vẫn
  hỏi định kỳ — giãn ra khi luồng đang mở, về 20 giây khi rớt — và quyền vẫn chỉ kiểm ở
  các endpoint dữ liệu.

**Lịch sử chỉnh sửa ghi theo trạng thái và giữ 50 bản mỗi ảnh.** Mỗi `PUT edit` ghi trạng
thái kết quả vào `image_edit_history` trong cùng giao dịch; gửi lại đúng trạng thái đang
có thì chỉ tăng revision chứ không thêm bản trùng. Khôi phục đi lại đường `PUT edit` nên
có revision mới, tới mọi máy qua `/changes`, và bản thân nó cũng nằm trong lịch sử để hoàn
tác được. Xoá ảnh/buổi chụp thì lịch sử đi theo (FK cascade).

**File không đi qua Go API.** Client xin chỗ bằng `assets/upload-url`, upload thẳng lên
nơi lưu trữ, rồi gọi `assets/confirm`. Cho một NEF 60MB chảy qua handler sẽ giữ goroutine
và băng thông suốt thời gian upload. Ngoại lệ duy nhất là thumb và preview của ảnh trên
Drive trong album cho khách, xem [ADR 0002](docs/adr/0002-auth-and-storage.md).

Khoá do **máy chủ** đặt (`<buổi>/<ảnh>/<tầng>`), để client không ghi đè được file của buổi
khác. Riêng Google Drive là nơi người dùng tự mở ra xem, nên file được xếp vào thư mục
đọc được:

```
2026-08-30 Minh & Lan/
  goc/          ảnh gốc lấy từ máy ảnh
  da-chinh/     ảnh đã chỉnh, bản giao khách
  xem-truoc/    preview và thumbnail
```

Đổi tên buổi chụp không đổi tên thư mục đã tạo; ảnh tải lên sau đó vào thư mục tên mới.

## Preset, xuất ảnh, chọn ảnh, album

```
GET|POST /v1/presets   PUT|DELETE /v1/presets/{id}   GET /v1/presets/{id}/lut
GET|PUT /v1/me/delivery-profile             hồ sơ giao ảnh nhúng vào bản xuất
POST /v1/images/{id}/export   POST /v1/sessions/{id}/export   GET /v1/jobs/{id}
POST /v1/sessions/{id}/culling/analyze   GET /v1/sessions/{id}/culling
POST|GET /v1/sessions/{id}/shares   DELETE /v1/shares/{id}   GET /v1/shares/{id}/feedback
GET  /v1/shares/{id}/submissions   POST /v1/shares/{id}/submissions/{sid}/reopen
GET|PUT|DELETE /v1/me/watermark-logo       logo studio của tài khoản
GET  /g/{token}                            trang khách xem, không cần tài khoản
GET  /g/{token}/download[?favourites=1|submitted=1]   ZIP cả album, ảnh khách đã thích hoặc đã chốt
POST /g/{token}/submission                 khách chốt danh sách ảnh
GET  /g/{token}/photos/{id}/download       một ảnh
```

- **Công thức xuất** lưu cạnh dài, chất lượng, đóng dấu và mẫu tên file; chạy nhiều công thức một lượt rồi tải ZIP có thư mục riêng: [docs/export-recipes.md](docs/export-recipes.md).
- **Chữ ký nguồn gốc ảnh xuất** — bật trong hồ sơ giao ảnh để máy chủ ký manifest + HMAC-SHA256 vào JPEG (APP3) khi xuất một ảnh, cả buổi hoặc ZIP công thức, xác minh qua `POST /v1/provenance/verify`; cần `PROVENANCE_KEY`, thiếu thì tắt rõ (501/không nhúng): [docs/provenance.md](docs/provenance.md).
- **Dàn trang album in** — lọc ảnh theo sao/cờ/danh sách, chọn khổ trang, bìa, số ảnh/trang; server tính bố cục tất định rồi xuất PDF sẵn sàng in (ảnh đã chỉnh màu, không đóng dấu watermark; file tạm 24 giờ): [docs/album-layout.md](docs/album-layout.md).
- **Xuất ảnh** chạy nền, hàng đợi nằm trong Postgres nên sống sót qua khởi động lại.
  Nguồn là JPEG lớn nhất server có: với RAW thường là preview, hoặc JPEG máy ảnh nhúng
  trong file RAW nếu bản gốc đã tải lên (NEF, NRW, ARW, DNG, CR2, CR3, RAF). Kết quả ghi
  rõ `sourceTier`; `embedded` là JPEG nhúng đó, **không phải** ảnh tráng từ RAW. Công thức chỉnh màu: [docs/adjustments.md](docs/adjustments.md).
- **Gợi ý chọn ảnh** là phân tích ảnh cổ điển, không phải AI, và không bao giờ tự sửa
  sao hay cờ. Ngưỡng chưa hiệu chỉnh trên buổi chụp thật.
- **Album cho khách** chỉ lưu hash của token; link sai, hết hạn và thu hồi trông giống
  hệt nhau. Cần `PUBLIC_BASE_URL`.
- **Màu và chữ đóng dấu trong album** được dựng lúc khách xem, giữ trong RAM chứ không
  ghi ra kho. Dựng hỏng thì báo lỗi; không bao giờ lùi về ảnh chưa đóng dấu. Font chữ
  là Be Vietnam Pro, nhúng trong binary, giấy phép OFL.
- **Logo studio** (PNG/JPEG ≤ 2 MB, tối đa 2048 px mỗi cạnh và 4 triệu pixel) được gửi
  dạng `{"pngBase64": "..."}`, chuẩn hoá lại thành PNG 8-bit nên mất hết EXIF/ICC, lưu
  theo tài khoản. Link tạo với `watermarkLogo` (`position`: 5 góc, `scale` 0.08–0.5 theo
  cạnh ngắn, `opacity` 0.1–1; mặc định dưới trái, 0.22, 0.85) chụp logo hiện tại vào link;
  đổi hay xoá logo sau đó không đổi link cũ. Chữ đóng dấu vẫn ở góc dưới phải nên nếu logo
  cũng chọn dưới phải thì hai thứ chồng lên nhau (chữ vẽ đè lên logo). App iOS chọn logo
  qua `ImageExport.pickImage` (PHPicker, thu về tối đa 1024 px).
- **Thống kê buổi chụp** — số ảnh theo giờ (UTC), ống kính, tiêu cự, ISO, tốc độ và tỉ lệ giữ (giữ = không bị loại); ảnh thiếu EXIF đếm riêng, không đoán; Postgres tổng hợp trong một truy vấn: [docs/session-stats.md](docs/session-stats.md).
- **Thương hiệu album** cho trang khách (tên studio, logo, bìa, lời chào, màu nhấn) qua
  `/v1/me/album-branding` (+ `/logo`, `/cover`), đổi có hiệu lực cả link cũ; màu tự đủ tương phản — [docs/album-branding.md](docs/album-branding.md).
- **Khách tải ảnh** chỉ khi link bật `allowDownload` (mặc định tắt). File tải về đúng là
  ảnh album đang hiện, không phải bản gốc. ZIP gửi tới đâu dựng tới đó; ảnh hỏng được
  ghi vào `ANH-THIEU.txt`. Tối đa 2 ZIP cùng lúc mỗi link, 4 mỗi tiến trình.
- **Khách chốt ảnh** chỉ khi link tạo với `selection` (`{"limit": 30}`, bỏ `limit` là không
  giới hạn). Mỗi link một bản chốt: chụp lại ảnh yêu thích của ĐÚNG người bấm (theo máy, hai
  điện thoại là hai người), chốt cùng lúc thì một người được. `limit` là tối đa, không phải
  đúng bằng. Chốt xong lượt yêu thích của cả link bị khoá tới khi chủ album mở lại; bản cũ
  được giữ làm lịch sử, và không đổi khi ảnh bị loại hay xoá sau đó.
- **Biên nhận giao ảnh** — link bật `receipt` cho khách ký xác nhận đã nhận đúng
  danh sách ảnh; server chốt snapshot lúc ký, ký HMAC-SHA256 và xuất PDF A4 có thương
  hiệu studio (bằng chứng nội bộ, không phải chữ ký số hợp pháp): [docs/delivery-receipt.md](docs/delivery-receipt.md).
- **Bán ảnh & đặt in** — studio tự đặt giá cỡ in/bản số, bật `orders` trên link; khách thêm ảnh vào giỏ, tạm tính do máy chủ tính, nhận mã đơn + VietQR (EMVCo/Napas 247); studio đổi trạng thái, tự xác nhận nhận tiền, tải gói lab ZIP + phiếu CSV/PDF (không tự đối soát ngân hàng, chưa có cổng thanh toán): [docs/photo-orders.md](docs/photo-orders.md).
- **Đặt lịch chụp & cọc VietQR** — studio cấu hình gói dịch vụ và link công khai `/book/{token}` (vi/en); khách chọn gói, ngày giờ mong muốn, nhận mã yêu cầu + VietQR tiền cọc; studio xác nhận, đánh dấu đã nhận cọc thủ công và tạo khách hàng + buổi chụp idempotent vào sổ khách (không quản lý lịch trống thật, không tự đối soát ngân hàng, chưa gửi email/SMS nhắc hẹn): [docs/booking.md](docs/booking.md).
- **Báo cáo doanh thu & kinh doanh studio** — chủ studio xem đã thu, còn nợ,
  cọc đặt lịch, đơn mới, biểu đồ theo ngày/tháng UTC và bảng theo cỡ in/dịch
  vụ/gói (bản chụp), xuất CSV; editor/viewer 403, người ngoài 404 (không phải kế
  toán chính thức, chưa thuế/phí/hoàn tiền/tiền mặt): [docs/studio-reports.md](docs/studio-reports.md).
- **Email thông báo đơn ảnh & đặt lịch** — gửi best-effort ở nền qua SMTP sẵn có (khách vi/en theo `lang`, studio vi) khi tạo đơn/yêu cầu, đổi trạng thái, xác nhận tiền/cọc; công tắc `NOTIFY_EMAILS`, lỗi/thiếu SMTP không làm hỏng thao tác, không gửi trùng khi idempotent, không lưu thêm dữ liệu: [docs/notifications.md](docs/notifications.md).
- **Thư viện preset/LUT dùng chung của studio** — chủ/editor đăng preset (Basic hoặc LUT), đổi tên, sửa, xoá, ngừng chia sẻ; mọi thành viên xem, tải LUT và áp cho ảnh của studio (kể cả xuất ảnh server), viewer chỉ đọc, người ngoài 404; giới hạn 100 preset/64 MiB LUT: [docs/studio-presets.md](docs/studio-presets.md).
- **Thành viên studio theo dõi buổi chụp trực tiếp** — kênh sự kiện SSE mở cho chủ/editor/viewer qua `authz`;
  gỡ thành viên hay xoá studio đóng kênh ngay, app tự nối lại và cập nhật lưới, viewer chỉ xem — [docs/studio-live.md](docs/studio-live.md).
- **Thấu hiểu khách xem** — trang khách đo lượt mở, thời gian dừng (chỉ lúc tab hiện) và xem lại từng ảnh, gửi gộp; chủ album xem ảnh lâu nhất, ảnh bị bỏ qua và "Đang có N khách xem" (presence trong RAM). Chỉ tổng hợp theo link+ảnh, không lưu IP/từng người: [docs/guest-insights.md](docs/guest-insights.md).

Cả ba cần MinIO; thiếu thì trả 501.

## Xác thực và lưu trữ

Ba phương thức đăng nhập ngang hàng: **Sign in with Apple, Google, và email + mật
khẩu**. Apple không phải tính năng tuỳ chọn — App Store guideline 4.8 bắt buộc có
nó khi đã có Google.

```
POST /v1/auth/signup   /signin   /oidc   /signin/totp   /signout   /signout-everywhere
GET  /v1/auth/totp      POST /v1/auth/totp/setup   /confirm   /disable   /backup-codes
GET  /v1/me             GET  /v1/me/deletion   GET  /v1/me/export   POST /v1/me/delete
POST /v1/auth/password/forgot   /reset   /change
POST /v1/auth/email/verify/send   /v1/auth/email/verify
```

Năm quyết định đáng biết:

- **ID token luôn xác minh phía server** bằng JWKS của nhà cung cấp. Client sửa
  được thì khai được là bất kỳ ai.
- **Nonce bắt buộc.** Không có nó, một ID token hợp lệ bị chặn được có thể phát
  lại để đăng nhập dưới danh nghĩa nạn nhân. App gửi SHA-256 (hex) của nonce cho
  Apple/Google và gửi bản gốc cho server; token chỉ chứa bản băm.
- **Chỉ tự động ghép tài khoản khi CẢ HAI phía có email đã xác minh.** Nếu không,
  kẻ tấn công đăng ký tài khoản mật khẩu bằng email nạn nhân rồi chờ nạn nhân
  đăng nhập Google là chiếm được tài khoản.
- **Token phiên dạng mờ, không phải JWT.** JWT không thu hồi được, nên "đăng xuất
  khỏi mọi thiết bị" sau khi mất máy sẽ không có tác dụng thật.
- **Xoá tài khoản phải xác nhận lại danh tính.** Cầm token phiên (điện thoại bỏ quên,
  bản sao lưu bị lộ) không đủ: cần mật khẩu kèm mã TOTP/mã dự phòng, hoặc đăng nhập
  lại đúng Apple/Google đã tạo tài khoản. Một giao dịch xoá mọi dữ liệu của người đó
  (kể cả phiên, link album, nhật ký), đẩy file `managed` vào hàng đợi dọn, và thu hồi
  quyền Drive ở phía Google mà **không xoá file trong Drive của họ**. Gói App Store
  không tự huỷ; người dùng tự huỷ ở trang quản lý gói. Trước khi xoá, họ tải được
  toàn bộ dữ liệu dạng JSON qua `/v1/me/export`. Mã giao dịch đã dùng chỉ để lại bản
  băm trong `retired_purchases` để không dùng lại được cho tài khoản khác.

Đăng nhập bằng mật khẩu có giới hạn lượt đoán sai theo địa chỉ, theo tài khoản và
theo cặp địa chỉ–tài khoản (cửa sổ 15 phút); đăng ký giới hạn theo địa chỉ. Quá
ngưỡng trả `429` kèm `Retry-After` và mã `rate_limited`; hàng đợi băm mật khẩu đầy
trả `503` kèm mã `busy`. Đứng sau reverse proxy phải đặt `CLIENT_IP_HEADER`, nếu
không mọi người dùng bị tính chung một địa chỉ và khoá lẫn nhau.

Tài khoản đăng nhập bằng mật khẩu có thể bật **xác thực hai lớp TOTP** (RFC 6238,
SHA-1, 6 chữ số, bước 30 giây, lệch ±1 bước). Đăng nhập đúng mật khẩu của tài khoản
đã bật trả `{mfaRequired, ticket, methods}` thay vì token; `POST /v1/auth/signin/totp`
đổi ticket (dùng một lần, sống 5 phút, tối đa 5 lượt) cùng mã TOTP hoặc mã dự phòng
lấy phiên. Bí mật TOTP được mã hoá AES-GCM gắn `userID + "totp"` bằng
`STORAGE_SECRET_KEY` — thiếu khoá thì các endpoint `/v1/auth/totp*` trả `501
not_configured`. Mốc bước đã dùng nằm trong Postgres nên mã không phát lại được kể
cả sau restart; mỗi tài khoản có 10 mã dự phòng dùng một lần, chỉ lưu hash có salt
gắn userID. Lượt thử mã tính chung bộ đếm với lượt thử mật khẩu. Apple/Google
không bị ảnh hưởng: hai nhà cung cấp đó đã tự làm xác thực hai lớp ở phía họ. Nhưng một
danh tính Apple/Google **mới** không được tự ghép vào tài khoản đã bật TOTP: phải đăng nhập
rồi liên kết trong Cài đặt.

**Quên mật khẩu và xác minh email** dùng mã 8 chữ số gõ vào app: sống 15 phút, 5 lượt thử,
dùng một lần, chỉ lưu bcrypt, xin mã mới là mã cũ chết. `/password/forgot` trả lời như nhau
cho email có và không có tài khoản; thư gửi ở hàng đợi trong RAM, ngoài request. Mỗi hộp thư
nhận tối đa 6 mã mỗi giờ (địa chỉ từng đăng nhập vào tài khoản có thêm 3 lượt của riêng nó).
Đặt lại mật khẩu thu hồi mọi phiên và không cấp phiên mới, nên TOTP vẫn chặn. Chi tiết và lý
do: [ADR 0002](docs/adr/0002-auth-and-storage.md#đặt-lại-mật-khẩu-và-xác-minh-email).

Người dùng chọn nơi lưu ảnh: `device`, `managed`, `google_drive`, `icloud`. Mỗi
lựa chọn khai báo **khả năng** của nó, và UI rẽ nhánh theo khả năng chứ không
theo tên — `icloud` chẳng hạn không cho kết xuất RAW phía máy chủ, và điều đó
phải hiện ra trước khi người dùng chọn.

Google Drive dùng scope **`drive.file`** và đây là ràng buộc cứng: scope rộng hơn
kéo theo kiểm định CASA tốn tiền và phải làm lại mỗi 12 tháng.

### Hai provider đã cài

**MinIO / S3 (`managed`)** — client tải lên bằng presigned URL, file không đi qua
Go API. Kích thước đã khai được ký vào URL, nên tải lên sai số byte là bị từ chối.
Hạn mức tính theo kích thước server đọc lại từ storage lúc confirm, trong cùng giao
dịch với bản ghi asset: retry hay thay file không làm lệch con số. Xoá ảnh trả dung
lượng ngay, file bị dọn sau khoảng một giờ.

**Google Drive (`google_drive`)** — client tải thẳng lên Google qua phiên
resumable, server không chạm vào bytes. Refresh token được **mã hoá AES-GCM và
buộc vào ngữ cảnh** (userID + provider), nên bản mã bị chép sang dòng khác trong
cơ sở dữ liệu là vô dụng. App tải ảnh thẳng từ Google thành file tạm ở phía native;
bản xuất ghi vào `da-chinh` trên chính Drive đó, xuất lại thì đè lên file cũ. Người dùng
gỡ quyền thì app, album và việc xuất đều nói là cần liên kết lại, không nói ảnh đã mất.

```bash
docker compose up -d --wait   # minio + postgres
cd backend && go test -count=1 ./...   # gồm cả test tích hợp
```

**`ok` chưa chắc là đã test.** Không kết nối được Postgres hay MinIO thì test tích hợp
tự bỏ qua. Kiểm tra bằng `go test -count=1 -v ./... | grep SKIP`. Cổng 5433 đã bị chiếm:

```bash
export CAMERA_PG_PORT=5434
export TEST_DATABASE_URL='postgres://camera:camera@127.0.0.1:5434/camera?sslmode=disable'
```

Migration chạy tự động lúc khởi động, có advisory lock nên rolling deploy nhiều
bản sao cùng lúc vẫn an toàn.

### Biến môi trường

| | |
|---|---|
| `GOOGLE_CLIENT_IDS`, `APPLE_CLIENT_IDS` | Xác minh ID token, phân tách bằng dấu phẩy |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_TLS`, `SMTP_USERNAME`, `SMTP_PASSWORD`, `SMTP_FROM` | Gửi email: quên mật khẩu, xác minh email, thông báo đơn ảnh & đặt lịch |
| `NOTIFY_EMAILS` | Công tắc thư thông báo đơn ảnh/đặt lịch (`0`/`false`/`off`/`no` để tắt; mặc định bật khi có `SMTP_HOST`) |
| `STORAGE_SECRET_KEY` | Khoá base64 32 byte để mã hoá refresh token và bí mật TOTP |
| `PROVENANCE_KEY`, `PROVENANCE_KEY_PREVIOUS` | Khoá HMAC 32 byte ký chữ ký nguồn gốc ảnh xuất; khoá cũ (phân tách dấu phẩy) chỉ để xác minh |
| `DATABASE_URL` | Postgres. **Thiếu thì chạy trong bộ nhớ và mất sạch dữ liệu khi tắt** |
| `MINIO_ENDPOINT`, `MINIO_ACCESS_KEY`, `MINIO_SECRET_KEY`, `MINIO_BUCKET` | Provider `managed` |
| `MINIO_PUBLIC_URL`, `MINIO_REGION` | Địa chỉ kho file mà điện thoại và khách mở được, khi khác `MINIO_ENDPOINT` |
| `APP_ENV`, `METRICS_ADDR` | `production` thì từ chối chạy khi cấu hình thiếu hoặc yếu; cổng số đo nội bộ |
| `GOOGLE_DRIVE_CLIENT_ID`, `GOOGLE_DRIVE_CLIENT_SECRET`, `GOOGLE_DRIVE_REDIRECT_URI` | Provider Drive |
| `CORS_ORIGINS`, `PUBLIC_BASE_URL`, `CLIENT_IP_HEADER` | Gọi API từ trình duyệt; link album cho khách |
| `GOOGLE_DRIVE_FOLDER` | Tên thư mục gốc trên Drive. Mặc định `hfoto` |
| `LEGAL_COMPANY_NAME`, `LEGAL_COMPANY_ADDRESS`, `LEGAL_SUPPORT_EMAIL`, `LEGAL_DATA_LOCATION` | Trang `/legal/*`. Thiếu thì trang hiện rõ chỗ trống |
| `APPLE_ROOT_CERT_FILE`, `APPLE_BUNDLE_ID`, `APPLE_ENVIRONMENT` | Xác minh hoá đơn App Store. Thiếu thì **mọi hoá đơn bị từ chối** và app không bán gói |
| `APPLE_SANDBOX_USER_IDS` | Tài khoản thử được mua bằng Sandbox trên server Production (App Review, TestFlight) |

Thiếu nhóm nào thì endpoint tương ứng trả **501** kèm mã `not_configured`, chứ
không sập lúc khởi động — client ẩn nút thay vì báo lỗi.

Chạy cho người dùng thật (TLS, sao lưu, nâng cấp, sự cố): **[docs/van-hanh.md](docs/van-hanh.md)**.

## Xác minh hoá đơn Apple

Client gửi lên `Transaction.jwsRepresentation` của StoreKit 2. Server kiểm chữ ký
và chuỗi chứng thư trước khi cấp quyền lợi.

Điểm cần hiểu: **chuỗi chứng thư nằm ngay trong header `x5c` của chính JWS cần
kiểm.** Kẻ tấn công tự dựng chuỗi của hắn và ký một JWS trông hoàn toàn hợp lệ —
mọi phép kiểm chữ ký đơn thuần đều nói "đúng". Thứ duy nhất phân biệt được là
chuỗi đó có bắt nguồn từ **chứng thư gốc của Apple mà ta tự cấu hình** hay không, và có
mang dấu riêng của App Store hay không: cùng gốc đó Apple còn cấp chứng thư cho nhà phát
triển, và họ giữ khoá riêng.

Tải Apple Root CA - G3 từ [apple.com/certificateauthority](https://www.apple.com/certificateauthority/)
và trỏ `APPLE_ROOT_CERT_FILE` vào đó. Không tải lúc chạy: ai kiểm soát được đường
mạng sẽ thay được gốc tin cậy, và khi ấy toàn bộ lớp xác minh trở nên vô nghĩa.

Webhook `POST /v1/billing/apple/notifications` **cố ý không yêu cầu xác thực** —
Apple không có token của ta. Bảo vệ ở đây là chính chữ ký JWS.

### Gói thay đổi thế nào

| Chuyện xảy ra | Kết quả |
|---|---|
| Hoá đơn của tài khoản khác | 409. App gắn id người dùng vào giao dịch lúc mua (`appAccountToken`) |
| Mua ngoài app, chưa gắn tài khoản | Tài khoản đầu tiên gửi hoá đơn nhận gói |
| Nâng hoặc hạ gói | Gói mới thay gói cũ. Trong một nhóm thuê bao chỉ tính MỘT gói, không cộng |
| Thông báo tới trễ, lặp, đảo thứ tự | Kỳ mới hơn thắng; cùng kỳ thì bản ký sau thắng |
| Không trừ được tiền gia hạn | Dùng tiếp tới hết ân hạn của Apple; không bật ân hạn thì dừng ở ngày hết hạn |
| Hoàn tiền, rời nhóm gia đình | Mất gói ngay. Gửi lại hoá đơn cũ không khôi phục được |
| Gói kết thúc khi đang dùng quá mức miễn phí | **Không xoá gì.** Xem và tải về bình thường, chỉ không nhận ảnh mới |

Luật nằm ở `billing.Merge` và `billing.Service.Active`. Phần iOS và cách thử:
[mobile/ios/Store](mobile/ios/Store/README.md).

## Chạy ứng dụng

Dự án Xcode (`mobile/ios/CameraPicture.xcworkspace`) nằm sẵn trong repo. Trên máy Mac có
Xcode:

```bash
cd mobile && npm install && cd ios && pod install
```

`mobile/ios/bootstrap.sh` làm đúng việc đó, và chỉ sinh lại dự án từ template React Native
khi `CameraPicture.xcodeproj` không còn.

```bash
cd mobile && npm start    # Metro
npm run ios               # build và mở simulator
```

App gọi `http://127.0.0.1:8420`, còn server mặc định nghe cổng 8080 — phải nói rõ
cổng khi chạy, nếu không màn hình danh sách buổi chụp im lặng rỗng và không có
lỗi nào hiện ra:

```bash
cd backend && API_ADDR=:8420 go run ./cmd/api
```

Thiếu `DATABASE_URL` thì server chạy trong bộ nhớ — đủ để mở app, nhưng phần lưu
trữ trả 501 vì không có provider nào. Muốn đủ cả lưu trữ và hạn mức:

```bash
docker compose up -d
```

```bash
cd backend && API_ADDR=:8420 \
  DATABASE_URL="postgres://camera:camera@127.0.0.1:5433/camera?sslmode=disable" \
  MINIO_ENDPOINT=127.0.0.1:9100 MINIO_ACCESS_KEY=devkey MINIO_SECRET_KEY=devsecret123 \
  STORAGE_SECRET_KEY="$(openssl rand -base64 32)" \
  go run ./cmd/api
```

Native module được nối vào bằng **pod cục bộ** (`CaptureSource.podspec`), không
phải kéo file vào Xcode bằng tay. Kéo tay nghĩa là dự án chỉ build được trên máy
của người đã kéo, và không ai kiểm chứng được bước đó khi review.

Địa chỉ máy chủ, bản Release và iPhone thật: [docs/release.md](docs/release.md).

Hai khoá `Info.plist` mà script tự đặt không phải thủ tục: thiếu
`NSLocalNetworkUsageDescription` hoặc `NSBonjourServices` thì việc tìm máy ảnh qua
Wi-Fi **im lặng trả danh sách rỗng mãi mãi** — không lỗi, không cảnh báo.

**Tầng capture chạy được ngay với `MockBackend`**: máy ảnh giả bắn ảnh về đều đặn,
mô phỏng được cả rớt kết nối và trường hợp không có preview nhúng. Nhờ vậy toàn bộ
luồng app phát triển và kiểm thử được mà không cần máy ảnh. Bản Release chỉ dùng nó khi
người dùng bật Chế độ dùng thử. Xem
[mobile/ios/CaptureSource/README.md](mobile/ios/CaptureSource/README.md).

**Máy thật nối qua Wi-Fi bằng PTP/IP tự viết** (`PTPIPBackend`). Nó mới chạy với máy ảnh
giả của dự án, **chưa với máy Nikon thật nào**; ai có máy hãy làm theo
[docs/thu-may-anh.md](docs/thu-may-anh.md).

Tầng JavaScript của capture kiểm thử được ngay trên Windows, không cần máy ảnh:

```bash
cd preview && npm test    # capture, tether, app, chỉnh màu, tính năng nâng cao
```

Thứ hay hỏng ở ranh giới này không phải logic mà là **sự trôi dạt giữa Swift và
TypeScript** — đổi tên trường, thêm loại sự kiện, số thành chuỗi. Loại lỗi đó
không làm gãy build, không crash, và chỉ lộ ra khi có máy ảnh cắm vào. Vì
`createNativeCaptureSource` nhận `Spec` và emitter qua tham số, toàn bộ phần đó
kiểm thử được bằng đồ giả.

## Xem trước giao diện

Máy phát triển là Windows nên không có iOS Simulator. `preview/` nạp **thẳng cùng
bộ mã nguồn** ở `mobile/src`, chỉ thay `react-native` bằng `react-native-web`, để
màn hình chạy thật và bấm được trong trình duyệt.

```bash
cd preview && npm install && npm run dev   # http://127.0.0.1:5199
node shoot.mjs                             # chụp 6 màn hình vào preview/shots/
```

Thêm `#photo`, `#tether`, `#storage`... vào URL để mở thẳng một màn hình.

Hai điều cần biết để không hiểu nhầm bản xem trước:

- **Màu ở đây là xấp xỉ bằng CSS filter**, không phải LUT hald chạy trong shader
  Skia. Ảnh có nhãn nhắc điều đó. Đừng dùng bản web để đánh giá màu.
- `shoot.mjs` đặt viewport qua CDP chứ không dùng cờ `--window-size` của Chrome:
  trên Windows Chrome có chiều rộng cửa sổ tối thiểu, nên `--window-size=375` vẫn
  cho `innerWidth=504`. Ứng dụng bố cục ở 504px trong khi ảnh chụp 375px, và mọi
  thứ trông như bị cắt mép phải — một lỗi của công cụ chụp rất dễ bị nhầm thành
  lỗi giao diện.

## Tether trong app

Native module trả về dữ liệu qua một biên giới cố ý nghèo nàn (`Object`,
`Object[]` — codegen của React Native không cho hơn). `mobile/src/capture/createNativeCaptureSource.ts`
là chỗ duy nhất biến nó thành kiểu thật.

```
CaptureSourceModule.swift → createNativeCaptureSource.ts → useTether → TetherScreen
                                                    ↘ images/batch (chỉ metadata)
```

Bốn quyết định đáng biết:

- **Kênh sự kiện mở một lần và không bao giờ đóng.** Đóng lại khi không còn ai
  nghe thì có vẻ gọn, nhưng máy ảnh vẫn bắn sự kiện trong lúc kênh đóng và tấm ảnh
  chụp đúng khoảng đó biến mất không dấu vết — không có API nào phát lại.
- **Discovery đếm tham chiếu.** Hai màn hình cùng tìm máy ảnh là bình thường;
  màn hình đóng trước không được tắt discovery của màn hình còn lại.
- **Không tự lấy preview khi máy ảnh không có `previewWithoutFullDownload`.**
  Với 55MB một tấm, tự động lấy preview là tự dựng hàng đợi tải hàng chục
  gigabyte mà người dùng không hề yêu cầu. Giao diện nói ra giới hạn đó thay vì
  âm thầm chịu đựng.
- **Hàng đợi metadata gửi lại mù khi lỗi.** `images/batch` idempotent theo
  `clientId`, còn đoán xem lô trước đã tới nơi chưa thì không bao giờ đoán đúng.
  Lỗi mạng KHÔNG hiện ra cho người dùng: ảnh vẫn nằm an toàn trên thẻ.

Adapter không import `react-native`, nên toàn bộ phần giải mã, đếm tham chiếu và
định tuyến sự kiện kiểm được dưới Node, không cần thiết bị:

```bash
cd preview && npx tsx capture-test.ts
```

## Thẻ, tên ảnh, nhật ký, bảng ghép

Bốn năng lực quản lý ảnh chạy ở cả server và app:

- **Thẻ ảnh** — gắn thẻ tự do cho từng ảnh, lọc lưới ảnh theo thẻ. Thẻ nằm trong bản ghi chỉnh sửa nên đi theo `/changes`, lịch sử chỉnh sửa và khôi phục: [docs/tags.md](docs/tags.md).
- **Đổi tên hàng loạt** — đặt tên ảnh của cả buổi chụp theo mẫu (`{ten}`, `{ngay}`, `{so}`, `{goc}`), nguyên tử trong một giao dịch, tên mới đồng bộ qua revision: [docs/batch-rename.md](docs/batch-rename.md).
- **Bảng ghép ảnh** — server dựng một ảnh JPEG dạng lưới cho buổi chụp (có nhãn tên ảnh, sao/cờ), app tải qua module native rồi mở chia sẻ: [docs/contact-sheet.md](docs/contact-sheet.md).
- **Nhật ký hoạt động** — ghi các thao tác bảo mật của tài khoản (đăng nhập, bật/tắt TOTP, xoá buổi chụp, tạo/xoá preset…) theo kiểu best-effort và hiển thị trong Cài đặt: [docs/audit-log.md](docs/audit-log.md).
- **Sổ khách hàng** — tên, điện thoại, email, ghi chú; gắn nhiều buổi chụp với một khách; xoá khách không xoá buổi chụp: [docs/clients.md](docs/clients.md).

## Trạng thái

| Phần | Trạng thái |
|---|---|
| Thẻ ảnh, đổi tên hàng loạt, bảng ghép ảnh | ✅ Server + app; test với Postgres và MinIO thật |
| Nhật ký hoạt động | ✅ Server + app; ghi best-effort, không chặn thao tác chính |
| Pipeline màu + chỉnh màu | ✅ Test đối chiếu thiết bị/server; chưa xem trên máy thật |
| API đồng bộ, tài khoản, asset, preset | ✅ Test với Postgres và MinIO thật |
| Xuất ảnh, gợi ý chọn ảnh, album cho khách | ✅ Chạy trên server thật; chỉ đọc được JPEG, **không giải mã RAW** |
| Giao diện mobile | ✅ Nối API thật, bấm được trên trình duyệt |
| Luồng tether | ✅ Với máy ảnh giả; **chưa tether được với máy thật** |
| Dự án Xcode | ✅ Build và mở được trên simulator iOS 27.3 (Xcode 27.3), hiện màn hình đăng nhập; **chưa chạy trên máy thật** |
| Native module capture | ⚠️ `CascableBackend` là khung sườn, chờ SDK |
| Đăng nhập Apple/Google | ⚠️ Có trong app iOS nhưng **chưa thử với Apple/Google thật**; tắt mặc định, xem `mobile/ios/SignIn/README.md` |
| Mua gói dung lượng (iOS) | ⚠️ Test bằng StoreKitTest trên simulator; **chưa mua thử qua Sandbox của Apple** |
| Nhập ảnh có sẵn trên thẻ | ✅ Với máy ảnh giả; người dùng tự chọn từng tấm hoặc từng ngày |
| Giữ đăng nhập | ⚠️ iOS: đã viết bằng Keychain, **chưa chạy trên máy thật**. Android: tắt app là phải đăng nhập lại |
| Google Drive | ⚠️ Xem, xuất, chọn ảnh và album đều chạy, nhưng mới test với Google giả; phần tải ảnh native **chưa chạy trên máy thật** |

Đường đi của một tấm ảnh đã nối liền: máy ảnh → native module → adapter →
`useTether` → lưới ảnh, và metadata → `images/batch`. Thứ chưa kiểm chứng được
là đầu bên kia — CascableCore với máy ảnh thật. 5 việc dưới đây phải xong trước,
vì kết quả có thể thay đổi kiến trúc.

### Việc phải làm, theo thứ tự

1. Chuẩn bị body và thiết bị test **trước**, rồi mới kích hoạt **trial 30 ngày CascableCore** (`developer.cascable.se`) — đồng hồ chạy ngay khi kích hoạt
2. **Song song:** liên hệ Cascable về giá và partnership criteria — **họ có quyền từ chối**, đây là rủi ro dự án số một
3. Test đúng danh sách body, đặc biệt Z6III / Z5II / Z50II / Zf / ZR — bảng compatibility công khai mới chỉ xác nhận cho Cascable Studio, chưa cho SDK
4. Đo thời gian từ lúc bấm máy đến lúc preview hiện trên điện thoại, qua USB-C và qua WiFi
5. Kiểm chứng `previewWithoutFullDownload` — nếu CascableCore bắt buộc tải cả file RAW mới đọc được preview nhúng, **toàn bộ chiến lược lưu trữ phải thiết kế lại**

## Chuyển sang máy khác

Gần như mọi thứ cần thiết đã nằm trong repo — ADR, quy ước, `.env.example`, và cả
skill với nghiên cứu đã kiểm chứng. Xem [docs/setup.md](docs/setup.md) cho các
bước đầy đủ, gồm cả những thứ KHÔNG đi theo repo (bí mật, dữ liệu Docker, bộ nhớ
Claude, lịch sử phiên).

## Yêu cầu môi trường

Go 1.23+ (đã kiểm thử với 1.26.7), Node 20+. Phía mobile cần
`@shopify/react-native-skia` và React Native New Architecture (Turbo Modules).

```bash
cp .env.example .env
openssl rand -base64 32     # dán vào STORAGE_SECRET_KEY
docker compose up -d
cd backend && go test -count=1 ./...
```

Server đọc `.env` ở thư mục hiện tại hoặc thư mục cha. Biến môi trường đã đặt sẵn
luôn thắng file, nên cấu hình thật trên production không bị file lỡ tay commit đè lên.

## Giấy phép

Proprietary — Copyright (c) 2026 PTH-IT. All rights reserved. Xem [LICENSE](LICENSE).

Giấy phép của **thư viện bên thứ ba không bị thay thế** bởi thông báo này. CascableCore cần license thương mại riêng; model AI có bản hạn chế thương mại. Phải rà soát trước khi phát hành — xem [ADR 0001](docs/adr/0001-capture-strategy.md) và `ai-features.md` trong skill.
