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
| `hsl<Dải>Hue` | -1..1 | 0 | Bộ pha màu HSL: xoay tông màu trong dải, ±30° khi bằng 1 |
| `hsl<Dải>Sat` | -1..1 | 0 | Độ đậm (độ bão hoà HSL) nhân `1 + giá trị` |
| `hsl<Dải>Lum` | -1..1 | 0 | Độ sáng HSL: dương kéo về trắng, âm kéo về đen |

`<Dải>` là một trong `Red`, `Orange`, `Yellow`, `Green`, `Aqua`, `Blue`, `Purple`,
`Magenta` — 8 dải × 3 thanh = 24 khoá phẳng, ví dụ `hslRedHue`, `hslRedSat`,
`hslRedLum`, `hslOrangeHue`… Không có khoá lồng nhau, nên chúng đi cùng đường với
bảy thanh kia qua chỉnh sửa, màu buổi chụp, preset thanh chỉnh và chép/dán look.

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
     c = clamp(c, 0, 1)

5. Bộ pha màu HSL — trên giá trị đã mã hoá sRGB, sau khi kẹp về [0,1]
     (h, s, l) = rgbToHsl(c)                    h ở [0, 360) độ
     gate = clamp((s − 0.05) / 0.10, 0, 1)      xám/gần xám: 0, đủ từ s ≥ 0.15
     (dh, ds, dl) = (trọng số hai dải kề) · gate
     bỏ qua, giữ nguyên từng bit, khi gate = 0 hoặc (dh, ds, dl) = (0, 0, 0)
     h = (h + 30·dh) mod 360
     s = clamp(s · (1 + ds), 0, 1)
     l = l + (1 − l)·dl   nếu dl ≥ 0
     l = l · (1 + dl)     nếu dl < 0
     c = hslToRgb(h, s, l)

