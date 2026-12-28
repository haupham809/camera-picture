# Giao diện tiếng Anh

App hỗ trợ hai ngôn ngữ: **tiếng Việt (mặc định)** và **tiếng Anh**. Trang album
cho khách (`/g/{token}`) cũng hai ngôn ngữ nhưng chọn theo trình duyệt của khách.

## Bảng chữ của mobile

Nằm ở `mobile/src/i18n/`:

- `vi.ts` là **nguồn khoá duy nhất**: `export const vi = { ... } as const`.
- `en.ts` khai báo `export const en = { ... } satisfies Record<keyof typeof vi, string>`.
  Thiếu khoá, thừa khoá hoặc sai kiểu đều làm `tsc --noEmit` báo lỗi ngay — không
  có đường lùi về chuỗi Việt lúc chạy.
- Khoá là tên tiếng Anh viết thường, gạch dưới, mô tả ý nghĩa (`try_again`,
  `p0_finalized_p1_photos`); không dùng câu tiếng Việt làm khoá.
- `t(key, params)` thay chỗ trống dạng `{ten}` bằng `params.ten`. Thiếu tham số thì
  giữ nguyên `{ten}` (không in `undefined`); tham số thừa bị bỏ qua; dấu ngoặc nhọn
  của mẫu tên file (`{goc}`, `{ten}`) không bị thay khi không truyền `params`.
  **Không nối chuỗi để ghép câu** — đưa cả câu vào bảng chữ rồi truyền tham số.

Mọi câu chữ hiển thị trong `mobile/src` (màn hình, nút, nhãn, placeholder,
accessibility label, tiêu đề, thông báo lỗi/validation) phải đi qua `t()`.

### Thêm một khoá

1. Thêm câu tiếng Việt vào `mobile/src/i18n/vi.ts` (đặt sau cụm liên quan).
2. Thêm câu tiếng Anh **cùng tên khoá** vào `mobile/src/i18n/en.ts`; giữ đúng bộ
   tham số `{p0}`, `{p1}`… của bản tiếng Việt (có thể đổi thứ tự trong câu).
3. Dùng `t('ten_khoa', { p0: ... })` ở chỗ hiển thị.
4. Chạy `cd mobile && npx tsc --noEmit` và `cd preview && npx tsc --noEmit && npm test`.
   `preview/english-test.ts` kiểm tra hai từ điển cùng tập khoá, cùng placeholder,
   không có bản dịch rỗng, và quét chữ Việt viết cứng.

Hằng số dịch ở cấp module (nhãn thanh trượt, bảng tỉ lệ, danh sách lựa chọn…) phải
tính **lúc đọc** bằng getter hoặc hàm (`get label() { return t(...) }`), đừng gọi
`t()` một lần lúc nạp module — nếu không đổi ngôn ngữ sẽ không đổi nhãn.

### Quét chữ Việt viết cứng

`preview/english-test.ts` dùng TypeScript AST quét mọi chuỗi, template, JSX text và
thuộc tính trong `mobile/src`. Quy tắc:

- Bỏ comment, tên định danh, khoá `t(...)`, import, tên thuộc tính, token mẫu tên
  file.
- Bỏ các file **không phải UI**:
  - `i18n/vi.ts`, `i18n/en.ts` — chính bảng chữ;
  - `demo/fixtures.ts`, `capture/demoCaptureSource.ts` — dữ liệu mẫu/máy ảnh giả;
  - `api/client.ts`, `capture/createNativeCaptureSource.ts`, `export/jpegMeta.ts`,
    `export/render.ts`, `export/render.web.ts`, `color/haldLut.ts`,
    `color/LutImage.tsx`, `color/gradeShader.ts`, `color/toneCurve.ts`,
    `features/share/qr.ts` — chẩn đoán nội bộ cho lập trình viên, không hiển thị
    (lỗi người dùng đi qua `errorText` hoặc `UserError` đã dịch).
- Bỏ khối shader SkSL dài (chú thích trong đó không hiển thị).
- Bắt cả chữ Việt có dấu lẫn vài từ Việt không dấu từng bị sót (`sao`, `Xong`,
  `Cam`, `Lam`, `Trang`, `Cao`, `Tham`).

## Chọn ngôn ngữ trên mobile

Thứ tự ưu tiên: **lựa chọn đã lưu** → **ngôn ngữ máy** (`vi*`/`en*`) → **tiếng Việt**.
Ngôn ngữ máy khác `vi`/`en` (fr, ja…) rơi về tiếng Việt.

- Đọc locale máy ở `mobile/src/platform/deviceLocale.ts`: ưu tiên
  `Intl.DateTimeFormat().resolvedOptions().locale` (Hermes có sẵn Intl), rồi tới
  `NativeModules.SettingsManager` (iOS) và `NativeModules.I18nManager` (Android).
  Không thêm dependency, không sửa Swift.
