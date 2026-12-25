package culling

import (
	"context"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

// MemRepo là Repo trong bộ nhớ, cho test và chế độ chạy không có Postgres.
type MemRepo struct {
	mu   sync.Mutex
	rows map[string]*memRow
	seq  int
}

type memRow struct {
	task       Task
	rec        Record
	attempts   int
	notBefore  time.Time
	leaseToken string
	leaseUntil time.Time
	seq        int
}

func NewMemRepo() *MemRepo { return &MemRepo{rows: map[string]*memRow{}} }

func (r *MemRepo) Enqueue(_ context.Context, tasks []Task, now time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, t := range tasks {
		if old := r.rows[t.ImageID]; old != nil &&
			old.rec.Fingerprint == t.Fingerprint && old.rec.Status != StatusFailed {
			continue
		}
		r.seq++
		r.rows[t.ImageID] = &memRow{
			task:      t,
			rec:       Record{ImageID: t.ImageID, Fingerprint: t.Fingerprint, Status: StatusQueued},
			notBefore: now,
			seq:       r.seq,
		}
		n++
	}
	return n, nil
}

func (r *MemRepo) Claim(_ context.Context, now time.Time, lease time.Duration, maxAttempts int) (Job, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var next *memRow
	for _, row := range r.rows {
		switch {
		case row.rec.Status == StatusQueued && !row.notBefore.After(now):
		case row.rec.Status == StatusRunning && !row.leaseUntil.After(now):
			if row.attempts >= maxAttempts {
				row.rec.Status, row.rec.Error, row.leaseToken = StatusFailed, AbandonedError, ""
				continue
			}
		default:
			continue
		}
		if next == nil || row.notBefore.Before(next.notBefore) ||
			(row.notBefore.Equal(next.notBefore) && row.seq < next.seq) {
			next = row
		}
	}
	if next == nil {
		return Job{}, false, nil
	}
	next.rec.Status = StatusRunning
	next.attempts++
	next.leaseToken = ids.New()
	next.leaseUntil = now.Add(lease)
	return Job{Task: next.task, LeaseToken: next.leaseToken, Attempt: next.attempts}, true, nil
}

func (r *MemRepo) Finish(_ context.Context, job Job, out Outcome, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	row := r.rows[job.ImageID]
	if row == nil || row.rec.Status != StatusRunning || row.leaseToken != job.LeaseToken {
		return ErrLeaseLost
	}
	row.leaseToken = ""
	row.rec.Status, row.rec.Error, row.rec.Metrics = out.Status, out.Error, out.Metrics
	if out.Status == StatusQueued {
		row.notBefore = out.RetryAt
	}
	if out.Refund {
		row.attempts--
	}
	return nil
}

func (r *MemRepo) Records(_ context.Context, imageIDs []string) ([]Record, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Record{}
	for _, id := range imageIDs {
		if row := r.rows[id]; row != nil {
			out = append(out, row.rec)
		}
	}
	return out, nil
}

var _ Repo = (*MemRepo)(nil)
