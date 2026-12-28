-- Thấu hiểu khách xem ảnh: tổng hợp theo (link, ảnh), không lưu lịch sử từng người.
--
-- Chỉ có con số cộng dồn: cố ý không có cột nào cho cookie người xem hay địa chỉ
-- mạng. Một dòng là một ảnh trong một link; hành vi từng người chỉ sống trong bộ
-- nhớ tiến trình vài mươi giây để biết "đang xem" và không bao giờ ghi xuống đây.
CREATE TABLE gallery_insights (
    share_id   uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    image_id   uuid NOT NULL REFERENCES images(id) ON DELETE CASCADE,
    opens      bigint NOT NULL DEFAULT 0,
    reopen     bigint NOT NULL DEFAULT 0,
    dwell_ms   bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL,

    PRIMARY KEY (share_id, image_id),
    CHECK (opens >= 0 AND reopen >= 0 AND dwell_ms >= 0)
);
