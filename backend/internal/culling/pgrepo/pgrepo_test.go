package pgrepo_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/culling"
	"github.com/hauph/camera/backend/internal/culling/cullingtest"
	"github.com/hauph/camera/backend/internal/culling/pgrepo"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/migrate"
	"github.com/hauph/camera/backend/internal/protocol"
)

type db struct {
	*pgxpool.Pool
	user, session string
}

func newDB(t *testing.T) *db {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("thiếu TEST_DATABASE_URL — bỏ qua test tích hợp Postgres")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	// Mỗi test một schema riêng, như internal/store/pg.
	schema := fmt.Sprintf("t%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		pool.Close()
		t.Fatalf("tạo schema: %v", err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(c, "DROP SCHEMA "+schema+" CASCADE")
		pool.Close()
	})
	if err := migrate.Run(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	d := &db{Pool: pool, user: ids.New(), session: ids.New()}
	d.exec(t, `INSERT INTO users (id, email) VALUES ($1, $2)`, d.user, d.user+"@example.test")
	d.exec(t, `INSERT INTO sessions (id, user_id, name, started_at) VALUES ($1, $2, 'Lễ cưới', now())`, d.session, d.user)
	return d
}

func (d *db) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := d.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func (d *db) newImage(t *testing.T) string {
	t.Helper()
	id := ids.New()
	d.exec(t, `INSERT INTO images (id, session_id, client_id, filename, format, byte_size, captured_at, is_raw, revision)
		VALUES ($1, $2, $3, 'DSC.NEF', 'NEF', 1, now(), true, 1)`, id, d.session, id)
	return id
}

// putAsset ghi asset đúng kiểu ConfirmAsset của internal/store/pg.
func (d *db) putAsset(t *testing.T, image, tier, key string) {
	t.Helper()
	d.exec(t, `INSERT INTO image_assets (image_id, tier, storage_key, byte_size) VALUES ($1, $2, $3, 100)
		ON CONFLICT (image_id, tier) DO UPDATE SET storage_key = EXCLUDED.storage_key`, image, tier, key)
}

func TestConformance(t *testing.T) {
	cullingtest.Run(t, func(t *testing.T) cullingtest.Fixture {
		d := newDB(t)
		return cullingtest.Fixture{Repo: pgrepo.New(d.Pool), NewImage: d.newImage}
	})
}

func TestEnqueueIgnoresDeletedAndMissingImages(t *testing.T) {
	d := newDB(t)
	deleted := d.newImage(t)
	d.exec(t, `UPDATE images SET deleted_at = now() WHERE id = $1`, deleted)
	n, err := pgrepo.New(d.Pool).Enqueue(context.Background(), []culling.Task{
		{ImageID: deleted, Fingerprint: "v"}, {ImageID: ids.New(), Fingerprint: "v"},
		{ImageID: d.newImage(t), Fingerprint: "v"},
	}, time.Now())
	if err != nil || n != 1 {
		t.Errorf("Enqueue = %d, %v; muốn 1", n, err)
	}
}

func TestSource(t *testing.T) {
	d := newDB(t)
	ctx := context.Background()
	src := pgrepo.NewSource(d.Pool)

	if owner, err := src.SessionOwner(ctx, d.session); err != nil || owner != d.user {
		t.Errorf("chủ %q, %v", owner, err)
	}
	for _, id := range []string{ids.New(), "khong-phai-uuid", ""} {
		if _, err := src.SessionOwner(ctx, id); !errors.Is(err, culling.ErrNotFound) {
			t.Errorf("%q: lỗi %v", id, err)
		}
	}

	bare, full, deleted := d.newImage(t), d.newImage(t), d.newImage(t)
	d.exec(t, `UPDATE images SET deleted_at = now() WHERE id = $1`, deleted)
	d.exec(t, `UPDATE images SET camera_ref = 'Z8-123' WHERE id = $1`, full)
	d.putAsset(t, full, "preview", "p")
	d.putAsset(t, full, "original", "o")

	read := func() map[string]culling.Image {
		images, err := src.SessionImages(ctx, d.session)
		if err != nil || len(images) != 2 {
			t.Fatalf("ảnh %+v, %v", images, err)
		}
		return map[string]culling.Image{images[0].ID: images[0], images[1].ID: images[1]}
	}
	before := read()
	if len(before[bare].Assets) != 0 || len(before[full].Assets) != 2 || before[full].CameraID != "Z8-123" {
		t.Errorf("ảnh %+v", before)
	}

	// Ghi đè preview bằng đúng khoá và kích thước cũ: chỉ phiên bản của preview đổi.
	d.putAsset(t, full, "preview", "p")
	after := read()
	if after[full].Assets[protocol.TierPreview].Version == before[full].Assets[protocol.TierPreview].Version {
		t.Error("ghi đè preview không đổi phiên bản")
	}
	if after[full].Assets[protocol.TierOriginal] != before[full].Assets[protocol.TierOriginal] {
		t.Error("ghi preview làm đổi phiên bản của bản gốc")
	}
}

type objects []byte

func (o objects) Open(context.Context, string, string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(o)), nil
}

// Chạy trọn đường trên Postgres thật, và khẳng định lời hứa quan trọng nhất: chỉnh
// sửa của người dùng không bị đụng tới.
func TestServiceNeverTouchesEdits(t *testing.T) {
	d := newDB(t)
	a, b := d.newImage(t), d.newImage(t)
	d.putAsset(t, a, "preview", "a")
	d.putAsset(t, b, "preview", "b")
	d.exec(t, `INSERT INTO image_edits (image_id, rating, flagged, rejected, revision) VALUES ($1, 5, true, false, 7)`, a)
	snapshot := func() (s string) {
		if err := d.QueryRow(context.Background(), `
			SELECT (SELECT json_agg(e) FROM image_edits e)::text ||
			       (SELECT json_agg(i ORDER BY id) FROM images i)::text ||
			       (SELECT json_agg(s) FROM sessions s)::text`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := snapshot()

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 200, 200)), nil); err != nil {
		t.Fatal(err)
	}
	svc := culling.NewService(pgrepo.New(d.Pool), pgrepo.NewSource(d.Pool), objects(buf.Bytes()), nil,
		culling.Config{PollInterval: 5 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { svc.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	if n, err := svc.Analyze(ctx, d.user, d.session); err != nil || n != 2 {
		t.Fatalf("Analyze = %d, %v", n, err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		rep, err := svc.Report(ctx, d.user, d.session)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Status.Done == 2 {
			if len(rep.Groups) != 1 || len(rep.Groups[0].ImageIDs) != 2 {
				t.Errorf("nhóm %+v", rep.Groups)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("hết giờ: %+v", rep)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if after := snapshot(); after != before {
		t.Errorf("dữ liệu người dùng bị đổi:\n%s\n%s", before, after)
	}
}
