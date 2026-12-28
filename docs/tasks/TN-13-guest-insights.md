# TN-13 — Thấu hiểu khách xem ảnh

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/guest-insights` |
| Đợt | 4 — tính năng nâng cao |
| Migration được cấp | `0043_guest_insights.sql` |
| Vùng file chính | backend/internal/gallery (Go + web), mobile màn hình duyệt/chia sẻ, preview tests |
| Pull request | #37 |

## Vì sao

Nhiếp ảnh gia hiện chỉ biết ảnh nào khách thả tim. Không biết khách mở ảnh nào lâu nhất, xem lại ảnh
nào nhiều lần, ảnh nào bị bỏ qua, hay lúc nào có người vừa mở album — những thứ ảnh hưởng trực tiếp
tới việc chốt ảnh và nhắc khéo khách. Đây là năng lực riêng của hfoto: đo mức chú ý trên album
trực tuyến mà không theo dõi riêng tư từng người.

## Phạm vi

- Trang khách (`/g/{token}`) đo theo từng ảnh khi khách mở ảnh ở chế độ xem lớn: số lượt mở, tổng
  thời gian dừng (chỉ đếm khi tab đang hiện, không đếm lúc ẩn tab), và lượt xem lại. Gửi gộp theo
  lô bằng `fetch` cùng origin, fire-and-forget (trang không hỏng nếu lỗi mạng), tôn trọng
  `navigator.sendBeacon` nếu có; có trần thời gian mỗi lượt và giới hạn kích thước request.
- Chỉ lưu tổng hợp theo (link, ảnh): lượt mở, tổng thời gian dừng, lượt xem lại, không lưu lịch sử
  từng người xem hay địa chỉ IP. Mọi sự kiện phải qua cùng điều kiện của `/photos` (token hợp lệ,
  mở khoá mật khẩu, bộ lọc sao/cờ/chốt, hết hạn/thu hồi) và chỉ nhận ảnh thuộc đúng link đó; link
  không hợp lệ/thu hồi/hết hạn trả 404 như mọi route công khai. Có hạn tốc độ và trần số liệu để
  không thổi phồng hay làm nghẽn.
- API cho chủ album: xem thống kê của một link (ảnh nào được xem lâu/nhiều nhất, ảnh bị bỏ qua, đếm
  tổng lượt mở, tổng thời gian) — chỉ link của CHÍNH chủ tài khoản, người ngoài nhận 404 như cũ.
- "Khách đang xem": trong bộ nhớ tiến trình (không cần lưu DB), biết hiện có bao nhiêu người đang
  mở album / đang xem ảnh nào; API cho chủ album đọc trạng thái đó. Có thể báo qua kênh sự kiện sẵn
  có của buổi chụp nếu gọn, hoặc để app hỏi lại khi người dùng đang mở màn hình đó.
- Mobile: trong màn hình quản lý link/chia sẻ, hiện cho chủ album: "Đang có N khách xem", bảng ảnh
  khách xem lâu nhất và ảnh bị bỏ qua (kèm số lượt mở/thời gian), nút làm mới; state/controller
  test bằng preview harness, không thêm dependency; tsc sạch.
- Quyền riêng tư: nếu thêm bảng/dữ liệu mới phải cập nhật `backend/internal/legal/web/privacy.html`
  và `legal_test.go` theo `TestPrivacyCoversEveryTable` — nói đúng thực tế (chỉ lưu tổng hợp theo
  link+ảnh, không lưu IP hay lịch sử từng người xem; ghi rõ khách có thể có liên kết ẩn danh theo
  link như hiện có cho yêu thích/nhận xét).
- Tài liệu: `docs/guest-insights.md` — cách đo, dữ liệu lưu, giới hạn, quyền riêng tư, cách dùng.

## Xong khi

- [x] Test handler: chỉ ảnh thuộc link và lọt bộ lọc mới được ghi; link sai/thu hồi/hết hạn/chưa mở
      khoá mật khẩu không ghi được; chống thổi phồng (trần thời gian, lượt, hạn tốc độ)
- [x] Owner chỉ đọc được thống kê/presence của link mình; người ngoài 404
- [x] "Khách đang xem" hoạt động và tự hết hạn khi khách không còn gửi nhịp
- [x] Trang khách có test JS thuần cho logic đo/gửi gộp; itest với server thật
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

**2026-12-28**

Quyết định:

- Migration `0043_guest_insights.sql` chỉ thêm bảng `gallery_insights(share_id, image_id, opens,
  reopen, dwell_ms, updated_at)` khoá chính `(share_id, image_id)`, xoá dây chuyền theo link và
  ảnh. Không có cột nào cho cookie người xem, mã tab, từng lượt hay IP.
- Sự kiện là một lượt xem đã đóng `{imageId, reopen, dwellMs}`; máy chủ cộng `opens += 1`,
  `reopen += 1` nếu `reopen`, `dwell_ms += dwellMs`. Trang khách tự quyết `reopen` bằng bộ nhớ
  ảnh đã mở trong tab. Event của ảnh không lọt bộ lọc/không thuộc link bị bỏ qua, không tạo dòng.
- Route công khai `POST /g/{token}/insights` (lô 1–20 sự kiện, body ≤ 16KB có sẵn, trả 204) và
  `POST /g/{token}/presence` (`{viewer,imageId}`, trả 204). Cả hai đi qua `open()` như `/photos`:
  link sai/hết hạn/thu hồi 404 giống nhau, chưa mở khoá mật khẩu 401 `password_required`.
- Chống thổi phồng: cắt mỗi sự kiện ở 120 giây (cả trang khách lẫn máy chủ), trần cộng dồn mỗi ảnh
  1.000.000 lượt mở / 1.000.000 lượt xem lại / 30 ngày, tối đa 20 sự kiện/request, hạn tốc độ
  300 request/15 phút/link qua `gallery_hits` khoá `ins` — chỉ theo link, không băm IP cho tính
  năng này (vượt trả 429 `rate_limited` + `Retry-After`).
- Presence nằm trong RAM của tiến trình (`presenceBoard` trong `gallery/insights.go`), tối đa
  2000 mã khách/link, hết hạn sau 45 giây không có nhịp; không ghi DB, không phát qua hub sự kiện
  mà app chủ album tự hỏi lại mỗi 10 giây khi bảng thống kê đang mở.
- `GET /v1/shares/{shareID}/insights` chỉ chủ link đọc được (người khác 404). Trả `totals`,
  `photos` gồm MỌI ảnh link hiện còn cho thấy (ảnh chưa mở có `opens=0` để nhận ra ảnh bị bỏ
  qua), `hiddenImages` đếm ảnh đã có số liệu nhưng bị loại/xoá/không còn lọt bộ lọc (không lộ
  chi tiết), và `watching` (số khách + theo ảnh lúc gọi).
- Trang khách thêm `web/insights.js` (luật thuần: `createTracker` đo theo tab hiện/ẩn, cắt trần,
  gom lô ≤20 sự kiện/≤4096 byte, `presenceBody`, `newViewerId`), nhúng chung khối `<script>` với
  `picks.js`/`live.js`/`app.js` nên CSP hash + Trusted Types giữ nguyên, không innerHTML/script
  ngoài. Gửi fire-and-forget bằng `fetch keepalive`, ẩn/đóng trang dùng `navigator.sendBeacon`
  nếu có; lỗi mạng không bao giờ hiện toast hay làm hỏng trang.
- Mobile: `getShareInsights` trong `features/api.ts`, module thuần + controller `GuestInsights`
  (`features/share/insights.ts`: xếp hạng `rankAttention`, `formatDwell`, `watchingText`, tự làm
  mới 10 giây, dừng khi rời màn hình), bảng "Thống kê xem ảnh" trong `SharePanel` (đang có N
  khách xem, ảnh xem lâu nhất, ảnh bị bỏ qua kèm lượt mở/thời gian, nút Làm mới/Ẩn) nối ở
  `SessionTools`. Không thêm dependency.
- Quyền riêng tư: cập nhật `privacy.html` (mục 3 và mục 6, ngày bản 28/12/2026) + `legal_test.go`
  (`disclosed["gallery_insights"]`). Tài liệu `docs/guest-insights.md`; README thêm 2 dòng.
- File dùng chung chạm thêm: `backend/internal/store/pg/account_export.go` thêm mục
  `clientInsights` (tổng hợp theo link+ảnh của chính chủ) và `account_test.go` thêm mẫu
  `gallery_insights` vào `seedEverything`, để khoá ngoại cascade đi theo xoá tài khoản và
  `TestNoRowSurvivesAccountDeletion`/`TestExportCoversEveryTable` vẫn xanh. `preview/package.json`
  nối `tsx insights-test.ts` vào cuối `scripts.test`; `preview/itest.ts` thêm 3 check.

Đã thử/kiểm chứng:

- `backend`: `gofmt`/`go vet` sạch; test mới `TestRepoInsights` (chạy cả memory+pg: lọc, trần
  cộng dồn, ảnh bị loại/xoá → `hiddenImages`, ownership 404), `TestRepoInsightsConcurrent`,
  `TestInsightsHTTP`, `TestInsightsPasswordRevokeExpiry`, `TestInsightsFloodLimit`,
  `TestInsightsPresence`; cập nhật `TestUniform404`, `TestOwnerRoutesAreProtected`,
  `TestPrivacyCoversEveryTable`.
- `mobile`: `npx tsc --noEmit` sạch. `preview`: `npm run typecheck` sạch; thêm
  `preview/insights-test.ts` (29 kiểm tra đạt: đo tab ẩn, trần, xem lại, gom lô/kích thước,
  presence, xếp hạng, controller tự làm mới, API chịu null) đã nối cuối `scripts.test` trong
  `preview/package.json`; `npm test` và `vite build` đạt.
- `itest`: chạy server thật (Postgres cam_19 + MinIO), `ITEST_STRICT=1` 272 đạt, 0 hỏng, 0 bỏ
  qua, gồm gửi lô sự kiện + nhịp đang xem từ trang khách → chủ album đọc thống kê → thu hồi link
  trả 404.

Chưa kiểm chứng:

- Chưa mở trang `/g/{token}` trong trình duyệt thật để đo trực tiếp hành vi `visibilitychange`,
  `pagehide` và `sendBeacon` theo thời gian thật; phần logic thuần đã test trong Node, phần nối
  DOM mới chỉ được `TestPageIsSelfContained` (hash CSP/không script ngoài) và `node --check` phủ.
- Chưa chạy app trên iOS simulator/máy thật; bảng "Thống kê xem ảnh" mới qua `tsc`, preview
  typecheck/build và test controller thuần, chưa bấm thử trên preview dev.
- Presence theo tiến trình: nhiều bản sao server thì mỗi bản chỉ thấy nhịp của khách nối tới
  chính nó (chưa có pub/sub; chấp nhận cho triển khai một tiến trình như hiện tại).
- `check.sh --full` báo 1 lỗi "migration mới phải đánh số liên tục từ 0039" vì trên develop số
  lớn nhất là 0038 còn các nhánh song song đang giữ 0039–0042; việc này dùng đúng số được cấp
  là `0043_guest_insights.sql`.

Việc còn lại: chờ review; nếu triển khai nhiều bản sao server cần chuyển presence sang kho
dùng chung có TTL (ví dụ Redis/Postgres nhớ tạm, không lưu lịch sử).
