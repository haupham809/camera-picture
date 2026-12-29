# Khớp màu theo ảnh mẫu (TN-16)

Khách gửi một ảnh mẫu "em muốn màu như thế này". Tính năng này biến **ảnh nguồn**
(một ảnh trong buổi) + **ảnh tham chiếu** (ảnh mẫu) + **cường độ 0..1** thành một
preset LUT 3D của người dùng, áp được cho ảnh khác và cho ảnh chụp tiếp.

Tất định, không ML, không dịch vụ ngoài, không thêm dependency. Cùng hai ảnh và
cùng cường độ luôn ra cùng LUT từng byte (khoá bằng SHA trong
`backend/internal/imaging/refmatch/testdata/golden.json`). Ảnh chỉ nằm trong bộ
nhớ của lượt gọi: không lưu đĩa, không ghi DB, không log nội dung hay byte ảnh.

## Phạm vi và giới hạn trung thực

- **Không phải AI và không nhận diện bối cảnh.** Gói `refmatch` chỉ khớp phân bố
  màu của hai ảnh; nó không biết đâu là da, trời hay cỏ, và không chép nội dung.
- **Ảnh mẫu lệch sáng/màu mạnh có thể cho kết quả bất ngờ.** Ảnh mẫu tối, ám màu,
  chụp đèn khác hoàn toàn hoặc có mảng màu lớn sẽ kéo cả ảnh nguồn theo thiên
  hướng đó. Cường độ thấp hơn (hoặc slider cường độ preset trên app) làm dịu đi.
- **Không đọc RAW trực tiếp.** Chỉ nhận JPEG/PNG (≤ 8 MB, ≤ 12 triệu pixel, mỗi
  cạnh ≥ 32 px). App chọn ảnh qua `ImageExport.pickImage` (PNG đã thu nhỏ) hoặc
  hộp chọn file trên bản xem trước; muốn dùng ảnh RAW phải xuất JPEG trước.
- **Coi mọi ảnh là sRGB**, bỏ qua ICC profile. Ảnh PNG có alpha được composite lên
  nền trắng trước khi thống kê.
- **Đầu vào 8-bit.** Nguồn JPEG/PNG 8-bit; LUT 33³ nội suy trilinear.
- **Gần xám không được chỉnh sắc.** Vùng có chroma OKLab dưới 0.018 được giữ
  nguyên sắc độ để xám trung tính không bị nhuộm màu ảnh mẫu; màu nhạt cỡ pastel
  rất nhạt có thể ít được kéo theo hơn màu đậm.
- **Ảnh trơn hoặc quá nhỏ bị từ chối** (`400 invalid_input`, thông báo rõ): ảnh
  dưới 32×32 px, hoặc gần một màu (độ lệch chuẩn OKLab dưới ngưỡng ở cả ba trục)
  không đủ phân bố màu để học.
- **Cũng không phải bộ chỉnh tay.** Nó không đổi phơi sáng/độ tương phản dạng
  tham số; mọi thứ nằm trong LUT. Hai ảnh có bố cục màu khác hẳn nhau cho LUT chỉ
  đúng nghĩa "phân bố màu gần giống", không đúng nghĩa "cùng một look sáng tạo".

## Thuật toán

Mã nguồn: `backend/internal/imaging/refmatch/` (`oklab.go`, `refmatch.go`,
`cube.go`). Không dùng ML, không phụ thuộc thư viện ngoài ngoài thư viện chuẩn Go.

### 1. Lấy mẫu và kiểm tra ảnh

- Giải mã an toàn: kiểm magic JPEG/PNG, `image.DecodeConfig` trước khi giải mã để
  chặn quá số pixel (`MaxPixels = 12_000_000`), kích thước và số byte
  (`MaxBytes = 8 MB`).
- Lấy mẫu **đều toàn ảnh** theo bước cố định, tối đa `maxSamples = 32768` pixel
  (không ngẫu nhiên). Pixel composite alpha lên trắng rồi lượng tử về 8-bit —
  đúng đầu vào mà LUT sẽ nhìn thấy.
- Đổi sang **OKLab** (công thức Björn Ottosson, D65): sRGB → tuyến tính
  (`c ≤ 0.04045 ? c/12.92 : ((c+0.055)/1.055)^2.4`) → LMS → căn bậc ba → OKLab.
- Ảnh bị coi là trơn khi độ lệch chuẩn của cả ba trục OKLab đều dưới ngưỡng
  (L < 0.008, a < 0.004, b < 0.004).

### 2. Ánh xạ phân bố màu

**Sáng (trục L)** — khớp phân vị 1D:

- Sắp xếp L của ảnh nguồn (`src`) và ảnh mẫu (`ref`).
- Với giá trị `L`: tính hạng `p = F_src(L)` (CDF nội suy tuyến tính trên mảng đã
  sắp xếp), rồi lấy `L_ref = Q_ref(p)` (phân vị nghịch của mẫu, bảng 33 điểm phân
  vị nội suy tuyến tính; `quantiles = 32`).
