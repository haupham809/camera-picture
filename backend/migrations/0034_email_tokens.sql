-- Mã gửi qua email: đặt lại mật khẩu và xác minh địa chỉ.
--
-- Một dòng cho mỗi người và mỗi mục đích, nên xin mã mới là đè mã cũ. Dùng xong thì xoá
-- dòng: "chỉ dùng một lần" là hệ quả của DELETE, không phải của một cờ phải nhớ kiểm tra.
CREATE TABLE auth_email_codes (
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    purpose    text NOT NULL CHECK (purpose IN ('reset', 'verify')),
    -- Địa chỉ mà mã đã được gửi TỚI. Email tài khoản đổi sau đó thì mã không còn chứng
    -- minh được gì cho địa chỉ mới.
    email      text NOT NULL,
    -- bcrypt, không phải SHA-256: mã chỉ có 10^8 khả năng, băm nhanh là đảo được trong
    -- chớp mắt nếu bảng này bị đọc trộm khi mã còn hạn.
    code_hash  bytea NOT NULL,
    attempts   int NOT NULL DEFAULT 0,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, purpose)
);

CREATE INDEX auth_email_codes_expires ON auth_email_codes (expires_at);
