# TN-21 — Thư viện preset/LUT dùng chung trong studio

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/studio-presets` |
| Đợt | 7 — thương mại hoá |
| Migration được cấp | `0051_studio_presets.sql` |
| Vùng file chính | backend/internal/preset (+ store/pg, authz), api, mobile PresetsScreen, preview tests |
| Pull request | #55 |

## Vì sao

Mỗi thành viên studio hiện có preset riêng; studio muốn một bộ look chuẩn (Basic + LUT) dùng chung
cho cả nhóm để ảnh ra đồng nhất và không phải gửi file LUT qua Zalo. Đây là lý do nâng cấp gói
studio.

## Phạm vi

- Preset/LUT dùng chung theo studio: chủ/editor đăng một preset (Basic hoặc LUT) thành preset
  studio, đổi tên/sửa/xoá/ngừng chia sẻ; mọi thành viên studio (owner/editor/viewer) thấy trong thư
  viện studio, tải LUT, áp vào ảnh của buổi chụp trong studio theo đúng luật chỉnh màu hiện có
  (overrides/presetId + lịch sử + đồng bộ + xuất ảnh server phải hoạt động với preset studio, kể
  cả khi người áp là editor/viewer còn chủ preset là chủ studio). Viewer chỉ đọc (ghi/thử sửa bị
  từ chối theo quy ước authz hiện có), người ngoài studio nhận 404 như preset không tồn tại; hai
  studio không thấy nhau; gỡ thành viên mất quyền ngay.
- Quyền sở hữu/transfer: preset studio thuộc studio (chủ studio); đổi chủ studio (transfer owner)
  thư viện vẫn thuộc studio; xoá tài khoản chủ thì xưá theo (cascade) — chú ý ảnh đã chỉnh/ lịch
  sử trỏ tới preset đã xoá vẫn xử lý như xoá mềm/xoá preset hiện có (không làm hỏng render/hiển thị
  ảnh cũ; giữ hành vi hiện tại của preset bị xoá). Giới hạn số preset studio/ tổng dung lượng hợp lý.
- Migration duy nhất `0051_studio_presets.sql` (additive; có thể thêm cột scope/chủ studio vào bảng
  preset hoặc bảng liên kết — chọn thiết kế sạch, không phá dữ liệu preset cá nhân đang có; index
  cần thiết) + bộ nhớ + conformance memory+pg. Không hardcode giá/giới hạn kinh doanh ngoài giới
  hạn kỹ thuật hợp lý trong code hiện có.
- Privacy/legal: nếu thêm bảng/cột dữ liệu mới liên quan → cập nhật privacy.html + legal_test.go
  (TestPrivacyCoversEveryTable) và store/pg/account_export.go + account_test.go (export/xoá tài
  khoản với studio preset; chuyển giao khi transfer owner nếu cột chủ thay đổi).
- API + mobile: routes list/create/update/delete/publish/unpublish + LUT download cho phạm vi
  studio, qua `authz` (ActionRead/ActionPresetManage); PresetsScreen có khu “Preset studio” (tạo
  & đăng, đổi tên, xoá/ngừng chia sẻ, tải LUT, áp cho ảnh đang mở, dùng cho ảnh chụp tiếp) và
  trạng thái đang dùng; state/controller thuần testable không React; **i18n vi/en** cho mọi chuỗi
  mới; API client; tsc.
- Tài liệu `docs/studio-presets.md`: mô hình dữ liệu, ma trận quyền, vòng đời preset studio, xử lý
  khi xoá preset/chủ, giới hạn; README 1–2 dòng.
- Test: Go conformance memory+pg (CRUD/quyền/xoá mềm/transfer owner/giới hạn), handler authz 4 vai
  trò + người ngoài 404, cross-studio không lẫn, render/export dùng preset studio (LUT/Basic) cho
  ảnh trong studio hoạt động, listing/LUT, legal/account export, preview tests, itest thật (owner
  đăng preset/LUT → editor/viewer thấy, tải LUT, áp vào ảnh → xuất ảnh dùng preset; viewer bị từ
  chối tạo/xoá; người ngoài 404). Không thêm dependency.

## Xong khi

- [x] Thư viện preset/LUT studio đủ CRUD/publish + quyền owner/editor/viewer/người ngoài
- [x] Ảnh trong studio áp được preset studio (kể cả LUT) và xuất/đồng bộ/lịch sử đúng
- [x] Xoá preset/chủ/chuyển chủ/gỡ thành viên xử lý đúng, không lỗi ảnh cũ, không rò studio khác
- [x] Dữ liệu mới trong privacy + export/xoá tài khoản + legal; mobile i18n vi/en
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-30 — Gộp `origin/develop` (TN-20 đối soát chuyển khoản)

- Gộp PR #57 (`0050_photo_payments.sql`) vào nhánh để migration `0051_studio_presets.sql` nối
  liền sau `0050`. Chỉ conflict `preview/package.json`: giữ cả chuỗi test cũ, thêm
  `photo-payments-test.ts` của TN-20 và `studio-presets-test.ts` ở cuối; các file khác (README,
  App, API client, i18n vi/en, itest, legal, export/xoá tài khoản) auto-merge và được kiểm lại
  bằng tsc/test/itest. Không bỏ tính năng hay test nào của hai phía.
- Chạy lại trên cây đã gộp: `check.sh --full` **ĐẠT** (gofmt, go vet, tsc mobile/preview, luật
  Cascable/RAW, HALD, migration mới bắt đầu từ 0051 liên tục sau 0050, 4 commit mới hợp lệ).
  `go test -p 2 -count=1 -race -timeout 20m -v ./...` với Postgres `cam_35` + MinIO thật: 45 gói
  `ok`, 0 FAIL, 0 SKIP, 0 DATA RACE. `mobile` tsc sạch; `preview` `npm test` (gồm
  `photo-payments-test.ts` và 43 check `studio-presets-test.ts`), `npm run typecheck`, `vite
  build` (đã xoá `dist`). Itest strict cổng 8475 với server sạch (DB `cam_35`, bucket `cam-35`,
  `RECEIPT_KEY` và `PAYMENT_WEBHOOK_KEY` tạm sinh tại chỗ): **495 đạt, 0 hỏng, 0 bỏ qua**; đã
  kill server theo pid.
- Không còn việc chờ `0050`: mục migration của `check.sh --full` đã đạt.

### 2026-12-30 — Thư viện preset/LUT dùng chung trong studio

**Quyết định**

- Thêm cột `scope` (`personal` mặc định / `studio`) vào bảng `presets` thay vì bảng
  mới: cùng `body`/`hald_png` nên preset studio đi đúng đường kết xuất, album khách,
  lịch sử, đồng bộ và kiểm `presetId` hiện có. `user_id` vẫn là tài khoản gốc của
  studio (`studio_owner_id`), nên chuyển quyền chủ không phải chuyển dòng và xoá tài
  khoản gốc cascade xoá cả thư viện; `image_edits`/`image_edit_history` có
  `ON DELETE SET NULL` nên ảnh cũ chỉ mất `presetId`, giữ overrides/sao/lịch sử.
- Không đổi `/v1/presets` (preset cá nhân, hành vi TN-05 giữ nguyên). Thêm
  `/v1/studio/presets` (GET/POST, PUT/DELETE theo id, POST `/{id}/publish` và
  `/{id}/unpublish`, GET `/{id}/lut`) qua `authz` `ActionRead`/`ActionPresetManage`:
  owner/editor quản lý, viewer chỉ đọc (403), người ngoài/studio khác 404.
- Vòng đời giữ nguyên id: tạo studio preset (Basic/LUT), `publish` chuyển scope cá
  nhân → studio (idempotent, kiểm giới hạn), `unpublish` trả về cá nhân (idempotent —
  ra khỏi thư viện studio nhưng vẫn nằm trong `/v1/presets` vì danh sách cá nhân của
  studio vốn được thành viên đọc theo TN-05; ghi rõ trong docs), `PUT` đổi tên hoặc
  thay nội dung, `DELETE` xoá mềm như preset cá nhân.
- Giới hạn kỹ thuật: 100 preset studio còn sống và tổng 64 MiB PNG hald mỗi studio
  (`preset.MaxStudioPresets`, `MaxStudioLUTBytes`); đếm + chèn/chuyển scope nguyên tử
  (khoá dòng `users` ở Postgres, mutex ở `MemRepo`), xoá mềm giải phóng chỗ.
- Mobile: `StudioPresetStore` (`mobile/src/state/studioPresets.ts`, không React) +
  `mergePresetViews` + `presetUsage`; `PresetsScreen` thêm khu "Preset studio" (tạo
  từ màu đang xem hoặc đăng LUT, đổi tên, xoá/ngừng chia sẻ, tải LUT, áp cho ảnh đang
  mở, dùng cho ảnh chụp tiếp, nhãn đang dùng), nút "Đăng lên studio" ở preset cá
  nhân; `ApiClient` có các method studio; i18n vi/en đủ khoá. `App.tsx` gộp preset cá
  nhân + studio để vẽ/chọn/tìm preset đang dùng.
- Cập nhật `privacy.html` + `disclosed["presets"]` (không thêm bảng nên
  `TestPrivacyCoversEveryTable` vẫn phủ); `account_export.go` thêm `scope` vào mục
  `presets`; test export/xoá tài khoản/chuyển chủ ở `store/pg/account_test.go`.
- Tài liệu `docs/studio-presets.md`, 1 dòng README; test preview mới
  `preview/studio-presets-test.ts` nối **cuối** `scripts.test` của
  `preview/package.json` (ghi chú cho lead).

**Đã thử**

- `gofmt -l .` sạch, `go vet ./...` sạch; `go test -p 2 -count=1 -race -timeout 20m
  -v ./...` với Postgres `cam_35` và MinIO `127.0.0.1:9110`: 45 gói `ok`, 0 FAIL,
  0 SKIP, 0 DATA RACE (log ở scratch phiên làm).
- Conformance `presettest.RunStudio` chạy cả memory và Postgres (CRUD, tách scope,
  publish/unpublish idempotent, xoá mềm, giới hạn số lượng/dung lượng, đồng thời,
  cách ly chủ, id sai).
- API test mới `studio_preset_http_test.go`: ma trận owner/editor/viewer/người ngoài,
  hai studio, gỡ thành viên mất quyền ngay, publish/unpublish/PUT, 409 khi đầy trần,
  editor áp preset studio cho ảnh (lịch sử/đồng bộ), worker kết xuất ảnh thật dùng
  LUT studio và Basic studio, hành vi ảnh cũ sau khi xoá mềm preset studio.
- `mobile`: `npx tsc --noEmit` sạch; `preview`: `npm test` (gồm 43 check mới của
  `studio-presets-test.ts` và `english-test.ts`), `npm run typecheck`, `npx vite
  build` (đã xoá `preview/dist`).
- Itest thật với server cổng 8475 (Postgres `cam_35`, MinIO `cam-35`, `RECEIPT_KEY`
  tạm sinh tại chỗ, `ITEST_STRICT=1`): **476 đạt, 0 hỏng, 0 bỏ qua**; luồng mới gồm
  chủ đăng preset/LUT → editor/viewer thấy, tải LUT, viewer bị từ chối ghi, người
  ngoài 404, editor áp preset studio cho ảnh → xuất ảnh dùng preset, gỡ editor mất
  quyền ngay, chuyển quyền chủ giữ thư viện. Đã kill server theo pid sau khi xong.
- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: **còn 1 LỖI** ở mục
  migration: nhánh dùng `0051_studio_presets.sql` theo số được cấp, còn `origin/develop`
  hiện dừng ở `0049` nên script đòi bắt đầu từ `0050` (0050 thuộc việc song song chưa
  gộp). Mọi mục khác ĐẠT (gofmt, vet, tsc mobile/preview, luật Cascable/RAW, HALD).
  Khi `develop` có `0050`, gộp lại và chạy lại `check.sh --full` sẽ liên tục `0050`→`0051`.

**CHƯA kiểm chứng**

- Chưa chạy app iOS thật / build Swift (không sửa Swift); giao diện khu "Preset
  studio" mới kiểm bằng `tsc`, preview tests, `english-test` và `vite build`.
- Nút "Tải LUT" trên mobile dùng LUT đã được controller nạp sẵn (đường tải LUT studio
  thật đã test ở Go + itest); chưa có màn hình lưu file `.cube`/PNG ra máy.
- Mobile chỉ hỗ trợ đổi tên preset studio; sửa nội dung màu/LUT qua `PUT` có test Go
  nhưng chưa có nút đổi nội dung trên màn hình.
- Chưa kiểm tra hành vi khi nhiều tiến trình server cùng lúc với bộ nhớ `MemRepo`
  (chỉ dùng test); Postgres dùng khoá dòng `users` nên đúng giữa nhiều bản sao.

**Việc còn lại**

- Chờ `0050` từ nhánh song song lên `develop`, gộp `origin/develop` và chạy lại
  `check.sh --full` để mục migration liên tục `0050`→`0051`.
- Chờ duyệt PR; cân nhắc ghi audit riêng cho đăng/ngừng chia sẻ preset studio.

