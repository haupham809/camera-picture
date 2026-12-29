package albumlayout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/migrate"
)

func newPGPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://camera:camera@127.0.0.1:5433/camera?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("t%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Skipf("không kết nối được Postgres — bỏ qua (%v)", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("không có Postgres — bỏ qua test tích hợp (%v)", err)
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		pool.Close()
	})
	if err := migrate.Run(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return pool
}

func TestPGRepoQueueLifecycle(t *testing.T) {
	pool := newPGPool(t)
	ctx := context.Background()
	repo := NewPGRepo(pool)
	user, other, sess := ids.New(), ids.New(), ids.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO sessions (id, user_id, name, started_at) VALUES ($1, $2, 'Cưới', now())`, sess, user); err != nil {
		t.Fatal(err)
	}
	cfg := cfgOf(t, Spec{Size: "30x30", PerPage: 2, Cover: true})
	payload := Payload{Config: cfg, Items: []Item{{ImageID: ids.New(), Filename: "a.jpg", Aspect: 1.5}}}
	id, err := repo.Enqueue(ctx, Job{UserID: user, SessionID: sess, Payload: payload})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	job, err := repo.Get(ctx, user, id)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if job.Status != StatusQueued || job.Kind != Kind || job.SessionID != sess || job.SessionName != "Cưới" ||
		job.Payload.Config.Size != "30x30" || !job.Payload.Config.Cover || len(job.Payload.Items) != 1 {
		t.Fatalf("job sai: %+v", job)
	}
	if _, err := repo.Get(ctx, other, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("người khác đọc được: %v", err)
	}
	if _, err := repo.Enqueue(ctx, Job{UserID: user, SessionID: ids.New(), Payload: payload}); !errors.Is(err, ErrNotFound) {
		t.Errorf("session lạ: %v", err)
	}

	claimed, ok, err := repo.Claim(ctx)
	if err != nil || !ok || claimed.ID != id || claimed.Attempts != 1 || claimed.Status != StatusRunning {
		t.Fatalf("Claim: %+v %v %v", claimed, ok, err)
	}
	if err := repo.Heartbeat(ctx, claimed); err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	res, _ := json.Marshal(Result{StorageKey: "k", ByteSize: 3, PageCount: 1, PhysicalPages: 1})
	if err := repo.Complete(ctx, claimed, res); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	done, err := repo.Get(ctx, user, id)
	if err != nil || done.Status != StatusDone || !json.Valid(done.Result) || done.Attempts != 1 {
		t.Fatalf("done: %+v %v", done, err)
	}
	if _, ok, err := repo.Claim(ctx); err != nil || ok {
		t.Errorf("claim lại sau khi xong: %v %v", ok, err)
	}
	// Vé cũ không ghi được nữa.
	if err := repo.Fail(ctx, claimed, "x"); !errors.Is(err, ErrLostClaim) {
		t.Errorf("vé cũ: %v", err)
	}

	// Việc bỏ rơi: quá StaleAfter thì trả về hàng đợi; hết lượt thì hỏng.
	id2, err := repo.Enqueue(ctx, Job{UserID: user, SessionID: sess, Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	c2, ok, err := repo.Claim(ctx)
	if err != nil || !ok || c2.ID != id2 {
		t.Fatalf("Claim 2: %+v %v %v", c2, ok, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET updated_at = now() - interval '5 minutes' WHERE id = $1`, id2); err != nil {
		t.Fatal(err)
	}
	n, err := repo.RecoverStale(ctx, time.Minute, 3)
	if err != nil || n != 1 {
		t.Fatalf("RecoverStale: %d %v", n, err)
	}
	if j, _ := repo.Get(ctx, user, id2); j.Status != StatusQueued || j.Attempts != 1 {
		t.Errorf("sau thu hồi: %+v", j)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET status = 'running', attempts = 3, updated_at = now() - interval '5 minutes' WHERE id = $1`, id2); err != nil {
		t.Fatal(err)
	}
	n, err = repo.RecoverStale(ctx, time.Minute, 3)
	if err != nil || n != 1 {
		t.Fatalf("RecoverStale hết lượt: %d %v", n, err)
	}
	if j, _ := repo.Get(ctx, user, id2); j.Status != StatusFailed || j.Error == "" {
		t.Errorf("hết lượt: %+v", j)
	}
}
