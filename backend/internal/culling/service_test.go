package culling_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/culling"
	"github.com/hauph/camera/backend/internal/culling/cullingtest"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func TestMemRepoConformance(t *testing.T) {
	cullingtest.Run(t, func(*testing.T) cullingtest.Fixture {
		return cullingtest.Fixture{
			Repo:     culling.NewMemRepo(),
			NewImage: func(*testing.T) string { return ids.New() },
		}
	})
}

var t0 = time.Date(2026, 5, 2, 9, 0, 0, 0, time.UTC)

// checker vẽ ô vuông nét, level là mức sáng của ô sáng.
func checker(t *testing.T, level uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 400, 300))
	for y := range 300 {
		for x := range 400 {
			if (x/37+y/29)%2 == 0 {
				img.SetGray(x, y, color.Gray{Y: level})
			} else {
				img.SetGray(x, y, color.Gray{Y: 30})
			}
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type fakeSource struct {
	mu     sync.Mutex
	images []culling.Image
}

func (f *fakeSource) SessionOwner(_ context.Context, id string) (string, error) {
	if id != "buoi-1" {
		return "", culling.ErrNotFound
	}
	return "chu", nil
}

func (f *fakeSource) SessionImages(context.Context, string) ([]culling.Image, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]culling.Image(nil), f.images...), nil
}

type fakeObjects struct {
	mu    sync.Mutex
	files map[string][]byte
	opens map[string]int
	block chan struct{} // khác nil: Open chờ tới khi ctx bị huỷ
}

func (f *fakeObjects) Open(ctx context.Context, userID, key string) (io.ReadCloser, error) {
	f.mu.Lock()
	f.opens[key]++
	data, ok := f.files[userID+":"+key]
	block := f.block
	f.mu.Unlock()
	if block != nil {
		block <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if !ok {
		return nil, errors.New("không có file")
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func newObjects(files map[string][]byte) *fakeObjects {
	return &fakeObjects{files: files, opens: map[string]int{}}
}

func img(id string, sec int, key string) culling.Image {
	return culling.Image{
		ID: id, Format: protocol.FormatNEF, IsRaw: true, CapturedAt: t0.Add(time.Duration(sec) * time.Second),
		Assets: map[protocol.AssetTier]culling.Asset{
			protocol.TierPreview: {Provider: "managed", StorageKey: key, ByteSize: 1, Version: 1},
		},
	}
}

func start(t *testing.T, s *culling.Service) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Error("worker không dừng")
			}
		})
	}
	t.Cleanup(stop)
	return stop
}

