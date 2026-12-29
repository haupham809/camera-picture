package albumlayout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/imaging/geometry"
	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	maxBodyBytes = 64 << 10
	// maxPDFDownloads giới hạn số lượt tải PDF cùng lúc trong một tiến trình,
	// giống 2 lượt ZIP của công thức xuất.
	maxPDFDownloads = 2
	pdfStall        = 2 * time.Minute
)

// Opener là phần đọc file đã ghi của kho managed.
type Opener interface {
	Open(ctx context.Context, userID, storageKey string) (io.ReadCloser, error)
}

// Deps là phụ thuộc của các route dàn trang album.
type Deps struct {
	// Repo nil khi bản triển khai chưa bật lưu trữ managed → 501 not_configured.
	Repo   Repo
	Lookup export.Lookup
	// Objects đọc PDF đã dàn trang để tải về. nil thì route tải trả 501.
	Objects Opener
	// Wake gọi sau khi xếp hàng, thường là Worker.Wake.
	Wake        func()
	RequireAuth func(http.HandlerFunc) http.HandlerFunc
	UserID      func(context.Context) (string, bool)
	// Resolve đổi actor thành chủ studio của tài nguyên sau khi kiểm quyền.
	Resolve func(ctx context.Context, r *http.Request, actorID string) (string, error)
	Log     *slog.Logger
}

type Handler struct {
	d         Deps
	downloads chan struct{}
}

func NewHandler(d Deps) *Handler {
	if d.Wake == nil {
		d.Wake = func() {}
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Handler{d: d, downloads: make(chan struct{}, maxPDFDownloads)}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/sessions/{id}/album-layout/preview", h.route(h.preview))
	mux.HandleFunc("POST /v1/sessions/{id}/album-layout", h.route(h.create))
	mux.HandleFunc("GET /v1/album-layouts/{id}", h.route(h.status))
	mux.HandleFunc("GET /v1/album-layouts/{id}/pdf", h.route(h.download))
}

func (h *Handler) route(next func(w http.ResponseWriter, r *http.Request, userID, id string)) http.HandlerFunc {
	return h.d.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := h.d.UserID(r.Context())
		if !ok {
			fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
			return
		}
		if h.d.Repo == nil {
			fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "dàn trang album chưa được bật")
			return
		}
		id := r.PathValue("id")
		if !uuidRe.MatchString(id) {
			h.failErr(w, ErrNotFound, "")
			return
		}
		if h.d.Resolve != nil {
			ownerID, err := h.d.Resolve(r.Context(), r, userID)
			if err != nil {
				h.failErr(w, err, "")
				return
			}
			userID = ownerID
		}
		next(w, r, userID, id)
	})
}

// PageSummary là tóm tắt một trang cho phản hồi xem trước.
type PageSummary struct {
	Index  int    `json:"index"`
	Kind   string `json:"kind"`
	Photos int    `json:"photos"`
}

// Summary là phản hồi xem trước bố cục (không kết xuất ảnh nào).
type Summary struct {
	Size          string        `json:"size"`
	WidthMm       float64       `json:"widthMm"`
	HeightMm      float64       `json:"heightMm"`
	Spread        bool          `json:"spread"`
	PerPage       int           `json:"perPage"`
	Cover         bool          `json:"cover"`
	MarginMm      float64       `json:"marginMm"`
	BleedMm       float64       `json:"bleedMm"`
	GutterMm      float64       `json:"gutterMm"`
	DPI           int           `json:"dpi"`
	PhotoCount    int           `json:"photoCount"`
	Excluded      int           `json:"excluded"`
	PageCount     int           `json:"pageCount"`
	PhysicalPages int           `json:"physicalPages"`
	Missing       []Missing     `json:"missing"`
	Warnings      []Warning     `json:"warnings"`
	Pages         []PageSummary `json:"pages"`
}

type createResponse struct {
	Summary
	JobID  string `json:"jobId"`
	Status Status `json:"status"`
}

func summaryOf(cfg Config, layout *Layout, photoCount, excluded int) Summary {
	s := Summary{
		Size: cfg.Size, WidthMm: cfg.WidthMm, HeightMm: cfg.HeightMm, Spread: cfg.Spread,
		PerPage: layout.PerPage, Cover: cfg.Cover, MarginMm: cfg.MarginMm, BleedMm: cfg.BleedMm,
		GutterMm: cfg.GutterMm, DPI: cfg.DPI, PhotoCount: photoCount, Excluded: excluded,
		PageCount: len(layout.Pages), PhysicalPages: layout.PhysicalPages,
		Missing: []Missing{}, Warnings: []Warning{}, Pages: []PageSummary{},
	}
	s.Missing = append(s.Missing, layout.Missing...)
	s.Warnings = append(s.Warnings, layout.Warnings...)
	for _, p := range layout.Pages {
		s.Pages = append(s.Pages, PageSummary{Index: p.Index, Kind: p.Kind, Photos: len(p.Slots)})
	}
	return s
}

