# Dấu chìm truy vết ảnh rò rỉ

Ảnh album khách xem có một mã chìm vô hình riêng cho từng link chia sẻ. Nếu ảnh bị
chụp màn hình rồi phát tán, nhiếp ảnh gia tải ảnh nghi vấn lên app; máy chủ đọc mã
trong ảnh rồi nói ảnh thuộc link nào (tiêu đề, buổi chụp, trạng thái link). Ảnh
không có dấu thì trả lời rõ "không tìm thấy dấu truy vết".

Mã nằm trong chính pixel ảnh như một hoa văn rất nhỏ, không có chữ hay logo hiện
ráo. Mục tiêu là không thấy bằng mắt thường (PSNR ≥ 40 dB trên ảnh test) và không
làm hỏng chỉnh màu, watermark hay logo studio đang có.

## Phạm vi nhúng

| Đường ảnh | Có dấu chìm? |
|---|---|
| Ảnh **preview** khách xem trong album (`/g/{token}/photos/{id}/image/preview`) | Có |
| Ảnh khách **tải về** (`.../download`, cả ảnh lẻ lẫn ZIP) — cũng dùng tier preview | Có |
| **Thumbnail** (lưới album) | Không — cố ý bỏ qua để lưới không phải giải mã lại hàng trăm ảnh nhỏ |
| Ảnh preview có ít hơn 128 ô 32 px (ví dụ 320×320) | Không — quá nhỏ để nhúng chắc tay |
| Ảnh xuất của chủ ảnh (`/v1/.../export`) | Không — dấu chỉ gắn với link album cho khách |

Dấu được nhúng sau khi áp chỉnh màu, vẽ logo và chữ đóng dấu, ngay trước lần mã
hoá JPEG duy nhất (chất lượng 85 như cũ), nên không có thêm một lần nén JPEG nào và
kích thước ảnh giữ nguyên.

## Khoá và mã link

- Khoá HMAC là `STORAGE_SECRET_KEY` của máy chủ (32 byte, base64 — cùng khoá đang
  dùng cho mã hoá lưu trữ). `trace.Derive` tách miền bằng nhãn
  `hfoto/leak-trace/v1\0` rồi lấy **5 byte đầu** của `HMAC-SHA256(key, nhãn || shareID)`.
- Mã là 40 bit, in ra dạng hex 10 ký tự. Không thêm cột hay bảng nào: mã suy ra từ
  `share_id` nên tính lại được bất cứ lúc nào (không cần migration `0039`).
- Không có `STORAGE_SECRET_KEY` thì tính năng tự tắt: ảnh không có dấu và
  `POST /v1/leak-trace` trả `501 not_configured`. **Đổi/xoay khoá này làm ảnh cũ
  không còn đối chiếu được** — cần biết khi vận hành.

## Định dạng gói nhúng

Mỗi bit nằm trong một ô `32×32` px. Khối 8 byte (64 bit) gồm:

```
byte 0..4  mã 40 bit (HMAC ở trên)
byte 5..7  24 bit thấp của CRC-32/IEEE(mã 5 byte)
```

Bit thứ `i` (0..63, MSB trước) được gán cho ô `(tx, ty)` theo
`(tx + 15*ty) mod 64` — hàm của toạ độ ô chứ không phụ thuộc số cột, để lúc giải
mã mất hay thêm một cột ô ở mép không làm lệch cả ảnh. Dấu ký ±1 của từng ô lấy từ
`splitmix64(tx, ty)` để hoa văn không cộng hưởng với gradient tự nhiên.

Mỗi ô cộng lên cả ba kênh R,G,B (cùng một lượng nên sắc màu không đổi):

```
delta(x, y) = dấu_ký · 3.0 · (2·bit − 1) · cos(π(x+0.5)/32) · cos(π(y+0.5)/32)
```

với `x, y = 0..31` trong ô, sau đó kẹp về `0..255`. Hoa văn cosin hai chiều tần số
thấp có tổng bằng 0 nên độ sáng trung bình của ô không đổi, biên độ chỉ **±3 mức**
trên thang 8-bit. Ảnh dưới 128 ô (`nx*ny < 128`) không nhúng và trả nguyên ảnh.

Kết quả tất định cho cùng ảnh + cùng khoá + cùng `shareID`; có golden
`backend/internal/imaging/trace/testdata/golden.json` (sinh lại bằng
`go test ./internal/imaging/trace -update`).

## Giải mã và xác minh

1. Ảnh tải lên phải là JPEG hoặc PNG, ≤ 8 MB và ≤ 12 triệu pixel (chặn bom giải
   nén trước khi giải mã; PNG được nhận vì module chọn ảnh iOS trả PNG thu nhỏ).
