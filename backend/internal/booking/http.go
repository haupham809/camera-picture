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
	h.svc = &service{repo: d.Repo, now: d.Now, limit: lim}
	return h, nil
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/me/booking/settings", h.owner(AccessRead, h.getSettings))
	mux.HandleFunc("PUT /v1/me/booking/settings", h.owner(AccessManage, h.putSettings))
	mux.HandleFunc("GET /v1/me/booking/availability", h.owner(AccessRead, h.getAvailability))
	mux.HandleFunc("PUT /v1/me/booking/availability", h.owner(AccessManage, h.putAvailability))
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
	mux.HandleFunc("GET /book/{token}/slots", h.public(h.slots))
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

type workingHourPayload struct {
	ID        string `json:"id,omitempty"`
	Weekday   int    `json:"weekday"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
}

type blackoutPayload struct {
	ID        string `json:"id,omitempty"`
	Date      string `json:"date"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	Reason    string `json:"reason,omitempty"`
}

type availabilityPayload struct {
	Timezone     string               `json:"timezone"`
	StepMinutes  int                  `json:"stepMinutes"`
	Capacity     int                  `json:"capacity"`
	HoldHours    int                  `json:"holdHours"`
	DaysAhead    int                  `json:"daysAhead"`
	SlotsEnabled bool                 `json:"slotsEnabled"`
	WorkingHours []workingHourPayload `json:"workingHours"`
	Blackouts    []blackoutPayload    `json:"blackouts"`
	UpdatedAt    time.Time            `json:"updatedAt,omitempty"`
}

func toAvailabilityPayload(a Availability) availabilityPayload {
	a = effectiveAvailability(a)
	hours := make([]workingHourPayload, 0, len(a.WorkingHours))
	for _, wh := range a.WorkingHours {
		hours = append(hours, workingHourPayload{
			ID: wh.ID, Weekday: wh.Weekday, StartTime: formatMinutes(wh.StartMinute), EndTime: formatMinutes(wh.EndMinute),
		})
	}
	blackouts := make([]blackoutPayload, 0, len(a.Blackouts))
	for _, b := range a.Blackouts {
		p := blackoutPayload{ID: b.ID, Date: b.Date.UTC().Format(dateLayout), Reason: b.Reason}
		if !b.WholeDay {
			p.StartTime, p.EndTime = formatMinutes(b.StartMinute), formatMinutes(b.EndMinute)
		}
		blackouts = append(blackouts, p)
	}
	return availabilityPayload{
		Timezone: a.Timezone, StepMinutes: a.StepMinutes, Capacity: a.Capacity,
		HoldHours: a.HoldHours, DaysAhead: a.DaysAhead, SlotsEnabled: a.SlotsEnabled,
		WorkingHours: hours, Blackouts: blackouts, UpdatedAt: a.UpdatedAt,
	}
}

func (h *Handler) getAvailability(w http.ResponseWriter, r *http.Request, ownerID string) error {
	a, err := h.d.Repo.Availability(r.Context(), ownerID)
	if errors.Is(err, ErrNotFound) {
		respond(w, http.StatusOK, toAvailabilityPayload(DefaultAvailability()))
		return nil
	}
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toAvailabilityPayload(a))
	return nil
}

func (h *Handler) putAvailability(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var in AvailabilityInput
	if err := decodeBody(w, r, &in); err != nil {
		return err
	}
	a, err := h.svc.saveAvailability(r.Context(), ownerID, in)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toAvailabilityPayload(a))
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

type requestSlotPayload struct {
	SlotStart        *time.Time `json:"slotStart,omitempty"`
	SlotEnd          *time.Time `json:"slotEnd,omitempty"`
	SlotTimezone     string     `json:"slotTimezone,omitempty"`
	HoldExpiresAt    *time.Time `json:"holdExpiresAt,omitempty"`
	HoldExpiresLocal string     `json:"holdExpiresLocal,omitempty"`
	HoldState        string     `json:"holdState,omitempty"`
}

