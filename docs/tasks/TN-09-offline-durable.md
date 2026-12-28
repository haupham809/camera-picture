# TN-09 — Chụp không mạng, không mất gì

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/offline-durable` |
| Đợt | 2 |
| Migration được cấp | — |
| Vùng file chính | mobile/src/state/sessionSync, uploadQueue, native lưu file |
| Pull request | #41 |

## Vì sao

Tiệc cưới hay mất sóng. Hàng đợi hiện nằm trong RAM: app bị iOS tắt là mất chỉnh sửa chưa gửi.

## Phạm vi

- Ghi hàng đợi chỉnh sửa, metadata và tải lên xuống đĩa
- Mở lại app thì gửi tiếp đúng thứ tự; đổi tài khoản không gửi nhầm

## Xong khi

- [x] Tắt app giữa chừng rồi mở lại: không mất và không trùng
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### 2026-12-28 — gộp `origin/develop` (TN-06 sổ khách hàng)

- Conflict duy nhất ở `preview/package.json`: giữ đủ chuỗi `scripts.test` cũ,
  thêm `clients-test.ts` của develop và `offline-durable-test.ts` của nhánh này
  (`... studio-test.ts && clients-test.ts && offline-durable-test.ts`).
- `App.tsx`, `state/store.ts`, `StorageScreen.tsx`, README, docs tự gộp: hook
  `useClientBook`/`useClientDetail` và `useSessionSync(…, accountId, storage)`/
  `useTether(… storage, accountId)` cùng tồn tại; không mất tính năng nào.
- Chạy lại trên cây đã gộp: `check.sh --full` ĐẠT; `mobile npx tsc --noEmit`
  sạch; `preview npm test` xanh hết (gồm `clients-test.ts` và
  `offline-durable-test.ts` 66 mục), `npm run typecheck` sạch, `vite build`
  thành công (đã xoá `dist`); `backend go build ./...` sạch. Không chạy bộ test
  Go vì không sửa backend/API/migration (chỉ nhận thay đổi sổ khách hàng từ
  develop qua merge, không có conflict backend).
- `mobile/ios/ImageExport/*` không đổi so với commit đã build simulator trước
  đó, nên kết quả `xcodebuild` **BUILD SUCCEEDED** vẫn áp dụng.

### 2026-12-28

**Quyết định**

- Thêm `mobile/src/state/durableStore.ts`: interface `QueueStorage` (read/write/
  remove/list) + `DurableRecords` đọc/ghi JSON có kiểm tra, giới hạn 4 MiB/file,
  bỏ bản ghi hỏng kèm cảnh báo; tầng này không phụ thuộc React/iOS nên test được
  dưới Node. Bản iOS ghi trong `ImageExport` (`Application Support/HangDoi`, không
  sao lưu iCloud, `Data.write(.atomic)`), bản xem trước dùng `localStorage`.
- File tách theo tài khoản + buổi chụp: `u/<accountId>/edits/<sessionId>.json` và
  `u/<accountId>/uploads/<sessionId>.json`; tên đoạn được mã hoá, Swift kiểm lại
  đường dẫn. Không lưu token/phiên, không chép byte ảnh — chỉ URI preview native,
  metadata và id máy chủ.
- `SessionSync` lưu thao tác `patch`/`restore` theo `seq` (gồm cả lệnh đang bay,
  gộp patch liền nhau như cũ), ghi đĩa trước khi gửi, xong/hỏng mới xoá; hết thao
  tác thì xoá file. `UploadQueue` lưu mục còn việc + camera, cả `uploaded` (đã PUT
  chưa confirm) để lần sau chỉ confirm, không PUT lại; dọn mục đã xong; chỉ lưu
  tham chiếu preview; `alreadyUploaded` kiểm cả mục khôi phục.
- Đổi tài khoản: `useSessionSync` khoá theo `accountId`, `useTether` tách sổ theo
  `accountId+sessionId`, controller dựng lại khi đổi tài khoản; `UploadQueue`/
  `SessionSync` chỉ đọc-ghi file của `accountId` hiện tại (`user.id` từ App).
- Báo lỗi đĩa qua `storageError` trong state và `TetherSnapshot` (hiện Notice trên
  màn hình buổi chụp); file hỏng/đĩa đầy không chặn việc gửi, đĩa hồi thì tự ghi
  lại và tắt cảnh báo. `ImageExport.removeAll` xoá luôn thư mục hàng đợi.
- Không đổi API máy chủ, không migration, không thêm dependency.

**Đã thử**

- `preview/offline-durable-test.ts` (nối vào `npm test`, 66 mục): tắt app lúc
  request còn treo → mở lại gửi đúng thứ tự patch/restore, không trùng; metadata
  gửi lại mù theo clientId không tạo ảnh trùng; PUT preview xong chưa confirm chỉ
  confirm lại; tệp hỏng/sai lược đồ bị bỏ kèm cảnh báo; đĩa đầy/ghi hỏng giữa
  chừng; vượt giới hạn không ghi đè bản cũ; hàng đợi 1200 ảnh trong giới hạn và
  gửi lại đúng thứ tự; đổi tài khoản hai chiều cho cả chỉnh sửa và upload; dọn
  file khi xong.
- `cd mobile && npx tsc --noEmit`: sạch.
- `cd preview && npm test` (toàn bộ, gồm test mới): 0 hỏng; `npm run typecheck`
  sạch; `npx vite build` thành công (đã xoá `preview/dist`).
- `xcodebuild` simulator iPhone 17e (iOS 27.3, Debug, `ONLY_ACTIVE_ARCH=YES`) sau
  `pod install` (đã khôi phục `Podfile.lock` chỉ-checksum): **BUILD SUCCEEDED**;
  không sửa `project.pbxproj`.
- `bash .claude/skills/camera-code-check/scripts/check.sh --full`: ĐẠT.
- `cd backend && go build ./...`: sạch. **Không chạy bộ test Go** vì không sửa
  backend/API/migration (không cần itest).

**CHƯA kiểm chứng**

- Chưa chạy trên thiết bị iOS thật, chưa ép iOS tắt app thật giữa lúc đồng bộ;
  chỉ build simulator và mô phỏng tắt/mở app bằng kho đĩa giả dưới Node.
- Chưa thử `localStorage` thật trong trình duyệt xem trước (chỉ typecheck/build).
- Chưa đo hiệu năng ghi đĩa trên máy thật với hàng nghìn ảnh (native ghi đồng bộ
  trên luồng module, file vài trăm KB).
- Khoảng hiếm: app tắt đúng giữa lúc restore đã tới máy chủ và lúc ghi hàng đợi
  có thể gửi lại restore (trạng thái cuối vẫn đúng; máy chủ không có khoá
  idempotency riêng cho restore) và giữa lúc PUT file xong và lúc ghi `uploaded`
  có thể PUT lại một lần (với Drive là file trùng, không mất ảnh).

**Việc còn lại**

- Khoá idempotency phía máy chủ cho restore nếu muốn tuyệt đối không thêm bản lịch
  sử trùng trong ca tắt app hiếm ở trên.
- Ghi cờ "đang PUT" để đóng nốt khoảng tắt app giữa PUT thành công và lúc ghi
  `uploaded`.
- Dọn file hàng đợi của tài khoản đã xoá trên thiết bị khi app không đăng nhập
  tài khoản đó (hiện dọn toàn bộ khi chính tài khoản đó xoá trong app).
