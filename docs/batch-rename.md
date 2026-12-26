# Đổi tên hàng loạt ảnh theo mẫu

Đổi tên metadata của ảnh trong một buổi chụp theo mẫu, nguyên tử, và để tên mới
tới mọi thiết bị qua đường đồng bộ `/changes` sẵn có. File thật trên thẻ nhớ hay
trong nơi lưu trữ **không bị đổi tên hay di chuyển** — chỉ tên hiển thị trong hồ
sơ ảnh trên máy chủ thay đổi.

Endpoint:

```
POST /v1/sessions/{sessionID}/rename-images
Authorization: Bearer <token>
Content-Type: application/json

{
  "pattern": "{ten}-{ngay}-{so}",
  "start": 1,
  "imageIds": ["..."]   // tuỳ chọn
}
```

Phản hồi `200 OK`:

```json
{
  "renamed": [
    {
      "id": "...",
      "oldFilename": "DSC_0001.NEF",
      "newFilename": "dam-cuoi-20260824-0001.NEF"
    }
  ],
  "count": 1
}
```

`renamed` chỉ chứa ảnh **thực sự** đổi tên (`oldFilename != newFilename`). Ảnh
ra đúng tên đang có không xuất hiện và không tốn revision; `renamed` luôn là mảng
(`[]` khi không có gì đổi), `count = len(renamed)`.

## Placeholder

| Placeholder | Kết quả | Ghi chú |
|---|---|---|
| `{ten}` | Slug của tên buổi chụp | Bỏ dấu tiếng Việt (`đ/Đ` → `d`), hạ chữ thường, chỉ giữ `[a-z0-9]`; mọi ký tự khác (khoảng trắng, dấu câu, chữ không phải Latin) thành một `-`; gạch liên tiếp gộp một, gạch đầu/cuối bị cắt. Ví dụ `Đám cưới Minh & Lan` → `dam-cuoi-minh-lan`, `Kỷ yếu 12A` → `ky-yeu-12a`. Tên không có ký tự ASCII nào cho slug rỗng. |
| `{ngay}` | `YYYYMMDD` | Lấy từ `CapturedAt` theo **UTC**, không theo múi giờ máy chụp hay điện thoại. |
| `{so}` | Số thứ tự, ít nhất 4 chữ số | Bắt đầu từ `start` (mặc định `1`, phải là số nguyên trong `1..1 000 000 000`). Ví dụ `start=98` → `0098`, `0099`, `0100`; vượt 4 chữ số thì tự nới rộng (`9999` → `10000`), không bao giờ cắt. |
| `{goc}` | Tên gốc của file **hiện tại** | Bỏ phần mở rộng. Sau một lần đổi tên, `{goc}` là tên của lần đổi trước, không phải tên máy ảnh ban đầu. |

Quy tắc khác:

- **Luôn giữ phần mở rộng gốc** của file. Mẫu chỉ quyết định phần tên; phần mở
  rộng (dấu chấm cuối cùng, không tính dấu chấm ở đầu hay cuối tên) được nối lại
  nguyên văn, kể cả chữ hoa/thường. Mẫu `{goc}.jpg` với file `A.CR3` cho
  `A.jpg.CR3`. File không có đuôi thì không thêm đuôi.
- `{{` là chữ `{`, `}}` là chữ `}`. Ví dụ `{{ten}}-{so}` → `{ten}-0001.NEF`.
- `{` mở một placeholder và bắt buộc phải là một trong bốn tên trên; placeholder
  lạ, rỗng `{}`, thiếu `}`, hay một `}` lẻ đều là lỗi.
- Mẫu phân biệt hoa/thường: `{TEN}` là placeholder không hợp lệ.
- Độ dài tên cuối (tính theo **ký tự Unicode**, không phải byte) tối đa **200**.

## Thứ tự xác định

Thứ tự luôn là:

1. `CapturedAt` tăng dần (so theo thời điểm thực, không theo chuỗi)
2. `Filename` hiện tại tăng dần
3. `ID` ảnh tăng dần

Thứ tự này dùng chung cho mọi bản triển khai (Postgres, in-memory) và cho bản xem
trước phía app (`mobile/src/state/renamePattern.ts`). Nhờ vậy `{so}` ổn định và
không phụ thuộc thứ tự client gửi lên.

- `imageIds` vắng mặt hoặc rỗng: đổi tên **mọi ảnh chưa xoá mềm** của buổi chụp.
- `imageIds` có mặt: chỉ đổi đúng các ảnh đó, nhưng **vẫn sắp theo thứ tự trên**
  (thứ tự trong mảng `imageIds` không ảnh hưởng kết quả; id trùng được coi là một).
