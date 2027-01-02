// Package api là tầng HTTP của backend.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/albumlayout"
	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/booking"
	"github.com/hauph/camera/backend/internal/culling"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/legal"
	"github.com/hauph/camera/backend/internal/notify"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/provenance"
	"github.com/hauph/camera/backend/internal/recipe"
	"github.com/hauph/camera/backend/internal/reports"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/tags"
)

// maxBodyBytes chặn body quá lớn.
//
// 8MB đủ cho khoảng 20 nghìn bản ghi metadata — thừa cho mọi lô hợp lệ, vì client
// nên chia lô vài trăm ảnh. Không có giới hạn thì một client lỗi có thể làm cạn
// bộ nhớ server chỉ bằng một request.
const maxBodyBytes = 8 << 20

type Server struct {
	store   store.Store
	auth    *auth.Service
	authz   *authz.Authorizer
	storage StorageDeps
	log     *slog.Logger
	presets preset.Repo
	// profiles là hồ sơ giao ảnh được nhúng vào bản xuất; nil thì route trả 501.
	profiles delivery.Repo
	// accounts và accountData: xem account_http.go; nil thì route trả 501.
	accounts    account.Repo
	accountData account.Exporter
	exports     exportGate
	// audit ghi lại hoạt động tài khoản; nil thì thao tác vẫn chạy, chỉ cảnh báo.
	audit *audit.Service
	// clientIP lấy địa chỉ người gọi để giới hạn lượt đăng nhập.
	clientIP func(*http.Request) string
	// publicBase dựng link mời studio đầy đủ; rỗng thì trả đường dẫn tương đối.
	publicBase string
	// studioLimit giới hạn tốc độ nhận lời mời.
	studioLimit studioLimiter
	// Khớp màu theo ảnh mẫu: trần lượt theo chủ tài khoản và trần giải mã đồng
	// thời, cùng kiểu với truy vết ảnh rò rỉ.
	refLook      refLookLimiter
	refLookSlots chan struct{}

	// Tính năng tuỳ cấu hình; nil thì route trả 501. Xem features.go.
	export  *export.Handler
	recipes recipe.Repo
	logos   export.Logos
	culling *culling.Handler
	gallery *gallery.Handler
	// booking nil thì khu đặt lịch chụp trả 501 not_configured.
	booking *booking.Handler
	// reports nil thì báo cáo doanh thu trả 501 not_configured.
	reports *reports.Handler
	// contactSheet nil thì route bảng ghép ảnh trả 501 not_configured. Xem SetContactSheet.
	contactSheet *contactSheetServer
	// albumLayout nil thì route dàn trang album trả 501 not_configured.
	albumLayout *albumlayout.Handler
	// provenance là khoá ký/xác minh nguồn gốc ảnh xuất; nil thì tính năng tắt
	// (export không nhúng chữ ký, endpoint xác minh trả 501).
	provenance *provenance.Keyring
	provGate   *provenanceGate

	// legal là trang điều khoản và quyền riêng tư; nil thì không có route nào.
	legal *legal.Handler

	// ready trả lời /readyz; nil nghĩa là server không có phụ thuộc nào để chờ.
	ready http.Handler

	events       *events.Hub
	eventTimings eventTimings

	// notifier gửi thư thông báo đơn ảnh/đặt lịch; nil là tắt im lặng.
	notifier *notify.Notifier
}

func New(s store.Store, a *auth.Service, sd StorageDeps, log *slog.Logger) *Server {
	// Chưa cấu hình nơi lưu trữ nào thì `device` vẫn phải chọn được: nó không cần hạ
	// tầng gì, và là mặc định của cả sản phẩm.
	if sd.Registry == nil {
		sd.Registry = storage.NewRegistry()
	}
	if sd.Selection == nil {
		sd.Selection = storage.NewMemSelection()
	}
	return &Server{store: s, auth: a, authz: authz.New(s), storage: sd, log: log, clientIP: remoteIP,
		provGate: newProvenanceGate(),
		refLook:  refLookLimiter{hits: map[string]refLookHit{}}, refLookSlots: make(chan struct{}, refLookConcurrency)}
}

// SetNotifier bật thư thông báo đơn ảnh và yêu cầu đặt lịch. Gọi trước
// SetGallery/SetBooking; nil là tắt im lặng, endpoint vẫn chạy như cũ.
func (s *Server) SetNotifier(n *notify.Notifier) { s.notifier = n }