func waitReport(t *testing.T, s *culling.Service, ok func(culling.Report) bool) culling.Report {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		rep, err := s.Report(context.Background(), "chu", "buoi-1")
		if err != nil {
			t.Fatal(err)
		}
		if ok(rep) {
			return rep
		}
		if time.Now().After(deadline) {
			t.Fatalf("hết giờ chờ, báo cáo cuối: %+v", rep)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// clock chạy nhanh gấp nhiều lần để không phải chờ thật giữa các lần thử lại.
func fastClock() func() time.Time {
	begin := time.Now()
	return func() time.Time { return t0.Add(time.Since(begin) * 2000) }
}

func TestServiceEndToEnd(t *testing.T) {
	src := &fakeSource{images: []culling.Image{
		img("toi", 0, "toi"), img("dep", 1, "dep"),
		img("raw", 2, "raw"), img("hong", 3, "hong"), img("mat", 4, "mat"),
	}}
	onCard := img("tren-the", 5, "")
	onCard.Assets = nil
	onDrive := img("tren-drive", 6, "x")
	onDrive.Assets[protocol.TierPreview] = culling.Asset{Provider: "google_drive", StorageKey: "x"}
	src.images = append(src.images, onCard, onDrive)

	good := checker(t, 200)
	obj := newObjects(map[string][]byte{
		"chu:toi": checker(t, 60), "chu:dep": good,
		"chu:raw": []byte("II*\x00NEF"), "chu:hong": good[:200],
	})
	// Lease mặc định tính bằng đồng hồ nhanh nên phải nới ra.
	s := culling.NewService(culling.NewMemRepo(), src, obj, nil, culling.Config{
		PollInterval: 2 * time.Millisecond, Now: fastClock(), Lease: 1000 * time.Hour,
	})

	rep, err := s.Report(context.Background(), "chu", "buoi-1")
	if err != nil || rep.Status != (culling.Counts{Skipped: 2}) {
		t.Fatalf("trước khi phân tích: %+v, %v", rep, err)
	}
	start(t, s)
	if n, err := s.Analyze(context.Background(), "chu", "buoi-1"); err != nil || n != 5 {
		t.Fatalf("Analyze = %d, %v", n, err)
	}
	rep = waitReport(t, s, func(r culling.Report) bool { return r.Status.Pending == 0 })
	if rep.Status != (culling.Counts{Done: 2, Failed: 2, Skipped: 3}) {
		t.Errorf("trạng thái %+v", rep.Status)
	}
	if len(rep.Images) != 2 || rep.Images[0].ImageID != "toi" || rep.Images[1].ImageID != "dep" {
		t.Fatalf("ảnh %+v", rep.Images)
	}
	if len(rep.Images[0].Flags) != 1 || rep.Images[0].Flags[0] != culling.FlagUnderexposed {
		t.Errorf("cờ của ảnh tối: %v", rep.Images[0].Flags)
	}
	if len(rep.Groups) != 1 || rep.Groups[0].BestImageID != "dep" {
		t.Errorf("nhóm %+v", rep.Groups)
	}

	// File không mở được thì thử đủ số lần; file hỏng hoặc RAW thì chỉ một lần.
	obj.mu.Lock()
	for key, want := range map[string]int{"mat": 3, "hong": 1, "raw": 1, "dep": 1} {
		if obj.opens[key] != want {
			t.Errorf("%s: mở %d lần, muốn %d", key, obj.opens[key], want)
		}
	}
	obj.mu.Unlock()
}

func TestNewPreviewInvalidatesResult(t *testing.T) {
	src := &fakeSource{images: []culling.Image{img("a", 0, "a")}}
	obj := newObjects(map[string][]byte{"chu:a": checker(t, 200)})
	s := culling.NewService(culling.NewMemRepo(), src, obj, nil, culling.Config{PollInterval: 2 * time.Millisecond})
	start(t, s)
	ctx := context.Background()
	done := func(r culling.Report) bool { return r.Status.Done == 1 }
	if _, err := s.Analyze(ctx, "chu", "buoi-1"); err != nil {
		t.Fatal(err)
	}
	before := waitReport(t, s, done)
	if n, _ := s.Analyze(ctx, "chu", "buoi-1"); n != 0 {
		t.Errorf("phân tích lại %d ảnh không đổi", n)
	}

	// Cùng khoá, cùng kích thước khai báo, chỉ khác phiên bản.
	src.mu.Lock()
	next := img("a", 0, "a")
	next.Assets[protocol.TierPreview] = culling.Asset{Provider: "managed", StorageKey: "a", ByteSize: 1, Version: 2}
	src.images = []culling.Image{next}
	src.mu.Unlock()
	obj.mu.Lock()
	obj.files["chu:a"] = checker(t, 60)
	obj.mu.Unlock()

	rep, err := s.Report(ctx, "chu", "buoi-1")
	if err != nil || len(rep.Images) != 0 || rep.Status != (culling.Counts{}) {
		t.Errorf("kết quả của preview cũ vẫn được trả: %+v, %v", rep, err)
	}
	if n, _ := s.Analyze(ctx, "chu", "buoi-1"); n != 1 {
		t.Errorf("xếp hàng %d, muốn 1", n)
	}
	after := waitReport(t, s, done)
	if after.Images[0].Exposure.Mean >= before.Images[0].Exposure.Mean {
		t.Errorf("vẫn là số đo cũ: %+v", after.Images[0])
	}
}

// Tắt server giữa chừng: việc trở lại hàng đợi ngay, không mất lượt thử, và tiến
// trình mới làm tiếp trên cùng Repo.
func TestShutdownThenResume(t *testing.T) {
	src := &fakeSource{images: []culling.Image{img("a", 0, "a")}}
	obj := newObjects(map[string][]byte{"chu:a": checker(t, 200)})
	obj.block = make(chan struct{})
	repo := culling.NewMemRepo()
	cfg := culling.Config{PollInterval: 2 * time.Millisecond, MaxAttempts: 1}

	first := culling.NewService(repo, src, obj, nil, cfg)
	stop := start(t, first)
	if _, err := first.Analyze(context.Background(), "chu", "buoi-1"); err != nil {
		t.Fatal(err)
	}
	<-obj.block
	stop()

	obj.mu.Lock()
	obj.block = nil
	obj.mu.Unlock()
	second := culling.NewService(repo, src, obj, nil, cfg)
	start(t, second)
	waitReport(t, second, func(r culling.Report) bool { return r.Status.Done == 1 })
}

func TestStoreSource(t *testing.T) {
	ctx := context.Background()
	st := memory.New(ids.New, time.Now)
	sess, err := st.CreateSession(ctx, "chu", "Lễ cưới", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	res, err := st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{
		{ClientID: "1", Filename: "1.NEF", Format: protocol.FormatNEF, IsRaw: true, CapturedAt: t0},
		{ClientID: "2", Filename: "2.JPG", Format: protocol.FormatJPEG, CapturedAt: t0},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SoftDeleteImage(ctx, res.IDs["2"]); err != nil {
		t.Fatal(err)
	}
	src := culling.StoreSource{Store: st}
	if owner, err := src.SessionOwner(ctx, sess.ID); err != nil || owner != "chu" {
		t.Errorf("chủ %q, %v", owner, err)
	}
	if _, err := src.SessionOwner(ctx, "khong-co"); !errors.Is(err, culling.ErrNotFound) {
		t.Errorf("lỗi %v", err)
	}
	images, err := src.SessionImages(ctx, sess.ID)
	if err != nil || len(images) != 1 || images[0].ID != res.IDs["1"] || !images[0].IsRaw {
		t.Errorf("ảnh %+v, %v", images, err)
	}
}

type userKey struct{}

func server(s *culling.Service) http.Handler {
	mux := http.NewServeMux()
	culling.NewHandler(culling.Deps{
		Service: s,
		RequireAuth: func(next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				id := r.Header.Get("X-User")
				if id == "" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				next(w, r.WithContext(context.WithValue(r.Context(), userKey{}, id)))
			}
		},
		UserID: func(ctx context.Context) (string, bool) {
			id, ok := ctx.Value(userKey{}).(string)
			return id, ok
		},
	}).Register(mux)
	return mux
}

func TestHTTP(t *testing.T) {
	src := &fakeSource{images: []culling.Image{img("a", 0, "a")}}
	on := server(culling.NewService(culling.NewMemRepo(), src, newObjects(nil), nil, culling.Config{}))
	off := server(culling.NewService(culling.NewMemRepo(), src, nil, nil, culling.Config{}))
	const get, post = "/v1/sessions/buoi-1/culling", "/v1/sessions/buoi-1/culling/analyze"

	for _, tc := range []struct {
		name         string
		h            http.Handler
		method, path string
		user, body   string
		status       int
		contains     string
	}{
		{"chưa đăng nhập GET", on, "GET", get, "", "", 401, ""},
		{"chưa đăng nhập POST", on, "POST", post, "", "", 401, ""},
		{"của người khác GET", on, "GET", get, "ke-la", "", 404, `"code":"not_found"`},
		{"của người khác POST", on, "POST", post, "ke-la", "", 404, `"code":"not_found"`},
		{"không tồn tại", on, "GET", "/v1/sessions/x/culling", "chu", "", 404, `"code":"not_found"`},
		{"trường lạ", on, "POST", post, "chu", `{"force":true}`, 400, `"code":"invalid_input"`},
		{"body quá lớn", on, "POST", post, "chu", `{` + strings.Repeat(" ", 4096) + `}`, 400, `"code":"invalid_input"`},
		{"mảng rỗng chứ không null", on, "GET", get, "chu", "", 200,
			`{"status":{"done":0,"pending":0,"failed":0,"skipped":0},"images":[],"groups":[]}`},
		{"phân tích", on, "POST", post, "chu", "", 202, `{"queued":1}`},
		{"gọi lại", on, "POST", post, "chu", "{}", 202, `{"queued":0}`},
		{"đang chờ", on, "GET", get, "chu", "", 200, `"pending":1`},
		{"chưa bật lưu trữ", off, "POST", post, "chu", "", 501, `"code":"not_configured"`},
		{"chưa bật vẫn đọc được", off, "GET", get, "chu", "", 200, `"images":[]`},
		{"chưa bật, của người khác", off, "POST", post, "ke-la", "", 404, `"code":"not_found"`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("X-User", tc.user)
		w := httptest.NewRecorder()
		tc.h.ServeHTTP(w, req)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body)
		}
	}
}

// Tên trường là hợp đồng với app; đổi struct Go không được âm thầm đổi JSON.
func TestReportJSONShape(t *testing.T) {
	b, err := json.Marshal(culling.Report{
		Images: []culling.ImageReport{{ImageID: "a", Sharpness: 0.5, Flags: []culling.Flag{culling.FlagBlurry}}},
		Groups: []culling.Group{{ID: "g", ImageIDs: []string{"a", "b"}, BestImageID: "a", Reasons: []string{"r"}}},
	})
	want := `{"status":{"done":0,"pending":0,"failed":0,"skipped":0},` +
		`"images":[{"imageId":"a","sharpness":0.5,"exposure":{"mean":0,"clippedHighlights":0,"clippedShadows":0},"flags":["blurry"]}],` +
		`"groups":[{"id":"g","imageIds":["a","b"],"bestImageId":"a","reasons":["r"]}]}`
	if err != nil || string(b) != want {
		t.Errorf("%s\n%v", b, err)
	}
}
