-- Biên nhận giao ảnh có chữ ký khách.
--
-- Chỉ thêm cột có mặc định và một bảng mới. Biên nhận là bản chụp danh sách ảnh
-- tại thời điểm khách xác nhận nên ảnh/bộ lọc đổi sau đó không được phép chạm vào:
-- snapshot nằm trong JSONB, không dùng khoá ngoại tới images. Mọi thứ đi theo
-- link/tài khoản qua ON DELETE CASCADE.

ALTER TABLE gallery_shares ADD COLUMN receipt_enabled boolean NOT NULL DEFAULT false;

CREATE TABLE gallery_receipts (
    id             uuid PRIMARY KEY,
    share_id       uuid NOT NULL REFERENCES gallery_shares(id) ON DELETE CASCADE,
    -- Họ tên khách tự nhập. KHÔNG lưu địa chỉ mạng.
    name           text NOT NULL CHECK (btrim(name) <> ''),
    note           text NOT NULL DEFAULT '',
    -- Danh sách [{imageId, filename}] đã lọt bộ lọc link lúc xác nhận, theo thứ tự
    -- chụp. Lưu bản chụp để ảnh bị loại/xoá/đổi tên sau này không đổi biên nhận cũ.
    photos         jsonb NOT NULL CHECK (jsonb_typeof(photos) = 'array'),
    photo_count    integer NOT NULL CHECK (photo_count >= 0),
    -- Chữ ký đã chuẩn hoá thành PNG 8-bit (mất metadata) + HMAC trên nội dung biên nhận.
    signature_png  bytea NOT NULL CHECK (octet_length(signature_png) > 0),
    signature_mac  bytea NOT NULL CHECK (octet_length(signature_mac) = 32),
    key_id         text NOT NULL,
    -- Chỉ lưu bản băm của mã xác nhận; mã thật suy lại từ id + chữ ký HMAC.
    code_hash      bytea NOT NULL CHECK (octet_length(code_hash) = 32),
    confirmed_at   timestamptz NOT NULL,
    -- Có giá trị khi chủ album mở lại để khách xác nhận lần nữa; bản cũ thành lịch sử.
    reopened_at    timestamptz,

    CHECK (photo_count = jsonb_array_length(photos))
);

CREATE INDEX gallery_receipts_share ON gallery_receipts (share_id, confirmed_at DESC);
-- Mỗi link chỉ có một biên nhận hiện hành; giữ lịch sử các lần đã mở lại.
CREATE UNIQUE INDEX gallery_receipts_current ON gallery_receipts (share_id) WHERE reopened_at IS NULL;