2. Với từng tỉ lệ thử `s` (bước 0,005, từ 1,0 ra hai phía):
   ảnh lớn thử `0.78..1.28` (phủ yêu cầu 0.8–1.25 cộng sai số làm tròn);
   ảnh có cạnh dài ≤ 1100 px thử thêm xuống `0.30` để chịu được module chọn ảnh
   iOS thu về 1024 px hoặc 640 px. Ảnh được thu/phóng về `(w/s, h/s)` bằng bilinear,
   chia ô 32 px, cộng tương quan `sáng(x,y)·cos·cos` của từng ô vào bit tương ứng
   (tổng mềm, có dấu ký), lấy dấu tổng làm bit và kiểm CRC 24 bit. Gặp CRC đúng thì
   dừng.
3. Mã 40 bit tìm được chỉ được so với `trace.Derive(key, shareID)` của **các link
   thuộc chính chủ tài khoản đang đăng nhập** (`Repo.SharesOfOwner`, gồm cả link đã
   thu hồi/hết hạn). Ảnh mang mã link của người khác trả về "không tìm thấy dấu",
   không lộ link đó tồn tại.
4. Trả về `found: true` kèm `share: {id, sessionId, title, status, expiresAt,
   revokedAt?}` với `status` là `active` / `revoked` / `expired`, hoặc
   `found: false, message: "không tìm thấy dấu truy vết trong ảnh này"`.

Không lưu ảnh, không ghi log ảnh hay mã (kể cả khi lỗi). Không thêm bảng/cột dữ
liệu nên chính sách quyền riêng tư (`backend/internal/legal/web/privacy.html`) giữ
nguyên. Bộ đếm giới hạn lượt nằm trong RAM, không ghi xuống đĩa.

## API

`POST /v1/leak-trace` — cần đăng nhập (401 nếu chưa), `Content-Type: application/json`:

```json
{ "imageBase64": "<JPEG hoặc PNG, base64 chuẩn, không có tiền tố data:>" }
```

- `200` + `{ "found": false, "message": "…" }` hoặc `{ "found": true, "share": {…} }`
- `400 invalid_input`: thiếu ảnh, base64 hỏng, không phải JPEG/PNG, quá 8 MB hoặc
  quá 12 MP
- `401 unauthorized`: chưa đăng nhập
- `429 rate_limited` + `Retry-After`: quá **8 lượt / 15 phút / tài khoản** (lượt
  lỗi đầu vào cũng bị đếm), hoặc đang có 2 lượt giải mã chạy đồng thời
- `501 not_configured`: máy chủ không có `STORAGE_SECRET_KEY` nên tắt truy vết

## Chống lạm dụng

- Thân JSON tối đa 12 MB (đủ cho 8 MB ảnh sau base64), chặn trước khi giải base64.
- Trần 12 triệu pixel và chỉ nhận JPEG/PNG; kiểm kích thước bằng `DecodeConfig`
  trước khi giải mã.
- Tối đa 2 lượt giải mã cùng lúc (toàn tiến trình); vượt thì 429 ngay, không xếp
  hàng. Giới hạn lượt theo chủ tài khoản như trên.
- Không đọc ảnh từ mạng, không lưu đĩa; ảnh chỉ nằm trong RAM của lượt yêu cầu.

## Chi phí CPU (đo trên Apple M1 Max, `go test -bench . -benchtime=3x`)

| Việc | Thời gian | Ghi chú |
|---|---|---|
| Nhúng `trace.Embed` vào ảnh 2048×1365 | ~9,5 ms | Gồm cả sao chép RGBA 11 MB; trên đường render còn tốn giải mã + mã hoá JPEG sẵn có |
| Giải mã ảnh không đổi kích thước (sau khi giải JPEG) | ~5,5 ms | Thử tỉ lệ 1,0 trước nên thoát ngay |
| Giải mã ảnh đã thu 0,8× (2048×1365 → 1638×1092) | ~0,39 s | Quét ~80 tỉ lệ; cấp phát ~1,1 GB cộng dồn trong cả lượt, đệm tạm mỗi tỉ lệ vài chục MB (ảnh 12 MP tới ~150 MB) |

Nhúng chạy một lần cho mỗi cặp (link, ảnh) rồi nằm trong cache LRU của
`galleryRenderer` (khoá cache có thêm mã link). Xác minh hiếm khi chạy, nên chi phí
lớn nhất được giới hạn bằng trần lượt + 2 suất đồng thời.

## Điều kiện đã đo và giới hạn trung thực

Đo bằng `backend/internal/imaging/trace/trace_test.go` trên ảnh tổng hợp (gradient,
hoa văn giống ảnh, nhiễu ngẫu nhiên), đo trên máy M1 Max ngày 2026-12-27:

