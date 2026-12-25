package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/protocol"
)

// Config là phụ thuộc và tham số của Worker. Giá trị 0 lấy mặc định.
type Config struct {
	Repo    Repo
	Lookup  Lookup
	Objects Objects
	// LUTs là nil thì ảnh có preset sẽ xuất HỎNG chứ không lặng lẽ bỏ LUT: bản giao
	// khách sai màu tệ hơn một thông báo lỗi.
	LUTs  LUTs
	Store StoreAsset
	Log   *slog.Logger

	// Workers giới hạn số ảnh kết xuất cùng lúc. Mỗi ảnh 45MP giữ khoảng 250–400MB
	// khi xuất nguyên cỡ, nên đây là giới hạn BỘ NHỚ trước khi là giới hạn CPU.
	Workers      int
	PollInterval time.Duration
	// StaleAfter: việc không có heartbeat lâu hơn mức này bị coi là bỏ rơi.
	StaleAfter  time.Duration
	JobTimeout  time.Duration
	MaxAttempts int
	RetryDelay  time.Duration
	// ShutdownGrace: thời gian chờ các việc đang dở khi tắt server.
	ShutdownGrace time.Duration
	Limits        Limits
}

// Worker lấy việc từ hàng đợi và kết xuất.
type Worker struct {
	cfg  Config
	wake chan struct{}
}

func NewWorker(cfg Config) *Worker {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&cfg.PollInterval, 2*time.Second)
	def(&cfg.StaleAfter, 2*time.Minute)
	def(&cfg.JobTimeout, 5*time.Minute)
	def(&cfg.RetryDelay, 10*time.Second)
	def(&cfg.ShutdownGrace, 20*time.Second)
	if cfg.Workers <= 0 {
		cfg.Workers = 2
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.Limits == (Limits{}) {
		cfg.Limits = DefaultLimits()
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Worker{cfg: cfg, wake: make(chan struct{}, cfg.Workers)}
}

// Wake báo có việc mới để không phải đợi hết chu kỳ thăm dò. Không bao giờ chặn.
func (w *Worker) Wake() {
	for {
		select {
		case w.wake <- struct{}{}:
		default:
			return
		}
	}
}

// Run chạy tới khi ctx bị huỷ, rồi chờ các việc đang dở tối đa ShutdownGrace. Việc
// chưa kịp xong được trả lại hàng đợi. Chỉ trả về khi mọi goroutine đã dừng, nên
// người gọi đóng pool cơ sở dữ liệu ngay sau đó là an toàn.
func (w *Worker) Run(ctx context.Context) {
	jobCtx, cancelJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelJobs()

	var wg sync.WaitGroup
	wg.Go(func() { w.recoverLoop(ctx) })
	for range w.cfg.Workers {
		wg.Go(func() { w.claimLoop(ctx, jobCtx) })
	}

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()

	<-ctx.Done()
	select {
	case <-done:
	case <-time.After(w.cfg.ShutdownGrace):
		cancelJobs()
		<-done
	}
}

func (w *Worker) recoverLoop(ctx context.Context) {
	for {
		n, err := w.cfg.Repo.RecoverStale(ctx, w.cfg.StaleAfter, w.cfg.MaxAttempts)
		if err != nil && ctx.Err() == nil {
			w.cfg.Log.Error("export: thu hồi việc bị bỏ rơi", "err", err)
		}
		if n > 0 {
			w.cfg.Log.Warn("export: đã thu hồi việc bị bỏ rơi", "count", n)
			w.Wake()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.cfg.StaleAfter / 2):
		}
	}
}

func (w *Worker) claimLoop(ctx, jobCtx context.Context) {
	for ctx.Err() == nil {
		job, ok, err := w.cfg.Repo.Claim(ctx)
		if err != nil && ctx.Err() == nil {
			w.cfg.Log.Error("export: lấy việc", "err", err)
		}
		if err == nil && ok {
			w.process(jobCtx, job)
			continue
		}
		select {
		case <-ctx.Done():
		case <-w.wake:
		case <-time.After(w.cfg.PollInterval):
		}
	}
}

// process chạy một việc và ghi lại kết cục của nó.
func (w *Worker) process(shutdownCtx context.Context, job Job) {
	log := w.cfg.Log.With("job", job.ID, "image", job.ImageID, "attempt", job.Attempts)

	ctx, cancel := context.WithTimeout(shutdownCtx, w.cfg.JobTimeout)
	ctx, abandon := context.WithCancelCause(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		w.heartbeat(ctx, job, abandon)
	}()

	result, err := w.renderSafely(ctx, job)
	lost := errors.Is(context.Cause(ctx), ErrLostClaim)
	abandon(nil)
	cancel()
	<-stopped
	if lost || errors.Is(err, ErrLostClaim) {
		log.Warn("export: việc đã được giao cho worker khác, bỏ kết quả")
		return
	}

	// Ghi kết cục bằng context riêng: nếu dùng context của việc thì đúng lúc hết
	// giờ hoặc tắt server là lúc không ghi được gì, và việc treo ở "đang chạy".
	endCtx, endCancel := context.WithTimeout(context.WithoutCancel(shutdownCtx), 10*time.Second)
	defer endCancel()

	var perm *permanentError
	switch {
	case err == nil:
		err = w.cfg.Repo.Complete(endCtx, job, result)
	case errors.As(err, &perm):
		log.Warn("export: không kết xuất được", "err", err)
		err = w.cfg.Repo.Fail(endCtx, job, perm.message)
	case shutdownCtx.Err() != nil:
		log.Info("export: server đang tắt, trả việc lại hàng đợi")
		err = w.cfg.Repo.Release(endCtx, job)
	case job.Attempts >= w.cfg.MaxAttempts:
		log.Error("export: hết lượt thử", "err", err)
		// Lỗi gốc chỉ vào log: nó có thể chứa địa chỉ nội bộ.
		err = w.cfg.Repo.Fail(endCtx, job, "kết xuất thất bại do lỗi máy chủ, hãy thử lại sau")
	default:
		// 1×, 4×, 16×...: đủ thưa để object storage kịp hồi lại.
		delay := w.cfg.RetryDelay << (2 * (job.Attempts - 1))
		log.Warn("export: lỗi tạm thời, sẽ thử lại", "err", err, "delay", delay)
		err = w.cfg.Repo.Retry(endCtx, job, delay)
	}
	if err != nil {
		log.Error("export: ghi trạng thái việc", "err", err)
	}
}

