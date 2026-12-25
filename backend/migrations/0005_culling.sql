-- Trợ lý chọn ảnh (internal/culling): dùng ai_results làm cả nơi lưu kết quả lẫn
-- hàng đợi.
--
-- Không dùng bảng jobs: mỗi ảnh chỉ có đúng một lượt phân tích còn ý nghĩa, và
-- UNIQUE (image_id, kind) sẵn có bảo đảm điều đó. Tách hàng đợi sang bảng khác thì
-- phải giữ hai nơi khớp nhau khi tiến trình chết giữa chừng.

ALTER TABLE ai_results
    ADD COLUMN status text NOT NULL DEFAULT 'done'
        CHECK (status IN ('queued', 'running', 'done', 'failed', 'skipped')),

    -- Dấu của file nguồn lúc phân tích. Khác với dấu hiện tại nghĩa là kết quả đã
    -- cũ. So lúc đọc thay vì xoá kết quả khi preview đổi: nơi ghi asset không cần
    -- biết tính năng này tồn tại.
    ADD COLUMN source_fingerprint text,
    ADD COLUMN source jsonb NOT NULL DEFAULT '{}',

    ADD COLUMN attempts int NOT NULL DEFAULT 0,
    ADD COLUMN error text,
    ADD COLUMN not_before timestamptz NOT NULL DEFAULT now(),

    -- Worker giữ việc bằng hợp đồng có hạn: tiến trình chết thì hết hạn là có
    -- worker khác nhận lại, không cần bước dọn dẹp lúc khởi động.
    ADD COLUMN lease_token uuid,
    ADD COLUMN lease_until timestamptz,
    ADD COLUMN updated_at timestamptz NOT NULL DEFAULT now();

CREATE INDEX ai_results_pending ON ai_results (kind, not_before, id)
    WHERE status IN ('queued', 'running');

-- Phiên bản nội dung của asset.
--
-- Khoá lưu trữ do server đặt cố định theo ảnh và tier, nên tải preview mới lên GHI
-- ĐÈ đúng khoá cũ, và kích thước có thể trùng. Không có cột này thì không phân biệt
-- được preview cũ và mới. images.revision đổi cả khi tải tier khác, dùng nó sẽ xoá
-- kết quả chọn ảnh mỗi lần người dùng tải bản gốc lên.
--
-- Dùng trigger để mọi đường ghi asset, kể cả đường thêm sau này, đều được tính.
CREATE SEQUENCE image_assets_version_seq;
ALTER TABLE image_assets
    ADD COLUMN version bigint NOT NULL DEFAULT nextval('image_assets_version_seq');

CREATE FUNCTION image_assets_bump_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.version := nextval('image_assets_version_seq');
    RETURN NEW;
END $$;

CREATE TRIGGER image_assets_bump_version BEFORE UPDATE ON image_assets
    FOR EACH ROW EXECUTE FUNCTION image_assets_bump_version();
