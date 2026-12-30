package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
)

// SetPresets bật tính năng preset. Không gọi thì các route trả 501 not_configured.
func (s *Server) SetPresets(repo preset.Repo) { s.presets = repo }

func (s *Server) presetRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/presets", s.requireAuth(s.withPresets(authz.ActionRead, s.listPresets)))
	mux.HandleFunc("POST /v1/presets", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.createPreset)))
	mux.HandleFunc("PUT /v1/presets/{presetID}", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.renamePreset)))
	mux.HandleFunc("DELETE /v1/presets/{presetID}", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.deletePreset)))
	mux.HandleFunc("GET /v1/presets/{presetID}/lut", s.requireAuth(s.withPresets(authz.ActionRead, s.presetLUT)))
	mux.HandleFunc("POST /v1/presets/reference-look", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.referenceLookPreset)))

	// Thư viện preset/LUT dùng chung của studio. Cùng lớp authz với preset cá
	// nhân: mọi thành viên đọc, chủ/editor quản lý, người ngoài chỉ chạm được
	// studio của chính họ nên id của studio khác trả 404.
	mux.HandleFunc("GET /v1/studio/presets", s.requireAuth(s.withPresets(authz.ActionRead, s.listStudioPresets)))
	mux.HandleFunc("POST /v1/studio/presets", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.createStudioPreset)))
	mux.HandleFunc("PUT /v1/studio/presets/{presetID}", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.updateStudioPreset)))
	mux.HandleFunc("DELETE /v1/studio/presets/{presetID}", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.deleteStudioPreset)))
	mux.HandleFunc("POST /v1/studio/presets/{presetID}/publish", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.publishStudioPreset)))
	mux.HandleFunc("POST /v1/studio/presets/{presetID}/unpublish", s.requireAuth(s.withPresets(authz.ActionPresetManage, s.unpublishStudioPreset)))
	mux.HandleFunc("GET /v1/studio/presets/{presetID}/lut", s.requireAuth(s.withPresets(authz.ActionRead, s.studioPresetLUT)))
}

type presetHandler func(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, actorID string)

// withPresets kiểm quyền trên studio đang thao tác rồi mới gọi handler; preset của
// studio khác không bao giờ được tra theo id vì mọi truy vấn scope theo ownerID.
func (s *Server) withPresets(action authz.Action, next presetHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.actorID(w, r)
		if !ok {
			return
		}
		if s.presets == nil {
			fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "preset chưa được bật")
			return
		}
		ownerID, _, err := s.authz.AuthorizeActive(r.Context(), actor, action)
		if err != nil {
			s.failAuthz(w, err, "AuthorizeActive")
			return
		}
		next(w, r, preset.NewService(s.presets, time.Now), ownerID, actor)
	}
}

type presetPayload struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Scope vắng mặt là preset cá nhân; "studio" là preset trong thư viện dùng chung.
	Scope   string `json:"scope,omitempty"`
	Version int    `json:"version"`
	// Basic và/hoặc đường cong có mặt nghĩa là preset chỉnh màu: app chép giá trị
	// vào ảnh, không có LUT.
	Basic          map[string]float64 `json:"basic,omitempty"`
	ToneCurve      [][2]float64       `json:"toneCurve,omitempty"`
	ToneCurveRed   [][2]float64       `json:"toneCurveRed,omitempty"`
	ToneCurveGreen [][2]float64       `json:"toneCurveGreen,omitempty"`
	ToneCurveBlue  [][2]float64       `json:"toneCurveBlue,omitempty"`
	CreatedAt      time.Time          `json:"createdAt"`
	UpdatedAt      time.Time          `json:"updatedAt"`
}

