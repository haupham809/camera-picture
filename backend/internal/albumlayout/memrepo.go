package albumlayout

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

// MemRepo là hàng đợi trong bộ nhớ cho test và bản chạy thử không có Postgres.
type MemRepo struct {
	mu   sync.Mutex
	now  func() time.Time
	jobs []*memJob
}

type memJob struct {
	Job
	payload  []byte
	runAfter time.Time
	updated  time.Time
}

func NewMemRepo(now func() time.Time) *MemRepo {
	if now == nil {
		now = time.Now
	}
	return &MemRepo{now: now}
}

func (m *MemRepo) Enqueue(_ context.Context, j Job) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := json.Marshal(j.Payload)
	if err != nil {
		return "", err
	}
	now := m.now()
	n := &memJob{Job: j, payload: raw, runAfter: now, updated: now}
	n.ID, n.Kind, n.Status, n.CreatedAt = ids.New(), Kind, StatusQueued, now
	n.Payload = Payload{}
	if err := json.Unmarshal(raw, &n.Payload); err != nil {
		return "", err
	}
	m.jobs = append(m.jobs, n)
	return n.ID, nil
}

func (m *MemRepo) Get(_ context.Context, userID, id string) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.jobs {
		if j.ID == id && j.UserID == userID {
			return j.Job, nil
		}
	}
	return Job{}, ErrNotFound
}

func (m *MemRepo) Claim(context.Context) (Job, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	for _, j := range m.jobs {
		if j.Status == StatusQueued && !j.runAfter.After(now) {
			j.Status = StatusRunning
			j.Attempts++
			j.updated = now
			return j.Job, true, nil
		}
	}
	return Job{}, false, nil
}

func (m *MemRepo) held(j Job, fn func(*memJob)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, have := range m.jobs {
		if have.ID == j.ID && have.Status == StatusRunning && have.Attempts == j.Attempts {
			fn(have)
			have.updated = m.now()
			return nil
		}
	}
	return ErrLostClaim
}

func (m *MemRepo) Heartbeat(_ context.Context, j Job) error { return m.held(j, func(*memJob) {}) }

func (m *MemRepo) Complete(_ context.Context, j Job, result json.RawMessage) error {
	return m.held(j, func(h *memJob) { h.Status, h.Result, h.Error = StatusDone, result, "" })
}

func (m *MemRepo) Fail(_ context.Context, j Job, message string) error {
	return m.held(j, func(h *memJob) { h.Status, h.Error = StatusFailed, message })
}

func (m *MemRepo) Retry(_ context.Context, j Job, delay time.Duration) error {
	return m.held(j, func(h *memJob) { h.Status, h.runAfter = StatusQueued, m.now().Add(delay) })
}

func (m *MemRepo) Release(_ context.Context, j Job) error {
	return m.held(j, func(h *memJob) {
		h.Status, h.runAfter = StatusQueued, m.now()
		h.Attempts--
	})
}

func (m *MemRepo) RecoverStale(_ context.Context, olderThan time.Duration, maxAttempts int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	n := 0
	for _, j := range m.jobs {
		if j.Status != StatusRunning || now.Sub(j.updated) < olderThan {
			continue
		}
		n++
		j.updated = now
		if j.Attempts >= maxAttempts {
			j.Status, j.Error = StatusFailed, staleMessage
		} else {
			j.Status, j.runAfter = StatusQueued, now
		}
	}
	return n, nil
}
