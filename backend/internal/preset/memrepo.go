package preset

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemRepo giữ preset trong bộ nhớ, cho test và chế độ chạy không có Postgres.
type MemRepo struct {
	mu   sync.Mutex
	rows map[string]*memRow
}

type memRow struct {
	p       Preset
	lut     LUT
	deleted bool
}

func NewMemRepo() *MemRepo {
	return &MemRepo{rows: map[string]*memRow{}}
}

func (m *MemRepo) List(_ context.Context, userID string) ([]Preset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Preset{}
	for _, r := range m.rows {
		if r.p.UserID == userID && !r.deleted {
			out = append(out, r.p)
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

func (m *MemRepo) Create(_ context.Context, p Preset, l LUT, maxPerUser int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.rows {
		if r.p.UserID == p.UserID && !r.deleted {
			n++
		}
	}
	if n >= maxPerUser {
		return ErrLimit
	}
	m.rows[p.ID] = &memRow{p: p, lut: l}
	return nil
}

// live trả dòng chưa xoá của đúng người dùng. Gọi khi đang giữ khoá.
func (m *MemRepo) live(userID, id string) (*memRow, error) {
	r, ok := m.rows[id]
	if !ok || r.p.UserID != userID || r.deleted {
		return nil, ErrNotFound
	}
	return r, nil
}

func (m *MemRepo) Rename(_ context.Context, userID, id, name string, at time.Time) (Preset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(userID, id)
	if err != nil {
		return Preset{}, err
	}
	r.p.Name, r.p.UpdatedAt = name, at
	return r.p, nil
}

func (m *MemRepo) Delete(_ context.Context, userID, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(userID, id)
	if err != nil {
		return err
	}
	r.deleted, r.p.UpdatedAt = true, at
	return nil
}

func (m *MemRepo) LUTTag(ctx context.Context, userID, id string) (string, error) {
	l, err := m.LUT(ctx, userID, id)
	return l.SHA256, err
}

func (m *MemRepo) LUT(_ context.Context, userID, id string) (LUT, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(userID, id)
	if err != nil {
		return LUT{}, err
	}
	if r.p.Basic != nil {
		return LUT{}, ErrNoLUT
	}
	return r.lut, nil
}

func (m *MemRepo) Owns(_ context.Context, userID, id string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[id]
	return ok && r.p.UserID == userID, nil
}

// DeleteUser là phần của preset khi xoá tài khoản.
func (m *MemRepo) DeleteUser(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, r := range m.rows {
		if r.p.UserID == userID {
			delete(m.rows, id)
		}
	}
	return nil
}

var _ Repo = (*MemRepo)(nil)
