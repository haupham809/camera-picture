# Thư viện preset/LUT dùng chung trong studio

Studio có một bộ look chuẩn (preset thanh chỉnh/đường cong và preset LUT `.cube`) để cả
nhóm dùng chung: chủ studio hoặc editor đăng, đổi tên, sửa, xoá hay ngừng chia sẻ; mọi
thành viên studio (owner/editor/viewer) thấy, tải LUT và áp vào ảnh của buổi chụp trong
studio. Viewer chỉ đọc. Người ngoài studio nhận `404` như preset không tồn tại.

## Mô hình dữ liệu

Không thêm bảng mới. Bảng `presets` có thêm cột `scope` (migration
`0051_studio_presets.sql`):

| Cột | Ý nghĩa |
|---|---|
| `scope` | `'personal'` (mặc định, dòng cũ giữ nguyên) hoặc `'studio'` (thư viện dùng chung) |
| `user_id` | Chủ dữ liệu: với studio là **tài khoản gốc** (`studio_owner_id`) |

Chỉ mục `presets_scope (user_id, scope) WHERE deleted_at IS NULL` phục vụ hai thư viện
tách nhau của cùng một studio. `body` (basic/đường cong/LUT mô tả), `hald_png`,
`hald_sha256`, `deleted_at` giữ nguyên định dạng cũ, nên preset studio đi cùng đường
kết xuất, album khách, lịch sử chỉnh sửa và đồng bộ với preset cá nhân.

- `GET /v1/presets` vẫn là **preset cá nhân** của studio đang thao tác (scope `personal`,
  hành vi TN-05 giữ nguyên).
- `GET /v1/studio/presets` là **thư viện studio** (scope `studio`).
- Bộ kết xuất và kiểm `presetId` của ảnh (`Owns`, `LUT`) tra được **cả hai scope** của
  chủ studio, nên ảnh dùng preset studio (kể cả do editor/viewer áp) xuất ảnh, hiện lịch
  sử, đồng bộ và hiển thị bình thường. LUT của ảnh cũ vẫn đọc được qua đường dùng chung.

## Ma trận quyền

Toàn bộ kiểm ở `backend/internal/authz` (`ActionRead`, `ActionPresetManage`) trên studio
đang thao tác:

| Thao tác | owner | editor | viewer | người ngoài studio |
|---|---|---|---|---|
| Xem thư viện studio, tải LUT studio | ✓ | ✓ | ✓ | 404 / thư viện rỗng của chính họ |
| Tạo, đổi tên/sửa, xoá studio preset | ✓ | ✓ | 403 `forbidden` | 404 |
| Đăng preset cá nhân lên studio (`publish`) | ✓ | ✓ | 403 | 404 |
| Ngừng chia sẻ (`unpublish`) | ✓ | ✓ | 403 | 404 |
| Áp preset studio cho ảnh / đặt màu ảnh chụp tiếp | ✓ | ✓ | 403 (chỉ đọc) | 404 |
| Dùng preset studio khi xuất ảnh, xem lịch sử, đồng bộ | ✓ | ✓ | ✓ (đọc) | 404 |

Gỡ thành viên có hiệu lực ngay: mọi request sau đó chạy theo studio khác (thường là studio
riêng), nên id preset của studio cũ trả 404. Hai studio không thấy nhau vì mọi truy vấn
lọc theo `user_id = studio_owner_id` của studio đang thao tác.

## Vòng đời

1. **Tạo** (`POST /v1/studio/presets`): gửi `cube` (LUT) hoặc `basic`/`toneCurve*` (chỉnh
   màu), cùng luật kiểm và chuyển đổi như preset cá nhân. Preset vào thư viện ngay.
2. **Đăng từ cá nhân** (`POST /v1/studio/presets/{id}/publish`): chuyển một preset cá
   nhân đang sống sang scope `studio` (giữ nguyên id, LUT, lịch sử ảnh đang trỏ tới). Đã là
   studio thì trả nguyên (idempotent). Kiểm giới hạn thư viện trong cùng bước.
3. **Sửa** (`PUT /v1/studio/presets/{id}`): gửi `name` để đổi tên (giữ nội dung); gửi thêm
   `cube` hoặc `basic`/`toneCurve*` để thay cả nội dung màu/LUT. Không gửi cả hai loại.
