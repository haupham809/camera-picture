-- Logo studio đóng lên ảnh album cho khách, bên cạnh chữ đóng dấu.
--
-- Mỗi người một logo, đã giải mã và mã hoá lại thành PNG 8-bit nên không còn
-- EXIF, ICC hay chunk phụ nào. Trần kích thước và tổng byte mỗi người được
-- kiểm ở tầng ứng dụng; CHECK ở đây chỉ chặn dữ liệu vô lý lọt xuống bảng.
CREATE TABLE user_watermark_logos (
    user_id    uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    png        bytea NOT NULL,
    sha256     bytea NOT NULL CHECK (octet_length(sha256) = 32),
    width      integer NOT NULL CHECK (width > 0),
    height     integer NOT NULL CHECK (height > 0),
    updated_at timestamptz NOT NULL
);

-- Logo được chụp vào link NGAY LÚC TẠO. Thay hay xoá logo của tài khoản sau đó
-- không được làm đổi ảnh khách đang xem ở link cũ: link đã gửi đi là một lời hứa.
CREATE TABLE share_watermarks (
    share_id uuid PRIMARY KEY REFERENCES gallery_shares(id) ON DELETE CASCADE,
    png      bytea NOT NULL,
    sha256   bytea NOT NULL CHECK (octet_length(sha256) = 32),
    position text NOT NULL CHECK (position IN ('top-left', 'top-right', 'bottom-left', 'bottom-right', 'center')),
    scale    double precision NOT NULL CHECK (scale BETWEEN 0.08 AND 0.5),
    opacity  double precision NOT NULL CHECK (opacity BETWEEN 0.1 AND 1.0)
);
