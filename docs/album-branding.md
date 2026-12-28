# Thương hiệu riêng cho album khách

Khách mở link album `/g/{token}` thấy thương hiệu của studio thay vì hfoto:
tên studio, logo, ảnh bìa, lời chào và màu nhấn. Cấu hình lưu theo studio (tài
khoản gốc — cùng lớp phân quyền với link album và logo đóng dấu), không theo
từng link.

## Mô hình dữ liệu

Một dòng mỗi studio trong bảng `album_branding` (migration `0047_album_branding.sql`,
chỉ thêm bảng mới):

| Cột | Ý nghĩa |
|---|---|
| `studio_name`, `greeting` | Chữ người dùng nhập: tên studio tối đa 80 ký tự một dòng; lời chào tối đa 300 ký tự, cho phép xuống dòng |
| `accent` | Màu nhấn đã chuẩn hoá chữ thường dạng `#rrggbb`, hoặc rỗng = màu mặc định `#4c8dff` |
| `logo_*`, `cover_*` | PNG đã chuẩn hoá (bytes, SHA-256, kích thước, thời điểm cập nhật) của logo và ảnh bìa |

- `user_id` là khoá ngoại tới `users(id)` với `ON DELETE CASCADE`; xoá tài khoản
  tự xoá thương hiệu và ảnh. File xuất dữ liệu cá nhân có mục `albumBranding`
  (kèm ảnh base64). Chính sách quyền riêng tư nói rõ ở mục “Thương hiệu album”.
- Mọi truy vấn lọc theo chủ studio. Route `/v1/me/album-branding` đi qua
  `gallery` + `authz.AuthorizeActive`: chủ và biên tập viên đọc/ghi được; người
  chỉ xem đọc được, ghi nhận `403 forbidden`; người ngoài studio không thấy dữ
  liệu của studio khác (studio riêng của họ có bản ghi riêng).
- Repo có hai bản `memory` và `pg` chạy chung bộ test tuân thủ
  `TestRepoAlbumBranding`.

## API

| Method | Đường dẫn | Quyền | Ghi chú |
|---|---|---|---|
| GET | `/v1/me/album-branding` | xem | Luôn trả 200; chưa đặt thì trả giá trị mặc định. Kèm `pngBase64` của logo/ảnh bìa nếu có |
| PUT | `/v1/me/album-branding` | quản lý link | Ghi cả ba trường `studioName`, `accent`, `greeting`; không đụng tới ảnh |
| DELETE | `/v1/me/album-branding` | quản lý link | Xoá cả chữ lẫn ảnh; idempotent |
| PUT | `/v1/me/album-branding/logo` | quản lý link | `{"pngBase64": "..."}`; chuẩn hoá thành PNG |
| DELETE | `/v1/me/album-branding/logo` | quản lý link | Idempotent |
| PUT | `/v1/me/album-branding/cover` | quản lý link | `{"pngBase64": "..."}`; chuẩn hoá thành PNG |
| DELETE | `/v1/me/album-branding/cover` | quản lý link | Idempotent |

Phản hồi phía chủ gồm `studioName`, `accent` (giá trị đã lưu), `resolvedAccent`
(màu sẽ hiển thị), `accentInk` (màu chữ trên nền nhấn), `greeting`, `logo` và
`cover` (mỗi ảnh có `width`, `height`, `byteSize`, `sha256`, `updatedAt`,
`pngBase64`).

Phía khách, `GET /g/{token}/info` (sau khi mở khoá nếu album có mật khẩu) có
thêm `branding` chỉ gồm `studioName`, `greeting`, `accent` (đã điều chỉnh),
`accentInk`, `hasLogo`, `hasCover`. Ảnh tải riêng qua
`GET /g/{token}/branding/logo` và `GET /g/{token}/branding/cover`
(`image/png`, `Cache-Control: no-store`).

## Giới hạn ảnh

Logo và ảnh bìa dùng chung quy tắc chuẩn hoá `watermark.NormalizeImage` với
logo đóng dấu:

- Chỉ nhận PNG hoặc JPEG hợp lệ; file rỗng, cắt cụt hay định dạng khác bị từ
  chối (`400 invalid_input`).
- Tối đa 2 MB dữ liệu ảnh, mỗi cạnh tối đa 2048 px và tối đa 4.000.000 pixel
  (chặn bom giải nén). Ảnh quá cỡ bị từ chối, không tự thu nhỏ.
- Ảnh được giải mã rồi mã hoá lại thành PNG 8-bit RGBA: EXIF, ICC, chú thích
  và mọi chunk phụ biến mất; PNG sau chuẩn hoá tối đa 6 MB mỗi ảnh, tổng hai
  ảnh mỗi studio tối đa 12 MB (repo trả `Limit`/`409` nếu vượt).
- Gửi lên bằng JSON `{"pngBase64": "..."}` theo cùng lý do route logo đóng dấu
  (React Native không dựng được Blob từ ArrayBuffer để gửi bằng `fetch`); body
  tối đa 3 MB.
