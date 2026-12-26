# Thẻ ảnh — hợp đồng và luật chuẩn hoá

Người dùng gắn thẻ tự do cho từng ảnh (`cưới`, `chọn`, `gia đình`, `hậu-kỳ`…) và
lọc lưới ảnh của buổi chụp theo một thẻ. Thẻ **không phải màu và không phải nhận
xét culling**: nó đi cùng sao/cờ/loại trong bản ghi chỉnh sửa, nên đi theo đúng
đường đồng bộ, lịch sử và khôi phục đã có.

## Dữ liệu

Thẻ nằm trong `EditRecord.tags` (`[]string`, JSON `tags`, vắng mặt khi rỗng), cùng
chỗ với `rating`, `flagged`, `rejected`:

| Nơi | Trường | Ghi chú |
|---|---|---|
| `PUT /v1/images/{id}/edit` | `PutEditRequest.tags` | Ghi đè NGUYÊN trạng thái; bỏ trống hoặc `[]` là xoá hết thẻ |
| Phản hồi `PUT edit`, `GET /changes` | `EditRecord.tags` | Đã chuẩn hoá |
| `GET /v1/images/{id}/edits` | `EditHistoryEntry.tags` | Ảnh chụp thẻ tại lúc ghi |
| `POST /v1/images/{id}/edits/{entryID}/restore` | — | Ghi lại `tags` của phiên bản cũ qua chính `PutEdit` |
| Cột Postgres | `image_edits.tags`, `image_edit_history.tags` | `text[] NOT NULL DEFAULT '{}'` (migration `0017_photo_tags.sql`) |

### Vì sao nằm trong bản ghi chỉnh sửa

- **Đi cùng đường đồng bộ.** `/changes` đã trộn ảnh và chỉnh sửa theo một con trỏ
  revision chung. Một bảng thẻ riêng sẽ cần con trỏ riêng, thêm một chỗ dễ lệch
  khi phân trang, và client phải ghép hai luồng để biết ảnh có thẻ gì.
- **Tự có lịch sử và khôi phục.** Mỗi lần `PUT edit` chụp cả trạng thái thẻ vào
  `image_edit_history`; khôi phục một phiên bản cũ mang thẻ quay lại mà không cần
  code riêng.
- **Tự xoá theo ảnh/buổi chụp** nhờ `ON DELETE CASCADE`.
- **Idempotent.** Trạng thái so sánh để tránh bản lịch sử trùng đã gồm cả thẻ (so
  theo tập, không phụ thuộc thứ tự). Gửi lại đúng trạng thái kể cả thẻ vẫn chỉ tăng
  revision, không thêm phiên bản.
- **Ghi đè cả bản ghi là luật cũ.** Vì vậy client phải gửi lại `tags` trong MỌI
  lần `PUT edit` — chấm sao, gắn cờ, đổi màu, chọn nhiều ảnh, chép/dán look. App
  làm điều này ở `SessionSync.send` và `toRequest`/`toPatch`; quên là thao tác khác
  âm thầm xoá sạch thẻ. Client cũ chưa biết `tags` sẽ gửi bỏ trống, tức là xoá thẻ
  theo đúng ngữ nghĩa last-write-wins.

## Luật chuẩn hoá

Luật nằm ở **một chỗ cho mỗi phía**: `backend/internal/tags/tags.go` và
`mobile/src/tags/normalize.ts`. Hai bản cùng chạy bộ ca
`backend/internal/tags/testdata/golden.json` (`go test ./internal/tags`,
`cd preview && npx tsx tags-test.ts`), giống bộ số vàng của cắt/xoay.

1. **Chuẩn hoá Unicode về NFC** — "cưới" gõ bằng bộ gõ dựng sẵn hay bộ gõ tổ hợp là
   cùng một thẻ.
2. **Chữ thường hoá** — thẻ không phân biệt hoa thường.
3. **Ký tự cho phép**: chữ cái Unicode (`\p{L}`, gồm đủ dấu tiếng Việt), chữ số
   thập phân (`\p{Nd}`), `-`, `_`. Khoảng trắng Unicode ở giữa (kể cả NBSP) gộp
   thành **một** dấu cách ASCII; khoảng trắng hai đầu bỏ. Ký tự điều khiển (tab,
   xuống dòng, NUL) và mọi ký tự khác bị **từ chối**, không tự sửa.
