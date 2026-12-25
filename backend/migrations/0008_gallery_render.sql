-- Album cho khách xem ảnh đã chỉnh màu và đóng dấu.
--
-- Mặc định false và rỗng: link đã gửi đi trước đây được tạo khi app nói rõ "khách xem
-- màu gốc", nên không tự đổi thứ khách đang thấy.
ALTER TABLE gallery_shares ADD COLUMN graded    boolean NOT NULL DEFAULT false;
ALTER TABLE gallery_shares ADD COLUMN watermark text    NOT NULL DEFAULT '';
