# Chụp không mạng, không mất gì (TN-09)

Hàng đợi chỉnh sửa, metadata ảnh và tải preview nằm trên đĩa thay vì chỉ trong
RAM. App bị iOS tắt giữa chừng hay mất sóng giữa chừng thì mở lại sẽ gửi tiếp
đúng thứ tự, không mất bản ghi, không tạo ảnh/bản ghi trùng.

Không đổi API máy chủ, không thêm migration.

## Mô hình dữ liệu trên đĩa

Mỗi tài khoản, mỗi buổi chụp một file JSON trong thư mục app-private:

```
Library/Application Support/HangDoi/        (iOS: ImageExport, không sao lưu iCloud)
  u/<accountId>/edits/<sessionId>.json      hàng đợi chỉnh sửa (SessionSync)
  u/<accountId>/uploads/<sessionId>.json    sổ metadata + preview (UploadQueue)
```

`accountId` và `sessionId` được mã hoá từng đoạn (`A-Za-z0-9_-`, còn lại `%XX`)
nên `/`, `..` không thể trỏ ra ngoài thư mục hàng đợi. Trên trình duyệt xem trước
kho này là `localStorage` (chỉ để thử luồng tắt/mở lại trang).

**Chỉnh sửa** (`edits`):

```json
{ "v": 1, "ops": [
  { "imageId": "...", "seq": 1, "kind": "patch", "patch": { "rating": 4, "flagged": true } },
  { "imageId": "...", "seq": 2, "kind": "restore", "entryId": "..." }
] }
```

- Gồm cả thao tác ĐANG BAY lẫn thao tác đang xếp hàng của từng ảnh, theo `seq`.
- Patch liền nhau của cùng một ảnh vẫn gộp như trong bộ nhớ; khôi phục không gộp.
- Bản ghi **không** chứa `confirmed` (dữ liệu đó lấy lại từ `/changes` sau khi mở app).

**Metadata + preview** (`uploads`):

```json
{ "v": 1, "entries": [{
    "item": { "id": "...", "filename": "DSC_1.NEF", ... },
    "cameraId": "id thiết bị trên máy này",
    "meta": "pending|accepted|failed", "metaError": "...", "imageId": "id server",
    "preview": { "uri": "file:///.../ảnh.jpg", "width": 1620, "height": 1080, "byteSize": 1000 },
    "asset": "waiting|done|skipped|failed", "assetRejections": 0,
    "uploaded": { "tier": "preview", "storageKey": "...", "byteSize": 1000 }
  }], "cameras": [{ "id": "...", "info": {...}, "serverId": "...", "refused": false }] }
```

- Ảnh thật **không** được chép xuống đây: chỉ lưu tham chiếu URI tới file preview
  phía native (vùng app-private), cùng metadata và id máy chủ. Không có token,
  mật khẩu hay dữ liệu phiên trong file hàng đợi.
- `uploaded` là kết quả PUT chưa được `assets/confirm`: cần nó để lần sau chỉ
  confirm lại, không PUT lần nữa (với Google Drive, PUT lần nữa tạo file trùng).
- Bản ghi đã xong bị dọn khỏi file: metadata `accepted` mà `asset` là `done` /
  `skipped`, hoặc đã `accepted` mà không còn preview để tải. Không còn mục nào thì
  xoá cả file.

## Ghi an toàn

- **Nguyên tử:** iOS dùng `Data.write(options: .atomic)` (file tạm cùng thư mục rồi
  đổi tên); `QueueStorage.write` có hợp đồng ghi đè nguyên tử. Tắt app giữa chừng
  chỉ thấy bản cũ hoặc bản mới trọn vẹn. Trên trình duyệt, `localStorage.setItem`
  ghi trọn hoặc ném lỗi.
- **Tệp hỏng / sai lược đồ:** bị bỏ kèm cảnh báo (callback `onStorageWarning`, có
  `console.warn` nếu không truyền), file bị xoá khỏi luồng, hàng đợi tiếp tục rỗng
  thay vì làm app kẹt. Cảnh báo hiện trên màn hình buổi chụp qua
  `storageError` (`SessionSyncState`, `UploadQueueState`, `TetherSnapshot`).
- **Giới hạn kích thước:** mặc định 4 MiB một file (native chặn thêm ở 8 MiB).
  Vượt giới hạn thì không ghi bản mới (`too_large`), file cũ còn nguyên, hàng đợi
  trong bộ nhớ vẫn chạy tiếp — không cắt bớt thao tác đang chờ một cách âm thầm.
- **Đĩa đầy / lỗi ghi:** không ném ra ngoài; hàng đợi tiếp tục chạy trong RAM,
  có cảnh báo `write_failed`, và tự ghi lại khi đĩa hồi (cảnh báo tự tắt).
