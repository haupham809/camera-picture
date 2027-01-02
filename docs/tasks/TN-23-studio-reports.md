# TN-23 — Báo cáo doanh thu & kinh doanh studio

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/studio-reports` |
| Đợt | 8 — thương mại hoá |
| Migration được cấp | — |
| Vùng file chính | backend/internal (gói báo cáo mới + store/pg + memory), api, mobile màn hình báo cáo, preview tests |
| Pull request | [#61](https://github.com/haupham809/camera-picture/pull/61) |

## Vì sao

Studio đã có đơn ảnh (TN-18), đối soát chuyển khoản (TN-20), đặt lịch cọc (TN-22) nhưng chưa có
chỗ nhìn tổng thể: tháng này thu bao nhiêu, còn bao nhiêu đơn chưa thu tiền, cọc đặt lịch vào bao
nhiêu, gói/cỡ in nào bán chạy. Báo cáo doanh thu giúp chủ studio quản lý tiền và bán thêm dịch vụ.

## Phạm vi

- Báo cáo theo studio (chủ tài khoản studio), có bộ lọc thời gian `from`/`to` (RFC3339 hoặc ngày,
  quy ước UTC ghi rõ) và gom nhóm theo ngày/tháng (hoặc khoá cố định tuỳ chọn; ghi rõ múi giờ/UTC
  trong docs): tổng doanh thu đã nhận từ đơn ảnh (dựa trên `photo_payments`/`photo_orders` đã
  thanh toán, tránh đếm trùng giao dịch/đơn), số đơn/tổng giá trị đơn tạo mới, doanh thu theo
  ngày/tháng, đơn chưa thu tiền (chờ/đã xác nhận chưa trả) + tổng còn nợ, cọc đặt lịch đã nhận
  và giá trị dự kiến còn lại, số yêu cầu đặt lịch theo trạng thái, chia theo cỡ in/dịch vụ/gói
  (snapshot trong đơn/yêu cầu — không phụ thuộc cấu hình hiện tại đã đổi), giá trị trung bình mỗi
  đơn; tránh đếm trùng/loại trừ đơn huỷ; không lộ email/SĐT khách trong báo cáo tổng hợp (nếu có
  top khách thì cần quyền phù hợp). Mọi số liệu phải đúng với dữ liệu thật, có test với dữ liệu
  tổng hợp nhiều tháng/trạng thái/giao dịch trùng.
- Hiệu năng: tổng hợp ở Postgres bằng truy vấn SQL gọn (vài truy vấn aggregate có chỉ mục sẵn
  hoặc tận dụng index; không kéo từng dòng về Go cho 5.000 đơn), bản bộ nhớ cùng ngữ nghĩa;
  conformance memory+pg. Không migration (nếu thật cần index thì dừng và ghi rõ, không tự thêm số).
- API có xác thực + lớp `authz` studio: chỉ **chủ studio** (hoặc quyền tài chính tương ứng trong
  authz — chọn và ghi rõ; editor/viewer không xem doanh thu, người ngoài 404 như cũ), trả JSON có
  cấu trúc ổn định; xuất CSV tải được cho cùng bộ lọc (UTF-8 BOM hoặc ghi rõ, số định dạng không
  lỗi Excel tiếng Việt); validate khoảng ngày (from ≤ to, giới hạn độ dài hợp lý), rate limit nhẹ.
- Mobile: màn hình “Báo cáo doanh thu” cho chủ studio (trong Cài đặt/SessionTools): chọn khoảng
  nhanh (tháng này, tháng trước, quý, tuỳ chọn từ-đến), tổng quan (đã thu, chưa thu, cọc, số đơn,
  trung bình/đơn), biểu đồ cột đơn giản bằng View (không thêm thư viện), bảng theo cỡ in/dịch vụ,
  nút tải CSV; state/controller thuần testable không React; **i18n vi/en** cho mọi chuỗi mới
  (mobile/src/i18n/{vi,en}.ts, en.ts đủ khoá cho tsc); API client; tsc.
- Tài liệu `docs/studio-reports.md`: định nghĩa từng chỉ số (doanh thu đã thu/thiếu thu/cọc, cách
  tránh đếm trùng, múi giờ UTC), ví dụ JSON/CSV, giới hạn trung thực (không phải kế toán chính
  thức, chưa gồm thuế/phí ngân hàng/hoàn tiền, chưa gộp tiền mặt ngoài luồng); README 1–2 dòng.
- Test: Go conformance memory+pg với dữ liệu nhiều trạng thái (đơn chưa trả, trả một phần/lệch,
  giao dịch trùng, đơn huỷ, đặt lịch chờ/đã cọc/huỷ), authz owner/editor/viewer/người ngoài, khoảng
  ngày sai, CSV, test 5.000 đơn nhanh, preview tests, itest thật (tạo đơn + giao dịch qua API/đối
  soát + booking → báo cáo khớp tổng). Không thêm dependency, không migration.

## Xong khi

- [x] Chỉ số doanh thu/đơn/cọc/đặt lịch đúng, không đếm trùng, khớp bộ lọc thời gian
- [x] Chỉ chủ studio xem được; editor/viewer/người ngoài đúng quy ước authz/404
- [x] Báo cáo 5.000 đơn nhanh (SQL aggregate, không N+1); CSV tải được
- [x] Mobile có màn hình + biểu đồ + CSV, i18n vi/en; docs rõ giới hạn
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2027-01-02 — gộp origin/develop (TN-24 email thông báo)

- Gộp `origin/develop` (`4c1ae92`, PR #59 `photo_notifications`: gói `internal/notify`,
  email thông báo đơn ảnh/đặt lịch, `NOTIFY_EMAILS`) để PR #61 hết xung đột. Giữ cả hai phía:
  `README.md` có cả dòng `docs/notifications.md` lẫn `docs/studio-reports.md` và cả hai bullet
  tính năng; `preview/itest.ts` giữ `box?.close()` của TN-24 trước `return { owner, other }` của
  báo cáo. Các file dùng chung khác tự gộp đúng: `api.go`/`features.go`/`main.go` có cả
  `SetNotifier` lẫn `SetReports`; `App.tsx`/`StorageScreen.tsx`/`client.ts`/`deviceExport.ts`/
  `features/api.ts`/`i18n/{vi,en}.ts` đủ cả hai tính năng; `preview/package.json` giữ đủ script cũ
  + `studio-reports-test.ts` cuối chuỗi. Không migration mới của báo cáo.
- Đã chạy lại trên cây đã gộp:
  - `bash .claude/skills/camera-code-check/scripts/check.sh --full` → **ĐẠT**.
  - Go: `TEST_DATABASE_URL=…cam_38 TEST_MINIO_ENDPOINT=127.0.0.1:9110 go test -p 2 -count=1 -race
    -timeout 20m -v ./...` → **49 package `ok`, 0 FAIL, 0 SKIP, 0 DATA RACE**, exit 0
    (`r3/t38/test-merged.log`; thêm 1 package `internal/notify` của TN-24).
  - `mobile npx tsc --noEmit` sạch; `preview npm test` đạt toàn bộ (gồm `studio-reports-test.ts`
    101 đạt), `npm run typecheck` sạch, `npx vite build` OK rồi xoá `preview/dist`.
  - Build `backend/cmd/api`, server sạch cổng 8478 (DB `cam_38`, MinIO 9110, bucket `cam-38`,
    `RECEIPT_KEY` + `PAYMENT_WEBHOOK_KEY` giả), `ITEST_STRICT=1` → **539 đạt, 0 hỏng, 0 bỏ qua**
    (`r3/t38/itest-merged.log`); phần kiểm email thông báo của TN-24 trong itest chỉ chạy khi có
    `ITEST_SMTP_PORT` (không đặt ở lượt này, không tính là bỏ qua). Server đã tắt theo pid.

### 2027-01-02

- PR [#61](https://github.com/haupham809/camera-picture/pull/61) vào `develop`; 7 commit trên
  `feature/studio-reports` (backend, test Go, mobile, preview test, itest, docs, nhật ký).
- **Quyết định**
  - Gói mới `backend/internal/reports` tự chứa model + ngữ nghĩa chỉ số + `MemRepo` + `PGRepo` +
    HTTP + CSV; không thêm bảng/cột, không migration, không dependency. Nguồn số liệu là các
    bảng sẵn có: `photo_orders`/`photo_order_items` (TN-18), `paid_amount` + `photo_payments`
    (TN-20), `booking_requests` (TN-22).
  - **Múi giờ/kỳ**: mọi mốc và gom nhóm theo **UTC**, khoảng nửa mở `[from, to)`; `from`/`to` nhận
    RFC3339 hoặc `YYYY-MM-DD` (ngày ở `to` = hết ngày đó UTC, tức 00:00 UTC ngày kế tiếp để
    `from=01/12&to=31/12` gồm trọn tháng); thiếu `to` = hiện tại, thiếu `from` = 30 ngày trước
    `to`; kỳ tối đa 366 ngày; `groupBy=day|month`; bucket rỗng vẫn trả 0. Mobile chọn khoảng nhanh
    theo ngày UTC để khớp máy chủ.
  - **Định nghĩa chỉ số** (ghi đầy đủ ở `docs/studio-reports.md`): đơn `cancelled` bị loại khỏi
    mọi số liệu; doanh thu đã thu = đơn không huỷ có `paid_at` trong kỳ × `COALESCE(paid_amount,
    total)` — mỗi đơn đúng một lần (index duy nhất `photo_payments_one_per_order`), giao dịch
    `unmatched`/`ambiguous`/`underpaid`/`duplicate` không bao giờ được cộng nên nhập lại sao kê hay
    webhook lặp lại không đổi số. Đơn mới/giá trị/trung bình theo `created_at`; công nợ = đơn còn
    mở (`pending`/`confirmed`/`preparing`) tạo trong kỳ chưa thu đủ (gồm chưa trả và trả thiếu).
    Cọc đặt lịch tính theo `deposit_paid_at` (yêu cầu không huỷ); số yêu cầu theo trạng thái, giá
    trị dự kiến còn lại (`price − cọc đã nhận` của yêu cầu `pending`/`confirmed` tạo trong kỳ) và
    breakdown theo gói/cỡ in/dịch vụ dùng **bản chụp** trong dòng đơn/yêu cầu. Báo cáo chỉ có số
    tổng hợp, không trường tên/email/SĐT khách.
  - **Authz**: thêm hành động `authz.ActionFinanceRead` (`finance_read`), chỉ `RoleOwner` được
    phép. Route `GET /v1/studios/{studioID}/reports` và `.../reports.csv` (`studioID` =
    `studioOwnerId`), qua `api.SetReports` → `authz.Authorize` theo đúng studioID: owner 200,
    editor/viewer là thành viên thật nhưng thiếu quyền → `403 forbidden`, người ngoài/studio không
    tồn tại/id sai → `404 not_found`. Chưa bật → `501 not_configured` (đăng ký trong
    `featureRoutes`, thêm vào danh sách route bảo vệ 401). Hạn tốc độ nhẹ 120 lượt/15 phút mỗi tài
    khoản trong RAM → `429 rate_limited` + `Retry-After`.
  - **Hiệu năng**: Postgres chạy đúng **5 truy vấn aggregate cố định** (tổng quan đơn; chuỗi
    ngày/tháng bằng `UNION ALL` + `date_trunc` UTC; dòng đơn theo loại/cỡ; đặt lịch; gói) — không
    N+1, dùng index sẵn có (`gallery_shares(owner_id)`, `photo_order_items(order_id)`,
    `photo_payments(owner_id)`, `booking_requests(user_id)`), không thêm migration. Đo: 5.000 đơn
    + 10.000 dòng đơn + 500 yêu cầu ≈ 23 ms (bộ nhớ ≈ 1 ms).
  - **CSV**: UTF-8 BOM, dấu phẩy, tiêu đề tiếng Việt `Nhóm,Mục,Kỳ,Số lượng,Số tiền (VND)`, số tiền
    là số nguyên VND không dấu phân cách nghìn (Excel mọi miền đọc thành số), cùng bộ lọc, đính
    kèm file `bao-cao-doanh-thu-<from>-<to>.csv`.
  - **Mobile**: `StudioReportsSection` trong Cài đặt (chỉ hiện khi vai trò studio là `owner`):
    4 khoảng (tháng này/tháng trước/quý này/tuỳ chọn), 6 ô tổng quan, số yêu cầu theo trạng thái,
    biểu đồ cột doanh thu bằng `View` (không thư viện), bảng cỡ in/dịch vụ/gói, nút Tải CSV qua
    `DeviceExporter.saveStudioReportCsv` (module native tải file, qua bảng chia sẻ). State/controller
    thuần ở `mobile/src/state/studioReports.ts`; API ở `features/api.ts` + `ApiClient.
    studioReportCsvSource`; i18n đủ khoá `reports_*` + `could_not_download_studio_report` ở
    `vi.ts`/`en.ts`; tự gom theo ngày cho kỳ ≤ 32 ngày, theo tháng cho kỳ dài hơn.
- **Đã thử**
  - Go: `TEST_DATABASE_URL=…cam_38 TEST_MINIO_ENDPOINT=127.0.0.1:9110 go test -p 2 -count=1 -race
    -timeout 20m -v ./...` → **48 package `ok`, 0 FAIL, 0 SKIP, 0 DATA RACE**, exit 0
    (`r3/t38/test.log`; `internal/reports` 4.2 s, `internal/api` 835 s do máy chạy song song nhánh
    khác).
  - Test mới `internal/reports`: conformance memory+pg tháng 12 theo ngày (đơn chưa trả, trả
    thiếu, trả dư, đơn huỷ, đơn giao, giao dịch matched/duplicate/unmatched/underpaid, cỡ in
    snapshot khác nhãn, đặt lịch chờ/đã cọc/huỷ/hoàn tất, studio khác không lẫn), conformance 3
    tháng theo tháng, khoảng rỗng/owner lạ, `ParseQuery` (ngày/RFC3339/default/366 ngày/lỗi), CSV
    (BOM, số nguyên, escape, không PII), 5.000 đơn (đúng 5 truy vấn, pg ~23 ms, bộ nhớ ~1 ms).
  - Test mới `api/studio_reports_http_test.go`: owner 200 đúng số liệu + không PII, CSV đúng
    header/BOM, editor/viewer 403, người ngoài/studio lạ/id sai 404, thiếu token 401, khoảng ngày
    sai 400, thiếu from/to hợp lệ, chưa bật 501, hạn tốc độ 429 + `Retry-After`; `api_test.go`
    thêm 2 route vào danh sách bắt buộc xác thực.
  - Preview: `npm test` (thêm `studio-reports-test.ts` cuối `scripts.test`: từ điển vi/en, khoảng
    UTC, controller thuần gồm phản hồi cũ về muộn và mã lỗi, chuẩn hoá API, nguồn CSV +
    `DeviceExporter`, SSR màn hình vi/en + biểu đồ rỗng + chế độ tuỳ chọn), `npm run typecheck`,
    `npx vite build` (đã xoá `preview/dist`); mobile `npx tsc --noEmit`.
  - Build `backend/cmd/api`, chạy server cổng 8478 (DB `cam_38`, MinIO 9110, bucket `cam-38`,
    thêm `RECEIPT_KEY` + `PAYMENT_WEBHOOK_KEY` giả cho itest khỏi bỏ qua), `ITEST_STRICT=1
    API_BASE=http://127.0.0.1:8478 npx tsx itest.ts` → **539 đạt, 0 hỏng, 0 bỏ qua**: tạo đơn +
    đối soát (khớp/lệch thiếu/trùng) + webhook + đặt lịch (đã cọc/chờ/huỷ) → báo cáo khớp tổng
    (doanh thu, đơn mới, trung bình, công nợ, cọc, trạng thái, cỡ in/dịch vụ/gói, chuỗi ngày,
    không lộ liên hệ khách), khoảng ngày sai 400, người ngoài 404, tải CSV BOM đúng tổng. Server
    đã tắt theo pid.
  - `bash .claude/skills/camera-code-check/scripts/check.sh --full` → ĐẠT.
