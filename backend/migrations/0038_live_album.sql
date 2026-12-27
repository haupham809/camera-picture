-- Album trực tiếp: trang khách tự nhận ảnh mới mà không tải lại.
--
-- Mặc định tắt để link đã tạo giữ nguyên hành vi cũ. Chỉ là cờ trên link:
-- bộ lọc, mật khẩu, hạn và thu hồi vẫn y như trước, và ảnh mới chỉ hiện khi đã
-- lọt qua đúng các bộ lọc đó.
ALTER TABLE gallery_shares ADD COLUMN live boolean NOT NULL DEFAULT false;