func (w *Worker) heartbeat(ctx context.Context, job Job, abandon context.CancelCauseFunc) {
	t := time.NewTicker(w.cfg.StaleAfter / 4)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := w.cfg.Repo.Heartbeat(ctx, job); errors.Is(err, ErrLostClaim) {
				abandon(ErrLostClaim)
				return
			}
		}
	}
}

// renderSafely biến panic thành lỗi của riêng việc đó. Bộ giải mã chạy trên file do
// người dùng gửi; một file lạ không được kéo sập cả API server.
func (w *Worker) renderSafely(ctx context.Context, job Job) (result json.RawMessage, err error) {
	defer func() {
		if p := recover(); p != nil {
			w.cfg.Log.Error("export: panic khi kết xuất", "job", job.ID, "panic", p, "stack", string(debug.Stack()))
			err = Permanent("không kết xuất được ảnh này", fmt.Errorf("panic: %v", p))
		}
	}()
	return w.render(ctx, job)
}

func (w *Worker) render(ctx context.Context, job Job) (json.RawMessage, error) {
	im, err := w.cfg.Lookup.Image(ctx, job.UserID, job.ImageID)
	if errors.Is(err, ErrNotFound) {
		return nil, Permanent("ảnh không còn tồn tại", err)
	}
	if err != nil {
		return nil, fmt.Errorf("đọc ảnh: %w", err)
	}
	tier, key, ok := im.Source()
	if !ok {
		return nil, Permanent(im.noSourceMessage(), nil)
	}

	opt := RenderOptions{
		Adjust:   adjust.FromOverrides(job.Payload.Overrides),
		LongEdge: job.Payload.LongEdge,
		Quality:  job.Payload.Quality,
	}
	if id := job.Payload.PresetID; id != "" && opt.Adjust.Amount > 0 {
		if w.cfg.LUTs == nil {
			return nil, Permanent("máy chủ chưa bật preset nên không kết xuất được ảnh này", nil)
		}
		hald, err := w.cfg.LUTs.HaldPNG(ctx, job.UserID, id)
		if errors.Is(err, ErrNotFound) {
			return nil, Permanent("preset của ảnh này đã bị xoá — hãy chọn preset khác rồi xuất lại", err)
		}
		if err != nil {
			return nil, fmt.Errorf("đọc preset: %w", err)
		}
		if opt.LUT, err = cubeFromHald(hald); err != nil {
			return nil, Permanent("preset của ảnh này bị hỏng", err)
		}
	}

	src, err := w.read(ctx, job.UserID, key)
	if err != nil {
		return nil, err
	}
	out, err := Render(ctx, src, opt, w.cfg.Limits)
	if err != nil {
		return nil, err
	}

	// Kiểm tra vé ngay trước khi ghi: key cố định theo ảnh, nên worker đã mất việc
	// mà vẫn ghi sẽ đè lên bản xuất mới hơn.
	if err := w.cfg.Repo.Heartbeat(ctx, job); err != nil {
		return nil, err
	}
	stored, err := w.cfg.Objects.Put(ctx, job.UserID, im.SessionID+"/"+im.ID+"/export.jpg", "image/jpeg", out.Data)
	if err != nil {
		return nil, fmt.Errorf("ghi bản xuất: %w", err)
	}
	size := int64(len(out.Data))
	if err := w.cfg.Store(ctx, Stored{
		UserID: job.UserID, ImageID: im.ID, Tier: protocol.TierExport,
		StorageKey: stored, ByteSize: size, Width: out.Width, Height: out.Height,
	}); err != nil {
		return nil, fmt.Errorf("ghi nhận bản xuất: %w", err)
	}
	return json.Marshal(Result{
		Tier: protocol.TierExport, Width: out.Width, Height: out.Height, ByteSize: size, SourceTier: tier,
	})
}

func (w *Worker) read(ctx context.Context, userID, key string) ([]byte, error) {
	rc, err := w.cfg.Objects.Open(ctx, userID, key)
	if errors.Is(err, ErrNotFound) {
		return nil, Permanent("không tìm thấy file nguồn trên máy chủ", err)
	}
	if err != nil {
		return nil, fmt.Errorf("mở file nguồn: %w", err)
	}
	defer rc.Close()
	// Đọc dư một byte để Render nhận ra file vượt giới hạn thay vì xử lý bản bị cắt.
	data, err := io.ReadAll(io.LimitReader(rc, w.cfg.Limits.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("đọc file nguồn: %w", err)
	}
	return data, nil
}
