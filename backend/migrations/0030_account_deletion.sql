-- Xoá tài khoản.
--
-- Mọi bảng của người dùng đi theo ON DELETE CASCADE từ users. File managed nằm lại trong
-- storage_gc (không có khoá ngoại, xem 0004) cho tới khi được dọn.

-- Giao dịch mua của tài khoản đã xoá.
--
-- Xoá hẳn dòng entitlements thì mã giao dịch thành "chưa ai dùng", và một lần mua được
-- chuyền tay qua nhiều tài khoản bằng cách xoá rồi tạo lại. Chỉ giữ hash, KHÔNG giữ
-- user_id hay thời điểm: bảng này trả lời được đúng một câu, "mã này đã dùng chưa".
-- Mã giao dịch đoán được nên hash không giấu nó khỏi người đã biết sẵn mã; điều cần bảo
-- đảm là từ bảng này không lần ra được ai.
CREATE TABLE retired_purchases (
    platform         text  NOT NULL CHECK (platform IN ('apple', 'google')),
    transaction_hash bytea NOT NULL CHECK (octet_length(transaction_hash) = 32),

    PRIMARY KEY (platform, transaction_hash)
);

-- Khoá ngoại không có chỉ mục khiến mỗi dòng cha bị xoá là một lần quét cả bảng con. Với
-- một tài khoản vài chục nghìn ảnh thì giao dịch xoá không bao giờ xong.
CREATE INDEX jobs_session ON jobs (session_id);
CREATE INDEX jobs_image ON jobs (image_id);
CREATE INDEX images_camera ON images (camera_id) WHERE camera_id IS NOT NULL;
CREATE INDEX image_edits_preset ON image_edits (preset_id) WHERE preset_id IS NOT NULL;
CREATE INDEX image_edit_history_preset ON image_edit_history (preset_id) WHERE preset_id IS NOT NULL;
CREATE INDEX storage_gc_user ON storage_gc (user_id);