4. **Ngừng chia sẻ** (`POST /v1/studio/presets/{id}/unpublish`): chuyển preset về scope
   `personal` (giữ nguyên id; idempotent nếu đã cá nhân). Preset rời thư viện studio.
5. **Xoá** (`DELETE /v1/studio/presets/{id}`): xoá mềm (`deleted_at`) như preset cá nhân.

Lưu ý: theo TN-05, danh sách preset cá nhân của studio (`/v1/presets`) cũng thuộc tài
khoản gốc nên mọi thành viên đọc được. Vì vậy "ngừng chia sẻ" đưa preset ra khỏi **thư
viện studio** (route/UI quản lý riêng) chứ không ẩn khỏi `/v1/presets`; muốn ẩn hẳn thì xoá.

### Preset bị xoá và ảnh cũ

Giữ nguyên hành vi preset cá nhân hiện có:

- Xoá mềm: `LUTStudio` trả 404, nhưng `Owns` vẫn đúng nên ảnh cũ giữ `presetId` và vẫn
  chấm sao/lưu chỉnh sửa được; lịch sử chỉnh sửa còn nguyên.
- Kết xuất ảnh có preset đã xoá báo lỗi "preset của ảnh này đã bị xoá" (`ErrPresetGone`);
  album cho khách lùi về phần chỉnh còn lại (không vỡ ô ảnh trước mặt khách).
- Preset Basic đã chép giá trị vào `overrides` nên ảnh vẫn giữ phần chỉnh thanh/đường cong
  khi preset bị xoá.

## Chuyển quyền chủ và xoá tài khoản

- Preset studio thuộc **studio** (tài khoản gốc `studio_owner_id`), không thuộc vai trò
  người đang là chủ. `TransferStudioOwnership` chỉ đổi vai trò nên thư viện vẫn nguyên
  chỗ; chủ mới và chủ cũ (thành editor) đều dùng/quản lý được theo quyền mới.
- Xoá tài khoản gốc: `presets.user_id` có `ON DELETE CASCADE`, nên cả preset cá nhân lẫn
  thư viện studio bị xoá theo trong cùng giao dịch. `image_edits.preset_id` và
  `image_edit_history.preset_id` là `ON DELETE SET NULL`, nên ảnh còn lại (nếu có) chỉ mất
  `presetId`, giữ `overrides`/sao/lịch sử — không hỏng render hay hiển thị.
- Bản bộ nhớ `preset.MemRepo.DeleteUser` xoá cả hai scope của người dùng.
- File tải dữ liệu cá nhân (`GET /v1/me/export`, `store/pg/account_export.go`) xuất mục
  `presets` gồm cả preset studio của tài khoản gốc, mỗi dòng có `scope` và `body`.

## Giới hạn

- Tối đa **100** preset studio còn sống mỗi studio (`preset.MaxStudioPresets`).
- Tổng dung lượng PNG hald của các preset studio còn sống tối đa **64 MiB**
  (`preset.MaxStudioLUTBytes`). Preset Basic/đường cong không tốn dung lượng này.
- Đếm và chèn/chuyển scope kiểm **nguyên tử** (khoá dòng `users` trong Postgres, mutex của
  `MemRepo`), nên hai request đồng thời không cùng lọt qua trần. Xoá mềm giải phóng chỗ;
  `publish` và `PUT` thay LUT cũng chịu cùng trần.
- Không gắn với gói/giá: đây là giới hạn kỹ thuật, không phải giới hạn bán.

## API

| Method | Đường dẫn | Authz | Ghi chú |
|---|---|---|---|
| GET | `/v1/studio/presets` | `ActionRead` | `{"presets": [...]}`, mỗi mục có `"scope":"studio"` |
| POST | `/v1/studio/presets` | `ActionPresetManage` | nhận `name` + `cube` hoặc `basic`/`toneCurve*` |
| PUT | `/v1/studio/presets/{presetID}` | `ActionPresetManage` | đổi tên, hoặc đổi tên + thay nội dung |
| DELETE | `/v1/studio/presets/{presetID}` | `ActionPresetManage` | xoá mềm, 204 |
| POST | `/v1/studio/presets/{presetID}/publish` | `ActionPresetManage` | cá nhân → studio, idempotent |
| POST | `/v1/studio/presets/{presetID}/unpublish` | `ActionPresetManage` | studio → cá nhân, idempotent |
| GET | `/v1/studio/presets/{presetID}/lut` | `ActionRead` | PNG hald, ETag/304 như `/v1/presets/{id}/lut` |

