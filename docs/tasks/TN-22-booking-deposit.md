# TN-22 — Đặt lịch buổi chụp & cọc VietQR

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/booking-deposit` |
| Đợt | 7 — thương mại hoá trực tiếp |
| Migration được cấp | `0052_booking_deposit.sql` |
| Vùng file chính | gói mới backend/internal/booking (Go + web), api, mobile Cài đặt/Sessions, preview tests |
| Pull request | [#56](https://github.com/haupham809/camera-picture/pull/56) |

## Vì sao

Studio nhận khách mới qua link đặt lịch: khách chọn gói dịch vụ, ngày giờ mong muốn, để lại liên hệ và
chuyển **tiền cọc qua VietQR** ngay trên trang; studio xác nhận yêu cầu rồi biến thành khách hàng +
buổi chụp. Đây là nguồn thu đầu tiên của quy trình, bổ trợ TN-18 (bán ảnh sau buổi chụp) và TN-06
(sổ khách hàng).

## Phạm vi

- Studio cấu hình: danh sách gói dịch vụ (tên, mô tả, thời lượng phút, giá VND, tiền cọc VND ≤ giá,
  bật/tắt), thông tin nhận chuyển khoản + lời nhắn (dùng chung/cấu hình tương tự TN-18 nếu hợp lý),
  và tạo một hoặc nhiều link đặt lịch (token chỉ lưu hash, có hạn/thu hồi/bật-tắt, tiêu đề tuỳ
  chọn — giống nguyên tắc link album). Authz studio: owner/editor quản lý gói/link/yêu cầu; viewer
  đọc theo quy ước; người ngoài 404.
- Trang công khai `/book/{token}` (template/JS riêng nhúng cùng cơ chế CSP hash + Trusted Types, không
  innerHTML/script/style ngoài; **i18n vi/en theo ngôn ngữ trình duyệt** như trang album/404):
  khách chọn gói, ngày/giờ mong muốn (không cần lịch trống thật — studio xác nhận sau), tên + SĐT
  + email (tuỳ chọn) + ghi chú → gửi yêu cầu → nhận mã yêu cầu + thông tin chuyển khoản + **mã
  VietQR (EMVCo/Napas 247)** cho tiền cọc (dùng/tham chiếu cách TN-18 đã làm; nếu tiền cọc = 0
  thì bỏ qua VietQR), tra cứu trạng thái bằng mã yêu cầu; link sai/hết hạn/thu hồi đều 404 như
  nhau; chống spam/thổi phồng: validate chặt, giới hạn độ dài, rate limit theo link, giới hạn số
  yêu cầu mở/ngày hợp lý, idempotency khi bấm trùng.
- Quy trình studio: danh sách/chi tiết yêu cầu đặt lịch (khách, gói, ngày giờ mong muốn, ghi chú,
  trạng thái: chờ xác nhận → đã xác nhận → đã huỷ/hoàn tất), đánh dấu đã nhận cọc thủ công (hoặc
  nhận từ đối soát TN-20 nếu đã merge — không bắt buộc phụ thuộc), xác nhận/huỷ; **tạo khách hàng +
  buổi chụp từ yêu cầu** (tái dùng API/store sổ khách hàng TN-06; một lần bấm, idempotent, không
  tạo trùng nếu bấm lại; liên kết hai chiều yêu cầu ↔ khách/buổi; tên/SĐT/email điền sẵn; ngày
  chụp = ngày mong muốn nếu có). Huỷ yêu cầu không xoá khách/buổi đã tạo tự động (tài liệu rõ).
- Migration duy nhất `0052_booking_deposit.sql` (additive): bảng gói dịch vụ, link đặt lịch (hash
  token), yêu cầu đặt lịch (snapshot gói/giá/cọc, liên hệ khách, ngày giờ mong muốn, mã yêu cầu,
  trạng thái, thông tin cọc/mã giao dịch, liên kết client/session nếu có; không lưu IP) + bộ nhớ +
  conformance memory+pg. Dữ liệu khách hàng mới → cập nhật
  `backend/internal/legal/web/privacy.html` + `legal_test.go`; `store/pg/account_export.go` +
  `account_test.go` (export + xoá tài khoản cascade/xử lý liên kết).
- Mobile: khu “Đặt lịch chụp” trong Cài đặt/Buổi chụp: quản lý gói dịch vụ, tạo/chia sẻ/thu hồi link
  đặt lịch, danh sách yêu cầu (trạng thái, khách, gói, giờ, xác nhận/đã cọc/huỷ, tạo khách + buổi
  chụp); state/controller thuần testable không React; **i18n vi/en** cho mọi chuỗi mới; API client;
  tsc.
- Tài liệu `docs/booking.md`: mô hình, luồng khách/studio, VietQR cọc, xử lý trùng/huỷ/liên kết
  khách-buổi, giới hạn trung thực (không quản lý lịch trống thật, không tự đối soát ngân hàng nếu
  chưa nối TN-20, chưa gửi email/SMS nhắc hẹn); README 1–2 dòng.
- Test: Go parser/validate, store conformance memory+pg (link token hash/expiry/revoke, trạng thái
  yêu cầu, idempotent tạo khách-buổi), VietQR cọc, trang công khai vi/en + CSP hash + 404 đồng
  nhất + rate limit, authz 4 vai trò, privacy/legal/export, preview tests, itest thật (tạo gói +
  link → khách gửi yêu cầu → nhận mã/VietQR → studio xác nhận + tạo khách/buổi → kiểm sổ khách có
  khách và buổi liên kết; thu hồi link 404; bấm tạo lần hai không nhân bản). Không thêm dependency.

## Xong khi

- [x] Khách gửi yêu cầu đặt lịch trên link công khai vi/en, nhận mã + VietQR cọc đúng chuẩn, tra
      cứu được trạng thái; link thu hồi/hết hạn 404 như nhau
- [x] Studio quản lý gói/link/yêu cầu, xác nhận cọc thủ công, tạo khách + buổi chụp idempotent
- [x] Dữ liệu mới trong privacy + export/xoá tài khoản + legal; authz studio đúng vai trò
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

### 2026-12-30 — gộp origin/develop (TN-20 đối soát, TN-21 preset studio)

- Gộp `origin/develop` (63d1b4f: PR #57 `photo_payments` 0050, PR #55 `studio_presets` 0051, sửa
  `recovery_http_test.go` dùng bcrypt MinCost). Giữ nguyên migration đặt lịch `0052_booking_deposit.sql`
  sau 0050/0051.
- Đã giải xung đột giữ cả hai phía: `README.md` (đường dẫn + mô tả tính năng), `privacy.html`/`legal_test.go`
  (bảng booking* + đối soát chuyển khoản + preset studio; dòng “Xoá preset” theo bản develop và thêm
  hai dòng thu hồi/huỷ đặt lịch), `store/pg/account_export.go` + `account_test.go` (mục xuất và dữ liệu
  mẫu đủ booking* lẫn photo_payments), `mobile/src/api/client.ts` (mã lỗi `booking_state` + payment/
  webhook), `features/api.ts` (kiểu đặt lịch + đối soát), `i18n/{vi,en}.ts` (đủ khoá cả hai), `App.tsx`
  (controller/actions/effect/props của cả đặt lịch lẫn đối soát), `StorageScreen.tsx` (render cả
  `BookingSection` và `PhotoPaymentsSection`), `preview/package.json` (scripts.test giữ toàn bộ chuỗi cũ
  + `photo-payments-test.ts`, `studio-presets-test.ts`, rồi `booking-test.ts` cuối).
- Đã chạy lại trên cây đã gộp:
  - `bash .claude/skills/camera-code-check/scripts/check.sh --full` → **ĐẠT** (mục migration từ 0052
    nay đúng số liên tục; 4 commit trước gộp + merge hợp lệ).
  - `go test -p 2 -count=1 -race -timeout 20m -v ./...` với `cam_36` + MinIO 9110 → **47 package ok,
    0 FAIL, 0 SKIP, 0 DATA RACE**, exit 0 (`r3/t36/test-merged.log`).
  - `mobile npx tsc --noEmit` sạch; `preview npm test` đạt toàn bộ (gồm booking-test 105 đạt),
    `npm run typecheck` sạch, `npx vite build` OK rồi xoá `preview/dist`.
  - Server sạch cổng 8476 (DB `cam_36`, bucket `cam-36`, thêm `RECEIPT_KEY` + `PAYMENT_WEBHOOK_KEY`
    giả cho itest): `ITEST_STRICT=1 ... npx tsx itest.ts` → **529 đạt, 0 hỏng, 0 bỏ qua**
    (`r3/t36/itest-merged.log`); server đã tắt theo pid.
- Phần chưa kiểm chứng vẫn như mục dưới (chưa quét VietQR bằng app ngân hàng, chưa bấm tay trang
  `/book` trên trình duyệt/điện thoại, chưa chạy app thật).

### 2026-12-30

- **Quyết định**
  - Gói mới `backend/internal/booking` tự chứa model + HTTP + web; migration duy nhất
    `0052_booking_deposit.sql` chỉ thêm bảng `booking_settings`, `booking_packages`, `booking_links`,
    `booking_requests` (token chỉ lưu hash; yêu cầu chụp bản gói/giá/cọc; không có cột IP).
  - Tách phần dùng chung VietQR (TLV/CRC + bộ mã hoá QR) sang `backend/internal/vietqr`; không sửa
    hành vi TN-18. Tiền cọc 0 thì không dựng payment/VietQR.
  - Rate limit + trần yêu cầu mở/ngày: bộ đếm 20 lượt tạo + 120 lượt tra cứu / 15 phút theo link +
    IP đã băm nằm trong bộ nhớ tiến trình; trần theo link 500 yêu cầu tổng và 30 yêu cầu
    `pending`/`confirmed` mỗi ngày UTC kiểm trong giao dịch khi tạo (Postgres + bộ nhớ cùng luật).
  - `convert` tạo khách + buổi chụp trong CÙNG giao dịch khoá dòng yêu cầu, ghi thẳng bảng
    `clients`/`sessions` của TN-06 (dùng `internal/clients.Normalize`), liên kết `client_id`/
    `session_id` hai chiều (yêu cầu trả id; lọc `?clientId=&sessionId=`); gọi lại trả bản cũ
    (`created:false`). Huỷ yêu cầu không xoá khách/buổi, giữ liên kết; yêu cầu đã huỷ chưa tạo thì
    `409 booking_state`. Ngày chụp = ngày mong muốn + giờ (hiểu UTC; ghi rõ trong docs).
  - Trang `/book/{token}`: template/CSS/JS riêng dưới `booking/web` (i18n.js + rules.js + app.js),
    nhúng một khối script/style nên CSP hash + Trusted Types giống trang album, không innerHTML;
    ngôn ngữ theo `Accept-Language` (vi ưu tiên, còn lại en, thiếu header vi); sai/hết hạn/thu hồi/tắt
    trả cùng một trang 404 và cùng JSON `404 not_found`.
  - Authz dùng chung `authz.AuthorizeActive` qua `Resolve` trong `api.SetBooking`: owner/editor quản
    lý, viewer đọc, thiếu vai trò `403 forbidden`, người ngoài 404. Route studio đăng ký trong
    `featureRoutes` (nil → 501 `not_configured`), bật độc lập với MinIO (chỉ cần Postgres +
    `PUBLIC_BASE_URL`).
  - Mobile: `BookingController` + luật kiểm thuần ở `mobile/src/state/booking.ts` (không React), khu
    “Đặt lịch chụp” trong Cài đặt (`BookingSection.tsx`), lời gọi API ở `features/api.ts`, đủ khoá
    vi/en; thêm `'booking_state'` vào `ApiErrorCode` và `errorText`.
- **Đã thử (trong worktree)**
  - `bash .claude/skills/camera-code-check/scripts/check.sh --full`: gofmt, go vet, tsc mobile,
    typecheck preview, luật Cascable, file cấm, HALD đều sạch; **1 lỗi** ở kiểm migration: script đòi
    số liên tục từ 0050 (số lớn nhất trên develop là 0049) nên báo `0052_booking_deposit.sql` — đây
    là số lead cấp, 0050/0051 thuộc nhánh song song khác; không đổi số.
  - Go: `TEST_DATABASE_URL=…cam_36 TEST_MINIO_ENDPOINT=127.0.0.1:9110 go test -p 2 -count=1 -race
    -timeout 20m -v ./...` → 47 package `ok`, 0 FAIL, 0 SKIP. Test mới: `internal/vietqr`
    (CRC/TLV/ma trận), `internal/booking` (validate gói/cấu hình/khách/ngày giờ, chuyển trạng thái,
    conformance memory+pg: settings/gói/link hash-hạn-thu hồi-tắt, yêu cầu idempotent/trần ngày,
    trạng thái, cọc thủ công, convert idempotent + liên kết khách/buổi thật, huỷ không xoá; HTTP:
    trang vi/en + CSP hash/Trusted Types, 404 đồng nhất sai/hết hạn/thu hồi/tắt, info, validate,
    VietQR + CRC, gói không cọc không QR, tra cứu, rate limit + trần ngày, authz studio 4 vai trò ở
    `api/booking_http_test.go`); legal/privacy (`TestPrivacyCoversEveryTable`), `internal/store/pg`
    export (4 mục `booking*`, không lộ token hash) + xoá tài khoản cascade (`TestNoRowSurvives…`,
    `TestExportCoversEveryTable`, `TestExportIsOwnCompleteAndHasNoSecrets`); `api` cập nhật danh
    sách route bảo vệ (401) và route 501 khi tắt.
  - Preview: `npm test` (thêm `booking-test.ts` nối cuối `scripts.test`: luật kiểm, controller thuần
    gồm bấm trùng convert, lời gọi API, rules.js/i18n.js trang khách, SSR `BookingSection` vi/en),
    `npm run typecheck`, `npx vite build` (đã xoá `preview/dist`); mobile `npx tsc --noEmit`.
  - Build `backend/cmd/api`, chạy cổng 8476 (DB `cam_36`, bucket `cam-36`, thêm `RECEIPT_KEY` để
    itest không bỏ qua phần biên nhận), `ITEST_STRICT=1 API_BASE=http://127.0.0.1:8476 npx tsx
    itest.ts`: **474 đạt, 0 hỏng, 0 bỏ qua** (gồm tạo gói + link → khách gửi yêu cầu → mã/VietQR/CRC
    → tra cứu → studio xác nhận + đã cọc + tạo khách/buổi → kiểm sổ khách có khách + buổi liên kết →
    bấm tạo lần hai `created:false` không nhân bản → huỷ yêu cầu giữ khách/buổi → thu hồi/tắt link
    404 như link sai → gói tắt không hiện). Server đã tắt theo pid.
  - Smoke riêng bằng Python urllib: trang `/book` en/vi (Content-Language, tiêu đề, CSP hash +
    Trusted Types), `/info`, gửi yêu cầu (201, `BK-`, VietQR `000201`, QR size 49), gửi lại (200 cùng
    mã), tra cứu, link sai 404 en.
- **CHƯA kiểm chứng**
  - Chưa quét VietQR cọc bằng app ngân hàng thật; mới kiểm TLV/CRC/ma trận QR bằng test.
  - Chưa mở trang `/book/{token}` bằng trình duyệt thật để bấm tay (chọn gói, vẽ canvas QR, lưu mã
    trong localStorage, tra cứu lại); mới kiểm HTML/JS qua test Go, Vite Node và fetch HTTP.
  - Chưa chạy app iOS/Android thật cho khu “Đặt lịch chụp” (chỉ `tsc` + Node/preview SSR); chưa
    xcodebuild vì không sửa Swift.
  - Chưa thử nhiều bản sao server cùng lúc: bộ đếm rate limit nằm trong RAM từng tiến trình.
  - Chưa thử với trình duyệt tắt JavaScript/trình duyệt cũ không hỗ trợ `:has()` (chỉ ảnh hưởng
    viền gói đang chọn).
- **Việc còn lại**
  - Thử tay trang `/book` vi/en trên trình duyệt + điện thoại, quét VietQR bằng app ngân hàng.
  - Cân nhắc nối đối soát TN-20 (nếu merge) để tự đánh dấu đã nhận cọc; gửi email/SMS nhắc hẹn.
  - Khi gộp các nhánh song song: xác nhận số migration 0050/0051 không bị chiếm trùng (đã cấp 0052).