// ownerEmail trả email chủ studio để báo đơn/yêu cầu mới; lỗi thì coi như không có.
func (s *Server) ownerEmail(ctx context.Context, ownerID string) string {
	u, err := s.auth.UserByID(ctx, ownerID)
	if err != nil {
		return ""
	}
	return u.Email
}

// SetClientIP thay cách đọc địa chỉ người gọi. Đứng sau reverse proxy thì PHẢI gọi, nếu
// không mọi người dùng chung một địa chỉ và khoá lẫn nhau.
func (s *Server) SetClientIP(f func(*http.Request) string) { s.clientIP = f }

// SetLegal bật các trang /legal/*.
func (s *Server) SetLegal(h *legal.Handler) { s.legal = h }

// SetReady đặt nơi trả lời /readyz. Gọi trước Routes.
func (s *Server) SetReady(h http.Handler) { s.ready = h }

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	alive := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}
	mux.HandleFunc("GET /healthz", alive)
	if s.ready != nil {
		mux.Handle("GET /readyz", s.ready)
	} else {
		mux.HandleFunc("GET /readyz", alive)
	}

	// Đăng nhập/đăng ký: công khai theo bản chất.
	mux.HandleFunc("POST /v1/auth/signup", s.signUp)
	mux.HandleFunc("POST /v1/auth/signin", s.signIn)
	mux.HandleFunc("POST /v1/auth/oidc", s.signInOIDC)
	mux.HandleFunc("POST /v1/auth/signin/totp", s.signInTOTP)
	mux.HandleFunc("POST /v1/auth/signout", s.signOut)
	mux.HandleFunc("POST /v1/auth/password/forgot", s.forgotPassword)
	mux.HandleFunc("POST /v1/auth/password/reset", s.resetPassword)

	mux.HandleFunc("GET /v1/auth/providers", s.authProviders)
	mux.HandleFunc("POST /v1/auth/link", s.requireAuth(s.linkOIDC))
	mux.HandleFunc("POST /v1/auth/signout-everywhere", s.requireAuth(s.signOutEverywhere))
	mux.HandleFunc("POST /v1/auth/password/change", s.requireAuth(s.changePassword))
	mux.HandleFunc("POST /v1/auth/email/verify/send", s.requireAuth(s.sendVerifyEmail))
	mux.HandleFunc("POST /v1/auth/email/verify", s.requireAuth(s.verifyEmail))
	mux.HandleFunc("GET /v1/auth/totp", s.requireAuth(s.totpStatus))
	mux.HandleFunc("POST /v1/auth/totp/setup", s.requireAuth(s.totpSetup))
	mux.HandleFunc("POST /v1/auth/totp/confirm", s.requireAuth(s.totpConfirm))
	mux.HandleFunc("POST /v1/auth/totp/disable", s.requireAuth(s.totpDisable))
	mux.HandleFunc("POST /v1/auth/totp/backup-codes", s.requireAuth(s.totpBackupCodes))
	mux.HandleFunc("GET /v1/me", s.requireAuth(s.me))
	mux.HandleFunc("GET /v1/me/deletion", s.requireAuth(s.deletionInfo))
	mux.HandleFunc("POST /v1/me/delete", s.requireAuth(s.deleteAccount))
	mux.HandleFunc("GET /v1/me/export", s.requireAuth(s.exportAccount))
	mux.HandleFunc("GET /v1/audit", s.requireAuth(s.listAudit))
	mux.HandleFunc("GET /v1/me/delivery-profile", s.requireAuth(s.getDeliveryProfile))
	mux.HandleFunc("PUT /v1/me/delivery-profile", s.requireAuth(s.putDeliveryProfile))
	mux.HandleFunc("POST /v1/provenance/verify", s.requireAuth(s.verifyProvenance))

	// Mọi route dữ liệu đều phải xác thực. Thiếu requireAuth ở một dòng là lộ dữ
	// liệu người dùng — TestEveryProtectedRouteRequiresAuth kiểm tra từng route.
	mux.HandleFunc("GET /v1/sessions", s.requireAuth(s.listSessions))
	mux.HandleFunc("POST /v1/sessions", s.requireAuth(s.createSession))
	mux.HandleFunc("PATCH /v1/sessions/{sessionID}", s.requireAuth(s.renameSession))
	mux.HandleFunc("PUT /v1/sessions/{sessionID}/look", s.requireAuth(s.putSessionLook))
	mux.HandleFunc("DELETE /v1/sessions/{sessionID}/look", s.requireAuth(s.clearSessionLook))
	mux.HandleFunc("DELETE /v1/sessions/{sessionID}", s.requireAuth(s.deleteSession))
	s.clientRoutes(mux)
	mux.HandleFunc("POST /v1/sessions/{sessionID}/images/batch", s.requireAuth(s.batchImages))
	mux.HandleFunc("POST /v1/sessions/{sessionID}/rename-images", s.requireAuth(s.renameImages))
	mux.HandleFunc("GET /v1/sessions/{sessionID}/changes", s.requireAuth(s.changes))
	mux.HandleFunc("GET /v1/sessions/{sessionID}/events", s.requireAuth(s.sessionEvents))
	mux.HandleFunc("GET /v1/sessions/{sessionID}/xmp", s.requireAuth(s.sessionXMP))
	mux.HandleFunc("GET /v1/sessions/{sessionID}/contact-sheet", s.requireAuth(s.sessionContactSheet))
	mux.HandleFunc("GET /v1/sessions/{sessionID}/stats", s.requireAuth(s.sessionStats))
	mux.HandleFunc("PUT /v1/images/{imageID}/edit", s.requireAuth(s.putEdit))
	mux.HandleFunc("GET /v1/images/{imageID}/edits", s.requireAuth(s.editHistory))
	mux.HandleFunc("POST /v1/images/{imageID}/edits/{entryID}/restore", s.requireAuth(s.restoreEdit))
	mux.HandleFunc("POST /v1/images/{imageID}/assets/upload-url", s.requireAuth(s.assetUploadURL))
	mux.HandleFunc("POST /v1/cameras", s.requireAuth(s.registerCamera))
	mux.HandleFunc("POST /v1/images/{imageID}/assets/confirm", s.requireAuth(s.confirmAsset))
	mux.HandleFunc("GET /v1/images/{imageID}/assets/{tier}/download-url", s.requireAuth(s.assetDownloadURL))
	mux.HandleFunc("DELETE /v1/images/{imageID}", s.requireAuth(s.deleteImage))

	s.storageRoutes(mux)
	s.presetRoutes(mux)
	s.studioRoutes(mux)
	s.featureRoutes(mux)
	if s.legal != nil {
		s.legal.Register(mux)
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Phản hồi chứa chữ do người dùng nhập; đừng để trình duyệt đoán nó là HTML.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		mux.ServeHTTP(w, r)
	})
}