- Pha để giữ chi tiết: `L' = L + strength · 0.85 · (L_ref − L)`. Hệ số `0.85`
  (`1 − identityKeep`, `identityKeep = 0.15`) nghĩa là **độ dốc ánh xạ sáng luôn
  ≥ 15% độ dốc gốc** ở mọi cường độ, kể cả 1: vùng tối/sáng không bị bóp thành
  mảng và không tự làm cháy/đen mất chi tiết. Sau đó kẹp L về `[0,1]`.

**Sắc độ (mặt phẳng a-b)** — sliced optimal transport:

- 24 hướng cách đều 15° trong mặt phẳng a-b: `u_k = (cos θ_k, sin θ_k)`,
  `θ_k = 2πk/24`.
- Với mỗi hướng: chiếu mọi mẫu nguồn và mẫu tham chiếu lên `u_k`, khớp phân vị
  1D như trên để được độ dịch `d_k(t) = Q_ref,k(F_src,k(t)) − t` tại hình chiếu
  `t = a cos θ_k + b sin θ_k`.
- Dịch chuyển trung bình: `Δa = (1/24) Σ d_k(t_k) cos θ_k`,
  `Δb = (1/24) Σ d_k(t_k) sin θ_k`.
- Trọng số trung tính: `w = smoothstep(0.018, 0.045, chroma)` với
  `chroma = sqrt(a² + b²)` của màu gốc (trong OKLab). Trọng số này tắt hẳn màu
  xám/gần xám dưới 0.018 và đạt 1 từ 0.045. Ngưỡng dưới phải trên chroma của các
  ô lưới kề đường xám (tới ~0.019) để nội suy LUT không nhuộm xám.
- Kết quả: `a' = a + strength · 0.85 · w · Δa`, `b' = b + strength · 0.85 · w · Δb`.

Nhờ dùng hạng phân vị thay vì trung bình/độ lệch chuẩn, vùng tối nhỏ trong ảnh
mẫu vẫn kéo được vùng tối của ảnh nguồn mà không giả định phân bố hình chuông;
sliced OT lấy trung bình nhiều hướng nên không cộng hưởng một trục màu nào. Tất cả
phép sắp xếp và hướng đều cố định nên kết quả tất định.

### 3. Trở lại sRGB và kẹp gamut

- OKLab → tuyến tính sRGB → mã hoá sRGB, kẹp `[0,1]`.
- Nếu màu ra ngoài gamut sRGB: **giảm chroma** theo tia về trục xám (tìm nhị phân
  hệ số trong 20 bước, giữ nguyên L và tông màu) thay vì kẹp từng kênh — kẹp
  từng kênh xoay tông và làm mất chi tiết vùng bão hoà.
- `strength = 0`: bỏ qua toàn bộ phép biến đổi, ghi thẳng LUT danh tính
  `(r,g,b) = (i/32, j/32, k/32)`. Qua `lut.Apply` ảnh không đổi một bit.

### 4. LUT 3D 33³

- Lưới `LUTSize = 33` mỗi trục, domain `[0,1]` sRGB đã mã hoá (như mọi LUT của
  dự án). Mỗi entry `(r,g,b)` của lưới được đưa qua ánh xạ ở trên rồi ghi thành
  `.cube` (`TITLE`, `LUT_3D_SIZE 33`, `DOMAIN_MIN/MAX`, 6 chữ số thập phân, thứ
  tự `.cube` chuẩn: R nhanh nhất, rồi G, rồi B — khớp `lut.ParseCube`).
- Server lưu preset bằng `preset.Service.CreateFromCube` — cùng đường mã hoá PNG
  hald 64³ (`lut.Cube.ToHald`) như `preset.Convert`, không thêm bảng hay cột dữ
  liệu (không migration).
- Trên app, LUT được nạp 512×512 qua `GET /v1/presets/{id}/lut`; shader
  `mobile/src/color/haldLut.ts` và bản Go dùng chung layout ở
  [docs/hald-lut-format.md](hald-lut-format.md). Vì cường độ đã nằm trong LUT,
  app áp preset này với `amount = 1` (chọn preset trong màn hình ảnh vẫn kéo
  được slider cường độ như preset LUT thường).

### 5. Tóm tắt độ lệch màu trước/sau

Thước đo `Metrics` (cũng là `metrics.before/after/reduced` trong phản hồi API):
**Wasserstein-1 rời rạc trung bình theo phân vị** trên 13 hướng cố định trong
OKLab — trục L và 12 hướng sắc độ cách đều 30° — so phân bố mẫu của ảnh nguồn
(trước, và sau khi đi qua chính LUT vừa dựng) với ảnh tham chiếu:

