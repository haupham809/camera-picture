package albumlayout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/protocol"
)

type renderCall struct {
	key     string
	payload export.Payload
}

type workerWorld struct {
	mu      sync.Mutex
	images  map[string]export.Image
	render  func(call renderCall) (export.Rendered, error)
	calls   []renderCall
	put     map[string][]byte
	putKeys []string
}

func newWorkerWorld() *workerWorld {
	return &workerWorld{images: map[string]export.Image{}, put: map[string][]byte{}}
}

func (w *workerWorld) Image(_ context.Context, userID, id string) (export.Image, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	im, ok := w.images[id]
	if !ok {
		return export.Image{}, export.ErrNotFound
	}
	return im, nil
}

func (w *workerWorld) SessionImages(context.Context, string, string) ([]export.Image, error) {
	return nil, export.ErrNotFound
}

func (w *workerWorld) Render(_ context.Context, _ string, key string, p export.Payload) (export.Rendered, error) {
	call := renderCall{key: key, payload: p}
	w.mu.Lock()
	w.calls = append(w.calls, call)
	fn := w.render
	w.mu.Unlock()
	if fn != nil {
		return fn(call)
	}
	data, _ := makeJPEGBytes(40, 30, false)
	return export.Rendered{Data: data, Width: 40, Height: 30}, nil
}

func (w *workerWorld) Put(_ context.Context, _ string, key string, data []byte) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.put[key] = append([]byte(nil), data...)
	w.putKeys = append(w.putKeys, key)
	return "u/" + key, nil
}

func waitJob(t *testing.T, repo Repo, user, id string) Job {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		j, err := repo.Get(context.Background(), user, id)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if j.Status == StatusDone || j.Status == StatusFailed {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("việc chưa xong: %+v", j)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func startWorker(t *testing.T, w *Worker) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	stop := func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("worker không dừng")
		}
	}
	t.Cleanup(stop)
	return stop
}

func workerConfig(repo Repo, ww *workerWorld) WorkerConfig {
	return WorkerConfig{
		Repo: repo, Lookup: ww, Render: ww.Render, Put: ww.Put,
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		PollInterval: 5 * time.Millisecond, RetryDelay: time.Millisecond,
		StaleAfter: 10 * time.Second, JobTimeout: 10 * time.Second, ShutdownGrace: time.Second,
	}
}

