# Chữ ký nguồn gốc ảnh xuất

Ảnh giao cho khách có thể được chứng minh là do studio xuất ra và chưa bị sửa pixel
sau khi xuất. Mỗi bản xuất JPEG phía máy chủ mang một **manifest nguồn gốc** kèm
**chữ ký HMAC-SHA256** do máy chủ ký bằng khoá cấu hình, và xác minh được qua
`POST /v1/provenance/verify`.

Đây **không phải C2PA**, không phải chứng nhận pháp lý và không chống được người
giữ khoá máy chủ. Giới hạn đầy đủ ở [cuối tài liệu](#giới-hạn-trung-thực).

## Bật/tắt và phạm vi

- Cờ nằm trong **hồ sơ giao ảnh** (`GET/PUT /v1/me/delivery-profile`), trường
  `provenance` (boolean), **mặc định `false`**. Không cần migration: hồ sơ đã lưu
  dạng JSON trong `delivery_profiles.profile`; bản ghi cũ thiếu trường được đọc là
  `false`.
- Cờ áp cho **bản xuất phía máy chủ**: xuất một ảnh, xuất cả buổi chụp và từng bản
  trong ZIP của công thức xuất. Ảnh xem trước/tải về trong album cho khách không
  mang hồ sơ giao ảnh nên cũng không mang chữ ký.
- **Bản xuất ngay trên điện thoại không được ký**: khoá chỉ nằm ở máy chủ, không
  nhúng vào app. Cờ trong hồ sơ không làm bản xuất trên máy có chữ ký giả.
- Thiếu khoá (`PROVENANCE_KEY` trống): tính năng **tắt rõ ràng** — bản xuất vẫn
  chạy nhưng **không nhúng** đoạn chữ ký, `POST /v1/provenance/verify` trả
  `501 not_configured`, app ẩn mục kiểm tra. Không bịa chữ ký.
- Cờ chỉ được bật ở Cài đặt (mục hồ sơ giao ảnh) và lưu cùng hồ sơ. Không lưu thêm
  dữ liệu cá nhân nào trên máy chủ; manifest nằm trong ảnh khách nhận.

## Vị trí trong file JPEG

Manifest nằm trong một **đoạn APP3 (`0xFFE3`)** có phần đầu
`hfoto-provenance\0` theo sau là JSON gọn (UTF-8, không escape HTML). Đoạn được
chèn ngay **trước dữ liệu nén (SOS)**, sau các đoạn metadata hiện có (APP0 JFIF,
EXIF, XMP, IPTC, ICC). Trình xem ảnh bỏ qua APP3 lạ nên ảnh mở bình thường; đổi tên
file không ảnh hưởng vì chữ ký nằm trong byte ảnh. Không có chữ ký ẩn trong pixel.

Nếu file đã có đoạn của ta thì nó bị thay thế (không cộng dồn). Nhiều đoạn trong
cùng một file bị coi là không hợp lệ (`bad_manifest`).

Manifest (tên trường ngắn để luôn vừa một đoạn APP):

```json
{
  "v": 1,
  "alg": "HMAC-SHA256",
  "kid": "1a2b3c4d",
  "studio": "Studio Ảnh Việt",
  "session": "a1b2c3d4",
  "image": "e5f6a7b8",
  "exportedAt": "2026-12-28T08:00:00Z",
  "digestKind": "pixels-rgb8-v1",
  "digest": "<64 ký tự hex>",
  "sig": "<base64url không đệm>"
}
```

| Trường | Ý nghĩa |
|---|---|
| `v`, `alg`, `digestKind` | Phiên bản định dạng (1), thuật toán chữ ký, quy tắc digest |
| `kid` | 8 ký tự hex đầu của SHA-256(`"hfoto-provenance-key-id-v1\0"` + khoá). Không lộ khoá; dùng biết khoá nào đã ký khi xoay |
| `studio` | **Tên tác giả/studio** trong hồ sơ giao ảnh lúc kết xuất (`delivery-profile.creator`, đã làm sạch, tối đa 100 ký tự). Không có thì để trống — **không** fallback sang tên/email tài khoản |
| `session`, `image` | Mã công khai rút gọn: 8 hex đầu của SHA-256(`"hfoto-provenance-code-v1\0"` + UUID buổi/ảnh). Đủ đối chiếu trong studio, **không** đủ để tra cứu API (API cần UUID đầy đủ và vẫn kiểm chủ sở hữu). Không chứa token, email, tên khách hay tên file |
| `exportedAt` | Thời điểm kết xuất, RFC3339 UTC (giây) |
| `digest` | SHA-256 pixel của ảnh (xem dưới) |
| `sig` | HMAC-SHA256 trên chuỗi ký chuẩn (xem dưới), base64url không đệm |

## Cách tính digest (`pixels-rgb8-v1`)

Digest được tính trên **pixel đã giải mã**, không trên byte file:

```
SHA-256( "hfoto-provenance-pixels-v1\n" ||
         width  (uint32 big-endian) ||
         height (uint32 big-endian) ||
         các pixel RGB 8-bit, hàng trước cột sau,
         3 byte mỗi pixel, không kênh alpha )
```

Ảnh được giải mã bằng `image/jpeg` của Go (chuẩn Go 1.23+): JPEG màu (YCbCr) chuyển
sang RGB theo phép `color.YCbCrToRGB` (ITU-R BT.601), ảnh xám nhân bản giá trị xám
cho ba kênh. **Không** áp EXIF orientation: digest là của ma trận pixel lưu trong
file. Ảnh nguồn của bản xuất đã được chuẩn hoá hướng, ảnh xuất không mang EXIF
orientation.

Hệ quả (và giới hạn):

- Sửa **một pixel** rồi giữ manifest cũ → digest khác → `modified`.
- Nén lại JPEG (kể cả cùng chất lượng, hoặc crop/resize) → pixel đổi → `modified`.
- Ghi lại/chèn lại **metadata khác** (EXIF, XMP, IPTC, đổi thứ tự đoạn) mà pixel
  giữ nguyên → digest không đổi, vẫn hợp lệ. Nhờ vậy công cụ chỉ sửa metadata không
  làm mất hiệu lực.
- Đổi riêng metadata giao ảnh (ví dụ sửa tác giả trong XMP/EXIF) **không bị phát
  hiện**, vì chữ ký bảo vệ pixel + manifest chứ không bảo vệ các metadata khác.
- Cắt/xoá đoạn APP3 hoặc chỉnh sửa manifest → `no_signature`/`bad_signature`.

## Chữ ký và khoá

Chuỗi ký (UTF-8, LF giữa các dòng, nhãn cố định để không phụ thuộc thứ tự JSON):

```
hfoto-provenance
v=<v>
alg=<alg>
kid=<kid>
studio=<studio>
session=<session>
image=<image>
exportedAt=<exportedAt>
digestKind=<digestKind>
digest=<digest>
```

`sig = base64url_nopad( HMAC-SHA256( khoá, chuỗi ký ) )`. Khoá là **32 byte** cấu
hình qua biến môi trường, base64 chuẩn (sinh bằng `openssl rand -base64 32`):

| Biến | Ý nghĩa |
|---|---|
| `PROVENANCE_KEY` | Khoá hiện tại, dùng để ký ảnh mới. Trống thì tắt tính năng |
| `PROVENANCE_KEY_PREVIOUS` | Danh sách khoá cũ phân tách bằng dấu phẩy, chỉ dùng để **xác minh** ảnh đã xuất trước khi xoay khoá |

- Khoá không nằm trong repo, không ghi log. Khoá sai định dạng/không đủ 32 byte làm
  server từ chối khởi động (giống `STORAGE_SECRET_KEY`).
- **Xoay khoá:** đặt `PROVENANCE_KEY` = khoá mới; đặt `PROVENANCE_KEY_PREVIOUS` =
  (các) khoá cũ còn cần xác minh; triển khai lại. Ảnh cũ xác minh bằng khoá cũ nhờ
  `kid`, ảnh mới ký bằng khoá mới. Sau khi hết nhu cầu xác minh ảnh cũ (hoặc mất
  khoá cũ) thì bỏ khỏi danh sách — ảnh cũ sẽ báo `bad_signature` khi xác minh.
- Khoá này tách khỏi `STORAGE_SECRET_KEY`: lộ/tắt nó không làm hỏng Drive hay TOTP.
- Bất kỳ ai giữ khoá/máy chủ đều ký được ảnh "hợp lệ"; chữ ký chứng minh **ảnh do
  máy chủ này ký và chưa bị sửa sau đó**, không chứng minh người gửi ảnh là chủ ảnh.

## Endpoint xác minh

```
POST /v1/provenance/verify
Authorization: Bearer <phiên đăng nhập>
Content-Type: application/json

{ "imageBase64": "<base64 chuẩn của file JPEG>" }
```

Mọi route cần đăng nhập. Chưa cấu hình khoá → `501` mã `not_configured`. Người
dùng đã đăng nhập bất kỳ đều xác minh được; endpoint **không tra cơ sở dữ liệu** và
chỉ trả những trường vốn nằm công khai trong manifest của chính ảnh (studio, thời
điểm xuất, mã buổi/ảnh rút gọn, `kid`, digest) — không trả chữ ký thô, email, tên
buổi/khách hay dữ liệu người dùng khác.

Giới hạn: ảnh JPEG tối đa **32 MB** (body JSON tối đa 45 MB), tối đa **64 triệu
pixel** (ảnh progressive tối đa 25 triệu pixel), **12 lượt / 15 phút / tài khoản**,
tối đa **2 ảnh giải mã đồng thời** trên tiến trình. Ảnh chỉ nằm trong bộ nhớ của
lượt yêu cầu: không ghi đĩa, không lưu DB, không ghi log ảnh/chữ ký/nội dung
manifest.

Phản hồi `200`:

```json
{
  "valid": true,
  "reason": "ok",
  "message": "Ảnh hợp lệ: chữ ký nguồn gốc khớp và ảnh chưa bị sửa sau khi xuất.",
  "manifest": {
    "version": 1,
    "algorithm": "HMAC-SHA256",
    "keyId": "1a2b3c4d",
    "studio": "Studio Ảnh Việt",
    "session": "a1b2c3d4",
    "image": "e5f6a7b8",
    "exportedAt": "2026-12-28T08:00:00Z",
    "digestKind": "pixels-rgb8-v1",
    "digest": "<hex>"
  }
}
```

`valid=false` thì không có `manifest`. `reason` ổn định, client đọc `reason`:

| `reason` | Nghĩa |
|---|---|
| `ok` | Chữ ký đúng với khoá đã cấu hình và digest khớp pixel hiện tại |
| `no_signature` | Ảnh JPEG hợp lệ nhưng không có đoạn manifest (ảnh chưa ký, hoặc đã bị công cụ bóc metadata) |
| `bad_signature` | Manifest đọc được nhưng chữ ký sai, khoá lạ, hoặc có trường trong manifest bị sửa |
| `bad_manifest` | JSON hỏng, phiên bản/thuật toán lạ, có nhiều hơn một manifest |
| `modified` | Chữ ký đúng nhưng digest không khớp pixel ảnh → ảnh đã bị sửa sau khi xuất |
| `corrupt` | Không đọc được ảnh JPEG (hỏng, cụt, quá nhiều pixel) |

Mã HTTP khác: `400 invalid_input` (body/base64 sai, thiếu `imageBase64`, trường lạ,
không phải JPEG, Content-Type sai), `401 unauthorized`, `413 invalid_input` (body
hoặc ảnh quá lớn), `429 rate_limited` kèm `Retry-After` (hết lượt hoặc đang bận),
`501 not_configured`.

## Phía ứng dụng

- **Cài đặt → Thông tin giao ảnh**: công tắc "Ký chữ ký nguồn gốc khi xuất ảnh"
  (mặc định tắt) lưu vào hồ sơ.
- **Cài đặt → Kiểm tra nguồn gốc ảnh**: chọn ảnh JPEG đã xuất, gửi
  `POST /v1/provenance/verify`, hiện hợp lệ/không kèm lý do và thông tin công khai.
  Trạng thái thuần TS ở `mobile/src/state/provenance.ts` (test trong
  `preview/provenance-test.ts`), API ở `ApiClient.verifyProvenance`.
- **Giới hạn bộ chọn ảnh trên iOS (chưa xong):** bản preview web đọc nguyên byte file
  nên kiểm tra đầy đủ. Trên iOS, `ImageExport.pickImage` hiện dùng chung với logo/truy
  vết nên thu ảnh về **PNG tối đa 1024 px** — mất byte JPEG gốc và đoạn chữ ký. Bộ
  chọn JS báo rõ thay vì gửi ảnh đã bị đổi; cần thêm phương thức native trả byte ảnh
  gốc (đây là việc còn lại, chưa kiểm chứng trên máy thật).

## Giới hạn trung thực

- **Cắt/chỉnh metadata mất chữ ký.** Xoá đoạn APP3 (hoặc công cụ dựng lại file mà bỏ
  đoạn lạ) → `no_signature`, không phải `bad_signature`. Sửa nội dung manifest →
  `bad_signature`.
- **Sửa pixel là fail.** Chỉnh màu, crop, nén lại, thậm chí lưu lại JPEG cùng chất
  lượng đều đổi pixel → `modified`.
- **Metadata giao ảnh (EXIF/XMP/IPTC) không nằm trong chữ ký.** Sửa tác giả/bản
  quyền trong XMP sau khi xuất không bị phát hiện; ghi lại metadata mà giữ pixel thì
  vẫn hợp lệ (có chủ ý).
- **Không phải C2PA/chứng nhận pháp lý.** Không có chuỗi chứng thư, không có tin cậy
  công khai ngoài máy chủ này; xác minh cần endpoint của ta và tài khoản. Không thay
  thế giám định pháp lý.
- **Tin vào máy chủ và khoá.** Người kiểm soát khoá/máy chủ ký được ảnh bất kỳ; mất
  khoá cũ thì ảnh cũ không xác minh được nữa.
- Chỉ nhận **JPEG**. Không đọc orientation EXIF (ảnh xuất đã chuẩn hoá hướng).
- Digest tính theo codec JPEG của Go; một bộ giải mã khác có thể làm tròn màu khác
  một mức, nên xác minh luôn qua máy chủ của ta, không tự cài lại công thức ở client.

## Kiểm thử

- `backend/internal/provenance`: ký/xác minh, tất định, digest pixel, sửa 1 pixel,
  sửa manifest, ảnh không dấu, ảnh hỏng, khoá sai/xoay khoá, bom giải nén.
- `backend/internal/export`: worker ký ảnh xuất thường và bản ZIP công thức xuất; tắt
  công tắc/thiếu khoá thì không ký; đổi hồ sơ chữ lúc kết xuất không làm mất hiệu lực.
- `backend/internal/api`: 401/400/413/429/501, ảnh hỏng, rate limit, giới hạn đồng
  thời, không ghi log, không lộ dữ liệu người dùng khác, xuất→xác minh thật.
- `preview/provenance-test.ts` và `preview/itest.ts`.