func toPresetPayload(p preset.Preset) presetPayload {
	scope := ""
	if p.Scope == preset.ScopeStudio {
		scope = string(preset.ScopeStudio)
	}
	return presetPayload{
		ID: p.ID, Name: p.Name, Scope: scope, Version: p.Version, Basic: p.Basic,
		ToneCurve: p.ToneCurve, ToneCurveRed: p.ToneCurveRed,
		ToneCurveGreen: p.ToneCurveGreen, ToneCurveBlue: p.ToneCurveBlue,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func (s *Server) listPresets(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, _ string) {
	list, err := svc.List(r.Context(), ownerID)
	if err != nil {
		s.failPreset(w, err, "ListPresets")
		return
	}
	// make chứ không phải nil: danh sách rỗng phải là [] trong JSON.
	out := make([]presetPayload, 0, len(list))
	for _, p := range list {
		out = append(out, toPresetPayload(p))
	}
	respond(w, http.StatusOK, map[string]any{"presets": out})
}

type createPresetRequest struct {
	Name string `json:"name"`
	// Đúng một trong hai: cube, hoặc chỉnh màu (basic và/hoặc đường cong).
	Cube           string             `json:"cube"`
	Basic          map[string]float64 `json:"basic"`
	ToneCurve      [][2]float64       `json:"toneCurve"`
	ToneCurveRed   [][2]float64       `json:"toneCurveRed"`
	ToneCurveGreen [][2]float64       `json:"toneCurveGreen"`
	ToneCurveBlue  [][2]float64       `json:"toneCurveBlue"`
}

func (r createPresetRequest) hasToneCurve() bool {
	return len(r.ToneCurve) > 0 || len(r.ToneCurveRed) > 0 ||
		len(r.ToneCurveGreen) > 0 || len(r.ToneCurveBlue) > 0
}

func (s *Server) createPreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, actorID string) {
	s.createPresetScoped(w, r, svc, ownerID, actorID, false)
}

func (s *Server) createStudioPreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, actorID string) {
	s.createPresetScoped(w, r, svc, ownerID, actorID, true)
}

func (s *Server) createPresetScoped(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, actorID string, studio bool) {
	var req createPresetRequest
	if !decodePresetRequest(w, r, &req) {
		return
	}

	isLook := req.Basic != nil || req.hasToneCurve()
	if req.Cube != "" && isLook {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "chỉ gửi một trong hai: cube hoặc basic")
		return
	}
	var p preset.Preset
	var err error
	switch {
	case isLook && studio:
		p, err = svc.CreateStudioLook(r.Context(), ownerID, req.Name, req.Basic, preset.ToneCurves{
			Master: req.ToneCurve, Red: req.ToneCurveRed,
			Green: req.ToneCurveGreen, Blue: req.ToneCurveBlue,
		})
	case isLook:
		p, err = svc.CreateLook(r.Context(), ownerID, req.Name, req.Basic, preset.ToneCurves{
			Master: req.ToneCurve, Red: req.ToneCurveRed,
			Green: req.ToneCurveGreen, Blue: req.ToneCurveBlue,
		})
	case studio:
		p, err = svc.CreateStudio(r.Context(), ownerID, req.Name, req.Cube)
	default:
		p, err = svc.Create(r.Context(), ownerID, req.Name, req.Cube)
	}
	if err != nil {
		if studio {
			s.failStudioPreset(w, err, "CreateStudioPreset")
		} else {
			s.failPreset(w, err, "CreatePreset")
		}
		return
	}
	kind := "lut"
	if isLook {
		kind = "basic"
	}
	meta := map[string]string{"kind": kind}
	if studio {
		meta["scope"] = string(preset.ScopeStudio)
	}
	s.record(r.Context(), actorID, audit.ActionPresetCreate, "preset", p.ID, meta)
	respond(w, http.StatusCreated, toPresetPayload(p))
}

// decodePresetRequest đọc body preset với trần 8MB và thông báo riêng khi .cube quá
// lớn: một .cube 65³ ghi 6 chữ số thập phân đã khoảng 7,7MB.
func decodePresetRequest(w http.ResponseWriter, r *http.Request, req any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(req); err != nil {
		msg := err.Error()
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			msg = "file .cube quá lớn (tối đa 8MB) — hãy xuất LUT 33³ hoặc ít chữ số thập phân hơn"
		}
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, msg)
		return false
	}
	return true
}

func (s *Server) listStudioPresets(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, _ string) {
	list, err := svc.ListStudio(r.Context(), ownerID)
	if err != nil {
		s.failStudioPreset(w, err, "ListStudioPresets")
		return
	}
	out := make([]presetPayload, 0, len(list))
	for _, p := range list {
		out = append(out, toPresetPayload(p))
	}
	respond(w, http.StatusOK, map[string]any{"presets": out})
}

