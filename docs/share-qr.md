# Mã QR cho link album và phiếu in A6

Mỗi link album chia sẻ có một mã QR ngay trong thẻ link của `SharePanel`, kèm phiếu in
A6 đặt trên bàn tiệc để khách quét mà không phải xin số điện thoại. Toàn bộ phần sinh
mã nằm trong TypeScript thuần ở `mobile/src/features/share/`, **không thêm thư viện**,
không đổi server hay API, không migration.

## Cách dùng

- Trong `SharePanel`, mỗi link đang hoạt động có mã QR cạnh link (link vừa tạo cũng
  hiện ngay). Link không còn địa chỉ (máy chủ chỉ lưu bản băm) hoặc đã hết hạn/thu
  hồi thì không có mã.
- **Xem phiếu in**: mở khối xem trước phiếu A6 ngay trong thẻ link (chạy cả trên máy
  thật lẫn bản xem trước).
- **Mở phiếu in**: mở phiếu HTML trong tab mới trên trình duyệt; bấm in (Ctrl/Cmd+P)
  là ra đúng khổ A6 (`@page { size: A6 portrait; margin: 0 }`, 105×148 mm).
- **Tải phiếu in**: tải file `phieu-qr-<ten-buoi>.html`; mở bằng trình duyệt rồi in.
  Trên máy thật chưa có cầu nối ghi/mở file HTML nên chỉ hiện nút xem trước; câu gợi
  ý trên giao diện nói rõ điều đó.

Phiếu có tên buổi chụp (chữ lớn), tiêu đề link nếu khác, mã QR rộng 78 mm với vùng
yên 4 module, dòng "Quét mã để mở album" và link dạng gọn (bỏ `https://`/`www.`, giữ
đường dẫn). Mọi chữ người dùng đều thoát HTML (`& < > " '`); tài liệu đặt CSP
`default-src 'none'; style-src 'unsafe-inline'` nên không chạy được script nào kể cả
khi tên buổi chứa `<script>`. Không dùng `innerHTML`/`document.write`; trên trình
duyệt phiếu đi qua Blob URL và phần tử SVG do React dựng (không vướng Trusted Types).

## Chuẩn và phạm vi hỗ trợ

- **ISO/IEC 18004**, chế độ **byte**, dữ liệu mã hoá **UTF-8** (tiếng Việt có dấu,
  emoji đều được), không dùng numeric/alphanumeric/Kanji.
- **Mức sửa lỗi M** (mặc định, khôi phục ~15%) hoặc **Q** (~25%) nếu gọi
  `encodeQr(text, { ecc: 'Q' })`; giao diện dùng M.
- **Phiên bản 1–40**: tự chọn phiên bản nhỏ nhất chứa đủ dữ liệu. Nội dung được chèn
  mode + độ dài, terminator, đệm `0xEC 0x11`, Reed–Solomon trên GF(256) (`0x11D`),
  chia khối và ghép xen kẽ theo bảng của chuẩn, đặt bit zigzag, chọn mask 0–7 theo
  điểm phạt (N1–N4), ghi format info và version info (v7+) kèm BCH.
- **Giới hạn chiều dài** (tính theo byte UTF-8, không phải ký tự):

  | Mức | V1 | V10 | V40 (tối đa) |
  |---|---|---|---|
  | M | 14 byte | 213 byte | 2331 byte |
  | Q | 11 byte | 151 byte | 1663 byte |

  URL album thực tế (khoảng 40–200 ký tự) rơi vào khoảng phiên bản 2–10 với M; vượt
  sức chứa phiên bản 40 thì `encodeQr` ném lỗi tiếng Việt và giao diện báo lỗi thay
  vì vẽ mã rỗng. Lưu ý chất lượng in: phiếu A6 cố định mã 78 mm, càng nhiều byte thì
  module càng nhỏ (URL 200 ký tự tiếng Việt ~600 byte có thể tới phiên bản ~20, mỗi
  module dưới 0,8 mm); nên giữ link album ngắn và in đúng 100% (không "fit to page").

## Xuất ảnh

- `encodeQr(text, opts?)` → `{ text, ecc, version, mask, size, modules }` (ma trận
  boolean, không gồm vùng yên).
- `qrSvg(code, opts?)` (`qrSvg.ts`) → chuỗi SVG độc lập, nền trắng, path đen, viewBox
  đã cộng vùng yên 4 module; `qrPathData` trả path theo đơn vị module để Skia scale.
- `buildPrintSheet({ sessionName, url, shareTitle? })` (`qrSheet.ts`) → HTML phiếu A6
  đầy đủ, tên file an toàn (`slugifyName` bỏ dấu, không cho `/` hay `..`).
- `ShareQrController` (`mobile/src/state/shareQr.ts`) giữ trạng thái xem trước/mở/tải
  và lỗi; tách khỏi React để test trong Node. `printSheet.ts` để `null` trên React
  Native, `printSheet.web.ts` dùng Blob URL trên trình duyệt.
- Hiển thị: `QrView.tsx` vẽ một path Skia trên máy thật; `QrView.web.tsx` dựng `<svg>`
  bằng phần tử React cho bản xem trước.

## Kiểm chứng

`preview/share-qr-test.ts` (đã nối vào `npm test`) có một **bộ giải mã độc lập** viết
riêng theo chuẩn: đọc hai bản format info + kiểm BCH, đọc version info (v7+) + kiểm
BCH, tự dựng bản đồ module chức năng, unmask, đọc codeword zigzag, tách khối, kiểm
syndrome Reed–Solomon của từng khối, giải byte và UTF-8, kiểm cả terminator/đệm. Test
chỉ đưa ma trận/SVG/phiếu đầu ra — không gọi hàm nội bộ của bộ sinh.

Test phủ: URL ngắn/dài, biên v9–v10 (8↔16 bit đếm), tiếng Việt có dấu, percent-
encoding, ký tự đặc biệt, emoji, mức M và Q, đầy sức chứa v40, cả 8 mask, chọn mask
tối ưu theo điểm phạt, neo format info (`0x5412` cho M/mask 0) và version info
(`0x07C94` cho v7), vùng yên, phiếu A6 chứa đúng tên buổi đã thoát và mã giải đúng
URL, cùng `ShareQrController`.

Ngoài CI (thử tay ngày 2026-12-28), các mã v2 (M), v4 (M), v5 (M/Q), v10 (M), v16
(M, tiếng Việt) và v40 (M) được render bằng Chrome rồi giải lại đúng bằng Vision của
macOS — không phụ thuộc công cụ ngoài trong `npm test`.

## Giới hạn

- Chế độ byte + UTF-8: chuẩn cũ hơn không nói rõ encodeset UTF-8, nhưng mọi bộ đọc QR
  hiện đại (iOS/Android/trình duyệt) giải UTF-8; URL album thực tế chủ yếu ASCII.
- Chưa in thử trên giấy A6/khổ thật; kích thước và `@page` mới kiểm bằng CSS/HTML.
- Trên iOS/Android chưa có đường xuất file HTML/in — chỉ xem trước phiếu trong app.
- Không tự kiểm tra khả năng đọc khi URL quá dài; giao diện chỉ cảnh báo khi vượt sức
  chứa và tài liệu khuyên giữ link ngắn.
