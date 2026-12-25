// Package eventstest giúp các package có bản Postgres kiểm rằng chúng thật sự gửi lời
// nhắc, qua một kết nối khác với kết nối đã ghi.
package eventstest

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/ids"
)

// Watch dựng một "tiến trình" riêng đang nghe Postgres, và chỉ trả về khi nó đã nghe.
func Watch(t *testing.T, cfg *pgx.ConnConfig, sessionID string) *events.Sub {
	t.Helper()
	hub := events.NewHub()
	sub, err := hub.Subscribe(ids.New(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		events.Listen(ctx, cfg, hub, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	t.Cleanup(func() { cancel(); <-stopped })
	// Nghe được rồi thì Listen luôn gọi Resync một lần.
	if p := Next(t, sub); !p.Resync {
		t.Fatalf("lời nhắc đầu tiên phải là resync: %+v", p)
	}
	return sub
}

// Next chờ lời nhắc kế tiếp.
func Next(t *testing.T, sub *events.Sub) events.Pending {
	t.Helper()
	select {
	case <-sub.Wake():
		return sub.Take()
	case <-time.After(10 * time.Second):
		t.Fatal("không nhận được lời nhắc nào")
		return events.Pending{}
	}
}

// Quiet khẳng định không có lời nhắc nào tới.
func Quiet(t *testing.T, sub *events.Sub) {
	t.Helper()
	select {
	case <-sub.Wake():
		t.Fatalf("có lời nhắc không mong đợi: %+v", sub.Take())
	case <-time.After(200 * time.Millisecond):
	}
}
