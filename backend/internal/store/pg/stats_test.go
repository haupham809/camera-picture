package pg_test

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store/pg"
)

type queryCounter struct {
	mu   sync.Mutex
	n    int
	sqls []string
}

func (q *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.n++
	q.sqls = append(q.sqls, data.SQL)
	return ctx
}

func (q *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// openTracedPool mở pool thứ hai trỏ vào cùng schema của test, có gắn bộ đếm
// truy vấn để khẳng định SessionStats chỉ chạy đúng một câu SQL.
func openTracedPool(t *testing.T, base *pgStore, tracer pgx.QueryTracer) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cfg, err := pgxpool.ParseConfig(dsn())
	if err != nil {
		t.Fatalf("phân tích DSN: %v", err)
	}
	schema := base.pool.Config().ConnConfig.RuntimeParams["search_path"]
	if schema == "" {
		t.Fatal("pool gốc thiếu search_path")
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.ConnConfig.Tracer = tracer
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("mở pool có tracer: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// TestSessionStats5000ImagesOneQuery: buổi 5.000 ảnh phải cho số đúng, chỉ một
// truy vấn, và xong trong thời gian rộng rãi. Chỉ tiêu thời gian cố ý để rộng
// (5 giây cho một phép gom nhóm vài nghìn dòng) để CI chậm không đỏ vặt, còn bộ
// đếm truy vấn mới là thứ bắt lỗi N+1.
func TestSessionStats5000ImagesOneQuery(t *testing.T) {
	ctx := context.Background()
	base := newStore(t).(*pgStore)
	user := base.TestUserID(t)
	baseAt := time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC)
	sess, err := base.Store.CreateSession(ctx, user, "Buổi 5000 ảnh", "", baseAt)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// Seed thẳng trong một giao dịch để không đo thời gian của đường HTTP/batch.
	tx, err := base.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO images (id, session_id, client_id, filename, format, byte_size,
			captured_at, is_raw, revision, exif)
		SELECT gen_random_uuid(), $1, 'seed-' || g::text, 'DSC_' || g::text || '.NEF',
		       'NEF', 1024, $2::timestamptz + g * interval '1 second', true, g,
		       CASE WHEN g % 10 = 0 THEN '{}'::jsonb
		            ELSE jsonb_build_object(
		                'lens', CASE WHEN g % 3 = 0 THEN 'L50' ELSE 'L85' END,
		                'focal', CASE WHEN g % 3 = 0 THEN '50mm' ELSE '85mm' END,
		                'iso', CASE WHEN g % 2 = 0 THEN 400 ELSE 800 END,
		                'shutter', CASE WHEN g % 4 = 0 THEN '1/250' ELSE '1/500' END)
		       END
		FROM generate_series(1, 5000) AS g`, sess.ID, baseAt); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("seed ảnh: %v", err)
	}
	// Chỉ 1.000 ảnh đầu có chỉnh sửa: 250 ảnh bị loại, 142 ảnh gắn cờ, sao 0..5.
	if _, err := tx.Exec(ctx, `
		INSERT INTO image_edits (image_id, overrides, rating, flagged, rejected, tags, revision, updated_at)
		SELECT i.id, '{}'::jsonb, g % 6, (g % 7 = 0), (g % 4 = 0), '{}'::text[], g, now()
		FROM images i
		JOIN generate_series(1, 1000) AS g ON i.client_id = 'seed-' || g::text
		WHERE i.session_id = $1`, sess.ID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("seed chỉnh sửa: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	counter := &queryCounter{}
	traced := pg.NewStore(openTracedPool(t, base, counter), time.Now)
	began := time.Now()
	got, err := traced.SessionStats(ctx, sess.ID)
	elapsed := time.Since(began)
	if err != nil {
		t.Fatalf("SessionStats: %v", err)
	}
	t.Logf("thống kê 5.000 ảnh: %s, %d truy vấn", elapsed, counter.n)

	if counter.n != 1 {
		t.Errorf("số truy vấn = %d, muốn đúng 1 (SQL: %v)", counter.n, counter.sqls)
	}
	const budget = 5 * time.Second
	if elapsed > budget {
		t.Errorf("thống kê 5.000 ảnh mất %s, vượt trần %s", elapsed, budget)
	}

	if got.SessionID != sess.ID || got.Total != 5000 || got.Kept != 4750 ||
		got.Rejected != 250 || got.Flagged != 142 || got.KeepRate != 0.95 {
		t.Errorf("tổng quan = %d/%d/%d/%d/%v, muốn 5000/4750/250/142/0.95",
			got.Total, got.Kept, got.Rejected, got.Flagged, got.KeepRate)
	}
	wantMissing := protocol.MissingStats{NoEXIF: 500, Lens: 500, Focal: 500, ISO: 500, Shutter: 500}
	if got.Missing != wantMissing {
		t.Errorf("missing = %+v, muốn %+v", got.Missing, wantMissing)
	}

	wantHour := make([]protocol.StatBucket, 24)
	for i := range wantHour {
		wantHour[i] = protocol.StatBucket{Value: fmt.Sprintf("%02d", i)}
	}
	wantHour[0].Count = 3599
	wantHour[1].Count = 1401
	if !reflect.DeepEqual(got.ByHour, wantHour) {
		t.Errorf("byHour[0..2] = %+v, muốn 3599/1401/0", got.ByHour[:3])
	}

	wantRating := []protocol.StatBucket{
		{Value: "0", Count: 4166}, {Value: "1", Count: 167}, {Value: "2", Count: 167},
		{Value: "3", Count: 167}, {Value: "4", Count: 167}, {Value: "5", Count: 166},
	}
	if !reflect.DeepEqual(got.ByRating, wantRating) {
		t.Errorf("byRating = %+v, muốn %+v", got.ByRating, wantRating)
	}
	wantLens := []protocol.StatBucket{{Value: "L85", Count: 3000}, {Value: "L50", Count: 1500}}
	if !reflect.DeepEqual(got.ByLens, wantLens) {
		t.Errorf("byLens = %+v, muốn %+v", got.ByLens, wantLens)
	}
	wantFocal := []protocol.StatBucket{{Value: "85mm", Count: 3000}, {Value: "50mm", Count: 1500}}
	if !reflect.DeepEqual(got.ByFocal, wantFocal) {
		t.Errorf("byFocal = %+v, muốn %+v", got.ByFocal, wantFocal)
	}
	wantISO := []protocol.StatBucket{{Value: "800", Count: 2500}, {Value: "400", Count: 2000}}
	if !reflect.DeepEqual(got.ByISO, wantISO) {
		t.Errorf("byISO = %+v, muốn %+v", got.ByISO, wantISO)
	}
	wantShutter := []protocol.StatBucket{{Value: "1/500", Count: 3500}, {Value: "1/250", Count: 1000}}
	if !reflect.DeepEqual(got.ByShutter, wantShutter) {
		t.Errorf("byShutter = %+v, muốn %+v", got.ByShutter, wantShutter)
	}
}
