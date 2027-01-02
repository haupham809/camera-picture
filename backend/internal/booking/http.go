package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/notify"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/vietqr"
)

const (
	maxBookBodyBytes = 16 << 10

	codeRateLimited = "rate_limited"
)

// Hai hành động của route studio; chuỗi khớp với lớp authz của API.
const (
	AccessRead   = "read"
	AccessManage = "manage"
)

// Deps là mọi thứ package cần từ bên ngoài.
type Deps struct {
	Repo Repo
	// PublicBaseURL là địa chỉ khách mở, ví dụ "https://anh.example.com". Lấy từ
	// cấu hình chứ KHÔNG suy ra từ header Host.
	PublicBaseURL string
	// ClientIP lấy địa chỉ người xem để giới hạn tốc độ; mặc định là RemoteAddr.
	ClientIP    func(*http.Request) string
	Now         func() time.Time
	RequireAuth func(http.HandlerFunc) http.HandlerFunc
	UserID      func(context.Context) (string, bool)
	// Resolve đổi actor đã đăng nhập thành chủ tài khoản studio sau khi kiểm quyền.
	Resolve func(ctx context.Context, actorID, action string) (ownerID string, err error)
	Log     *slog.Logger

	// Notify gửi thư thông báo yêu cầu đặt lịch ở nền; nil là tắt im lặng.
	Notify *notify.Notifier
	// OwnerEmail trả email chủ studio để báo yêu cầu mới; rỗng hoặc không hợp lệ thì bỏ qua.
	OwnerEmail func(ctx context.Context, ownerID string) string
}

type Handler struct {
	d     Deps
	svc   *service
	base  *url.URL
	csp   string
	csrf  *http.CrossOriginProtection
	limit *windowLimiter
}

func New(d Deps) (*Handler, error) {
	if d.Repo == nil || d.RequireAuth == nil || d.UserID == nil {
		return nil, errors.New("booking: thiếu Repo, RequireAuth hoặc UserID")
	}
	base, err := url.Parse(strings.TrimRight(d.PublicBaseURL, "/"))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("booking: PublicBaseURL không hợp lệ: %q", d.PublicBaseURL)
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.ClientIP == nil {
		d.ClientIP = remoteIP
	}
	lim := newWindowLimiter()
	h := &Handler{d: d, base: base, csp: pageCSP(), csrf: http.NewCrossOriginProtection(), limit: lim}
	if err := h.csrf.AddTrustedOrigin(base.Scheme + "://" + base.Host); err != nil {
		return nil, fmt.Errorf("booking: PublicBaseURL: %w", err)
	}
	h.svc = &service{repo: d.Repo, now: d.Now, limit: lim, notify: d.Notify}
	return h, nil
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/booking/settings", h.owner(AccessRead, h.getSettings))
	mux.HandleFunc("PUT /v1/me/booking/settings", h.owner(AccessManage, h.putSettings))
	mux.HandleFunc("GET /v1/booking/packages", h.owner(AccessRead, h.listPackages))
	mux.HandleFunc("POST /v1/booking/packages", h.owner(AccessManage, h.createPackage))
	mux.HandleFunc("PUT /v1/booking/packages/{packageID}", h.owner(AccessManage, h.updatePackage))
	mux.HandleFunc("DELETE /v1/booking/packages/{packageID}", h.owner(AccessManage, h.deletePackage))
	mux.HandleFunc("GET /v1/booking/links", h.owner(AccessRead, h.listLinks))
	mux.HandleFunc("POST /v1/booking/links", h.owner(AccessManage, h.createLink))
	mux.HandleFunc("PATCH /v1/booking/links/{linkID}", h.owner(AccessManage, h.patchLink))
	mux.HandleFunc("DELETE /v1/booking/links/{linkID}", h.owner(AccessManage, h.revokeLink))
	mux.HandleFunc("GET /v1/booking/requests", h.owner(AccessRead, h.listRequests))
	mux.HandleFunc("GET /v1/booking/requests/{requestID}", h.owner(AccessRead, h.getRequest))
	mux.HandleFunc("POST /v1/booking/requests/{requestID}/status", h.owner(AccessManage, h.setRequestStatus))
	mux.HandleFunc("PUT /v1/booking/requests/{requestID}/deposit", h.owner(AccessManage, h.setRequestDeposit))
	mux.HandleFunc("POST /v1/booking/requests/{requestID}/convert", h.owner(AccessManage, h.convertRequest))

	mux.HandleFunc("GET /book/{token}", h.public(h.page))
	mux.HandleFunc("GET /book/{token}/info", h.public(h.info))
	mux.HandleFunc("POST /book/{token}/requests", h.public(h.createRequest))
	mux.HandleFunc("GET /book/{token}/requests/{code}", h.public(h.guestRequest))
	// Mọi đường còn lại dưới /book/ dùng cùng 404 (headers + trang) như link sai.
	mux.HandleFunc("/book/", h.public(func(http.ResponseWriter, *http.Request) error { return ErrNotFound }))
}

