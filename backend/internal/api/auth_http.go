package api

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/protocol"
)

type ctxKey int

const ctxKeyUser ctxKey = iota

// userFrom lấy người dùng đã xác thực từ context.
//
// Trả về ok = false thay vì panic: handler nào quên bọc middleware sẽ trả 401 chứ
// không làm sập tiến trình. Nhưng đó vẫn là lỗi lập trình, nên
// TestEveryProtectedRouteRequiresAuth tồn tại để bắt trước khi lên production.
func userFrom(ctx context.Context) (auth.User, bool) {
	u, ok := ctx.Value(ctxKeyUser).(auth.User)
	return u, ok
}

// requireAuth là middleware xác thực Bearer token.
func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "thiếu token")
			return
		}
		user, err := s.auth.Authenticate(r.Context(), token)
		if err != nil {
			// Luôn trả lỗi chung. Phân biệt "token sai định dạng" với "token hết
			// hạn" cho kẻ tấn công biết token nào từng hợp lệ.
			fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), ctxKeyUser, user)))
	}
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	// So khớp không phân biệt hoa thường: một số HTTP client gửi "bearer".
	if len(h) < 7 || !strings.EqualFold(h[:7], "bearer ") {
		return ""
	}
	return strings.TrimSpace(h[7:])
}

type signUpRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name,omitempty"`
}

type signInRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type oidcRequest struct {
	Provider string `json:"provider"`
	IDToken  string `json:"idToken"`
	Nonce    string `json:"nonce"`
	// Name chỉ được gửi ở lần uỷ quyền ĐẦU TIÊN với Apple. Apple không trả tên
	// trong ID token và không bao giờ trả lại lần thứ hai, nên client phải chuyển
	// tiếp ở lần đầu và server lưu ngay.
	Name string `json:"name,omitempty"`
}

type authResponse struct {
	Token string      `json:"token"`
	User  userPayload `json:"user"`
}

type userPayload struct {
	ID            string `json:"id"`
	Email         string `json:"email,omitempty"`
	EmailVerified bool   `json:"emailVerified"`
	Name          string `json:"name,omitempty"`
}

func toPayload(u auth.User) userPayload {
	return userPayload{ID: u.ID, Email: u.Email, EmailVerified: u.EmailVerified, Name: u.Name}
}

// maxAuthBodyBytes: các endpoint này nhận request của người CHƯA đăng nhập, nên trần 8MB
// của phần còn lại là quá rộng. ID token của Apple và Google chỉ khoảng 1-2KB.
const maxAuthBodyBytes = 16 << 10

func decodeAuth(w http.ResponseWriter, r *http.Request, dst any) bool {
	// Phản hồi chứa token phiên; không để proxy hay URLCache của iOS giữ lại.
	w.Header().Set("Cache-Control", "no-store")
	return decodeMax(w, r, dst, maxAuthBodyBytes)
}

func (s *Server) signUp(w http.ResponseWriter, r *http.Request) {
	var req signUpRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	token, user, err := s.auth.SignUpWithPassword(r.Context(), req.Email, req.Password, req.Name, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	s.record(r.Context(), user.ID, audit.ActionSignUp, "user", user.ID, nil)
	respond(w, http.StatusCreated, authResponse{Token: token, User: toPayload(user)})
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var req signInRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	res, err := s.auth.SignIn(r.Context(), req.Email, req.Password, s.clientIP(r))
	if err != nil {
		s.failAuth(w, err)
		return
	}
	// Tài khoản bật TOTP: KHÔNG có token, chỉ có phiếu để đổi tiếp ở /signin/totp.
	// Chỉ tài khoản đã đúng mật khẩu mới thấy phản hồi này.
	if res.MFA != nil {
		respond(w, http.StatusOK, mfaChallengeResponse{
			MFARequired: true, Ticket: res.MFA.Ticket, Methods: res.MFA.Methods,
		})
		return
	}
	s.record(r.Context(), res.User.ID, audit.ActionSignIn, "user", res.User.ID, nil)
	respond(w, http.StatusOK, authResponse{Token: res.Token, User: toPayload(res.User)})
}

func (s *Server) signInOIDC(w http.ResponseWriter, r *http.Request) {
	var req oidcRequest
	if !decodeAuth(w, r, &req) {
		return
	}

	p, ok := oidcProvider(w, req.Provider, req.IDToken, req.Nonce)
	if !ok {
		return
	}

	token, user, err := s.auth.SignInWithOIDC(r.Context(), p, req.IDToken, req.Nonce, req.Name)
	if err != nil {
		s.failAuth(w, err)
		return
	}
	s.record(r.Context(), user.ID, audit.ActionSignInOIDC, "user", user.ID,
		map[string]string{"provider": string(p)})
	respond(w, http.StatusOK, authResponse{Token: token, User: toPayload(user)})
}

// oidcProvider kiểm tra phần chung của đăng nhập và liên kết bằng ID token.
func oidcProvider(w http.ResponseWriter, name, idToken, nonce string) (auth.Provider, bool) {
	p := auth.Provider(name)
	if p != auth.ProviderApple && p != auth.ProviderGoogle {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "provider phải là apple hoặc google")
		return "", false
	}
	if idToken == "" || nonce == "" {
		// Nonce bắt buộc: không có nó, một ID token hợp lệ bị chặn được có thể
		// phát lại để đăng nhập dưới danh nghĩa nạn nhân.
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "cần idToken và nonce")
		return "", false
	}
	return p, true
}

