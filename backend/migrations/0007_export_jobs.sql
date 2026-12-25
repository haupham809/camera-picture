-- Hàng đợi bền cho việc xuất ảnh, dựng trên bảng jobs có sẵn từ 0001.

-- Thời điểm sớm nhất được chạy lại. Không có nó thì việc hỏng do lỗi tạm thời
-- (object storage chập chờn) sẽ đốt hết số lần thử trong vài mili giây.
ALTER TABLE jobs ADD COLUMN run_after timestamptz NOT NULL DEFAULT now();

-- Worker lấy việc cũ nhất trước, và phải kiểm tra xem ảnh đó còn việc nào cũ hơn
-- chưa xong hay không.
CREATE INDEX jobs_claim ON jobs (kind, created_at, id) WHERE status = 'queued';
CREATE INDEX jobs_unfinished_image ON jobs (image_id, kind) WHERE status IN ('queued', 'running');
