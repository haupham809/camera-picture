package api

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	// deleteTimeout: tài khoản vài trăm nghìn ảnh mất hàng chục giây, và phải ngắn hơn
	// WriteTimeout của server để người dùng còn nhận được câu trả lời.
	deleteTimeout = 4 * time.Minute
	revokeTimeout = 5 * time.Second

	// Mỗi lượt tải dữ liệu giữ một kết nối cơ sở dữ liệu suốt thời gian gửi.
	maxDataExports    = 2
	dataExportTimeout = 10 * time.Minute
	dataExportStall   = 30 * time.Second
	dataExportBuffer  = 64 << 10
)

// SetAccounts bật xoá tài khoản và tải dữ liệu. exporter là nil thì chỉ phần tải bị tắt.
func (s *Server) SetAccounts(repo account.Repo, exporter account.Exporter) {
	s.accounts, s.accountData = repo, exporter
}

type deletionInfoResponse struct {
	// Xác nhận bằng mật khẩu (kèm mã khi totp), hoặc bằng cách đăng nhập lại qua provider.
	Password bool   `json:"password"`
	TOTP     bool   `json:"totp"`
	Provider string `json:"provider,omitempty"`
	// ActivePurchase: còn gói đang chạy, và xoá tài khoản KHÔNG huỷ được nó.
	ActivePurchase bool `json:"activePurchase"`
}

func (s *Server) deletionInfo(w http.ResponseWriter, r *http.Request) {
	if s.accounts == nil {
		s.notConfigured(w, "xoá tài khoản")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	user, _ := userFrom(r.Context())
	need, err := s.auth.ReauthNeed(r.Context(), user.ID)
	if err != nil {
		s.failAuth(w, err)
		return
	}
	resp := deletionInfoResponse{Password: need.Password, TOTP: need.TOTP, Provider: string(need.Provider)}
	if s.storage.Billing != nil {
		if resp.ActivePurchase, err = s.storage.Billing.HasActive(r.Context(), user.ID); err != nil {
			s.failBilling(w, err)
			return
		}
	}
	respond(w, http.StatusOK, resp)
}

type deleteAccountRequest struct {
	Password   string `json:"password,omitempty"`
	Code       string `json:"code,omitempty"`
	BackupCode string `json:"backupCode,omitempty"`
	Provider   string `json:"provider,omitempty"`
	IDToken    string `json:"idToken,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
}

// deleteAccount dùng POST chứ không phải DELETE: thân của DELETE bị nhiều proxy bỏ đi, mà
// ở đây thân chính là bằng chứng xác nhận.
func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	if s.accounts == nil {
		s.notConfigured(w, "xoá tài khoản")
		return
	}
	user, _ := userFrom(r.Context())
	var req deleteAccountRequest
	if !decodeAuth(w, r, &req) {
		return
	}
	if err := s.auth.ConfirmIdentity(r.Context(), user.ID, auth.Reauth{
		Password: req.Password, Code: req.Code, BackupCode: req.BackupCode,
		Provider: auth.Provider(req.Provider), IDToken: req.IDToken, Nonce: req.Nonce,
	}, s.clientIP(r)); err != nil {
		s.failAuth(w, err)
		return
	}

	// Đã xác nhận xong thì làm tới cùng, kể cả khi điện thoại vừa mất mạng.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), deleteTimeout)
	defer cancel()

	revokeDrive := s.driveRevoker(ctx, user.ID)
	// Không tìm thấy: một request song song vừa xoá xong, tức là điều người dùng muốn.
	if err := s.accounts.Delete(ctx, user.ID); err != nil && !errors.Is(err, account.ErrNotFound) {
		s.log.Error("xoá tài khoản", "user", user.ID, "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}
	if s.events != nil {
		s.events.Publish(events.Event{Kind: events.KindAccountDeleted, UserID: user.ID})
	}
	revokeDrive(ctx)
	w.WriteHeader(http.StatusNoContent)
}

// driveRevoker trả hàm gỡ quyền Drive ở phía Google. Chỉ cố hết sức: bản token của ta đã
// mất cùng tài khoản, nên Google không trả lời cũng không để lại quyền nào trong tay ta.
func (s *Server) driveRevoker(ctx context.Context, userID string) func(context.Context) {
	none := func(context.Context) {}
	if s.storage.Drive == nil {
		return none
	}
	revoke, err := s.storage.Drive.Revoker(ctx, userID)
	if err != nil {
		s.log.Warn("đọc liên kết Drive để thu hồi", "err", err)
	}
	if revoke == nil {
		return none
	}
	return func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, revokeTimeout)
		defer cancel()
		if err := revoke(ctx); err != nil {
			s.log.Warn("thu hồi quyền Drive ở Google", "err", err)
		}
	}
}

// exportGate giới hạn số lượt tải dữ liệu cùng lúc: một lượt mỗi người, vài lượt mỗi server.
type exportGate struct {
	mu    sync.Mutex
	users map[string]bool
}

func (g *exportGate) enter(userID string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.users[userID] || len(g.users) >= maxDataExports {
		return false
	}
	if g.users == nil {
		g.users = map[string]bool{}
	}
	g.users[userID] = true
	return true
}

func (g *exportGate) leave(userID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.users, userID)
}

func (s *Server) exportAccount(w http.ResponseWriter, r *http.Request) {
	if s.accountData == nil {
		s.notConfigured(w, "tải dữ liệu tài khoản")
		return
	}
	user, _ := userFrom(r.Context())
	if !s.exports.enter(user.ID) {
		w.Header().Set("Retry-After", "30")
		fail(w, http.StatusServiceUnavailable, protocol.ErrCodeBusy,
			"đang có một lượt tải dữ liệu khác, hãy thử lại sau ít phút")
		return
	}
	defer s.exports.leave(user.ID)
	ctx, cancel := context.WithTimeout(r.Context(), dataExportTimeout)
	defer cancel()

	out := &downloadWriter{w: w, rc: http.NewResponseController(w)}
	buf := bufio.NewWriterSize(out, dataExportBuffer)
	err := s.accountData.Export(ctx, user.ID, buf)
	if err == nil {
		err = buf.Flush()
	}
	switch {
	case err == nil:
		_ = out.rc.SetWriteDeadline(time.Time{})
	case out.started:
		if r.Context().Err() == nil {
			s.log.Error("tải dữ liệu tài khoản đứt giữa chừng", "err", err)
		}
		// Kết thúc bình thường ở đây là đưa cho người dùng một file cụt mà báo là đủ.
		panic(http.ErrAbortHandler)
	case errors.Is(err, account.ErrNotFound):
		fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
	default:
		s.log.Error("tải dữ liệu tài khoản", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

// downloadWriter chỉ gửi header khi có byte đầu tiên, để lỗi trước đó còn trả được mã đúng;
// và gia hạn ghi theo từng khối, thay cho WriteTimeout tính cho cả phản hồi.
type downloadWriter struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	started bool
}

func (d *downloadWriter) Write(p []byte) (int, error) {
	if !d.started {
		d.started = true
		h := d.w.Header()
		h.Set("Content-Type", "application/json; charset=utf-8")
		h.Set("Content-Disposition", `attachment; filename="hfoto-du-lieu.json"`)
		h.Set("Cache-Control", "no-store")
	}
	if err := d.rc.SetWriteDeadline(time.Now().Add(dataExportStall)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return 0, err
	}
	return d.w.Write(p)
}