// authProviders cho màn hình đăng nhập biết nên hiện nút nào. Công khai vì được gọi
// trước khi có phiên.
func (s *Server) authProviders(w http.ResponseWriter, _ *http.Request) {
	respond(w, http.StatusOK, map[string]bool{
		"password": true,
		"apple":    s.auth.Configured(auth.ProviderApple),
		"google":   s.auth.Configured(auth.ProviderGoogle),
		// App ẩn "Quên mật khẩu?" và phần xác minh email khi máy chủ không gửi được thư.
		"email": s.auth.MailConfigured(),
	})
}

type linkRequest struct {
	Provider string `json:"provider"`
	IDToken  string `json:"idToken"`
	Nonce    string `json:"nonce"`
}

func (s *Server) linkOIDC(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	var req linkRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	p, ok := oidcProvider(w, req.Provider, req.IDToken, req.Nonce)
	if !ok {
		return
	}
	if err := s.auth.LinkOIDC(r.Context(), user.ID, p, req.IDToken, req.Nonce); err != nil {
		s.failAuth(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.SignOut(r.Context(), bearerToken(r)); err != nil {
		s.log.Error("đăng xuất", "err", err)
	}
	// Luôn trả 204: đăng xuất một token đã hết hạn không phải lỗi của người dùng,
	// và họ chẳng làm gì được với thông báo lỗi đó.
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) signOutEverywhere(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	if err := s.auth.SignOutEverywhere(r.Context(), user.ID); err != nil {
		s.log.Error("đăng xuất mọi nơi", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}
	s.record(r.Context(), user.ID, audit.ActionSignOutEverywhere, "user", user.ID, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	user, ok := userFrom(r.Context())
	if !ok {
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
		return
	}
	has, err := s.auth.HasPassword(r.Context(), user.ID)
	if err != nil {
		s.failAuth(w, err)
		return
	}
	respond(w, http.StatusOK, mePayload{userPayload: toPayload(user), HasPassword: has})
}

// failAuth ánh xạ lỗi tầng auth sang mã HTTP.
//
// Mọi lỗi thông tin đăng nhập đều thành cùng một 401 với cùng một thông báo:
// phân biệt "email chưa đăng ký" với "sai mật khẩu" biến form đăng nhập thành
// công cụ dò xem ai đã dùng dịch vụ.
func (s *Server) failAuth(w http.ResponseWriter, err error) {
	if s.failRecovery(w, err) {
		return
	}
	var limited auth.RateLimitError
	switch {
	case errors.As(err, &limited):
		// Làm tròn LÊN: đợi đúng số giây này rồi thử lại thì phải được.
		secs := int(math.Ceil(limited.RetryAfter.Seconds()))
		w.Header().Set("Retry-After", strconv.Itoa(max(1, secs)))
		fail(w, http.StatusTooManyRequests, protocol.ErrCodeRateLimited,
			"thử quá nhiều lần, hãy đợi ít phút rồi thử lại")
	case errors.Is(err, auth.ErrBusy):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, protocol.ErrCodeBusy, "máy chủ đang bận, hãy thử lại sau vài giây")
	case errors.Is(err, auth.ErrWrongCredentials):
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "email hoặc mật khẩu không đúng")
	case errors.Is(err, auth.ErrEmailTaken):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, "email đã được dùng")
	case errors.Is(err, auth.ErrWeakPassword),
		errors.Is(err, auth.ErrPasswordTooLong),
		errors.Is(err, auth.ErrInvalidEmail):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	case errors.Is(err, auth.ErrProviderNotConfigured):
		s.notConfigured(w, "phương thức đăng nhập này")
	case errors.Is(err, auth.ErrIdentityTaken):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict,
			"tài khoản Apple/Google này đã liên kết với một người dùng khác")
	case errors.Is(err, auth.ErrLinkRequiresSignIn):
		// 409 kèm mã riêng để client hiển thị được hướng dẫn đúng: "email này đã
		// có tài khoản, hãy đăng nhập bằng cách cũ rồi liên kết".
		fail(w, http.StatusConflict, protocol.ErrCodeLinkRequired,
			"email đã tồn tại với phương thức đăng nhập khác")
	case errors.Is(err, auth.ErrInvalidToken),
		errors.Is(err, auth.ErrTokenExpired),
		errors.Is(err, auth.ErrNonceMismatch):
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "token không hợp lệ")
	case errors.Is(err, auth.ErrTOTPNotConfigured):
		s.notConfigured(w, "xác thực hai lớp")
	case errors.Is(err, auth.ErrTOTPInvalidCode), errors.Is(err, auth.ErrChallengeInvalid):
		// Cùng một câu cho mã sai, mã đã dùng, phiếu lạ hay phiếu hết hạn: phân
		// biệt chúng cho kẻ tấn công biết phiếu nào từng hợp lệ.
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized,
			"mã xác thực không đúng hoặc phiên đăng nhập đã hết hạn")
	case errors.Is(err, auth.ErrWrongPassword):
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "mật khẩu hiện tại không đúng")
	case errors.Is(err, auth.ErrReauthIdentity):
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, err.Error())
	case errors.Is(err, auth.ErrReauthInput):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	case errors.Is(err, auth.ErrUserNotFound):
		// Tài khoản biến mất giữa chừng: vừa bị xoá từ một máy khác.
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
	case errors.Is(err, auth.ErrTOTPEnabled):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, "xác thực hai lớp đã được bật")
	case errors.Is(err, auth.ErrTOTPNotEnabled):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, "xác thực hai lớp chưa được bật")
	case errors.Is(err, auth.ErrTOTPInput):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	default:
		s.log.Error("lỗi xác thực", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}
