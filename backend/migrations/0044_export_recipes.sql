-- Công thức xuất nhiều bản của người dùng (bản in, bản Facebook, bản gửi khách).
--
-- Mỗi lượt xuất chụp lại tham số của công thức vào payload của việc xuất, nên sửa
-- hay xoá công thức sau đó không đổi bản đang xếp hàng. Không có khoá ngoại tới
-- jobs vì lý do đó. Tầng ứng dụng kiểm ký tự và miền giá trị; CHECK ở đây chỉ chặn
-- dữ liệu vô lý lọt xuống bảng.
CREATE TABLE export_recipes (
    id               uuid PRIMARY KEY,
    user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name             text NOT NULL,
    long_edge        int NOT NULL CHECK (long_edge = 0 OR long_edge BETWEEN 64 AND 20000),
    quality          int NOT NULL CHECK (quality BETWEEN 1 AND 100),
    watermark        text NOT NULL DEFAULT '',
    watermark_logo   jsonb,
    filename_pattern text NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX export_recipes_user ON export_recipes (user_id, created_at, id);
