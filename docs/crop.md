# Cắt và xoay thẳng — hợp đồng giữa thiết bị và server

Ảnh được cắt và xoay **không phá hoại**: thông số nằm trong `Edit.overrides`, file
gốc không bị sửa. Hai bên dùng chung một công thức:

| | Go | TypeScript |
|---|---|---|
| Hình học | `backend/internal/imaging/geometry` | `mobile/src/color/crop.ts` |
| Lấy mẫu | `backend/internal/export/crop.go` (Lanczos3) | Skia ma trận trên shader màu (`color/GradedImage.tsx`, `export/render.ts`) |
| Số vàng | `geometry/testdata/crop-golden.json` | `preview/crop-test.ts` |

## Dữ liệu

`overrides["crop"] = {"x": 0.1, "y": 0.1, "w": 0.8, "h": 0.8, "angle": 2.5}`

| Khoá | Khoảng | Ý nghĩa |
|---|---|---|
| `x`, `y` | 0..(1−0.01) | Góc trên-trái của khung cắt, chuẩn hoá theo ảnh **đã xoay đúng chiều theo EXIF** (không phải theo cảm biến) |
| `w`, `h` | 0.01..1 | Bề rộng/cao khung cắt, tỉ lệ ảnh; bị kẹp để `x+w ≤ 1`, `y+h ≤ 1` |
| `angle` | −45..45 độ | Góc xoay **nội dung** ảnh; dương = xoay theo chiều kim đồng hồ như người xem thấy |

Đọc khoan dung như `adjust.FromOverrides`: thiếu, sai kiểu, NaN hay vô cực thì lấy
mặc định (`x=y=angle=0`, `w=h=1`); ngoài khoảng thì kẹp; `w`, `h` không bao giờ nhỏ
hơn 0.01 nên dữ liệu hỏng cũng không tạo ảnh 0 pixel. Khung trung tính
(`x=0, y=0, w=1, h=1, angle=0`) nghĩa là không cắt, không xoay và đi đường kết xuất
cũ từng bit.

Vì sao chặn góc ở ±45°: đủ cho mọi nhu cầu chỉnh thẳng, và tránh trường hợp một
giá trị rác biến ảnh thành hướng khác.

## Hình học

1. Ảnh được thu theo `LongEdge` như trước, ra kích thước `FitW × FitH` (đã đổi trục
   theo EXIF). Kích thước đầu ra là `round(w·FitW) × round(h·FitH)`, nên `LongEdge`
   luôn là cận trên của cạnh dài đầu ra.
2. Khung cắt đứng yên trong ảnh đã xoay; nội dung xoay quanh tâm khung cắt và tự
   phóng to `s = |cos θ| + max(a/b, b/a)·|sin θ|` (với `a = w·FitW/2`, `b = h·FitH/2`)
   — hệ số nhỏ nhất để bốn góc khung cắt sau khi xoay ngược vẫn nằm trong khung,
   tức không hở góc nào.
3. Mỗi pixel đầu ra ánh xạ ngược qua phép xoay `R(−θ)/s` rồi qua phép nghịch đảo
   EXIF về toạ độ pixel nguồn. Ma trận ảnh-nguồn → đầu ra ở dạng "toạ độ mép pixel"
   là hệ của Skia: thiết bị đặt nó làm ma trận canvas (bản xuất) hoặc ma trận cục
   bộ của runtime shader màu (màn hình), còn ảnh con `ImageShader` để nguyên toạ độ
   texel, nên phần chỉnh màu và LUT không đổi một dòng.

Server lấy mẫu bằng Lanczos3 hai chiều (cùng hạt nhân với bộ thu nhỏ từng dòng cũ):
ảnh nhỏ thu trước về kích thước làm việc rồi xoay trên bản thu (hạt nhân rộng 1
pixel, 7×7 điểm mẫu); ảnh lớn đọc nguồn theo từng mảng đầu ra với cửa sổ nguồn có
trần, nên bộ nhớ không phụ thuộc kích thước ảnh. Thiết bị dùng lọc bilinear của
Skia; khác biệt chỉ ở độ sắc nét chứ không ở vị trí — đó là điều `crop-test.ts`
kiểm bằng các ô màu phẳng.

Skia tự áp EXIF orientation khi giải mã JPEG (`MakeImageFromEncoded`), nên trên máy
ảnh luôn ở chiều đúng; bộ số vàng có ca orientation 6 và 8 để khoá giả định này.

## Là hình học, không phải màu

- `look.HasColor` / `hasColor` **không** tính khoá `crop`: ảnh chỉ cắt vẫn nhận màu
  của buổi chụp, `look.Effective` / `effectiveLook` gộp màu buổi chụp vào và giữ
  crop của ảnh.
- Màu cho ảnh chụp tiếp (`LookRecord`) không mang crop: `look.Check` từ chối khoá
  `crop` (khoá lạ) và `toSessionLook` chỉ gửi các thanh màu.
- Chọn preset màu hay kéo thanh chỉnh màu chỉ thay các khoá màu, giữ nguyên `crop`.
- **Chép/dán look chỉ chép màu, không chép crop.** Crop là bố cục của một tấm cụ
  thể; dán cho 80 ảnh mà mang khung cắt của ảnh mẫu là phá bố cục từng tấm. Dán
  look giữ crop sẵn có của ảnh đích.
- `export.Payload.Changes` tính crop khác trung tính là "đã chỉnh", nên ảnh chỉ cắt
  vẫn được kết xuất khi xuất và trong album (album dùng cùng `Renderer.Render`).

## Kiểm tra

- `go test ./internal/imaging/geometry ./internal/export ./internal/look` — kẹp dữ
  liệu, hướng xoay, tự phóng, kích thước đầu ra, orientation 6/8, không hở góc, hai
  đường lấy mẫu khớp nhau, `Changes`.
- `cd preview && npx tsx crop-test.ts` — ma trận TS khớp Go (<1e-6), màu các ô khớp
  ảnh Go xuất (<14 mức), đường vẽ Skia thật qua CanvasKit khớp cùng bộ số, và Skia
  giải mã JPEG orientation 6 đúng chiều.
- Sinh lại số vàng sau khi đổi công thức (đổi cả hai bên):
  `go test ./internal/export -run 'TestCropGolden|TestOrientationFixtureUpToDate' -update`.
