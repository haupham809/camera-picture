# TN-14 — Chữ ký nguồn gốc ảnh

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/provenance` |
| Đợt | 4 — tính năng nâng cao |
| Migration được cấp | — |
| Vùng file chính | backend/internal/export (metadata xuất), api, mobile xuất ảnh/Cài đặt, preview tests |
| Pull request | #47 |

## Vì sao

Ảnh giao cho khách thường bị chỉnh sửa rồi phát tán lại; studio cần cách chứng minh ảnh này do mình
xuất ra và chưa bị sửa sau khi xuất. Khác dấu chìm TN-12 (vô hình, truy theo link *xem*), đây là
chữ ký kiểm chứng gắn vào bản *xuất* (JPEG), xác minh được qua máy chủ.

## Phạm vi

- Khi xuất ảnh (một ảnh/buổi chụp/ZIP giao ảnh), nếu bật, nhúng manifest nguồn gốc vào JPEG qua
  pipeline metadata xuất hiện có (XMP hoặc segment khác, giữ trình xem ảnh mở bình thường, tài liệu
  hoá vị trí/định dạng): phiên bản, tên studio (nếu có), mã buổi/ảnh phù hợp (không lộ dữ liệu riêng
  tư), thời điểm xuất, digest SHA-256 của dữ liệu ảnh (nêu rõ cách tính để sửa một pixel là phát
  hiện được), và chữ ký số do máy chủ ký (HMAC-SHA256 với khoá cấu hình hoặc Ed25519 bằng thư viện
  chuẩn; không thêm dependency). Thiếu khoá thì tính năng tắt rõ ràng (501/không nhúng), không bịa
  chữ ký giả.
- Endpoint xác minh có xác thực: tải ảnh lên (giới hạn dung lượng/kiểu, chống DoS, không lưu ảnh,
  không log ảnh) → trả: hợp lệ/không hợp lệ, lý do rõ ràng (không có chữ ký, chữ ký sai, ảnh đã bị
  sửa sau khi xuất, không đọc được ảnh), kèm thông tin công khai trong manifest (studio, thời điểm
  xuất, buổi/ảnh nếu có); không lộ dữ liệu của người dùng khác. Có hạn tốc độ và kiểm tra kiểu/hỏng.
- Bật/tắt nhúng trong hồ sơ giao ảnh/Cài đặt (mặc định quyết định rõ và ghi tài liệu); tài khoản
  khác không thể giả chữ ký. Nếu cần trường/cấu hình mới không cần migration (ưu tiên không
  migration); nếu thêm dữ liệu cá nhân mới phải cập nhật privacy.html + legal_test.go.
- Mobile: mục kiểm tra nguồn gốc ảnh trong màn hình xuất ảnh/Cài đặt: chọn ảnh bằng cơ chế chọn ảnh
  hiện có, gửi xác minh, hiện kết quả rõ ràng; công tắc bật chữ ký; state/controller test không cần
  React; API client; tsc.
- Tài liệu `docs/provenance.md`: định dạng manifest, cách tính digest, khoá/xoay khoá, giới hạn
  trung thực (cắt/chỉnh metadata mất chữ ký; sửa pixel là fail; không phải chứng nhận pháp lý/C2PA).

## Xong khi

- [x] Xuất ảnh có chữ ký → xác minh hợp lệ; sửa 1 pixel hoặc metadata → phát hiện; ảnh không dấu
      trả "không có chữ ký"
- [x] Endpoint/handler: chưa đăng nhập 401, ảnh hỏng/quá lớn/sai định dạng, rate limit; không lộ dữ
      liệu người dùng khác
- [x] Test preview cho state/controller; itest thật xuất ảnh → xác minh; Go tests crypto/export/handler
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-28 / 2026-12-29

**Quyết định**

- Manifest nằm trong **đoạn APP3 (`0xFFE3`)** có đầu `hfoto-provenance\0` + JSON gọn, chèn ngay
  trước SOS sau EXIF/XMP/IPTC; trình xem ảnh bỏ qua đoạn lạ nên mở bình thường, đổi tên file không
  ảnh hưởng. Không nhét chữ ký vào XMP để không đụng bộ chèn hồ sơ giao ảnh và để công cụ chỉ sửa
  XMP không vô tình xoá mất chữ ký.
- Digest **SHA-256 pixel RGB 8-bit sau giải mã JPEG** (không phải byte file): sửa 1 pixel/nén lại/
  crop là `modified`; ghi lại EXIF/XMP/IPTC mà giữ pixel vẫn hợp lệ. Đổi metadata giao ảnh (tác giả
  trong XMP) không bị phát hiện — tài liệu nói rõ.
- Chữ ký **HMAC-SHA256** bằng `PROVENANCE_KEY` (base64 32 byte), `kid` 8 hex từ SHA-256(khoá) để
  xoay khoá; `PROVENANCE_KEY_PREVIOUS` (phân tách dấu phẩy) chỉ để xác minh ảnh cũ. Thiếu khoá:
  export không nhúng, endpoint trả `501 not_configured`, app ẩn mục kiểm tra.
- Tên studio lấy từ `delivery-profile.creator` (nhãn studio người dùng tự đặt trên ảnh xuất); không
  fallback tên/email tài khoản. Mã buổi/ảnh là 8 hex đầu SHA-256 có tách miền của UUID — không đủ
  tra cứu API, không phải token/hash cá nhân. Endpoint xác minh không tra DB, chỉ trả thông tin
  công khai trong manifest.
- Công tắc `provenance` (mặc định **tắt**) thêm vào JSON hồ sơ giao ảnh — không migration, không
  thêm dữ liệu cá nhân lưu trên máy chủ nên giữ nguyên `privacy.html`/`legal_test.go`. Áp cho bản
  xuất phía máy chủ (một ảnh, cả buổi, từng bản trong ZIP công thức); bản xuất trên máy và ảnh album
  cho khách không mang chữ ký vì không giữ khoá.
- Xác minh: `POST /v1/provenance/verify` (đăng nhập bắt buộc), body `{imageBase64}`, JPEG ≤ 32 MB
  (body JSON ≤ 45 MB), ≤ 64 triệu pixel (progressive ≤ 25 triệu), 12 lượt/15 phút/tài khoản, 2 ảnh
  giải mã đồng thời; không lưu đĩa/DB, không log ảnh/chữ ký. Lý do ổn định: `ok`, `no_signature`,
  `bad_signature`, `bad_manifest`, `modified`, `corrupt`; 400/401/413/429/501.
- Mobile: công tắc trong Cài đặt → Thông tin giao ảnh; mục "Kiểm tra nguồn gốc ảnh" trong Cài đặt
  (`ProvenanceController` thuần TS, API `ApiClient.verifyProvenance`). Mọi chuỗi UI mới đều đi qua
  `t()` với khoá vi/en tương ứng (kể cả nhãn lý do, thông điệp bộ chọn ảnh) để hợp nhất với TM-08
  tiếng Anh; `en.ts` thoả `Record<keyof typeof vi, string>`. Bộ chọn iOS dùng
  `ImageExport.pickImage` theo hợp đồng, nhưng bản này thu ảnh về PNG ≤ 1024 px nên bộ chọn báo rõ
  thay vì gửi ảnh đã bị đổi; bản preview web đọc nguyên byte JPEG gốc.

**Đã thử**

- `backend/internal/provenance`: ký/xác minh, tất định từng byte, digest không đổi khi chèn/ghi lại
  metadata, sửa 1 pixel → `modified`, sửa manifest → `bad_signature`, manifest hỏng/hai đoạn/phiên
  bản lạ → `bad_manifest`, ảnh không dấu → `no_signature`, ảnh hỏng/cụt → `corrupt`, khoá sai/xoay
  khoá, parse khoá, chặn JPEG khai kích thước khổng lồ.
- `export`: worker ký bản xuất thường và bản ZIP công thức xuất; tắt công tắc/thiếu khoá → không
  nhúng; hồ sơ chỉ bật chữ ký vẫn ký được (studio rỗng); đổi hồ sơ chữ lúc kết xuất không làm mất
  hiệu lực; cùng đầu vào + khoá + giờ xuất → cùng byte.
- `api`: 401/400/413/429/501, Content-Type, base64 hỏng, trường lạ, ảnh hỏng, rate limit theo tài
  khoản (tài khoản khác không bị khoá lây), hết chỗ đồng thời, không ghi log, phản hồi cho người
  khác giống hệt và không lộ email/chữ ký thô, xuất Drive → tải → xác minh, ảnh gốc → `no_signature`,
  công tắc mặc định tắt → không ký; route vào `TestEveryProtectedRouteRequiresAuth` và
  `TestDisabledFeaturesReturn501`.
- Gộp `origin/develop` (TN-07 album branding, TM-09 store submission): xung đột ở
  `preview/package.json` — giữ đủ chuỗi test cũ cùng `album-branding-test.ts`, đặt `provenance-test.ts`
  cuối; các file dùng chung khác auto-merge.
- Gộp tiếp `origin/develop` (PR #45 TM-08 giao diện tiếng Anh, PR #46 sửa trùng key màn hình ảnh):
  xung đột ở `mobile/src/screens/DeliverySection.tsx` và `preview/package.json`. Giải giữ cả hai
  phía: công tắc chữ ký + thông báo thiếu khoá dùng `t()` với 29 khoá vi/en mới (`provenance_*`,
  `delivery_provenance_*`), phần i18n của develop giữ nguyên; `scripts.test` giữ đủ test cũ,
  `album-branding-test.ts`, `english-test.ts` và `provenance-test.ts` ở cuối. Trên cây đã gộp:
  `mobile npx tsc --noEmit` sạch; `preview npm run typecheck` sạch; `npm test` exit 0 (gồm
  `provenance-test.ts` 43 đạt/0 hỏng và `english-test.ts` 55 đạt/0 hỏng — quét chữ Việt viết cứng
  sạch); `npx vite build` OK rồi xoá `preview/dist`; `bash .claude/skills/camera-code-check/scripts/check.sh --full`:
  **ĐẠT**.
- `preview/itest.ts` với server thật dựng từ cây cuối cổng 8465 (Postgres cam_25, MinIO bucket
  cam-25, `PROVENANCE_KEY` giả, `ITEST_STRICT=1`): **366 đạt, 0 hỏng, 0 bỏ qua**, gồm 15 mục chữ ký
  nguồn gốc (xuất → tải → hợp lệ; ảnh không dấu; sửa manifest; sửa pixel; ảnh hỏng; sai định dạng;
  chưa đăng nhập; người khác chỉ thấy thông tin công khai; tắt công tắc → không ký). Server đã kill
  theo pid.
- `go test -p 2 -count=1 -race -timeout 20m -v ./...` trên cây cuối với Postgres cam_25 + MinIO 9110:
  **exit 0, 43 gói `ok`, 0 `--- SKIP`, 0 FAIL, 0 DATA RACE** (log `r3/t25/test-final.log`).
- `gofmt -l` sạch, `go vet ./...` sạch, `go build ./cmd/api` OK.

**CHƯA kiểm chứng**

- Bộ chọn ảnh trên iOS thật: `ImageExport.pickImage` hiện thu ảnh về PNG ≤ 1024 px nên không giữ
  được byte JPEG gốc và đoạn chữ ký; mục kiểm tra mới chạy đầy đủ trên preview web, chưa kiểm chứng
  trên iPhone thật (không sửa Swift trong task này).
- Chưa mở thử ảnh có APP3 bằng trình xem ảnh thật (Finder/Photos/Lightroom); mới khẳng định bằng
  `image/jpeg` của Go giải mã được và giữ nguyên pixel. Chưa thử công cụ thật ghi lại EXIF/XMP để
  xác nhận hành vi bảo toàn hoặc xoá APP3 (test chỉ mô phỏng chèn đoạn).
- Xoay khoá mới test bằng bộ khoá trong Go và env, chưa thao tác trên server production thật.
- Chưa đo chi phí giải mã lại ảnh 45–61MP trong worker export (thêm một lần giải mã để tính digest);
  test chỉ dùng ảnh nhỏ.
- Giao diện Cài đặt mới chỉ typecheck/test state/SSR tiếng Anh, chưa chụp hoặc bấm thử trong
  trình duyệt/thiết bị.

**Việc còn lại**

- Thêm phương thức native (Swift/ObjC) chọn ảnh trả **byte JPEG gốc** cho mục kiểm tra nguồn gốc,
  thay cho việc dùng chung `ImageExport.pickImage` (logo/truy vết cần bản thu nhỏ PNG); sửa
  `provenancePicker.ts` dùng phương thức đó rồi kiểm chứng trên máy thật.
- Cập nhật `docs/van-hanh.md` / `.env.example` khi chốt quy trình tạo và xoay `PROVENANCE_KEY` trên
  production.
- Cân nhắc thêm tuỳ chọn ký cho bản xuất trên máy (nếu sau này có endpoint ký riêng) hoặc ghi chú rõ
  trong UI xuất trên máy rằng bản đó không có chữ ký.
