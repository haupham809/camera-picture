# Công thức xuất nhiều bản

Một lần bấm ra bản in, bản Facebook và bản gửi khách: mỗi đích có cạnh dài, chất
lượng JPEG, đóng dấu và mẫu tên file riêng. Lưu thành **công thức xuất**, chạy nhiều
công thức một lượt cho cả buổi chụp hoặc một ảnh, rồi tải về **một ZIP**.

## Endpoint

```
GET    /v1/export-recipes
POST   /v1/export-recipes
PUT    /v1/export-recipes/{id}
DELETE /v1/export-recipes/{id}
POST   /v1/images/{id}/export-recipes
POST   /v1/sessions/{id}/export-recipes
GET    /v1/export-runs/{id}/zip
```

Mọi route cần phiên đăng nhập. Chưa bật lưu trữ managed (`MINIO_ENDPOINT` +
`DATABASE_URL`) thì route của công thức trả `501 not_configured`, như xuất ảnh.
Tài nguyên của người khác — công thức, buổi chụp, ảnh, lượt xuất — trả **404** như
không tồn tại.

### Công thức

```json
{
  "name": "Bản in",
  "longEdge": 3000,
  "quality": 95,
  "watermark": "© Studio Ảnh Việt",
  "watermarkLogo": { "position": "top-right", "scale": 0.25, "opacity": 0.8 },
  "filenamePattern": "{goc}-{so}"
}
```

| Trường | Mặc định | Giới hạn |
|---|---|---|
| `name` | — | 1..80 ký tự, không ký tự điều khiển; tên lặp được phép |
| `longEdge` | bỏ trống = giữ nguyên | 64..20 000 pixel; gửi `0` tường minh là lỗi |
| `quality` | `90` | 1..100 |
| `watermark` | không đóng | tối đa 60 ký tự, ký tự phải có trong phông nhúng (giống chữ đóng dấu album) |
| `watermarkLogo` | không đóng | cùng luật với logo link album: `position` 5 góc, `scale` 0.08..0.5, `opacity` 0.1..1; bỏ trống trường con thì lấy mặc định; dùng logo studio hiện tại của tài khoản **lúc kết xuất** |
| `filenamePattern` | `{goc}` | xem bên dưới |

Mỗi người tối đa **20 công thức**. Server kiểm giống preset: lỗi trả `400
invalid_input` kèm câu giải thích; vượt giới hạn trả `409 conflict`.

Hồ sơ giao ảnh (tác giả, bản quyền, email, website…) vẫn được nhúng vào mọi bản
xuất như trước — công thức không thay đổi phần đó.

### Mẫu tên file

Cùng placeholder với đổi tên hàng loạt ([docs/batch-rename.md](batch-rename.md)):

- `{goc}` — tên file gốc bỏ đuôi
- `{ten}` — tên buổi chụp đã slug hoá (`Đám cưới` → `dam-cuoi`)
- `{ngay}` — `YYYYMMDD` theo UTC của giờ chụp
- `{so}` — số thứ tự trong lượt, ít nhất 4 chữ số

`{{` và `}}` là chữ `{` `}`. Ký tự cấm trên tệp và đường dẫn (`/ \ < > : " | ? *`,
ký tự điều khiển) bị từ chối; placeholder lạ, ngoặc hở, tên kết quả quá 200 ký tự
cũng bị từ chối. Đuôi file xuất **luôn là `.jpg`**; tên gốc có ký tự lạ được thay
bằng `_`. Thứ tự tính `{so}` xác định theo `CapturedAt`, tên file, rồi id ảnh — như
đổi tên hàng loạt.

### Chạy một lượt

```json
// POST /v1/sessions/{id}/export-recipes
{ "recipeIds": ["..."], "minRating": 0, "flaggedOnly": false }
```

`POST /v1/images/{id}/export-recipes` chỉ nhận `recipeIds`. Bộ lọc của buổi chụp
bỏ ảnh đã loại như xuất thường; ảnh chưa có JPEG nào trên máy chủ được đếm vào
`skipped`. Tham số của công thức được **chụp lại vào từng việc** lúc bấm: sửa hay
xoá công thức sau đó không đổi lượt đang chạy.