func emptySummary(cfg Config, excluded int) Summary {
	return Summary{
		Size: cfg.Size, WidthMm: cfg.WidthMm, HeightMm: cfg.HeightMm, Spread: cfg.Spread,
		PerPage: cfg.PerPage, Cover: cfg.Cover, MarginMm: cfg.MarginMm, BleedMm: cfg.BleedMm,
		GutterMm: cfg.GutterMm, DPI: cfg.DPI, Excluded: excluded,
		Missing: []Missing{}, Warnings: []Warning{}, Pages: []PageSummary{},
	}
}

func itemFromExport(im export.Image) Item {
	it := Item{
		ImageID: im.ID, Filename: im.Filename, CapturedAt: im.CapturedAt,
		Rating: im.Rating, Flagged: im.Flagged, Rejected: im.Rejected,
		Aspect: DefaultPhotoRatio, PresetID: im.PresetID, Overrides: im.Overrides,
	}
	if _, _, ok := im.Source(); !ok {
		it.Missing = true
		it.MissingCode = MissingNoSource
		if im.IsRaw && im.Assets[protocol.TierOriginal] != "" {
			it.MissingReason = "ảnh RAW chưa có bản xem trước JPEG — máy chủ chưa giải mã RAW"
		} else {
			it.MissingReason = "ảnh này chưa có bản JPEG nào trên máy chủ"
		}
		return it
	}
	if im.Width <= 0 || im.Height <= 0 {
		it.Missing = true
		it.MissingCode = MissingNoDimensions
		it.MissingReason = "chưa rõ kích thước ảnh"
		return it
	}
	crop := geometry.FromOverrides(im.Overrides)
	w := float64(im.Width) * crop.W
	h := float64(im.Height) * crop.H
	if w <= 0 || h <= 0 {
		it.Missing = true
		it.MissingCode = MissingNoDimensions
		it.MissingReason = "chưa rõ kích thước ảnh"
		return it
	}
	it.Aspect = w / h
	return it
}

// buildPlan đọc ảnh của buổi chụp, lọc và lên bố cục. Lỗi validation trả về
// *invalidError để handler đổi thành 400.
type invalidError struct{ msg string }

func (e *invalidError) Error() string { return e.msg }

func (h *Handler) buildPlan(ctx context.Context, userID, sessionID string, spec Spec) (Config, []Item, Summary, error) {
	cfg, err := Normalize(spec)
	if err != nil {
		return Config{}, nil, Summary{}, &invalidError{err.Error()}
	}
	all, err := h.d.Lookup.SessionImages(ctx, userID, sessionID)
	if err != nil {
		return Config{}, nil, Summary{}, err
	}
	items := make([]Item, len(all))
	for i, im := range all {
		items[i] = itemFromExport(im)
	}
	selected, excluded, err := Select(items, spec)
	if err != nil {
		return Config{}, nil, Summary{}, &invalidError{err.Error()}
	}
	if len(selected) > MaxImages {
		return Config{}, nil, Summary{}, &invalidError{fmt.Sprintf("tối đa %d ảnh mỗi album — hãy lọc theo sao hoặc cờ", MaxImages)}
	}
	if len(selected) == 0 {
		return cfg, nil, emptySummary(cfg, excluded), nil
	}
	ordered := OrderItems(selected, cfg.Order)
	layout, err := Plan(cfg, ordered)
	if err != nil {
		if errors.Is(err, ErrNoPhotos) {
			return cfg, nil, emptySummary(cfg, excluded), nil
		}
		return Config{}, nil, Summary{}, &invalidError{err.Error()}
	}
	return cfg, ordered, summaryOf(cfg, &layout, len(ordered), excluded), nil
}

