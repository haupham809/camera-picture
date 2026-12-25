// Package cullingtest là bộ test tuân thủ dùng chung cho mọi bản culling.Repo.
package cullingtest

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/culling"
)

// Fixture là một Repo rỗng cùng cách tạo id ảnh hợp lệ cho nó. Bản Postgres có khoá
// ngoại nên id phải trỏ tới ảnh có thật.
type Fixture struct {
	Repo     culling.Repo
	NewImage func(t *testing.T) string
}

const (
	lease       = time.Minute
	maxAttempts = 3
)

var t0 = time.Date(2026, 5, 2, 9, 0, 0, 0, time.UTC)

func task(id, print string) culling.Task {
	return culling.Task{ImageID: id, UserID: "nguoi-dung", StorageKey: "khoa/" + id, Fingerprint: print}
}

func Run(t *testing.T, newFixture func(t *testing.T) Fixture) {
	ctx := context.Background()

	enqueue := func(t *testing.T, r culling.Repo, now time.Time, want int, tasks ...culling.Task) {
		t.Helper()
		n, err := r.Enqueue(ctx, tasks, now)
		if err != nil || n != want {
			t.Fatalf("Enqueue = %d, %v; muốn %d", n, err, want)
		}
	}
	claim := func(t *testing.T, r culling.Repo, now time.Time) culling.Job {
		t.Helper()
		job, ok, err := r.Claim(ctx, now, lease, maxAttempts)
		if err != nil || !ok {
			t.Fatalf("Claim = %v, %v; muốn có việc", ok, err)
		}
		return job
	}
	claimNone := func(t *testing.T, r culling.Repo, now time.Time) {
		t.Helper()
		if job, ok, err := r.Claim(ctx, now, lease, maxAttempts); err != nil || ok {
			t.Fatalf("Claim = %+v, %v, %v; muốn không có việc", job, ok, err)
		}
	}
	finish := func(t *testing.T, r culling.Repo, job culling.Job, out culling.Outcome) {
		t.Helper()
		if err := r.Finish(ctx, job, out, t0); err != nil {
			t.Fatalf("Finish: %v", err)
		}
	}
	record := func(t *testing.T, r culling.Repo, id string) culling.Record {
		t.Helper()
		recs, err := r.Records(ctx, []string{id})
		if err != nil || len(recs) != 1 {
			t.Fatalf("Records = %+v, %v; muốn 1 bản ghi", recs, err)
		}
		return recs[0]
	}

	t.Run("vòng đời thành công giữ nguyên số đo", func(t *testing.T) {
		f := newFixture(t)
		id, other := f.NewImage(t), f.NewImage(t)
		want := task(id, "v1")
		enqueue(t, f.Repo, t0, 1, want)
		job := claim(t, f.Repo, t0)
		if job.Task != want || job.Attempt != 1 || job.LeaseToken == "" {
			t.Errorf("job = %+v", job)
		}
		if s := record(t, f.Repo, id).Status; s != culling.StatusRunning {
			t.Errorf("trạng thái %s", s)
		}
		claimNone(t, f.Repo, t0)

		// Băm dùng hết 64 bit: số thực trong JSON chỉ giữ được 53.
		m := culling.Metrics{Sharpness: 0.123456789, HasDetail: true, StdDev: 40, Noise: 1.5,
			Mean: 0.5, P95: 0.9, ClippedHighlights: 0.01, ClippedShadows: 0.02, Hash: math.MaxUint64 - 2}
		finish(t, f.Repo, job, culling.Outcome{Status: culling.StatusDone, Metrics: m})
		rec := record(t, f.Repo, id)
		if rec.Status != culling.StatusDone || rec.Metrics != m || rec.Fingerprint != "v1" {
			t.Errorf("bản ghi = %+v", rec)
		}
		if recs, err := f.Repo.Records(ctx, []string{other}); err != nil || len(recs) != 0 {
			t.Errorf("ảnh chưa xếp hàng: %+v, %v", recs, err)
		}
		claimNone(t, f.Repo, t0.Add(time.Hour))
	})

	t.Run("xếp hàng lại là vô hại", func(t *testing.T) {
		f := newFixture(t)
		id := f.NewImage(t)
		enqueue(t, f.Repo, t0, 1, task(id, "v1"))
		enqueue(t, f.Repo, t0, 0, task(id, "v1"))
		job := claim(t, f.Repo, t0)
		enqueue(t, f.Repo, t0, 0, task(id, "v1"))
		finish(t, f.Repo, job, culling.Outcome{Status: culling.StatusDone})
		enqueue(t, f.Repo, t0, 0, task(id, "v1"))
	})

	t.Run("nguồn đổi thì làm lại và bỏ kết quả đang chạy dở", func(t *testing.T) {
		f := newFixture(t)
		id := f.NewImage(t)
		enqueue(t, f.Repo, t0, 1, task(id, "v1"))
		old := claim(t, f.Repo, t0)
		enqueue(t, f.Repo, t0, 1, task(id, "v2"))
		err := f.Repo.Finish(ctx, old, culling.Outcome{Status: culling.StatusDone}, t0)
		if !errors.Is(err, culling.ErrLeaseLost) {
			t.Errorf("kết quả của preview cũ được nhận: %v", err)
		}
		job := claim(t, f.Repo, t0)
		if job.Fingerprint != "v2" || job.Attempt != 1 {
			t.Errorf("job = %+v", job)
		}
	})

	t.Run("worker chết thì việc quay lại, nhưng có giới hạn", func(t *testing.T) {
		f := newFixture(t)
		id := f.NewImage(t)
		enqueue(t, f.Repo, t0, 1, task(id, "v1"))
		first := claim(t, f.Repo, t0)
		claimNone(t, f.Repo, t0.Add(lease-time.Second))
		now := t0
		for want := 2; want <= maxAttempts; want++ {
			now = now.Add(lease)
			if job := claim(t, f.Repo, now); job.Attempt != want {
				t.Errorf("lần thử %d, muốn %d", job.Attempt, want)
			}
		}
		if err := f.Repo.Finish(ctx, first, culling.Outcome{Status: culling.StatusDone}, now); !errors.Is(err, culling.ErrLeaseLost) {
			t.Errorf("worker đã mất việc vẫn ghi được: %v", err)
		}
		claimNone(t, f.Repo, now.Add(lease))
		if rec := record(t, f.Repo, id); rec.Status != culling.StatusFailed || rec.Error != culling.AbandonedError {
			t.Errorf("bản ghi = %+v", rec)
		}
	})

	t.Run("thử lại đúng hẹn, hoàn lượt khi được yêu cầu", func(t *testing.T) {
		f := newFixture(t)
		id := f.NewImage(t)
		enqueue(t, f.Repo, t0, 1, task(id, "v1"))
		finish(t, f.Repo, claim(t, f.Repo, t0),
			culling.Outcome{Status: culling.StatusQueued, Error: "mạng", RetryAt: t0.Add(10 * time.Second)})
		claimNone(t, f.Repo, t0.Add(9*time.Second))
		job := claim(t, f.Repo, t0.Add(10*time.Second))
		if job.Attempt != 2 {
			t.Errorf("lần thử %d, muốn 2", job.Attempt)
		}
		finish(t, f.Repo, job, culling.Outcome{Status: culling.StatusQueued, RetryAt: t0, Refund: true})
		if job := claim(t, f.Repo, t0); job.Attempt != 2 {
			t.Errorf("sau khi hoàn lượt: lần thử %d, muốn 2", job.Attempt)
		}
	})

	t.Run("thất bại được làm lại khi yêu cầu, bỏ qua thì không", func(t *testing.T) {
		f := newFixture(t)
		bad, raw := f.NewImage(t), f.NewImage(t)
		enqueue(t, f.Repo, t0, 1, task(bad, "v1"))
		finish(t, f.Repo, claim(t, f.Repo, t0), culling.Outcome{Status: culling.StatusFailed, Error: "hỏng"})
		if rec := record(t, f.Repo, bad); rec.Error != "hỏng" {
			t.Errorf("bản ghi = %+v", rec)
		}
		enqueue(t, f.Repo, t0, 1, task(raw, "v1"))
		finish(t, f.Repo, claim(t, f.Repo, t0), culling.Outcome{Status: culling.StatusSkipped})
		enqueue(t, f.Repo, t0, 1, task(bad, "v1"), task(raw, "v1"))
		if job := claim(t, f.Repo, t0); job.ImageID != bad || job.Attempt != 1 {
			t.Errorf("job = %+v", job)
		}
	})

	t.Run("nhiều worker không nhận trùng việc", func(t *testing.T) {
		f := newFixture(t)
		const n = 24
		var tasks []culling.Task
		for range n {
			tasks = append(tasks, task(f.NewImage(t), "v1"))
		}
		enqueue(t, f.Repo, t0, n, tasks...)
		var mu sync.Mutex
		seen := map[string]int{}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				for {
					job, ok, err := f.Repo.Claim(ctx, t0, lease, maxAttempts)
					if err != nil {
						t.Error(err)
						return
					}
					if !ok {
						return
					}
					mu.Lock()
					seen[job.ImageID]++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if len(seen) != n || maxValue(seen) != 1 {
			t.Errorf("nhận %d ảnh, tối đa %d lần mỗi ảnh", len(seen), maxValue(seen))
		}
	})
}

func maxValue(m map[string]int) int {
	out := 0
	for _, v := range m {
		out = max(out, v)
	}
	return out
}
