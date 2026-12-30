-- Đặt lịch buổi chụp có cọc VietQR: cấu hình nhận chuyển khoản, gói dịch vụ,
-- link đặt lịch (chỉ lưu hash token) và yêu cầu đặt lịch có bản chụp gói.
--
-- Chỉ thêm bảng mới, không sửa cột/bảng cũ. Yêu cầu là BẢN CHỤP lúc khách gửi:
-- tên/mô tả/thời lượng/giá/tiền cọc của gói nằm trong yêu cầu nên studio sửa
-- hoặc xoá gói sau đó không làm đổi yêu cầu cũ. Không lưu địa chỉ mạng của khách.

-- Thông tin nhận chuyển khoản và lời nhắn của studio (cùng quy ước với TN-18).
CREATE TABLE booking_settings (
    user_id           uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    bank_bin          text NOT NULL DEFAULT '',
    bank_account      text NOT NULL DEFAULT '',
    bank_account_name text NOT NULL DEFAULT '',
    message           text NOT NULL DEFAULT '',
    updated_at        timestamptz NOT NULL
);

CREATE TABLE booking_packages (
    id               uuid PRIMARY KEY,
    user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name             text NOT NULL CHECK (btrim(name) <> ''),
    description      text NOT NULL DEFAULT '',
    duration_minutes integer NOT NULL CHECK (duration_minutes BETWEEN 15 AND 1440),
    price_vnd        bigint NOT NULL CHECK (price_vnd >= 0),
    -- Tiền cọc không được vượt giá gói; 0 nghĩa là không thu cọc trước.
    deposit_vnd      bigint NOT NULL DEFAULT 0 CHECK (deposit_vnd >= 0 AND deposit_vnd <= price_vnd),
    active           boolean NOT NULL DEFAULT true,
    position         integer NOT NULL DEFAULT 0 CHECK (position >= 0),
    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL
);

CREATE INDEX booking_packages_user ON booking_packages (user_id, created_at, id);

CREATE TABLE booking_links (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title      text NOT NULL DEFAULT '',
    -- SHA-256 của token trong URL /book/{token}; token thô không được lưu.
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    enabled    boolean NOT NULL DEFAULT true,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE INDEX booking_links_user ON booking_links (user_id, created_at DESC, id DESC);

CREATE TABLE booking_requests (
    id               uuid PRIMARY KEY,
    -- Mã khách dùng để chuyển khoản và tra cứu trạng thái; cũng là nội dung QR.
    code             text NOT NULL UNIQUE CHECK (code ~ '^BK-[A-Z0-9]{8}$'),
    link_id          uuid NOT NULL REFERENCES booking_links(id) ON DELETE CASCADE,
    user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    idempotency_key  text NOT NULL DEFAULT '',
    -- Gói bị xoá không làm mất yêu cầu cũ: các cột bên dưới là bản chụp.
    package_id       uuid REFERENCES booking_packages(id) ON DELETE SET NULL,
    package_name     text NOT NULL CHECK (btrim(package_name) <> ''),
    package_description text NOT NULL DEFAULT '',
    duration_minutes integer NOT NULL CHECK (duration_minutes > 0),
    price_vnd        bigint NOT NULL CHECK (price_vnd >= 0),
    deposit_vnd      bigint NOT NULL CHECK (deposit_vnd >= 0 AND deposit_vnd <= price_vnd),
    customer_name    text NOT NULL CHECK (btrim(customer_name) <> ''),
    customer_phone   text NOT NULL CHECK (btrim(customer_phone) <> ''),
    customer_email   text NOT NULL DEFAULT '',
    customer_note    text NOT NULL DEFAULT '',
    desired_date     date NOT NULL,
    desired_time     text NOT NULL DEFAULT '' CHECK (desired_time = '' OR desired_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    status           text NOT NULL CHECK (status IN ('pending', 'confirmed', 'cancelled', 'completed')),
    -- Xác nhận đã nhận cọc là thao tác THỦ CÔNG của studio, không tự đối soát ngân hàng.
    deposit_paid      boolean NOT NULL DEFAULT false,
    deposit_paid_at   timestamptz,
    deposit_reference text NOT NULL DEFAULT '',
    history          jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(history) = 'array'),
    -- Liên kết hai chiều với sổ khách (TN-06): xoá khách/buổi chỉ gỡ liên kết.
    client_id        uuid REFERENCES clients(id) ON DELETE SET NULL,
    session_id       uuid REFERENCES sessions(id) ON DELETE SET NULL,
    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL,

    CHECK ((deposit_paid = false AND deposit_paid_at IS NULL) OR (deposit_paid = true AND deposit_paid_at IS NOT NULL))
);

CREATE INDEX booking_requests_link ON booking_requests (link_id, created_at DESC, id DESC);
CREATE INDEX booking_requests_user ON booking_requests (user_id, created_at DESC, id DESC);
CREATE INDEX booking_requests_client ON booking_requests (client_id) WHERE client_id IS NOT NULL;
CREATE INDEX booking_requests_session ON booking_requests (session_id) WHERE session_id IS NOT NULL;
CREATE UNIQUE INDEX booking_requests_idempotency ON booking_requests (link_id, idempotency_key) WHERE idempotency_key <> '';
