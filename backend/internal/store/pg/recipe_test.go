package pg_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
	"github.com/hauph/camera/backend/internal/migrate"
	"github.com/hauph/camera/backend/internal/recipe"
	"github.com/hauph/camera/backend/internal/recipe/recipetest"
	"github.com/hauph/camera/backend/internal/store/pg"
)

func TestRecipeConformance(t *testing.T) {
	recipetest.Run(t, func(t *testing.T) (recipe.Repo, func() string) {
		s := newStore(t).(*pgStore)
		return pg.NewRecipeRepo(s.pool), func() string { return s.TestUserID(t) }
	})
}

// TestRecipeMigration: migration 0039 phải được go:embed nhặt và logo lưu/đọc
// nguyên vẹn qua cột jsonb (NULL khi không có logo).
func TestRecipeMigration(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*pgStore)
	applied, err := migrate.Applied(ctx, s.pool)
	if err != nil || !slices.Contains(applied, "0039_export_recipes") {
		t.Fatalf("migration 0039 chưa áp dụng: %v, %v", applied, err)
	}

	u, id := s.TestUserID(t), ids.New()
	now := time.Now().UTC().Truncate(time.Microsecond)
	logo := &recipe.LogoOptions{Position: watermark.PosTopRight, Scale: 0.3, Opacity: 0.6}
	repo := pg.NewRecipeRepo(s.pool)
	p := recipe.Recipe{ID: id, UserID: u, Name: "Bản in", LongEdge: 3000, Quality: 95,
		Watermark: "© Studio", WatermarkLogo: logo, FilenamePattern: "{goc}-{so}",
		CreatedAt: now, UpdatedAt: now}
	if err := repo.Create(ctx, p, 10); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, u, id)
	if err != nil || got.WatermarkLogo == nil || *got.WatermarkLogo != *logo {
		t.Errorf("logo qua jsonb = %+v, %v", got.WatermarkLogo, err)
	}
	noLogo := p
	noLogo.ID, noLogo.WatermarkLogo = ids.New(), nil
	if err := repo.Create(ctx, noLogo, 10); err != nil {
		t.Fatal(err)
	}
	got2, err := repo.Get(ctx, u, noLogo.ID)
	if err != nil || got2.WatermarkLogo != nil {
		t.Errorf("logo nil = %+v, %v", got2.WatermarkLogo, err)
	}
	if _, err := repo.Get(ctx, s.TestUserID(t), id); !errors.Is(err, recipe.ErrNotFound) {
		t.Errorf("người khác đọc được: %v", err)
	}
}
