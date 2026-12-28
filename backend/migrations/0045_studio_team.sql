-- Nhóm studio: thành viên và lời mời vào studio.
--
-- Studio được neo vào tài khoản gốc (`studio_owner_id`) — tài khoản đang sở hữu
-- buổi chụp, preset, link album. Vai trò nằm ở bảng thành viên nên chuyển quyền
-- chủ chỉ đổi vai trò, không phải chuyển hàng loạt dữ liệu sang tài khoản khác.
--
-- Tài khoản gốc luôn là thành viên của studio mình: không có dòng nào cho chính
-- tài khoản gốc nghĩa là vai trò chủ (studio cá nhân). Khi studio có thành viên,
-- dòng của tài khoản gốc được ghi tường minh để đổi vai trò được mà vẫn giữ neo.

CREATE TABLE studio_members (
    studio_owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role            text NOT NULL CHECK (role IN ('owner', 'editor', 'viewer')),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),

    PRIMARY KEY (studio_owner_id, user_id)
);

-- Tìm studio mà một người đang tham gia (vai trò theo studio).
CREATE INDEX studio_members_user ON studio_members (user_id);

-- Lời mời bằng link. Chỉ lưu HASH của token: cơ sở dữ liệu bị lộ không cho mạo
-- danh được lời mời nào, cùng lý do với mã phiên đăng nhập.
CREATE TABLE studio_invites (
    id              uuid PRIMARY KEY,
    studio_owner_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role            text NOT NULL CHECK (role IN ('editor', 'viewer')),
    token_hash      bytea NOT NULL UNIQUE,
    created_by      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    max_uses        int NOT NULL CHECK (max_uses BETWEEN 1 AND 100),
    uses            int NOT NULL DEFAULT 0 CHECK (uses >= 0),
    expires_at      timestamptz NOT NULL,
    revoked_at      timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),

    CHECK (uses <= max_uses)
);

CREATE INDEX studio_invites_studio ON studio_invites (studio_owner_id, created_at DESC);
