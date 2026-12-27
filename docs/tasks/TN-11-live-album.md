# TN-11 — Album trực tiếp và trình chiếu cho khách

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/live-album` |
| Đợt | 4 |
| Migration được cấp | `0038_live_album.sql` |
| Vùng file chính | backend/internal/gallery (Go + web), mobile màn hình chia sẻ, preview tests |
| Pull request | #31 |

## Vì sao

Tiệc cưới và sự kiện: khách muốn thấy ảnh ngay khi nhiếp ảnh gia vừa chụp và vừa chọn. Hiện khách
phải tự tải lại trang album, còn chủ album không có cách chiếu ảnh lên màn hình lớn ở tiệc. Đây là
điểm bán riêng của hfoto: album sống, tự cập nhật, có chế độ trình chiếu.

## Phạm vi

- Link album có cờ `live`, mặc định tắt. Bật được khi tạo link, hiện rõ trong danh sách link.
- Trang khách ở chế độ live tự phát hiện ảnh mới lọt qua MỌI bộ lọc của link (sao/cờ, graded,
  watermark/logo, mật khẩu, chốt ảnh, hết hạn/thu hồi) và đưa vào lưới mà không tải lại trang.
  Không làm mất vị trí cuộn, ảnh đang xem hay lượt yêu thích đã có; có chỉ báo "có ảnh mới".
  Đang mở ảnh (viewer) thì không giật; tôn trọng `prefers-reduced-motion`.
- Chế độ trình chiếu: nút hoặc `?present=1` hiển thị ảnh toàn màn hình, tự chuyển, chạy liên tục
  cho máy chiếu/TV ở tiệc, tự nhận ảnh mới, thoát được bằng Esc/nút. Ảnh vẫn tuân thủ bộ lọc,
  watermark/logo và không được tải bản gốc nếu link không cho.
- Cơ chế báo ảnh mới phía server đơn giản, ít tốn tài nguyên (endpoint nhẹ hoặc dùng lại danh sách
  ảnh; backoff khi lỗi mạng, dừng khi tab ẩn, dừng khi link bị thu hồi/hết hạn và báo rõ).
- Giữ nguyên CSP bằng hash và Trusted Types (không `innerHTML`, không script ngoài). Mọi request
  kiểm token, phiên mở khoá mật khẩu và rate limit như các route công khai khác. Không lộ ảnh
  ngoài bộ lọc hay ảnh của buổi/chủ khác.
- Mobile: bật/tắt live khi tạo link, hiện trạng thái trong danh sách link; cập nhật hợp đồng Go↔TS
  và test preview/itest.
- `live=false` giữ nguyên hành vi cũ từng chút.
- Tài liệu: `docs/live-album.md` — luồng, giới hạn, cách dùng.

## Xong khi

- [x] Handler test: link live nhận đúng ảnh mới sau khi ảnh lọt bộ lọc (sao/cờ, ảnh vừa tải lên);
      ảnh không lọt bộ lọc không bao giờ lọt ra
- [x] Thu hồi, hết hạn, thiếu mật khẩu/sai phiên, ảnh của chủ khác vẫn hành xử đúng như cũ
- [x] Trình chiếu và tự cập nhật có kiểm chứng (test logic/HTML+CSP và itest với server thật)
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

**2026-12-27**

Quyết định:

- Cờ `live` là một cột `boolean NOT NULL DEFAULT false` trên `gallery_shares` (migration
  `0038_live_album.sql`), không thêm bảng. Nhờ vậy link cũ và `live=false` giữ nguyên hành vi,
  kể cả không có nút trình chiếu và `?present=1` bị bỏ qua; chính sách quyền riêng tư không cần
  thêm mục.
- Báo ảnh mới bằng `GET /g/{token}/live`: thiếu `after` trả mốc ban đầu `{total, cursor}`;
  có `after` trả ảnh lọt bộ lọc sau mốc, dùng chung `visibleFrom`/`visible` với `/photos` nên
  mọi bộ lọc của link được áp lại ở mỗi lần hỏi. Link không bật live trả 404 như không tồn tại.
  Đây là route đọc như `/photos` (kiểm token, phiên mở khoá mật khẩu, header chống CSRF/CSP như
  mọi route `/g/`); không thêm hạn tốc độ riêng để cả phòng cùng Wi-Fi không khoá lẫn nhau.
- Trang khách hỏi mỗi 5 giây khi tab hiện, dừng hẳn khi tab ẩn; lỗi mạng/5xx giãn gấp đôi tới
  60 giây và tôn trọng `Retry-After`; 404 (thu hồi/hết hạn) hoặc 401 (hết phiên mật khẩu) thì
  dừng, đóng viewer/trình chiếu và báo rõ.
- Ảnh mới ghép theo id, giữ nguyên đối tượng ảnh cũ (yêu thích, số nhận xét) và chỉ thêm ô vào
  cuối lưới nên không đổi vị trí cuộn/ảnh đang xem. Nếu `total` lệch với tổng cũ + số ảnh thêm
  (ảnh cũ vừa lọt bộ lọc, hoặc ảnh bị loại/xoá) thì đọc lại toàn bộ `/photos` rồi ghép lại.
  Có chỉ báo "Có N ảnh mới", animation tắt khi `prefers-reduced-motion`.
- Trình chiếu chỉ hiện với link `live`, mở bằng nút hoặc `?present=1`, dùng `<dialog>` phủ kín
  màn hình (nút cố gắng xin `requestFullscreen` trong cử chỉ bấm). Tự chuyển 6 giây, chạy vòng,
  tự tải tiếp trang `/photos` và nhận ảnh mới; ảnh luôn đi qua `/photos/{id}/image/preview` nên
  có màu/đóng dấu/logo và không bao giờ là bản gốc. Thoát bằng Esc, nút ✕ hoặc Back.
- Luật thuần (backoff, ghép ảnh, vòng trình chiếu) nằm ở `web/live.js`, vẫn nhúng chung khối
  `<script>` với `picks.js` + `app.js` nên CSP hash giữ nguyên, không `innerHTML`.
- Mobile thêm `live` vào `CreateShareOptions`/`ShareSummary`, công tắc "Album trực tiếp" khi tạo
  link, nhãn `Live` và dòng "Album trực tiếp" trong danh sách link.

Đã thử/kiểm chứng:

- Merge TN-02 đường cong tông màu chỉ xung đột `preview/package.json`: `scripts.test` giữ cả
  `tone-curve-test.ts` lẫn `live-test.ts` và mọi test cũ; `preview/itest.ts`, `features-test.ts`,
  `README.md`, `mobile/src/features/api.ts` auto-merge không mất phía nào.
- `go test -p 2 -count=1 -race -v ./...` với Postgres/MinIO thật: các gói đều `ok`, không có
  `--- SKIP`; `internal/gallery` có thêm test repo conformance (memory + Postgres) và handler cho
  nhận ảnh mới lọt bộ lọc, lọc sao/cờ/loại/chỉ-gốc/buổi khác, phân trang, mật khẩu, thu hồi,
  hết hạn, 404 đồng nhất và CSP/HTML.
- `preview`: `npm test` (có `live-test.ts` chạy đúng `web/live.js`, và `features-test.ts` kiểm
  hợp đồng `live`), `npm run typecheck`, `vite build`; `mobile`: `npx tsc --noEmit`.
- `itest.ts` với server thật (`ITEST_STRICT=1`): 237 đạt, 0 hỏng, 0 bỏ qua trước merge;
  sau merge `origin/develop` (TM-04) chạy lại 242 đạt; sau merge tiếp TN-02 đường cong tông màu
  chạy lại **248 đạt, 0 hỏng, 0 bỏ qua**, gồm tạo link live, danh sách/info, ảnh mới lọt bộ
  lọc (bị loại / chưa đủ sao), tên file, HTML/CSP, mật khẩu, thu hồi.
- Kiểm thêm bằng Chrome headless với server thật (script nháp ngoài repo, không commit): trang
  thường không gọi `/live`; link live tự thêm ảnh khi đang mở viewer mà ảnh đang xem giữ nguyên;
  chỉ báo ảnh mới; `prefers-reduced-motion` tắt animation; backoff khi chặn `/live`; thu hồi báo
  rõ; `?present=1` tự chuyển ảnh, nhận ảnh mới, Esc/nút thoát; link mật khẩu mở khoá xong vẫn
  live (17 mục đạt; lỗi console duy nhất là do cố ý chặn mạng và gọi link đã thu hồi).
- `check.sh --full` (chạy cả sau merge TN-02): gofmt/vet/tsc/typecheck và các luật khác đạt;
  còn báo một mục "migration mới phải đánh số liên tục từ 0035" vì script so với `develop` (hiện
  mới có 0034 của email recovery; các số 0035–0037 thuộc nhánh song song chưa merge);
  `0038_live_album.sql` là số được cấp, tạm giữ chưa đổi số theo phân công.

Chưa kiểm chứng:

- Safari/iOS thật và TV/máy chiếu thật: toàn màn hình thật (`requestFullscreen`) mới thử trên
  Chrome headless, chưa xác nhận trên thiết bị trình chiếu.
- Chưa thử album vài nghìn ảnh (lưới lớn, đối chiếu lại toàn bộ) hay mạng tiệc thật yếu; chưa
  thử nhiều tab cùng hỏi `/live`.
- Chưa có test tự động bằng trình duyệt cho thao tác DOM của trình chiếu (mới là test luật thuần,
  test HTML/CSP, itest và kiểm tay bằng Chrome headless nêu trên).

Việc còn lại:

- Review PR, merge vào `develop` sau khi các nhánh song song 0034–0037 vào để script migration
  hết báo số nhảy cóc.
- Có thể thêm sau: tạm dừng/đổi tốc độ trình chiếu, hoặc revision riêng cho ảnh lọt bộ lọc nếu
  buổi chụp thật sự lên hàng nghìn ảnh.