// ---- phía studio ----

func (h *Handler) owner(action string, next func(w http.ResponseWriter, r *http.Request, ownerID string) error) http.HandlerFunc {
	return h.d.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		uid, ok := h.d.UserID(r.Context())
		if !ok {
			fail(w, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "phiên không hợp lệ")
			return
		}
		if h.d.Resolve != nil {
			ownerID, err := h.d.Resolve(r.Context(), uid, action)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			uid = ownerID
		}
		if err := next(w, r, uid); err != nil {
			h.fail(w, r, err)
		}
	})
}

type settingsPayload struct {
	BankBIN         string    `json:"bankBin"`
	BankAccount     string    `json:"bankAccount"`
	BankAccountName string    `json:"bankAccountName"`
	Message         string    `json:"message"`
	UpdatedAt       time.Time `json:"updatedAt,omitempty"`
}

func toSettingsPayload(s BookingSettings) settingsPayload {
	return settingsPayload{BankBIN: s.BankBIN, BankAccount: s.BankAccount, BankAccountName: s.BankAccountName, Message: s.Message, UpdatedAt: s.UpdatedAt}
}

func (h *Handler) getSettings(w http.ResponseWriter, r *http.Request, ownerID string) error {
	st, err := h.d.Repo.Settings(r.Context(), ownerID)
	if errors.Is(err, ErrNotFound) {
		respond(w, http.StatusOK, toSettingsPayload(BookingSettings{}))
		return nil
	}
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toSettingsPayload(st))
	return nil
}

func (h *Handler) putSettings(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var in SettingsInput
	if err := decodeBody(w, r, &in); err != nil {
		return err
	}
	st, err := ValidateSettings(in)
	if err != nil {
		return err
	}
	st.UpdatedAt = h.svc.clock()
	if err := h.d.Repo.PutSettings(r.Context(), ownerID, st); err != nil {
		return err
	}
	respond(w, http.StatusOK, toSettingsPayload(st))
	return nil
}

type packagePayload struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	Description     string    `json:"description"`
	DurationMinutes int       `json:"durationMinutes"`
	Price           int64     `json:"price"`
	Deposit         int64     `json:"deposit"`
	Active          bool      `json:"active"`
	CreatedAt       time.Time `json:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

func toPackagePayload(p ServicePackage) packagePayload {
	return packagePayload{
		ID: p.ID, Name: p.Name, Description: p.Description, DurationMinutes: p.DurationMinutes,
		Price: p.Price, Deposit: p.Deposit, Active: p.Active, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

func (h *Handler) listPackages(w http.ResponseWriter, r *http.Request, ownerID string) error {
	list, err := h.d.Repo.Packages(r.Context(), ownerID)
	if err != nil {
		return err
	}
	out := make([]packagePayload, 0, len(list))
	for _, p := range list {
		out = append(out, toPackagePayload(p))
	}
	respond(w, http.StatusOK, map[string]any{"packages": out})
	return nil
}

func (h *Handler) createPackage(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var in PackageInput
	if err := decodeBody(w, r, &in); err != nil {
		return err
	}
	p, err := h.svc.savePackage(r.Context(), ownerID, "", in)
	if err != nil {
		return err
	}
	respond(w, http.StatusCreated, toPackagePayload(p))
	return nil
}

func (h *Handler) updatePackage(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var in PackageInput
	if err := decodeBody(w, r, &in); err != nil {
		return err
	}
	p, err := h.svc.savePackage(r.Context(), ownerID, r.PathValue("packageID"), in)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toPackagePayload(p))
	return nil
}

func (h *Handler) deletePackage(w http.ResponseWriter, r *http.Request, ownerID string) error {
	if err := h.d.Repo.DeletePackage(r.Context(), ownerID, r.PathValue("packageID")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type linkPayload struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Enabled   bool       `json:"enabled"`
	Active    bool       `json:"active"`
	ExpiresAt time.Time  `json:"expiresAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