func TestWorkerBuildsPDFWithDpiAndCrop(t *testing.T) {
	ww := newWorkerWorld()
	ww.images["img-a"] = export.Image{
		ID: "img-a", Assets: map[protocol.AssetTier]string{protocol.TierPreview: "preview-a"},
	}
	ww.images["img-b"] = export.Image{
		ID: "img-b", Assets: map[protocol.AssetTier]string{protocol.TierPreview: "preview-b"},
	}
	ww.images["img-d"] = export.Image{
		ID: "img-d", Assets: map[protocol.AssetTier]string{protocol.TierPreview: "preview-d"},
	}
	ww.render = func(call renderCall) (export.Rendered, error) {
		data, _ := makeJPEGBytes(40, 30, false)
		return export.Rendered{Data: data, Width: 40, Height: 30}, nil
	}

	items := baseItems()[:4]
	// Ảnh c thiếu sẵn; ảnh b có crop sẵn (nửa trái) và màu riêng.
	items[2].Missing = true
	items[2].MissingCode = MissingNoSource
	items[2].MissingReason = "chưa có bản JPEG"
	items[1].Aspect = 0.75
	items[1].Overrides = map[string]any{
		"exposure": 0.5,
		"crop":     map[string]any{"x": 0.25, "y": 0.0, "w": 0.5, "h": 1.0, "angle": 0.0},
	}
	items[1].PresetID = "p1"
	cfg := cfgOf(t, Spec{Size: "30x30", PerPage: 1, DPI: 200})

	repo := NewMemRepo(nil)
	worker := NewWorker(workerConfig(repo, ww))
	startWorker(t, worker)
	id, err := repo.Enqueue(context.Background(), Job{
		UserID: "u1", SessionID: "sess-1", Payload: Payload{Config: cfg, Items: items},
	})
	if err != nil {
		t.Fatal(err)
	}
	worker.Wake()
	job := waitJob(t, repo, "u1", id)
	if job.Status != StatusDone {
		t.Fatalf("việc hỏng: %+v", job)
	}
	var res Result
	if err := json.Unmarshal(job.Result, &res); err != nil {
		t.Fatalf("result: %v (%s)", err, job.Result)
	}
	if res.StorageKey != "u/sess-1/album-layout-"+id+".pdf" || res.ByteSize == 0 {
		t.Fatalf("kết quả sai: %+v", res)
	}
	if res.PageCount != 4 || res.PhysicalPages != 4 || res.PerPage != 1 {
		t.Errorf("số trang = %+v", res)
	}
	if len(res.Missing) != 1 || res.Missing[0].ImageID != "img-c" || res.Missing[0].Code != MissingNoSource {
		t.Errorf("missing = %+v", res.Missing)
	}
	pdf := ww.put["sess-1/album-layout-"+id+".pdf"]
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4\n")) {
		t.Fatal("file ghi không phải PDF")
	}
	p := parsePDF(t, pdf)
	if got := len(p.streams(t)); got != 7 { // 4 trang content + 3 ảnh JPEG
		t.Errorf("số stream = %d, muốn 7", got)
	}
	// Ba ảnh thật được nhúng, ảnh thiếu không có JPEG.
	dct := 0
	for _, body := range p.objects {
		if bytes.Contains(body, []byte("/DCTDecode")) {
			dct++
		}
	}
	if dct != 3 {
		t.Errorf("DCT stream = %d, muốn 3", dct)
	}
	if len(ww.calls) != 3 {
		t.Fatalf("Render gọi %d lần, muốn 3", len(ww.calls))
	}
	// DPI: cạnh dài khung (mm) / 25.4 * dpi, làm tròn lên.
	for _, call := range ww.calls {
		if call.payload.Watermark != "" {
			t.Error("album in không được đóng dấu watermark")
		}
		if call.payload.Quality != JPEGQuality {
			t.Errorf("quality = %d", call.payload.Quality)
		}
		if call.key == "" {
			t.Error("thiếu key nguồn")
		}
	}
	// Tìm lời gọi của ảnh b (có preset p1 và crop sẵn).
	var bCall *renderCall
	for i := range ww.calls {
		if ww.calls[i].payload.PresetID == "p1" {
			bCall = &ww.calls[i]
		}
	}
	if bCall == nil {
		t.Fatal("không thấy lời gọi kết xuất ảnh có preset")
	}
	crop, ok := bCall.payload.Overrides["crop"].(map[string]any)
	if !ok {
		t.Fatalf("override crop = %#v", bCall.payload.Overrides["crop"])
	}
	if math.Abs(crop["x"].(float64)-0.25) > 1e-9 || math.Abs(crop["w"].(float64)-0.5) > 1e-9 ||
		math.Abs(crop["h"].(float64)-0.75) > 1e-9 || math.Abs(crop["y"].(float64)-0.125) > 1e-9 {
		t.Errorf("crop ghép sai: %#v", crop)
	}
	if bCall.payload.Overrides["exposure"] != 0.5 {
		t.Errorf("mất chỉnh màu trong overrides: %#v", bCall.payload.Overrides)
	}
	// Khung 30x30, 1 ảnh/trang: vùng an toàn 284mm vuông; 284mm ở 200dpi = 2237px.
	for _, call := range ww.calls {
		want := int(math.Ceil(284.0 / 25.4 * 200))
		if call.payload.LongEdge != want {
			t.Errorf("LongEdge = %d, muốn %d", call.payload.LongEdge, want)
		}
	}
}