Phản hồi `202`:

```json
{ "runId": "...", "jobIds": ["..."], "count": 6, "skipped": 1 }
```

Các việc chạy trong **hàng đợi export sẵn có** (`GET /v1/jobs/{id}` để theo dõi).
Không kết xuất gì đồng bộ trong HTTP.

Giới hạn mỗi lượt: tối đa **10 công thức**, **100 ảnh**, **300 bản** (ảnh × công
thức). Vượt thì `400 invalid_input`. Mã công thức trùng trong `recipeIds` được gộp.

### Thư mục và tên trong ZIP

Mỗi công thức một thư mục tên lấy từ tên công thức, đã lọc ký tự cấm (rỗng →
`cong-thuc`). Trùng tên **không phân biệt hoa/thường** — kể cả sau khi lọc ký tự —
được đánh số theo thứ tự chọn: `Bản in`, `bản in (2)`, `Bản in (3)`… để Windows và
macOS không ghi đè nhau lúc giải nén.

Trong mỗi thư mục, tên file lấy từ mẫu; nếu hai ảnh cho ra cùng tên (ví dụ hai ảnh
gốc trùng tên và mẫu chỉ có `{goc}`) thì bản sau nhận `-2`, `-3`… trước đuôi
(`DSC_0001.jpg`, `DSC_0001-2.jpg`). So không phân biệt hoa/thường.

Mỗi bản được kết xuất vào **khoá lưu riêng** trong kho managed của server (không
đổ sang Drive của người dùng, không ghi đè asset `export` của ảnh). File giữ **24
giờ** kể từ lúc ghi rồi được dọn.

### Tải ZIP

`GET /v1/export-runs/{runId}/zip`:

- Chưa xong (còn việc `queued`/`running`) → `409 conflict`.
- Xong hết → ZIP không nén (Store), tên UTF-8. Mỗi ảnh × công thức là một mục,
  nằm trong thư mục của công thức đó. Bản `failed`, file không còn đọc được hoặc
  lớn hơn 100 MB được ghi vào `THIEU.txt` ở gốc ZIP kèm lý do; các bản còn lại
  vẫn có.
- Tối đa 2 ZIP cùng lúc mỗi tiến trình; quá thì `429 rate_limited` kèm
  `Retry-After`. Cả ZIP tối đa 2 GB.
- Chỉ chủ của lượt tải được; người khác `404 not_found`.

## Phía ứng dụng

`ExportPanel` có thẻ **Công thức xuất** (khi xuất cả buổi chụp hoặc một ảnh): tạo,
sửa, xoá công thức; chọn nhiều công thức; chạy một lượt; xem tiến độ và **Tải ZIP
về máy** qua bảng chia sẻ (native tải file, không qua JS). Trạng thái và quy tắc
kiểm nằm ở `mobile/src/state/exportRecipes.ts` (kiểm thử trong Node bằng
`preview/export-recipes-test.ts`); server vẫn là nơi phán quyết cuối.

## Giới hạn đã biết

- Chạy theo danh sách ảnh chọn lẻ chưa có: chỉ cả buổi chụp (có bộ lọc sao/cờ)
  hoặc một ảnh. Mục "Chọn nhiều công thức một lượt" ẩn ở phạm vi chọn lẻ.
- Logo đóng dấu là logo studio hiện tại của tài khoản lúc kết xuất; chưa chụp lại
  logo vào payload công thức. Chưa tải logo nào thì việc xuất công thức có logo
  hỏng với thông báo rõ (và vào `THIEU.txt`), không lặng lẽ bỏ logo.
- File bản công thức bị dọn sau 24 giờ; tải ZIP trước mốc đó.
- Chỉ đọc JPEG nguồn lớn nhất server có như xuất ảnh thường; RAW không được tráng
  mà lấy JPEG nhúng.
