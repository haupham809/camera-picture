# Thống kê buổi chụp

Biết buổi chụp dùng ống kính, tiêu cự, ISO, tốc độ nào nhiều và tỉ lệ giữ ảnh để
chọn thiết bị cho lần sau. Thống kê đọc đúng metadata ảnh đã đồng bộ lên máy chủ,
**không thêm migration** và **không đoán** giá trị thiếu.

```
GET /v1/sessions/{id}/stats
```

Quyền: thao tác đọc studio qua `internal/authz` — chủ, editor, viewer đều `200`;
người ngoài studio nhận `404 not_found` giống hệt id không tồn tại; thiếu token
`401 unauthorized`. Route trả `404` nếu buổi chụp đã bị xoá giữa lúc kiểm quyền và
lúc đọc.

## Ví dụ phản hồi

```json
{
  "sessionId": "0192f0c4-7a1e-7c3e-9c00-1a2b3c4d5e6f",
  "total": 4,
  "kept": 3,
  "rejected": 1,
  "flagged": 1,
  "keepRate": 0.75,
  "byHour": [
    { "value": "00", "count": 0 },
    { "value": "09", "count": 3 },
    { "value": "10", "count": 1 },
    { "value": "11", "count": 0 }
  ],
  "byRating": [
    { "value": "0", "count": 2 },
    { "value": "1", "count": 0 },
    { "value": "2", "count": 0 },
    { "value": "3", "count": 0 },
    { "value": "4", "count": 1 },
    { "value": "5", "count": 1 }
  ],
  "byLens": [
    { "value": "NIKKOR Z 85mm f/1.8 S", "count": 2 },
    { "value": "NIKKOR Z 50mm f/1.8 S", "count": 1 }
  ],
  "byFocal": [
    { "value": "85mm", "count": 2 },
    { "value": "50mm", "count": 1 }
  ],
  "byISO": [{ "value": "400", "count": 2 }],
  "byShutter": [
    { "value": "1/250", "count": 2 },
    { "value": "1/500", "count": 1 }
  ],
  "missing": { "noExif": 1, "lens": 1, "focal": 1, "iso": 2, "shutter": 1 }
}
```

(`byHour` luôn đủ 24 bucket `"00"`..`"23"`; ví dụ lược bớt các giờ bằng 0.)

## Định nghĩa từng chỉ số

Ảnh được tính là **ảnh chưa xoá** của buổi chụp (`images.deleted_at IS NULL`).
Ảnh xoá mềm không còn trong bất kỳ chỉ số nào.

| Chỉ số | Định nghĩa |
|---|---|
| `total` | Số ảnh chưa xoá của buổi. |
| `rejected` | Số ảnh có `image_edits.rejected = true`. Ảnh chưa từng chỉnh tính là không loại. |
| `kept` | `total - rejected`. **Giữ = ảnh chưa xoá và không bị đánh dấu loại.** Số sao và cờ `flagged` **không** làm ảnh bị loại. |
| `flagged` | Số ảnh có `image_edits.flagged = true`, độc lập với `rejected`. |
| `keepRate` | `kept / total` trong `0..1`; bằng `0` khi `total = 0`. |
| `byRating` | Luôn đủ 6 bucket `"0"`..`"5"` theo thứ tự tăng dần; ảnh không có bản ghi chỉnh sửa tính là `"0"`. |
| `byHour` | Luôn đủ 24 bucket `"00"`..`"23"` theo giờ **UTC** của `captured_at` (giờ máy ảnh). Không suy đoán múi giờ nên kết quả không phụ thuộc timezone của phiên Postgres hay thiết bị; giao diện ghi rõ nhãn UTC. |
| `byLens` | Đếm theo `exif.lens` hợp lệ. |
| `byFocal` | Đếm theo `exif.focal` hợp lệ. |
| `byISO` | Đếm theo `exif.iso` hợp lệ. |
| `byShutter` | Đếm theo `exif.shutter` hợp lệ. |
| `missing.noExif` | Số ảnh có đối tượng `exif` rỗng (`{}` — không có khoá nào). |
| `missing.lens/focal/iso/shutter` | Số ảnh thiếu hoặc có giá trị **không hợp lệ** ở từng thông số tương ứng. |

Bất biến theo từng chiều: `tổng count của bucket + missing[tương ứng] = total`.
Riêng `missing.*` đếm **độc lập**: một ảnh có thể vừa thiếu ống kính vừa thiếu ISO
nên không cộng chúng lại để suy ra số ảnh. Ảnh không có EXIF cũng thiếu cả bốn
thông số và được tính ở cả `noExif` lẫn bốn dòng `missing.*`.

`byLens/byFocal/byISO/byShutter` chỉ chứa giá trị có thật, sắp theo `count` giảm
dần rồi `value` tăng dần theo thứ tự byte (`COLLATE "C"` trong Postgres) để hai bản
store cho cùng thứ tự. Mảng rỗng trả `[]`, không bao giờ `null`.

