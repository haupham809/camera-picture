package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

// world là toàn bộ phụ thuộc giả của worker và HTTP.
type world struct {
	mu     sync.Mutex
	images map[string]Image // theo id
	owner  map[string]string
	files  map[string][]byte
	luts   map[string][]byte
	stored []Stored
	// logo là PNG logo studio trả cho công thức xuất; nil là chưa tải lên.
	logo []byte

	open  func(ctx context.Context) error // chèn lỗi hoặc chờ
	repo  *MemRepo
	user  string
	sess  string
	calls atomic.Int32

	ranged     bool
	rangeBytes atomic.Int64
	failed     atomic.Bool
}

func newWorld() *world {
	return &world{
		images: map[string]Image{}, owner: map[string]string{}, files: map[string][]byte{},
		luts: map[string][]byte{}, repo: NewMemRepo(nil), user: ids.New(), sess: ids.New(),
	}
}

func (w *world) Image(_ context.Context, userID, id string) (Image, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if im, ok := w.images[id]; ok && w.owner[id] == userID {
		return im, nil
	}
	return Image{}, ErrNotFound
}

func (w *world) SessionImages(_ context.Context, userID, sessionID string) ([]Image, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if userID != w.user || sessionID != w.sess {
		return nil, ErrNotFound
	}
	var out []Image
	for _, im := range w.images {
		out = append(out, im)
	}
	return out, nil
}

