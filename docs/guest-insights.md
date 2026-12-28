# Thấu hiểu khách xem ảnh

Nhiếp ảnh gia biết khách **chú ý** ảnh nào: ảnh nào mở nhiều, ảnh nào xem lâu,
ảnh nào xem lại, ảnh nào bị bỏ qua, và lúc này đang có bao nhiêu khách xem ảnh
nào. Tất cả là số liệu **tổng hợp theo link + ảnh**; không có hồ sơ từng người xem.

## Cách đo

Trang khách `/g/{token}` (tệp nhúng `backend/internal/gallery/web/insights.js`
và phần nối trong `app.js`) đo khi khách mở ảnh ở chế độ xem lớn:

- **Lượt mở**: mỗi lần mở một ảnh trong khung xem lớn và rời ảnh đó (chuyển ảnh,
  đóng khung, ẩn/đóng trang) sinh một sự kiện `{imageId, reopen, dwellMs}`.
- **Thời gian dừng (`dwellMs`)**: chỉ cộng khi tab **đang hiện**. Tab ẩn thì đồng hồ
  dừng; hiện lại thì chạy tiếp, khoảng ẩn không bao giờ được đếm. Mỗi lượt bị cắt
  ở trần **120 giây** (`MAX_VIEW_MS`).
- **Xem lại (`reopen`)**: ảnh đã mở ít nhất một lần trước đó trong cùng tab (bộ nhớ
  RAM của trang, mất khi tải lại).
- **Đang xem** (presence): trang gửi nhịp mỗi 10 giây và khi đổi ảnh, mang một mã
  ẩn danh ngẫu nhiên của tab và ảnh đang mở (rỗng nếu chỉ xem lưới). Không gửi khi
  tab ẩn.

Gửi đi kiểu fire-and-forget, không bao giờ làm hỏng trang:

- Gộp theo lô tối đa **20 sự kiện** và **4096 byte** mỗi request (`POST /g/{token}/insights`).
- Trang gửi khi đủ lô, định kỳ mỗi 10 giây, khi đóng khung xem, khi ẩn trang
  (`navigator.sendBeacon` nếu có, không thì `fetch` với `keepalive`).
- Nhịp đang xem đi riêng: `POST /g/{token}/presence` với `{"viewer","imageId"}`.

## Dữ liệu lưu

Migration `0043_guest_insights.sql` thêm một bảng additive:

```sql
CREATE TABLE gallery_insights (
    share_id   uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    image_id   uuid NOT NULL REFERENCES images(id) ON DELETE CASCADE,
    opens      bigint NOT NULL DEFAULT 0,
    reopen     bigint NOT NULL DEFAULT 0,
    dwell_ms   bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (share_id, image_id)
);
```

Mỗi dòng là tổng của một ảnh trong một link. **Không** có cột nào cho cookie người
xem, mã tab, thời điểm từng lượt hay địa chỉ mạng. Cộng dồn nguyên tử trong một
giao dịch (khoá dòng link), chạy y hệt trên bản bộ nhớ và Postgres (test chung
`repo_test`/`insights_test`).

Trạng thái "đang xem" **không ghi DB**: nằm trong RAM của tiến trình
(`presenceBoard`), mỗi link giữ tối đa 2000 mã khách; quá **45 giây** không có nhịp
thì tự hết hạn. Khởi động lại máy chủ là mất, đúng với tính chất nhất thời.

## Điều kiện và giới hạn

Cả hai route công khai đi qua đúng đường của `/photos`:

- Token sai, hết hạn, đã thu hồi → **404 `not_found`** giống hệt nhau.
- Link có mật khẩu chưa mở khoá → **401 `password_required`**.
- Sự kiện của ảnh không thuộc buổi chụp/link hoặc không còn lọt bộ lọc (bị loại,
  xoá, dưới `minRating`, thiếu cờ, chưa có thumb/preview, provider không xem được)
  bị **bỏ qua**, không tạo dòng. Nhịp đang xem cho ảnh như vậy trả 404.
- Chống thổi phồng: mỗi sự kiện bị cắt ở **120 giây**; cộng dồn mỗi ảnh bị chặn ở
  1.000.000 lượt mở, 1.000.000 lượt xem lại, 30 ngày thời gian dừng; tối đa **20 sự
  kiện/request**; hạn tốc độ **300 request / 15 phút / link** (vượt trả **429
  `rate_limited`** kèm `Retry-After`). Hạn tốc độ chỉ theo link, không lưu IP cho
  tính năng này.

## API cho chủ album

`GET /v1/shares/{shareID}/insights` (cần đăng nhập; link của người khác → 404):

```json
{
  "shareId": "…",
  "totals": {"opens": 12, "reopen": 3, "dwellMs": 45200},
  "photos": [
    {"imageId": "…", "filename": "DSC_0001.NEF", "opens": 4, "reopen": 1, "dwellMs": 20100}
  ],
  "hiddenImages": 1,
  "watching": {"count": 2, "images": [{"imageId": "…", "count": 2}]}
}
```

- `photos` gồm **mọi ảnh link hiện đang cho khách thấy**, kể cả ảnh chưa ai mở
  (`opens = 0` — chính là ảnh bị bỏ qua). Thứ tự theo ảnh chụp.
- `totals` chỉ cộng các ảnh còn hiện đó.
- Ảnh đã có số liệu nhưng sau đó bị loại/xoá/không còn lọt bộ lọc không hiện trong
  `photos` mà chỉ còn đếm ở `hiddenImages`; xoá buổi chụp thì xoá luôn số liệu.
- `watching` là ảnh chụp nhanh trong RAM tại thời điểm gọi; app ở màn hình chia sẻ
  hỏi lại mỗi 10 giây khi bảng thống kê đang mở, không có lưu DB.

App (React Native) thêm `getShareInsights` vào `mobile/src/features/api.ts`, bộ
xếp hạng/định dạng thuần + controller tự làm mới `GuestInsights` ở
`mobile/src/features/share/insights.ts`, và bảng **"Thống kê xem ảnh"** trong thẻ
link của `SharePanel` (`mobile/src/screens/SessionTools.tsx`): "Đang có N khách
xem", ảnh xem lâu nhất, ảnh bị bỏ qua (lượt mở/thời gian), nút **Làm mới**.

## Quyền riêng tư

- Chỉ lưu tổng hợp theo `(link, ảnh)`; không lưu IP, cookie người xem hay lịch sử
  từng người xem cho tính năng này.
- Sự kiện gắn với **link** ẩn danh như cookie/lượt yêu thích hiện có; mã khách của
  presence là mã ngẫu nhiên của tab, chỉ sống trong RAM tối đa 45 giây.
- Đã cập nhật `backend/internal/legal/web/privacy.html` (mục Người xem album được
  chia sẻ và Thời hạn/xoá) và `backend/internal/legal/legal_test.go`
  (`TestPrivacyCoversEveryTable`).
