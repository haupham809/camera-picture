package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/protocol"
)

// maxProfileBodyBytes: hồ sơ tối đa ~2KB text; 16KB đủ cho mọi trường hợp hợp lệ.
const maxProfileBodyBytes = 16 << 10

// SetDeliveryProfiles bật hồ sơ giao ảnh (nhúng vào bản xuất) và endpoint
// /v1/me/delivery-profile. Không gọi thì route trả 501 not_configured.
func (s *Server) SetDeliveryProfiles(repo delivery.Repo) { s.profiles = repo }

// getDeliveryProfile trả hồ sơ hiện tại; chưa đặt thì trả hồ sơ rỗng (200), để
// màn hình Cài đặt mở được form trống mà không phải coi 404 là lỗi.
func (s *Server) getDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	if s.profiles == nil {
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "hồ sơ giao ảnh chưa được bật")
		return
	}
	p, err := s.profiles.Get(r.Context(), user.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		respond(w, http.StatusOK, delivery.Profile{})
		return
	}
	if err != nil {
		// Không ghi nội dung hồ sơ vào log: đây là thông tin liên hệ của người dùng.
		s.log.Error("đọc hồ sơ giao ảnh", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}
	respond(w, http.StatusOK, p)
}

func (s *Server) putDeliveryProfile(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	if s.profiles == nil {
		fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured, "hồ sơ giao ảnh chưa được bật")
		return
	}
	var req delivery.Profile
	if !decodeProfile(w, r, &req) {
		return
	}
	p, err := delivery.Normalize(req)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return
	}
	if err := s.profiles.Put(r.Context(), user.ID, p); err != nil {
		s.log.Error("lưu hồ sơ giao ảnh", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}
	respond(w, http.StatusOK, p)
}

func decodeProfile(w http.ResponseWriter, r *http.Request, dst *delivery.Profile) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxProfileBodyBytes)
	dec := json.NewDecoder(r.Body)
	// Cùng lý do với decode chung: gõ `licenseURL` thay vì `licenseUrl` mà bỏ qua
	// êm thì người dùng tưởng đã lưu trong khi trường đó trống.
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
				"hồ sơ giao ảnh quá lớn (tối đa 16KB) — hãy rút ngắn các trường")
			return false
		}
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			"dữ liệu hồ sơ giao ảnh không đọc được: "+err.Error())
		return false
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			"chỉ gửi một đối tượng JSON cho hồ sơ giao ảnh")
		return false
	}
	return true
}
