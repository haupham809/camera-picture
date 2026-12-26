package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/observe"
)

// Dựng server đúng như production dựng, với Postgres và MinIO thật, rồi hỏi /readyz và số đo.
func TestWireReadinessAndMetrics(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://camera:camera@127.0.0.1:5433/camera?sslmode=disable"
	}
	endpoint := os.Getenv("TEST_MINIO_ENDPOINT")
	if endpoint == "" {
		endpoint = "127.0.0.1:9100"
	}
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get("http://" + endpoint + "/minio/health/live")
	if err != nil {
		t.Skipf("không có MinIO tại %s (%v)", endpoint, err)
	}
	_ = resp.Body.Close()

	// Schema riêng: wire chạy cả worker, và worker sẽ giành việc của các gói test khác
	// đang dùng chung database.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Skipf("không có Postgres: %v", err)
	}
	schema := fmt.Sprintf("test_wire_%d", time.Now().UnixNano())
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE")
		_ = conn.Close(context.Background())
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()

	for k, v := range map[string]string{
		"DATABASE_URL": u.String(), "MINIO_ENDPOINT": endpoint, "MINIO_BUCKET": "test-wire",
		"MINIO_ACCESS_KEY": "devkey", "MINIO_SECRET_KEY": "devsecret123",
		"MINIO_PUBLIC_URL": "https://files.example.com", "PUBLIC_BASE_URL": "https://api.example.com",
		"CLIENT_IP_HEADER": "X-Real-IP", "STORAGE_SECRET_KEY": "", "GOOGLE_DRIVE_CLIENT_ID": "", "APPLE_ROOT_CERT_FILE": "",
	} {
		t.Setenv(k, v)
	}

	m := observe.NewMetrics()
	a, err := wire(ctx, slog.New(slog.DiscardHandler), m)
	defer a.cleanup()
	if err != nil {
		t.Fatal(err)
	}
	get := func(h http.Handler, path string) (int, string) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Body.String()
	}
	if code, body := get(a.handler, "/readyz"); code != 200 {
		t.Errorf("/readyz: %d %s", code, body)
	}
	_, out := get(m, "/metrics")
	for _, want := range []string{
		"hfoto_queue_scrape_ok 1\n",
		`hfoto_queue_jobs{queue="export",status="queued"} `,
		`hfoto_queue_oldest_seconds{queue="culling",status="running"} `,
		"hfoto_db_connections_max ",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("thiếu %q trong:\n%s", want, out)
		}
	}

	// Tắt phải xong nhanh: mọi worker, kể cả hai vòng dọn dẹp, đều nghe theo ctx.
	cancel()
	start := time.Now()
	a.cleanup()
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("dọn dẹp mất %v", d)
	}
	// Pool đã đóng: server phải nói là chưa sẵn sàng chứ không treo.
	_, out = get(m, "/metrics")
	if !strings.Contains(out, "hfoto_queue_scrape_ok 0\n") || strings.Contains(out, "hfoto_queue_jobs{") {
		t.Errorf("mất Postgres mà số đo vẫn báo hàng đợi:\n%s", out)
	}
}
