# Theo dõi buổi chụp trực tiếp cho thành viên studio

Kênh sự kiện của một buổi chụp (`GET /v1/sessions/{id}/events`, server-sent
events) vốn chỉ dành cho chủ buổi chụp. Từ TN-19 nó mở cho mọi **thành viên
studio** có quyền đọc buổi chụp, để phụ tá, trợ lý hay bàn tư vấn mở cùng một
buổi chụp trên máy khác và thấy ảnh mới hiện ra ngay. Tài liệu này mô tả luồng,
quyền và các giới hạn đã cài; vai trò và ma trận quyền chung ở
[studio-team.md](studio-team.md).

## Luồng

1. App mở màn hình buổi chụp và mở SSE tới `/v1/sessions/{id}/events` bằng
   `Authorization: Bearer <token>` (token không bao giờ nằm trong URL).
2. Server kiểm quyền đọc buổi chụp qua `authz.AuthorizeSession`:
   - chủ studio hoặc thành viên `owner`/`editor`/`viewer`: mở kênh được;
   - người ngoài studio: `404 not_found` như buổi chụp không tồn tại;
   - thiếu đăng nhập: `401 unauthorized`.
3. Kênh chỉ gửi **tín hiệu**, không gửi dữ liệu: `revision` (một số, kèm
   `revision` ban đầu khi mở kênh), `feedback` (`shareId`), `job`, `resync`.
   Không có token, khoá, tiêu đề buổi chụp hay URL ảnh.
4. Mọi thay đổi ảnh/metadata buổi chụp (ảnh mới, sửa đánh giá/cờ/thẻ, đổi tên,
   xác nhận asset, xoá ảnh…) cấp revision mới và phát qua hub (Postgres `NOTIFY`
   trong cùng giao dịch ở bản Postgres, hook `OnRevision` ở bản bộ nhớ). App nhận
   tín hiệu thì kéo delta qua `GET /v1/sessions/{id}/changes` — quyền vẫn kiểm ở
   đúng endpoint đó, nên tín hiệu mất/trùng/gộp không làm sai dữ liệu.
5. App hiển thị chỉ báo: **Trực tiếp** khi luồng mở, **Đang kết nối trực
   tiếp…** khi mới mở, **Đang nối lại cập nhật** khi mất kết nối (tự nối lại có
   giãn cách, tối đa 60 giây, rớt khi đang trực tiếp thì kéo bù ngay một lần),
   **Cập nhật mỗi 20 giây** khi máy chủ trả 404/401/403/501 (bị gỡ khỏi studio,
   buổi chụp bị xoá, máy chủ cũ). Lưới chỉ chèn/cập nhật ảnh theo id nên không
   trùng ảnh và không dựng lại ảnh đang mở.
6. Vào nền app đóng luồng; quay lại kéo bù rồi nối ngay.

## Quyền

- Mở kênh: như `GET /v1/sessions/{id}/changes` — mọi vai trò đọc được
  (`owner`/`editor`/`viewer`), người ngoài 404, thiếu đăng nhập 401.
- Ghi (đẩy ảnh, sửa metadata, xoá…) vẫn qua `authz.ActionWrite`: `viewer` nhận
  `403 forbidden`. App khoá công cụ sửa trên giao diện cho `viewer` (lưới và
  màn hình ảnh ở chế độ chỉ xem); `editor` và chủ giữ đủ thao tác như cũ.
- Mỗi kết nối tính hạn mức và thu hồi theo **người** và **chủ studio của buổi
  chụp**, không theo chủ studio của buổi chụp như trước — thành viên mở kết nối
  không đẩy kết nối của chủ ra ngoài.

### Có hiệu lực với kênh đang mở

Một kênh SSE sống hàng giờ, nên quyền được kiểm lại ở hai lớp:

- **Tức thì trong tiến trình:** `DELETE /v1/studio/members/{userID}` sau khi
  gỡ thành viên gọi `Hub.RevokeMember(studioOwnerID, userID)` và đóng mọi kênh
  của người đó trên các buổi chụp của studio; `POST /v1/me/delete` của chủ
  studio phát `account_deleted` đóng cả kênh của thành viên đang xem studio đó.
  Người bị gỡ mở lại nhận 404, và không nhận thêm tín hiệu nào.
- **Định kỳ (lưới an toàn, mặc định 30 giây):** kênh kiểm lại token và quyền
  đọc (`stillAllowed`); mất quyền, đăng xuất hoặc buổi chụp bị xoá thì kênh
  đóng. Đổi vai trò giữa `owner`/`editor`/`viewer` không làm mất quyền đọc nên
  kênh vẫn mở; quyền ghi có hiệu lực ngay ở endpoint, không phải mở lại kênh.
- Mỗi tín hiệu **không** quét thêm DB; chỉ đổi quyền mới chạy kiểm tra.

## Giới hạn

- Kênh sự kiện dùng **một tiến trình server** như các tính năng realtime khác
  (album trực tiếp, presence khách xem): hub nằm trong RAM, hiệu lực tức thì chỉ
  với tiến trình xử lý request. Nhiều bản sao server vẫn đúng nhờ `NOTIFY` của
  Postgres và lượt kiểm quyền định kỳ, nhưng việc đóng kênh ngay khi gỡ thành
  viên chỉ xảy ra ở bản sao nhận request; bản sao khác đóng trong tối đa 30
  giây.
- Tối đa **8 kết nối đồng thời mỗi người dùng** trên một tiến trình
  (`events.MaxPerUser`). Vượt hạn mức thì kết nối cũ nhất của chính người đó bị
  ngắt kèm `retry: 60000` (điện thoại đổi mạng để lại kết nối chết nên không từ
  chối kết nối mới).
- Tối đa **50 thành viên mỗi studio** (tính cả tài khoản gốc, từ
  `docs/studio-team.md`). Mỗi thành viên một kênh SSE cho mỗi buổi chụp đang
  mở; một người xem nhiều buổi cũng tính chung hạn mức 8 kết nối.
- Client chậm không giữ hàng đợi: lời nhắc được gộp vào một trạng thái cỡ cố
  định (`Pending`: revision lớn nhất, tối đa 32 `shareId`, cờ job/resync); vượt
  trần thì chuyển thành `resync`. Mỗi lần ghi có hạn 10 giây, quá hạn thì
  kết nối bị cắt; nhịp tim 20 giây giữ kênh sống qua proxy.
- Không thêm migration hay bảng mới; sự kiện ở cùng kênh, cùng nội dung như
  trước.

## Kiểm thử

- `backend/internal/events/hub_test.go`: hạn mức theo người, `RevokeMember` chỉ
  đóng đúng studio, xoá tài khoản chủ đóng thành viên, chạy song song.
- `backend/internal/api/events_studio_test.go`: owner/editor/viewer nhận sự kiện
  ảnh mới/sửa metadata/xoá ảnh, người ngoài 404, thiếu token 401, gỡ thành viên
  giữa chừng đóng kênh ngay, đổi vai trò có hiệu lực, hai studio không lẫn,
  xoá tài khoản chủ đóng kênh thành viên.
- `preview/studio-live-test.ts`: ghép `EventFeed` + `SessionSync` để kiểm tra
  lưới tự cập nhật, không trùng ảnh, ảnh đang xem không bị đụng, rớt kênh kéo
  bù và nối lại, 404 thì dừng hẳn.
- `preview/itest.ts` (`studioLiveTests`): hai tài khoản cùng studio thật, mở
  kênh, đẩy ảnh/sửa metadata → cả hai nhận; đổi vai trò; gỡ thành viên → kênh
  đóng; người ngoài 404.
