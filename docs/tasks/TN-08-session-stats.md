# TN-08 — Thống kê buổi chụp

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/session-stats` |
| Đợt | 2 |
| Migration được cấp | — |
| Vùng file chính | api, SessionTools |
| Pull request | #42 |

## Vì sao

Biết ống kính, ISO nào dùng nhiều và tỉ lệ giữ ảnh để chọn thiết bị cho lần sau.

## Phạm vi

- Số ảnh theo giờ, ống kính, tiêu cự, ISO, tốc độ, tỉ lệ giữ
- Ảnh thiếu EXIF được đếm riêng, không đoán

## Xong khi

- [x] Đúng với buổi 5.000 ảnh, trong một truy vấn
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-28

**Quyết định**

- API `GET /v1/sessions/{id}/stats` trả `protocol.SessionStats`; kiểm quyền qua
  `authorizeSession(..., authz.ActionRead)` nên chủ/editor/viewer đọc được, người
  ngoài studio nhận `404 not_found` như id không tồn tại, thiếu token `401`. Không
  thêm migration: đọc `images.exif` (jsonb) và `image_edits.rating/flagged/rejected`
  sẵn có cùng chỉ mục `images(session_id, captured_at)`.
- Định nghĩa ghi rõ ở [docs/session-stats.md](../../session-stats.md): **giữ** =
  ảnh chưa xoá và không bị `rejected`; sao và cờ `flagged` không làm ảnh bị loại.
  Trả `total`, `kept`, `rejected`, `flagged`, `keepRate`, `byRating` (luôn 6 bucket
  `"0"`..`"5"`), `byHour` (luôn 24 bucket giờ **UTC** của `captured_at`), và
  `byLens/byFocal/byISO/byShutter` (chỉ giá trị hợp lệ; count giảm dần rồi value
  tăng dần theo byte). Ngày giờ theo UTC để không đoán múi giờ và không phụ thuộc
  timezone của phiên Postgres.
- Thiếu EXIF đếm riêng ở `missing` (`noExif`, `lens`, `focal`, `iso`, `shutter`) và
  không đoán: `lens/focal/shutter` phải là chuỗi khác rỗng nguyên văn; `iso` phải
  là số JSON nguyên dương (chuỗi `"400"`, `400.5`, `0` đều vào `missing.iso`);
  `exif={}` vào `noExif` và ảnh đó cũng thiếu cả bốn thông số. Các dòng missing
  đếm độc lập. Với mỗi chiều: tổng bucket + missing tương ứng = `total`.
- Postgres (`store/pg/stats.go`) làm trọn phép tổng hợp bằng **một** truy vấn SQL:
  CTE `norm` đọc `images LEFT JOIN image_edits` một lần, mọi `GROUP BY`/đếm nằm
  trong Postgres; Go chỉ nhận một dòng tổng hợp và giải mã các bucket nhỏ, không
  kéo từng ảnh về. Bản memory (`store/memory/stats.go`) cài đúng luật để chạy
  chung bộ conformance `storetest/testSessionStats`.
- Mobile: mục **Thống kê buổi chụp** trong menu công cụ của `TetherScreen`, route
  `stats` (quay lại lưới ảnh), `SessionStatsWatcher` + hàm biểu đồ thuần
  (`state/sessionStats.ts`, `features/stats/model.ts`) test trong preview;
  `SessionStatsPanel` vẽ thanh ngang bằng `View` (không thêm thư viện), tỉ lệ giữ,
  và khung riêng "Ảnh thiếu EXIF / thông số" đủ 5 dòng. `ApiClient.sessionStats`
  chuẩn hoá mảng `null` của Go thành `[]`. Preview thêm hash `#stats`.
- Thêm `tsx session-stats-test.ts` vào **cuối** `scripts.test` của
  `preview/package.json` (file dùng chung — nhờ lead để ý khi merge song song).
- Không sửa Swift/capture: tầng capture hiện chỉ gửi `iso/aperture/shutter/focal`,
  chưa gửi `lens`, nên ảnh chụp thật sẽ vào `missing.lens` cho tới khi bổ sung.

**Đã thử**

