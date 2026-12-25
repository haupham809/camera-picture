package culling

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"
)

// Config chỉnh worker. Giá trị 0 dùng mặc định.
type Config struct {
	// Workers giới hạn số ảnh giải mã cùng lúc, và do đó cả bộ nhớ lẫn CPU. Mặc định
	// 2: API và worker chung một tiến trình, người đang chụp không được thấy chậm.
	Workers      int
	MaxAttempts  int
	PollInterval time.Duration
	JobTimeout   time.Duration
	// Lease phải dài hơn JobTimeout, nếu không việc đang chạy bị giao lần hai.
	Lease time.Duration
	Now   func() time.Time
	// Ref là nil thì chỉ đọc file trên hạ tầng của ta.
	Ref RefFunc
}

func (c Config) withDefaults() Config {
	if c.Workers <= 0 {
		c.Workers = 2
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 3
	}
	if c.PollInterval <= 0 {
		c.PollInterval = 5 * time.Second
	}
	if c.JobTimeout <= 0 {
		c.JobTimeout = 30 * time.Second
	}
	if c.Lease < c.JobTimeout+finishTimeout {
		c.Lease = c.JobTimeout + finishTimeout + 30*time.Second
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Ref == nil {
		c.Ref = managedOnly
	}
	return c
}

const finishTimeout = 10 * time.Second

type Service struct {
	repo    Repo
	source  Source
	objects Objects
	log     *slog.Logger
	cfg     Config
	wake    chan struct{}
}

// NewService: objects = nil nghĩa là chưa có nơi lưu ảnh; Analyze khi đó trả
// ErrNotConfigured còn Report vẫn đọc được kết quả cũ.
func NewService(repo Repo, source Source, objects Objects, log *slog.Logger, cfg Config) *Service {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Service{
		repo: repo, source: source, objects: objects, log: log,
		cfg: cfg.withDefaults(), wake: make(chan struct{}, 1),
	}
}

func (s *Service) images(ctx context.Context, userID, sessionID string) ([]Image, error) {
	owner, err := s.source.SessionOwner(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if userID == "" || owner != userID {
		return nil, ErrNotFound
	}
	return s.source.SessionImages(ctx, sessionID)
}

// Analyze xếp hàng mọi ảnh chưa có kết quả còn hiệu lực. Trả số ảnh được xếp.
func (s *Service) Analyze(ctx context.Context, userID, sessionID string) (int, error) {
	images, err := s.images(ctx, userID, sessionID)
	if err != nil {
		return 0, err
	}
	if s.objects == nil {
		return 0, ErrNotConfigured
	}
	var tasks []Task
	for _, img := range images {
		if tier, a, ok := img.pickAsset(s.cfg.Ref); ok {
			ref, _ := s.cfg.Ref(a.Provider, a.StorageKey)
			tasks = append(tasks, Task{
				ImageID: img.ID, UserID: userID,
				StorageKey: ref, Fingerprint: fingerprint(tier, a),
			})
		}
	}
	if len(tasks) == 0 {
		return 0, nil
	}
	n, err := s.repo.Enqueue(ctx, tasks, s.cfg.Now())
	if err != nil {
		return 0, err
	}
	if n > 0 {
		s.signal()
	}
	return n, nil
}

// Counts: tổng có thể NHỎ HƠN số ảnh. Phần chênh là ảnh phân tích được nhưng chưa
// được yêu cầu, hoặc preview đã đổi sau lần phân tích trước — cần gọi Analyze. Không
// tính chúng là pending, vì client sẽ chờ một việc không ai làm.
type Counts struct {
	Done    int `json:"done"`
	Pending int `json:"pending"`
	Failed  int `json:"failed"`
	// Skipped: không có JPEG nào trên server để phân tích.
	Skipped int `json:"skipped"`
}

type Exposure struct {
	Mean              float64 `json:"mean"`
	ClippedHighlights float64 `json:"clippedHighlights"`
	ClippedShadows    float64 `json:"clippedShadows"`
}

type ImageReport struct {
	ImageID   string   `json:"imageId"`
	Sharpness float64  `json:"sharpness"`
	Exposure  Exposure `json:"exposure"`
	Flags     []Flag   `json:"flags"`
}

type Report struct {
	Status Counts        `json:"status"`
	Images []ImageReport `json:"images"`
	Groups []Group       `json:"groups"`
}

// Report gom kết quả của một buổi chụp. Nhóm được tính lại mỗi lần đọc nên không bao
// giờ lệch với danh sách ảnh hiện tại.
func (s *Service) Report(ctx context.Context, userID, sessionID string) (Report, error) {
	images, err := s.images(ctx, userID, sessionID)
	if err != nil {
		return Report{}, err
	}
	imageIDs := make([]string, len(images))
	for i, img := range images {
		imageIDs[i] = img.ID
	}
	records, err := s.repo.Records(ctx, imageIDs)
	if err != nil {
		return Report{}, err
	}
	byID := make(map[string]Record, len(records))
	for _, r := range records {
		byID[r.ImageID] = r
	}

	rep := Report{Images: []ImageReport{}}
	var shots []Shot
	for _, img := range images {
		tier, a, ok := img.pickAsset(s.cfg.Ref)
		if !ok {
			rep.Status.Skipped++
			continue
		}
		rec, found := byID[img.ID]
		if !found || rec.Fingerprint != fingerprint(tier, a) {
			continue // chưa phân tích, hoặc kết quả thuộc về preview cũ
		}
		switch rec.Status {
		case StatusQueued, StatusRunning:
			rep.Status.Pending++
		case StatusFailed:
			rep.Status.Failed++
		case StatusSkipped:
			rep.Status.Skipped++
		case StatusDone:
			rep.Status.Done++
			shots = append(shots, Shot{
				ImageID: img.ID, CameraID: img.CameraID,
				CapturedAt: img.CapturedAt, Metrics: rec.Metrics,
			})
		}
	}
	SortShots(shots)
	for _, sh := range shots {
		m := sh.Metrics
		rep.Images = append(rep.Images, ImageReport{
			ImageID:   sh.ImageID,
			Sharpness: round4(m.Sharpness),
			Exposure: Exposure{
				Mean:              round4(m.Mean),
				ClippedHighlights: round4(m.ClippedHighlights),
				ClippedShadows:    round4(m.ClippedShadows),
			},
			Flags: Flags(m),
		})
	}
	rep.Groups = GroupShots(shots)
	return rep, nil
}

func round4(v float64) float64 { return math.Round(v*1e4) / 1e4 }

func (s *Service) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run chạy các worker cho tới khi ctx bị huỷ, và chỉ trả về khi mọi worker đã dừng.
//
// Không cần bước khôi phục lúc khởi động: việc nằm trong Repo, và việc dở dang của
// tiến trình trước tự quay lại hàng đợi khi hết hạn hợp đồng.
func (s *Service) Run(ctx context.Context) {
	if s.objects == nil {
		return
	}
	var wg sync.WaitGroup
	for range s.cfg.Workers {
		wg.Go(func() { s.work(ctx) })
	}
	wg.Wait()
}

func (s *Service) work(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-s.wake:
		}
		for ctx.Err() == nil {
			job, ok, err := s.repo.Claim(ctx, s.cfg.Now(), s.cfg.Lease, s.cfg.MaxAttempts)
			if err != nil {
				if ctx.Err() == nil {
					s.log.Error("culling: không nhận được việc", "err", err)
				}
				break
			}
			if !ok {
				break
			}
			// Có việc nghĩa là có thể còn việc: gọi thêm một worker đang ngủ.
			s.signal()
			s.process(ctx, job)
		}
		timer.Reset(s.cfg.PollInterval)
	}
}

