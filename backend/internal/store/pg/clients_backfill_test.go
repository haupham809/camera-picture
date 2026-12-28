package pg_test

import (
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/migrations"
)

// TestClientsMigrationBackfillsWithoutMergingNames: tên khách cũ được chuyển thành
// khách, nhưng hai buổi cùng ghi một tên KHÔNG được gộp làm một người. Hai buổi
// trùng tên rất có thể là hai người khác nhau, và gộp sai thì xoá/sửa một khách
// ảnh hưởng nhầm người kia.
func TestClientsMigrationBackfillsWithoutMergingNames(t *testing.T) {
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(dsn())
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("tb%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Skipf("không kết nối được Postgres: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("không có Postgres: %v", err)
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		pool.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(c, "DROP SCHEMA "+schema+" CASCADE")
		pool.Close()
	})

	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var migration string
	for _, name := range names {
		body, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "0046_clients.sql" {
			migration = string(body)
			continue
		}
		if name > "0046_clients.sql" {
			continue
		}
		if _, err := pool.Exec(ctx, string(body)); err != nil {
			t.Fatalf("chạy %s: %v", name, err)
		}
	}
	if migration == "" {
		t.Fatal("không thấy 0046_clients.sql")
	}

	u1, u2 := ids.New(), ids.New()
	for _, u := range []string{u1, u2} {
		if _, err := pool.Exec(ctx, `INSERT INTO users (id, email) VALUES ($1, $2)`, u, u+"@example.test"); err != nil {
			t.Fatal(err)
		}
	}
	sessions := []struct {
		id, user, clientName string
		hasName              bool
	}{
		{ids.New(), u1, "  Chị Lan  ", true},
		{ids.New(), u1, "Chị Lan", true},
		{ids.New(), u1, "   ", true},
		{ids.New(), u1, "", false},
		{ids.New(), u2, "Chị Lan", true},
	}
	for _, s := range sessions {
		var cname any
		if s.hasName {
			cname = s.clientName
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO sessions (id, user_id, name, client_name, started_at)
			VALUES ($1, $2, 'Buổi', $3, now())`, s.id, s.user, cname); err != nil {
			t.Fatalf("dữ liệu cũ: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, migration); err != nil {
		t.Fatalf("chạy 0046_clients.sql: %v", err)
	}

	type row struct {
		clientID, clientName, userID string
	}
	linked := map[string]row{}
	rows, err := pool.Query(ctx, `
		SELECT s.id::text, COALESCE(s.client_id::text, ''), COALESCE(c.name, ''), COALESCE(c.user_id::text, '')
		FROM sessions s LEFT JOIN clients c ON c.id = s.client_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var sid string
		var r row
		if err := rows.Scan(&sid, &r.clientID, &r.clientName, &r.userID); err != nil {
			t.Fatal(err)
		}
		linked[sid] = r
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	seenClients := map[string]string{}
	for _, s := range sessions {
		r := linked[s.id]
		trimmed := strings.TrimSpace(s.clientName)
		if trimmed == "" {
			if r.clientID != "" {
				t.Errorf("buổi không có tên khách lại được gắn khách %s", r.clientID)
			}
			continue
		}
		if r.clientID == "" || r.clientName != trimmed {
			t.Errorf("buổi %q chưa chuyển thành khách đúng tên: %+v", s.clientName, r)
			continue
		}
		if r.userID != s.user {
			t.Errorf("khách thuộc sai chủ: %s != %s", r.userID, s.user)
		}
		if prev, dup := seenClients[r.clientID]; dup {
			t.Errorf("hai buổi (%s, %s) bị gộp vào cùng khách %s", prev, s.id, r.clientID)
		}
		seenClients[r.clientID] = s.id
	}
	if len(seenClients) != 3 {
		t.Errorf("tạo %d khách, muốn đúng 3 (mỗi buổi có tên một khách riêng)", len(seenClients))
	}
	var total int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM clients`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Errorf("bảng clients có %d dòng, muốn 3", total)
	}
}
