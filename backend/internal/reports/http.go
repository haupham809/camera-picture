package reports

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	codeRateLimited = "rate_limited"

	// Hạn tốc độ nhẹ: đủ cho việc đổi qua lại các khoảng và tải CSV, không để
	// một vòng lặp lỗi quét liên tục qua bảng đơn.
	rateWindow = 15 * time.Minute
	rateMax    = 120
)

// Deps là mọi thứ package cần từ bên ngoài.
type Deps struct {
	Repo        Repo
	Now         func() time.Time
	RequireAuth func(http.HandlerFunc) http.HandlerFunc
	UserID      func(context.Context) (string, bool)
	// Resolve đổi actor đã đăng nhập thành chủ studio sau khi kiểm quyền trên
	// studioID (chủ tài khoản gốc của studio). Người ngoài nhận ErrNotFound.
	Resolve func(ctx context.Context, actorID, studioID, action string) (ownerID string, err error)
	Log     *slog.Logger
}

// Handler phục vụ báo cáo JSON và CSV cho chủ studio.
type Handler struct {
	d       Deps
	limiter *rateLimiter
}

func New(d Deps) (*Handler, error) {
	if d.Repo == nil || d.RequireAuth == nil || d.UserID == nil {
		return nil, errors.New("reports: thiếu Repo, RequireAuth hoặc UserID")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Handler{d: d, limiter: newRateLimiter()}, nil
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/studios/{studioID}/reports", h.owner(h.report))
	mux.HandleFunc("GET /v1/studios/{studioID}/reports.csv", h.owner(h.reportCSV))
}

func (h *Handler) owner(next func(w http.ResponseWriter, r *http.Request, ownerID string) error) http.HandlerFunc {
	return h.d.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actorID, ok := h.d.UserID(r.Context())
		if !ok {
			fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
			return
		}
		ownerID := actorID
		if h.d.Resolve != nil {
			var err error
			ownerID, err = h.d.Resolve(r.Context(), actorID, r.PathValue("studioID"), AccessFinance)
			if err != nil {
				h.fail(w, r, err)
				return
			}
		}
		if ok, retry := h.limiter.allow(actorID, h.d.Now().UTC(), rateWindow, rateMax); !ok {
			h.fail(w, r, rateError{retryAfter: retry})
			return
		}
		if err := next(w, r, ownerID); err != nil {
			h.fail(w, r, err)
		}
	})
}

func (h *Handler) load(r *http.Request, ownerID string) (Report, error) {
	q := r.URL.Query()
	query, err := ParseQuery(q.Get("from"), q.Get("to"), q.Get("groupBy"), h.d.Now())
	if err != nil {
		return Report{}, err
	}
	rep, err := h.d.Repo.StudioReport(r.Context(), ownerID, query)
	if err != nil {
		return Report{}, err
	}
	rep.GeneratedAt = h.d.Now().UTC()
	return rep, nil
}

func (h *Handler) report(w http.ResponseWriter, r *http.Request, ownerID string) error {
	rep, err := h.load(r, ownerID)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, rep)
	return nil
}

