-- Xác thực hai lớp bằng TOTP cho tài khoản đăng nhập bằng mật khẩu.
--
-- TOTP chỉ gác đường mật khẩu; Apple/Google đã tự làm xác thực hai lớp ở phía họ.

CREATE TABLE auth_totp (
    user_id        uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    -- Bí mật TOTP mã hoá AES-256-GCM bằng STORAGE_SECRET_KEY (internal/secrets),
    -- ngữ cảnh gắn userID + "totp". Lộ bí mật dạng thô là vượt được cả hai lớp
    -- mãi mãi, nên cột này không bao giờ chứa plaintext và không bao giờ ghi log.
    secret_enc     bytea NOT NULL,
    -- NULL = đang chờ người dùng quét mã và xác nhận; có giá trị = TOTP đang bảo vệ.
    confirmed_at   timestamptz,
    -- Bước 30 giây cuối cùng đã được chấp nhận. Mã ở bước <= số này bị từ chối để
    -- một mã bị chặn không dùng lại được, kể cả sau restart hay ở bản sao khác.
    last_used_step bigint NOT NULL DEFAULT 0,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

-- Mã dự phòng: chỉ lưu hash SHA-256 có salt riêng từng mã + userID; mã gốc hiện
-- đúng một lần lúc xác nhận. Xoá auth_totp là vô hiệu hoá luôn mọi mã.
CREATE TABLE auth_totp_backup_codes (
    id         bigserial PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES auth_totp(user_id) ON DELETE CASCADE,
    salt       bytea NOT NULL,
    hash       bytea NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX auth_totp_backup_codes_unused ON auth_totp_backup_codes (user_id)
    WHERE used_at IS NULL;

-- Phiếu ngắn hạn cấp sau khi mật khẩu đúng nhưng còn thiếu yếu tố thứ hai.
-- Chỉ lưu HASH của ticket: lộ bảng này không mạo danh được ai.
CREATE TABLE auth_totp_challenges (
    ticket_hash bytea PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at  timestamptz NOT NULL,
    attempts    int NOT NULL DEFAULT 0,
    consumed_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX auth_totp_challenges_user ON auth_totp_challenges (user_id);
CREATE INDEX auth_totp_challenges_expires ON auth_totp_challenges (expires_at);
