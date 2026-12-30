-- Bán ảnh & đặt in cho khách: cấu hình bán hàng theo studio, đơn hàng và dòng đơn.
--
-- Chỉ thêm cột có mặc định và bảng mới. Đơn là BẢN CHỤP lúc khách gửi: ảnh, tên
-- file, cỡ, số lượng và đơn giá nằm trong dòng đơn, không dùng khoá ngoại tới
-- images, nên ảnh bị loại/xoá/đổi tên hay studio sửa bảng giá sau đó không làm
-- đổi đơn cũ. Không lưu địa chỉ mạng của khách.

ALTER TABLE gallery_shares ADD COLUMN orders_enabled boolean NOT NULL DEFAULT false;

-- Cấu hình bán hàng của studio: một dòng mỗi tài khoản chủ.
CREATE TABLE photo_order_settings (
    user_id           uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    enabled           boolean NOT NULL DEFAULT false,
    -- [{key, label, widthMm, heightMm, price}] do studio tự đặt, giá là số nguyên VND.
    sizes             jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(sizes) = 'array'),
    -- 0 nghĩa là không bán bản số.
    digital_price     bigint NOT NULL DEFAULT 0 CHECK (digital_price >= 0),
    bank_bin          text NOT NULL DEFAULT '',
    bank_account      text NOT NULL DEFAULT '',
    bank_account_name text NOT NULL DEFAULT '',
    message           text NOT NULL DEFAULT '',
    updated_at        timestamptz NOT NULL
);

CREATE TABLE photo_orders (
    id              uuid PRIMARY KEY,
    -- Mã đơn khách dùng để chuyển khoản và xem lại trạng thái; cũng là nội dung QR.
    code            text NOT NULL UNIQUE CHECK (code ~ '^DH-[A-Z0-9]{8}$'),
    share_id        uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    -- Khoá chống bấm trùng của client; rỗng là không dùng. Duy nhất trong một link.
    idempotency_key text NOT NULL DEFAULT '',
    customer_name   text NOT NULL CHECK (btrim(customer_name) <> ''),
    customer_phone  text NOT NULL DEFAULT '',
    customer_email  text NOT NULL DEFAULT '',
    customer_note   text NOT NULL DEFAULT '',
    total           bigint NOT NULL CHECK (total >= 0),
    status          text NOT NULL CHECK (status IN ('pending', 'confirmed', 'preparing', 'delivered', 'cancelled')),
    -- Xác nhận đã nhận tiền là thao tác THỦ CÔNG của studio, không tự đối soát ngân hàng.
    paid            boolean NOT NULL DEFAULT false,
    paid_at         timestamptz,
    history         jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(history) = 'array'),
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,

    CHECK ((paid = false AND paid_at IS NULL) OR (paid = true AND paid_at IS NOT NULL)),
    CHECK (customer_phone <> '' OR customer_email <> '')
);

CREATE INDEX photo_orders_share ON photo_orders (share_id, created_at DESC, id DESC);
CREATE UNIQUE INDEX photo_orders_idempotency ON photo_orders (share_id, idempotency_key) WHERE idempotency_key <> '';

CREATE TABLE photo_order_items (
    id           uuid PRIMARY KEY,
    order_id     uuid NOT NULL REFERENCES photo_orders(id) ON DELETE CASCADE,
    position     integer NOT NULL CHECK (position >= 0),
    -- Bản chụp ảnh: không khoá ngoại tới images.
    image_id     uuid NOT NULL,
    filename     text NOT NULL,
    kind         text NOT NULL CHECK (kind IN ('print', 'digital')),
    size_key     text NOT NULL DEFAULT '',
    size_label   text NOT NULL DEFAULT '',
    width_mm     integer NOT NULL DEFAULT 0 CHECK (width_mm >= 0),
    height_mm    integer NOT NULL DEFAULT 0 CHECK (height_mm >= 0),
    quantity     integer NOT NULL CHECK (quantity > 0),
    unit_price   bigint NOT NULL CHECK (unit_price >= 0),
    line_total   bigint NOT NULL CHECK (line_total = quantity * unit_price),

    UNIQUE (order_id, position)
);

CREATE INDEX photo_order_items_order ON photo_order_items (order_id, position);
