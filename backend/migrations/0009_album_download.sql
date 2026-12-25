-- Cho khách tải ảnh từ album.
--
-- Mặc định false: link đã gửi đi được tạo khi khách chỉ xem được, và chỉ nhiếp ảnh gia
-- mới được quyết định phát file cho khách.
ALTER TABLE gallery_shares ADD COLUMN allow_download boolean NOT NULL DEFAULT false;
