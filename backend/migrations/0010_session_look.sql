-- Màu cho ảnh chụp tiếp của một buổi chụp.
--
-- sessions.look là màu ĐANG đặt; images.look là màu lúc ảnh tới server và không đổi
-- nữa. Giữ hai bản vì đổi hoặc tắt màu giữa buổi không được đổi màu những ảnh đã chụp:
-- khách có thể đang xem chúng trong album. Để ở images chứ không ở image_edits vì
-- PUT edit ghi đè cả bản ghi, chấm sao từ một client không biết màu này sẽ xoá mất nó.
--
-- NULL là không đặt màu. Ảnh có từ trước giữ NULL, tức là không đổi gì.
ALTER TABLE sessions ADD COLUMN look jsonb;
ALTER TABLE images   ADD COLUMN look jsonb;
