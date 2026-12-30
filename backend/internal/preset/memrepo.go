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
	return m.list(userID, ScopePersonal), nil
}

func (m *MemRepo) ListStudio(_ context.Context, ownerID string) ([]Preset, error) {
	return m.list(ownerID, ScopeStudio), nil
}

func (m *MemRepo) list(ownerID string, scope Scope) []Preset {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Preset{}
	for _, r := range m.rows {
		if r.p.UserID == ownerID && !r.deleted && r.p.Scope == scope {
			out = append(out, r.p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (m *MemRepo) Create(_ context.Context, p Preset, l LUT, maxPerUser int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p.Scope = ScopePersonal
	if m.countLocked(p.UserID, ScopePersonal) >= maxPerUser {
		return ErrLimit
	}
	m.rows[p.ID] = &memRow{p: p, lut: l}
	return nil
}

func (m *MemRepo) CreateStudio(_ context.Context, p Preset, l LUT, maxCount int, maxBytes int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.countLocked(p.UserID, ScopeStudio) >= maxCount {
		return ErrLimit
	}
	if m.bytesLocked(p.UserID, "")+int64(len(l.PNG)) > maxBytes {
		return ErrLimit
	}
	p.Scope = ScopeStudio
	m.rows[p.ID] = &memRow{p: p, lut: l}
	return nil
}

func (m *MemRepo) countLocked(ownerID string, scope Scope) int {
	n := 0
	for _, r := range m.rows {
		if r.p.UserID == ownerID && !r.deleted && r.p.Scope == scope {
			n++
		}
	}
	return n
}

// bytesLocked cộng dung lượng PNG LUT của các preset studio còn sống, bỏ qua skipID.
func (m *MemRepo) bytesLocked(ownerID, skipID string) int64 {
	var n int64
	for id, r := range m.rows {
		if id != skipID && r.p.UserID == ownerID && !r.deleted && r.p.Scope == ScopeStudio {
			n += int64(len(r.lut.PNG))
		}
	}
	return n
}

// live trả dòng chưa xoá của đúng người dùng. Gọi khi đang giữ khoá.
func (m *MemRepo) live(userID, id string, scopes ...Scope) (*memRow, error) {
	r, ok := m.rows[id]
	if !ok || r.p.UserID != userID || r.deleted {
		return nil, ErrNotFound
	}
	for _, s := range scopes {
		if r.p.Scope == s {
			return r, nil
		}
	}
	if len(scopes) > 0 {
		return nil, ErrNotFound
	}
	return r, nil
}

func (m *MemRepo) Rename(_ context.Context, userID, id, name string, at time.Time) (Preset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(userID, id, ScopePersonal)
	if err != nil {
		return Preset{}, err
	}
	r.p.Name, r.p.UpdatedAt = name, at
	return r.p, nil
}

func (m *MemRepo) UpdateStudio(_ context.Context, ownerID, id, name string, p Preset, l LUT, replace bool, maxBytes int64, at time.Time) (Preset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(ownerID, id, ScopeStudio)
	if err != nil {
		return Preset{}, err
	}
	if replace && m.bytesLocked(ownerID, id)+int64(len(l.PNG)) > maxBytes {
		return Preset{}, ErrLimit
	}
	r.p.Name = name
	if replace {
		r.p.Version = p.Version
		r.p.Basic = p.Basic
		r.p.ToneCurve = p.ToneCurve
		r.p.ToneCurveRed = p.ToneCurveRed
		r.p.ToneCurveGreen = p.ToneCurveGreen
		r.p.ToneCurveBlue = p.ToneCurveBlue
		r.lut = l
	}
	r.p.UpdatedAt = at
	return r.p, nil
}

func (m *MemRepo) Delete(_ context.Context, userID, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(userID, id, ScopePersonal)
	if err != nil {
		return err
	}
	r.deleted, r.p.UpdatedAt = true, at
	return nil
}

func (m *MemRepo) DeleteStudio(_ context.Context, ownerID, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(ownerID, id, ScopeStudio)
	if err != nil {
		return err
	}
	r.deleted, r.p.UpdatedAt = true, at
	return nil
}

func (m *MemRepo) Publish(_ context.Context, ownerID, id string, at time.Time, maxCount int, maxBytes int64) (Preset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(ownerID, id)
	if err != nil {
		return Preset{}, err
	}
	if r.p.Scope == ScopeStudio {
		return r.p, nil
	}
	if m.countLocked(ownerID, ScopeStudio) >= maxCount ||
		m.bytesLocked(ownerID, "")+int64(len(r.lut.PNG)) > maxBytes {
		return Preset{}, ErrLimit
	}
	r.p.Scope, r.p.UpdatedAt = ScopeStudio, at
	return r.p, nil
}

func (m *MemRepo) Unpublish(_ context.Context, ownerID, id string, at time.Time) (Preset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(ownerID, id)
	if err != nil {
		return Preset{}, err
	}
	if r.p.Scope == ScopePersonal {
		return r.p, nil
	}
	r.p.Scope, r.p.UpdatedAt = ScopePersonal, at
	return r.p, nil
}

func (m *MemRepo) LUTTag(ctx context.Context, userID, id string) (string, error) {
	l, err := m.LUT(ctx, userID, id)
	return l.SHA256, err
}

func (m *MemRepo) LUT(_ context.Context, userID, id string) (LUT, error) {
	return m.lut(userID, id, nil)
}

func (m *MemRepo) LUTStudioTag(ctx context.Context, ownerID, id string) (string, error) {
	l, err := m.LUTStudio(ctx, ownerID, id)
	return l.SHA256, err
}

func (m *MemRepo) LUTStudio(_ context.Context, ownerID, id string) (LUT, error) {
	return m.lut(ownerID, id, []Scope{ScopeStudio})
}

func (m *MemRepo) lut(userID, id string, scopes []Scope) (LUT, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.live(userID, id, scopes...)
	if err != nil {
		return LUT{}, err
	}
	if r.p.IsLook() {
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