func toLinkPayload(l BookingLink, now time.Time) linkPayload {
	return linkPayload{
		ID: l.ID, Title: l.Title, Enabled: l.Enabled, Active: l.Active(now),
		ExpiresAt: l.ExpiresAt, RevokedAt: l.RevokedAt, CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
	}
}

func (h *Handler) listLinks(w http.ResponseWriter, r *http.Request, ownerID string) error {
	list, err := h.d.Repo.Links(r.Context(), ownerID)
	if err != nil {
		return err
	}
	now := h.svc.clock()
	out := make([]linkPayload, 0, len(list))
	for _, l := range list {
		out = append(out, toLinkPayload(l, now))
	}
	respond(w, http.StatusOK, map[string]any{"links": out})
	return nil
}

func (h *Handler) createLink(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var req struct {
		Title         string `json:"title"`
		ExpiresInDays *int   `json:"expiresInDays"`
		Enabled       *bool  `json:"enabled"`
	}
	if err := decodeBody(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	l, token, err := h.svc.createLink(r.Context(), ownerID, req.Title, req.ExpiresInDays, enabled)
	if err != nil {
		return err
	}
	now := h.svc.clock()
	respond(w, http.StatusCreated, struct {
		linkPayload
		URL   string `json:"url"`
		Token string `json:"token"`
	}{toLinkPayload(l, now), h.base.String() + "/book/" + token, token})
	return nil
}

func (h *Handler) patchLink(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var req struct {
		Title   *string `json:"title"`
		Enabled *bool   `json:"enabled"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	var title *string
	if req.Title != nil {
		t, err := ValidateLinkTitle(*req.Title)
		if err != nil {
			return err
		}
		title = &t
	}
	l, err := h.d.Repo.UpdateLink(r.Context(), ownerID, r.PathValue("linkID"), title, req.Enabled, h.svc.clock())
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toLinkPayload(l, h.svc.clock()))
	return nil
}

func (h *Handler) revokeLink(w http.ResponseWriter, r *http.Request, ownerID string) error {
	if err := h.d.Repo.RevokeLink(r.Context(), ownerID, r.PathValue("linkID"), h.svc.clock()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type customerPayload struct {
	Name  string `json:"name"`
	Phone string `json:"phone,omitempty"`
	Email string `json:"email,omitempty"`
	Note  string `json:"note,omitempty"`
}

type historyPayload struct {
	Status RequestStatus `json:"status"`
	At     time.Time     `json:"at"`
}

func toHistory(h []HistoryEntry) []historyPayload {
	out := make([]historyPayload, 0, len(h))
	for _, e := range h {
		out = append(out, historyPayload{Status: e.Status, At: e.At})
	}
	return out
}

type ownerRequestPayload struct {
	ID                 string           `json:"id"`
	Code               string           `json:"code"`
	LinkID             string           `json:"linkId"`
	PackageID          string           `json:"packageId,omitempty"`
	PackageName        string           `json:"packageName"`
	PackageDescription string           `json:"packageDescription,omitempty"`
	DurationMinutes    int              `json:"durationMinutes"`
	Price              int64            `json:"price"`
	Deposit            int64            `json:"deposit"`
	Customer           customerPayload  `json:"customer"`
	DesiredDate        string           `json:"desiredDate"`
	DesiredTime        string           `json:"desiredTime,omitempty"`
	Status             RequestStatus    `json:"status"`
	DepositPaid        bool             `json:"depositPaid"`
	DepositPaidAt      *time.Time       `json:"depositPaidAt,omitempty"`
	DepositReference   string           `json:"depositReference,omitempty"`
	History            []historyPayload `json:"history"`
	ClientID           string           `json:"clientId,omitempty"`
	SessionID          string           `json:"sessionId,omitempty"`
	CreatedAt          time.Time        `json:"createdAt"`
	UpdatedAt          time.Time        `json:"updatedAt"`
}

func toOwnerRequestPayload(r BookingRequest) ownerRequestPayload {
	return ownerRequestPayload{
		ID: r.ID, Code: r.Code, LinkID: r.LinkID, PackageID: r.PackageID,
		PackageName: r.PackageName, PackageDescription: r.PackageDescription,
		DurationMinutes: r.DurationMinutes, Price: r.Price, Deposit: r.Deposit,
		Customer:    customerPayload{Name: r.CustomerName, Phone: r.CustomerPhone, Email: r.CustomerEmail, Note: r.CustomerNote},
		DesiredDate: r.DesiredDate.UTC().Format(dateLayout), DesiredTime: r.DesiredTime,
		Status: r.Status, DepositPaid: r.DepositPaid, DepositPaidAt: r.DepositPaidAt, DepositReference: r.DepositReference,
		History: toHistory(r.History), ClientID: r.ClientID, SessionID: r.SessionID,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

type guestRequestPayload struct {
	Code               string           `json:"code"`
	Status             RequestStatus    `json:"status"`
	DepositPaid        bool             `json:"depositPaid"`
	PackageName        string           `json:"packageName"`
	PackageDescription string           `json:"packageDescription,omitempty"`
	DurationMinutes    int              `json:"durationMinutes"`
	Price              int64            `json:"price"`
	Deposit            int64            `json:"deposit"`
	Currency           string           `json:"currency"`
	DesiredDate        string           `json:"desiredDate"`
	DesiredTime        string           `json:"desiredTime,omitempty"`
	History            []historyPayload `json:"history"`
	CreatedAt          time.Time        `json:"createdAt"`
	UpdatedAt          time.Time        `json:"updatedAt"`
}

func toGuestRequestPayload(r BookingRequest) guestRequestPayload {
	return guestRequestPayload{
		Code: r.Code, Status: r.Status, DepositPaid: r.DepositPaid,
		PackageName: r.PackageName, PackageDescription: r.PackageDescription,
		DurationMinutes: r.DurationMinutes, Price: r.Price, Deposit: r.Deposit, Currency: CurrencyVND,
		DesiredDate: r.DesiredDate.UTC().Format(dateLayout), DesiredTime: r.DesiredTime,
		History: toHistory(r.History), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

type paymentPayload struct {
	Currency        string        `json:"currency"`
	BankBIN         string        `json:"bankBin"`
	BankAccount     string        `json:"bankAccount"`
	BankAccountName string        `json:"bankAccountName"`
	Amount          int64         `json:"amount"`
	Content         string        `json:"content"`
	VietQR          string        `json:"vietQr"`
	QR              vietqr.Matrix `json:"qr"`
	Message         string        `json:"message,omitempty"`
}

func (h *Handler) listRequests(w http.ResponseWriter, r *http.Request, ownerID string) error {
	q := r.URL.Query()
	list, err := h.d.Repo.Requests(r.Context(), ownerID, q.Get("linkId"), q.Get("clientId"), q.Get("sessionId"))
	if err != nil {
		return err
	}
	out := make([]ownerRequestPayload, 0, len(list))
	for _, req := range list {
		out = append(out, toOwnerRequestPayload(req))
	}
	respond(w, http.StatusOK, map[string]any{"requests": out})
	return nil
}

func (h *Handler) getRequest(w http.ResponseWriter, r *http.Request, ownerID string) error {
	req, err := h.d.Repo.Request(r.Context(), ownerID, r.PathValue("requestID"))
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toOwnerRequestPayload(req))
	return nil
}

func (h *Handler) setRequestStatus(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var req struct {
		Status string `json:"status"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	to, ok := validStatus(req.Status)
	if !ok {
		return fmt.Errorf("%w: trạng thái yêu cầu không hợp lệ", ErrInvalid)
	}
	reqID := r.PathValue("requestID")
	before, err := h.d.Repo.Request(r.Context(), ownerID, reqID)
	if err != nil {
		return err
	}
	at := h.svc.clock()
	reqOut, err := h.d.Repo.SetRequestStatus(r.Context(), ownerID, reqID, to, at)
	if err != nil {
		return err
	}
	// Cùng trạng thái là idempotent: không gửi lại thư. UpdatedAt.Equal(at) loại
	// lượt thua khi hai request song song cùng đổi một trạng thái.
	if h.svc.notify.Enabled() && before.Status != reqOut.Status && reqOut.UpdatedAt.Equal(at) {
		h.svc.notify.BookingStatusChanged(h.bookingNotice(r.Context(), reqOut))
	}
	respond(w, http.StatusOK, toOwnerRequestPayload(reqOut))
	return nil
}

func (h *Handler) setRequestDeposit(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var req struct {
		Paid      *bool  `json:"paid"`
		Reference string `json:"reference"`
	}
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	if req.Paid == nil {
		return fmt.Errorf("%w: thiếu trường paid", ErrInvalid)
	}
	ref, err := cleanText("mã giao dịch", req.Reference, maxDepositReference, false)
	if err != nil {
		return err
	}
	reqID := r.PathValue("requestID")
	before, err := h.d.Repo.Request(r.Context(), ownerID, reqID)
	if err != nil {
		return err
	}
	at := h.svc.clock()
	reqOut, err := h.d.Repo.SetRequestDeposit(r.Context(), ownerID, reqID, *req.Paid, ref, at)
	if err != nil {
		return err
	}
	// Chỉ báo khách khi vừa chuyển sang đã nhận cọc; bỏ xác nhận, đổi mã giao dịch
	// hoặc lặp lại thì im.
	if h.svc.notify.Enabled() && *req.Paid && !before.DepositPaid && reqOut.DepositPaid && reqOut.UpdatedAt.Equal(at) {
		h.svc.notify.BookingDepositPaid(h.bookingNotice(r.Context(), reqOut))
	}
	respond(w, http.StatusOK, toOwnerRequestPayload(reqOut))
	return nil
}

func (h *Handler) convertRequest(w http.ResponseWriter, r *http.Request, ownerID string) error {
	req, cl, se, created, err := h.svc.convertRequest(r.Context(), ownerID, r.PathValue("requestID"))
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, map[string]any{
		"request": toOwnerRequestPayload(req), "client": cl, "session": se, "created": created,
	})
	return nil
}

// ---- phía khách ----

// public đặt header bảo vệ cho MỌI phản hồi dưới /book/ kể cả lỗi, và chặn
// request ghi từ trang khác như trang album.
func (h *Handler) public(next func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Cache-Control", "no-store")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("X-Robots-Tag", "noindex, nofollow, noarchive, noimageindex")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Cross-Origin-Opener-Policy", "same-origin")
		hd.Set("Cross-Origin-Resource-Policy", "same-origin")
		hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		hd.Set("Content-Security-Policy", h.csp)
		if err := h.csrf.Check(r); err != nil {
			fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, "yêu cầu đến từ trang khác")
			return
		}
		if err := next(w, r); err != nil {
			h.fail(w, r, err)
		}
	}
}

