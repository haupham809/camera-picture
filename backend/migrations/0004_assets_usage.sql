-- Định danh máy ảnh, và hạch toán dung lượng gắn liền với asset.

-- images.camera_id (0001) là uuid trỏ tới bảng cameras, nhưng client gửi một
-- chuỗi TUỲ Ý do SDK capture cấp (số serial, id Bonjour...) và chưa từng có luồng
-- nào đăng ký máy ảnh lên server. Ghi thẳng chuỗi đó vào cột uuid sẽ lỗi ép kiểu
-- và làm hỏng CẢ LÔ ảnh; hiện trạng là trường này bị bỏ qua âm thầm.
--
-- Vì vậy giữ nguyên văn chuỗi của client ở cột riêng. camera_id để dành cho lúc
-- có luồng ghép nối máy ảnh thật; đổi kiểu nó sang text thì mất luôn khoá ngoại.
ALTER TABLE images ADD COLUMN camera_ref text;

-- Đếm số ảnh còn sống của từng buổi chụp cho màn hình danh sách.
CREATE INDEX images_live_by_session ON images (session_id) WHERE deleted_at IS NULL;

-- Kích thước âm từ client cũ sẽ làm GIẢM dung lượng đã dùng khi cộng dồn.
UPDATE image_assets SET byte_size = 0 WHERE byte_size < 0;
ALTER TABLE image_assets ADD CONSTRAINT image_assets_byte_size_check CHECK (byte_size >= 0);

-- Từ đây bất biến là: used_bytes = tổng byte_size các asset managed của người
-- dùng, và hai bên luôn đổi trong CÙNG một giao dịch. Trước đó confirm không cộng
-- gì cả, nên phải dựng lại số đếm — nếu không, lần thay hoặc xoá asset cũ đầu
-- tiên sẽ trừ một khoản chưa từng được cộng.
DELETE FROM storage_usage;
INSERT INTO storage_usage (user_id, used_bytes)
SELECT s.user_id, LEAST(SUM(a.byte_size), 9000000000000000000)::bigint
FROM image_assets a
JOIN images i ON i.id = a.image_id
JOIN sessions s ON s.id = i.session_id
WHERE a.provider = 'managed'
GROUP BY s.user_id;

-- Hàng đợi dọn object trên hạ tầng của ta.
--
-- Mọi khoá đều được ghi vào đây NGAY KHI cấp URL upload, và chỉ được gỡ ra khi
-- confirm thành công. Nhờ vậy file tải lên rồi bỏ dở, file bị thay và file của ảnh
-- đã xoá cùng đi qua một đường dọn duy nhất, không có rác nằm ngoài hạn mức.
--
-- user_id cố ý KHÔNG có khoá ngoại: xoá tài khoản mà cuốn theo dòng này thì object
-- của họ nằm lại vĩnh viễn, không còn gì trỏ tới.
CREATE TABLE storage_gc (
    provider    text NOT NULL,
    storage_key text NOT NULL,
    user_id     uuid NOT NULL,
    not_before  timestamptz NOT NULL,
    attempts    int NOT NULL DEFAULT 0,

    PRIMARY KEY (provider, storage_key)
);

CREATE INDEX ON storage_gc (not_before);
