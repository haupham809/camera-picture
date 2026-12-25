package api

import (
	"net/http"

	"github.com/hauph/camera/backend/internal/look"
	"github.com/hauph/camera/backend/internal/protocol"
)

// putSessionLook đặt màu cho ảnh chụp tiếp. Ảnh đã có trong buổi giữ nguyên màu.
func (s *Server) putSessionLook(w http.ResponseWriter, r *http.Request) {
	if !s.ownsSession(w, r, r.PathValue("sessionID")) {
		return
	}
	var req protocol.Look
	if !decode(w, r, &req) {
		return
	}
	if err := look.Check(req); err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return
	}
	if !s.checkPresetID(w, r, req.PresetID) {
		return
	}
	sess, err := s.store.SetSessionLook(r.Context(), r.PathValue("sessionID"), &req)
	if err != nil {
		s.failStore(w, err, "SetSessionLook")
		return
	}
	respond(w, http.StatusOK, sess)
}

func (s *Server) clearSessionLook(w http.ResponseWriter, r *http.Request) {
	if !s.ownsSession(w, r, r.PathValue("sessionID")) {
		return
	}
	if _, err := s.store.SetSessionLook(r.Context(), r.PathValue("sessionID"), nil); err != nil {
		s.failStore(w, err, "SetSessionLook")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
