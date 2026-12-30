-- Đối soát chuyển khoản cho đơn ảnh (TN-20): giao dịch ngân hàng/cổng thanh toán
-- theo studio, gắn với đơn khi khớp. Chỉ thêm cột có mặc định và bảng mới.
--
-- Không lưu địa chỉ mạng, không lưu thông tin thẻ. Nội dung chuyển khoản có thể
-- chứa tên người chuyển nên đi theo chủ studio khi xuất/xoá tài khoản; giao dịch
-- gắn với một đơn cũng bị xoá khi đơn đó bị xoá.

-- Số tiền thực nhận ghi nhận từ đối soát (có thể lớn hơn tổng đơn). NULL khi chưa
-- có hoặc khi studio tự xác nhận nhận tiền bằng tay.
ALTER TABLE photo_orders ADD COLUMN paid_amount bigint CHECK (paid_amount IS NULL OR paid_amount >= 0);

CREATE TABLE photo_payments (
    id           uuid PRIMARY KEY,
    -- Chủ studio (tài khoản gốc); giao dịch là dữ liệu của studio.
    owner_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    source       text NOT NULL CHECK (source IN ('csv', 'webhook')),
    -- Mã giao dịch phía ngân hàng/cổng; duy nhất trong một studio cho mỗi nguồn.
    external_id  text NOT NULL CHECK (btrim(external_id) <> '' AND length(external_id) <= 128),
    amount       bigint NOT NULL CHECK (amount > 0),
    -- Nội dung chuyển khoản (có thể chứa tên người chuyển).
    content      text NOT NULL DEFAULT '',
    occurred_at  timestamptz NOT NULL,
    match_status text NOT NULL CHECK (match_status IN ('unmatched', 'ambiguous', 'underpaid', 'matched', 'duplicate')),
    -- Đơn đã gắn (chỉ khi matched).
    order_id     uuid REFERENCES photo_orders(id) ON DELETE CASCADE,
    match_method text NOT NULL DEFAULT '' CHECK (match_method IN ('', 'auto', 'manual')),
    matched_at   timestamptz,
    created_at   timestamptz NOT NULL,

    UNIQUE (owner_id, source, external_id),
    CHECK ((match_status = 'matched' AND order_id IS NOT NULL AND match_method <> '' AND matched_at IS NOT NULL)
        OR (match_status <> 'matched' AND order_id IS NULL AND match_method = '' AND matched_at IS NULL))
);

CREATE INDEX photo_payments_owner ON photo_payments (owner_id, occurred_at DESC, id DESC);
-- Một đơn không nhận hai giao dịch (kể cả giao dịch gắn thủ công).
CREATE UNIQUE INDEX photo_payments_one_per_order ON photo_payments (order_id) WHERE order_id IS NOT NULL;
