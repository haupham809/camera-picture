package albumlayout

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
)

type fakeLookup struct {
	mu      sync.Mutex
	images  []export.Image
	failErr error
}

func (f *fakeLookup) SessionImages(_ context.Context, _, _ string) ([]export.Image, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failErr != nil {
		return nil, f.failErr
	}
	return append([]export.Image(nil), f.images...), nil
}

func (f *fakeLookup) Image(context.Context, string, string) (export.Image, error) {
	return export.Image{}, export.ErrNotFound
}

type fakeObjects struct {
	mu     sync.Mutex
	data   map[string][]byte
	err    error
	block  chan struct{}
	opened chan string
}

func (f *fakeObjects) Open(_ context.Context, _, key string) (io.ReadCloser, error) {
	if f.opened != nil {
		f.opened <- key
	}
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	b, ok := f.data[key]
	if !ok {
		return nil, export.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func newTestHandler(t *testing.T, lookup export.Lookup, objects Opener) (*Handler, *MemRepo, *http.ServeMux, string) {
	t.Helper()
	repo := NewMemRepo(nil)
	h := NewHandler(Deps{
		Repo: repo, Lookup: lookup, Objects: objects,
		RequireAuth: func(next http.HandlerFunc) http.HandlerFunc { return next },
		UserID:      func(context.Context) (string, bool) { return "u1", true },
		Resolve:     func(context.Context, *http.Request, string) (string, error) { return "u1", nil },
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	mux := http.NewServeMux()
	h.Register(mux)
	return h, repo, mux, "u1"
}

func req(t *testing.T, mux http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			r = strings.NewReader(v)
		default:
			b, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			r = bytes.NewReader(b)
		}
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, path, r))
	return rec
}

func sampleImages() []export.Image {
	t0 := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	return []export.Image{
		{
			ID: "a", Filename: "a.jpg", CapturedAt: t0, Rating: 4, Flagged: true,
			Width: 300, Height: 200,
			Assets: map[protocol.AssetTier]string{protocol.TierPreview: "preview-a"},
		},
		{
			ID: "b", Filename: "b.raw", CapturedAt: t0.Add(time.Second),
			IsRaw: true, Format: protocol.FormatNEF,
		},
		{
			ID: "c", Filename: "c.jpg", CapturedAt: t0.Add(2 * time.Second), Rejected: true,
			Width: 200, Height: 300,
			Assets: map[protocol.AssetTier]string{protocol.TierPreview: "preview-c"},
		},
	}
}

func TestHandlerPreviewAndCreate(t *testing.T) {
	lookup := &fakeLookup{images: sampleImages()}
	_, repo, mux, _ := newTestHandler(t, lookup, &fakeObjects{})
	sid := ids.New()
	path := "/v1/sessions/" + sid

	rec := req(t, mux, "POST", path+"/album-layout/preview", nil)
	if rec.Code != 200 {
		t.Fatalf("preview mặc định: %d %s", rec.Code, rec.Body.String())
	}
	var sum Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	if sum.PhotoCount != 2 || sum.Excluded != 1 || len(sum.Missing) != 1 || sum.Missing[0].ImageID != "b" ||
		sum.Missing[0].Code != MissingNoSource || sum.PageCount == 0 || sum.Size != "20x20" ||
		sum.WidthMm != 200 || sum.DPI != DefaultDPI {
		t.Fatalf("tóm tắt sai: %+v", sum)
	}
	if sum.Pages == nil || len(sum.Pages) != sum.PageCount || sum.Missing == nil || sum.Warnings == nil {
		t.Errorf("mảng phải là [] không null: %+v", sum)
	}
	// Tất định: gọi lại ra đúng JSON cũ.
	if again := req(t, mux, "POST", path+"/album-layout/preview", nil); again.Body.String() != rec.Body.String() {
		t.Error("preview không tất định")
	}

	// cover lấy ảnh đầu, trang cuối có blankPages.
	rec = req(t, mux, "POST", path+"/album-layout/preview", map[string]any{
		"size": "30x30", "perPage": 2, "cover": true, "blankPages": 1,
	})
	if rec.Code != 200 {
		t.Fatalf("preview có bìa: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sum)
	// 2 ảnh hợp lệ: ảnh đầu làm bìa, còn 1 ảnh + trang trống → 3 trang PDF.
	if sum.PageCount != 3 || sum.PhysicalPages != 3 || sum.PerPage != 2 || !sum.Cover ||
		sum.Pages[0].Kind != "cover" || sum.Pages[2].Kind != "blank" {
		t.Errorf("bố cục có bìa sai: %+v", sum)
	}

	// Lọc theo sao/cờ.
	rec = req(t, mux, "POST", path+"/album-layout/preview", map[string]any{"minRating": 5})
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sum)
	if sum.PhotoCount != 0 || sum.PageCount != 0 || sum.Excluded != 3 {
		t.Errorf("lọc rỗng: %+v", sum)
	}
	rec = req(t, mux, "POST", path+"/album-layout", map[string]any{"minRating": 5})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "conflict") {
		t.Errorf("tạo album rỗng: %d %s", rec.Code, rec.Body.String())
	}
	rec = req(t, mux, "POST", path+"/album-layout/preview", map[string]any{"flaggedOnly": true})
	if rec.Code != 200 {
		t.Fatal(rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sum)
	if sum.PhotoCount != 1 || sum.Excluded != 2 {
		t.Errorf("lọc cờ: %+v", sum)
	}

	// Tham số sai → 400 invalid_input.
	for name, body := range map[string]any{
		"size lạ":       map[string]any{"size": "40x40"},
		"perPage 5":     map[string]any{"perPage": 5},
		"margin lớn":    map[string]any{"marginMm": 99},
		"order lạ":      map[string]any{"order": "x"},
		"cover lạ":      map[string]any{"cover": true, "coverImageId": "khong-co"},
		"imageIds lạ":   map[string]any{"imageIds": []string{"khong-co"}},
		"dpi thấp":      map[string]any{"dpi": 10},
		"blankPages âm": map[string]any{"blankPages": -1},
		"trường lạ":     `{"la":1}`,
		"json hỏng":     `{`,
	} {
		rec := req(t, mux, "POST", path+"/album-layout/preview", body)
		if rec.Code != 400 {
			t.Errorf("%s: %d %s, muốn 400", name, rec.Code, rec.Body.String())
		} else if !strings.Contains(rec.Body.String(), `"invalid_input"`) {
			t.Errorf("%s: thiếu mã invalid_input: %s", name, rec.Body.String())
		}
	}

	// Tạo việc: 202 kèm tóm tắt; job nằm trong hàng đợi với snapshot.
	rec = req(t, mux, "POST", path+"/album-layout", map[string]any{"size": "30x30", "perPage": 2, "cover": true})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("tạo việc: %d %s", rec.Code, rec.Body.String())
	}
	var made createResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil {
		t.Fatal(err)
	}
	if made.JobID == "" || made.Status != StatusQueued || made.PhotoCount != 2 || made.PageCount != 2 {
		t.Errorf("phản hồi tạo việc sai: %+v", made)
	}
	job, ok, err := repo.Claim(context.Background())
	if err != nil || !ok || job.ID != made.JobID || job.SessionID != sid || job.UserID != "u1" {
		t.Fatalf("Claim: %+v %v %v", job, ok, err)
	}
	if job.Payload.Config.Size != "30x30" || len(job.Payload.Items) != 2 ||
		job.Payload.Items[0].ImageID != "a" || !job.Payload.Items[1].Missing {
		t.Errorf("payload không chụp đúng: %+v", job.Payload)
	}
}

func TestHandlerLimitsAndLookupErrors(t *testing.T) {
	lookup := &fakeLookup{images: sampleImages()}
	_, _, mux, _ := newTestHandler(t, lookup, &fakeObjects{})
	sid := ids.New()
	// Quá số ảnh tối đa.
	big := make([]export.Image, MaxImages+1)
	for i := range big {
		big[i] = export.Image{ID: ids.New(), Filename: "x.jpg", Width: 300, Height: 200,
			Assets: map[protocol.AssetTier]string{protocol.TierPreview: "k"}}
	}
	lookup.images = big
	rec := req(t, mux, "POST", "/v1/sessions/"+sid+"/album-layout", map[string]any{"perPage": 1})
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "150") {
		t.Errorf("quá %d ảnh: %d %s", MaxImages, rec.Code, rec.Body.String())
	}
	// Buổi chụp của người khác (lookup trả ErrNotFound) → 404.
	lookup.failErr = export.ErrNotFound
	rec = req(t, mux, "POST", "/v1/sessions/"+sid+"/album-layout/preview", nil)
	if rec.Code != 404 {
		t.Errorf("không tìm thấy: %d %s", rec.Code, rec.Body.String())
	}
	// Id rác → 404; buổi rỗng → preview 200/tạo 409.
	lookup.failErr = nil
	lookup.images = []export.Image{{ID: "r", Filename: "r", Rejected: true}}
	rec = req(t, mux, "POST", "/v1/sessions/khong-phai-uuid/album-layout/preview", nil)
	if rec.Code != 404 {
		t.Errorf("id rác: %d", rec.Code)
	}
	rec = req(t, mux, "POST", "/v1/sessions/"+sid+"/album-layout/preview", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"photoCount":0`) {
		t.Errorf("buổi rỗng preview: %d %s", rec.Code, rec.Body.String())
	}
	// Repo nil → 501 not_configured.
	h := NewHandler(Deps{RequireAuth: func(next http.HandlerFunc) http.HandlerFunc { return next },
		UserID: func(context.Context) (string, bool) { return "u1", true },
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil))})
	m2 := http.NewServeMux()
	h.Register(m2)
	rec = req(t, m2, "POST", "/v1/sessions/"+sid+"/album-layout/preview", nil)
	if rec.Code != 501 || !strings.Contains(rec.Body.String(), "not_configured") {
		t.Errorf("chưa bật: %d %s", rec.Code, rec.Body.String())
	}
}

func makeJob(t *testing.T, repo *MemRepo, status Status, errMsg string, result *Result) string {
	t.Helper()
	ctx := context.Background()
	id, err := repo.Enqueue(ctx, Job{UserID: "u1", SessionID: ids.New(),
		Payload: Payload{Config: cfgOf(t, Spec{}), Items: []Item{{ImageID: "a", Filename: "a", Aspect: 1.5}}}})
	if err != nil {
		t.Fatal(err)
	}
	repo.mu.Lock()
	defer repo.mu.Unlock()
	for _, j := range repo.jobs {
		if j.ID != id {
			continue
		}
		switch status {
		case StatusDone:
			raw, _ := json.Marshal(result)
			j.Status, j.Result = StatusDone, raw
		case StatusFailed:
			j.Status, j.Error = StatusFailed, errMsg
		case StatusRunning:
			j.Status, j.Attempts = StatusRunning, 1
		}
	}
	return id
}

func TestHandlerStatusAndDownload(t *testing.T) {
	pdf := []byte("%PDF-1.4\ntest\n%%EOF\n")
	objs := &fakeObjects{data: map[string][]byte{"stored-key": pdf}}
	_, repo, mux, _ := newTestHandler(t, &fakeLookup{}, objs)

	jobID := makeJob(t, repo, StatusDone, "", &Result{
		StorageKey: "stored-key", ByteSize: int64(len(pdf)), PageCount: 2, PhysicalPages: 2,
	})
	// Status.
	rec := req(t, mux, "GET", "/v1/album-layouts/"+jobID, nil)
	if rec.Code != 200 {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var st struct {
		ID     string          `json:"id"`
		Kind   string          `json:"kind"`
		Status Status          `json:"status"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.ID != jobID || st.Kind != Kind || st.Status != StatusDone || !bytes.Contains(st.Result, []byte(`"storageKey":"stored-key"`)) {
		t.Errorf("status sai: %+v", st)
	}
	if rec := req(t, mux, "GET", "/v1/album-layouts/"+ids.New(), nil); rec.Code != 404 {
		t.Errorf("job không có: %d", rec.Code)
	}
	if rec := req(t, mux, "GET", "/v1/album-layouts/bat-ky", nil); rec.Code != 404 {
		t.Errorf("job id rác: %d", rec.Code)
	}

	// Tải PDF: đúng header, độ dài, nội dung.
	rec = req(t, mux, "GET", "/v1/album-layouts/"+jobID+"/pdf", nil)
	if rec.Code != 200 || rec.Body.String() != string(pdf) {
		t.Fatalf("tải PDF: %d %q", rec.Code, rec.Body.String())
	}
	h := rec.Header()
	if h.Get("Content-Type") != "application/pdf" || h.Get("Cache-Control") != "no-store" ||
		!strings.Contains(h.Get("Content-Disposition"), `attachment; filename="album-`) ||
		h.Get("Content-Length") != strconv.Itoa(len(pdf)) {
		t.Errorf("header tải PDF sai: %v", h)
	}

	// Chưa xong → 409; hỏng → 409 kèm câu lỗi; file hết hạn → 404.
	queued := makeJob(t, repo, StatusQueued, "", nil)
	if rec := req(t, mux, "GET", "/v1/album-layouts/"+queued+"/pdf", nil); rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "chưa xong") {
		t.Errorf("queued: %d %s", rec.Code, rec.Body.String())
	}
	failed := makeJob(t, repo, StatusFailed, "hết dung lượng", nil)
	if rec := req(t, mux, "GET", "/v1/album-layouts/"+failed+"/pdf", nil); rec.Code != 409 ||
		!strings.Contains(rec.Body.String(), "hết dung lượng") {
		t.Errorf("failed: %d %s", rec.Code, rec.Body.String())
	}
	expired := makeJob(t, repo, StatusDone, "", &Result{StorageKey: "khong-con", ByteSize: 1})
	if rec := req(t, mux, "GET", "/v1/album-layouts/"+expired+"/pdf", nil); rec.Code != 404 {
		t.Errorf("file hết hạn: %d %s", rec.Code, rec.Body.String())
	}
	// Người khác (Resolve trả ErrNotFound) → 404.
	other := NewHandler(Deps{
		Repo: repo, Objects: objs,
		RequireAuth: func(next http.HandlerFunc) http.HandlerFunc { return next },
		UserID:      func(context.Context) (string, bool) { return "u2", true },
		Resolve:     func(context.Context, *http.Request, string) (string, error) { return "", ErrNotFound },
		Log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	mOther := http.NewServeMux()
	other.Register(mOther)
	if rec := req(t, mOther, "GET", "/v1/album-layouts/"+jobID+"/pdf", nil); rec.Code != 404 {
		t.Errorf("người khác tải PDF: %d", rec.Code)
	}

	// Lỗi đọc kho không phải ErrNotFound → 500 (không lộ chi tiết).
	objs.err = errors.New("kho chết")
	if rec := req(t, mux, "GET", "/v1/album-layouts/"+jobID+"/pdf", nil); rec.Code != 500 {
		t.Errorf("kho lỗi: %d", rec.Code)
	}
}

func TestHandlerDownloadConcurrencyLimit(t *testing.T) {
	pdf := []byte("%PDF-1.4\nx\n%%EOF\n")
	objs := &fakeObjects{data: map[string][]byte{"k": pdf}, block: make(chan struct{}), opened: make(chan string, 4)}
	_, repo, mux, _ := newTestHandler(t, &fakeLookup{}, objs)
	jobID := makeJob(t, repo, StatusDone, "", &Result{StorageKey: "k", ByteSize: int64(len(pdf))})

	recs := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := range recs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			recs[i] = req(t, mux, "GET", "/v1/album-layouts/"+jobID+"/pdf", nil)
		}(i)
	}
	// Chờ cả hai lượt đã giữ suất và đang chờ kho.
	for range 2 {
		select {
		case <-objs.opened:
		case <-time.After(3 * time.Second):
			t.Fatal("hai lượt tải không bắt đầu")
		}
	}
	rec := req(t, mux, "GET", "/v1/album-layouts/"+jobID+"/pdf", nil)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" ||
		!strings.Contains(rec.Body.String(), `"rate_limited"`) {
		t.Errorf("lượt thứ ba: %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	close(objs.block)
	wg.Wait()
	for i, r := range recs {
		if r.Code != 200 || r.Body.String() != string(pdf) {
			t.Errorf("lượt %d: %d %q", i, r.Code, r.Body.String())
		}
	}
	// Suất được trả lại sau khi xong.
	objs.block = nil
	if rec := req(t, mux, "GET", "/v1/album-layouts/"+jobID+"/pdf", nil); rec.Code != 200 {
		t.Errorf("tải lại sau khi xong: %d", rec.Code)
	}
}
