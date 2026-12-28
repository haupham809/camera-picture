package culling

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/hauph/camera/backend/internal/protocol"
)

// maxBodyBytes: analyze không nhận tham số nào, body chỉ có thể là rỗng hoặc {}.
const maxBodyBytes = 1 << 10

type Deps struct {
	Service     *Service
	RequireAuth func(http.HandlerFunc) http.HandlerFunc
	UserID      func(context.Context) (string, bool)
	// Resolve đổi actor thành chủ buổi chụp sau khi kiểm quyền (studio).
	Resolve func(ctx context.Context, r *http.Request, actorID string, write bool) (ownerID string, err error)
	Log     *slog.Logger
}

// ErrForbidden: thành viên studio nhưng vai trò không đủ.
var ErrForbidden = errors.New("không đủ quyền")

type Handler struct{ d Deps }

func NewHandler(d Deps) *Handler {
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &Handler{d}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/sessions/{sessionID}/culling/analyze", h.d.RequireAuth(h.analyze))
	mux.HandleFunc("GET /v1/sessions/{sessionID}/culling", h.d.RequireAuth(h.report))
}

func (h *Handler) analyze(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r, true)
	if !ok {
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&struct{}{}); err != nil && !errors.Is(err, io.EOF) {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "nội dung yêu cầu không hợp lệ")
		return
	}
	n, err := h.d.Service.Analyze(r.Context(), userID, r.PathValue("sessionID"))
	if err != nil {
		h.fail(w, err, "Analyze")
		return
	}
	respond(w, http.StatusAccepted, map[string]int{"queued": n})
}

func (h *Handler) report(w http.ResponseWriter, r *http.Request) {
	userID, ok := h.user(w, r, false)
	if !ok {
		return
	}
	rep, err := h.d.Service.Report(r.Context(), userID, r.PathValue("sessionID"))
	if err != nil {
		h.fail(w, err, "Report")
		return
	}
	respond(w, http.StatusOK, rep)
}

func (h *Handler) user(w http.ResponseWriter, r *http.Request, write bool) (string, bool) {
	id, ok := h.d.UserID(r.Context())
	if !ok || id == "" {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return "", false
	}
	if h.d.Resolve != nil {
		ownerID, err := h.d.Resolve(r.Context(), r, id, write)
		if err != nil {
			h.fail(w, err, "Resolve")
			return "", false
		}
		id = ownerID
	}
	return id, true
}

// fail ghi chi tiết vào log và chỉ trả thông báo chung: lỗi database hay lộ tên bảng.
func (h *Handler) fail(w http.ResponseWriter, err error, op string) {
	switch {
	case errors.Is(err, ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, ErrForbidden):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "vai trò của bạn không đủ cho thao tác này")
	case errors.Is(err, ErrNotConfigured):
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured,
			"gợi ý chọn ảnh cần lưu trữ trên máy chủ, hiện chưa được bật")
	default:
		h.d.Log.Error("lỗi culling", "op", op, "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	respond(w, status, protocol.ErrorResponse{Code: code, Message: msg})
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
