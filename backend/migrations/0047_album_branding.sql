-- Thương hiệu riêng cho album khách của studio: tên, lời chào, màu nhấn, logo
-- và ảnh bìa. Một dòng mỗi studio (neo vào tài khoản gốc như mọi dữ liệu studio);
-- ảnh nằm chung dòng nhưng đọc riêng cột metadata để trang khách không kéo bytea.
--
-- Ảnh đã được máy chủ chuẩn hoá thành PNG 8-bit (mất EXIF/ICC) trước khi lưu;
-- các CHECK ở đây chỉ chặn dữ liệu vô lý lọt xuống bảng.
CREATE TABLE album_branding (
    user_id          uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    studio_name      text NOT NULL DEFAULT '',
    accent           text NOT NULL DEFAULT '',
    greeting         text NOT NULL DEFAULT '',
    logo_png         bytea,
    logo_sha256      bytea CHECK (logo_sha256 IS NULL OR octet_length(logo_sha256) = 32),
    logo_width       integer CHECK (logo_width IS NULL OR logo_width > 0),
    logo_height      integer CHECK (logo_height IS NULL OR logo_height > 0),
    logo_updated_at  timestamptz,
    cover_png        bytea,
    cover_sha256     bytea CHECK (cover_sha256 IS NULL OR octet_length(cover_sha256) = 32),
    cover_width      integer CHECK (cover_width IS NULL OR cover_width > 0),
    cover_height     integer CHECK (cover_height IS NULL OR cover_height > 0),
    cover_updated_at timestamptz,
    updated_at       timestamptz NOT NULL,

    CHECK (accent = '' OR accent ~ '^#[0-9a-f]{6}$'),
    CHECK ((logo_png IS NULL) = (logo_sha256 IS NULL)
       AND (logo_png IS NULL) = (logo_width IS NULL)
       AND (logo_png IS NULL) = (logo_height IS NULL)
       AND (logo_png IS NULL) = (logo_updated_at IS NULL)),
    CHECK ((cover_png IS NULL) = (cover_sha256 IS NULL)
       AND (cover_png IS NULL) = (cover_width IS NULL)
       AND (cover_png IS NULL) = (cover_height IS NULL)
       AND (cover_png IS NULL) = (cover_updated_at IS NULL))
);
