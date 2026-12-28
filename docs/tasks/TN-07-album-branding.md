# TN-07 — Thương hiệu riêng cho album

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/album-branding` |
| Đợt | 2 |
| Migration được cấp | `0047_album_branding.sql` |
| Vùng file chính | backend/internal/gallery/web, Cài đặt |
| Pull request | #43 |

## Vì sao

Khách của studio phải thấy thương hiệu studio, không phải hfoto.

## Phạm vi

- Tên studio, logo, màu nhấn, ảnh bìa, lời chào
- Màu tự bảo đảm độ tương phản đọc được

## Xong khi

- [x] Chữ người dùng nhập không chèn được HTML hay CSS
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-28

**Quyết định**

- Thương hiệu lưu theo studio (tài khoản gốc) trong bảng additive
  `album_branding` (migration `0047_album_branding.sql`, một dòng mỗi studio, ảnh logo và ảnh
  bìa chung dòng nhưng đọc metadata riêng để `/info` không kéo bytea). Route
  `/v1/me/album-branding` (+ `/logo`, `/cover`) đi qua hook `Resolve` và
  `authz.AuthorizeActive`: chủ/biên tập sửa (`share_manage`), mọi thành viên studio
  đọc, người ngoài chỉ thao tác studio riêng của họ; dữ liệu chéo studio không lộ.
- Ảnh logo/ảnh bìa dùng chung `watermark.NormalizeImage` (PNG/JPEG ≤ 2 MB, mỗi cạnh
  ≤ 2048 px, ≤ 4 triệu pixel, mã hoá lại PNG 8-bit để mất EXIF/ICC; PNG ≤ 6 MB mỗi
  ảnh, tổng hai ảnh ≤ 12 MB). Gửi dạng `{"pngBase64": "..."}` như logo đóng dấu.
- Màu nhấn chỉ nhận `#rrggbb` (rỗng = mặc định `#4c8dff`). `ResolveAccent` trộn dần
  về phía trắng tới khi đạt tương phản WCAG ≥ 4.5:1 với nền nâng cao `#232327`, rồi
  chọn chữ đen/trắng có tương phản cao hơn (luôn ≥ 4.58:1). App mô phỏng cùng thuật
  toán để xem trước; màu gốc người dùng chọn vẫn được lưu, màu hiển thị tính lúc đọc.
- Trang khách `/g/{token}`: `/info` sau khi mở khoá trả `branding` (tên, lời chào, màu
  đã điều chỉnh, màu chữ, `hasLogo`, `hasCover`); ảnh qua
  `/g/{token}/branding/{logo|cover}` có kiểm token như ảnh album (link sai/hết
  hạn/thu hồi 404, album có mật khẩu trả `401 password_required` trước khi mở khoá).
  Chữ chỉ vào DOM bằng `textContent`/thuộc tính; màu chỉ đặt `--accent`/`--accent-ink`
  bằng `style.setProperty` sau khi `web/branding.js` lọc đúng regex `#rrggbb`; CSP vẫn
  là hash `script-src`/`style-src` + Trusted Types, không `unsafe`.
- **Link cũ:** không chụp thương hiệu vào link như logo đóng dấu; trang đọc trực tiếp
  từ studio lúc khách mở nên đổi thương hiệu sau đó có hiệu lực với cả link cũ còn
  hạn. Quyết định và lý do ghi ở [docs/album-branding.md](../../docs/album-branding.md).
- Privacy/legal: thêm bảng `album_branding` vào `privacy.html` + `disclosed`; file xuất
  dữ liệu cá nhân có mục `albumBranding` (kèm ảnh base64); khoá ngoại tới `users` là
  `ON DELETE CASCADE` nên xoá tài khoản xoá theo.
- Mobile: `AlbumBrandingSection` trong Cài đặt, `AlbumBrandingStore` + `resolveAccent`
  không import React (test Node), API client có các method branding; chọn/gửi logo và
  ảnh bìa dùng lại `ImageExport.pickImage`. Nối `preview/album-branding-test.ts` vào
  cuối chuỗi `scripts.test` của `preview/package.json`.
