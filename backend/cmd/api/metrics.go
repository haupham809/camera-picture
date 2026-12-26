package main

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/observe"
)

func poolMetrics(pool *pgxpool.Pool) func(context.Context, *observe.Writer) {
	return func(_ context.Context, w *observe.Writer) {
		s := pool.Stat()
		w.Family("hfoto_db_connections", "gauge", "Kết nối Postgres trong pool theo trạng thái.")
		w.Sample("hfoto_db_connections", float64(s.AcquiredConns()), "state", "in_use")
		w.Sample("hfoto_db_connections", float64(s.IdleConns()), "state", "idle")
		w.Gauge("hfoto_db_connections_max", "Trần kết nối của pool.", float64(s.MaxConns()))
		w.Counter("hfoto_db_acquire_waits_total", "Số lần phải chờ vì pool hết kết nối rảnh.", float64(s.EmptyAcquireCount()))
		w.Counter("hfoto_db_acquire_seconds_total", "Tổng thời gian lấy kết nối.", s.AcquireDuration().Seconds())
	}
}

// queueMetrics đọc hai hàng đợi nền. Tuổi của việc cũ nhất mới là dấu hiệu worker đã
// đứng: hàng dài vẫn có thể đang chạy đều.
func queueMetrics(pool *pgxpool.Pool) func(context.Context, *observe.Writer) {
	const q = `
		SELECT kind, status, count(*), extract(epoch FROM now() - min(created_at))::float8
		FROM jobs WHERE status IN ('queued', 'running') GROUP BY kind, status
		UNION ALL
		SELECT 'culling', status, count(*), extract(epoch FROM now() - min(updated_at))::float8
		FROM ai_results WHERE status IN ('queued', 'running') GROUP BY status`
	type key struct{ queue, status string }
	return func(ctx context.Context, w *observe.Writer) {
		// Luôn ghi đủ bốn dòng này, kể cả bằng 0, để cảnh báo không hiểu nhầm là mất số đo.
		all := []key{{export.Kind, "queued"}, {export.Kind, "running"}, {"culling", "queued"}, {"culling", "running"}}
		depth, age := map[key]float64{}, map[key]float64{}
		up := 1.0
		rows, err := pool.Query(ctx, q)
		if err == nil {
			for rows.Next() {
				var k key
				var n int64
				var oldest float64
				if err = rows.Scan(&k.queue, &k.status, &n, &oldest); err != nil {
					break
				}
				depth[k], age[k] = float64(n), oldest
				if !slices.Contains(all, k) {
					all = append(all, k)
				}
			}
			rows.Close()
			if err == nil {
				err = rows.Err()
			}
		}
		if err != nil {
			up = 0
		}
		w.Gauge("hfoto_queue_scrape_ok", "1 khi đọc được hàng đợi từ Postgres.", up)
		if err != nil {
			return // không ghi 0: "không đọc được" khác với "hàng đợi trống"
		}
		w.Family("hfoto_queue_jobs", "gauge", "Số việc nền chưa xong.")
		for _, k := range all {
			w.Sample("hfoto_queue_jobs", depth[k], "queue", k.queue, "status", k.status)
		}
		w.Family("hfoto_queue_oldest_seconds", "gauge", "Tuổi của việc nền cũ nhất chưa xong.")
		for _, k := range all {
			w.Sample("hfoto_queue_oldest_seconds", age[k], "queue", k.queue, "status", k.status)
		}
	}
}