func (w *world) Open(ctx context.Context, _, key string) (io.ReadCloser, error) {
	w.calls.Add(1)
	if w.open != nil {
		if err := w.open(ctx); err != nil {
			return nil, err
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	b, ok := w.files[key]
	if !ok {
		return nil, ErrNotFound
	}
	if w.ranged {
		return &rangedFile{Reader: bytes.NewReader(b), w: w}, nil
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

// rangedFile giống object của MinIO: đọc được từng khoảng.
type rangedFile struct {
	*bytes.Reader
	w *world
}

func (f *rangedFile) Close() error { return nil }
func (f *rangedFile) ReadAt(p []byte, off int64) (int, error) {
	f.w.rangeBytes.Add(int64(len(p)))
	return f.Reader.ReadAt(p, off)
}

func (w *world) Put(_ context.Context, userID, key, _ string, data []byte) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.files[userID+"/"+key] = data
	return userID + "/" + key, nil
}

func (w *world) HaldPNG(_ context.Context, _, id string) ([]byte, error) {
	if b, ok := w.luts[id]; ok {
		return b, nil
	}
	return nil, ErrNotFound
}

func (w *world) WatermarkLogo(context.Context, string) ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.logo == nil {
		return nil, ErrNotFound
	}
	return w.logo, nil
}

func (w *world) store(_ context.Context, s Stored) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.stored = append(w.stored, s)
	return nil
}

func (w *world) add(t testing.TB, im Image) Image {
	im.ID, im.SessionID = ids.New(), w.sess
	if im.Assets == nil {
		im.Assets = map[protocol.AssetTier]string{protocol.TierPreview: "src/" + im.ID}
	}
	if im.Format == "" {
		im.Format = protocol.FormatJPEG
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, k := range im.Assets {
		w.files[k] = encodeJPEG(t, solid(64, 48, color.RGBA{100, 100, 100, 255}))
	}
	w.images[im.ID], w.owner[im.ID] = im, w.user
	return im
}

func (w *world) enqueue(t testing.TB, im Image, p Payload) string {
	t.Helper()
	if p.Quality == 0 {
		p.Quality = 95
	}
	out, err := w.repo.Enqueue(context.Background(), []Job{{UserID: w.user, SessionID: im.SessionID, ImageID: im.ID, Payload: p}})
	if err != nil {
		t.Fatal(err)
	}
	return out[0]
}

func (w *world) config() Config {
	return Config{
		Repo: w.repo, Lookup: w, Objects: w, LUTs: w, Store: w.store, Log: quiet,
		PollInterval: 5 * time.Millisecond, RetryDelay: time.Millisecond,
	}
}

func (w *world) start(cfg Config) (*Worker, func()) {
	wk := NewWorker(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { wk.Run(ctx); close(done) }()
	return wk, func() { cancel(); <-done }
}

func (w *world) wait(t testing.TB, id string, want Status) Job {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		j, err := w.repo.Get(context.Background(), w.user, id)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == want {
			return j
		}
		time.Sleep(2 * time.Millisecond)
	}
	j, _ := w.repo.Get(context.Background(), w.user, id)
	t.Fatalf("chờ %s, đang là %+v", want, j)
	return j
}

func TestWorkerRenders(t *testing.T) {
	w := newWorld()
	w.luts["p1"] = haldPNG(t)
	im := w.add(t, Image{})
	_, stop := w.start(w.config())
	defer stop()

	j := w.wait(t, w.enqueue(t, im, Payload{PresetID: "p1", LongEdge: 32}), StatusDone)
	var res Result
	if err := json.Unmarshal(j.Result, &res); err != nil {
		t.Fatal(err)
	}
	if res.Width != 32 || res.Height != 24 || res.SourceTier != protocol.TierPreview || res.Tier != protocol.TierExport {
		t.Fatalf("%+v", res)
	}
	if len(w.stored) != 1 {
		t.Fatalf("stored = %+v", w.stored)
	}
	s := w.stored[0]
	data := w.files[s.StorageKey]
	if s.ImageID != im.ID || s.UserID != w.user || s.Tier != protocol.TierExport || s.ByteSize != int64(len(data)) || s.ByteSize != res.ByteSize {
		t.Fatalf("%+v", s)
	}
	out, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	// LUT thử: R=b², G=r, B=1-g với xám 100/255.
	if want := (color.RGBA{39, 100, 155, 255}); !near(out.At(16, 12), want, 4) {
		t.Errorf("LUT không được áp đúng: %v, cần %v", out.At(16, 12), want)
	}
}

// TestWorkerPresetWithoutLUT: preset chỉ gồm thanh chỉnh không phải là preset đã xoá.
func TestWorkerPresetWithoutLUT(t *testing.T) {
	w := newWorld()
	w.luts["basic"] = nil
	im := w.add(t, Image{})
	_, stop := w.start(w.config())
	defer stop()
	w.wait(t, w.enqueue(t, im, Payload{PresetID: "basic"}), StatusDone)
	if got := w.files[w.stored[0].StorageKey]; len(got) == 0 {
		t.Error("không có file xuất")
	}
}

func TestWorkerPermanentFailures(t *testing.T) {
	w := newWorld()
	_, stop := w.start(w.config())
	defer stop()

	raw := w.add(t, Image{IsRaw: true, Format: protocol.FormatNEF, Assets: map[protocol.AssetTier]string{protocol.TierOriginal: "nef"}})
	missing := w.add(t, Image{})
	delete(w.files, missing.Assets[protocol.TierPreview])
	normal := w.add(t, Image{})
	for name, c := range map[string]struct{ id, contains string }{
		"RAW":             {w.enqueue(t, raw, Payload{}), "NEF"},
		"mất file nguồn":  {w.enqueue(t, missing, Payload{}), "file nguồn"},
		"preset đã xoá":   {w.enqueue(t, normal, Payload{PresetID: "gone"}), "preset"},
		"ảnh đã biến mất": {w.enqueue(t, Image{ID: ids.New(), SessionID: w.sess}, Payload{}), "không còn tồn tại"},
	} {
		j := w.wait(t, c.id, StatusFailed)
		if j.Attempts != 1 || !strings.Contains(j.Error, c.contains) {
			t.Errorf("%s: attempts=%d error=%q", name, j.Attempts, j.Error)
		}
	}
	if len(w.stored) != 0 {
		t.Errorf("không được ghi asset nào: %+v", w.stored)
	}
}

func TestWorkerRetriesTransientErrors(t *testing.T) {
	w := newWorld()
	fail := errors.New("dial tcp 10.0.0.5:9000: refused")
	w.open = func(context.Context) error {
		if w.calls.Load() < 3 {
			return fail
		}
		return nil
	}
	im := w.add(t, Image{})
	_, stop := w.start(w.config())
	if j := w.wait(t, w.enqueue(t, im, Payload{}), StatusDone); j.Attempts != 3 {
		t.Errorf("attempts = %d", j.Attempts)
	}
	stop()

	w.open = func(context.Context) error { return fail }
	_, stop = w.start(w.config())
	defer stop()
	j := w.wait(t, w.enqueue(t, im, Payload{Quality: 40}), StatusFailed)
	if j.Attempts != 3 || j.Error == "" || strings.Contains(j.Error, "10.0.0.5") {
		t.Errorf("phải hỏng sau 3 lần và không lộ địa chỉ nội bộ: %+v", j)
	}
}

func TestWorkerSurvivesPanic(t *testing.T) {
	w := newWorld()
	w.open = func(context.Context) error {
		if w.calls.Load() == 1 {
			panic("file độc")
		}
		return nil
	}
	cfg := w.config()
	cfg.Workers = 1
	bad := w.enqueue(t, w.add(t, Image{}), Payload{})
	good := w.enqueue(t, w.add(t, Image{}), Payload{})
	_, stop := w.start(cfg)
	defer stop()
	w.wait(t, bad, StatusFailed)
	w.wait(t, good, StatusDone)
}

func TestWorkerBoundsConcurrency(t *testing.T) {
	w := newWorld()
	var cur, peak atomic.Int32
	w.open = func(context.Context) error {
		n := cur.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(15 * time.Millisecond)
		cur.Add(-1)
		return nil
	}
	cfg := w.config()
	cfg.Workers = 3
	var jobs []string
	for range 12 {
		jobs = append(jobs, w.enqueue(t, w.add(t, Image{}), Payload{}))
	}
	_, stop := w.start(cfg)
	defer stop()
	for _, id := range jobs {
		w.wait(t, id, StatusDone)
	}
	if peak.Load() != 3 {
		t.Errorf("đỉnh = %d, cần đúng 3", peak.Load())
	}
}

func TestWakeSkipsPolling(t *testing.T) {
	w := newWorld()
	cfg := w.config()
	cfg.PollInterval = time.Hour
	wk, stop := w.start(cfg)
	defer stop()
	time.Sleep(30 * time.Millisecond) // để worker vào trạng thái chờ
	id := w.enqueue(t, w.add(t, Image{}), Payload{})
	wk.Wake()
	w.wait(t, id, StatusDone)
}

func TestShutdown(t *testing.T) {
	t.Run("chờ việc đang dở", func(t *testing.T) {
		w := newWorld()
		started, release := make(chan struct{}), make(chan struct{})
		w.open = func(context.Context) error { close(started); <-release; return nil }
		id := w.enqueue(t, w.add(t, Image{}), Payload{})
		_, stop := w.start(w.config())
		<-started
		time.AfterFunc(30*time.Millisecond, func() { close(release) })
		stop()
		if j, _ := w.repo.Get(context.Background(), w.user, id); j.Status != StatusDone {
			t.Errorf("Run trả về trước khi việc xong: %+v", j)
		}
	})
	t.Run("quá hạn thì trả lại hàng đợi", func(t *testing.T) {
		w := newWorld()
		started := make(chan struct{})
		w.open = func(ctx context.Context) error { close(started); <-ctx.Done(); return ctx.Err() }
		id := w.enqueue(t, w.add(t, Image{}), Payload{})
		cfg := w.config()
		cfg.ShutdownGrace = 20 * time.Millisecond
		_, stop := w.start(cfg)
		<-started
		stop()
		if j, _ := w.repo.Get(context.Background(), w.user, id); j.Status != StatusQueued || j.Attempts != 0 {
			t.Errorf("%+v", j)
		}
	})
}

// Worker bị treo lâu tới mức việc đã giao cho người khác thì không được ghi file:
// key cố định theo ảnh nên nó sẽ đè lên bản mới hơn.
func TestLostClaimWritesNothing(t *testing.T) {
	w := newWorld()
	im := w.add(t, Image{})
	w.enqueue(t, im, Payload{})
	job, _, _ := w.repo.Claim(context.Background())
	w.open = func(context.Context) error {
		_, err := w.repo.RecoverStale(context.Background(), 0, 5)
		return err
	}
	NewWorker(w.config()).process(context.Background(), job)
	if len(w.stored) != 0 || w.files[w.user+"/"+w.sess+"/"+im.ID+"/export.jpg"] != nil {
		t.Error("worker mất vé vẫn ghi kết quả")
	}
	if j, _ := w.repo.Get(context.Background(), w.user, job.ID); j.Status != StatusQueued {
		t.Errorf("trạng thái bị đè: %+v", j)
	}
}
