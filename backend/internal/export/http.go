package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/hauph/camera/backend/internal/imaging/watermark"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/recipe"
)

const (
	defaultQuality = 90
	minLongEdge    = 64
	maxLongEdge    = 20000
	// maxSessionJobs chặn một request tạo ra hàng đợi khổng lồ.
	maxSessionJobs = 5000
	maxBodyBytes   = 16 << 10
)

// Deps là phụ thuộc của các route xuất ảnh.
type Deps struct {
	// Repo là nil khi bản triển khai không có nơi lưu file mà server đọc được; các
	// route khi đó trả 501 not_configured để giao diện ẩn nút.
	Repo   Repo
	Lookup Lookup
	// Objects đọc file đã xuất của công thức để dựng ZIP. nil thì route ZIP trả 501.
	Objects Objects
	// Recipes là kho công thức xuất. nil thì các route công thức trả 501.
	Recipes recipe.Repo
	// Wake gọi sau khi xếp hàng, thường là Worker.Wake. Có thể nil.
	Wake        func()
	RequireAuth func(http.HandlerFunc) http.HandlerFunc
	UserID      func(context.Context) (string, bool)
	// Resolve đổi actor thành chủ tài khoản của tài nguyên sau khi kiểm quyền
	// (studio). Nil nghĩa là actor thao tác trên tài nguyên của chính mình.
	Resolve func(ctx context.Context, r *http.Request, actorID string) (ownerID string, err error)
	Log     *slog.Logger
}

type Handler struct {
	d    Deps
	zips chan struct{}
}

func NewHandler(d Deps) *Handler {
	if d.Wake == nil {
		d.Wake = func() {}
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Handler{d: d, zips: make(chan struct{}, maxRecipeZips)}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/images/{id}/export", h.route(h.exportImage))
	mux.HandleFunc("POST /v1/sessions/{id}/export", h.route(h.exportSession))
	mux.HandleFunc("GET /v1/jobs/{id}", h.route(h.getJob))
	h.registerRecipeRoutes(mux)
}

func (h *Handler) route(next func(w http.ResponseWriter, r *http.Request, userID, id string)) http.HandlerFunc {
	return h.d.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		userID, ok := h.d.UserID(r.Context())
		if !ok {
			fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
			return
		}
		if h.d.Repo == nil {
			fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "xuất ảnh phía máy chủ chưa được bật")
			return
		}
		id := r.PathValue("id")
		if !validID(id) {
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

type options struct {
	LongEdge *int `json:"longEdge"`
	Quality  *int `json:"quality"`
	// Watermark là chữ đóng dấu ở góc phải dưới.
	Watermark string `json:"watermark"`
}

// payload kiểm tra tuỳ chọn và chụp lại chỉnh sửa hiện tại của ảnh.
func (o options) payload(im Image) Payload {
	p := Payload{PresetID: im.PresetID, Overrides: im.Overrides, Quality: defaultQuality, Watermark: o.Watermark}
	if o.LongEdge != nil {
		p.LongEdge = *o.LongEdge
	}
	if o.Quality != nil {
		p.Quality = *o.Quality
	}
	return p
}

// validate kiểm tra và chuẩn hoá tuỳ chọn.
func (o *options) validate() error {
	text, err := watermark.Clean(o.Watermark)
	if err != nil {
		return err
	}
	o.Watermark = text
	if o.LongEdge != nil && (*o.LongEdge < minLongEdge || *o.LongEdge > maxLongEdge) {
		return fmt.Errorf("longEdge phải từ %d tới %d; bỏ trống để giữ nguyên cỡ", minLongEdge, maxLongEdge)
	}
	if o.Quality != nil && (*o.Quality < 1 || *o.Quality > 100) {
		return errors.New("quality phải từ 1 tới 100")
	}
	return nil
}

func (h *Handler) exportImage(w http.ResponseWriter, r *http.Request, userID, id string) {
	var req options
	if !decode(w, r, &req) {
		return
	}
	if err := req.validate(); err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return
	}
	im, err := h.d.Lookup.Image(r.Context(), userID, id)
	if err != nil {
		h.failErr(w, err, "Lookup.Image")
		return
	}
	// Báo ngay thay vì nhận việc rồi để nó hỏng: phần lớn ảnh chỉ nằm trên thẻ nhớ,
	// nên đây là trường hợp thường gặp chứ không phải ngoại lệ.
	if !im.exportable() {
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, im.noSourceMessage())
		return
	}
	jobIDs, err := h.enqueue(r.Context(), userID, []Image{im}, req)
	if err != nil {
		h.failErr(w, err, "Enqueue")
		return
	}
	respond(w, http.StatusAccepted, map[string]any{"jobId": jobIDs[0], "status": StatusQueued})
}