type createSessionRequest struct {
	Name       string    `json:"name"`
	ClientName string    `json:"clientName,omitempty"`
	ClientID   string    `json:"clientId,omitempty"`
	StartedAt  time.Time `json:"startedAt"`
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Name == "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "name không được rỗng")
		return
	}
	if req.StartedAt.IsZero() {
		req.StartedAt = time.Now()
	}

	ownerID, ok := s.authorizeActive(w, r, authz.ActionWrite)
	if !ok {
		return
	}

	if req.ClientID != "" {
		cl, err := s.store.GetClient(r.Context(), req.ClientID)
		if err != nil || cl.UserID != ownerID {
			fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
			return
		}
	}
	sess, err := s.store.CreateSessionWithClient(r.Context(), ownerID, req.Name, req.ClientName, req.ClientID, req.StartedAt)
	if err != nil {
		s.failStore(w, err, "CreateSession")
		return
	}
	respond(w, http.StatusCreated, sess)
}

// registerCamera ghi nhận thân máy đang kết nối và trả về id do máy chủ cấp.
//
// App gọi khi kết nối được máy ảnh, rồi gắn id đó vào mỗi ảnh đẩy lên. Id của
// phiên kết nối (do SDK cấp) KHÔNG dùng được cho việc này: hợp đồng capture nói
// rõ nó chỉ ổn định trong một phiên, nên lần cắm sau sẽ là một id khác.
func (s *Server) registerCamera(w http.ResponseWriter, r *http.Request) {
	var req protocol.RegisterCameraRequest
	if !decode(w, r, &req) {
		return
	}
	// SDK máy ảnh hay độn NUL vào chuỗi, và Postgres không lưu được NUL.
	req = req.StripNUL()
	if req.Manufacturer == "" || req.Model == "" || len(req.Manufacturer)+len(req.Model) > 200 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			"manufacturer và model không được rỗng hoặc quá dài")
		return
	}
	// Ràng buộc CHECK dưới cơ sở dữ liệu cũng chặn, nhưng lỗi từ đó là 500 khó
	// hiểu; chặn ở đây để client nhận đúng 400 kèm lý do.
	if req.Transport != "usb" && req.Transport != "wifi" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			`transport phải là "usb" hoặc "wifi"`)
		return
	}

	ownerID, ok := s.authorizeActive(w, r, authz.ActionWrite)
	if !ok {
		return
	}

	cam, err := s.store.RegisterCamera(r.Context(), ownerID, req)
	if err != nil {
		s.failStore(w, err, "RegisterCamera")
		return
	}
	respond(w, http.StatusOK, cam)
}

