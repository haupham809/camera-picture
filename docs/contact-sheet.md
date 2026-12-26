# Bảng ghép ảnh (contact sheet / proof sheet)

Máy chủ dựng **một ảnh JPEG** ghép các ảnh của buổi chụp thành lưới: ảnh xem trước,
tên file, số sao, cờ, dấu loại, đầu trang tên buổi chụp — khách và chân trang số
trang. Nhiếp ảnh gia tải về để lưu hoặc gửi khách khi buổi chụp chưa kịp xuất ảnh
riêng lẻ.

## Endpoint

```
GET /v1/sessions/{sessionID}/contact-sheet?cols=&cell=&page=
Authorization: Bearer <token>
```

- Bắt buộc đăng nhập; kiểm quyền sở hữu giống mọi endpoint buổi chụp khác. Buổi chụp
  của người khác trả **404** giống hệt buổi chụp không tồn tại (không lộ id có thật).
- Trả `200` với `Content-Type: image/jpeg`, `Content-Disposition: attachment;
  filename="bang-ghep-<slug>-trang-<page>.jpg"` (`<slug>` là tên buổi chụp bỏ dấu,
  chỉ còn `a-z0-9-`; rỗng thì `phien`).
- `Cache-Control: no-store`: bảng ghép phản ánh sao/cờ/loại và ảnh hiện tại, đổi xong
  phải thấy bản mới ngay, không để proxy hay URLCache giữ bản cũ.
- Server chưa cấu hình kho lưu trữ mà nó tự đọc được (`SetContactSheet`, cùng điều
  kiện với xuất ảnh/album): trả **501** `not_configured` để app ẩn nút.

### Tham số truy vấn

Chỉ chấp nhận đúng ba khoá dưới đây. Thiếu thì lấy mặc định; **có nhưng sai dạng,
ngoài khoảng, rỗng, lặp lại, hoặc có khoá lạ → `400 invalid_input`**. Tầng dựng ảnh
có hàm `Params.Normalize()` để kẹp an toàn, nhưng API không âm thầm kẹp tham số
client gửi sai — client phải biết ngay.

| Khoá | Mặc định | Khoảng | Ý nghĩa |
|---|---|---|---|
| `cols` | `4` | `1..8` | Số cột |
| `cell` | `320` | `96..640` | Cạnh ô ảnh vuông, pixel |
| `page` | `1` | `1..PageCount` | Trang, đánh số từ 1 |

`page` lớn hơn số trang → `400 invalid_input` (thông báo nêu khoảng hợp lệ).

### Lỗi

| Tình huống | HTTP | `code` |
|---|---|---|
| Tham số sai/ngoài khoảng/khoá lạ | 400 | `invalid_input` |
| Buổi chụp không tồn tại hoặc của người khác | 404 | `not_found` |
| Buổi chụp không có ảnh chưa xoá nào | 409 | `empty_session` |
| Máy chủ chưa bật tính năng | 501 | `not_configured` |
| Lỗi không nhận diện được | 500 | `internal` |

Buổi chụp mà mọi ảnh đã bị xoá mềm được coi là rỗng (`409 empty_session`), giống
cách album và xuất ảnh bỏ ảnh đã xoá.

## Dữ liệu và thứ tự

- Gồm **mọi ảnh chưa xoá** của buổi chụp, kể cả ảnh bị loại (ảnh bị loại có dấu
  `Loại` màu đỏ để người xem biết).
- Sao, cờ, loại lấy từ bản ghi chỉnh sửa hiện tại (`EditRecord`).
- **Thứ tự tất định**: `capturedAt` tăng dần, hoà thì `id` tăng dần. Không phụ thuộc
  thứ tự ảnh tới server.
- Đọc ảnh và chỉnh sửa bằng **cùng cách ghép theo id** như xuất ảnh
  (`exportLookup.SessionImages`): hai loại bản ghi nằm ở hai revision khác nhau nên
  có thể rơi vào hai trang `Changes` khác nhau.

## Bố cục và kích thước

Cố định **4 hàng mỗi trang**, nên mỗi trang có `cols × 4` ô (4..32 ô). Số hàng cố
định để mọi trang cùng tham số có kích thước giống hệt nhau, kể cả trang cuối chỉ có
một ảnh, và một buổi 2000 ảnh không bị ghép thành một ảnh khổng lồ.

```
margin  = max(8, cell / 16)
gap     = max(4, cell / 40)
labelH  = max(38, cell * 15 / 100)
headerH = max(24, cell / 10)
footerH = max(18, cell / 14)

W = 2·margin + cols·cell + (cols−1)·gap
H = 2·margin + headerH + gap
  + 4·(cell + labelH) + 3·gap
  + gap + footerH
```

Với mặc định `cols=4, cell=320`: `margin=20, gap=8, labelH=48, headerH=32,
footerH=22`, trang **1344×1606** px. Ảnh 320×320 px là ô vuông đầu tiên; tên file và
dấu nằm trong dải 48 px dưới ô.

- **Ô ảnh**: vuông `cell × cell`, ảnh được thu/phóng giữ đúng tỉ lệ và căn giữa; phần
  thừa hai bên hoặc trên/dưới để nền trắng (letterbox), không kéo giãn.
