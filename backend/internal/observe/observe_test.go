package observe

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newServer(t *testing.T) (*httptest.Server, *Metrics, *syncBuffer) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /g/{token}", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "album") })
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /panic", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", "attachment")
		panic("hỏng")
	})
	mux.HandleFunc("GET /panic-late", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "một nửa")
		_ = http.NewResponseController(w).Flush()
		panic("hỏng giữa chừng")
	})
	mux.HandleFunc("GET /stream", func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		if err := rc.SetWriteDeadline(time.Now().Add(time.Minute)); err != nil {
			t.Errorf("SetWriteDeadline: %v", err)
		}
		_, _ = io.WriteString(w, "data: 1\n")
		if err := rc.Flush(); err != nil {
			t.Errorf("Flush: %v", err)
		}
		<-r.Context().Done()
	})
	m, logs := NewMetrics(), &syncBuffer{}
	srv := httptest.NewUnstartedServer(HTTP(mux, m, slog.New(slog.NewJSONHandler(logs, nil))))
	srv.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	srv.Start()
	t.Cleanup(srv.Close)
	return srv, m, logs
}

func scrape(m *Metrics) string {
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	return w.Body.String()
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("quá lâu mà chưa thấy: %s", what)
}

// Token album nằm trong đường dẫn, bí mật có thể nằm trong query: cả hai không được lọt
// vào số đo hay log.
func TestSecretsStayOutOfLogsAndMetrics(t *testing.T) {
	srv, m, logs := newServer(t)
	for _, p := range []string{"/g/bimat-1?password=bimat-2", "/khong-co/bimat-3"} {
		req, _ := http.NewRequest("GET", srv.URL+p, nil)
		req.Header.Set("Authorization", "Bearer bimat-4")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.Header.Get("X-Request-Id") == "" {
			t.Error("thiếu X-Request-Id")
		}
	}
	req, _ := http.NewRequest("BIMAT-5", srv.URL+"/g/x", nil)
	if resp, err := http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	} else {
		_ = resp.Body.Close()
	}

	eventually(t, "ba dòng log", func() bool { return strings.Count(logs.String(), `"msg":"request"`) == 3 })
	out := scrape(m)
	for name, s := range map[string]string{"log": logs.String(), "số đo": out} {
		if strings.Contains(strings.ToLower(s), "bimat") {
			t.Errorf("%s chứa bí mật:\n%s", name, s)
		}
	}
	for _, want := range []string{
		`hfoto_http_requests_total{method="GET",route="/g/{token}",status="200"} 1`,
		`hfoto_http_requests_total{method="GET",route="unmatched",status="404"} 1`,
		`hfoto_http_request_duration_seconds_bucket{method="GET",route="/g/{token}",le="+Inf"} 1`,
		`hfoto_http_request_duration_seconds_count{method="GET",route="/g/{token}"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("thiếu %q trong:\n%s", want, out)
		}
	}
}

func TestHealthChecksAreCountedButNotLogged(t *testing.T) {
	srv, m, logs := newServer(t)
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	eventually(t, "số đo của /healthz", func() bool { return strings.Contains(scrape(m), `route="/healthz",status="200"} 1`) })
	if s := logs.String(); s != "" {
		t.Errorf("healthz bị ghi log: %s", s)
	}
}

func TestPanicBecomes500(t *testing.T) {
	srv, m, logs := newServer(t)
	resp, err := http.Get(srv.URL + "/panic")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 500 || !strings.Contains(string(body), `"code":"internal"`) || strings.Contains(string(body), "hỏng") {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Disposition") != "" {
		t.Error("lỗi vẫn mang header của file tải về")
	}
	eventually(t, "log panic", func() bool {
		return strings.Contains(logs.String(), "panic trong handler") && strings.Contains(scrape(m), `route="/panic",status="500"} 1`)
	})
}

// Đã gửi một nửa rồi mới panic: kết nối phải đứt, không được trông như tải xong.
func TestPanicAfterPartialResponseBreaksConnection(t *testing.T) {
	srv, m, _ := newServer(t)
	resp, err := http.Get(srv.URL + "/panic-late")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Error("client đọc hết mà không thấy lỗi")
	}
	eventually(t, "đếm là 500", func() bool { return strings.Contains(scrape(m), `route="/panic-late",status="500"} 1`) })
}

// SSE cần Flush và SetWriteDeadline đi xuyên qua lớp bọc.
func TestStreamingWorksThroughWrapper(t *testing.T) {
	srv, m, _ := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if line, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil || line != "data: 1\n" {
		t.Fatalf("%q, %v", line, err)
	}
	if !strings.Contains(scrape(m), "hfoto_http_requests_in_flight 1\n") {
		t.Error("kết nối đang mở không được đếm")
	}
}

func TestLabelsAreEscaped(t *testing.T) {
	w := &Writer{}
	w.Sample("x", 1.5, "a", "b\"\\\n")
	if got := w.buf.String(); got != `x{a="b\"\\\n"} 1.5`+"\n" {
		t.Errorf("%q", got)
	}
}

func TestReadiness(t *testing.T) {
	var calls atomic.Int32
	var failing atomic.Bool
	logs := &syncBuffer{}
	r := NewReadiness(slog.New(slog.NewTextHandler(logs, nil)),
		Check{"postgres", func(context.Context) error {
			calls.Add(1)
			if failing.Load() {
				return errors.New("chi tiết nội bộ")
			}
			return nil
		}})
	get := func() (int, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
		return w.Code, w.Body.String()
	}

	for range 5 {
		if code, _ := get(); code != 200 {
			t.Fatalf("code %d", code)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("hỏi phụ thuộc %d lần, muốn 1 vì có cache", n)
	}

	failing.Store(true)
	r.ttl = 0
	code, body := get()
	if code != 503 || strings.Contains(body, "postgres") || strings.Contains(body, "chi tiết") {
		t.Errorf("%d %q", code, body)
	}
	get()
	if n := strings.Count(logs.String(), "phụ thuộc không trả lời"); n != 1 {
		t.Errorf("ghi log %d lần cho một lần hỏng", n)
	}

	failing.Store(false)
	if code, _ := get(); code != 200 {
		t.Errorf("không hồi lại: %d", code)
	}
	r.Drain()
	if code, _ := get(); code != 503 {
		t.Errorf("đang tắt mà vẫn sẵn sàng: %d", code)
	}
}

func TestReadinessDoesNotHangOnStuckDependency(t *testing.T) {
	r := NewReadiness(slog.New(slog.DiscardHandler), Check{"kẹt", func(context.Context) error { select {} }})
	r.timeout = 30 * time.Millisecond
	w := httptest.NewRecorder()
	start := time.Now()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/readyz", nil))
	if w.Code != 503 || time.Since(start) > 2*time.Second {
		t.Errorf("%d sau %v", w.Code, time.Since(start))
	}
}