- Mọi id trong `imageIds` phải thuộc buổi chụp và chưa bị xoá mềm; nếu không →
  `400 invalid_input` (cùng một lỗi cho "không tồn tại", "của buổi khác" và "đã
  xoá" để không dò được id của người khác). Sai `sessionID`/không sở hữu → `404 not_found`.

## Kiểm tra và mã lỗi

Mọi kiểm tra chạy xong **trước** khi ghi. Một yêu cầu hỏng không để lại ảnh nào
đã đổi tên.

| Trường hợp | HTTP | Mã lỗi |
|---|---|---|
| Placeholder lạ, ngoặc sai, mẫu rỗng/chỉ khoảng trắng | 400 | `invalid_input` |
| Kết quả rỗng hoặc chỉ khoảng trắng (ví dụ `{ten}` khi slug rỗng) | 400 | `invalid_input` |
| Ký tự `/`, `\`, NUL hoặc ký tự điều khiển trong mẫu/tên | 400 | `invalid_input` |
| Tên cuối dài quá 200 ký tự | 400 | `invalid_input` |
| `start` không phải số nguyên trong `1..1 000 000 000` | 400 | `invalid_input` |
| Hai ảnh trong cùng lô cho ra cùng một tên | 400 | `invalid_input` |
| `imageIds` chứa id không thuộc buổi chụp / đã xoá | 400 | `invalid_input` |
| Tên mới trùng tên một ảnh chưa xoá **khác** không nằm trong lô | 409 | `conflict` |
| Buổi chụp không tồn tại hoặc không thuộc người gọi | 404 | `not_found` |

Ghi chú:

- Tên cũ của chính các ảnh trong lô được coi là đã giải phóng trong cùng thao tác
  nguyên tử, nên không tự gây xung đột. Ví dụ đổi tên cả buổi theo `{so}` mà ảnh
  khác đang có tên `0001.NEF` nhưng cũng nằm trong lô thì hợp lệ.
- Ảnh đã xoá mềm không chiếm tên.
- Trùng tên xét theo chuỗi chính xác (phân biệt hoa/thường).

## Đồng bộ và revision

- Mỗi ảnh thực sự đổi tên nhận **một revision riêng**, liên tiếp, tăng dần theo
  đúng thứ tự xác định ở trên (cùng bộ đếm với ảnh và chỉnh sửa của buổi chụp).
  Vì vậy `GET /v1/sessions/{id}/changes?since=N` giao tên mới cho từng ảnh mà
  không vi phạm hợp đồng "mỗi bản ghi một revision" — phân trang không bỏ sót.
- Ảnh có tên mới trùng tên cũ **không** nhận revision mới. Chạy lại cùng một mẫu
  cho kết quả y hệt trước nên lần hai là no-op: không đổi tên, không đẩy revision,
  không đánh thức thiết bị khác.
- Revision của buổi chụp được cấp trong cùng giao dịch/bước khoá với việc ghi tên
  ảnh. Bản Postgres phát lời nhắc sự kiện revision qua đúng đường `allocRevisions`
  hiện có; bản in-memory gọi `OnRevision` qua `nextRevision`.
- `updated_at` của mỗi ảnh đổi tên được đặt lại.
- Chạy `{goc}` trên tên hiện tại, hay chạy lại `{ngay}-{so}` với cùng `start`, cho
  ra đúng tên đang có → no-op ổn định. `{so}` sau nhiều lần đổi tên cũng ổn định
  vì nó không phụ thuộc tên cũ. Mẫu có phần chữ cộng thêm (ví dụ `{goc}-x`) thì
  mỗi lần chạy lại sẽ nối thêm `-x`; đó là hành vi có chủ đích vì `{goc}` là tên
  hiện tại.

## Ví dụ

Buổi chụp tên `Đám cưới Minh & Lan`, ảnh chụp ngày `2026-08-24` (UTC):

| Ảnh gốc | Mẫu | `start` | Tên mới |
|---|---|---|---|
| `DSC_0001.NEF` | `{ten}-{ngay}-{so}` | 1 | `dam-cuoi-minh-lan-20260824-0001.NEF` |
| `DSC_0002.NEF` | `{ten}_{goc}` | — | `dam-cuoi-minh-lan_DSC_0002.NEF` |
| `IMG_1234.CR3` | `{goc}-{so}` | 98 | `IMG_1234-0098.CR3` |
| `DSC_0003.JPG` | `{{ten}} {so}` | 9999 | `{ten} 9999.JPG` |
| `DSC_0004` (không đuôi) | `{ten}-{so}` | 1 | `dam-cuoi-minh-lan-0001` |

## Phía ứng dụng

- `mobile/src/state/renamePattern.ts` là bản nhân bản CỐ Ý của quy tắc Go để xem
  trước và bắt lỗi sớm trong `RenameScreen`; server vẫn là nơi quyết định tên
  thật. Sửa quy tắc phải sửa cả `backend/internal/rename/rename.go` lẫn file này,
  và chạy `cd preview && npx tsx rename-test.ts`.
- Bản xem trước không kiểm tra xung đột với ảnh khác trong buổi chụp (server làm
  lúc áp dụng); nó sắp ảnh theo `CapturedAt` ở độ phân giải mili giây của
  JavaScript, nên hai ảnh lệch nhau dưới 1ms có thể xem trước khác thứ tự server.
- `SessionSync.renameImages` cập nhật tạm tên mới vào danh sách ảnh ngay khi
  server trả về, rồi kéo `/changes` để nhận bản ghi đầy đủ kèm revision mới. Thiết
  bị khác nhận tên mới qua đúng đường đồng bộ bình thường.

## Giới hạn

- Không đổi tên file thật trên thẻ nhớ, trong MinIO/Drive hay trong gói XMP.
- Không có lịch sử đổi tên/hoàn tác riêng: muốn quay lại phải đổi tên lần nữa,
  nhưng `{goc}` sau khi đổi tên là tên **hiện tại**, không phải tên ban đầu.
- Chỉ đổi tên được ảnh đã có trên máy chủ (đã đồng bộ metadata); ảnh chỉ nằm trên
  thẻ nhớ chưa biết tên mới.
- Không hỗ trợ thư mục: `/`, `\` và ký tự điều khiển bị từ chối.