func slotFields(r BookingRequest, now time.Time) requestSlotPayload {
	out := requestSlotPayload{
		SlotStart: r.SlotStart, SlotEnd: r.SlotEnd, SlotTimezone: r.SlotTimezone,
		HoldExpiresAt: r.HoldExpiresAt, HoldState: r.HoldState(now),
	}
	if r.HoldExpiresAt != nil {
		out.HoldExpiresLocal = localAt(*r.HoldExpiresAt, r.SlotTimezone).Format("2006-01-02 15:04")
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
	requestSlotPayload
}

func toOwnerRequestPayload(r BookingRequest, now time.Time) ownerRequestPayload {
	return ownerRequestPayload{
		ID: r.ID, Code: r.Code, LinkID: r.LinkID, PackageID: r.PackageID,
		PackageName: r.PackageName, PackageDescription: r.PackageDescription,
		DurationMinutes: r.DurationMinutes, Price: r.Price, Deposit: r.Deposit,
		Customer:    customerPayload{Name: r.CustomerName, Phone: r.CustomerPhone, Email: r.CustomerEmail, Note: r.CustomerNote},
		DesiredDate: r.DesiredDate.UTC().Format(dateLayout), DesiredTime: r.DesiredTime,
		Status: r.Status, DepositPaid: r.DepositPaid, DepositPaidAt: r.DepositPaidAt, DepositReference: r.DepositReference,
		History: toHistory(r.History), ClientID: r.ClientID, SessionID: r.SessionID,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		requestSlotPayload: slotFields(r, now),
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
	requestSlotPayload
}

func toGuestRequestPayload(r BookingRequest, now time.Time) guestRequestPayload {
	return guestRequestPayload{
		Code: r.Code, Status: r.Status, DepositPaid: r.DepositPaid,
		PackageName: r.PackageName, PackageDescription: r.PackageDescription,
		DurationMinutes: r.DurationMinutes, Price: r.Price, Deposit: r.Deposit, Currency: CurrencyVND,
		DesiredDate: r.DesiredDate.UTC().Format(dateLayout), DesiredTime: r.DesiredTime,
		History: toHistory(r.History), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		requestSlotPayload: slotFields(r, now),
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
	now := h.svc.clock()
	out := make([]ownerRequestPayload, 0, len(list))
	for _, req := range list {
		out = append(out, toOwnerRequestPayload(req, now))
	}
	respond(w, http.StatusOK, map[string]any{"requests": out})
	return nil
}

func (h *Handler) getRequest(w http.ResponseWriter, r *http.Request, ownerID string) error {
	req, err := h.d.Repo.Request(r.Context(), ownerID, r.PathValue("requestID"))
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toOwnerRequestPayload(req, h.svc.clock()))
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
	reqOut, err := h.d.Repo.SetRequestStatus(r.Context(), ownerID, r.PathValue("requestID"), to, h.svc.clock())
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toOwnerRequestPayload(reqOut, h.svc.clock()))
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
	reqOut, err := h.d.Repo.SetRequestDeposit(r.Context(), ownerID, r.PathValue("requestID"), *req.Paid, ref, h.svc.clock())
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, toOwnerRequestPayload(reqOut, h.svc.clock()))
	return nil
}

func (h *Handler) convertRequest(w http.ResponseWriter, r *http.Request, ownerID string) error {
	req, cl, se, created, err := h.svc.convertRequest(r.Context(), ownerID, r.PathValue("requestID"))
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, map[string]any{
		"request": toOwnerRequestPayload(req, h.svc.clock()), "client": cl, "session": se, "created": created,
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
	avail, err := h.svc.availabilityOrDefault(r.Context(), l.OwnerID)
	if err != nil {
		return err
	}
	respond(w, http.StatusOK, map[string]any{
		"title": l.Title, "packages": out,
		"bank":    guestBankPayload{BIN: st.BankBIN, Account: st.BankAccount, AccountName: st.BankAccountName},
		"message": st.Message, "currency": CurrencyVND,
		"slots": guestSlotsConfigPayload{
			Enabled: avail.SlotsEnabled, Timezone: avail.Timezone, DaysAhead: avail.DaysAhead,
			HoldHours: avail.HoldHours, StepMinutes: avail.StepMinutes,
		},
	})
	return nil
}

type guestSlotsConfigPayload struct {
	Enabled     bool   `json:"enabled"`
	Timezone    string `json:"timezone"`
	DaysAhead   int    `json:"daysAhead"`
	HoldHours   int    `json:"holdHours"`
	StepMinutes int    `json:"stepMinutes"`
}

type slotPayload struct {
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Date      string    `json:"date"`
	StartTime string    `json:"startTime"`
	EndTime   string    `json:"endTime"`
	Weekday   int       `json:"weekday"`
}

// slots liệt kê khung giờ còn trống cho một gói trong N ngày tới theo múi giờ studio.
func (h *Handler) slots(w http.ResponseWriter, r *http.Request) error {
	link, err := h.svc.activeLink(r.Context(), r.PathValue("token"))
	if err != nil {
		return err
	}
	if err := h.svc.allowSlots(link.ID, h.d.ClientIP(r)); err != nil {
		return err
	}
	pkgID := r.URL.Query().Get("packageId")
	if !validID(pkgID) {
		return fmt.Errorf("%w: gói dịch vụ không còn", ErrInvalid)
	}
	pkg, err := h.d.Repo.Package(r.Context(), link.OwnerID, pkgID)
	if errors.Is(err, ErrNotFound) || (err == nil && !pkg.Active) {
		return fmt.Errorf("%w: gói dịch vụ không còn", ErrInvalid)
	}
	if err != nil {
		return err
	}
	avail, err := h.svc.availabilityOrDefault(r.Context(), link.OwnerID)
	if err != nil {
		return err
	}
	out := []slotPayload{}
	if avail.SlotsEnabled {
		list, err := h.svc.slotsFor(r.Context(), link.OwnerID, avail, pkg.DurationMinutes, h.svc.clock())
		if err != nil {
			return err
		}
		for _, sl := range list {
			out = append(out, slotPayload{
				Start: sl.Start, End: sl.End, Date: sl.Date, StartTime: sl.StartTime, EndTime: sl.EndTime, Weekday: sl.Weekday,
			})
		}
	}
	respond(w, http.StatusOK, map[string]any{
		"enabled": avail.SlotsEnabled, "timezone": avail.Timezone, "daysAhead": avail.DaysAhead,
		"holdHours": avail.HoldHours, "stepMinutes": avail.StepMinutes, "slots": out,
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
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
	}
	body := map[string]any{
		"request": toGuestRequestPayload(req, h.svc.clock()),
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
	body := map[string]any{"request": toGuestRequestPayload(req, h.svc.clock())}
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
	case errors.Is(err, ErrSlotFull):
		fail(w, http.StatusConflict, codeSlotFull, err.Error())
	case errors.Is(err, ErrSlotUnavailable):
		fail(w, http.StatusConflict, codeSlotUnavailable, err.Error())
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