- **Kích thước ẩn**: PSNR giữa JPEG q85 không dấu và có dấu: gradient **43,97 dB**,
  ảnh mẫu **43,95 dB**, nhiễu ngẫu nhiên 60..199 **40,76 dB** (1200×800). Ảnh nhiễu
  trắng đủ dải 0..255 chỉ ~39,3 dB — đó là trường hợp xấu nhất, không phải ảnh thật.
- **Sống sót** trên ảnh 800×800, 1200×800, 1000×1500 (cả gradient và ảnh mẫu):
  nén lại JPEG **q80**; **q60**; đổi sáng +8 / -10 kèm tương phản 1,08 / 0,9 rồi
  nén q80; thu **0,8×** và phóng **1,25×** (cả chiều ngang/dọc, bilinear) rồi nén
  q80 — tất cả giải đúng mã. Ảnh thu 0,5× và 0,3125× (CatmullRom, PNG) cũng giải
  đúng trên ảnh mẫu — phủ đường module chọn ảnh iOS thu về 1024/640 px.
  Đã thử thêm các tỉ lệ lẻ 0,817 / 0,873 / 0,937 / 1,033 / 1,173 / 1,237 trong lúc
  tinh chỉnh (chưa đưa vào test thường trú).
- **Không dương tính giả**: 40 mặt phẳng nhiễu ngẫu nhiên không dấu không qua CRC;
  nhiều ảnh thường không dấu (gradient/hoa văn/nhiễu) đi trọn `DecodeBytes` trả
  `found=false`; mã của link khác chỉ khớp đúng mã của link đó. Ngoài CRC 24 bit,
  bước xác minh còn so khớp đủ 40 bit mã với link của chủ tài khoản.

**Không hứa** (và test không khẳng định): dấu sẽ mất nếu ảnh bị **cắt mạnh** làm
lệch lưới ô, **xoay** (kể cả 90°/180°), **lật**, phủ chữ/hình lớn lên phần lớn ảnh,
chỉnh tương phản/sáng mạnh tới cháy/đen hàng loạt, nén JPEG rất thấp (dưới q60 chưa
đo), đổi tỉ lệ ngoài khoảng 0,78–1,28 với ảnh lớn (ảnh nhỏ ≤ 1100 px thử tới 0,30),
hoặc ảnh có ít hơn 128 ô 32 px / bị in ra rồi chụp lại. Riêng ảnh nhỏ bị thu 0,3125×
bằng bilinear rồi nén JPEG q85 trên nền nhiễu ngẫu nhiên đã hỏng — trường hợp phải
rơi xuống 640 px chỉ xảy ra khi PNG 1024 px vượt 2 MB; ảnh thật thường không tới
mức đó.

## Cách kiểm

```bash
cd backend
go test ./internal/imaging/trace -v                 # vòng nhúng, PSNR, bền, dương tính giả, golden
go test ./internal/imaging/trace -bench . -benchtime=3x -benchmem
go test ./internal/export -run TestRenderTrace -v   # nhúng trong lần mã hoá JPEG duy nhất
TEST_DATABASE_URL=... go test ./internal/gallery -run 'TestTrace|TestSharesOfOwner' -v
go test ./internal/api -run TestGalleryRenderTrace -v
cd ../preview && npx tsx leak-trace-test.ts         # FeaturesApi.verifyLeak + LeakTraceController
```

Kiểm tay trên server chạy thật (cùng `STORAGE_SECRET_KEY`):

```bash
# 1. Tạo link, mở link bằng trình duyệt, tải ảnh preview hoặc bấm tải ảnh về
# 2. Gửi ảnh tải về lên endpoint (cần token đăng nhập của chủ album)
curl -sS -X POST "$API_BASE/v1/leak-trace" \
  -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  --data-binary "$(printf '{"imageBase64":"%s"}' "$(base64 < anh-tai-ve.jpg | tr -d '\n')")"
```

## Ghi chú phía ứng dụng

Màn hình chia sẻ (`mobile/src/features/share/SharePanel.tsx` → `LeakTraceSection`) có
mục **Truy vết ảnh rò rỉ**: nút chọn ảnh dùng chung `ImageExport.pickImage` đã có
cho logo (không thêm dependency, không sửa Swift), gửi `imageBase64`, hiện tiêu đề,
trạng thái, id link và id buổi, hoặc câu "Không tìm thấy dấu truy vết trong ảnh này".
Phần này tự ẩn khi máy chủ trả `not_configured`. Trạng thái được giữ trong
`mobile/src/state/leakTrace.ts` (`LeakTraceController`), kiểm bằng
`preview/leak-trace-test.ts`.
