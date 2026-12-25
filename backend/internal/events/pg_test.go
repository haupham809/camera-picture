package events_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/events/eventstest"
	"github.com/hauph/camera/backend/internal/ids"
)

const defaultDSN = "postgres://camera:camera@127.0.0.1:5433/camera?sslmode=disable"

func newPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = defaultDSN
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("phân tích DSN: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("không có Postgres — bỏ qua test tích hợp (%v)", err)
	}
	return pool
}

func TestNotifyFollowsTheTransaction(t *testing.T) {
	ctx := context.Background()
	writer, sid := newPool(t), ids.New()
	sub := eventstest.Watch(t, newPool(t).Config().ConnConfig, sid)

	send := func(rev int64) (commit, rollback func()) {
		tx, err := writer.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := events.Notify(ctx, tx, events.Event{Kind: events.KindRevision, SessionID: sid, Revision: rev}); err != nil {
			t.Fatal(err)
		}
		must := func(err error) {
			if err != nil {
				t.Fatal(err)
			}
		}
		return func() { must(tx.Commit(ctx)) }, func() { must(tx.Rollback(ctx)) }
	}

	_, rollback := send(1)
	rollback()
	commit, _ := send(2)
	eventstest.Quiet(t, sub)
	commit()
	if p := eventstest.Next(t, sub); p.Revision != 2 {
		t.Errorf("nhận %+v, muốn revision 2", p)
	}
}

func TestListenReconnectsAndResyncs(t *testing.T) {
	ctx := context.Background()
	admin, sid := newPool(t), ids.New()
	cfg := newPool(t).Config().ConnConfig
	cfg.RuntimeParams["application_name"] = sid
	sub := eventstest.Watch(t, cfg, sid)

	tag, err := admin.Exec(ctx,
		`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = $1`, sid)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("phải có đúng MỘT kết nối nghe: %v %v", tag, err)
	}
	if p := eventstest.Next(t, sub); !p.Resync {
		t.Fatalf("nối lại xong phải nhắc kiểm tra lại từ đầu: %+v", p)
	}
	if _, err := admin.Exec(ctx, `SELECT pg_notify('hfoto_events', $1)`, "rác"); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `SELECT pg_notify('hfoto_events', $1)`,
		`{"kind":"job","session":"`+sid+`"}`); err != nil {
		t.Fatal(err)
	}
	if p := eventstest.Next(t, sub); !p.Job {
		t.Errorf("sau khi nối lại: %+v", p)
	}
}