4. **Độ dài**: 1..32 rune sau chuẩn hoá (đếm theo điểm mã, không theo byte).
5. **Số lượng**: tối đa **16 thẻ khác nhau** mỗi ảnh. Thẻ trùng sau chuẩn hoá được
   gộp trước khi đếm; thẻ rỗng trong danh sách là lỗi.
6. **Thứ tự**: sắp theo điểm mã Unicode (`sort.Strings` / so code point). Cùng một
   tập thẻ luôn ra cùng một mảng bất kể client gửi thứ tự nào, nên so trạng thái là
   phép so mảng.

Đầu vào rỗng hoặc vắng mặt nghĩa là ảnh chưa có thẻ (`nil`/mảng rỗng, JSON bỏ
trường `tags`).

### Kiểm tra ở đâu

- **API** (`putEdit`) chuẩn hoá và trả `400 invalid_input` kèm câu giải thích nếu
  sai. Store chỉ lưu dữ liệu đã chuẩn, nên bản Postgres và bản in-memory hành xử
  giống nhau và luật không bị nhân đôi.
- **App** kiểm cùng luật bằng bản TypeScript để báo lỗi ngay dưới ô nhập (rỗng, ký
  tự lạ, quá dài, trùng, quá 16 thẻ) mà không cần đợi mạng; server vẫn là nơi
  quyết định thật.

## Đồng bộ, xung đột, khôi phục

- **Last-write-wins** như mọi trường khác của `EditRecord`. Đổi thẻ là một `PUT
  edit` bình thường: revision mới, có trong `/changes`, tới mọi máy qua con trỏ
  delta, và là một phiên bản trong lịch sử (giữ 50 bản/ảnh).
- **Khôi phục** một phiên bản cũ cũng đi qua `PUT edit` với `tags` của bản chụp,
  nên có revision mới, tới mọi máy, và bản thân thao tác khôi phục cũng hoàn tác
  được.
- **Không có endpoint lọc/đếm thẻ phía server.** Phiên mở đã kéo mọi `EditRecord`
  của buổi chụp về app; danh sách thẻ và số ảnh mỗi thẻ (`tagCounts`) suy ra từ đó,
  tức thì, không cần con trỏ hay index. Thẻ của ảnh chưa lên máy chủ (còn chờ gửi)
  chưa có vì chưa có bản ghi chỉnh sửa — đúng như sao/cờ.

## Giao diện

- **Màn hình ảnh** (`mobile/src/screens/PhotoScreen.tsx` + `features/tags/TagEditor.tsx`):
  chip thẻ kèm `✕` để xoá, ô nhập thêm thẻ (Enter hoặc nút `+`), câu báo lỗi tiếng
  Việt ngay dưới hàng. Thay đổi đi qua `SessionSync.putEdit`, cập nhật lạc quan và
  hoàn tác nếu lưu hỏng như mọi chỉnh sửa khác.
- **Lưới ảnh** (`TetherScreen` + `FilterBar`): một hàng chip "Thẻ" liệt kê các thẻ
  trong buổi chụp kèm số ảnh; chọn một thẻ thì lưới và nút ảnh trước/kế chỉ còn ảnh
  có thẻ đó. Thẻ kết hợp được với lọc sao/cờ; "Bỏ lọc" xoá cả thẻ đang chọn.
- `ShotView.tags` là `edit?.tags ?? []`, vắng mặt cũng coi như mảng rỗng.

## Giới hạn

- Chưa xuất thẻ vào sidecar XMP/CSV hay hồ sơ giao ảnh; bảng `Iptc4xmpCore:Subject`
  để dành cho sau này.
- Chưa có đổi tên/gộp thẻ hàng loạt; muốn đổi thì xoá và thêm.
- Thẻ là chữ thường, không dấu cách thừa — người dùng thấy đúng dạng đã chuẩn hoá,
  không phải chữ gõ vào.
- Cột `tags` chưa có index: việc lọc làm phía app. Khi nào cần truy vấn `WHERE
  tags @> ...` phía server thì thêm GIN index trong migration mới.
- Client cũ (trước tính năng này) ghi `PUT edit` không kèm `tags` sẽ xoá thẻ của ảnh
  đó theo luật ghi đè cả bản ghi; chấp nhận được trong last-write-wins.
