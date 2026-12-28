package recipe

import (
	"context"
	"sort"
	"sync"
)

// MemRepo giữ công thức xuất trong bộ nhớ, cho test và chế độ chạy không có
// Postgres. Chạy cùng bộ test tuân thủ với bản Postgres.
type MemRepo struct {
	mu   sync.Mutex
	rows map[string]*memRow
}

type memRow struct {
	r Recipe
}

func NewMemRepo() *MemRepo { return &MemRepo{rows: map[string]*memRow{}} }

func cloneRecipe(r Recipe) Recipe {
	if r.WatermarkLogo != nil {
		l := *r.WatermarkLogo
		r.WatermarkLogo = &l
	}
	return r
}

func (m *MemRepo) List(_ context.Context, userID string) ([]Recipe, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Recipe{}
	for _, row := range m.rows {
		if row.r.UserID == userID {
			out = append(out, cloneRecipe(row.r))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (m *MemRepo) Get(_ context.Context, userID, id string) (Recipe, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[id]
	if !ok || row.r.UserID != userID {
		return Recipe{}, ErrNotFound
	}
	return cloneRecipe(row.r), nil
}

func (m *MemRepo) Create(_ context.Context, r Recipe, maxPerUser int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, row := range m.rows {
		if row.r.UserID == r.UserID {
			n++
		}
	}
	if n >= maxPerUser {
		return ErrLimit
	}
	m.rows[r.ID] = &memRow{r: cloneRecipe(r)}
	return nil
}

func (m *MemRepo) Update(_ context.Context, r Recipe) (Recipe, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[r.ID]
	if !ok || row.r.UserID != r.UserID {
		return Recipe{}, ErrNotFound
	}
	row.r.Name = r.Name
	row.r.LongEdge = r.LongEdge
	row.r.Quality = r.Quality
	row.r.Watermark = r.Watermark
	row.r.WatermarkLogo = nil
	if r.WatermarkLogo != nil {
		l := *r.WatermarkLogo
		row.r.WatermarkLogo = &l
	}
	row.r.FilenamePattern = r.FilenamePattern
	row.r.UpdatedAt = r.UpdatedAt
	return cloneRecipe(row.r), nil
}

func (m *MemRepo) Delete(_ context.Context, userID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	row, ok := m.rows[id]
	if !ok || row.r.UserID != userID {
		return ErrNotFound
	}
	delete(m.rows, id)
	return nil
}

// DeleteUser là phần của công thức xuất khi xoá tài khoản.
func (m *MemRepo) DeleteUser(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, row := range m.rows {
		if row.r.UserID == userID {
			delete(m.rows, id)
		}
	}
	return nil
}

var _ Repo = (*MemRepo)(nil)
