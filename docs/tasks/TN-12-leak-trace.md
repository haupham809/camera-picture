# TN-12 — Dấu chìm truy vết rò rỉ ảnh

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/leak-trace` |
| Đợt | 4 |
| Migration được cấp | `0039_leak_trace.sql` (chỉ khi thật cần) |
| Vùng file chính | backend/internal/imaging (gói mới), backend/internal/gallery, mobile màn hình chia sẻ, preview tests |
| Pull request | #33 |

## Vì sao

Ảnh xem trước của studio bị chụp màn hình rồi phát tán; nhiếp ảnh gia muốn biết link nào đã rò rỉ
mà ảnh vẫn sạch đẹp, không có dấu hiện rõ. Các app duyệt ảnh thông thường chỉ đóng chữ watermark
nhìn thấy được; dấu chìm theo từng link là năng lực riêng của hfoto.

## Phạm vi

- Gói mới trong `backend/internal/imaging` (tên do người làm chọn, ví dụ `trace`) nhúng dấu chìm vào
  ảnh JPEG server dựng cho khách xem (tối thiểu bản preview và bản tải về; thumbnail có thể bỏ qua
  nếu quá nhỏ — ghi rõ) theo từng link. Mã định danh ngắn, ổn định, suy ra từ share id + HMAC với
  secret của server (tính lại được, tránh thêm cột; chỉ thêm migration `0039` nếu thật sự cần).
- Không nhìn thấy bằng mắt thường: PSNR/SSIM đo được (ví dụ PSNR ≥ 40 dB trên ảnh test), giữ nguyên
  kích thước và định dạng JPEG, không làm hỏng chỉnh màu/watermark/logo hiện có.
- Bền: sống sót khi nén lại JPEG (q≈80), đổi sáng/tương phản nhẹ và thay đổi kích thước vừa phải
  (ví dụ 0.8×–1.25×) trên ảnh đủ lớn (cạnh ngắn ≥ 800 px). Ghi rõ điều kiện đã đo và giới hạn
  trung thực (cắt mạnh, xoay, phủ chữ sẽ làm mất dấu — đừng hứa quá).
- Xác minh: endpoint có xác thực để chủ tài khoản tải lên ảnh nghi rò rỉ (giới hạn dung lượng/kiểu,
  không lưu ảnh, chống DoS) → trả link khớp (id, buổi, tiêu đề, trạng thái) hoặc "không tìm thấy
  dấu" rõ ràng. Chỉ tìm trong link của CHÍNH chủ tài khoản; không dương tính giả trên ảnh không có
  dấu; không ghi log ảnh hay mã.
- Mobile: mục trong màn hình chia sẻ/duyệt ảnh phù hợp: chọn ảnh nghi vấn (dùng cơ chế chọn ảnh
  hiện có), gửi, hiện kết quả. State/controller test bằng preview harness; tsc.
- Nếu thêm dữ liệu mới: cập nhật `backend/internal/legal/web/privacy.html` và `legal_test.go` theo
  `TestPrivacyCoversEveryTable`; nội dung đúng thực tế.
- Tài liệu: `docs/leak-trace.md` — thuật toán, định dạng mã, giới hạn trung thực, cách kiểm, chi phí
  CPU.

## Xong khi

- [x] Vòng nhúng → giải mã đúng trên ảnh tổng hợp nhiều kích thước; cùng vào ra cùng kết quả
      (deterministic) và có golden
- [x] Bền JPEG q80 + đổi kích thước đã đo; không dương tính giả trên ảnh thường; test đỏ nếu tắt nhúng
- [x] Handler: ownership 404/không lộ link người khác; ảnh hỏng/quá lớn/sai định dạng; chưa đăng
      nhập 401; rate limit
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là) (không sửa Swift nên không chạy xcodebuild)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-27

#### Quyết định

- Gói mới `backend/internal/imaging/trace`: hoa văn cosin hai chiều tần số thấp trên ô 32×32 px,
  mỗi ô mang một bit của gói 8 byte (5 byte mã link 40 bit + 3 byte CRC-24), bit gán theo toạ độ ô
  `(tx + 15*ty) mod 64`, dấu ký băm theo toạ độ, biên độ ±3 mức cộng đều R,G,B. Chọn hoa văn trải
  trên 32 px thay vì QIM trên DCT 8×8 vì lệch lưới khi đổi kích thước và nén lại JPEG làm QIM 8×8
  mất đồng bộ.
- Mã = 5 byte đầu `HMAC-SHA256(STORAGE_SECRET_KEY, "hfoto/leak-trace/v1\0" || shareID)`. Không thêm
  cột/bảng, **không dùng** migration `0039_leak_trace.sql`. Thiếu `STORAGE_SECRET_KEY` thì tắt cả
  nhúng lẫn endpoint (`501 not_configured`); xoay khoá này làm ảnh cũ không còn đối chiếu được.
- Nhúng trong `export.Render` sau khi vẽ watermark/logo, trước lần mã hoá JPEG duy nhất (q85), qua
  trường `Trace` ngoài JSON của `Payload`/`RenderOptions`. Preview và bản tải về (cùng tier preview)
  có dấu; **thumbnail bỏ qua có chủ ý** để lưới album không phải dựng lại hàng trăm ảnh nhỏ; ảnh
  dưới 128 ô (ví dụ 320×320) không nhúng. Khoá cache của `galleryRenderer` có thêm mã link để hai
  link không dùng chung ảnh.
- Endpoint `POST /v1/leak-trace` (bắt buộc đăng nhập, JSON `{imageBase64}`): chỉ nhận JPEG/PNG,
  ≤ 8 MB, ≤ 12 MP (kiểm kích thước trước khi giải mã); thử tỉ lệ 1,0 rồi 0,78–1,28 bước 0,005, ảnh
  cạnh dài ≤ 1100 px thử thêm xuống 0,30 để chịu được module chọn ảnh iOS thu 1024/640 px. Chỉ so
  mã với link của chính chủ (`Repo.SharesOfOwner`, gồm cả link thu hồi/hết hạn); mã của link người
  khác trả "không tìm thấy dấu". Không lưu ảnh, không ghi log ảnh/mã; giới hạn 8 lượt / 15 phút /
  chủ tài khoản và tối đa 2 lượt giải mã đồng thời (429 + `Retry-After`). Không thêm dữ liệu lưu nên
  không sửa `privacy.html` / `legal_test.go`.
- Mobile: mục "Truy vết ảnh rò rỉ" trong `SharePanel`, dùng lại `ImageExport.pickImage` qua
  `tracePicker` (không thêm dependency, không sửa Swift); `LeakTraceController` ở
  `mobile/src/state/leakTrace.ts`, test trong `preview/leak-trace-test.ts`. Tự ẩn khi máy chủ báo
  `not_configured`.

#### Đã thử và đo

- `go test ./internal/imaging/trace -v` (đạt): round-trip 400×400…1600×1200 + PNG; golden
  `testdata/golden.json`; 40 mặt phẳng nhiễu không dấu không qua CRC; ảnh thường không dấu đi trọn
  `DecodeBytes` trả không tìm thấy; mã link khác chỉ khớp đúng link đó.
- PSNR q85 (JPEG có dấu so với không dấu), ảnh tổng hợp 1200×800: gradient 43,97 dB, ảnh mẫu
  43,95 dB, nhiễu vừa 60..199 40,76 dB; nhiễu trắng đủ dải 0..255 chỉ ~39,3 dB (trường hợp xấu
  nhất, đã ghi trong tài liệu).
- Bền trên ảnh 800×800, 1200×800, 1000×1500: nén lại q80 và q60; sáng +8/-10 + tương phản 1,08/0,9
  rồi q80; thu 0,8× và phóng 1,25× (bilinear) rồi q80 — tất cả giải đúng mã. Thu 0,5× và 0,3125×
  (CatmullRom, PNG) đúng trên ảnh mẫu. **Hỏng**: ảnh nhỏ thu 0,3125× bằng bilinear rồi nén q85
  trên nền nhiễu ngẫu nhiên (chỉ là đường rơi xuống 640 px khi PNG 1024 px vượt 2 MB).
- Benchmark Apple M1 Max (`-benchtime=3x`): `Embed` 2048×1365 ~9,5 ms (gồm sao chép RGBA); giải mã
  thẳng ~5,5 ms; giải mã ảnh thu 0,8× (quét ~80 tỉ lệ) ~0,39 s, cộng dồn ~1,1 GB cấp phát tạm.
- `go test ./internal/gallery -run 'TestTrace|TestSharesOfOwner'` với Postgres thật (cả memory và
  pg): khớp active/revoked/expired, không lộ link chủ khác, 401/400/429/501, trần lượt, suất đồng
  thời, preview + download buộc dựng kèm ShareID, Render trả nil không được chuyển hướng ảnh gốc.
- `go test ./internal/api -run TestGalleryRenderTrace`, `go test ./internal/export -run TestRenderTrace`
  (đạt): chữ đóng dấu còn nguyên, cache và mã theo từng link đúng.
- `preview`: `npm test` (thêm `leak-trace-test.ts` 23/23), `npm run typecheck`, `npx vite build` (đã
  xoá `dist`); `mobile`: `npx tsc --noEmit`; `check.sh --full` đạt.
- Đã gộp các đợt `origin/develop` mới (TM-04, TN-02, TN-03, live album, xoá tài khoản); conflict ở
  `scripts.test` và `export.Payload`/`RenderOptions` đều giữ cả hai phía (hạt phim vẽ trước, dấu chìm
  nhúng sau watermark/logo).
- Toàn bộ backend `go test -p 2 -count=1 -race -timeout 20m -v ./...` (chạy lại sau khi gộp TN-03;
  dùng `-timeout 20m` như CI vì bộ test vượt trần mặc định 10 phút khi máy nhiều việc) với Postgres
  `cam_12` + MinIO thật: 40 gói `ok`, 0 `--- SKIP`, 0 FAIL, không `DATA RACE`, `gofmt`/`go vet` sạch.
- E2E server thật cổng 8442 + `ITEST_STRICT=1 npx tsx itest.ts` (chạy lại sau khi gộp TN-03 và live
  album): 269 đạt, 0 hỏng, 0 bỏ qua; gồm kiểm ảnh preview và ảnh tải về mang dấu chìm đúng link, ảnh
  gốc không dấu trả "không tìm thấy".

#### CHƯA kiểm chứng, giới hạn thật

- Chưa thử trên ảnh chụp thật/RAW thật hay trình duyệt/thiết bị thật; mới đo trên ảnh tổng hợp và
  itest với ảnh 900×600.
- Không hứa sống qua: cắt mạnh, xoay/lật, phủ chữ/hình lớn, chỉnh sáng/tương phản mạnh gây
  cháy/đen, JPEG dưới q60, đổi tỉ lệ ngoài 0,78–1,28 với ảnh lớn, ảnh dưới 128 ô, chụp lại từ bản in.
- Chưa đo hiệu năng album thật: link thường (không chỉnh màu, không đóng dấu) trước đây chuyển
  hướng ảnh nguồn, nay phải dựng preview một lần rồi cache theo (link, ảnh); nhiều link × nhiều ảnh
  có thể đẩy cache 96 MB nhanh hơn.
- Chưa kiểm thử iOS thật (không sửa Swift); chọn ảnh dùng `ImageExport.pickImage` sẵn có (thu tối
  đa 1024 px, có thể rơi 640 px); Android chưa có picker nên mục này chỉ hiện lời giải thích.
- Chưa có nút mở thẳng buổi/link từ kết quả; giao diện chỉ hiện tiêu đề, trạng thái, id link, id buổi.
- Xoay `STORAGE_SECRET_KEY` làm mất khả năng đối chiếu ảnh cũ.

#### Việc còn lại

- Thử với ảnh chụp màn hình thật từ iPhone/Android/Chrome để chốt thang tỉ lệ 0,30–1,28 và ngưỡng
  PSNR; cân nhắc tách khoá `LEAK_TRACE_KEY` riêng để xoay khoá lưu trữ không làm mất dấu cũ.
