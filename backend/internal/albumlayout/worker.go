package albumlayout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"runtime/debug"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/imaging/geometry"
)

// MaxPDFBytes chặn một album khổng lồ giữ bộ nhớ và kho file suốt nhiều giờ.
const MaxPDFBytes = 512 << 20

// RenderFunc kết xuất một ảnh nguồn tại key thành JPEG đã chỉnh màu và cắt.
type RenderFunc func(ctx context.Context, userID, key string, p export.Payload) (export.Rendered, error)

// WorkerConfig là phụ thuộc và tham số của Worker. Giá trị 0 lấy mặc định.
type WorkerConfig struct {
	Repo   Repo
	Lookup export.Lookup
	Render RenderFunc
	// Put ghi PDF vào kho managed và trả khoá đọc lại được. Bên gọi tự lên lịch
	// xoá sau TTL (24 giờ như file tạm của công thức xuất).
	Put func(ctx context.Context, userID, key string, data []byte) (string, error)
	Log *slog.Logger

	Workers       int
	PollInterval  time.Duration
	StaleAfter    time.Duration
	JobTimeout    time.Duration
	RetryDelay    time.Duration
	ShutdownGrace time.Duration
	MaxAttempts   int
}

// Worker lấy việc dàn trang từ hàng đợi và dựng PDF.
type Worker struct {
	cfg  WorkerConfig
	wake chan struct{}
}

func NewWorker(cfg WorkerConfig) *Worker {
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&cfg.PollInterval, 2*time.Second)
	def(&cfg.StaleAfter, 2*time.Minute)
	def(&cfg.JobTimeout, 10*time.Minute)
	def(&cfg.RetryDelay, 10*time.Second)
	def(&cfg.ShutdownGrace, 20*time.Second)
	if cfg.Workers <= 0 {
		cfg.Workers = 1 // mỗi album có thể giữ hàng trăm MB ảnh đã giải mã
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Worker{cfg: cfg, wake: make(chan struct{}, cfg.Workers)}
}

// Wake báo có việc mới. Không bao giờ chặn.
func (w *Worker) Wake() {
	for {
		select {
		case w.wake <- struct{}{}:
		default:
			return
		}
	}
}