- **Nhãn dưới ô**: tên file (cắt bằng `…` nếu dài) ở dòng trên; dòng dưới có dấu
  `★n` (sao vàng vẽ bằng đa giác — phông nhúng không có ký tự ★), `Cờ` màu xanh, và
  `Loại` màu đỏ, phân cách bằng `·`.
- **Đầu trang**: tên buổi chụp, kèm tên khách (`Tên buổi — Tên khách` nếu có).
- **Chân trang**: `Bảng ghép ảnh` bên trái, `Trang X/Y` bên phải.
- **Phông**: Be Vietnam Pro nhúng sẵn trong `backend/internal/imaging/watermark`
  (SIL OFL), cùng phông với chữ đóng dấu — container không có phông hệ thống và
  phông mặc định thiếu chữ có dấu tiếng Việt. Ký tự không có glyph trong tên file
  được thay bằng `?` để không thành ô vuông trống. Chữ đã qua NFC, bỏ ký tự điều
  khiển và gộp khoảng trắng.
- **Nền**: trắng; ô giữ chỗ xám nhạt `#EEEEEE`, ô ảnh có viền mảnh `#CDCDCD`.
- JPEG chất lượng 85, không chép EXIF/ICC của ảnh nguồn.

## Phân trang

`PageCount(total, cols) = ceil(total / (cols × 4))`; `cols` ngoài khoảng được kẹp về
biên. Chỉ những ảnh thuộc trang đang xem mới được nạp nguồn và giải mã — trang 1 của
buổi 2000 ảnh chỉ đọc tối đa `cols × 4` ảnh. Mọi trang cùng tham số cùng kích thước.

## Ảnh nguồn và ô giữ chỗ

Server chỉ đọc được ảnh nằm ở nơi lưu trữ khai `CapServerSideRender` (managed, và
Drive của người dùng nếu đã liên kết — cùng `ServerFiles` với album). Thứ tự ưu tiên:

1. `thumb`
2. `preview`
3. `proxy`
4. `original` — **chỉ khi ảnh không phải RAW và định dạng là JPEG**

Asset nằm trên `icloud`, `device`, hoặc file gốc RAW không bao giờ được đọc.

**Ô giữ chỗ không phải lỗi.** Phần lớn ảnh vẫn nằm trên thẻ nhớ (ADR 0001), nhiều
ảnh chưa từng được tải lên, và một asset có thể vừa bị gỡ. Ảnh không có asset đọc
được, file mở hỏng, không phải JPEG, hoặc JPEG vượt trần (`MaxSourceBytes` 20 MB /
`MaxSourcePixels` 16 triệu pixel) đều thành **ô vuông xám nhạt ghi "Chưa có bản xem
trước"**; trang vẫn trả `200` và các ô khác vẫn vẽ bình thường. Chỉ việc client huỷ
context mới làm dừng cả trang. Ảnh nguồn không vượt trần kích thước (chống "bom giải
nén" từ file do người dùng tải lên).

## Vì sao dựng phía máy chủ

- Ảnh đầy đủ/RAW không nằm trên điện thoại (ADR 0001): chỉ server có preview đã tải
  lên và chỉnh sửa hiện tại của cả máy khác gửi về. Ghép trên máy nghĩa là tải từng
  ảnh về điện thoại rồi giữ chúng trong bộ nhớ — đúng thứ ADR muốn tránh.
- Một đường vẽ duy nhất: cùng phông nhúng Be Vietnam Pro với chữ đóng dấu, cùng thứ
  tự ảnh, cùng trạng thái sao/cờ/loại, nên mọi thiết bị nhận cùng một bảng ghép.
- Gói `backend/internal/imaging/contactsheet` thuần (không DB, không lưu trữ), nhờ
  vậy test được lưới, phân trang, letterbox, ô giữ chỗ và chữ ký tự lạ mà không cần
  Postgres hay MinIO.

## Vì sao pixel vẫn không qua cầu JS

Bảng ghép có thể nặng hàng trăm KB tới vài MB. App **không** tải thành base64 hay
giữ trong state React: `ApiClient.contactSheetSource(sessionId, { cols, cell, page })`
chỉ trả `{ url, headers }` (gồm Bearer token, giống `sessionXmpSource`), rồi
`DeviceExporter.saveContactSheet` đưa URL + header cho `ImageExport.download` của
module native. Native tải thẳng thành file tạm, mở bảng chia sẻ (`Share.share`) để
lưu vào máy hoặc gửi khách, rồi xoá file tạm. JS chỉ thấy URI của file — không thấy
pixel.

## Kiểm tra

- `cd backend && go test ./internal/imaging/contactsheet` — kẹp tham số, số trang,
  thứ tự, kích thước JPEG, letterbox, ô giữ chỗ, tên file tiếng Việt/ký tự lạ, dấu
  sao/cờ/loại, tính tất định.
- `cd backend && go test ./internal/api -run ContactSheet` — happy path qua HTTP
  (JPEG, kích thước, header, ưu tiên thumb), phân trang, tham số lỗi 400, buổi rỗng
  409, quyền sở hữu 404, chưa bật 501, đổi chỉnh sửa ra ảnh mới.
- `cd preview && npx tsx contact-sheet-test.ts` — kẹp tham số phía client, đường dẫn,
  số trang, tên file, `contactSheetSource`, và `DeviceExporter` tải qua native.
