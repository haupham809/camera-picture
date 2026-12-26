package observe

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Tự viết định dạng văn bản của Prometheus thay vì kéo client_golang: ở đây chỉ cần vài
// bộ đếm và một histogram, còn thư viện kia mang theo cả chục phụ thuộc gián tiếp.

// buckets tính bằng giây. Trải tới 30 vì xuất ảnh album và ZIP vốn chậm.
var buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

const collectTimeout = 2 * time.Second

type routeKey struct{ method, route string }

type requestKey struct {
	routeKey
	status int
}

type histogram struct {
	counts []uint64 // theo từng khoảng, chưa cộng dồn
	sum    float64
	count  uint64
}

type Metrics struct {
	started  time.Time
	inFlight atomic.Int64

	mu         sync.Mutex
	requests   map[requestKey]uint64
	latency    map[routeKey]*histogram
	collectors []func(context.Context, *Writer)
}

func NewMetrics() *Metrics {
	return &Metrics{
		started:  time.Now(),
		requests: map[requestKey]uint64{},
		latency:  map[routeKey]*histogram{},
	}
}

// Collect đăng ký số đo chỉ tính lúc có người hỏi, ví dụ độ dài hàng đợi.
func (m *Metrics) Collect(f func(context.Context, *Writer)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.collectors = append(m.collectors, f)
}

func (m *Metrics) observe(method, route string, status int, took time.Duration) {
	k := routeKey{method, route}
	s := took.Seconds()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[requestKey{k, status}]++
	h := m.latency[k]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(buckets))}
		m.latency[k] = h
	}
	h.count++
	h.sum += s
	if i, _ := slices.BinarySearch(buckets, s); i < len(buckets) {
		h.counts[i]++
	}
}

// ServeHTTP trả số đo. Chỉ gắn vào cổng nội bộ: số đo cho biết lượng khách và nhịp làm
// việc của cả dịch vụ.
func (m *Metrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	out := &Writer{}
	m.writeHTTP(out)
	m.writeProcess(out)

	m.mu.Lock()
	collectors := slices.Clone(m.collectors)
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), collectTimeout)
	defer cancel()
	for _, f := range collectors {
		f(ctx, out)
	}

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write(out.buf.Bytes())
}

func (m *Metrics) writeHTTP(out *Writer) {
	m.mu.Lock()
	defer m.mu.Unlock()

	out.Family("hfoto_http_requests_total", "counter", "Số request đã trả lời.")
	byRoute := func(a, b routeKey) int {
		return cmp.Or(cmp.Compare(a.route, b.route), cmp.Compare(a.method, b.method))
	}
	for _, k := range slices.SortedFunc(maps.Keys(m.requests), func(a, b requestKey) int {
		return cmp.Or(byRoute(a.routeKey, b.routeKey), cmp.Compare(a.status, b.status))
	}) {
		out.Sample("hfoto_http_requests_total", float64(m.requests[k]),
			"method", k.method, "route", k.route, "status", strconv.Itoa(k.status))
	}

	out.Family("hfoto_http_request_duration_seconds", "histogram", "Thời gian trả lời.")
	for _, k := range slices.SortedFunc(maps.Keys(m.latency), byRoute) {
		h := m.latency[k]
		var sum uint64
		for i, le := range buckets {
			sum += h.counts[i]
			out.Sample("hfoto_http_request_duration_seconds_bucket", float64(sum),
				"method", k.method, "route", k.route, "le", formatFloat(le))
		}
		out.Sample("hfoto_http_request_duration_seconds_bucket", float64(h.count),
			"method", k.method, "route", k.route, "le", "+Inf")
		out.Sample("hfoto_http_request_duration_seconds_sum", h.sum, "method", k.method, "route", k.route)
		out.Sample("hfoto_http_request_duration_seconds_count", float64(h.count), "method", k.method, "route", k.route)
	}

	out.Gauge("hfoto_http_requests_in_flight", "Số request đang mở, gồm cả kết nối SSE.", float64(m.inFlight.Load()))
}

func (m *Metrics) writeProcess(out *Writer) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	out.Gauge("hfoto_process_start_time_seconds", "Lúc tiến trình khởi động, giây Unix.", float64(m.started.Unix()))
	out.Gauge("hfoto_goroutines", "Số goroutine.", float64(runtime.NumGoroutine()))
	out.Gauge("hfoto_heap_bytes", "Bộ nhớ heap đang dùng.", float64(ms.HeapAlloc))
}

// Writer dựng văn bản theo định dạng Prometheus 0.0.4.
type Writer struct{ buf bytes.Buffer }

func (w *Writer) Family(name, kind, help string) {
	fmt.Fprintf(&w.buf, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, kind)
}

// Sample ghi một dòng; labels là các cặp tên, giá trị.
func (w *Writer) Sample(name string, value float64, labels ...string) {
	w.buf.WriteString(name)
	for i := 0; i+1 < len(labels); i += 2 {
		sep := ","
		if i == 0 {
			sep = "{"
		}
		fmt.Fprintf(&w.buf, `%s%s="%s"`, sep, labels[i], labelEscaper.Replace(labels[i+1]))
	}
	if len(labels) > 1 {
		w.buf.WriteByte('}')
	}
	w.buf.WriteString(" " + formatFloat(value) + "\n")
}

func (w *Writer) Gauge(name, help string, value float64) {
	w.Family(name, "gauge", help)
	w.Sample(name, value)
}

func (w *Writer) Counter(name, help string, value float64) {
	w.Family(name, "counter", help)
	w.Sample(name, value)
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