- **CHƯA kiểm chứng**
  - Chưa bấm tay màn hình “Báo cáo doanh thu” trên app iOS/Android thật (chỉ `tsc` + Node +
    preview SSR); nút Tải CSV trên thiết bị thật (module native tải file rồi mở bảng chia sẻ) chưa
    thử end-to-end, cũng như preview trình duyệt (bản web không có `DeviceExporter` nên nút CSV ẩn).
  - Chưa đo hiệu năng trên Postgres có dữ liệu thật lớn hơn nhiều tháng/nhiều studio; chưa kiểm
    query plan (`EXPLAIN`) — chỉ biết 5 truy vấn cố định, không N+1, ~23 ms cho 5.000 đơn trên máy
    test. `paid_at`/`deposit_paid_at`/`created_at` chưa có index riêng theo studio (không thêm
    migration theo hợp đồng); ở quy mô hiện tại quét theo `owner_id` là đủ.
  - Chưa thử nhiều bản sao server cùng lúc: hạn tốc độ báo cáo nằm trong RAM từng tiến trình.
  - Chưa thử click qua UI preview thật (chỉ SSR): chọn khoảng nhanh, gõ ngày tuỳ chọn, xem biểu đồ
    co giãn trên màn nhỏ.
- **Việc còn lại**
  - Thử tay trên simulator/thiết bị: mở Cài đặt bằng tài khoản chủ → chọn từng khoảng, xem biểu
    đồ, tải CSV mở bằng Excel/Sheets; kiểm với tài khoản editor/viewer (không thấy mục này).
  - Khi cần mở rộng: lọc theo múi giờ studio, so sánh kỳ trước, top khách (cần quyền riêng), hoàn
    tiền/chiết khấu — hiện đã ghi rõ là ngoài phạm vi trong `docs/studio-reports.md`.