Mã lỗi giữ ổn định: `400 invalid_input`, `403 forbidden` (viewer), `404 not_found` (không
có/đã xoá/studio khác/sai scope), `409 conflict` (đầy trần), `501 not_configured` khi server
chưa bật preset. `presetId` của preset studio được chấp nhận khi ghi chỉnh sửa ảnh và màu
cho ảnh chụp tiếp qua cùng `checkPresetID`.

## Mobile

- `mobile/src/state/studioPresets.ts`: `StudioPresetStore` (không import React) đọc thư
  viện studio, tải LUT qua `GET /v1/studio/presets/{id}/lut`, tạo (LUT hoặc từ bộ chỉnh
  màu hiện tại), đổi tên, xoá, `publish`/`unpublish`, `ensureLut`; `mergePresetViews` gộp
  preset cá nhân + studio cho màn hình ảnh/màu ảnh chụp tiếp ("Gốc" luôn đứng đầu);
  `presetUsage` tính trạng thái đang dùng cho ảnh mở / ảnh chụp tiếp.
- `PresetsScreen` có khu **Preset studio**: tạo preset từ màu đang xem hoặc đăng LUT
  `.cube`, đổi tên, xoá, ngừng chia sẻ, tải LUT, áp cho ảnh đang mở, dùng cho ảnh chụp
  tiếp, nhãn "Đang dùng cho ảnh này / ảnh chụp tiếp". Mỗi preset cá nhân có nút "Đăng lên
  studio" (chủ/editor). Viewer chỉ thấy nút đọc (tải LUT, xem).
- `ApiClient` có các method `listStudioPresets`, `createStudioPreset`,
  `createStudioBasicPreset`, `renameStudioPreset`, `deleteStudioPreset`,
  `publishStudioPreset`, `unpublishStudioPreset`, `studioPresetLutDataUri`.
- Chuỗi mới có ở cả `mobile/src/i18n/vi.ts` và `en.ts`.

## Kiểm thử

- `backend/internal/preset/presettest/studio.go`: conformance chạy cả memory và Postgres
  (CRUD, tách scope, publish/unpublish idempotent, giới hạn số lượng/dung lượng, đồng
  thời, cách ly chủ, id sai, xoá mềm).
- `backend/internal/api/studio_preset_http_test.go`: ma trận owner/editor/viewer/người
  ngoài, hai studio, gỡ thành viên, publish/unpublish/PUT, giới hạn 409, áp preset
  studio cho ảnh (lịch sử/đồng bộ), kết xuất ảnh thật dùng LUT studio/Basic studio, hành
  vi sau khi xoá preset studio.
- `backend/internal/store/pg/account_test.go`: export có preset studio, xoá tài khoản gốc
  cascade, ảnh cũ chỉ mất `presetId`, chuyển quyền chủ giữ thư viện.
- `backend/internal/legal`: `privacy.html` nói về thư viện preset chia sẻ trong studio.
- `preview/studio-presets-test.ts`: controller thuần (tải, tạo, đổi tên, xoá, đăng, ngừng
  chia sẻ, LUT, gộp danh sách, trạng thái đang dùng).
- `preview/itest.ts`: luồng thật chủ đăng preset/LUT → editor/viewer thấy, tải LUT, viewer
  bị từ chối ghi, người ngoài 404, editor áp preset studio cho ảnh → xuất ảnh dùng preset,
  gỡ editor mất quyền, chuyển quyền chủ giữ thư viện.

## Giới hạn đã biết

- "Ngừng chia sẻ" chỉ ra khỏi thư viện studio; preset trở lại danh sách cá nhân (mà thành
  viên studio vẫn đọc được theo TN-05).
- Giao diện mobile chỉ hỗ trợ đổi tên preset studio; sửa nội dung màu/LUT qua API `PUT`
  có test Go nhưng chưa có nút đổi nội dung trên màn hình.
- Chưa ghi nhật ký hoạt động (audit) riêng cho publish/unpublish.
- Chưa chạy app iOS thật; mới kiểm bằng `tsc --noEmit`, preview tests, SSR/english-test và
  itest client thật.
