package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/provenance"
)

// Config là phụ thuộc và tham số của Worker. Giá trị 0 lấy mặc định.
type Config struct {
	Repo    Repo
	Lookup  Lookup
	Objects Objects
	// LUTs là nil thì ảnh có preset sẽ xuất HỎNG chứ không lặng lẽ bỏ LUT: bản giao
	// khách sai màu tệ hơn một thông báo lỗi.
	LUTs LUTs
	// Delivery là nil thì bản xuất không nhúng thông tin giao ảnh (như trước).
	Delivery DeliveryProfiles
	// Logos là nil thì công thức có đóng logo sẽ hỏng với thông báo rõ, không lặng lẽ bỏ logo.
	Logos Logos
	// Provenance là khoá chữ ký nguồn gốc ảnh xuất; nil thì không ký ảnh nào.
	Provenance *provenance.Keyring
	Store      StoreAsset
	// PutVariant ghi bản của công thức xuất vào kho riêng của server (không nằm cạnh
	// ảnh nguồn trên Drive) và trả khoá đọc lại được bằng Objects.Open. nil thì
	// dùng Objects.Put như bản xuất thường.
	PutVariant func(ctx context.Context, userID, key string, data []byte) (string, error)
	Log        *slog.Logger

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
	out, tier, err := w.renderBest(ctx, job, im)
	if err != nil {
		return nil, err
	}

	// Kiểm tra vé ngay trước khi ghi: key cố định theo ảnh, nên worker đã mất việc
	// mà vẫn ghi sẽ đè lên bản xuất mới hơn.
	if err := w.cfg.Repo.Heartbeat(ctx, job); err != nil {
		return nil, err
	}
	if job.Payload.RunID != "" {
		// Bản của công thức xuất ghi khoá riêng theo id việc: nhiều công thức trên
		// cùng một ảnh không được đè lên nhau hay đè lên bản xuất thường của ảnh.
		key := im.SessionID + "/" + im.ID + "/recipe-" + job.ID + ".jpg"
		put := w.cfg.PutVariant
		if put == nil {
			put = func(ctx context.Context, userID, key string, data []byte) (string, error) {
				return w.cfg.Objects.Put(ctx, userID, key, "image/jpeg", data)
			}
		}
		stored, err := put(ctx, job.UserID, key, out.Data)
		if err != nil {
			return nil, fmt.Errorf("ghi bản công thức xuất: %w", err)
		}
		return json.Marshal(Result{
			Tier: protocol.TierExport, Width: out.Width, Height: out.Height,
			ByteSize: int64(len(out.Data)), SourceTier: tier, StorageKey: stored,
		})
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

// renderBest dựng từ nguồn nhiều pixel nhất, và trả nguồn đã dùng.
func (w *Worker) renderBest(ctx context.Context, job Job, im Image) (Rendered, protocol.AssetTier, error) {
	r := w.cfg.renderer()
	tier, key, hasJPEG := im.Source()
	// Seed hạt phim lấy từ id ảnh, cùng id bản xem trước trên máy dùng.
	p := job.Payload
	p.ImageID = job.ImageID
	p.SessionID = im.SessionID
	if p.WatermarkLogo == nil && p.WatermarkLogoConfig != nil {
		if w.cfg.Logos == nil {
			return Rendered{}, "", Permanent("máy chủ chưa bật logo đóng dấu cho công thức xuất", nil)
		}
		png, err := w.cfg.Logos.WatermarkLogo(ctx, job.UserID)
		if errors.Is(err, ErrNotFound) {
			return Rendered{}, "", Permanent("bạn chưa tải logo studio lên — hãy tải logo trước rồi xuất lại", nil)
		}
		if err != nil {
			return Rendered{}, "", fmt.Errorf("đọc logo đóng dấu: %w", err)
		}
		p.WatermarkLogo = &Logo{
			PNG: png, Position: p.WatermarkLogoConfig.Position,
			Scale: p.WatermarkLogoConfig.Scale, Opacity: p.WatermarkLogoConfig.Opacity,
		}
	}

	if raw := im.rawOriginal(); raw != "" {
		var beat int64
		if hasJPEG {
			var err error
			if beat, err = r.pixels(ctx, job.UserID, key); err != nil {
				return Rendered{}, "", err
			}
		}
		out, err := r.renderEmbedded(ctx, job.UserID, raw, im.Format, beat, p)
		var perm *permanentError
		switch {
		case err == nil:
			return out, SourceEmbedded, nil
		case errors.Is(err, errNotLarger):
		case hasJPEG && errors.As(err, &perm):
			// File RAW lạ hay hỏng không được làm mất bản xuất mà preview vẫn dựng được.
			w.cfg.Log.Warn("export: không dùng được JPEG nhúng, lùi về "+string(tier),
				"job", job.ID, "image", im.ID, "err", err)
		default:
			return Rendered{}, "", err
		}
	}
	if !hasJPEG {
		return Rendered{}, "", Permanent(im.noSourceMessage(), nil)
	}
	out, err := r.Render(ctx, job.UserID, key, p)
	return out, tier, err
}

func (c Config) renderer() Renderer {
	return Renderer{Objects: c.Objects, LUTs: c.LUTs, Limits: c.Limits, Delivery: c.Delivery, Provenance: c.Provenance}
}
