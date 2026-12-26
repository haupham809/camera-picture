package observe

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Check là một thứ server không làm việc được nếu thiếu.
type Check struct {
	Name string
	Run  func(context.Context) error
}

const (
	readyTimeout = 2 * time.Second
	// readyTTL giữ kết quả: /readyz mở công khai, không được để ai đó gọi dồn dập mà
	// thành truy vấn dồn dập vào Postgres và kho file.
	readyTTL = 5 * time.Second
)

// Readiness trả lời /readyz: 200 khi mọi phụ thuộc trả lời, 503 khi không.
//
// Tách khỏi /healthz: Postgres chết thì khởi động lại API không giúp gì, chỉ làm mất
// những request đang chạy.
type Readiness struct {
	checks       []Check
	timeout, ttl time.Duration
	log          *slog.Logger
	draining     atomic.Bool

	mu     sync.Mutex
	at     time.Time
	ready  bool
	failed map[string]bool
}

func NewReadiness(log *slog.Logger, checks ...Check) *Readiness {
	return &Readiness{checks: checks, timeout: readyTimeout, ttl: readyTTL, log: log, failed: map[string]bool{}}
}

// Drain báo server đang tắt, để bên cân bằng tải thôi gửi request mới.
func (r *Readiness) Drain() { r.draining.Store(true) }

func (r *Readiness) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	// Không nói thứ nào hỏng: người ngoài đọc được trang này. Chi tiết nằm trong log.
	if r.draining.Load() || !r.check() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("unavailable"))
		return
	}
	_, _ = w.Write([]byte("ready"))
}

// check giữ khoá suốt lượt hỏi: người tới sau chờ dùng chung kết quả thay vì hỏi thêm.
func (r *Readiness) check() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.at.IsZero() && time.Since(r.at) < r.ttl {
		return r.ready
	}

	// Không dùng context của request: người gọi bỏ đi giữa chừng sẽ để lại kết quả
	// "hỏng" cho tất cả những người sau.
	ctx, cancel := context.WithTimeout(context.Background(), r.timeout)
	defer cancel()
	results := make([]chan error, len(r.checks))
	for i, c := range r.checks {
		results[i] = make(chan error, 1)
		go func() { results[i] <- c.Run(ctx) }()
	}
	r.ready = true
	for i, c := range r.checks {
		var err error
		select {
		case err = <-results[i]:
		case <-ctx.Done():
			err = ctx.Err()
		}
		if err != nil {
			r.ready = false
		}
		// Chỉ ghi lúc đổi trạng thái, nếu không mỗi 5 giây một dòng.
		if bad := err != nil; bad != r.failed[c.Name] {
			r.failed[c.Name] = bad
			if bad {
				r.log.Error("phụ thuộc không trả lời", "check", c.Name, "err", err)
			} else {
				r.log.Info("phụ thuộc đã trở lại", "check", c.Name)
			}
		}
	}
	r.at = time.Now()
	return r.ready
}
