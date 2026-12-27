# Album trực tiếp và trình chiếu

Link album có cờ `live`. Bật khi tạo link (mặc định tắt). Trang khách ở chế độ
live tự hỏi ảnh mới lọt qua **đúng bộ lọc của link** rồi thêm vào lưới mà không
tải lại trang; không đổi vị trí cuộn, ảnh đang xem hay lượt yêu thích đã có.
Link cũng có chế độ trình chiếu toàn màn hình cho máy chiếu/TV ở tiệc.

`live=false` giữ nguyên hành vi cũ: không hỏi ảnh mới, không có nút trình chiếu,
`?present=1` bị bỏ qua, `/g/{token}/live` trả 404 như không tồn tại.

## Dữ liệu

Migration `0038_live_album.sql` thêm một cột duy nhất:

```sql
ALTER TABLE gallery_shares ADD COLUMN live boolean NOT NULL DEFAULT false;
```

Không có bảng mới, không đổi bộ lọc hay dữ liệu nào khác. Cờ nằm trong
`Share.Live`, trả ra ở:

- `POST /v1/sessions/{sessionID}/shares` nhận `"live": true|false` (mặc định `false`)
- `GET /v1/sessions/{sessionID}/shares` mỗi link có `"live": true|false`
- `GET /g/{token}/info` (khi đã mở khoá) có `"live": true|false`

## Luồng hỏi ảnh mới

Endpoint công khai, nhẹ, chỉ đọc:

```
GET /g/{token}/live                 -> {"total", "cursor", "photos": [], "more": false}
GET /g/{token}/live?after=<cursor>  -> {"total", "cursor", "photos": [...], "more": bool}
```

- Link không bật `live` → **404 `not_found`**, giống hệt token sai/hết hạn/thu hồi.
- Kiểm token và phiên mở khoá mật khẩu như mọi route `/g/` khác: chưa mở khoá trả
  **401 `password_required`**; link hết hạn hoặc bị thu hồi trả **404 `not_found`**.
- `photos` dùng đúng định nghĩa "ảnh khách được thấy" của `/photos` (chung
  `visibleFrom` với Postgres / `visible` với bản bộ nhớ): ảnh đã xoá/loại, dưới
  `minRating`, không cờ khi `flaggedOnly`, chưa có thumb/preview, provider không
  xem được, hoặc thuộc buổi chụp khác **không bao giờ** xuất hiện. Tên file chỉ có
  khi link bật `showFilenames`.
- Thứ tự là `(capturedAt, id)` như lưới. `cursor` là mốc mã hoá của ảnh mới nhất
  lọt bộ lọc (hoặc ảnh cuối của trang khi còn `more`).
- Thiếu `after` = chỉ hỏi mốc ban đầu, không kèm ảnh. Có `after` (kể cả rỗng với
  album trống) = lấy tối đa `limit` ảnh sau mốc (mặc định 100, trần 200), `more`
  báo còn ảnh nữa để hỏi tiếp ngay. `after`/`limit` sai dạng trả **400
  `invalid_input`**.
- Ảnh trong `/live` đi qua cùng đường ảnh `/photos/{id}/image/preview`: bản đã áp
  màu (khi `graded`), đóng dấu và logo đã chụp vào link. Không có đường nào cấp
  bản gốc, kể cả trong trình chiếu.
- Cùng header bảo vệ của mọi route `/g/` (`Cache-Control: no-store`,
  `Referrer-Policy: no-referrer`, CSP hash, `X-Robots-Tag`, chống CSRF theo
  Origin/Sec-Fetch-Site). Đây là route đọc như `/photos` nên không có bộ đếm
  hạn tốc độ riêng; các route ghi (mở khoá, yêu thích, nhận xét) vẫn giữ nguyên
  giới hạn.

### Phía trang khách (`web/app.js` + `web/live.js`)

1. Sau khi tải xong trang và link bật `live`, gọi `/live` một lần để lấy `cursor`
   và `total`, rồi hỏi định kỳ mỗi **5 giây** khi tab đang hiện.
2. Ảnh mới trả về được nối vào cuối `state.photos`, thêm ô mới vào lưới, giữ
   nguyên đối tượng ảnh cũ (lượt yêu thích, số nhận xét) và không đụng tới ô đang
   có nên vị trí cuộn không đổi. Hiện nút **“Có N ảnh mới”**; bấm vào cuộn tới ảnh
   mới đầu tiên (không cuộn êm khi `prefers-reduced-motion`). Ô mới có viền sáng
   thoáng qua, tắt hẳn animation khi `prefers-reduced-motion`.
3. Đang mở khung xem ảnh (viewer) thì vẫn ghép ở nền nhưng không xáo lưới, không
   đổi ảnh/số thứ tự đang xem, không cướp tiêu điểm.