const maxSearchBytes = 200

type renameSessionRequest struct {
	Name       string  `json:"name"`
	ClientName string  `json:"clientName"`
	ClientID   *string `json:"clientId,omitempty"`
}

func (s *Server) renameSession(w http.ResponseWriter, r *http.Request) {
	cur, ok := s.authorizeSession(w, r, r.PathValue("sessionID"), authz.ActionWrite)
	if !ok {
		return
	}
	var req renameSessionRequest
	if !decode(w, r, &req) {
		return
	}
	req.Name, req.ClientName = strings.TrimSpace(req.Name), strings.TrimSpace(req.ClientName)
	if req.Name == "" || strings.Contains(req.Name+req.ClientName, "\x00") ||
		(req.ClientID != nil && strings.Contains(*req.ClientID, "\x00")) {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "tên buổi chụp không hợp lệ")
		return
	}
	if req.ClientID != nil && *req.ClientID != "" {
		cl, err := s.store.GetClient(r.Context(), *req.ClientID)
		if err != nil || cl.UserID != cur.UserID {
			fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
			return
		}
	}
	sess, err := s.store.UpdateSession(r.Context(), r.PathValue("sessionID"), req.Name, req.ClientName, req.ClientID)
	if err != nil {
		s.failStore(w, err, "UpdateSession")
		return
	}
	respond(w, http.StatusOK, sess)
}

func (s *Server) deleteSession(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("sessionID")
	if _, ok := s.authorizeSession(w, r, sessionID, authz.ActionWrite); !ok {
		return
	}
	if err := s.store.DeleteSession(r.Context(), sessionID); err != nil {
		s.failStore(w, err, "DeleteSession")
		return
	}
	if user, ok := userFrom(r.Context()); ok {
		s.record(r.Context(), user.ID, audit.ActionSessionDelete, "session", sessionID, nil)
	}
	w.WriteHeader(http.StatusNoContent)
}

type listSessionsResponse struct {
	Sessions []store.SessionSummary `json:"sessions"`
	// NextBefore rỗng nghĩa là đã hết.
	NextBefore string `json:"nextBefore"`
}

func (s *Server) listSessions(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := s.authorizeActive(w, r, authz.ActionRead)
	if !ok {
		return
	}
	limit, err := parseInt64(r.URL.Query().Get("limit"), 0)
	if err != nil || limit < 0 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "limit phải là số nguyên không âm")
		return
	}
	before, err := decodeCursor(r.URL.Query().Get("before"))
	if err != nil {
		s.failStore(w, err, "ListSessions")
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(query) > maxSearchBytes || !utf8.ValidString(query) || strings.Contains(query, "\x00") {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "từ khoá tìm kiếm không hợp lệ")
		return
	}

	n := store.ClampSessionLimit(int(min(limit, store.MaxSessionLimit)))
	list, err := s.store.ListSessions(r.Context(), ownerID, query, n, before)
	if err != nil {
		s.failStore(w, err, "ListSessions")
		return
	}
	resp := listSessionsResponse{Sessions: list}
	// Trang đầy thì CÓ THỂ còn nữa. Trường hợp vừa khít tốn thêm một lượt gọi trả về
	// rỗng, rẻ hơn bỏ sót.
	if len(list) == n {
		resp.NextBefore = encodeCursor(list[len(list)-1].Session)
	}
	respond(w, http.StatusOK, resp)
}

// Con trỏ là chuỗi mờ với client: gộp cả giờ lẫn id, và để đổi được cách phân trang
// sau này mà không vỡ app đã cài.
func encodeCursor(sess store.Session) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(sess.StartedAt.UTC().Format(time.RFC3339Nano) + "|" + sess.ID))
}