func TestWorkerMarksRenderFailureAsPlaceholder(t *testing.T) {
	ww := newWorkerWorld()
	ww.images["img-a"] = export.Image{
		ID: "img-a", Assets: map[protocol.AssetTier]string{protocol.TierPreview: "preview-a"},
	}
	ww.images["img-b"] = export.Image{
		ID: "img-b", Assets: map[protocol.AssetTier]string{protocol.TierPreview: "preview-b"},
	}
	ww.render = func(call renderCall) (export.Rendered, error) {
		if call.key == "preview-b" {
			return export.Rendered{}, export.Permanent("file JPEG hỏng", errors.New("bad"))
		}
		data, _ := makeJPEGBytes(40, 30, false)
		return export.Rendered{Data: data, Width: 40, Height: 30}, nil
	}
	items := baseItems()[:2]
	cfg := cfgOf(t, Spec{Size: "20x20", PerPage: 1})
	repo := NewMemRepo(nil)
	worker := NewWorker(workerConfig(repo, ww))
	startWorker(t, worker)
	id, err := repo.Enqueue(context.Background(), Job{
		UserID: "u1", SessionID: "s1", Payload: Payload{Config: cfg, Items: items},
	})
	if err != nil {
		t.Fatal(err)
	}
	worker.Wake()
	job := waitJob(t, repo, "u1", id)
	if job.Status != StatusDone {
		t.Fatalf("một ảnh hỏng không được làm hỏng cả album: %+v", job)
	}
	var res Result
	if err := json.Unmarshal(job.Result, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Missing) != 1 || res.Missing[0].ImageID != "img-b" || res.Missing[0].Code != MissingRender {
		t.Errorf("missing = %+v", res.Missing)
	}
	pdf := ww.put["s1/album-layout-"+id+".pdf"]
	if !bytes.Contains(pdf, []byte("THIEU ANH")) {
		t.Error("không có khung giữ chỗ trong PDF")
	}
	// Ảnh thiếu lúc chạy cũng ra khung giữ chỗ, không âm thầm bỏ trang.
	if len(res.Warnings) != 0 && res.Warnings[0].ImageID == "img-b" {
		t.Errorf("cảnh báo crop cho ảnh đã thành giữ chỗ: %+v", res.Warnings)
	}
}

func TestWorkerTransientErrorRetriesThenDone(t *testing.T) {
	ww := newWorkerWorld()
	ww.images["img-a"] = export.Image{
		ID: "img-a", Assets: map[protocol.AssetTier]string{protocol.TierPreview: "preview-a"},
	}
	calls := 0
	var mu sync.Mutex
	ww.render = func(renderCall) (export.Rendered, error) {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			return export.Rendered{}, errors.New("kho chập chờn")
		}
		data, _ := makeJPEGBytes(40, 30, false)
		return export.Rendered{Data: data, Width: 40, Height: 30}, nil
	}
	cfg := cfgOf(t, Spec{Size: "20x20", PerPage: 1})
	repo := NewMemRepo(nil)
	worker := NewWorker(workerConfig(repo, ww))
	startWorker(t, worker)
	id, err := repo.Enqueue(context.Background(), Job{
		UserID: "u1", SessionID: "s1",
		Payload: Payload{Config: cfg, Items: []Item{{ImageID: "img-a", Filename: "a.jpg", Aspect: 1.5}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	worker.Wake()
	job := waitJob(t, repo, "u1", id)
	if job.Status != StatusDone || job.Attempts != 2 {
		t.Fatalf("việc = %+v", job)
	}
}

func TestWorkerMissingSourceAtRenderTime(t *testing.T) {
	ww := newWorkerWorld()
	// Không có ảnh trong ww.images: ảnh bị xoá sau khi xếp hàng.
	cfg := cfgOf(t, Spec{Size: "20x20", PerPage: 1})
	repo := NewMemRepo(nil)
	worker := NewWorker(workerConfig(repo, ww))
	startWorker(t, worker)
	id, _ := repo.Enqueue(context.Background(), Job{
		UserID: "u1", SessionID: "s1",
		Payload: Payload{Config: cfg, Items: []Item{{ImageID: "gone", Filename: "a.jpg", Aspect: 1.5}}},
	})
	worker.Wake()
	job := waitJob(t, repo, "u1", id)
	if job.Status != StatusDone {
		t.Fatalf("việc = %+v", job)
	}
	var res Result
	_ = json.Unmarshal(job.Result, &res)
	if len(res.Missing) != 1 || res.Missing[0].Code != MissingNotFound {
		t.Errorf("missing = %+v", res.Missing)
	}
}
