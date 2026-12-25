-- LUT hald của preset.
--
-- PNG nằm trong cơ sở dữ liệu chứ không ở object storage: mỗi file chỉ vài trăm
-- KB, số lượng ít, và preset phải dùng được cả khi bản triển khai chưa bật MinIO
-- hay người dùng chọn chỉ lưu ảnh trên máy.
--
-- Cho phép NULL vì dòng tạo trước migration này (nếu có) không có LUT; đường đọc
-- coi NULL là "không tìm thấy" thay vì trả ra ảnh rỗng.
ALTER TABLE presets ADD COLUMN hald_png bytea;

-- Dấu vân tay của PNG, dùng làm ETag. Tách cột riêng để trả 304 mà không phải đọc
-- cả ảnh lên bộ nhớ.
ALTER TABLE presets ADD COLUMN hald_sha256 text;

ALTER TABLE presets ADD CONSTRAINT presets_hald_pair
    CHECK ((hald_png IS NULL) = (hald_sha256 IS NULL));

-- PNG đã nén sẵn: để Postgres thử nén lần nữa chỉ tốn CPU.
ALTER TABLE presets ALTER COLUMN hald_png SET STORAGE EXTERNAL;
