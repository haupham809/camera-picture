# TN-10 — Mã QR cho link album

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/share-qr` |
| Đợt | 2 |
| Migration được cấp | — |
| Vùng file chính | SharePanel, thuần TypeScript |
| Pull request | #36 |

## Vì sao

Dán ở bàn tiệc cho khách quét, không cần xin số điện thoại từng người.

## Phạm vi

- Tự sinh QR, không thêm thư viện
- Phiếu in A6 có tên buổi và mã

## Xong khi

- [x] Đọc lại được bằng bộ giải mã độc lập trong test
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là) (không sửa Swift nên không chạy
      xcodebuild; không đổi backend nên **bỏ Go test suite** — vẫn chạy `go build ./...`, gofmt và
      go vet qua `check.sh --full`)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-28

#### Quyết định

- Bộ sinh QR thuần TS ở `mobile/src/features/share/qr.ts` (ISO/IEC 18004, chế độ byte, UTF-8,
  mức M mặc định + Q nếu gọi tùy chọn, phiên bản 1–40 chọn phiên bản nhỏ nhất; Reed–Solomon
  GF(256) `0x11D`, chia khối + ghép xen kẽ, đặt bit zigzag, chọn mask 0–7 theo điểm phạt N1–N4,
  format info + version info v7+ kèm BCH). Không thêm dependency nào; không đổi backend/API,
  không migration.
- `qrSvg.ts` xuất SVG độc lập/path theo module (vùng yên 4 module); `QrView.tsx` vẽ bằng một
  path Skia trên máy thật, `QrView.web.tsx` dựng `<svg>` bằng phần tử React cho bản xem trước.
- `qrSheet.ts` dựng phiếu A6 tự chứa: `@page A6 portrait`, 105×148 mm, mã 78 mm + vùng yên 4
  module, tên buổi, tiêu đề link (nếu khác), link dạng gọn bỏ `https://`/`www.`, thoát HTML mọi
  chữ người dùng, thêm CSP `default-src 'none'; style-src 'unsafe-inline'` và không dùng
  `innerHTML`/`document.write` (Blob URL). Tên file ASCII an toàn (`slugifyName`).
- `ShareQrController` (`mobile/src/state/shareQr.ts`) giữ trạng thái xem trước/mở/tải/lỗi, test
  không cần React. `printSheet.web.ts` mở tab mới/tải file bằng Blob URL; `printSheet.ts` trên
  React Native là `null` nên máy thật chỉ có khối xem trước A6 tại chỗ (câu gợi ý trên giao diện
  nói rõ mở trên trình duyệt để in).
- `SharePanel` thêm `QrBlock` cạnh link vừa tạo và mỗi link đang hoạt động có `url`
  (`ShareQrSection.tsx`, `SharePanel.tsx`); link hết hạn/thu hồi/không có url thì không vẽ mã.
  Chỉ thêm `url` cho link mẫu trong `preview/src/features-demo.tsx` để xem trước có mã.
- Tài liệu `docs/share-qr.md` (cách dùng, chuẩn, bảng giới hạn byte theo phiên bản, giới hạn in);
  README thêm 1 dòng trong bảng cấu trúc. `preview/package.json` nối `tsx share-qr-test.ts` vào
  cuối `scripts.test` (ghi chú cho lead khi gộp).

#### Đã thử và đo

- `preview/share-qr-test.ts`: 131 đạt, 0 hỏng. Bộ giải mã độc lập viết riêng trong test (đọc 2
  bản format/version info + BCH, tự dựng bản đồ module chức năng, unmask, đọc codeword, tách
  khối, kiểm syndrome RS từng khối, giải UTF-8, kiểm terminator/đệm). Phủ URL ngắn/dài, biên
  v9–v10, tiếng Việt có dấu (raw + percent-encoded), ký tự đặc biệt, emoji, M/Q, đầy sức chứa
  v40 (2331 byte), cả 8 mask, chọn mask tối ưu theo điểm phạt, neo format `0x5412` (M/mask 0) và
  version `0x07C94` (v7), SVG, phiếu A6 (thoát `<script>`/`<img>`/quote, CSP, giải lại đúng URL,
  vùng yên), `ShareQrController` (bận, lỗi, thiếu trình duyệt, link trống).
- `preview`: `npm test` (toàn bộ chuỗi, có `share-qr-test.ts`) đạt; `npm run typecheck` đạt;
  `npx vite build` đạt rồi xoá `preview/dist`; `mobile`: `npx tsc --noEmit` đạt; `check.sh --full`
  đạt (gofmt, go vet, tsc mobile, typecheck preview, không có Cascable/migration/file cấm).
- `backend`: `go build ./...` đạt. **Bỏ Go test suite vì không sửa backend** (chỉ TS/preview/docs).
- Thử tay bản xem trước trình duyệt cổng 5238: `features.html#share` hiện mã QR cho link mẫu,
  bấm "Xem phiếu in" bật/tắt khối xem trước A6, "Mở phiếu in" mở tab mới đúng tên buổi/tiêu đề
  link/link gọn (đã chụp màn hình kiểm tra, không có lỗi trang).
- Kiểm chéo bằng bộ giải mã ngoài (chỉ thử tay, không đưa vào CI): render SVG bằng Chrome rồi
  giải bằng Vision của macOS — đúng chuỗi cho v2 (M, URL ngắn), v4 (M, ký tự đặc biệt), v5
  (M/Q), v10 (M, 199 byte), v16 (M, tiếng Việt percent-encoded), v40 (M, 2331 byte).
- Phát hiện và sửa 1 lỗi nhờ bộ giải mã độc lập: đệm byte lặp `0xEC` mãi thay vì xen `0xEC 0x11`.

#### CHƯA kiểm chứng, giới hạn thật

- Chưa in thử trên giấy khổ A6 thật hay quét bằng điện thoại thật/ứng dụng máy ảnh để chốt kích
  thước mã 78 mm (nhất là URL dài làm module dưới 0,8 mm).
- Chưa chạy `QrView.tsx` (Skia) trên simulator/iOS hay Android thật; mới typecheck và kiểm bản
  web. Trên máy thật chưa có mở tab/tải/in phiếu (chỉ xem trước trong app).
- Chưa thử trên trình duyệt khác Chrome (Safari/Firefox) và chưa thử hộp thoại in thật (chỉ kiểm
  CSS `@page` trong HTML).
- Bộ giải mã ngoài (Vision) mới chạy tay trên macOS, không chạy trong CI; `npm test` chỉ dựa vào
  bộ giải mã độc lập trong test.
- URL thực tế ≤ ~200 ký tự; vượt sức chứa v40 báo lỗi rõ nhưng chưa có cảnh báo trước về độ
  dễ quét khi URL dài.

#### Việc còn lại

- In thử A6 thật và quét bằng vài điện thoại ở khoảng cách đặt bàn; chỉnh cỡ mã nếu cần.
- Nếu muốn in/tải phiếu ngay trên iOS/Android: bổ sung cầu nối native ghi/mở file HTML hoặc màn
  hình in riêng (hiện chỉ có bản xem trước trong app).