func decodeCursor(raw string) (*store.SessionCursor, error) {
	if raw == "" {
		return nil, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, store.ErrInvalidCursor
	}
	at, id, ok := strings.Cut(string(b), "|")
	if !ok || id == "" || strings.Contains(id, "\x00") {
		return nil, store.ErrInvalidCursor
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, store.ErrInvalidCursor
	}
	return &store.SessionCursor{StartedAt: t, ID: id}, nil
}

func (s *Server) batchImages(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeSession(w, r, r.PathValue("sessionID"), authz.ActionWrite); !ok {
		return
	}

	var req protocol.BatchImagesRequest
	if !decode(w, r, &req) {
		return
	}
	if len(req.Images) == 0 {
		// Lô rỗng là hợp lệ, không phải lỗi: client retry mù có thể gửi lô rỗng
		// sau khi đã lọc hết. Trả về trạng thái hiện tại để nó cập nhật con trỏ.
		sess, err := s.store.GetSession(r.Context(), r.PathValue("sessionID"))
		if err != nil {
			s.failStore(w, err, "GetSession")
			return
		}
		respond(w, http.StatusOK, protocol.BatchImagesResponse{
			IDs: map[string]string{}, Revision: sess.Revision,
		})
		return
	}

	for i, img := range req.Images {
		if strings.Contains(img.ClientID, "\x00") {
			// Không gỡ hộ như các trường khác: clientId là khoá, sửa nó là tạo ra một
			// ảnh mà client không nhận ra.
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "clientId chứa ký tự NUL")
			return
		}
		req.Images[i] = img.StripNUL()
	}

	res, err := s.store.BatchUpsertImages(r.Context(), r.PathValue("sessionID"), req.Images)
	if err != nil {
		s.failStore(w, err, "BatchUpsertImages")
		return
	}
	respond(w, http.StatusOK, protocol.BatchImagesResponse{
		IDs:      res.IDs,
		Created:  res.Created,
		Updated:  res.Updated,
		Revision: res.Revision,
	})
}

func (s *Server) changes(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authorizeSession(w, r, r.PathValue("sessionID"), authz.ActionRead); !ok {
		return
	}

	q := r.URL.Query()

	since, err := parseInt64(q.Get("since"), 0)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "since phải là số nguyên")
		return
	}
	limit, err := parseInt64(q.Get("limit"), 0)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "limit phải là số nguyên")
		return
	}

	resp, err := s.store.Changes(r.Context(), r.PathValue("sessionID"), since, int(limit))
	if err != nil {
		s.failStore(w, err, "Changes")
		return
	}
	// Đảm bảo mảng rỗng serialize thành [] chứ không phải null: client
	// TypeScript sẽ vấp phải null nếu không.
	if resp.Images == nil {
		resp.Images = []protocol.ImageRecord{}
	}
	if resp.Edits == nil {
		resp.Edits = []protocol.EditRecord{}
	}
	respond(w, http.StatusOK, resp)
}

func (s *Server) putEdit(w http.ResponseWriter, r *http.Request) {
	_, ownerID, ok := s.authorizeImage(w, r, r.PathValue("imageID"), authz.ActionWrite)
	if !ok {
		return
	}

	var req protocol.PutEditRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Rating < 0 || req.Rating > 5 {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "rating phải trong khoảng 0..5")
		return
	}
	// Chuẩn hoá ở đúng một chỗ: store chỉ lưu dữ liệu đã chuẩn, nên hai bản store
	// cư xử giống nhau và luật chỉ nằm ở internal/tags (+ bản TS đối chiếu).
	normalizedTags, err := tags.Normalize(req.Tags)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return
	}
	req.Tags = normalizedTags
	if !s.checkPresetID(w, r, ownerID, req.PresetID) {
		return
	}

	rec, err := s.store.PutEdit(r.Context(), r.PathValue("imageID"), req)
	if err != nil {
		s.failStore(w, err, "PutEdit")
		return
	}
	respond(w, http.StatusOK, rec)
}