func (h *Handler) page(w http.ResponseWriter, r *http.Request) error {
	if _, err := h.svc.activeLink(r.Context(), r.PathValue("token")); err != nil {
		return err
	}
	lang := guestLang(r)
	hdr := w.Header()
	hdr.Set("Content-Language", lang)
	hdr.Add("Vary", "Accept-Language")
	writeHTML(w, http.StatusOK, pageFor(lang))
	return nil
}

type guestPackagePayload struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	DurationMinutes int    `json:"durationMinutes"`
	Price           int64  `json:"price"`
	Deposit         int64  `json:"deposit"`
}

type guestBankPayload struct {
	BIN         string `json:"bin"`
	Account     string `json:"account"`
	AccountName string `json:"accountName"`
}

func (h *Handler) info(w http.ResponseWriter, r *http.Request) error {
	l, err := h.svc.activeLink(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	pkgs, err := h.d.Repo.Packages(r.Context(), l.OwnerID)
	if err != nil {
		return err
	}
	out := []guestPackagePayload{}
	for _, p := range pkgs {
		if p.Active {
			out = append(out, guestPackagePayload{
				ID: p.ID, Name: p.Name, Description: p.Description,
				DurationMinutes: p.DurationMinutes, Price: p.Price, Deposit: p.Deposit,
			})
		}
	}
	st, err := h.d.Repo.Settings(r.Context(), l.OwnerID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	respond(w, http.StatusOK, map[string]any{
		"title": l.Title, "packages": out,
		"bank":    guestBankPayload{BIN: st.BankBIN, Account: st.BankAccount, AccountName: st.BankAccountName},
		"message": st.Message, "currency": CurrencyVND,
	})
	return nil
}

func (h *Handler) createRequest(w http.ResponseWriter, r *http.Request) error {
	link, err := h.svc.activeLink(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	var in RequestInput
	if err := decodeBody(w, r, &in); err != nil {
		return err
	}
	req, replayed, err := h.svc.createRequest(r.Context(), link, in, h.d.ClientIP(r))
	if err != nil {
		return err
	}
	pay, err := h.svc.paymentFor(r.Context(), req)
	if err != nil {
		return err
	}
	// Chỉ yêu cầu vừa tạo mới gửi thư; gửi lại cùng khoá idempotency không nhân bản email.
	if !replayed && h.svc.notify.Enabled() {
		n := h.bookingNotice(r.Context(), req)
		n.Lang = guestNotifyLang(r)
		h.svc.notify.BookingCreated(n)
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	body := map[string]any{
		"request": toGuestRequestPayload(req),
		"customer": customerPayload{
			Name: req.CustomerName, Phone: req.CustomerPhone, Email: req.CustomerEmail, Note: req.CustomerNote,
		},
	}
	if pay != nil {
		body["payment"] = pay
	}
	respond(w, status, body)
	return nil
}

func (h *Handler) guestRequest(w http.ResponseWriter, r *http.Request) error {
	link, err := h.svc.activeLink(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	if err := h.svc.allowLookup(link.ID, h.d.ClientIP(r)); err != nil {
		return err
	}
	req, err := h.d.Repo.RequestByCode(r.Context(), link.ID, r.PathValue("code"))
	if err != nil {
		return err
	}
	body := map[string]any{"request": toGuestRequestPayload(req)}
	if req.Status != StatusCancelled {
		pay, err := h.svc.paymentFor(r.Context(), req)
		if err != nil {
			return err
		}
		if pay != nil {
			body["payment"] = pay
		}
	}
	respond(w, http.StatusOK, body)
	return nil
}

// ---- JSON & lỗi ----

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err != nil || mt != "application/json" {
			return fmt.Errorf("%w: cần Content-Type application/json", ErrInvalid)
		}
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBookBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return fmt.Errorf("%w: dữ liệu quá lớn", ErrInvalid)
		}
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: thiếu nội dung: %w", ErrInvalid, io.EOF)
		}
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: thừa dữ liệu sau JSON", ErrInvalid)
	}
	return nil
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	respond(w, status, protocol.ErrorResponse{Code: code, Message: msg})
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	var re rateError
	if errors.As(err, &re) {
		secs := max(1, int(re.retryAfter.Round(time.Second)/time.Second))
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		fail(w, http.StatusTooManyRequests, codeRateLimited, "bạn thử quá nhiều lần, hãy đợi ít phút rồi thử lại")
		return
	}
	switch {
	case errors.Is(err, ErrNotFound):
		if strings.HasPrefix(r.URL.Path, "/book/") && strings.Contains(r.Header.Get("Accept"), "text/html") {
			lang := guestLang(r)
			hdr := w.Header()
			hdr.Set("Content-Language", lang)
			hdr.Add("Vary", "Accept-Language")
			writeHTML(w, http.StatusNotFound, notFoundFor(lang))
			return
		}
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, ErrState):
		fail(w, http.StatusConflict, codeBookingState, ErrState.Error())
	case errors.Is(err, ErrLimit):
		w.Header().Set("Retry-After", "3600")
		fail(w, http.StatusTooManyRequests, codeRateLimited, "link đã nhận đủ yêu cầu, hãy thử lại sau")
	case errors.Is(err, ErrForbidden):
		fail(w, http.StatusForbidden, protocol.ErrCodeForbidden, err.Error())
	case errors.Is(err, ErrInvalid):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	default:
		if !errors.Is(err, context.Canceled) {
			h.d.Log.Error("lỗi booking", "route", r.Pattern, "err", err)
		}
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
