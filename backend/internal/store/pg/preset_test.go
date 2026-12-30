package pg_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/migrate"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/preset/presettest"
	"github.com/hauph/camera/backend/internal/store/pg"
)

func TestPresetConformance(t *testing.T) {
	f := func(t *testing.T) (preset.Repo, func() string) {
		s := newStore(t).(*pgStore)
		return pg.NewPresetRepo(s.pool), func() string { return s.TestUserID(t) }
	}
	presettest.Run(t, f)
	presettest.RunStudio(t, f)
}

// TestPresetMigration: file 0003 phải được go:embed nhặt, và dòng có từ trước
// migration (không có PNG) phải thành "không tìm thấy" chứ không phải ảnh rỗng.
func TestPresetMigration(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*pgStore)
	applied, err := migrate.Applied(ctx, s.pool)
	if err != nil || !slices.Contains(applied, "0003_preset_lut") {
		t.Fatalf("migration 0003 chưa áp dụng: %v, %v", applied, err)
	}

	u, id := s.TestUserID(t), ids.New()
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO presets (id, user_id, name, version, body) VALUES ($1, $2, 'cũ', 1, '{}')`,
		id, u); err != nil {
		t.Fatal(err)
	}
	r := pg.NewPresetRepo(s.pool)
	if _, err := r.LUT(ctx, u, id); !errors.Is(err, preset.ErrNotFound) {
		t.Errorf("LUT = %v", err)
	}
	if _, err := r.LUTTag(ctx, u, id); !errors.Is(err, preset.ErrNotFound) {
		t.Errorf("LUTTag = %v", err)
	}
}

// TestPresetBodyCarriesVersion giữ quy ước của migration 0001: phiên bản nằm trong
// chính JSON và khớp với cột.
func TestPresetBodyCarriesVersion(t *testing.T) {
	ctx := context.Background()
	s := newStore(t).(*pgStore)
	now := time.Now().UTC()
	p := preset.Preset{ID: ids.New(), UserID: s.TestUserID(t), Name: "x", Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := pg.NewPresetRepo(s.pool).Create(ctx, p, preset.LUT{PNG: []byte{1}, SHA256: "a"}, 1); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	var col int
	if err := s.pool.QueryRow(ctx, `SELECT body, version FROM presets WHERE id = $1`, p.ID).Scan(&raw, &col); err != nil {
		t.Fatal(err)
	}
	var body struct{ Version int }
	if err := json.Unmarshal(raw, &body); err != nil || body.Version != col || col != 1 {
		t.Errorf("body = %s, cột version = %d, %v", raw, col, err)
	}
}
