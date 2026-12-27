package delivery

import (
	"context"
	"sync"
)

// MemRepo giữ hồ sơ giao ảnh trong bộ nhớ, cho test và chế độ chạy không có
// Postgres. Mất khi tiến trình dừng. Chạy cùng bộ test tuân thủ với bản Postgres.
type MemRepo struct {
	mu     sync.RWMutex
	byUser map[string]Profile
}

func NewMemRepo() *MemRepo { return &MemRepo{byUser: map[string]Profile{}} }

func (m *MemRepo) Get(_ context.Context, userID string) (Profile, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.byUser[userID]
	if !ok {
		return Profile{}, ErrNotFound
	}
	return p, nil
}

func (m *MemRepo) Put(_ context.Context, userID string, p Profile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.byUser[userID] = p
	return nil
}

// DeleteUser là phần của hồ sơ giao ảnh khi xoá tài khoản.
func (m *MemRepo) DeleteUser(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.byUser, userID)
	return nil
}

var _ Repo = (*MemRepo)(nil)