- Đổi trong **Cài đặt** (`StorageScreen`, mục NGÔN NGỮ): chọn Tiếng Việt/English.
  `setLocale` thông báo cho các thành phần đang nghe; App vẽ lại ngay, không cần
  khởi động lại.
- Lựa chọn lưu vào file `settings/language` trong kho file cục bộ
  (`queueStorage` → Application Support trên iOS, `localStorage` trên bản xem
  trước). Đây là file riêng, **không nằm trong hàng đợi đồng bộ** và **không gửi
  lên server**; xoá app là mất lựa chọn, lần sau theo ngôn ngữ máy.
- Android phase 1 chưa có module file (`platformQueueStorage` là `null`): lựa chọn chỉ
  có hiệu lực trong phiên đang mở, lần mở sau lại theo ngôn ngữ máy.
- Ngày và số định dạng theo `localeTag()` (`vi-VN` hoặc `en-US`).

Lưu ý: câu đã tạo và lưu trong state (ví dụ thông báo lỗi của một thao tác đang
hiện) giữ ngôn ngữ lúc tạo cho tới khi người dùng làm thao tác mới; mọi nhãn và
chữ tĩnh đổi ngay.

## Trang album cho khách (`backend/internal/gallery/web`)

- `page.go` chọn ngôn ngữ từ header `Accept-Language`: ngôn ngữ ưu tiên cao nhất là
  `vi*` thì tiếng Việt; mọi ngôn ngữ khác (kể cả `en*`) dùng tiếng Anh; thiếu
  header thì giữ tiếng Việt để tương thích. Trả `Content-Language` và
  `Vary: Accept-Language`. HTML tĩnh của hai bản được dựng sẵn từ `index.html` và
  `404.html` bằng token `{{khoa}}`, thay từ `pageTexts` trong `page.go`.
- `web/i18n.js` chứa câu chữ động (`vi`/`en`), tự chọn theo `<html lang>` (dự
  phòng `navigator.language`); `picks.js`, `live.js`, `app.js` dùng
  `galleryI18n.t(khoa, thamSo)`.
- Thêm chuỗi trang khách: thêm khoá vào cả `vi` và `en` của `pageTexts` (nếu là
  chữ trong HTML) hoặc `MESSAGES` trong `i18n.js` (nếu là chữ động). Hàm
  `assemble()` ghép `app.css` và toàn bộ `i18n.js + picks.js + live.js +
  insights.js + app.js` thành một khối; CSP hash được tính lại tự động, vẫn không
  có `'unsafe-inline'`, không `innerHTML`, không script/style ngoài.
- Lỗi từ API: server vẫn trả `message` tiếng Việt như trước (tương thích ngược
  với client cũ); trang mới **không hiển thị `message` của server** mà map theo
  `code` (`selection_locked`, `selection_changed`, `selection_over_limit`,
  `wrong_password`, `download_busy`, `storage_offline`, `invalid_input`,
  `forbidden`, 404/409/429/5xx…) sang chuỗi dịch trong `i18n.js`.
- Tên file phiếu in `phieu-qr-*.html` giữ nguyên để không đổi hành vi tải/đặt tên
  hiện có; nội dung phiếu in (tiêu đề, `lang`, hướng dẫn) theo ngôn ngữ app.

## Phần chưa dịch / ngoài phạm vi

- Thông điệp chẩn đoán nội bộ trong các file loại trừ ở trên vẫn là tiếng Việt
  (không hiển thị cho người dùng).
- Dữ liệu mẫu trong `mobile/src/demo/fixtures.ts` và `capture/demoCaptureSource.ts`
  giữ tiếng Việt như dữ liệu mẫu.
- `message` JSON của server (lỗi API, email, trang pháp lý, nhật ký…) chưa dịch;
  mobile và trang album chọn câu theo mã lỗi.
- Chuỗi trong Swift/native module (`mobile/ios/*`) và chữ hệ điều hành/App Store
  nằm ngoài phạm vi `mobile/src`.
- Mẫu tên file xuất ảnh và placeholder `{ten}`, `{ngay}`, `{goc}`, `{so}` là định
  danh dữ liệu, không phải chữ giao diện.

## Chưa kiểm chứng

- Đọc locale máy trên iPhone/simulator thật (Intl của Hermes, `SettingsManager`,
  `I18nManager`) chưa chạy thử trên thiết bị; mới kiểm thử hàm thuần trong Node.
- Lưu lựa chọn vào Application Support qua module `ImageExport` chưa thử trên
  simulator; preview kiểm thử bằng kho giả và `localStorage` khi chạy trình duyệt.
- Mới vẽ kiểm bằng Vite SSR vài màn hình chính (Sessions, Clients, SignIn,
  Storage) ở tiếng Anh; chưa soát hiển thị từng màn hình còn lại trên thiết bị thật.
