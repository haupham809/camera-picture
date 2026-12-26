// Package observe là phần nhìn vào server lúc đang chạy: log mỗi request, số đo dạng
// Prometheus, và trạng thái sẵn sàng.
//
// Luật chung: chỉ ghi MẪU route ("/g/{token}"), không bao giờ ghi đường dẫn thật. Đường
// dẫn album chứa token, và ai đọc được log hay số đo sẽ mở được album của khách.
package observe

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
)

// unmatched gộp mọi request không khớp route nào. Máy quét lỗ hổng thử hàng nghìn đường
// dẫn, mỗi đường một nhãn thì số đo phình không giới hạn.
const unmatched = "unmatched"

// HTTP bọc toàn bộ API: chặn panic, đếm và ghi log từng request.
func HTTP(next http.Handler, m *Metrics, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := newRequestID()
		// Người dùng báo lỗi kèm mã này thì tìm được đúng dòng log.
		w.Header().Set("X-Request-Id", id)
		rec := &recorder{ResponseWriter: w}
		m.inFlight.Add(1)

		aborted := false
		defer func() {
			m.inFlight.Add(-1)
			// ServeMux ghi mẫu vào chính r này, nên chỉ đọc được sau khi nó chạy xong.
			method, route := routeOf(r)
			took := time.Since(start)
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			m.observe(method, route, status, took)

			if (route == "/healthz" || route == "/readyz") && status < 500 {
				return // vài giây một lần, chỉ làm trôi mất những dòng đáng đọc
			}
			level := slog.LevelInfo
			if status >= 500 {
				level = slog.LevelError
			}
			attrs := []any{
				"id", id, "method", method, "route", route,
				"status", status, "ms", took.Milliseconds(), "bytes", rec.bytes,
			}
			if aborted {
				attrs = append(attrs, "aborted", true)
			}
			log.Log(r.Context(), level, "request", attrs...)
		}()

		defer func() {
			p := recover()
			if p == nil {
				return
			}
			started := rec.status != 0
			if p == http.ErrAbortHandler {
				// Handler cố ý cắt kết nối (ZIP hỏng giữa chừng), không phải lỗi lập trình.
				aborted = true
				panic(p)
			}
			_, route := routeOf(r)
			log.Error("panic trong handler", "id", id, "route", route, "panic", p, "stack", string(debug.Stack()))
			if started {
				// Phản hồi đã gửi một phần: kết thúc êm là để client tin một file cụt.
				aborted = true
				rec.status = http.StatusInternalServerError
				panic(http.ErrAbortHandler)
			}
			h := rec.Header()
			for _, k := range []string{"Content-Length", "Content-Encoding", "Content-Disposition", "ETag", "Cache-Control"} {
				h.Del(k)
			}
			h.Set("Content-Type", "application/json; charset=utf-8")
			rec.WriteHeader(http.StatusInternalServerError)
			_ = json.NewEncoder(rec).Encode(protocol.ErrorResponse{
				Code: protocol.ErrCodeInternal, Message: "lỗi máy chủ",
			})
		}()

		next.ServeHTTP(rec, r)
	})
}

// routeOf trả nhãn đã biết trước. Method cũng do người gọi đặt tuỳ ý nên không được chép
// thẳng vào nhãn.
func routeOf(r *http.Request) (method, route string) {
	method = "OTHER"
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions:
		method = r.Method
	}
	if r.Pattern == "" {
		return method, unmatched
	}
	if _, path, ok := strings.Cut(r.Pattern, " "); ok {
		return method, path
	}
	return method, r.Pattern
}

func newRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// recorder nhớ mã trạng thái và số byte. Unwrap để http.ResponseController vẫn chạm được
// kết nối thật: SSE và ZIP sống nhờ Flush và SetWriteDeadline.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *recorder) WriteHeader(status int) {
	// 1xx chỉ là thông báo giữa chừng, mã thật tới sau.
	if r.status == 0 && status >= 200 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}