// editHistory trả các phiên bản chỉnh sửa của ảnh, mới nhất trước.
func (s *Server) editHistory(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.authorizeImage(w, r, r.PathValue("imageID"), authz.ActionRead); !ok {
		return
	}
	limit, err := parseInt64(r.URL.Query().Get("limit"), 0)
	if err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "limit phải là số nguyên")
		return
	}
	entries, err := s.store.EditHistory(r.Context(), r.PathValue("imageID"), int(limit))
	if err != nil {
		s.failStore(w, err, "EditHistory")
		return
	}
	if entries == nil {
		entries = []protocol.EditHistoryEntry{}
	}
	respond(w, http.StatusOK, protocol.EditHistoryResponse{Entries: entries})
}

// restoreEdit ghi lại một phiên bản cũ thành trạng thái HIỆN TẠI.
//
// Đi qua đúng đường PutEdit (revision mới, lượng sửa buổi chụp tăng, hiện trong
// /changes) chứ không ghi đè bản ghi lịch sử: nhờ vậy mọi máy khác nhận được bản
// khôi phục, và bản thân thao tác khôi phục cũng nằm trong lịch sử để hoàn tác được.
func (s *Server) restoreEdit(w http.ResponseWriter, r *http.Request) {
	imageID := r.PathValue("imageID")
	_, ownerID, ok := s.authorizeImage(w, r, imageID, authz.ActionWrite)
	if !ok {
		return
	}
	entry, err := s.store.GetEditHistoryEntry(r.Context(), imageID, r.PathValue("entryID"))
	if err != nil {
		s.failStore(w, err, "GetEditHistoryEntry")
		return
	}
	// Preset đã xoá mềm vẫn khôi phục được (Owns tính cả bản ghi đã xoá mềm), như
	// putEdit: mất màu người dùng đã chọn chỉ vì họ dọn preset là không đúng.
	if !s.checkPresetID(w, r, ownerID, entry.PresetID) {
		return
	}
	rec, err := s.store.PutEdit(r.Context(), imageID, protocol.PutEditRequest{
		PresetID:  entry.PresetID,
		Overrides: entry.Overrides,
		Rating:    entry.Rating,
		Flagged:   entry.Flagged,
		Rejected:  entry.Rejected,
		Tags:      entry.Tags,
	})
	if err != nil {
		s.failStore(w, err, "PutEdit")
		return
	}
	respond(w, http.StatusOK, rec)
}

func (s *Server) deleteImage(w http.ResponseWriter, r *http.Request) {
	imageID := r.PathValue("imageID")
	if _, _, ok := s.authorizeImage(w, r, imageID, authz.ActionWrite); !ok {
		return
	}

	if err := s.store.SoftDeleteImage(r.Context(), imageID); err != nil {
		s.failStore(w, err, "SoftDeleteImage")
		return
	}
	if user, ok := userFrom(r.Context()); ok {
		s.record(r.Context(), user.ID, audit.ActionImageDelete, "image", imageID, nil)
	}
	w.WriteHeader(http.StatusNoContent)
}

func validTier(t protocol.AssetTier) bool {
	switch t {
	case protocol.TierThumb, protocol.TierPreview, protocol.TierProxy,
		protocol.TierOriginal, protocol.TierExport:
		return true
	}
	return false
}

func parseInt64(s string, def int64) (int64, error) {
	if s == "" {
		return def, nil
	}
	return strconv.ParseInt(s, 10, 64)
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	return decodeMax(w, r, dst, maxBodyBytes)
}

func decodeMax(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	// Từ chối trường lạ thay vì bỏ qua âm thầm: client gửi `clientID` thay vì
	// `clientId` mà không báo lỗi sẽ tạo ra ảnh trùng lặp hàng loạt, và triệu
	// chứng xuất hiện rất xa nguyên nhân.
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
		return false
	}
	return true
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	respond(w, status, protocol.ErrorResponse{Code: code, Message: msg})
}

// failStore ánh xạ lỗi tầng store sang mã HTTP.
//
// Lỗi không nhận diện được KHÔNG bao giờ lộ nội dung ra client — thông báo lỗi
// của database hay lộ tên bảng và cấu trúc truy vấn. Ghi chi tiết vào log, trả
// về thông báo chung.
func (s *Server) failStore(w http.ResponseWriter, err error, op string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, store.ErrForbidden):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "không đủ quyền")
	case errors.Is(err, store.ErrConflict):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict, err.Error())
	case errors.Is(err, store.ErrInvalidCursor), errors.Is(err, store.ErrInvalidInput):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	default:
		s.log.Error("lỗi store", "op", op, "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}
