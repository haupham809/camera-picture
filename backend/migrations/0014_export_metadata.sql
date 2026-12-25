-- Hồ sơ giao ảnh của nhiếp ảnh gia, nhúng vào mọi bản xuất JPEG (EXIF/XMP/IPTC).
--
-- Một dòng mỗi người dùng, lưu nguyên object JSON đã chuẩn hoá vì cùng một hồ sơ
-- được đọc ra để ghi vào cả ba khối metadata. Không có dòng nghĩa là chưa đặt gì
-- và bản xuất giữ nguyên như trước.
CREATE TABLE delivery_profiles (
    user_id    uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    profile    jsonb NOT NULL CHECK (jsonb_typeof(profile) = 'object'),
    updated_at timestamptz NOT NULL DEFAULT now()
);