type updatePresetRequest struct {
	Name           string             `json:"name"`
	Cube           string             `json:"cube"`
	Basic          map[string]float64 `json:"basic"`
	ToneCurve      [][2]float64       `json:"toneCurve"`
	ToneCurveRed   [][2]float64       `json:"toneCurveRed"`
	ToneCurveGreen [][2]float64       `json:"toneCurveGreen"`
	ToneCurveBlue  [][2]float64       `json:"toneCurveBlue"`
}

func (r updatePresetRequest) hasToneCurve() bool {
	return len(r.ToneCurve) > 0 || len(r.ToneCurveRed) > 0 ||
		len(r.ToneCurveGreen) > 0 || len(r.ToneCurveBlue) > 0
}

func (s *Server) updateStudioPreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, _ string) {
	var req updatePresetRequest
	if !decodePresetRequest(w, r, &req) {
		return
	}
	isLook := req.Basic != nil || req.hasToneCurve()
	if req.Cube != "" && isLook {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "chỉ gửi một trong hai: cube hoặc basic")
		return
	}
	id := r.PathValue("presetID")
	var p preset.Preset
	var err error
	switch {
	case req.Cube != "":
		p, err = svc.ReplaceStudio(r.Context(), ownerID, id, req.Name, req.Cube)
	case isLook:
		p, err = svc.ReplaceStudioLook(r.Context(), ownerID, id, req.Name, req.Basic, preset.ToneCurves{
			Master: req.ToneCurve, Red: req.ToneCurveRed,
			Green: req.ToneCurveGreen, Blue: req.ToneCurveBlue,
		})
	default:
		p, err = svc.RenameStudio(r.Context(), ownerID, id, req.Name)
	}
	if err != nil {
		s.failStudioPreset(w, err, "UpdateStudioPreset")
		return
	}
	respond(w, http.StatusOK, toPresetPayload(p))
}

func (s *Server) deleteStudioPreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, actorID string) {
	presetID := r.PathValue("presetID")
	if err := svc.DeleteStudio(r.Context(), ownerID, presetID); err != nil {
		s.failStudioPreset(w, err, "DeleteStudioPreset")
		return
	}
	s.record(r.Context(), actorID, audit.ActionPresetDelete, "preset", presetID,
		map[string]string{"scope": string(preset.ScopeStudio)})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) publishStudioPreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, _ string) {
	p, err := svc.Publish(r.Context(), ownerID, r.PathValue("presetID"))
	if err != nil {
		s.failStudioPreset(w, err, "PublishStudioPreset")
		return
	}
	respond(w, http.StatusOK, toPresetPayload(p))
}

func (s *Server) unpublishStudioPreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, _ string) {
	p, err := svc.Unpublish(r.Context(), ownerID, r.PathValue("presetID"))
	if err != nil {
		s.failStudioPreset(w, err, "UnpublishStudioPreset")
		return
	}
	respond(w, http.StatusOK, toPresetPayload(p))
}

func (s *Server) studioPresetLUT(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, _ string) {
	id := r.PathValue("presetID")
	tag, err := svc.LUTStudioTag(r.Context(), ownerID, id)
	if err != nil {
		s.failStudioPreset(w, err, "StudioPresetLUTTag")
		return
	}
	if etagMatches(r.Header.Values("If-None-Match"), quoteETag(tag)) {
		setLUTCacheHeaders(w, tag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	l, err := svc.LUTStudio(r.Context(), ownerID, id)
	if err != nil {
		s.failStudioPreset(w, err, "StudioPresetLUT")
		return
	}
	setLUTCacheHeaders(w, l.SHA256)
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(l.PNG)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(l.PNG)
}

func (s *Server) renamePreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, _ string) {
	var req struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &req) {
		return
	}
	p, err := svc.Rename(r.Context(), ownerID, r.PathValue("presetID"), req.Name)
	if err != nil {
		s.failPreset(w, err, "RenamePreset")
		return
	}
	respond(w, http.StatusOK, toPresetPayload(p))
}

