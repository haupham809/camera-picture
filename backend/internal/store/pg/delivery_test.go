package pg_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/delivery/deliverytest"
	"github.com/hauph/camera/backend/internal/migrate"
	"github.com/hauph/camera/backend/internal/store/pg"
)

func TestDeliveryConformance(t *testing.T) {
	deliverytest.Run(t, func(t *testing.T) (delivery.Repo, func() string) {
		s := newStore(t).(*pgStore)
		return pg.NewDeliveryRepo(s.pool), func() string { return s.TestUserID(t) }
	})
}

func TestDeliveryMigration(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*pgStore)
	applied, err := migrate.Applied(ctx, s.pool)
	if err != nil || !slices.Contains(applied, "0014_export_metadata") {
		t.Fatalf("migration 0014 chưa áp dụng: %v, %v", applied, err)
	}
	// Xoá người dùng thì hồ sơ đi theo, không để lại dữ liệu mồ côi.
	u := s.TestUserID(t)
	r := pg.NewDeliveryRepo(s.pool)
	if err := r.Put(ctx, u, delivery.Profile{Creator: "Tạm"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, u); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(ctx, u); !errors.Is(err, delivery.ErrNotFound) {
		t.Errorf("hồ sơ còn sau khi xoá người dùng: %v", err)
	}
}
