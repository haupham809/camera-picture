# TM-01 — Xoá tài khoản trong app

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/account-deletion` |
| Đợt | 1 |
| Migration được cấp | `0035_account_deletion.sql` (gốc `0030`, đánh lại khi gộp sau `0034` của TM-04) |
| Vùng file chính | backend/internal/auth, api/auth_http.go, store; màn hình Cài đặt |
| Pull request | #30 |

## Vì sao

App Store 5.1.1(v): app cho tạo tài khoản thì phải cho xoá ngay trong app. Thiếu là bị từ chối. Luật Bảo vệ dữ liệu cá nhân cũng cho người dùng quyền này.

## Phạm vi

- Người dùng xác nhận lại danh tính (mật khẩu, hoặc mã TOTP, hoặc đăng nhập Apple/Google lại) rồi mới xoá
- Vô hiệu mọi phiên và link chia sẻ ngay; xoá dữ liệu và file `managed` qua hàng đợi dọn sẵn có; gỡ liên kết Drive nhưng KHÔNG xoá file trong Drive của họ
- Nói rõ gói đăng ký App Store không tự huỷ, kèm đường tới trang quản lý
- Tải về dữ liệu của tôi (JSON) trước khi xoá

## Xong khi

- [x] Sau khi xoá, không bảng nào còn dòng của người đó, có test quét toàn bộ khoá ngoại tới `users`
- [x] Worker chết giữa chừng thì chạy tiếp được
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-27 — gộp TM-04 (quên mật khẩu/xác minh email), đánh lại số migration

**Quyết định**

- Gộp develop `a865416` (TM-04) giữ cả hai phía: xác nhận/xoá/export của TM-01 nằm cạnh đăng
  nhập lại, hạn mức mới, gửi email và đặt lại mật khẩu của TM-04. Xung đột thật ở README,
  `StorageScreen.tsx`, `preview/app-test.ts`, `preview/itest.ts` (ghép cả hai bộ màn hình/test).
  Các file auto-merge đã rà lại: `reauth.go` dùng literal có tên của `limit` mới, bỏ
  `const testPassword` trùng, `admitSignIn` mới của TM-04 vẫn dùng cho xác nhận mật khẩu.
- Đánh lại migration thành `0035_account_deletion.sql` (nội dung giữ nguyên) vì develop đã có
  `0034_email_tokens.sql`; TM-01 gốc được cấp `0030`. `docs/tasks/README.md` vẫn ghi 0030 (bảng
  việc của lead, không sửa theo ràng buộc) — nhờ lead cập nhật cùng lúc merge.
- Bảng `auth_email_codes` của TM-04 đã có khoá ngoại `ON DELETE CASCADE`; bổ sung phủ vào test:
  `seedEverything` gieo mã đặt lại (kèm dấu `BIMAT` để test export bắt nếu lọt) cho
  `TestNoRowSurvivesAccountDeletion`; `exportExcluded` khai `auth_email_codes` nên
  `TestExportCoversEveryTable` chặn lọt và test export không thấy hash; `accounttest` gieo/kiểm
  mã ở cả bản bộ nhớ lẫn Postgres; `memrepo.DeleteUser` xoá cả mã reset và verify. Chính sách
  quyền riêng tư đã có câu của TM-04, thêm mã email đang chờ vào mục xoá tài khoản.
- Test HTTP của TM-01 vẫn dùng bcrypt rẻ (`WithHashCost(bcrypt.MinCost)`) để `internal/api` dưới
  hạn 10 phút khi bật `-race`; production giữ cost 12, test recovery của TM-04 vẫn băm mã và
  mật khẩu mới ở mức production.
- Gộp thêm develop `20327f1` (TN-02 đường cong tông màu, không có migration mới; thêm `-timeout
  20m` cho CI): tự động không xung đột, giữ nguyên cả hai tính năng; migration vẫn là
  `0035_account_deletion.sql` (số lớn nhất trên develop vẫn 0034).

**Đã thử sau khi gộp TM-04 và TN-02**

- `check.sh --full`: ĐẠT (gofmt, go vet, `tsc` mobile, typecheck preview, luật Cascable, file
  cấm, HALD, Conventional Commit, migration 0035 đúng số liên tục sau 0034).
- Backend: `TEST_DATABASE_URL=... TEST_MINIO_ENDPOINT=... go test -p 2 -count=1 -race -v ./...`
  với Postgres và MinIO thật: **39 gói `ok`, 0 FAIL, 0 SKIP, 0 data race, EXIT=0**
  (`internal/api` 507s, `internal/auth` 104s, `internal/auth/memrepo` 182s,
  `internal/store/pg` 231s).
- `mobile`: `npx tsc --noEmit` sạch. `preview`: `npm test` cả 15 bộ 0 hỏng (app-test 312,
  tone-curve-test 109), `npm run typecheck` sạch; `npx vite build` xong rồi xoá `preview/dist`.
- `ITEST_STRICT=1 ITEST_SMTP_PORT=2531 npx tsx itest.ts` với server thật dựng lại từ cây
  đã gộp (cổng 8431, DB `cam_1`, bucket `cam-1`, SMTP giả trong tiến trình, 22 migration):
  **254 đạt, 0 hỏng, 0 bỏ qua** — gồm cả luồng đặt lại mật khẩu/xác minh email của TM-04,
  đường cong tông màu của TN-02 và luồng tải dữ liệu/xoá tài khoản của TM-01; server đã dừng
  theo pid sau khi xong.
- Swift không đổi trong lần gộp (không có xung đột ở `mobile/ios`), nên không build lại
  `xcodebuild`; bản build simulator của vòng trước vẫn áp dụng.

**Chưa kiểm chứng sau khi gộp**

- Gửi thư thật qua nhà cung cấp SMTP thật vẫn chưa thử (itest dùng hộp thư giả):
  xem TM-04. Các mục "Chưa kiểm chứng" của bản đầu bên dưới vẫn nguyên.

### 2026-12-27 — bản đầu, chờ duyệt

**Quyết định**

- Xác nhận lại danh tính trước khi xoá: tài khoản mật khẩu đòi mật khẩu hiện tại, kèm mã TOTP
  hoặc mã dự phòng nếu đã bật hai lớp; tài khoản Apple/Google đòi đăng nhập lại bằng đúng nhà
  cung cấp đã tạo tài khoản (ID token cấp trong vòng 5 phút, nonce bản băm). Danh tính liên kết
  thêm sau đó KHÔNG dùng để xác nhận, vì `LinkOIDC` chỉ cần phiên. Lượt thử mật khẩu/mã dùng
  chung bộ đếm của đăng nhập.
- Xoá là MỘT giao dịch Postgres: khoá dòng `users`, lên lịch xoá file `managed` vào `storage_gc`
  (rút ngắn cả upload còn dở), bỏ lịch xoá file Drive, ghi bản băm mã giao dịch vào
  `retired_purchases` để không chuyền được một lần mua sang tài khoản khác, rồi xoá `users` và
  để khoá ngoại cascade dọn mọi bảng con (kể cả `audit_events`, `gallery_submissions`,
  `auth_email_codes`). Server chết giữa chừng thì giao dịch huỷ, tài khoản còn nguyên; xong rồi
  mà worker dọn file chết thì `storage_gc` còn đó cho lượt sau.
- Mọi phiên và link album mất hiệu lực ngay vì dòng của chúng bị xoá trong cùng giao dịch.
  Thông báo `account_deleted` đi qua LISTEN/NOTIFY của Postgres để đóng luồng sự kiện đang mở ở
  mọi tiến trình.
- Google Drive: thu hồi quyền của ứng dụng ở phía Google sau khi giao dịch xong (best-effort),
  KHÔNG xoá file nào trong Drive. Hàng đợi dọn cũng không bao giờ xoá file Drive của tài khoản
  đã mất quyền.
- Gói App Store không tự huỷ: màn hình Cài đặt nói rõ và có nút mở trang quản lý gói đăng ký.
- Tải dữ liệu của tôi: `GET /v1/me/export` ghi JSON dòng tới đâu gửi tới đó trong giao dịch chỉ
  đọc; gồm mọi bảng đi theo người dùng, trừ hash mật khẩu/mã dự phòng, phiếu đăng nhập, phiên
  khách xem, mã email đang chờ (chỉ có hash) và bộ đếm địa chỉ. Đứt giữa chừng thì kết nối bị
  cắt, không kết thúc như file đủ.
  Giới hạn một lượt mỗi người, hai lượt mỗi server.
- Chính sách quyền riêng tư (`backend/internal/legal/web/privacy.html`) cập nhật theo đúng hành
  vi: bảng `retired_purchases` chỉ còn bản băm mã giao dịch; xoá tài khoản gỡ Drive mà không xoá
  file; gói App Store không tự huỷ; có bước xác nhận và tải dữ liệu. `TestPrivacyCoversEveryTable`
  khớp lại.
- Migration duy nhất `0035_account_deletion.sql` (gốc `0030`, đánh lại khi gộp sau `0034` của TM-04;
  nội dung giữ nguyên): bảng `retired_purchases` và chỉ mục cho các
  khoá ngoại để xoá tài khoản lớn không quét cả bảng con.

**Thu hồi token Apple — CHƯA làm, có chủ đích**

TM-02 ghi Apple yêu cầu thu hồi token khi xoá tài khoản đăng nhập Apple. Việc đó không chỉ cần
`authorizationCode` mà module SignIn chưa trả về: server phải tự ký `client_secret` (JWT ES256)
bằng khoá riêng `.p8` của Apple Developer (`APPLE_TEAM_ID`, `APPLE_KEY_ID`, khoá bí mật), đổi
`authorizationCode` lấy refresh token ở `appleid.apple.com/auth/token` rồi gọi
`/auth/revoke` — một luồng mới ở auth/billing, không có thông tin xác thực Apple trong repo để
kiểm chứng thật, và phải sửa module native lẫn kiểu dữ liệu gửi lên. Tách thành việc riêng
trước khi nộp App Store; bản này mới chỉ làm phía Google Drive (có refresh token sẵn).

**Đã thử**

- `gofmt`, `go vet`, `go test -p 2 -count=1 -race -v ./...` với Postgres và MinIO thật (không
  test nào bị bỏ qua).
- `mobile`: `npx tsc --noEmit`; `preview`: `npm test`, `npm run typecheck`, `vite build`.
- `itest.ts` với `ITEST_STRICT=1` nối server thật: tải dữ liệu, xác nhận sai/đúng, xoá bằng mã
  dự phòng, link album chết, phiên máy khác và luồng sự kiện bị ngắt, đăng ký lại email cũ.
- `xcodebuild` simulator Debug (`ImageExport.removeAll`, `LocalFiles.swift`).
- Test Go quét lược đồ: `TestNoRowSurvivesAccountDeletion` đối chiếu trước/sau trên MỌI bảng và
  mọi khoá ngoại tới `users`; `TestDeleteRacesWithUploads`, `TestFailedDeletionChangesNothing`,
  `TestDeletionReachesOtherServers`, `TestAccountConformance` (xoá xong không dùng lại được giao
  dịch; dọn file đứt rồi chạy tiếp). Test HTTP: mật khẩu, TOTP, mã dự phòng, Apple/Google đăng
  nhập lại, danh tính kẻ khác bị từ chối, rate limit, Drive chỉ nhận `/revoke`.

**Chưa kiểm chứng**

- Chưa bấm thử luồng xoá trên iPhone/simulator thật với giao diện: chỉ test logic màn hình và
  API; chưa đăng nhập Apple/Google thật (chỉ verifier giả).
- Chưa thử thu hồi Drive với tài khoản Google thật (mới chạy Google giả); chưa xem Google có gỡ
  đúng quyền và file vẫn còn trong Drive.
- Chưa đo thời gian xoá tài khoản thật rất lớn (hàng trăm nghìn ảnh) so với hạn 4 phút; chưa
  thử tắt tiến trình đúng lúc giao dịch đang commit.
- Chưa thử tải dữ liệu rất lớn trên mạng điện thoại thật; chưa thử nút "Tải dữ liệu của tôi"
  trên iOS thật (dùng bảng chia sẻ).
- Chưa có bản build phát hành để App Store duyệt mục 5.1.1(v).

**Việc còn lại**

- Thu hồi token Apple như mục trên (cần chủ dự án cung cấp khoá Apple Developer).
- Thử tay trên iPhone thật: xoá tài khoản mật khẩu, TOTP, Apple; đối chiếu Drive còn file.

**Chủ dự án phải làm**

- Quyết định và cấu hình Apple Developer key cho việc thu hồi token Apple; nếu chưa làm thì
  ghi rõ trong hồ sơ nộp App Store hoặc hoàn tất trước khi nộp.
- Luật sư duyệt lại phần xoá tài khoản trong chính sách quyền riêng tư (đặc biệt câu về bản sao
  lưu tối đa 6 tháng và việc chỉ giữ bản băm mã giao dịch).
- Thử trên máy thật với tài khoản Apple/Google/Drive thật trước khi phát hành.