4. Nếu `total` lệch với `(tổng cũ + số ảnh mới)` — ảnh cũ vừa lọt bộ lọc sau khi
   chấm sao/gắn cờ, hoặc ảnh vừa bị loại/xoá — trang đọc lại toàn bộ danh sách qua
   `/photos` rồi ghép theo id: ô cũ được giữ, ảnh biến mất bị gỡ, ảnh mới được
   thêm; ảnh đang mở vẫn giữ đúng vị trí nếu còn lọt bộ lọc.
5. Tab ẩn (`visibilitychange`): dừng hẳn hẹn giờ, không hỏi, không bỏ lỡ mốc vì
   lần hỏi sau vẫn dùng `after` cũ; tab hiện lại thì hỏi ngay.
6. Lỗi mạng/5xx: giãn nhịp gấp đôi từ 4 giây tới trần 60 giây, tôn trọng
   `Retry-After` nếu máy chủ trả (429). Thành công thì về nhịp 5 giây.
7. Link bị thu hồi/hết hạn (404) hoặc phiên mật khẩu hết (401): dừng hỏi, đóng
   viewer/trình chiếu và báo rõ bằng màn hình thông báo (401 đưa về màn hình mật
   khẩu như các thao tác khác).

Không dùng `innerHTML` hay script ngoài; mọi chuỗi đi qua `textContent`. CSS/JS
vẫn nhúng trong trang và CSP vẫn khoá bằng hash, kèm
`require-trusted-types-for 'script'` / `trusted-types 'none'`.

## Trình chiếu

- Mở bằng nút **Trình chiếu** (chỉ hiện với link `live`) hoặc
  `?present=1` trên URL (bị bỏ qua khi `live=false`).
- Phủ kín màn hình bằng `<dialog id="present">`, không có lưu trữ nào của trang
  ngoài; nút Trình chiếu cố gắng xin toàn màn hình thật trong cử chỉ bấm (trình
  duyệt có thể từ chối — hộp thoại vẫn phủ kín màn hình). `?present=1` mở được
  không cần cử chỉ nhưng không xin được quyền toàn màn hình thật.
- Tự chuyển mỗi **6 giây**, chạy vòng; khi tới cuối trang đã tải thì tải tiếp
  trang `/photos` kế nếu còn. Nút trước/sau, phím ←/→/cách để đi tay.
- Ảnh mới từ `/live` được thêm vào cùng danh sách nên vòng trình chiếu tự nhận;
  album trống sẽ chờ ảnh mới rồi tự bắt đầu.
- Ảnh dùng đúng đường `/photos/{id}/image/preview` (cùng bộ lọc, màu, đóng dấu,
  logo; không bao giờ bản gốc). Ảnh kế được nạp trước, chỉ đổi ảnh khi tải xong
  để không nháy nền đen.
- Thoát bằng **Esc** (kể cả khi đang toàn màn hình), nút ✕, hoặc nút Back của
  trình duyệt. Tab ẩn thì dừng tự chuyển.
- Khi đang trình chiếu, hành vi lọc “Yêu thích” trên lưới được đưa về “Tất cả”
  để trình chiếu toàn bộ ảnh lọt bộ lọc của link.

## Cách dùng trong app

Trong màn hình chia sẻ của app, bật **Album trực tiếp** trước khi bấm **Tạo
link**. Danh sách link hiện nhãn `Live` và dòng `Album trực tiếp`. Hợp đồng
Go↔TS: `CreateShareOptions.live`, `ShareSummary.live`.

## Giới hạn và điều chưa làm

- Mỗi tab đang hiện hỏi `/live` 5 giây/lần (khoảng 12 request/phút/tab); nhiều
  khách cùng mở link tiệc sẽ tạo tải đọc tuyến tính theo số tab. Bảng
  `gallery_shares` chưa có revision riêng nên mỗi lần hỏi vẫn đếm lại ảnh lọt bộ
  lọc (dùng index theo session), chấp nhận được cho quy mô một buổi chụp.
- Không có SSE/WebSocket cho khách: link công khai không có phiên đăng nhập để
  giữ kết nối dài, và hỏi định kỳ rẻ hơn cho máy chủ nhỏ.
- Thay đổi không nằm ở cuối danh sách (ảnh cũ vừa lọt bộ lọc, ảnh bị loại) kích
  hoạt đối chiếu lại toàn bộ danh sách, không phải cập nhật từng phần.
- Chưa có kiểm thử tự động chạy trình duyệt thật cho animation/chuyển cảnh của
  trang khách: phần luật thuần được kiểm bằng `preview/live-test.ts`, phần HTML,
  CSP và endpoint được kiểm bằng Go + `itest.ts`; phần DOM/trình chiếu mới chỉ
  đọc mã, chưa bấm thử trong trình duyệt thật.
- Trình chiếu chưa có nút tạm dừng hoặc chỉnh thời gian chuyển trên giao diện.
