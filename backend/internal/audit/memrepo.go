package audit

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

// MemRepo giữ nhật ký trong bộ nhớ, cho test và chế độ chạy không có Postgres.
// Mất khi tiến trình dừng và không có trần kích thước — không dùng cho production.
// Chạy cùng bộ test tuân thủ với bản Postgres.
type MemRepo struct {
	mu     sync.RWMutex
	events []Event
}

func NewMemRepo() *MemRepo { return &MemRepo{} }

func cloneMetadata(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneEvent(ev Event) Event {
	ev.Metadata = cloneMetadata(ev.Metadata)
	return ev
}

func (m *MemRepo) Add(_ context.Context, ev Event) error {
	if ev.ID == "" {
		return errors.New("audit: thiếu id sự kiện")
	}
	ev = cloneEvent(ev)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, ev)
	return nil
}

func (m *MemRepo) List(_ context.Context, userID string, limit int, before *Cursor) ([]Event, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := []Event{}
	for _, ev := range m.events {
		if ev.UserID != userID {
			continue
		}
		// Chỉ giữ sự kiện CŨ HƠN con trỏ: before phải đứng trước ev.
		if before != nil && !newer(before.CreatedAt, before.ID, ev.CreatedAt, ev.ID) {
			continue
		}
		out = append(out, cloneEvent(ev))
	}
	sort.Slice(out, func(i, j int) bool {
		return newer(out[i].CreatedAt, out[i].ID, out[j].CreatedAt, out[j].ID)
	})
	if n := ClampLimit(limit); len(out) > n {
		out = out[:n]
	}
	return out, nil
}

// DeleteUser xoá nhật ký của tài khoản đã xoá, như ON DELETE CASCADE bản Postgres.
func (m *MemRepo) DeleteUser(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := make([]Event, 0, len(m.events))
	for _, ev := range m.events {
		if ev.UserID != userID {
			kept = append(kept, ev)
		}
	}
	m.events = kept
	return nil
}

// newer: a đứng TRƯỚC b trong danh sách mới-nhất-trước. Trùng giờ thì phân định
// bằng id để thứ tự là toàn phần và con trỏ phân trang không nhảy.
func newer(aAt time.Time, aID string, bAt time.Time, bID string) bool {
	if !aAt.Equal(bAt) {
		return aAt.After(bAt)
	}
	return aID > bID
}

var _ Repo = (*MemRepo)(nil)
