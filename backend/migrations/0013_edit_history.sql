-- Lịch sử chỉnh sửa của từng ảnh.
--
-- image_edits chỉ giữ trạng thái mới nhất; đổi máy hay sửa nhầm là mất đường quay lại.
-- Mỗi lần PUT edit ghi trạng thái kết quả vào đây, TRONG CÙNG giao dịch với
-- image_edits, và chỉ giữ N bản mới nhất mỗi ảnh để bảng không phình theo từng lần kéo
-- thanh trượt.
--
-- Khôi phục KHÔNG ghi đè bản ghi cũ: nó là một PUT edit mới (revision mới, hiện trong
-- /changes) nên bản thân thao tác khôi phục cũng hoàn tác được. Xoá ảnh/buổi chụp thì
-- lịch sử đi theo nhờ ON DELETE CASCADE.
CREATE TABLE image_edit_history (
    id                uuid PRIMARY KEY,
    image_id          uuid NOT NULL REFERENCES images(id) ON DELETE CASCADE,
    -- Trùng revision với image_edits.revision lúc ghi: thứ tự lịch sử là thứ tự đồng
    -- bộ, không phụ thuộc đồng hồ của máy nào.
    revision          bigint NOT NULL,
    preset_id         uuid REFERENCES presets(id) ON DELETE SET NULL,
    overrides         jsonb NOT NULL DEFAULT '{}',
    rating            smallint NOT NULL DEFAULT 0 CHECK (rating BETWEEN 0 AND 5),
    flagged           boolean NOT NULL DEFAULT false,
    rejected          boolean NOT NULL DEFAULT false,
    updated_by_device text,
    recorded_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX ON image_edit_history (image_id, revision DESC);
