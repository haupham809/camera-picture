-- Khách chốt danh sách ảnh.
--
-- Mặc định tắt: link đã gửi đi giữ nguyên cách hoạt động, không tự mọc thêm nút chốt.
ALTER TABLE gallery_shares ADD COLUMN selection_enabled boolean NOT NULL DEFAULT false;
-- NULL là không giới hạn số ảnh.
ALTER TABLE gallery_shares ADD COLUMN selection_limit integer
    CHECK (selection_limit BETWEEN 1 AND 5000);
ALTER TABLE gallery_shares ADD CONSTRAINT gallery_shares_selection_limit_needs_enabled
    CHECK (selection_limit IS NULL OR selection_enabled);

-- Mỗi lần khách chốt là một dòng. Mở lại chỉ đánh dấu chứ không xoá: "lần trước chị chọn
-- tấm nào" là câu phải trả lời được khi hai bên nhớ khác nhau.
CREATE TABLE gallery_submissions (
    id           uuid PRIMARY KEY,
    share_id     uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    -- Cùng nghĩa với gallery_favourites.viewer.
    viewer       bytea NOT NULL,
    name         text NOT NULL,
    note         text NOT NULL,
    submitted_at timestamptz NOT NULL,
    reopened_at  timestamptz
);

-- Chính cơ sở dữ liệu giữ lời hứa "mỗi link chỉ một bản chốt còn hiệu lực".
CREATE UNIQUE INDEX gallery_submissions_open ON gallery_submissions (share_id) WHERE reopened_at IS NULL;
CREATE INDEX ON gallery_submissions (share_id, submitted_at DESC);

-- image_id cố ý KHÔNG có khoá ngoại, và tên file được chép lại: bản chốt là điều khách đã
-- nói, xoá ảnh sau đó không được làm danh sách ngắn đi mà không ai biết.
CREATE TABLE gallery_submission_photos (
    submission_id uuid NOT NULL REFERENCES gallery_submissions(id) ON DELETE CASCADE,
    image_id      uuid NOT NULL,
    position      integer NOT NULL,
    filename      text NOT NULL,

    PRIMARY KEY (submission_id, image_id)
);