func (h *Handler) reportCSV(w http.ResponseWriter, r *http.Request, ownerID string) error {
	rep, err := h.load(r, ownerID)
	if err != nil {
		return err
	}
	data, err := ReportCSV(rep)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("bao-cao-doanh-thu-%s-%s.csv", rep.From.Format("20060102"), rep.To.Format("20060102"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

// ReportCSV xuất cùng bộ số liệu ra CSV UTF-8 có BOM để Excel đọc đúng tiếng
// Việt. Số tiền là số nguyên VND không dấu phân cách nghìn: Excel mọi miền đọc
// thành số, không bị nhầm dấu chấm/dấu phẩy thập phân.
func ReportCSV(rep Report) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("\xEF\xBB\xBF")
	cw := csv.NewWriter(&buf)
	write := func(row ...string) error { return cw.Write(row) }
	if err := write("Nhóm", "Mục", "Kỳ", "Số lượng", "Số tiền (VND)"); err != nil {
		return nil, err
	}
	n := func(v int) string { return strconv.Itoa(v) }
	money := func(v int64) string { return strconv.FormatInt(v, 10) }
	s := rep.Summary
	rows := [][]string{
		{"Tổng quan", "Doanh thu đã thu", "", n(s.RevenueOrders), money(s.RevenueReceived)},
		{"Tổng quan", "Đơn tạo mới", "", n(s.NewOrders), money(s.NewOrderValue)},
		{"Tổng quan", "Giá trị trung bình mỗi đơn", "", "", money(s.AvgOrderValue)},
		{"Tổng quan", "Đơn chưa thu", "", n(s.UnpaidOrders), money(s.AmountDue)},
		{"Tổng quan", "Cọc đặt lịch đã nhận", "", n(s.DepositsCount), money(s.DepositsReceived)},
		{"Tổng quan", "Giá trị đặt lịch dự kiến còn lại", "", "", money(s.BookingExpectedRemaining)},
		{"Đặt lịch", "Tổng yêu cầu", "", n(rep.Bookings.ByStatus.Total), ""},
		{"Đặt lịch", "Chờ xác nhận", "", n(rep.Bookings.ByStatus.Pending), ""},
		{"Đặt lịch", "Đã xác nhận", "", n(rep.Bookings.ByStatus.Confirmed), ""},
		{"Đặt lịch", "Hoàn tất", "", n(rep.Bookings.ByStatus.Completed), ""},
		{"Đặt lịch", "Đã huỷ", "", n(rep.Bookings.ByStatus.Cancelled), ""},
	}
	group := "Theo ngày"
	if rep.GroupBy == GroupMonth {
		group = "Theo tháng"
	}
	for _, b := range rep.Series {
		rows = append(rows,
			[]string{group, "Doanh thu đã thu", b.Bucket, n(b.RevenueOrders), money(b.Revenue)},
			[]string{group, "Đơn tạo mới", b.Bucket, n(b.NewOrders), money(b.NewOrderValue)},
			[]string{group, "Cọc đặt lịch đã nhận", b.Bucket, n(b.DepositCount), money(b.Deposits)},
		)
	}
	for _, sz := range rep.BySize {
		name := sz.Label
		if name == "" {
			name = sz.Key
		}
		rows = append(rows, []string{"Theo cỡ in", name, "", n(sz.Quantity), money(sz.Amount)})
	}
	for _, sv := range rep.ByService {
		rows = append(rows, []string{"Theo dịch vụ", serviceKindText(sv.Kind), "", n(sv.Quantity), money(sv.Amount)})
	}
	for _, p := range rep.ByPackage {
		rows = append(rows, []string{"Theo gói", p.Name, "", n(p.Requests), money(p.Value)})
	}
	for _, row := range rows {
		if err := write(row...); err != nil {
			return nil, err
		}
	}
	cw.Flush()
	return buf.Bytes(), cw.Error()
}

func serviceKindText(kind string) string {
	switch kind {
	case "print":
		return "Bản in"
	case "digital":
		return "Bản số"
	}
	return kind
}

// ---- JSON & lỗi ----

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	respond(w, status, protocol.ErrorResponse{Code: code, Message: msg})
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	var re rateError
	if errors.As(err, &re) {
		secs := max(1, int(re.retryAfter.Round(time.Second)/time.Second))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		fail(w, http.StatusTooManyRequests, codeRateLimited, "bạn thử quá nhiều lần, hãy đợi ít phút rồi thử lại")
		return
	}
	switch {
	case errors.Is(err, ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, ErrForbidden):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "không đủ quyền")
	case errors.Is(err, ErrInvalid):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	default:
		if !errors.Is(err, context.Canceled) {
			h.d.Log.Error("lỗi báo cáo", "route", r.Pattern, "err", err)
		}
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

// ---- hạn tốc độ trong RAM ----

type rateError struct{ retryAfter time.Duration }

func (rateError) Error() string { return "thử quá nhiều lần" }

type rateHit struct {
	start time.Time
	count int
}

type rateLimiter struct {
	mu   sync.Mutex
	hits map[string]rateHit
}

func newRateLimiter() *rateLimiter { return &rateLimiter{hits: map[string]rateHit{}} }

func (l *rateLimiter) allow(key string, now time.Time, window time.Duration, limit int) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 5000 {
		for k, h := range l.hits {
			if now.Sub(h.start) >= window {
				delete(l.hits, k)
			}
		}
	}
	h, ok := l.hits[key]
	if !ok || now.Sub(h.start) >= window {
		l.hits[key] = rateHit{start: now, count: 1}
		return true, 0
	}
	h.count++
	l.hits[key] = h
	if h.count > limit {
		return false, h.start.Add(window).Sub(now)
	}
	return true, 0
}