func (s *Server) deletePreset(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, actorID string) {
	presetID := r.PathValue("presetID")
	if err := svc.Delete(r.Context(), ownerID, presetID); err != nil {
		s.failPreset(w, err, "DeletePreset")
		return
	}
	s.record(r.Context(), actorID, audit.ActionPresetDelete, "preset", presetID, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) presetLUT(w http.ResponseWriter, r *http.Request, svc *preset.Service, ownerID, _ string) {
	id := r.PathValue("presetID")

	// Hỏi dấu vân tay trước: 304 là trường hợp thường gặp và không cần đọc PNG.
	// Quyền sở hữu được kiểm ngay trong truy vấn này, nên người ngoài đoán đúng
	// ETag vẫn nhận 404 chứ không phải 304.
	tag, err := svc.LUTTag(r.Context(), ownerID, id)
	if err != nil {
		s.failPreset(w, err, "PresetLUTTag")
		return
	}
	if etagMatches(r.Header.Values("If-None-Match"), quoteETag(tag)) {
		setLUTCacheHeaders(w, tag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	l, err := svc.LUT(r.Context(), ownerID, id)
	if err != nil {
		s.failPreset(w, err, "PresetLUT")
		return
	}
	setLUTCacheHeaders(w, l.SHA256)
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Content-Length", strconv.Itoa(len(l.PNG)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(l.PNG)
}

// setLUTCacheHeaders cho phép máy người dùng giữ bản sao nhưng buộc hỏi lại mỗi
// lần. "private" để proxy dùng chung không giữ preset của người này rồi trả cho
// người khác; "no-cache" để preset đã xoá hay phiên đã đăng xuất có tác dụng ngay.
func setLUTCacheHeaders(w http.ResponseWriter, sum string) {
	w.Header().Set("ETag", quoteETag(sum))
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Add("Vary", "Authorization")
}

func quoteETag(sum string) string { return `"` + sum + `"` }

// etagMatches so khớp If-None-Match theo kiểu yếu (RFC 9110 §13.1.2): proxy nén nội
// dung thường tự thêm W/ vào ETag.
func etagMatches(headers []string, etag string) bool {
	for _, h := range headers {
		for part := range strings.SplitSeq(h, ",") {
			part = strings.TrimSpace(part)
			if part == "*" || strings.TrimPrefix(part, "W/") == etag {
				return true
			}
		}
	}
	return false
}

// checkPresetID chặn presetId không phải của người gọi trước khi ghi chỉnh sửa.
//
// Trả 400 chứ không phải 404: tài nguyên trên URL là ảnh và nó có tồn tại, thứ sai
// là một trường trong body. Không kiểm ở đây thì id rác thành lỗi 500 từ Postgres,
// còn id của người khác thì được lưu êm.
func (s *Server) checkPresetID(w http.ResponseWriter, r *http.Request, resourceOwnerID, presetID string) bool {
	if presetID == "" {
		return true
	}
	actor, ok := s.actorID(w, r)
	if !ok {
		return false
	}
	owned := false
	if s.presets != nil {
		owners := []string{resourceOwnerID}
		if actor != resourceOwnerID {
			owners = append(owners, actor)
		}
		for _, ownerID := range owners {
			ok, err := s.presets.Owns(r.Context(), ownerID, presetID)
			if err != nil {
				s.failPreset(w, err, "OwnsPreset")
				return false
			}
			if ok {
				owned = true
				break
			}
		}
	}
	if !owned {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "presetId không hợp lệ")
		return false
	}
	return true
}

func (s *Server) failPreset(w http.ResponseWriter, err error, op string) {
	switch {
	case errors.Is(err, preset.ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, preset.ErrInvalid):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	case errors.Is(err, preset.ErrLimit):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict,
			"đã đạt tối đa "+strconv.Itoa(preset.MaxPerUser)+" preset — hãy xoá bớt trước khi thêm")
	default:
		s.failStore(w, err, op)
	}
}

func (s *Server) failStudioPreset(w http.ResponseWriter, err error, op string) {
	if errors.Is(err, preset.ErrLimit) {
		fail(w, http.StatusConflict, protocol.ErrCodeConflict,
			"thư viện studio đã đạt giới hạn (tối đa "+strconv.Itoa(preset.MaxStudioPresets)+
				" preset hoặc "+strconv.Itoa(preset.MaxStudioLUTBytes>>20)+
				" MB LUT) — hãy xoá bớt trước khi thêm")
		return
	}
	s.failPreset(w, err, op)
}
