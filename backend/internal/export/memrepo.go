package export

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

// MemRepo là hàng đợi trong bộ nhớ, cho test và cho bản chạy thử không có Postgres.
//
// Việc trong này mất khi tiến trình dừng. Chạy cùng bộ test tuân thủ với PGRepo.
type MemRepo struct {
	mu   sync.Mutex
	now  func() time.Time
	jobs []*memJob // theo thứ tự tạo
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

func (j *memJob) unfinished() bool { return j.Status == StatusQueued || j.Status == StatusRunning }

func (m *MemRepo) Enqueue(_ context.Context, jobs []Job) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	added := make([]*memJob, 0, len(jobs))
	out := make([]string, 0, len(jobs))
	for _, j := range jobs {
		raw, err := json.Marshal(j.Payload)
		if err != nil {
			return nil, err
		}
		if last := m.latestUnfinished(j.ImageID); last != nil && last.Status == StatusQueued &&
			bytes.Equal(last.payload, raw) {
			out = append(out, last.ID)
			continue
		}
		now := m.now()
		n := &memJob{Job: j, payload: raw, runAfter: now, updated: now}
		n.ID, n.Kind, n.Status, n.CreatedAt = ids.New(), Kind, StatusQueued, now
		// Đi qua JSON như bản Postgres, để kiểu số trong overrides giống nhau và
		// người gọi sửa map sau đó không làm đổi việc đã xếp hàng.
		n.Payload = Payload{}
		if err := json.Unmarshal(raw, &n.Payload); err != nil {
			return nil, err
		}
		added = append(added, n)
		out = append(out, n.ID)
	}
	m.jobs = append(m.jobs, added...)
	return out, nil
}

func (m *MemRepo) latestUnfinished(imageID string) *memJob {
	for i := len(m.jobs) - 1; i >= 0; i-- {
		if j := m.jobs[i]; j.ImageID == imageID && j.unfinished() {
			return j
		}
	}
	return nil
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

func (m *MemRepo) RunJobs(_ context.Context, userID, runID string) ([]Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Job{}
	if runID == "" {
		return out, nil
	}
	for _, j := range m.jobs {
		if j.UserID == userID && j.Payload.RunID == runID {
			out = append(out, j.Job)
		}
	}
	return out, nil
}

func (m *MemRepo) Claim(context.Context) (Job, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	busy := map[string]bool{} // ảnh còn việc cũ hơn chưa xong
	for _, j := range m.jobs {
		if !j.unfinished() {
			continue
		}
		if j.Status == StatusQueued && !busy[j.ImageID] && !j.runAfter.After(now) {
			j.Status = StatusRunning
			j.Attempts++
			j.updated = now
			return j.Job, true, nil
		}
		busy[j.ImageID] = true
	}
	return Job{}, false, nil
}

// held chạy fn trên việc nếu vé của người gọi còn khớp.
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
