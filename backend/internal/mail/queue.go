package mail

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// ErrQueueFull: hàng đợi đầy hoặc đang tắt; người gọi thử lại sau được.
var ErrQueueFull = errors.New("hàng đợi gửi thư đã đầy")

type Sender interface {
	Send(ctx context.Context, m Message) error
}

// Prepare dựng thư ngay trước khi gửi. Trả nil là không có gì để gửi.
//
// Mọi việc phụ thuộc "email này có tài khoản không" nằm ở ĐÂY, ngoài request: làm trong
// request thì thời gian phản hồi trả lời thay cho câu "nếu email tồn tại…".
type Prepare func(ctx context.Context) (*Message, error)

const (
	queueSize    = 256
	queueWorkers = 4
)

// retryDelays ngắn vì mã chỉ sống 15 phút và người dùng đang chờ trước màn hình.
var retryDelays = []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second}

type job struct {
	kind    string
	prepare Prepare
}

// Queue gửi thư ở nền. Nằm trong RAM: tiến trình chết là mất thư đang chờ, và người dùng
// bấm gửi lại. Lưu xuống cơ sở dữ liệu thì phải lưu cả mã dạng thô.
type Queue struct {
	sender Sender
	log    *slog.Logger
	delays []time.Duration

	mu     sync.Mutex
	closed bool
	jobs   chan job

	ctx      context.Context
	cancel   context.CancelFunc
	stopping chan struct{}
	wg       sync.WaitGroup
}

func NewQueue(sender Sender, log *slog.Logger) *Queue {
	return newQueue(sender, log, queueSize, queueWorkers, retryDelays)
}

func newQueue(sender Sender, log *slog.Logger, size, workers int, delays []time.Duration) *Queue {
	q := &Queue{sender: sender, log: log, delays: delays, jobs: make(chan job, size), stopping: make(chan struct{})}
	q.ctx, q.cancel = context.WithCancel(context.Background())
	for range workers {
		q.wg.Add(1)
		go func() {
			defer q.wg.Done()
			for j := range q.jobs {
				q.process(j)
			}
		}()
	}
	return q
}

// Enqueue không bao giờ chờ. kind chỉ để ghi log; đừng đưa địa chỉ hay mã vào đó.
func (q *Queue) Enqueue(kind string, p Prepare) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.closed {
		select {
		case q.jobs <- job{kind, p}:
			return nil
		default:
		}
	}
	q.log.Warn("hàng đợi gửi thư đầy, bỏ một thư", "kind", kind)
	return ErrQueueFull
}

func (q *Queue) process(j job) {
	var msg *Message
	for attempt := 0; ; attempt++ {
		err := q.try(j, &msg)
		if err == nil {
			return
		}
		if IsPermanent(err) || attempt >= len(q.delays) || q.ctx.Err() != nil {
			q.log.Error("không gửi được thư", "kind", j.kind, "attempts", attempt+1, "err", err)
			return
		}
		q.log.Warn("gửi thư hỏng, sẽ thử lại", "kind", j.kind, "attempt", attempt+1, "err", err)
		t := time.NewTimer(q.delays[attempt])
		select {
		case <-t.C:
		case <-q.stopping:
			// Đang tắt: thử thêm ngay thay vì ngồi đợi hết giờ rồi bỏ.
			t.Stop()
		}
	}
}

// try giữ lại thư đã dựng: dựng lại là sinh mã mới và vô hiệu mã có thể đã tới nơi.
func (q *Queue) try(j job, msg **Message) (err error) {
	defer func() {
		// Một lá thư hỏng không được kéo sập cả server. Không ghi giá trị panic: nó có
		// thể chứa nội dung thư.
		if recover() != nil {
			err = &SendError{Stage: "dựng thư", Permanent: true, detail: "panic"}
		}
	}()
	if *msg == nil {
		m, err := j.prepare(q.ctx)
		if err != nil {
			return err
		}
		if m == nil {
			return nil
		}
		*msg = m
	}
	return q.sender.Send(q.ctx, **msg)
}

// Shutdown ngừng nhận thư mới và gửi nốt phần đang chờ cho tới khi ctx hết hạn.
func (q *Queue) Shutdown(ctx context.Context) error {
	q.mu.Lock()
	if !q.closed {
		q.closed = true
		close(q.jobs)
		close(q.stopping)
	}
	q.mu.Unlock()

	done := make(chan struct{})
	go func() { q.wg.Wait(); close(done) }()
	defer q.cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		// Huỷ rồi vẫn ĐỢI worker dừng: người gọi sắp đóng pool Postgres mà prepare đang dùng.
		q.cancel()
		<-done
		return ctx.Err()
	}
}
