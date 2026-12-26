-- Nhật ký hoạt động tài khoản.
--
-- Ghi lại các thao tác liên quan tới bảo mật để chủ tài khoản tự kiểm tra được:
-- đăng nhập, xác thực hai lớp, xoá dữ liệu, đổi nơi lưu, preset. KHÔNG bao giờ
-- chứa mật khẩu, mã TOTP, mã dự phòng, token hay email — metadata chỉ nhận khoá
-- trong danh sách trắng ở internal/audit.
--
-- Ghi nhật ký là việc phụ: lỗi ở bảng này không được làm hỏng thao tác người dùng
-- (internal/audit.Service.Record chỉ cảnh báo rồi đi tiếp).
CREATE TABLE audit_events (
    id          uuid PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    action      text NOT NULL,
    target_kind text NOT NULL DEFAULT '',
    target_id   text NOT NULL DEFAULT '',
    metadata    jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at  timestamptz NOT NULL
);

-- Truy vấn duy nhất của người dùng: lọc theo chủ, mới nhất trước, phân trang bằng
-- bộ đôi (created_at, id) để hai hoạt động trùng giờ không lặp hay bị bỏ sót.
CREATE INDEX audit_events_user_time ON audit_events (user_id, created_at DESC, id DESC);
