package api

import (
	"errors"
	"net/http"

	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// failAuthz dịch kết quả của tầng authz sang HTTP. Người ngoài studio vẫn nhận
// 404 như tài nguyên không tồn tại; thành viên thiếu quyền nhận 403 forbidden.
func (s *Server) failAuthz(w http.ResponseWriter, err error, op string) {
	switch {
	case errors.Is(err, authz.ErrNotFound), errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, authz.ErrForbidden), errors.Is(err, store.ErrForbidden):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "vai trò của bạn không đủ cho thao tác này")
	default:
		s.log.Error("kiểm quyền", "op", op, "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

func (s *Server) actorID(w http.ResponseWriter, r *http.Request) (string, bool) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return "", false
	}
	return user.ID, true
}

// authorizeSession là cửa kiểm quyền duy nhất cho route theo sessionID.
func (s *Server) authorizeSession(w http.ResponseWriter, r *http.Request, sessionID string, action authz.Action) (store.Session, bool) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return store.Session{}, false
	}
	sess, _, err := s.authz.AuthorizeSession(r.Context(), actor, sessionID, action)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeSession")
		return store.Session{}, false
	}
	return sess, true
}

// authorizeImage kiểm quyền theo ảnh và trả chủ studio của nó; các thao tác lưu
// trữ dùng ownerID chứ không dùng người gọi để khoá file nằm dưới tiền tố đúng.
func (s *Server) authorizeImage(w http.ResponseWriter, r *http.Request, imageID string, action authz.Action) (sessionID, ownerID string, ok bool) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return "", "", false
	}
	sessionID, ownerID, _, err := s.authz.AuthorizeImage(r.Context(), actor, imageID, action)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeImage")
		return "", "", false
	}
	return sessionID, ownerID, true
}

// authorizeActive kiểm quyền trên studio đang thao tác (studio đã tham gia, hoặc
// studio riêng) và trả chủ tài khoản để dữ liệu tạo mới thuộc đúng studio.
func (s *Server) authorizeActive(w http.ResponseWriter, r *http.Request, action authz.Action) (string, bool) {
	actor, ok := s.actorID(w, r)
	if !ok {
		return "", false
	}
	ownerID, _, err := s.authz.AuthorizeActive(r.Context(), actor, action)
	if err != nil {
		s.failAuthz(w, err, "AuthorizeActive")
		return "", false
	}
	return ownerID, true
}
