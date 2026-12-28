# TN-05 — Làm việc nhóm trong studio

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/studio-team` |
| Đợt | 2 |
| Migration được cấp | `0045_studio_team.sql` |
| Vùng file chính | store, api (phân quyền), Cài đặt |
| Pull request | #40 |

## Vì sao

Studio trả tiền theo nhóm; đây là lý do lên gói cao hơn.

## Phạm vi

- Mời bằng link, vai trò chủ, chỉnh ảnh, chỉ xem
- Quyền kiểm ở MỘT chỗ dùng chung
- Người ngoài nhóm vẫn nhận 404 như cũ

## Xong khi

- [x] Test từng route với từng vai trò
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

### 2026-12-28

**Quyết định**

- Studio neo vào tài khoản gốc (`studio_owner_id`); mọi bảng dữ liệu hiện có
  không phải thêm cột. Thành viên thao tác trong studio tạo tài nguyên dưới tài
  khoản gốc, nên ảnh/preset/album/việc xuất dùng chung đúng một chủ dữ liệu.
- Quyền kiểm ở một chỗ: `backend/internal/authz` (ma trận `Allowed` + `Authorizer`).
  Handler API dùng `authorizeSession`/`authorizeImage`/`authorizeActive`; gallery,
  export và culling nhận hook `Resolve` để API kiểm quyền rồi trả `ownerID`.
  Thao tác lưu trữ dùng `ownerID` nên file nằm dưới `users/<ownerID>/`.
- Người ngoài studio nhận `404 not_found` như cũ. Thành viên thật nhưng vai trò
  không đủ nhận `403 forbidden` (`protocol.ErrCodeForbidden` đã có sẵn). Lý do: họ
  đã biết tài nguyên tồn tại nên 403 nói đúng lý do; người ngoài không lộ gì.
- Chuyển quyền chủ nguyên tử (người nhận thành `owner`, người chuyển thành
  `editor`). Tài khoản gốc là neo dữ liệu, không xoá được; không hạ/xoá chủ cuối.
- Lời mời chỉ lưu SHA-256 của token; hạn 1..30 ngày (mặc định 7), `maxUses` 1..100
  (mặc định 1), tối đa 20 lời mời còn hiệu lực/studio, tối đa 50 thành viên.
  Hạn tốc độ nhận lời mời trong bộ nhớ: 20/15 phút mỗi địa chỉ, 30/15 phút mỗi token.
- Một tài khoản chỉ tham gia studio của người khác một lần; tài khoản đang có
  thành viên trong studio riêng không nhận lời mời khác.
- Mobile: `StudioController` (`mobile/src/state/studio.ts`) testable không cần
  React; khu vực `StudioSection` trong Cài đặt; `ApiClient` có các method studio;
  link mời mở từ hệ điều hành được điền sẵn vào ô nhận lời mời.
- Đã cập nhật `privacy.html` + `disclosed` cho `studio_members`, `studio_invites`.
  `auth/memrepo` sinh id người dùng dạng UUID v7 như PostgreSQL để các tầng kiểm
  định dạng id chạy đúng trong test.

**Đã thử**

- `gofmt`, `go vet`, `go test -p 2 -count=1 -race -timeout 20m -v ./...` với
  Postgres và MinIO thật: tất cả gói `ok`, không có SKIP/FAIL/DATA RACE.
- Conformance store `Studio*` chạy cả memory và pg (mời, thu hồi, hết hạn, hết lượt,
  nhận đồng thời, vai trò/bất biến, cô lập hai studio).
- API test ma trận vai trò cho sessions, images/edit, presets, gallery shares,
  export (kể cả công thức xuất và ZIP lượt xuất của TN-04), studio management; test
  race nhận lời mời qua HTTP.
- `mobile npx tsc --noEmit`; `preview npm test` (có `studio-test.ts`),
  `npm run typecheck`, `vite build` (đã xoá `dist`).
- Itest thật với server cổng 8456 (Postgres + MinIO): 302 đạt, 0 hỏng, 0 bỏ qua,
  gồm luồng studio mới và công thức xuất của TN-04.
- `check.sh --full`: **ĐẠT** toàn bộ (gofmt/vet/tsc/typecheck/luật Cascable/RAW/HALD,
  commit, migration liên tục `0045_studio_team.sql` sau `0044_export_recipes.sql`).
  Lead đổi số migration sang `0045_studio_team.sql` theo thứ tự merge; đã `git mv`,
  merge lại `origin/develop` (gồm TN-10 mã QR, TN-13 guest insights, TN-04 công thức
  xuất). Route công thức xuất và ZIP lượt xuất đi qua cùng hook `Resolve` của authz;
  giữ cả hai phía khi giải conflict `features.go`, `export.go`, `package.json`.

**CHƯA kiểm chứng**

- Giao diện Studio trên thiết bị iOS thật (đoạn `StudioSection` chỉ được typecheck
  và render demo trong preview).
- Đăng ký URL scheme/universal link riêng cho `/studio/invite/…` trên iOS; app xử lý
  link nếu hệ điều hành chuyển vào (như luồng Drive), còn lại dán link/token.
- Hạn tốc độ nhận lời mời nhiều tiến trình: bộ đếm nằm trong RAM từng tiến trình.
- Chưa kiểm tra tương tác giữa việc xoá tài khoản gốc của studio với thành viên còn
  lại trên UI (Postgres dùng ON DELETE CASCADE, memory đã dọn dòng studio).

**Việc còn lại**

- Cân nhắc ghi nhật ký hoạt động (audit) cho thao tác thành viên/lời mời.
- Gửi lời mời qua email nếu muốn thay vì chép link thủ công.