- `go test -p 2 -count=1 -race -timeout 20m -v ./...` với Postgres và MinIO thật:
  41 gói `ok` (17 gói không có test), **0 `--- SKIP`**, 0 FAIL, 0 DATA RACE. Gồm
  conformance `SessionStats` (memory + pg), `TestSessionStats5000ImagesOneQuery`
  (seed 5.000 ảnh + 1.000 chỉnh sửa trong một giao dịch, bộ đếm pgx đòi đúng **1**
  truy vấn; `-race` ~41 ms, không `-race` ~27 ms; trần test 5 giây cho CI), handler
  tests ma trận vai trò/404/401, buổi rỗng (`[]` không `null`), thiếu/sai kiểu EXIF,
  và 5.000 ảnh qua HTTP.
- `mobile npx tsc --noEmit`; `preview npm test` (có `session-stats-test.ts`, 46
  mục đạt, toàn bộ chuỗi đều đạt), `npm run typecheck`, `vite build` rồi xoá
  `preview/dist`.
- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: ĐẠT (gofmt, vet,
  tsc, typecheck, luật Cascable/RAW/HALD/commit/migration).
- `preview/itest.ts` với server thật cổng 8461 (Postgres + MinIO, `ITEST_STRICT=1`):
  trước merge **311 đạt, 0 hỏng, 0 bỏ qua**, gồm 9 mục thống kê (buổi rỗng, mảng
  `[]`, giữ/loại/cờ, missing EXIF, ISO chuỗi không đoán, bucket, giờ UTC, người ngoài
  404); đã kill server theo pid sau khi chạy.
- Gộp `origin/develop` (TN-06 sổ khách hàng) vào nhánh: chỉ xung đột
  `preview/package.json`, giữ cả `clients-test.ts` và đặt `session-stats-test.ts`
  cuối `scripts.test`; các file dùng chung khác auto-merge không mất phía nào. Trên
  cây đã merge: `mobile npx tsc --noEmit`, `preview npm test` (gồm `clients-test.ts`
  49 mục và `session-stats-test.ts` 46 mục), `npm run typecheck`, `vite build` đều
  đạt; `itest.ts` `ITEST_STRICT=1` với server thật: **337 đạt, 0 hỏng, 0 bỏ qua**;
  `go test -p 2 -count=1 -race -timeout 20m -v ./...`: **42 gói `ok`** (17 gói không
  có test), **0 `--- SKIP`**, 0 FAIL, 0 DATA RACE (test 5.000 ảnh: 37 ms, 1 truy
  vấn); `check.sh --full`: ĐẠT.
- Gộp tiếp `origin/develop` (PR #41 TN-09 hàng đợi bền, `bfa1943`): chỉ xung đột
  `preview/package.json`, giữ đủ chuỗi test cũ cùng `clients-test.ts`,
  `offline-durable-test.ts` và đặt `session-stats-test.ts` ở cuối; `App.tsx`,
  `README.md` auto-merge giữ đủ phía. Trên cây đã merge: `mobile npx tsc --noEmit`;
  `preview npm test` (gồm `clients-test.ts` 49 mục, `offline-durable-test.ts` 66 mục,
  `session-stats-test.ts` 46 mục), `npm run typecheck`, `vite build` rồi xoá dist;
  `itest.ts` `ITEST_STRICT=1` cổng 8461 (DB `cam_21`, bucket `cam-21`): **337 đạt,
  0 hỏng, 0 bỏ qua**; `go test -p 2 -count=1 -race -timeout 20m -v ./...`: **42 gói
  `ok`** (17 gói không có test), **0 `--- SKIP`**, 0 FAIL, 0 DATA RACE (test 5.000
  ảnh: 36 ms, 1 truy vấn); `check.sh --full`: ĐẠT.

**CHƯA kiểm chứng**

- Giao diện thống kê trên thiết bị iOS thật: mới typecheck và xem mẫu trong preview
  (`#stats`), chưa thử trên màn hình nhỏ thật hay với buổi chục nghìn ảnh trên máy.
- Tầng capture chưa gửi `lens` nên thống kê theo ống kính thực từ app hiện chỉ có
  `missing.lens`; không suy đoán ống kính từ tên file/thân máy.
- Múi giờ: `byHour` đang là giờ UTC cố định, chưa có lựa chọn theo giờ máy ảnh/điện
  thoại.
- Chưa thử buổi thật >5.000 ảnh trên máy chủ chậm; test Postgres chỉ tới 5.000 ảnh.

**Việc còn lại**

- Bổ sung `lens` vào metadata capture (Swift) khi máy báo được, kèm test tương ứng.
- Cân nhắc tham số múi giờ cho `byHour` nếu người dùng cần xem theo giờ địa phương.