6. clamp về [0,1]
```

Sau đó mới tới LUT: `mix(c, lut(c), amount)`.

### Bộ pha màu HSL

Tám dải có tâm theo góc màu (độ):

| Dải | `Red` | `Orange` | `Yellow` | `Green` | `Aqua` | `Blue` | `Purple` | `Magenta` |
|---|---|---|---|---|---|---|---|---|
| Tâm | 0° | 30° | 60° | 120° | 180° | 240° | 280° | 320° |

**Độ thuộc** là hàm tam giác nối hai tâm kề nhau, cộng lại bằng 1. Với `h` nằm
giữa tâm `c_i` và tâm kế tiếp `c_{i+1}` (dải cuối nối vòng về đỏ qua 360°):

```
t      = (h − c_i) / (c_{i+1} − c_i)
shift  = shift_i + (shift_{i+1} − shift_i) · t
```

trong đó `shift_i = (hue_i, sat_i, lum_i)` của dải `i`. Hệ quả: tại đúng một tâm
dải, dải đó có trọng số 1 và mọi dải khác đúng 0 (màu thuần đỏ không bị dải lục
đụng tới); một góc màu nằm giữa hai tâm (ví dụ 15° giữa đỏ và cam) nhận nửa trọng
số từ mỗi dải. Ngoài khoảng giữa hai tâm kề của nó, một dải có trọng số 0.

**Chuyển đổi RGB ↔ HSL** là công thức HSL chuẩn trên `r, g, b ∈ [0,1]` đã mã hoá
sRGB. `max = max(r,g,b)`, `min = min(r,g,b)`, `d = max − min`,
`l = (max + min) / 2`, `s = d / (1 − |2l − 1|)` (0 khi `d = 0`). Tông màu:

```
max = r:  h = 60 · ((g − b)/d mod 6)
max = g:  h = 60 · ((b − r)/d + 2)
max = b:  h = 60 · ((r − g)/d + 4)
```

`hslToRgb` dùng hàm `hue2rgb(p, q, t)` với `q = l + s − l·s` (khi `l ≥ 0.5`) hoặc
`l·(1+s)`, `p = 2l − q`, `t` lấy phần lẻ sau khi trừ `floor(t)`, ba kênh tại
`h/360 + 1/3`, `h/360`, `h/360 − 1/3`. Cả ba bản (Go, TS, SkSL) viết đúng các bước
trên theo cùng thứ tự và cùng nhánh, kể cả trường hợp `max` bằng nhau.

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
- **Không kẹp ở giữa.** Giá trị vượt 1 sau bước 1 được giữ tới bước 4; chỉ kẹp
  trước bước HSL vì HSL cần màu trong [0,1].
- **HSL làm việc trên sRGB đã mã hoá, sau bước 4.** Bước 2–4 và LUT đều làm trên
  giá trị đã mã hoá; HSL/HSB là mô hình người chỉnh ảnh nghĩ bằng; làm trên ánh
  sáng tuyến tính thì tông màu ở vùng tối rất nhạy với nhiễu và mắt người không
  cảm nhận theo tuyến tính. Đặt sau bước bão hoà để các thanh chung (nhiệt độ,
  bão hoà) quyết định màu nào rơi vào dải nào.
- **0.05/0.15 cho trọng số xám.** Sát xám tông màu không ổn định (nhiễu 1/255 đủ
  xoay 180°), nên dưới `s = 0.05` không đổi gì; từ 0.15 trở lên đủ tác động.
- **Tông màu lấy modulo 360°**, không kẹp; **độ sáng đơn điệu** theo thanh
  luminance (dương kéo về 1, âm kéo về 0) để không đảo sáng tối.
- **Bước HSL bỏ qua hoàn toàn** khi mọi thanh bằng 0, hoặc khi `gate = 0`, hoặc
  khi hai dải kề đều bằng 0: phép chuyển đổi màu không khứ hồi tuyệt đối nên
  "không chỉnh gì" và "dải không liên quan" phải không đổi một bit.
  Trong SkSL, 8 dải là 8 uniform `float3` riêng và chuỗi `if` cố định cho khoảng
  tâm — không phụ thuộc cách Skia hạ mảng có index động xuống GPU, và thứ tự
  uniform khai báo khớp thẳng với `flatAdjustUniforms`.

## Giới hạn

- Nguồn là JPEG 8-bit. `highlights` âm không khôi phục được vùng đã cháy trắng: dữ
  liệu đó không còn. Kéo `exposure` mạnh sẽ lộ banding.
- `temperature` không phải độ Kelvin; ảnh JPEG đã được máy ảnh cân bằng trắng rồi.
- Công thức coi mọi ảnh là sRGB. Server giữ nguyên ICC profile của ảnh AdobeRGB hay
  Display P3, nên màu gốc đúng, nhưng tác dụng của chỉnh màu và LUT lệch nhẹ so với
  ảnh sRGB.
- Bộ HSL không chuyển sang `crs:*` trong sidecar XMP/CSV: bảng `crs:HueAdjustment*`
  của Adobe không cùng công thức và dải nên không quy đổi được. Chỉ bảy thanh cơ bản
  được ghi; ảnh xuất, album và màu buổi chụp thì có đủ bộ HSL.
- Bản xem trước trên trình duyệt xấp xỉ màu bằng CSS filter và bỏ qua bộ HSL; giá trị
  vẫn được lưu và đi vào shader trên máy thật.

## Kiểm tra trôi lệch

`backend/internal/imaging/adjust/testdata/golden.json` được sinh từ bản Go. Ba bản
cùng được so với file đó:

| Bản | Test | Ngưỡng |
|---|---|---|
| Go | `go test ./internal/imaging/adjust` | 1e-6 |
| TypeScript | `cd preview && npx tsx adjust-test.ts` | 1e-6 |
| SkSL | cùng lệnh trên; biên dịch và chạy thật bằng CanvasKit | 0,25 mức 8-bit |

Bản kết xuất của server dùng bảng tra để nhanh hơn, và được so với công thức tham
chiếu trong `backend/internal/export/render_test.go`.

**Đổi công thức:** sửa Go, chạy `go test ./internal/imaging/adjust -update`, sửa
`adjust.ts` cho tới khi `adjust-test.ts` xanh, rồi cập nhật file này.
