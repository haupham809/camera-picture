-- Lịch làm việc + khung giờ + giữ chỗ cho đặt lịch chụp (TN-25).
--
-- Chỉ thêm bảng/cột mới, dữ liệu cũ giữ nguyên: cấu hình lịch vắng mặt nghĩa là
-- chế độ tự do (flexible) như TN-22; yêu cầu cũ có slot_start NULL vẫn là yêu
-- cầu tự do, không chiếm sức chứa khung giờ.
--
-- Không lưu địa chỉ mạng hay dữ liệu cá nhân mới của khách: lịch làm việc và
-- ngày nghỉ là cấu hình của studio.

CREATE TABLE booking_availability (
    user_id       uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    -- Tên múi giờ IANA (ví dụ Asia/Ho_Chi_Minh); giờ làm việc/blackout hiểu theo múi này.
    timezone      text NOT NULL DEFAULT 'Asia/Ho_Chi_Minh' CHECK (btrim(timezone) <> '' AND char_length(timezone) <= 64),
    step_minutes  integer NOT NULL DEFAULT 60 CHECK (step_minutes BETWEEN 15 AND 240),
    capacity      integer NOT NULL DEFAULT 1 CHECK (capacity BETWEEN 1 AND 20),
    hold_hours    integer NOT NULL DEFAULT 24 CHECK (hold_hours BETWEEN 1 AND 168),
    days_ahead    integer NOT NULL DEFAULT 14 CHECK (days_ahead BETWEEN 1 AND 60),
    -- false: link của studio giữ chế độ tự do như TN-22; true: khách chọn khung giờ.
    slots_enabled boolean NOT NULL DEFAULT false,
    updated_at    timestamptz NOT NULL
);

CREATE TABLE booking_working_hours (
    id           uuid PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- ISO: 1 = thứ Hai … 7 = Chủ nhật.
    weekday      smallint NOT NULL CHECK (weekday BETWEEN 1 AND 7),
    start_minute smallint NOT NULL CHECK (start_minute BETWEEN 0 AND 1439),
    end_minute   smallint NOT NULL CHECK (end_minute BETWEEN 1 AND 1440),
    CHECK (start_minute < end_minute),
    UNIQUE (user_id, weekday, start_minute, end_minute)
);

CREATE INDEX booking_working_hours_user ON booking_working_hours (user_id, weekday, start_minute);

CREATE TABLE booking_blackouts (
    id           uuid PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    -- Ngày nghỉ theo múi giờ studio; start/end_minute NULL = nghỉ cả ngày.
    day          date NOT NULL,
    start_minute smallint,
    end_minute   smallint,
    reason       text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL,
    CHECK ((start_minute IS NULL AND end_minute IS NULL)
        OR (start_minute IS NOT NULL AND end_minute IS NOT NULL
            AND start_minute >= 0 AND end_minute <= 1440 AND start_minute < end_minute))
);

CREATE INDEX booking_blackouts_user ON booking_blackouts (user_id, day, start_minute);

-- Khung giờ khách chọn (UTC) + hạn giữ chỗ của yêu cầu chờ xác nhận. Yêu cầu
-- cũ để NULL và tiếp tục hoạt động như TN-22.
ALTER TABLE booking_requests
    ADD COLUMN slot_start      timestamptz,
    ADD COLUMN slot_end        timestamptz,
    ADD COLUMN slot_timezone   text NOT NULL DEFAULT '',
    ADD COLUMN hold_expires_at timestamptz,
    ADD CONSTRAINT booking_requests_slot_pair CHECK (
        (slot_start IS NULL AND slot_end IS NULL)
        OR (slot_start IS NOT NULL AND slot_end IS NOT NULL AND slot_start < slot_end)),
    ADD CONSTRAINT booking_requests_hold CHECK (hold_expires_at IS NULL OR slot_start IS NOT NULL);

CREATE INDEX booking_requests_slot ON booking_requests (user_id, slot_start) WHERE slot_start IS NOT NULL;