- Trước khi mở PR đã gộp `origin/develop` (TN-06 sổ khách hàng, `0046_clients.sql`);
  giải conflict `preview/package.json` giữ cả `clients-test.ts` và
  `album-branding-test.ts`. Sau khi PR #41 (TN-09 hàng đợi bền) merge, gộp tiếp
  `origin/develop` (`bfa1943`); conflict duy nhất vẫn ở `preview/package.json`, giữ
  đủ `offline-durable-test.ts` rồi tới `album-branding-test.ts` ở cuối chuỗi.
  `mobile/ios/ImageExport` của TN-09 không đụng tới luồng chọn ảnh thương hiệu.
  Sau khi PR #42 (TN-08 thống kê buổi chụp) merge, gộp tiếp `origin/develop`
  (`aaca76c`); conflict `README.md` (giữ cả mục Thống kê buổi chụp và Thương hiệu
  album) và `preview/package.json` (thêm `session-stats-test.ts` trước
  `album-branding-test.ts`).

**Đã thử**

- `check.sh --full`: **ĐẠT** toàn bộ sau khi gộp develop (TN-06 + TN-09 + TN-08): gofmt,
  go vet, tsc mobile, typecheck preview, luật Cascable/RAW/HALD, commit, migration
  `0047` liên tục sau `0046`.
- Mobile `npx tsc --noEmit`; preview `npm run typecheck`, `npm test` (có
  `album-branding-test.ts`: 60 đạt, 0 hỏng), `npx vite build` rồi xoá `preview/dist`.
- Backend: `gofmt`/`go vet` sạch; `go test -p 2 -count=1 -race -timeout 20m -v ./...`
  với Postgres + MinIO thật: 42 gói `ok`, 0 FAIL, 0 SKIP (gồm `internal/api` 559s,
  `internal/gallery` 41.7s, `internal/store/pg` 249.5s).
- Conformance memory+pg cho repo branding (`TestRepoAlbumBranding`: chưa đặt, ghi/đọc
  chữ giữ ảnh, cô lập người khác, trần tổng byte, sao chép slice, xoá idempotent);
  API handler test (`TestAlbumBrandingHTTP`: 401, validation trường/màu/ảnh/dung lượng,
  chữ HTML không bị escape-hỏng, chuẩn hoá ảnh, chủ khác không thấy, ảnh công khai,
  mật khẩu, đổi sau khi tạo link, thu hồi 404); `TestStudioRouteRoles` +
  `TestStudioBrandingScope` cho ma trận vai trò studio; `TestResolveAccentContrast`
  (vàng nhạt, trắng, đen, đen/xám, mọi màu đạt ≥ 4.5 kể cả màu chữ);
  `TestBrandingPageSecurity` + CSP hash/Trusted Types; `legal` + `store/pg` account
  export/delete phủ bảng mới.
- Itest thật với server cổng 8460 (Postgres + MinIO): 352 đạt, 0 hỏng, 0 bỏ qua, gồm
  nhóm Thương hiệu album (validation màu, tải logo/bìa, `/info`, ảnh công khai, trang
  `/g/{token}` + CSP, đổi sau khi tạo link, chủ khác không lộ, thu hồi 404).
- curl/script kiểm trang `/g/{token}` sau gộp: tên studio chứa HTML không chèn vào
  HTML, màu `#000000` → `#8a8a8a` chữ đen, logo/bìa `200 image/png`, CSP hash +
  Trusted Types không `unsafe`, thu hồi `204` rồi `/info` + `/branding/logo` +
  `/branding/cover` đều `404`; đã kill server theo pid.

**CHƯA kiểm chứng**

- Bố cục thương hiệu trên trình duyệt thật và thiết bị iOS thật (chưa chạy simulator
  hay chụp màn hình; mới kiểm HTML/CSP bằng test/curl và test Node/preview).
- `ImageExport.pickImage` trên máy thật với ảnh PNG/JPEG lớn: giới hạn 2 MB/2048 px
  phía máy chủ đã test, phía native dùng lại module sẵn có và mới typecheck.
- Ảnh PNG/JPEG quá 2048 px bị từ chối (không tự thu nhỏ); ảnh HEIC từ PHPicker phụ
  thuộc native đã chuyển sang JPEG/PNG — chưa thử trên máy thật.
- Màu nhấn lưu giá trị gốc; nếu sau này đổi ngưỡng/tắc tương phản thì link cũ tự theo
  luật mới (đã ghi tài liệu).

**Việc còn lại**

- Xem lại kích thước/khung ảnh bìa và bố cục header trang khách trên điện thoại và
  desktop thật.
- (tuỳ chọn) nút xoá toàn bộ thương hiệu trong Cài đặt; API `DELETE
  /v1/me/album-branding` đã có sẵn.
