# Chỉnh màu cơ bản — nguồn sự thật duy nhất

File này là hợp đồng giữa **thiết bị** (`mobile/src/color/adjust.ts`: SkSL và bản
CPU tham chiếu) và **server** (`backend/internal/imaging/adjust/`). Hai bên phải cho
cùng kết quả, nếu không ảnh xuất ra khác ảnh người dùng thấy khi chỉnh.

## Tham số

Nằm trong `Edit.overrides`:

| Khoá | Khoảng | Mặc định | Ý nghĩa của giá trị dương |
|---|---|---|---|
| `amount` | 0..1 | 1 | Cường độ LUT. Không thuộc công thức dưới đây |
| `exposure` | -3..3 | 0 | Sáng hơn, đơn vị EV (+1 = gấp đôi ánh sáng) |
| `contrast` | -1..1 | 0 | Tương phản mạnh hơn |
| `temperature` | -1..1 | 0 | Ấm hơn |
| `tint` | -1..1 | 0 | Ngả hồng tím (âm: ngả xanh lá) |
| `saturation` | -1..1 | 0 | Bão hoà hơn (-1: đen trắng) |
| `highlights` | -1..1 | 0 | Vùng sáng sáng hơn |
| `shadows` | -1..1 | 0 | Vùng tối sáng hơn |

Đọc khoan dung và **giống nhau ở hai bên**: thiếu, sai kiểu, NaN hay vô cực thì lấy
mặc định; ngoài khoảng thì kẹp; khoá lạ thì bỏ qua. Chỉ nhận số, không nhận chuỗi số.

Mọi tham số bằng 0 thì **không đổi một bit nào**.

## Công thức

Đầu vào `c` là sRGB đã mã hoá, không nhân alpha, trong [0,1].
`luma(c) = 0.2126 r + 0.7152 g + 0.0722 b`, tính trên giá trị đã mã hoá.

```
1. Phơi sáng và cân bằng trắng — trong không gian TUYẾN TÍNH
     wb   = (2^(0.5·temperature), 2^(-0.35·tint), 2^(-0.5·temperature))
     gain = 2^exposure · wb / luma(wb)
     c    = encode(decode(c) · gain)          bỏ qua khi cả ba tham số bằng 0

2. Vùng sáng và vùng tối
     y = clamp(luma(c))
     c = c · (1 + 0.75·(shadows·(1-y)² + highlights·y·(1-y)))

3. Tương phản, từng kênh
     t = clamp(c)
     c = c + 0.9·contrast·t·(1-t)·(2t-1)

4. Bão hoà
     c = c + (c - luma(c))·saturation

5. clamp về [0,1]
```

Sau đó mới tới LUT: `mix(c, lut(c), amount)`.

### Vì sao chọn như vậy

- **Bước 1 tuyến tính, phần còn lại thì không.** Phơi sáng và cân bằng trắng là phép
  nhân ánh sáng, chỉ đúng trong không gian tuyến tính. Các bước còn lại là thao tác
  cảm nhận, và LUT cũng làm việc trên giá trị đã mã hoá (xem `hald-lut-format.md`).
- **Chia cho `luma(wb)`** để kéo nhiệt độ màu không làm ảnh sáng lên hay tối đi.
- **Bước 2 nhân chung một hệ số** cho cả ba kênh nên không đổi sắc độ.
- **Đường cong chữ S** cố định tại 0, 0.5 và 1: tăng tương phản không tự làm cháy
  trắng hay bết đen.
- **0.75 và 0.9 phải nhỏ hơn 1.** Bằng 1 thì độ dốc chạm 0 ở đầu mút và chi tiết bẹt
  thành một mảng. `TestGrayRampStaysMonotonic` kiểm mọi góc của slider.
- **Không kẹp ở giữa.** Giá trị vượt 1 sau bước 1 được giữ tới bước 5.

## Giới hạn

- Nguồn là JPEG 8-bit. `highlights` âm không khôi phục được vùng đã cháy trắng: dữ
  liệu đó không còn. Kéo `exposure` mạnh sẽ lộ banding.
- `temperature` không phải độ Kelvin; ảnh JPEG đã được máy ảnh cân bằng trắng rồi.
- Công thức coi mọi ảnh là sRGB. Server giữ nguyên ICC profile của ảnh AdobeRGB hay
  Display P3, nên màu gốc đúng, nhưng tác dụng của chỉnh màu và LUT lệch nhẹ so với
  ảnh sRGB.

## Kiểm tra trôi lệch

`backend/internal/imaging/adjust/testdata/golden.json` được sinh từ bản Go. Ba bản
cùng được so với file đó:

| Bản | Test | Ngưỡng |
|---|---|---|
| Go | `go test ./internal/imaging/adjust` | 1e-6 |
| TypeScript | `cd preview && npx tsx adjust-test.ts` | 1e-6 |
| SkSL | cùng lệnh trên; biên dịch và chạy thật bằng CanvasKit | 0,1 mức 8-bit |

Bản kết xuất của server dùng bảng tra để nhanh hơn, và được so với công thức tham
chiếu trong `backend/internal/export/render_test.go`.

**Đổi công thức:** sửa Go, chạy `go test ./internal/imaging/adjust -update`, sửa
`adjust.ts` cho tới khi `adjust-test.ts` xanh, rồi cập nhật file này.
