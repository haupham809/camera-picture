package pg_test

import (
	"context"
	"slices"
	"testing"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/audit/audittest"
	"github.com/hauph/camera/backend/internal/migrate"
	"github.com/hauph/camera/backend/internal/store/pg"
)

func TestAuditConformance(t *testing.T) {
	audittest.Run(t, func(t *testing.T) (audit.Repo, func() string) {
		s := newStore(t).(*pgStore)
		return pg.NewAuditRepo(s.pool), func() string { return s.TestUserID(t) }
	})
}

func TestAuditMigration(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*pgStore)
	applied, err := migrate.Applied(ctx, s.pool)
	if err != nil || !slices.Contains(applied, "0018_audit_log") {
		t.Fatalf("migration 0018 chưa áp dụng: %v, %v", applied, err)
	}
	// Xoá người dùng thì nhật ký đi theo, không để lại dữ liệu mồ côi.
	u := s.TestUserID(t)
	r := pg.NewAuditRepo(s.pool)
	if err := r.Add(ctx, audit.Event{
		ID: "00000000-0000-7000-8000-000000000001", UserID: u, Action: audit.ActionSignIn,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, u); err != nil {
		t.Fatal(err)
	}
	got, err := r.List(ctx, u, 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("nhật ký còn sau khi xoá người dùng: %+v", got)
	}
}
