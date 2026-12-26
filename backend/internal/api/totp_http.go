package api

import (
	"net/http"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/protocol"
)

// Các endpoint TOTP.
//
// Quản lý TOTP (đặt dưới /v1/auth/totp) cần phiên đăng nhập — người dùng chỉ thao
// tác trên tài khoản của chính mình. Đăng nhập có TOTP gồm hai nhịp: /signin trả
// phiếu ngắn hạn thay vì token, rồi /signin/totp đổi phiếu + mã lấy token.

type totpStatusResponse struct {
	Enabled              bool `json:"enabled"`
	Pending              bool `json:"pending,omitempty"`
	BackupCodesRemaining int  `json:"backupCodesRemaining"`
}

type totpSetupRequest struct {
	// Chỉ bắt buộc với tài khoản có mật khẩu; tài khoản Apple/Google không có gì để hỏi.
	Password string `json:"password,omitempty"`
}

type totpSetupResponse struct {
	Secret string `json:"secret"`
	URI    string `json:"otpauthUri"`
}

type totpCodeRequest struct {
	Code string `json:"code"`
}

type totpConfirmResponse struct {
	BackupCodes []string `json:"backupCodes"`
}

type totpDisableRequest struct {
	Code       string `json:"code,omitempty"`
	BackupCode string `json:"backupCode,omitempty"`
	Password   string `json:"password,omitempty"`
}

type totpSignInRequest struct {
	Ticket     string `json:"ticket"`
	Code       string `json:"code,omitempty"`
	BackupCode string `json:"backupCode,omitempty"`
}

// mfaChallengeResponse thay cho authResponse khi tài khoản bật TOTP: chưa có token.
type mfaChallengeResponse struct {
	MFARequired bool     `json:"mfaRequired"`
	Ticket      string   `json:"ticket"`
	Methods     []string `json:"methods"`
}

func (s *Server) totpStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	st, err := s.auth.TOTPStatus(r.Context(), user.ID)
	if err != nil {
		s.failAuth(w, err)
		return
	}
	respond(w, http.StatusOK, totpStatusResponse{
		Enabled:              st.Enabled,
		Pending:              st.Pending,
		BackupCodesRemaining: st.BackupCodesRemaining,
	})
}

func (s *Server) totpSetup(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	var req totpSetupRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	setup, err := s.auth.SetupTOTP(r.Context(), user.ID, req.Password, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	respond(w, http.StatusOK, totpSetupResponse{Secret: setup.Secret, URI: setup.URI})
}

func (s *Server) totpConfirm(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	var req totpCodeRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	codes, err := s.auth.ConfirmTOTP(r.Context(), user.ID, req.Code, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	s.record(r.Context(), user.ID, audit.ActionTOTPEnable, "user", user.ID, nil)
	respond(w, http.StatusOK, totpConfirmResponse{BackupCodes: codes})
}

func (s *Server) totpDisable(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	var req totpDisableRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	err := s.auth.DisableTOTP(r.Context(), user.ID, auth.TOTPDisableRequest{
		Code: req.Code, BackupCode: req.BackupCode, Password: req.Password,
	}, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	s.record(r.Context(), user.ID, audit.ActionTOTPDisable, "user", user.ID, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) totpBackupCodes(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	var req totpCodeRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	codes, err := s.auth.RegenerateBackupCodes(r.Context(), user.ID, req.Code, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	s.record(r.Context(), user.ID, audit.ActionTOTPBackupCodes, "user", user.ID, nil)
	respond(w, http.StatusOK, totpConfirmResponse{BackupCodes: codes})
}

func (s *Server) signInTOTP(w http.ResponseWriter, r *http.Request) {
	var req totpSignInRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	token, user, err := s.auth.SignInWithTOTP(r.Context(), req.Ticket, req.Code, req.BackupCode, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	// Chỉ ghi loại yếu tố (mã xác thực hay mã dự phòng), KHÔNG ghi mã.
	factor := "totp"
	if req.BackupCode != "" {
		factor = "backup_code"
	}
	s.record(r.Context(), user.ID, audit.ActionSignInTOTP, "user", user.ID,
		map[string]string{"factor": factor})
	respond(w, http.StatusOK, authResponse{Token: token, User: toPayload(user)})
}