- **Dọn:** xoá tài khoản gọi `ImageExport.removeAll`, nay xoá luôn thư mục
  `HangDoi`.

## Thứ tự và chống trùng

- **Chỉnh sửa:** mỗi ảnh vẫn một lệnh trên đường (như cũ). Ghi trạng thái xuống
  đĩa TRƯỚC khi gửi; xong hoặc hỏng mới ghi lại trạng thái không còn thao tác đó.
  Tắt app khi request còn treo thì lần mở sau gửi lại đúng chuỗi `patch`/`restore`
  theo `seq`. Khôi phục gửi lại là an toàn về trạng thái vì máy chủ đi qua đúng
  đường `PUT edit`: đúng trạng thái đang có thì chỉ tăng revision, không thêm bản
  lịch sử trùng. (Máy chủ không có khoá idempotency cho riêng restore; xem "việc
  còn lại".)
- **Metadata:** `images/batch` vốn idempotent theo `clientId`; mất trả lời thì lần
  mở sau gửi lại mù, máy chủ trả cùng id. Hàng đợi nạp xong mới gửi, ảnh mới thêm
  trong lúc nạp đứng sau ảnh cũ; lô giữ thứ tự chụp và tối đa 200 ảnh.
- **Preview:** nếu đã nhận metadata thì không gửi lại; nếu đã PUT xong thì lần sau
  chỉ `assets/confirm`; `alreadyUploaded` (server đã có preview) được kiểm cả với
  mục khôi phục từ đĩa nên không tải lại.
- **Giới hạn đã biết:** app bị tắt đúng khoảng giữa lúc máy chủ nhận PUT file
  thành công và lúc trạng thái `uploaded` kịp ghi xuống đĩa vẫn có thể PUT lại một
  lần khi mở app (với Drive là một file trùng, không mất ảnh). Bản quyền file
  preview do iOS dọn khỏi thư mục tạm thì `UploadQueue` đánh lỗi đọc cục bộ (410)
  và bỏ qua đúng ảnh đó, không chặn ảnh khác.

## Đổi tài khoản

- Mọi file nằm dưới `u/<accountId>/`; `UploadQueue` / `SessionSync` chỉ nạp và
  ghi file của `accountId` hiện tại (truyền từ `user.id` ở `App.tsx`).
- `useSessionSync` khoá bộ nhớ đệm theo cả tài khoản; `useTether` tách sổ buổi chụp
  theo tài khoản (`accountId + sessionId`) và dựng lại controller khi đổi tài khoản.
  Đăng xuất làm controller cũ `dispose()` và ngừng gửi; hàng đợi người cũ nằm yên
  trên đĩa.
- Đăng nhập tài khoản B không thấy và không gửi hàng đợi của A; quay lại A thì
  hàng đợi của A được nạp và gửi tiếp. Có test cho cả `SessionSync` và `UploadQueue`.

## Kiểm thử

`preview/offline-durable-test.ts` (chạy trong `npm test` của `preview`) dùng kho
đĩa giả có chèn lỗi để dựng lại: tắt app khi request còn treo, đúng thứ tự
patch/restore, tệp hỏng (cả sai lược đồ), đĩa đầy/ghi hỏng giữa chừng, vượt giới
hạn, hàng đợi 1200 ảnh, metadata gửi lại mù không trùng, preview đã PUT chỉ confirm,
đổi tài khoản hai chiều, dọn file khi xong.

## CHƯA kiểm chứng

- Chưa chạy trên thiết bị iOS thật: mới build simulator và test logic bằng kho giả;
  chưa thử iOS tắt app thật giữa lúc đồng bộ.
- Chưa đo kích thước/hiệu năng ghi đĩa với hàng nghìn ảnh trên máy thật; native
  ghi đồng bộ trên luồng module (file nhỏ, vài trăm KB) nhưng chưa đo.
- Chưa thử bản xem trước trên trình duyệt với `localStorage` thật (chỉ build và
  typecheck); giới hạn quota trình duyệt báo thành `write_failed` như đĩa đầy.

## Việc còn lại

- Khoá idempotency phía máy chủ cho restore nếu muốn chắc chắn không có thêm bản
  lịch sử trùng khi app tắt đúng giữa lúc restore được áp dụng và trả lời.
- Ghi thêm cờ "đang gửi" cho PUT file preview để đóng nốt khoảng tắt app giữa PUT
  thành công và lúc ghi `uploaded` (hiện là một file trùng trên Drive trong ca hiếm).
- Dọn file của tài khoản đã xoá trên thiết bị khi app không ở trạng thái đăng nhập
  tài khoản đó (hiện chỉ dọn toàn bộ khi chính tài khoản đó xoá trong app).
