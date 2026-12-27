# TM-04 — Quên mật khẩu và xác minh email

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/email-recovery` |
| Đợt | 1 |
| Migration được cấp | `0031_email_tokens.sql` |
| Vùng file chính | backend/internal/mail (mới), backend/internal/auth, SignInScreen |
| Pull request | [#28](https://github.com/haupham809/camera-picture/pull/28) |

## Vì sao

Khách trả tiền mà quên mật khẩu hiện không có cách nào vào lại.

## Phạm vi

- Gửi mail qua SMTP bằng thư viện chuẩn; không cấu hình thì trả 501 và app ẩn mục đó
- Mã dùng một lần, chỉ lưu hash, hết hạn; giới hạn lượt gửi
- Trả lời giống hệt nhau dù email có tồn tại hay không
- Đổi mật khẩu thì thu hồi mọi phiên; tài khoản bật TOTP vẫn phải qua bước hai

## Xong khi

- [x] Test bằng máy chủ SMTP giả chạy trong tiến trình
- [x] Không ghi mã vào log
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-27 — bản đầu, chờ duyệt

**Quyết định**

- Dùng mã 8 chữ số gõ vào app thay vì liên kết: liên kết cần tên miền, universal link và
  một trang web, còn mã chạy trên mọi bản dựng và iOS tự điền được từ hộp thư. Chỉ lưu
  bcrypt (cost 12) vì 10^8 khả năng thì băm nhanh đảo ngược được; sống 15 phút, tối đa 5
  lượt thử, xin mã mới thì mã cũ bị đè, dùng xong thì xoá dòng. Mỗi người một dòng cho mỗi
  mục đích (`auth_email_codes`, khoá `user_id + purpose`).
- `/password/forgot` chỉ xếp việc vào hàng đợi trong RAM rồi trả 202 rỗng: tra cứu tài khoản,
  sinh mã và băm mã nằm ngoài request nên nội dung, header và thời gian phản hồi giống nhau
  dù email có tồn tại hay không. Hàng đợi đầy trả 503 `busy` và hoàn lượt giới hạn. Thư không
  bao giờ chứa tên người dùng tự đặt (kẻ đăng ký được bằng email của người khác sẽ viết nội
  dung lừa đảo dưới danh nghĩa hfoto) và mã không nằm ở tiêu đề.
- Giới hạn gửi theo IP (20/giờ), cặp IP–email (3/giờ) và hộp thư (6/giờ). Địa chỉ IP từng
  đăng nhập thành công vào tài khoản được miễn trần hộp thư nhưng có trần riêng 3 lượt, cùng
  lý do với giới hạn đăng nhập: không để kẻ xin mã liên tục khoá chủ tài khoản ở ngoài cửa.
  Thư báo đổi mật khẩu có trần riêng 5/giờ nên không bị mã làm cạn.
- Đặt lại mật khẩu dùng mã và đổi mật khẩu trong cùng giao dịch, thu hồi mọi phiên, phiếu
  TOTP và mã đặt lại, không cấp phiên mới: lần đăng nhập sau của tài khoản bật TOTP vẫn phải
  qua bước hai. Email chưa xác minh thành đã xác minh, trừ tài khoản bật TOTP; nếu trước đó
  chưa xác minh thì gỡ mọi danh tính Apple/Google đang gắn để kẻ đăng ký trước bằng hộp thư
  của người khác không giữ được đường quay lại. Danh tính Apple/Google mới cũng không tự ghép
  vào tài khoản bật TOTP; chủ tài khoản vẫn liên kết được từ Cài đặt. Quy tắc và lý do ghi ở
  mục mới "Đặt lại mật khẩu và xác minh email" của ADR 0002 (nhờ lead duyệt cùng PR).
- Đổi mật khẩu khi đang đăng nhập (`/password/change`) giữ phiên hiện tại, thu hồi mọi phiên
  khác và mã đặt lại đang chờ; đối chiếu hash cũ trong giao dịch để lượt đăng nhập/đổi mật
  khẩu song song không lọt qua sau khi đặt lại. Không cần SMTP, thiếu thư báo vẫn đổi được.
- Thư gửi qua SMTP bằng `net/smtp`, không thêm thư viện. Mặc định STARTTLS bắt buộc, `tls`
  cho cổng 465, `none` chỉ dành cho máy thử (có tài khoản thì chỉ localhost). Thiếu
  `SMTP_HOST` thì các endpoint cần thư trả 501 `not_configured`, `/v1/auth/providers` trả
  `email: false` và app ẩn "Quên mật khẩu?" cùng phần xác minh email. Cấu hình SMTP sai thì
  server từ chối khởi động để người vận hành thấy trước người dùng. Hàng đợi trong RAM, gửi
  nốt tối đa 8 giây khi tắt, không lưu mã dạng thô vào cơ sở dữ liệu.
- Log chỉ có loại thư, số lần thử và mã lỗi SMTP đã lọc (mã số + mã nâng cao), không có địa
  chỉ, tiêu đề hay mã: máy chủ thư hay nhắc lại địa chỉ người nhận trong câu lỗi.
- `/v1/auth/providers` thêm `email`, `/v1/me` thêm `hasPassword`; app cũ bỏ qua trường lạ.
- Chính sách quyền riêng tư thêm bảng `auth_email_codes` và dịch vụ gửi email;
  `disclosed` trong `legal_test.go` khai bảng mới để `TestPrivacyCoversEveryTable` canh tiếp.
- Test HTTP của phần này chạy song song và seed mật khẩu ở bcrypt MinCost: riêng package
  `internal/api` đã gần trần 10 phút khi bật `-race`; mã email, mã so sánh sai và mật khẩu mới
  vẫn băm ở mức production.

**Đã thử**

- Backend: `gofmt -l` sạch, `go vet ./...` sạch; `TEST_DATABASE_URL=... TEST_MINIO_ENDPOINT=...
  go test -p 2 -count=1 -race -v ./...` với Postgres và MinIO thật: 38 dòng `ok`, 0 `--- SKIP`,
  0 FAIL, 0 data race. Gồm `internal/api` (handler thật qua `mail.Client` và `mail.Queue`
  production, máy chủ SMTP giả trong tiến trình), `internal/mail` (STARTTLS, TLS ngay, AUTH
  PLAIN, từ chối hạ cấp, chứng thư lạ, chèn header, retry lỗi tạm, panic, log không chứa bí
  mật), bộ kịch bản chung `recoverytest` chạy trên cả `memrepo` và `pg.AuthRepo` (hết hạn, bị
  thay, 5 lượt, đua song song một mã chỉ một thắng, thu hồi phiên, TOTP vẫn chặn, gỡ danh
  tính, giới hạn hộp thư, hàng đợi đầy), `TestEmailCodeAtRestAndPurge` (bcrypt cost >= 12, chỉ
  dọn mã hết hạn), `TestPrivacyCoversEveryTable`.
- `mobile`: `npx tsc --noEmit` sạch. `preview`: `npm test` (14 bộ, gồm 12 check mới trong
  `app-test.ts`), `npm run typecheck` sạch, `npx vite build` xong rồi xoá `dist`.
- Server thật cổng 8434 với Postgres cam_4, MinIO cam-4, `SMTP_HOST=127.0.0.1 SMTP_PORT=2525
  SMTP_TLS=none`, và `ITEST_STRICT=1 ITEST_SMTP_PORT=2525 API_BASE=http://127.0.0.1:8434 npx
  tsx itest.ts`: 232 đạt, 0 hỏng, 0 bỏ qua. Hộp thư giả trong itest nhận thư thật qua socket;
  log server (336 dòng) không chứa mã hay địa chỉ email, chỉ có dòng request.
- `check.sh --full`: đạt gofmt, vet, tsc, typecheck, Cascable, file cấm, HALD, Conventional
  Commit. Mục migration báo 0031 không liên tục sau 0033 của develop — xem "Chủ dự án phải làm".

**Chưa kiểm chứng**

- Gửi qua nhà cung cấp SMTP thật: chứng thư TLS thật, SPF/DKIM/DMARC, thư vào hộp thư đến hay
  thư rác. Mới thử với máy chủ giả tự ký trong tiến trình.
- iOS thật/simulator: tự điền mã (`oneTimeCode`), màn hình quên mật khẩu → tự đăng nhập lại →
  bước TOTP mới kiểm ở tầng state và test web (`app-test`, `itest`).
- Tài khoản Apple dùng email ẩn (`@privaterelay.appleid.com`): phải đăng ký địa chỉ gửi trước.
- Hàng đợi trong RAM mất thư đang chờ khi tiến trình chết; người dùng bấm gửi lại.

**Chủ dự án phải làm**

- Đặt biến SMTP thật (`SMTP_HOST`, `SMTP_PORT`, `SMTP_TLS`, `SMTP_USERNAME`, `SMTP_PASSWORD`,
  `SMTP_FROM`); cấu hình SPF, DKIM, DMARC cho tên miền gửi. Nếu dùng Apple Sign In với email
  ẩn: đăng ký địa chỉ gửi trong Apple Developer → Certificates, Identifiers & Profiles →
  Sign in with Apple for Email Communication.
- Gửi thử một thư thật tới Gmail/Outlook và tài khoản Apple ẩn email, xác nhận không vào thư
  rác, trước khi phát hành.
- Luật sư duyệt đoạn mới trong chính sách quyền riêng tư (mã email, dịch vụ gửi email).
- Quyết định về số migration: task được cấp `0031_email_tokens.sql` nhưng develop đã có
  0032/0033 nên `check.sh --full` báo số không liên tục từ 0034. Giữ 0031 theo hợp đồng task;
  runner áp dụng theo tên file nên vẫn chạy sau 0032/0033. Lead quyết định có đổi tên trước
  khi merge hay không.
- Duyệt mục mới trong ADR 0002 (quy tắc đặt lại, gỡ danh tính, ngoại lệ TOTP).

**Việc còn lại cho task khác**

- TM-01 (xoá tài khoản): `auth_email_codes` đã có FK `ON DELETE CASCADE`; khi ghép cần test
  xác nhận xoá tài khoản xoá luôn mã đang chờ.
- `docs/release.md` nhắc cập nhật chính sách khi thêm dịch vụ gửi email: đã thêm ở đây; mục
  xoá tài khoản trong chính sách vẫn thuộc TM-01.
