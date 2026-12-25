-- Album duyệt ảnh cho khách.
--
-- Nhiếp ảnh gia gửi một đường link; khách mở bằng trình duyệt, không cần tài khoản.
-- Vì link CHÍNH LÀ quyền truy cập, mọi thứ ở đây xoay quanh việc link bị lộ:
-- chỉ lưu hash, bắt buộc có hạn, và thu hồi được ngay.

CREATE TABLE gallery_shares (
    id             uuid PRIMARY KEY,
    session_id     uuid NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    -- Chủ sở hữu đọc qua sessions được, nhưng nhân bản ra đây để mọi truy vấn của
    -- chủ album lọc được theo owner_id ngay trên một bảng.
    owner_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title          text NOT NULL DEFAULT '',

    -- SHA-256 của token 256 bit. Token thô chỉ xuất hiện một lần trong phản hồi
    -- tạo link; lộ cơ sở dữ liệu không mở được album nào.
    token_hash     bytea NOT NULL UNIQUE,
    password_hash  bytea,

    -- Bộ lọc được đánh giá lại ở MỖI lần xem, không chụp ảnh nhanh lúc tạo: loại
    -- một tấm sau khi đã gửi link thì tấm đó phải biến mất ngay.
    min_rating     smallint NOT NULL DEFAULT 0 CHECK (min_rating BETWEEN 0 AND 5),
    flagged_only   boolean NOT NULL DEFAULT false,
    show_filenames boolean NOT NULL DEFAULT false,

    -- NOT NULL có chủ ý: không có link vĩnh viễn.
    expires_at     timestamptz NOT NULL,
    created_at     timestamptz NOT NULL,
    revoked_at     timestamptz
);

CREATE INDEX ON gallery_shares (session_id, created_at DESC);
CREATE INDEX ON gallery_shares (owner_id);

-- Phiên xem sau khi nhập đúng mật khẩu. Token mờ thay vì cookie tự ký, cùng lý do
-- với sessions_auth: thu hồi được, và không cần thêm một khoá bí mật phải quản lý.
CREATE TABLE gallery_viewer_sessions (
    token_hash bytea PRIMARY KEY,
    share_id   uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE INDEX ON gallery_viewer_sessions (share_id);
CREATE INDEX ON gallery_viewer_sessions (expires_at);

-- viewer là hash của một cookie ngẫu nhiên, KHÔNG phải danh tính. Nó chỉ để cô dâu
-- và chú rể mở cùng một link vẫn được đếm là hai lượt chọn.
CREATE TABLE gallery_favourites (
    share_id   uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    image_id   uuid NOT NULL REFERENCES images(id) ON DELETE CASCADE,
    viewer     bytea NOT NULL,
    created_at timestamptz NOT NULL,

    PRIMARY KEY (share_id, image_id, viewer)
);

CREATE INDEX ON gallery_favourites (image_id);

CREATE TABLE gallery_comments (
    id         uuid PRIMARY KEY,
    share_id   uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    image_id   uuid NOT NULL REFERENCES images(id) ON DELETE CASCADE,
    author     text NOT NULL,
    body       text NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE INDEX ON gallery_comments (share_id, image_id, created_at);
CREATE INDEX ON gallery_comments (image_id);

-- Bộ đếm chống dò mật khẩu và chống spam. Nằm trong cơ sở dữ liệu chứ không trong
-- bộ nhớ: với nhiều bản sao server, đếm riêng từng tiến trình là nhân số lần thử
-- lên theo số bản sao, và mỗi lần deploy lại xoá sạch bộ đếm.
CREATE TABLE gallery_hits (
    share_id     uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    key          text NOT NULL,
    window_start timestamptz NOT NULL,
    count        bigint NOT NULL,

    PRIMARY KEY (share_id, key)
);

CREATE INDEX ON gallery_hits (window_start);