- Phía app, nút chọn ảnh dùng chung `ImageExport.pickImage` (PHPicker trên iOS,
  thu về tối đa 1024 px; bản xem trước đọc File cục bộ).

## Màu nhấn và tương phản

- Chỉ chấp nhận đúng dạng `#rrggbb` (6 chữ số hex, có thể viết hoa; lưu chữ
  thường). Rỗng nghĩa là dùng mặc định `#4c8dff`. Không nhận tên màu, `#rgb`,
  alpha, `rgb(...)` hay chuỗi có dấu chấm phẩy — màu nhấn là dữ liệu người dùng
  nhập và sẽ được đặt vào biến CSS, nên phải không có chỗ cho CSS lạ.
- Máy chủ lưu màu gốc người dùng chọn nhưng tính màu hiển thị lúc đọc bằng
  `gallery.ResolveAccent` (bản app `state/albumBranding.ts` mô phỏng y hệt):
  1. Tính độ chói tương đối WCAG 2.x của màu và của nền nâng cao nhất trên
     trang khách `#232327`.
  2. Nếu tương phản < 4.5:1, trộn dần màu về phía trắng theo bước 1% (0..100)
     tới khi đạt ≥ 4.5:1. Màu đen `#000000` thành `#8a8a8a`; màu nhạt như vàng
     `#ffff00` hay trắng `#ffffff` giữ nguyên.
  3. Màu chữ trên nền nhấn (`accentInk`) chọn đen `#000000` hoặc trắng
     `#ffffff` bên nào tương phản cao hơn với màu đã điều chỉnh. Với mọi màu,
     một trong hai luôn đạt ≥ 4.58:1.
- Trang khách chỉ đặt `--accent` và `--accent-ink` bằng
  `element.style.setProperty` sau khi `web/branding.js` lọc lại đúng regex
  `#rrggbb`; không bao giờ ghép chuỗi CSS hay ghi thuộc tính `style`. Chữ
  (tên, lời chào, tên khách, nhận xét) chỉ vào DOM bằng `textContent`/thuộc
  tính. CSP vẫn là hash `style-src`/`script-src` + `require-trusted-types-for
  'script'`, không `unsafe-inline`, không script/style ngoài; HTML và hash được
  kiểm bởi `TestPageIsSelfContained` và `TestBrandingPageSecurity`.

## Ảnh hưởng tới link cũ — quyết định

Thương hiệu được **đọc trực tiếp từ studio lúc khách mở link**, không chụp vào
từng link như logo đóng dấu (`share_watermarks`). Hệ quả:

- Đổi tên, logo, ảnh bìa, màu hay lời chào sau đó có hiệu lực ngay với mọi
  link album còn hiệu lực, kể cả link đã gửi trước đó. Lý do: thương hiệu là
  danh tính studio, không phải nội dung cam kết của từng album; ảnh khách xem
  vẫn giữ logo đóng dấu đã chụp lúc tạo link.
- Ảnh logo/ảnh bìa đi qua cùng kiểm tra token như ảnh album: link sai, hết hạn
  hoặc đã thu hồi đều trả `404` như nhau (kể cả `/branding/logo` và
  `/branding/cover`); album có mật khẩu phải mở khoá trước, chưa mở khoá trả
  `401 password_required`. `/info` của album đang khoá chỉ trả `{"locked":true}`,
  không lộ thương hiệu.
- Xoá thương hiệu trả trang khách về giao diện mặc định (màu `#4c8dff`), ảnh
  thương hiệu trả `404`.

## Mobile

Mục “Thương hiệu album” trong Cài đặt (`AlbumBrandingSection.tsx`) cho sửa tên
studio, lời chào, màu nhấn kèm ô xem trước tương phản (màu đã điều chỉnh, tỷ lệ
với nền tối, màu chữ và tỷ lệ chữ), chọn/gửi/bỏ logo và ảnh bìa qua
`ImageExport.pickImage`. Trạng thái nằm ở `AlbumBrandingStore` (không import
React, test trong Node bằng `preview/album-branding-test.ts`); máy chủ chưa bật
album (501) thì phần này tự ẩn.

## Kiểm chứng

- Go: `TestValidateAccent`, `TestResolveAccentContrast` (gồm vàng nhạt, trắng,
  đen), `TestRepoAlbumBranding` (memory + pg), `TestAlbumBrandingHTTP` (xác
  thực, validation, chủ khác, ảnh công khai, mật khẩu, đổi sau khi tạo link,
  thu hồi 404, chuẩn hoá ảnh), `TestBrandingPageSecurity`, cùng test CSP hash
  sẵn có; `legal_test.go` buộc chính sách nhắc bảng mới; test tài khoản buộc
  xuất dữ liệu và xoá tài khoản phủ `album_branding`.
- Preview: `album-branding-test.ts` (luật màu khớp Go, lọc dữ liệu trang khách,
  store); `itest.ts` chạy với server thật: lưu thương hiệu, `/info`, ảnh công
  khai, trang `/g/{token}` + CSP, thu hồi 404, chủ khác không lộ.