### Luật đọc EXIF (thiếu thì đếm riêng, không đoán)

Nguồn duy nhất là cột `images.exif` (jsonb) mà client gửi qua
`POST /v1/sessions/{id}/images/batch`. Tầng capture hiện dùng các khoá `iso`,
`aperture`, `shutter`, `focal`; thống kê đọc thêm `lens`.

- `lens`, `focal`, `shutter`: phải là **chuỗi JSON khác rỗng**, giữ nguyên văn —
  không cắt khoảng trắng, không chuẩn hoá hoa thường hay đơn vị. Giá trị không phải
  chuỗi, `null` hoặc chuỗi rỗng ⇒ vào `missing.*`, không thử đổi kiểu.
  `"85mm"` và `"85 mm"` là hai nhóm khác nhau.
- `iso`: phải là **số JSON nguyên dương** trong phạm vi `1..2147483647`. Chuỗi
  `"400"`, số lẻ `400.5`, `0`, số âm hoặc thiếu ⇒ vào `missing.iso`. Số `400.0`
  được chuẩn hoá về `"400"` ở cả hai bản store.
- `noExif`: `exif` là `{}` hoặc không có khoá nào. `exif` chỉ có `aperture` không
  phải `noExif` nhưng vẫn thiếu `lens/focal/iso/shutter`.

## Một truy vấn SQL, đúng với buổi 5.000 ảnh

Bản Postgres (`internal/store/pg/stats.go`) làm toàn bộ phép gom nhóm trong **một**
truy vấn SQL: CTE `norm` đọc `images` `LEFT JOIN image_edits` một lần, rồi các
nhóm `byHour/byRating/byLens/byFocal/byISO/byShutter` và `summary` đều `GROUP BY`
ngay trong Postgres; Go chỉ nhận một dòng đã tổng hợp và giải mã các bucket nhỏ,
không kéo từng ảnh về. Không cần migration mới: dùng sẵn `images.exif`,
`image_edits.rating/flagged/rejected` và các chỉ mục sẵn có trên
`images(session_id, captured_at)` cùng khoá chính `image_edits(image_id)`.

Test `TestSessionStats5000ImagesOneQuery` (`store/pg/stats_test.go`):
- seed 5.000 ảnh + 1.000 chỉnh sửa trong một giao dịch, kiểm từng bucket/khối
  `missing`/tỉ lệ giữ bằng số tính độc lập;
- gắn bộ đếm truy vấn (pgx `QueryTracer`) và đòi **đúng 1** truy vấn;
- trần thời gian **5 giây** cho một lượt gọi (cố ý rộng để CI chậm không đỏ vặt;
  máy dev ~30 ms).

Bản in-memory (`internal/store/memory/stats.go`) cũng cài đúng luật trên để bộ test
tuân thủ `storetest/testSessionStats` chạy ở cả hai bản, gồm buổi rỗng, ảnh xoá
mềm, EXIF sai kiểu/rỗng và isolation giữa các buổi chụp.

## Giao diện mobile

`SessionTools` có mục **Thống kê buổi chụp** trong menu công cụ của màn hình
tether. `SessionStatsPanel` vẽ biểu đồ thanh ngang bằng `View` (không thêm thư viện
biểu đồ): tỉ lệ giữ, phân bố sao, giờ chụp (UTC), ống kính, tiêu cự, ISO, tốc độ,
và khung riêng **Ảnh thiếu EXIF / thông số** luôn hiện đủ năm dòng đếm. Controller
`SessionStatsWatcher` (`state/sessionStats.ts`) thuần TypeScript, bỏ kết quả về muộn
sau khi rời bảng, kiểm thử trong `preview/session-stats-test.ts`.

## Giới hạn đã biết

- **Tầng capture iOS hiện chưa gửi `lens`** (chỉ có `iso/aperture/shutter/focal`),
  nên ảnh chụp thật sẽ có mặt ở `missing.lens` cho tới khi capture bổ sung khoá
  này. Không suy ống kính từ tên file hay thân máy.
- Giờ chụp đang nhóm theo UTC, không theo múi giờ của máy ảnh hay điện thoại.
- Chỉ thống kê metadata đã đồng bộ lên máy chủ; ảnh còn nằm trên thẻ chưa đẩy lên
  không có mặt.
- Không tách ảnh RAW và JPEG; mọi ảnh chưa xoá đều được tính như nhau.

## Kiểm thử

- Store: `storetest/testSessionStats` (memory + pg conformance), `pg/stats_test.go`
  (5.000 ảnh, 1 truy vấn, trần thời gian).
- API: `api/stats_http_test.go` — vai trò owner/editor/viewer/người ngoài/401,
  dữ liệu rỗng (`[]` không `null`), thiếu/sai kiểu EXIF, 5.000 ảnh.
- Mobile/preview: `preview/session-stats-test.ts` (hàm biểu đồ, `ApiClient`,
  controller, điều hướng); `preview/itest.ts` với server thật.