// Run chạy tới khi ctx bị huỷ, rồi chờ việc đang dở tối đa ShutdownGrace.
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
			w.cfg.Log.Error("albumlayout: thu hồi việc bị bỏ rơi", "err", err)
		}
		if n > 0 {
			w.cfg.Log.Warn("albumlayout: đã thu hồi việc bị bỏ rơi", "count", n)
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
			w.cfg.Log.Error("albumlayout: lấy việc", "err", err)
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

func (w *Worker) process(shutdownCtx context.Context, job Job) {
	log := w.cfg.Log.With("job", job.ID, "session", job.SessionID, "attempt", job.Attempts)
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
		log.Warn("albumlayout: việc đã được giao cho worker khác, bỏ kết quả")
		return
	}

	endCtx, endCancel := context.WithTimeout(context.WithoutCancel(shutdownCtx), 10*time.Second)
	defer endCancel()
	switch {
	case err == nil:
		err = w.cfg.Repo.Complete(endCtx, job, result)
	case export.IsPermanent(err):
		log.Warn("albumlayout: không dàn trang được", "err", err)
		msg, _ := export.PermanentMessage(err)
		err = w.cfg.Repo.Fail(endCtx, job, msg)
	case shutdownCtx.Err() != nil:
		log.Info("albumlayout: server đang tắt, trả việc lại hàng đợi")
		err = w.cfg.Repo.Release(endCtx, job)
	case job.Attempts >= w.cfg.MaxAttempts:
		log.Error("albumlayout: hết lượt thử", "err", err)
		err = w.cfg.Repo.Fail(endCtx, job, "dàn trang thất bại do lỗi máy chủ, hãy thử lại sau")
	default:
		delay := w.cfg.RetryDelay << (2 * (job.Attempts - 1))
		log.Warn("albumlayout: lỗi tạm thời, sẽ thử lại", "err", err, "delay", delay)
		err = w.cfg.Repo.Retry(endCtx, job, delay)
	}
	if err != nil {
		log.Error("albumlayout: ghi trạng thái việc", "err", err)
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

func (w *Worker) renderSafely(ctx context.Context, job Job) (result json.RawMessage, err error) {
	defer func() {
		if p := recover(); p != nil {
			w.cfg.Log.Error("albumlayout: panic khi dàn trang", "job", job.ID, "panic", p, "stack", string(debug.Stack()))
			err = export.Permanent("không dàn trang được album này", fmt.Errorf("panic: %v", p))
		}
	}()
	return w.render(ctx, job)
}

// frameCrop ghép crop sẵn có của ảnh với phần cắt giữa-cạnh để vừa đúng tỉ lệ
// khung in. Crop cũ là hình học của người dùng nên phải giữ nguyên, chỉ thu thêm.
func frameCrop(base geometry.Crop, aspect, frameAspect float64) geometry.Crop {
	if aspect <= 0 || math.IsNaN(aspect) {
		aspect = DefaultPhotoRatio
	}
	if frameAspect <= 0 || math.IsNaN(frameAspect) {
		frameAspect = aspect
	}
	cx, cy, cw, ch := 0.0, 0.0, 1.0, 1.0
	if aspect > frameAspect {
		cw = frameAspect / aspect
		cx = (1 - cw) / 2
	} else if frameAspect > aspect {
		ch = aspect / frameAspect
		cy = (1 - ch) / 2
	}
	return geometry.Crop{
		X:     base.X + cx*base.W,
		Y:     base.Y + cy*base.H,
		W:     base.W * cw,
		H:     base.H * ch,
		Angle: base.Angle,
	}.Clean()
}

func cloneOverrides(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

func (w *Worker) render(ctx context.Context, job Job) (json.RawMessage, error) {
	cfg := job.Payload.Config
	items := job.Payload.Items
	photos := make([]Item, len(items))
	for i, it := range items {
		photos[i] = Item{
			ImageID: it.ImageID, Filename: it.Filename, CapturedAt: it.CapturedAt,
			Rating: it.Rating, Flagged: it.Flagged, Rejected: it.Rejected,
			Aspect: it.Aspect, Missing: it.Missing, MissingCode: it.MissingCode,
			MissingReason: it.MissingReason, PresetID: it.PresetID, Overrides: it.Overrides,
		}
	}
	layout, err := Plan(cfg, photos)
	if err != nil {
		return nil, export.Permanent(err.Error(), err)
	}
	byID := make(map[string]Item, len(items))
	for _, it := range items {
		byID[it.ImageID] = it
	}
	missing := append([]Missing{}, layout.Missing...)
	missingIDs := make(map[string]bool, len(missing))
	for _, m := range missing {
		missingIDs[m.ImageID] = true
	}
	runtimeMissing := map[string]bool{}
	addMissing := func(it Item, code, reason string, page int) {
		if missingIDs[it.ImageID] {
			return
		}
		missingIDs[it.ImageID] = true
		runtimeMissing[it.ImageID] = true
		missing = append(missing, Missing{
			ImageID: it.ImageID, Filename: it.Filename, Code: code, Reason: reason,
		})
	}

	doc := Doc{BleedMm: cfg.BleedMm}
	for _, page := range layout.Pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dp := DocPage{WidthMm: page.WidthMm, HeightMm: page.HeightMm}
		for _, slot := range page.Slots {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			it := byID[slot.PhotoID]
			if slot.Missing {
				dp.Slots = append(dp.Slots, DocSlot{Frame: slot.Frame, Label: slot.Filename})
				continue
			}
			im, err := w.cfg.Lookup.Image(ctx, job.UserID, slot.PhotoID)
			if errors.Is(err, export.ErrNotFound) {
				addMissing(it, MissingNotFound, "ảnh không còn tồn tại", page.Index)
				dp.Slots = append(dp.Slots, DocSlot{Frame: slot.Frame, Label: slot.Filename})
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("đọc ảnh %s: %w", slot.PhotoID, err)
			}
			_, key, ok := im.Source()
			if !ok {
				addMissing(it, MissingNoSource, "ảnh này chưa có bản JPEG nào trên máy chủ", page.Index)
				dp.Slots = append(dp.Slots, DocSlot{Frame: slot.Frame, Label: slot.Filename})
				continue
			}
			base := geometry.FromOverrides(it.Overrides)
			crop := frameCrop(base, it.Aspect, slot.Frame.W/slot.Frame.H)
			overrides := cloneOverrides(it.Overrides)
			overrides[geometry.Key] = map[string]any{
				"x": crop.X, "y": crop.Y, "w": crop.W, "h": crop.H, "angle": crop.Angle,
			}
			pxW := int(math.Ceil(slot.Frame.W / mmPerInch * float64(cfg.DPI)))
			pxH := int(math.Ceil(slot.Frame.H / mmPerInch * float64(cfg.DPI)))
			longEdge := max(pxW, pxH)
			out, err := w.cfg.Render(ctx, job.UserID, key, export.Payload{
				PresetID: it.PresetID, Overrides: overrides, LongEdge: longEdge,
				Quality: JPEGQuality, ImageID: slot.PhotoID,
			})
			if err != nil {
				if export.IsPermanent(err) {
					addMissing(it, MissingRender, err.Error(), page.Index)
					dp.Slots = append(dp.Slots, DocSlot{Frame: slot.Frame, Label: slot.Filename})
					continue
				}
				return nil, fmt.Errorf("kết xuất ảnh %s: %w", slot.PhotoID, err)
			}
			dp.Slots = append(dp.Slots, DocSlot{Frame: slot.Frame, JPEG: out.Data, Label: slot.Filename})
		}
		doc.Pages = append(doc.Pages, dp)
	}

	var buf bytes.Buffer
	if err := WritePDF(ctx, &buf, doc); err != nil {
		return nil, err
	}
	if buf.Len() > MaxPDFBytes {
		return nil, export.Permanent(fmt.Sprintf("PDF album vượt quá %d MB", MaxPDFBytes>>20), nil)
	}
	key := job.SessionID + "/album-layout-" + job.ID + ".pdf"
	stored, err := w.cfg.Put(ctx, job.UserID, key, buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf("ghi PDF album: %w", err)
	}
	warnings := make([]Warning, 0, len(layout.Warnings))
	for _, warn := range layout.Warnings {
		if runtimeMissing[warn.ImageID] {
			continue
		}
		warnings = append(warnings, warn)
	}
	if missing == nil {
		missing = []Missing{}
	}
	if warnings == nil {
		warnings = []Warning{}
	}
	return json.Marshal(Result{
		StorageKey: stored, ByteSize: int64(buf.Len()),
		PageCount: len(layout.Pages), PhysicalPages: layout.PhysicalPages, PerPage: layout.PerPage,
		Missing: missing, Warnings: warnings,
	})
}
