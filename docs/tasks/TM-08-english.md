# TM-08 — Giao diện tiếng Anh

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/english` |
| Đợt | 3 |
| Migration được cấp | — |
| Vùng file chính | toàn bộ mobile/src, trang album |
| Pull request | #45 |

## Vì sao

Bán ngoài Việt Nam. Làm cuối vì đụng mọi màn hình.

## Phạm vi

- Bảng chữ có kiểu, thiếu khoá là lỗi biên dịch
- Theo ngôn ngữ máy, đổi được trong Cài đặt; trang album theo trình duyệt của khách

## Xong khi

- [x] Không còn chữ Việt viết cứng trong màn hình
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->
- **2026-12-28** — Trạng thái `Chờ duyệt`, PR #45.
  - Quyết định: `mobile/src/i18n/vi.ts` là nguồn khoá, `en.ts` dùng `satisfies Record<keyof typeof vi, string>`
    để `tsc` báo lỗi khi thiếu/thừa khoá; `t(key, params)` thay `{ten}` an toàn, không nối chuỗi. Hằng
    số dịch cấp module đổi sang getter/hàm để đổi ngôn ngữ áp dụng ngay; ngày/số dùng `localeTag()`.
  - Quyết định: thứ tự ngôn ngữ mobile là lựa chọn đã lưu → locale máy (`Intl` của Hermes, fallback
    `SettingsManager`/`I18nManager`) → tiếng Việt; không thêm dependency, không sửa Swift. Lựa chọn ở
    Cài đặt lưu vào file cục bộ `settings/language` qua kho file sẵn có (không vào hàng đợi đồng bộ,
    không gửi server).
  - Quyết định: trang album khách chọn ngôn ngữ phía máy chủ theo `Accept-Language` (ưu tiên `vi*` →
    tiếng Việt, còn lại → tiếng Anh, thiếu header/`*` → tiếng Việt để tương thích); HTML tĩnh dựng từ
    `pageTexts`, chữ động ở `web/i18n.js` nhúng cùng khối `<script>` nên CSP hash tính lại tự động,
    vẫn không `unsafe-inline`/`innerHTML`/file ngoài. Lỗi API map theo mã lỗi; `message` server giữ
    nguyên tiếng Việt để tương thích ngược.
  - Đã thử: `check.sh --full` đạt; `tsc` mobile/preview sạch; `npm test` preview đạt toàn bộ gồm
    `english-test.ts` (55 đạt: từ điển/placeholder, `t()`, detect/đổi/lưu ngôn ngữ, quét chữ Việt viết
    cứng, dựng 4 màn hình chính ở tiếng Anh bằng Vite SSR) và `album-branding-test.ts` (60 đạt);
    `vite build` ok, đã xoá `dist`; `go test -p 2 -count=1 -race -timeout 20m -v ./...` với Postgres +
    MinIO thật: 42 gói `ok`, 0 `--- SKIP`; sau khi merge `origin/develop` chạy lại `internal/gallery` ok
    và full test lại trên cây đã merge; `itest` strict với server cổng 8463 + schema riêng `t23_live`: trước merge 337 đạt, sau
    merge 352 đạt, 0 hỏng, 0 bỏ qua; curl `/g/{token}` và 404 với `Accept-Language` vi/en thấy đúng `lang`,
    tiêu đề, nhãn, `Content-Language`, `Vary`, CSP hash.
  - Merge `origin/develop` (album branding) phải xử lý conflict ở `page.go`, `web/app.js`,
    `web/index.html`, `preview/package.json`; đã dịch thêm chuỗi UI mới của `AlbumBrandingSection`/
    `state/albumBranding` và chữ alt logo/ảnh bìa của trang khách. `preview/package.json` nối
    `album-branding-test.ts` rồi `english-test.ts` ở cuối `scripts.test`.
  - Chưa kiểm chứng: đọc locale máy và lưu lựa chọn vào Application Support trên iPhone/simulator thật
    (không build simulator vì không sửa Swift); soát hiển thị mọi màn hình ở tiếng Anh (mới SSR 4 màn
    hình chính); Android phase 1 chưa có module file nên lựa chọn không lưu qua lần mở app sau (vẫn
    theo ngôn ngữ máy); chưa bấm thử tương tác trang album trong trình duyệt thật (mới curl HTML/CSP
    và test logic JS trong Node).
  - Việc còn lại: chờ review/duyệt PR #45; nếu cần lưu ngôn ngữ trên Android thì thêm module file nhỏ
    dùng chung cho hàng đợi/cài đặt ở đợt sau.