func (s *Service) process(ctx context.Context, job Job) {
	m, err := s.analyzeObject(ctx, job)
	out := s.outcome(ctx, job, m, err)
	if out.Status == StatusFailed {
		s.log.Warn("culling: phân tích thất bại", "imageId", job.ImageID, "attempt", job.Attempt, "err", err)
	}

	// Vẫn phải ghi kết quả khi server đang tắt, nếu không việc bị treo tới hết hạn.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
	defer cancel()
	if err := s.repo.Finish(fctx, job, out, s.cfg.Now()); err != nil && !errors.Is(err, ErrLeaseLost) {
		s.log.Error("culling: không ghi được kết quả", "imageId", job.ImageID, "err", err)
	}
}

func (s *Service) outcome(ctx context.Context, job Job, m Metrics, err error) Outcome {
	now := s.cfg.Now()
	switch {
	case err == nil:
		return Outcome{Status: StatusDone, Metrics: m}
	case errors.Is(err, ErrUnsupported):
		return Outcome{Status: StatusSkipped, Error: err.Error()}
	case errors.Is(err, ErrBadImage):
		return Outcome{Status: StatusFailed, Error: err.Error()}
	case ctx.Err() != nil:
		return Outcome{Status: StatusQueued, RetryAt: now, Refund: true}
	case job.Attempt >= s.cfg.MaxAttempts:
		return Outcome{Status: StatusFailed, Error: err.Error()}
	}
	// 5s, 20s, 80s...: đủ để nơi lưu trữ kịp hồi phục sau một lần khởi động lại.
	backoff := 5 * time.Second << (2 * min(job.Attempt-1, 5))
	return Outcome{Status: StatusQueued, Error: err.Error(), RetryAt: now.Add(backoff)}
}

func (s *Service) analyzeObject(ctx context.Context, job Job) (m Metrics, err error) {
	// Một file dị dạng làm bộ giải mã panic không được kéo sập cả API.
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%w: panic: %v", ErrBadImage, p)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, s.cfg.JobTimeout)
	defer cancel()
	rc, err := s.objects.Open(ctx, job.UserID, job.StorageKey)
	if err != nil {
		return Metrics{}, fmt.Errorf("mở ảnh: %w", err)
	}
	defer rc.Close()
	return Analyze(ctx, rc)
}
