package api

import (
	"net/http"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/protocol"
)

// Quên mật khẩu, xác minh email và đổi mật khẩu.
//
// Hai route quên mật khẩu là công khai và trả lời GIỐNG HỆT NHAU cho email có và không có
// tài khoản. Đừng thêm gì vào phản hồi của chúng; xem auth/recovery.go.

type forgotPasswordRequest struct {
	Email string `json:"email"`
}

type resetPasswordRequest struct {
	Email       string `json:"email"`
	Code        string `json:"code"`
	NewPassword string `json:"newPassword"`
}

type changePasswordRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

type verifyEmailRequest struct {
	Code string `json:"code"`
}

// mePayload thêm phần chỉ màn hình Cài đặt cần.
type mePayload struct {
	userPayload
	HasPassword bool `json:"hasPassword"`
}

func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotPasswordRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	if err := s.auth.RequestPasswordReset(r.Context(), req.Email, s.clientIP(r)); err != nil {
		s.failAuth(w, err)
		return
	}
	respond(w, http.StatusAccepted, struct{}{})
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetPasswordRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	err := s.auth.ResetPassword(r.Context(), req.Email, req.Code, req.NewPassword, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	var req changePasswordRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	err := s.auth.ChangePassword(r.Context(), user, bearerToken(r), req.CurrentPassword, req.NewPassword, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) sendVerifyEmail(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	if err := s.auth.RequestEmailVerification(r.Context(), user, s.clientIP(r)); err != nil {
		s.failAuth(w, err)
		return
	}
	respond(w, http.StatusAccepted, struct{}{})
}

func (s *Server) verifyEmail(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	var req verifyEmailRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	verified, err := s.auth.VerifyEmail(r.Context(), user, req.Code, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	respond(w, http.StatusOK, toPayload(verified))
}

// failRecovery trả false khi err không thuộc phần này.
func (s *Server) failRecovery(w http.ResponseWriter, err error) bool {
	switch err {
	case auth.ErrMailNotConfigured:
		s.notConfigured(w, "gửi email")
	case auth.ErrEmailCodeInvalid:
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, err.Error())
	case auth.ErrNoEmail:
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	case auth.ErrEmailVerified, auth.ErrNoPassword:
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, err.Error())
	default:
		return false
	}
	return true
}