func (h *Handler) exportSession(w http.ResponseWriter, r *http.Request, userID, id string) {
	var req struct {
		MinRating   int  `json:"minRating"`
		FlaggedOnly bool `json:"flaggedOnly"`
		options
	}
	if !decode(w, r, &req) {
		return
	}
	err := req.validate()
	if err == nil && (req.MinRating < 0 || req.MinRating > 5) {
		err = errors.New("minRating phải từ 0 tới 5")
	}
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return
	}
	all, err := h.d.Lookup.SessionImages(r.Context(), userID, id)
	if err != nil {
		h.failErr(w, err, "Lookup.SessionImages")
		return
	}
	var picked []Image
	skipped := 0
	for _, im := range all {
		if im.Rejected || im.Rating < req.MinRating || (req.FlaggedOnly && !im.Flagged) {
			continue
		}
		if !im.exportable() {
			skipped++
			continue
		}
		picked = append(picked, im)
	}
	if len(picked) > maxSessionJobs {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			fmt.Sprintf("tối đa %d ảnh mỗi lần xuất — hãy lọc theo sao hoặc cờ", maxSessionJobs))
		return
	}
	jobIDs := []string{} // [] chứ không phải null
	if len(picked) > 0 {
		if jobIDs, err = h.enqueue(r.Context(), userID, picked, req.options); err != nil {
			h.failErr(w, err, "Enqueue")
			return
		}
	}
	// skipped để giao diện nói được "12 ảnh chưa tải lên nên không xuất", thay vì
	// người dùng đếm file thấy thiếu mà không hiểu vì sao.
	respond(w, http.StatusAccepted, map[string]any{
		"jobIds": jobIDs, "count": len(jobIDs), "skipped": skipped,
	})
}

func (h *Handler) enqueue(ctx context.Context, userID string, images []Image, o options) ([]string, error) {
	jobs := make([]Job, 0, len(images))
	for _, im := range images {
		jobs = append(jobs, Job{UserID: userID, SessionID: im.SessionID, ImageID: im.ID, Payload: o.payload(im)})
	}
	out, err := h.d.Repo.Enqueue(ctx, jobs)
	if err == nil {
		h.d.Wake()
	}
	return out, err
}

func (h *Handler) getJob(w http.ResponseWriter, r *http.Request, userID, id string) {
	j, err := h.d.Repo.Get(r.Context(), userID, id)
	if err != nil {
		h.failErr(w, err, "Get")
		return
	}
	respond(w, http.StatusOK, struct {
		ID      string          `json:"id"`
		Kind    string          `json:"kind"`
		Status  Status          `json:"status"`
		Error   string          `json:"error,omitempty"`
		ImageID string          `json:"imageId"`
		Result  json.RawMessage `json:"result,omitempty"`
	}{j.ID, j.Kind, j.Status, j.Error, j.ImageID, j.Result})
}

func (h *Handler) failErr(w http.ResponseWriter, err error, op string) {
	if errors.Is(err, ErrNotFound) {
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
		return
	}
	if errors.Is(err, ErrForbidden) {
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "vai trò của bạn không đủ cho thao tác này")
		return
	}
	h.d.Log.Error("export: lỗi máy chủ", "op", op, "err", err)
	fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
}

// decode đọc body JSON. Body rỗng hợp lệ vì mọi trường đều tuỳ chọn.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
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