func (h *Handler) preview(w http.ResponseWriter, r *http.Request, userID, sessionID string) {
	var spec Spec
	if !h.decode(w, r, &spec) {
		return
	}
	_, _, sum, err := h.buildPlan(r.Context(), userID, sessionID, spec)
	if err != nil {
		h.handlePlanError(w, err)
		return
	}
	respond(w, http.StatusOK, sum)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request, userID, sessionID string) {
	var spec Spec
	if !h.decode(w, r, &spec) {
		return
	}
	cfg, ordered, sum, err := h.buildPlan(r.Context(), userID, sessionID, spec)
	if err != nil {
		h.handlePlanError(w, err)
		return
	}
	if len(ordered) == 0 {
		fail(w, http.StatusConflict, protocol.ErrCodeConflict,
			"không có ảnh nào khớp bộ lọc để dàn trang")
		return
	}
	jobID, err := h.d.Repo.Enqueue(r.Context(), Job{
		UserID: userID, SessionID: sessionID,
		Payload: Payload{Config: cfg, Items: ordered},
	})
	if err != nil {
		h.failErr(w, err, "Enqueue")
		return
	}
	h.d.Wake()
	respond(w, http.StatusAccepted, createResponse{Summary: sum, JobID: jobID, Status: StatusQueued})
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request, userID, jobID string) {
	job, err := h.d.Repo.Get(r.Context(), userID, jobID)
	if err != nil {
		h.failErr(w, err, "Get")
		return
	}
	respond(w, http.StatusOK, struct {
		ID     string          `json:"id"`
		Kind   string          `json:"kind"`
		Status Status          `json:"status"`
		Error  string          `json:"error,omitempty"`
		Result json.RawMessage `json:"result,omitempty"`
	}{job.ID, job.Kind, job.Status, job.Error, job.Result})
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request, userID, jobID string) {
	if h.d.Objects == nil {
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "dàn trang album chưa được bật")
		return
	}
	job, err := h.d.Repo.Get(r.Context(), userID, jobID)
	if err != nil {
		h.failErr(w, err, "Get")
		return
	}
	switch job.Status {
	case StatusQueued, StatusRunning:
		fail(w, http.StatusConflict, protocol.ErrCodeConflict,
			"PDF album chưa xong — hãy đợi các bước dàn trang hoàn tất")
		return
	case StatusFailed:
		msg := job.Error
		if msg == "" {
			msg = "dàn trang thất bại"
		}
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, msg)
		return
	}
	var res Result
	if err := json.Unmarshal(job.Result, &res); err != nil || res.StorageKey == "" {
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, "PDF album chưa có file")
		return
	}
	select {
	case h.downloads <- struct{}{}:
		defer func() { <-h.downloads }()
	default:
		w.Header().Set("Retry-After", "60")
		fail(w, http.StatusTooManyRequests, protocol.ErrCodeRateLimited,
			"đang có nhiều lượt tải PDF cùng lúc, hãy đợi vài phút rồi thử lại")
		return
	}
	rc, err := h.d.Objects.Open(r.Context(), userID, res.StorageKey)
	if err != nil {
		if errors.Is(err, export.ErrNotFound) {
			h.failErr(w, ErrNotFound, "Open")
			return
		}
		h.failErr(w, err, "Open")
		return
	}
	defer rc.Close()

	suffix := jobID
	if len(suffix) > 8 {
		suffix = suffix[len(suffix)-8:]
	}
	hdr := w.Header()
	hdr.Set("Content-Type", "application/pdf")
	hdr.Set("Content-Disposition", `attachment; filename="album-`+suffix+`.pdf"`)
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	if res.ByteSize > 0 {
		hdr.Set("Content-Length", fmt.Sprintf("%d", res.ByteSize))
	}
	w.WriteHeader(http.StatusOK)
	ctl := http.NewResponseController(w)
	buf := make([]byte, 64<<10)
	for {
		n, rerr := rc.Read(buf)
		if n > 0 {
			_ = ctl.SetWriteDeadline(time.Now().Add(pdfStall))
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if r.Context().Err() == nil {
				h.d.Log.Warn("albumlayout: ngắt tải PDF", "job", jobID, "err", rerr)
			}
			panic(http.ErrAbortHandler)
		}
	}
	_ = ctl.SetWriteDeadline(time.Time{})
}

func (h *Handler) handlePlanError(w http.ResponseWriter, err error) {
	var inv *invalidError
	switch {
	case errors.As(err, &inv):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, inv.msg)
	case errors.Is(err, export.ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, export.ErrForbidden):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "vai trò của bạn không đủ cho thao tác này")
	default:
		h.d.Log.Error("albumlayout: lỗi lập bố cục", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

func (h *Handler) failErr(w http.ResponseWriter, err error, op string) {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, export.ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, ErrForbidden), errors.Is(err, export.ErrForbidden):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "vai trò của bạn không đủ cho thao tác này")
	default:
		h.d.Log.Error("albumlayout: lỗi máy chủ", "op", op, "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

func (h *Handler) decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if errors.Is(err, io.EOF) {
		return true
	}
	if err == nil && dec.More() {
		err = errors.New("thừa dữ liệu sau JSON")
	}
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "body không hợp lệ: "+err.Error())
		return false
	}
	return true
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	respond(w, status, protocol.ErrorResponse{Code: code, Message: message})
}
