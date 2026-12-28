-- Sổ khách hàng.
--
-- Bảng additive: thêm bảng `clients` và cột `sessions.client_id`. Buổi chụp cũ vẫn
-- giữ `client_name` tự do; buổi gắn khách thì trỏ tới một dòng trong `clients`.
--
-- Vì sao KHÔNG gộp theo tên khi chuyển dữ liệu cũ: `sessions.client_name` chỉ là
-- chữ người dùng gõ. Hai buổi cùng ghi "Chị Lan" có thể là hai người khác nhau
-- (trùng tên rất phổ biến), và gộp sai thì xoá/sửa một khách sẽ ảnh hưởng nhầm
-- tới người kia. Vì vậy mỗi buổi cũ có tên khách được tạo MỘT khách riêng, nối
-- đúng vào buổi đó; người dùng tự gộp sau nếu muốn.
CREATE TABLE clients (
    id          uuid PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name        text NOT NULL,
    phone       text NOT NULL DEFAULT '',
    email       text NOT NULL DEFAULT '',
    note        text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- Danh sách/sổ khách của một tài khoản, mới nhất trước, phân trang bằng (created_at, id).
CREATE INDEX clients_user_time ON clients (user_id, created_at DESC, id DESC);

-- Buổi chụp có thể trỏ tới một khách. Xoá khách KHÔNG xoá buổi chụp: chỉ gỡ liên kết
-- (SET NULL), `client_name` vẫn còn như chữ tự do cũ để buổi không mất tên khách.
ALTER TABLE sessions ADD COLUMN client_id uuid REFERENCES clients(id) ON DELETE SET NULL;
CREATE INDEX sessions_client ON sessions (client_id) WHERE client_id IS NOT NULL;

-- Chuyển tên khách cũ thành khách, mỗi buổi một khách riêng (xem lý do ở trên).
DO $$
DECLARE
    r RECORD;
    made uuid;
BEGIN
    FOR r IN
        SELECT id, user_id, btrim(client_name) AS name
        FROM sessions
        WHERE client_name IS NOT NULL AND btrim(client_name) <> ''
    LOOP
        made := gen_random_uuid();
        INSERT INTO clients (id, user_id, name) VALUES (made, r.user_id, r.name);
        UPDATE sessions SET client_id = made WHERE id = r.id;
    END LOOP;
END $$;