```
D(A,B) = (1/13) Σ_u (1/33) Σ_{q=0}^{32} |Q_A,u(q/32) − Q_B,u(q/32)|
```

`before` là `D(nguồn, mẫu)`, `after` là `D(LUT(nguồn), mẫu)`, `reduced = before −
after`. Càng nhỏ càng gần ảnh mẫu. Trên ảnh tổng hợp trong test, `after` giảm
khoảng 34% so với `before` ở cường độ 0.85 (và trung bình OKLab của ảnh nguồn
tiến gần ảnh mẫu hơn); ở cường độ 0, `before = after` và `reduced = 0`. Thước đo
là phân bố màu, không phải so khớp từng pixel giữa hai ảnh khác nội dung.

## API

`POST /v1/presets/reference-look` — cần đăng nhập (401 nếu chưa), phân quyền
`presetManage` trên studio đang thao tác như các route preset khác, `Content-Type:
application/json`:

```json
{
  "name": "Màu khách gửi",
  "sourceImageBase64": "<JPEG hoặc PNG, base64 chuẩn, không tiền tố data:>",
  "referenceImageBase64": "<JPEG hoặc PNG, base64 chuẩn>",
  "strength": 0.85
}
```

- `strength` vắng mặt mặc định 0.85; ngoài `[0,1]` là `400 invalid_input`.
- `201 Created` + `{ "preset": <PresetRecord>, "metrics": { "before": …, "after": …, "reduced": … } }`.
  Preset là preset LUT bình thường trong store preset hiện có: hiện ngay trong
  `GET /v1/presets`, có `GET /v1/presets/{id}/lut`, gắn được vào ảnh và màu cho
  ảnh chụp tiếp. Ghi nhật ký `preset.create` với `kind=lut`.
- `400 invalid_input`: thiếu ảnh, base64 hỏng, không phải JPEG/PNG, ảnh quá nhỏ
  (< 32×32), ảnh trơn, tên preset không hợp lệ, trường lạ.
- `413 invalid_input`: thân JSON quá 24 MB, hoặc một ảnh vượt 8 MB, hoặc ảnh
  vượt 12 triệu pixel.
- `409 conflict`: đã đủ 100 preset.
- `429 rate_limited` + `Retry-After`: quá **6 lượt / 15 phút / chủ tài khoản**
  (lượt lỗi đầu vào cũng bị đếm), hoặc đang có 2 lượt khớp màu chạy đồng thời
  trên tiến trình.
- `501 not_configured`: máy chủ chưa bật store preset.

Mọi preset tạo ra thuộc đúng chủ studio do tầng authz trả về; người khác không
thấy trong danh sách và nhận `404` khi lấy LUT (như mọi preset khác).

## Chống lạm dụng

- Thân JSON tối đa 24 MB, chặn trước khi giải base64; mỗi ảnh chặn 8 MB trước khi
  giải base64 và 12 triệu pixel trước khi giải mã pixel.
- Tối đa 2 lượt xử lý đồng thời toàn tiến trình; vượt thì 429 ngay, không xếp
  hàng. Trần lượt theo chủ tài khoản nằm trong RAM (như truy vết ảnh rò rỉ), không
  ghi đĩa.
- Ảnh không rời RAM của lượt gọi; không lưu file tạm, không ghi object storage,
  không log nội dung ảnh.

## Kiểm thử và trôi lệch

- `backend/internal/imaging/refmatch`: tất định + golden SHA
  (`testdata/golden.json`, sinh lại bằng
  `go test ./internal/imaging/refmatch -update`), cường độ 0 là danh tính từng
  bit, xám trung tính không nhuộm, giảm khoảng cách trên ảnh tổng hợp, ảnh nhiễu
  / PNG alpha, từ chối ảnh nhỏ/trơn/hỏng/quá lớn, và tương thích pipeline LUT
  hiện có (`lut.ParseCube`, `preset.Convert`, `lut.SampleHald`, `lut.Apply`).
- `backend/internal/api/reference_look_http_test.go`: 201 + PNG 512×512, người
  khác 404, 400/413/429/401/501, giới hạn lượt theo tài khoản.
- `preview/reference-look-test.ts`: `ApiClient.createReferenceLookPreset`,
  `ReferenceLookController` (chọn ảnh, cường độ, gửi, lỗi, 501) và
  `PresetStore.adopt` tải LUT vào danh sách ngay.
- `preview/itest.ts`: khớp màu trên ảnh JPEG thật → preset → có trong danh sách
  → LUT 512×512 → áp vào ảnh; người khác không thấy; cường độ 0 giữ nguyên.

**Đổi công thức** (`quantiles`, hướng, trọng số, ngưỡng trung tính): chạy lại
`-update`, cập nhật con số trong tài liệu này và ghi rõ lý do trong commit.
