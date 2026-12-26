# TN-01 — Khách chốt danh sách ảnh

| | |
|---|---|
| Trạng thái | Chờ duyệt |
| Nhánh | `feature/final-selection` |
| Đợt | 1 |
| Migration được cấp | `0033_final_selection.sql` |
| Vùng file chính | backend/internal/gallery, SharePanel |
| Pull request | — |

## Vì sao

Việc nhiếp ảnh gia chờ nhất: khách chọn đúng số ảnh trong gói rồi bấm chốt, thay vì nhắn từng tên file qua Zalo.

## Phạm vi

- Đặt số ảnh được chọn cho mỗi link (ví dụ 30)
- Trang khách đếm số đã chọn, chốt kèm lời nhắn; sau khi chốt thì khoá
- Nhiếp ảnh gia nhận báo ngay, mở lại được, lọc ảnh đã chốt trong lưới và xuất đúng danh sách đó

## Xong khi

- [x] Hai khách cùng chốt một lúc thì chỉ một bản được ghi
- [x] Vượt số ảnh bị chặn ở server
- [x] Các mục chung trong [README](README.md#xong-nghĩa-là)

## Nhật ký

<!-- Người làm ghi: quyết định, phần chưa kiểm chứng, việc còn lại. Mới nhất ở trên. -->

### Quyết định

- Mỗi link chỉ một bản chốt, lấy từ ảnh yêu thích của **đúng người bấm**. Danh tính là cookie
  theo máy, nên cô dâu và chú rể trên hai điện thoại là hai danh sách riêng; trang nói rõ điều
  này trước khi chốt và cho xem lại từng ảnh.
- Số ảnh là **tối đa**, không phải đúng bằng: chọn thiếu vẫn chốt được nhưng trang nhắc còn mấy
  ảnh. Chọn quá vẫn cho chọn (để so sánh), chỉ chặn lúc chốt, ở server.
- Khách gửi kèm số ảnh vừa thấy lúc xác nhận. Ảnh bị loại giữa chừng làm hai số lệch nhau thì
  server từ chối và trang hỏi lại, thay vì ghi một danh sách khách chưa từng thấy.
- Bản chốt là bản chụp, chép cả tên file và không có khoá ngoại tới ảnh. App đối chiếu lúc xem:
  ảnh đã loại thì không đem gắn cờ (gắn cờ sẽ tự bỏ loại) và không xuất, ảnh đã xoá thì nêu tên.
- Mở lại nhận id của bản đang xem, nên không huỷ nhầm bản khách vừa chốt sau đó. Bản cũ được giữ.
- Người có link thấy tên người chốt, giờ và ảnh đã chốt, nhưng không thấy lời nhắn.
- Bật bằng trường `selection` lúc tạo link. Link cũ và link không bật trả JSON như trước.

### Chưa làm, chưa kiểm chứng

- Không đổi được số ảnh của link đã tạo; muốn đổi thì tạo link mới.
- Báo ngay chỉ tới khi app đang mở đúng buổi chụp. Chưa có thông báo đẩy hay email; mở lại sau
  thì menu "Chia sẻ cho khách" ghi số link đã chốt.
- Trang khách mới xem bằng Chrome ở cỡ điện thoại, chưa thử Safari trên iPhone thật. App mới chạy
  bản web nối server thật, chưa build iOS (không có thay đổi native).
