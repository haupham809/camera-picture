-- Thẻ ảnh tự do (photo tags).
--
-- Thẻ nằm trong bản ghi chỉnh sửa chứ không ở bảng riêng: nó là nhận xét của người
-- dùng giống sao/cờ/loại, nên phải đi cùng đường đồng bộ /changes, có bản trong lịch
-- sử để khôi phục, và bị xoá theo ảnh/buổi chụp nhờ ON DELETE CASCADE. Một bảng
-- riêng sẽ cần con trỏ đồng bộ riêng và không hoàn tác được cùng trạng thái.
--
-- Mặc định là mảng rỗng (ảnh chưa có thẻ). Thẻ đã được chuẩn hoá ở tầng API
-- (backend/internal/tags): chữ thường, khoảng trắng gọn, không trùng, đã sắp xếp.
-- Không đặt index: việc lọc theo thẻ làm ở phía app trên các bản ghi đã đồng bộ.
ALTER TABLE image_edits ADD COLUMN tags text[] NOT NULL DEFAULT '{}';
ALTER TABLE image_edit_history ADD COLUMN tags text[] NOT NULL DEFAULT '{}';
