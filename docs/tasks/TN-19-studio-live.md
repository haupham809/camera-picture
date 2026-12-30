# TN-19 — Theo dõi buổi chụp trực tiếp cho thành viên studio

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/studio-live` |
| Đợt | 6 — thương mại hoá |
| Migration được cấp | — |
| Vùng file chính | backend/internal/events, gallery/api (SSE sự kiện buổi chụp), mobile state/tether, preview tests |
| Pull request | — |

## Vì sao

Studio có nhiều người (thợ chính, phụ tá, người bán hàng) nhưng hiện chỉ người đang tether mới thấy
ảnh hiện về. Cho thành viên studio mở một buổi chụp và thấy ảnh mới xuất hiện trực tiếp (màn hình
phụ cho phụ tá/trợ lý/bàn tư vấn) là tính năng của gói studio, tận dụng nhóm studio và kênh sự kiện
đã có.

## Phạm vi

- Kênh sự kiện buổi chụp hiện có (`backend/internal/events`, `api/events_http.go`, SSE và các
  route liên quan — tìm hiểu kỹ trước): mở cho **thành viên studio** có quyền đọc buổi chụp đó
  (owner/editor/viewer theo lớp `authz` dùng chung; người ngoài vẫn 404 như id không tồn tại, thiếu
  đăng nhập 401). Sự kiện khi ảnh/metadata buổi chụp thay đổi (ảnh mới, sửa đánh giá/cờ, xoá…)
  phải tới được cả người tether lẫn thành viên studio đang theo dõi, không lộ dữ liệu studio khác.
- Gỡ thành viên/đổi vai trò/huỷ lời mời hoặc xoá studio phải **có hiệu lực với kênh đang mở**: kênh
  đang theo dõi phải dừng/bị đóng khi mất quyền (kiểm lại quyền định kỳ hoặc khi có sự kiện thay đổi
  thành viên — chọn cách gọn, không quét DB mọi sự kiện nếu đắt; có test). Người bị gỡ không tiếp
  tục nhận ảnh/tiêu đề buổi chụp.
- Nội dung sự kiện giữ nguyên nguyên tắc hiện có: chỉ tín hiệu/ids cần thiết, không token/khoá/URL
  ảnh riêng tư; chống slow-consumer/backpressure như hub hiện tại; giới hạn số kết nối/người dùng
  hợp lý; không thêm migration.
- Mobile: khi thành viên studio mở một buổi chụp (hoặc màn hình chụp), tự theo dõi sự kiện trực
  tiếp (dùng kênh SSE/poll hiện có — xem cách app xử lý realtime hiện tại) và tự cập nhật lưới ảnh
  mới khi có tín hiệu, có chỉ báo "Trực tiếp"/trạng thái mất kết nối và tự nối lại; chủ động không
  làm giật ảnh đang xem; tôn trọng quyền: viewer chỉ xem, editor đủ thao tác sửa như hiện có; i18n
  vi/en cho chuỗi mới; state/controller thuần testable không cần React; tsc.
- Tài liệu `docs/studio-live.md` (luồng, quyền, giới hạn: một tiến trình server/presence không
  cross-instance như các tính năng realtime khác; số thành viên/đồng thời); README 1–2 dòng.
- Test: Go hub/SSE/HTTP (owner + thành viên editor/viewer nhận được sự kiện, người ngoài 404/401,
  gỡ thành viên giữa chừng đóng kênh, đổi vai trò, nhiều studio không lẫn, slow-consumer không treo,
  race), preview tests cho state đồng bộ lưới khi nhận tín hiệu (không trùng ảnh, giữ ảnh đang xem,
  reconnect), itest thật với hai tài khoản cùng studio (mở kênh, tạo ảnh/đăng metadata → nhận sự
  kiện; người ngoài không nhận).

## Xong khi

- [x] Thành viên studio (owner/editor/viewer) theo dõi được sự kiện buổi chụp của studio mình;
      người ngoài 404/401 như cũ
- [x] Gỡ thành viên/đổi vai trò có hiệu lực với kênh đang mở; không rò dữ liệu studio khác
- [x] App tự cập nhật lưới ảnh trực tiếp, có reconnect, không giật ảnh đang xem; i18n vi/en
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-30 — Theo dõi buổi chụp trực tiếp cho thành viên studio

- **Phát hiện:** kênh `GET /v1/sessions/{id}/events` đã đi qua `authz.AuthorizeSession(ActionRead)` từ TN-05, nên owner/editor/viewer mở được còn người ngoài 404, thiếu đăng nhập 401. Phần thiếu là hạn mức kết nối đang tính chung theo chủ studio (thành viên mở kết nối đẩy kết nối của chủ ra ngoài) và việc gỡ thành viên chỉ có hiệu lực sau lượt kiểm quyền định kỳ 30 giây.
- **Quyết định:**
  - `events.Hub` thêm `SubscribeStudio(userID, studioOwnerID, sessionID)` và chỉ mục theo chủ studio; hạn mức `MaxPerUser = 8` tính theo NGƯỜI đang mở. `Subscribe` cũ giữ nguyên chữ ký.
  - `Hub.RevokeMember(studioOwnerID, userID)` cắt kênh đang mở của người bị gỡ trên các buổi chụp của studio; `removeStudioMember` gọi sau khi store gỡ thành công và trước khi trả 204. `account_deleted` (xoá tài khoản chủ = xoá studio) cũng đóng kênh thành viên. Lượt kiểm quyền định kỳ 30 giây giữ làm lưới an toàn (đa tiến trình); không quét DB mỗi tín hiệu.
  - Đổi vai trò giữa owner/editor/viewer không đóng kênh vì mọi vai trò đều có quyền đọc; quyền ghi kiểm ở endpoint nên editor/viewer đổi có hiệu lực ngay. Nội dung sự kiện không đổi (chỉ revision/feedback/job/resync, không token/khoá/URL), không thêm migration.
  - Mobile tận dụng `EventFeed` + `SessionSync` sẵn có (đã tự mở SSE khi mở buổi chụp, kéo delta khi có tín hiệu, nối lại giãn cách). Thêm `readOnly` cho `TetherScreen`/`PhotoScreen` và khoá thao tác ghi ở `App` khi vai trò studio là `viewer` (tải `/v1/studio` khi vào danh sách/buổi chụp); thêm chuỗi vi/en `connecting_live_updates`, `view_only` và chỉ báo "Đang kết nối trực tiếp…".
  - Tài liệu `docs/studio-live.md`, README 2 dòng, test preview mới `preview/studio-live-test.ts` (đã nối cuối `scripts.test` của `preview/package.json`).
- **Đã kiểm chứng:** `bash .claude/skills/camera-code-check/scripts/check.sh --full` ĐẠT; `gofmt`/`go vet` sạch; Go test `-p 2 -count=1 -race -timeout 20m` với Postgres `cam_32` + MinIO `9110` (log ở scratch phiên làm, 0 SKIP); `mobile` `tsc --noEmit`; `preview` `npm test` (gồm 24 check mới) + `npm run typecheck` + `vite build` (đã xoá `dist`); itest strict cổng 8472, DB `cam_32`, bucket `cam-32` (416 đạt, 0 hỏng, 0 bỏ qua — lần đầu thiếu `RECEIPT_KEY` nên 1 skip biên nhận, chạy lại với khoá tạm sinh ngẫu nhiên tại chỗ thì 0 skip).
- **Chưa kiểm chứng:** chưa chạy app iOS thật / build Swift (không sửa Swift); chưa dựng nhiều tiến trình server để đo việc đóng kênh tức thì chéo bản sao (bản sao khác dựa vào `NOTIFY` + kiểm quyền định kỳ 30 giây); chưa xem bố cục giao diện chỉ-xem trên trình duyệt/ thiết bị thật (đã kiểm tra bằng tsc, preview test, vite build).
- **Việc còn lại:** duyệt PR và ghi số PR vào bảng trên; nếu cần đóng kênh tức thì giữa nhiều bản sao server thì phát sự kiện gỡ thành viên qua Postgres `NOTIFY` thay vì chỉ gọi hub trong tiến trình.
