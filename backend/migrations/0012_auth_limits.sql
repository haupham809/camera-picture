-- Tài khoản nào từng đăng nhập bằng mật khẩu từ địa chỉ nào.
--
-- Giới hạn lượt thử theo tài khoản mà áp cho mọi địa chỉ thì ai cũng khoá được nạn nhân
-- ở ngoài cửa bằng cách gõ sai liên tục. Địa chỉ có trong bảng này được miễn giới hạn đó.
--
-- key là SHA-256 của email và địa chỉ: chỉ cần so khớp, không cần giữ địa chỉ của người
-- dùng. Không có khoá ngoại tới users vì tra cứu phải diễn ra trước khi biết email có
-- tồn tại hay không.
CREATE TABLE auth_known_clients (
    key       bytea PRIMARY KEY,
    last_seen timestamptz NOT NULL
);

CREATE INDEX ON auth_known_clients (last_seen);
