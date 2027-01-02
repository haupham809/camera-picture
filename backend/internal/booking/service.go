package booking

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/hauph/camera/backend/internal/clientip"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/vietqr"
)

const requestCodeAttempts = 5

// rateError mang thời điểm được thử lại để trả Retry-After.
type rateError struct{ retryAfter time.Duration }

func (rateError) Error() string { return "thử quá nhiều lần" }

type service struct {
	repo  Repo
	now   func() time.Time
	limit *windowLimiter
}

func (s *service) clock() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

// windowLimiter đếm lượt trong bộ nhớ tiến trình. Nhiều bản sao server không chia
// sẻ bộ đếm (giống hạn tốc độ mật khẩu album và lời mời studio), nhưng không ghi
// địa chỉ mạng xuống cơ sở dữ liệu.
type windowLimiter struct {
	mu   sync.Mutex
	hits map[string]hitWindow
}

type hitWindow struct {
	start time.Time
	count int
}

func newWindowLimiter() *windowLimiter { return &windowLimiter{hits: map[string]hitWindow{}} }

func (l *windowLimiter) allow(key string, now time.Time, window time.Duration, max int) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.hits) > 5000 {
		for k, h := range l.hits {
			if now.Sub(h.start) >= window {
				delete(l.hits, k)
			}
		}
	}
	h, ok := l.hits[key]
	if !ok || now.Sub(h.start) >= window {
		l.hits[key] = hitWindow{start: now, count: 1}
		return true, 0
	}
	h.count++
	l.hits[key] = h
	if h.count > max {
		return false, h.start.Add(window).Sub(now)
	}
	return true, 0
}

func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sinh token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func validToken(t string) bool {
	if len(t) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(t)
	return err == nil
}

func hashToken(t string) []byte {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}

// hitKey băm (link, địa chỉ mạng) để bộ đếm không giữ IP.
func hitKey(kind, linkID, ip string) string {
	sum := sha256.Sum256([]byte(linkID + "|" + clientip.Bucket(ip)))
	return kind + ":" + hex.EncodeToString(sum[:16])
}

func (s *service) allowCreate(linkID, ip string) error {
	if ok, retry := s.limit.allow(hitKey("create", linkID, ip), s.clock(), windowDuration, maxCreatePerWindow); !ok {
		return rateError{retryAfter: retry}
	}
	return nil
}

func (s *service) allowLookup(linkID, ip string) error {
	if ok, retry := s.limit.allow(hitKey("lookup", linkID, ip), s.clock(), windowDuration, maxLookupPerWindow); !ok {
		return rateError{retryAfter: retry}
	}
	return nil
}

func (s *service) allowSlots(linkID, ip string) error {
	if ok, retry := s.limit.allow(hitKey("slots", linkID, ip), s.clock(), windowDuration, maxLookupPerWindow); !ok {
		return rateError{retryAfter: retry}
	}
	return nil
}

func (s *service) activeLink(ctx context.Context, token string) (BookingLink, error) {
	if !validToken(token) {
		return BookingLink{}, ErrNotFound
	}
	return s.repo.ActiveLink(ctx, hashToken(token), s.clock())
}

// createLink sinh token 256 bit; token thô chỉ trả đúng một lần, DB giữ hash.
func (s *service) createLink(ctx context.Context, ownerID, title string, expiresInDays *int, enabled bool) (BookingLink, string, error) {
	t, err := ValidateLinkTitle(title)
	if err != nil {
		return BookingLink{}, "", err
	}
	days := defaultLinkDays
	if expiresInDays != nil {
		days = *expiresInDays
	}
	if days < 1 || days > maxLinkDays {
		return BookingLink{}, "", fmt.Errorf("%w: expiresInDays phải trong khoảng 1..%d", ErrInvalid, maxLinkDays)
	}
	token, err := newToken()
	if err != nil {
		return BookingLink{}, "", err
	}
	now := s.clock()
	l := BookingLink{
		ID: ids.New(), OwnerID: ownerID, Title: t, TokenHash: hashToken(token),
		Enabled: enabled, CreatedAt: now, ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour), UpdatedAt: now,
	}
	if err := s.repo.CreateLink(ctx, ownerID, &l, maxActiveLinks); err != nil {
		return BookingLink{}, "", err
	}
	return l, token, nil
}

// savePackage kiểm gói và điều kiện nhận cọc (cần thông tin ngân hàng nếu gói
// đang bật và có cọc > 0).
func (s *service) savePackage(ctx context.Context, ownerID string, pkgID string, in PackageInput) (ServicePackage, error) {
	p, err := ValidatePackage(in)
	if err != nil {
		return ServicePackage{}, err
	}
	// Sửa gói: kiểm tồn tại/quyền sở hữu trước, để id của studio khác vẫn là 404
	// dù studio này chưa cấu hình nhận chuyển khoản.
	var cur ServicePackage
	if pkgID != "" {
		if !validID(pkgID) {
			return ServicePackage{}, ErrNotFound
		}
		if cur, err = s.repo.Package(ctx, ownerID, pkgID); err != nil {
			return ServicePackage{}, err
		}
	}
	if p.Active && p.Deposit > 0 {
		st, err := s.repo.Settings(ctx, ownerID)
		if errors.Is(err, ErrNotFound) || (err == nil && !st.Complete()) {
			return ServicePackage{}, fmt.Errorf("%w: hãy nhập thông tin nhận chuyển khoản trước khi bật gói có tiền cọc", ErrInvalid)
		}
		if err != nil {
			return ServicePackage{}, err
		}
	}
	now := s.clock()
	p.OwnerID, p.UpdatedAt = ownerID, now
	if pkgID == "" {
		p.ID = ids.New()
		p.CreatedAt = now
		if err := s.repo.CreatePackage(ctx, ownerID, &p); err != nil {
			return ServicePackage{}, err
		}
		return p, nil
	}
	p.ID, p.CreatedAt, p.Position = cur.ID, cur.CreatedAt, cur.Position
	if err := s.repo.UpdatePackage(ctx, ownerID, &p); err != nil {
		return ServicePackage{}, err
	}
	return p, nil
}

// availabilityOrDefault đọc cấu hình lịch; chưa cấu hình là chế độ tự do.
func (s *service) availabilityOrDefault(ctx context.Context, ownerID string) (Availability, error) {
	a, err := s.repo.Availability(ctx, ownerID)
	if errors.Is(err, ErrNotFound) {
		return DefaultAvailability(), nil
	}
	if err != nil {
		return Availability{}, err
	}
	return effectiveAvailability(a), nil
}

// saveAvailability kiểm cấu hình lịch rồi ghi đè toàn bộ (kèm ID mới cho khoảng
// giờ và ngày nghỉ).
func (s *service) saveAvailability(ctx context.Context, ownerID string, in AvailabilityInput) (Availability, error) {
	a, err := ValidateAvailability(in)
	if err != nil {
		return Availability{}, err
	}
	now := s.clock()
	a.UpdatedAt = now
	for i := range a.WorkingHours {
		a.WorkingHours[i].ID = ids.New()
	}
	for i := range a.Blackouts {
		a.Blackouts[i].ID = ids.New()
		a.Blackouts[i].CreatedAt = now
	}
	if err := s.repo.PutAvailability(ctx, ownerID, a); err != nil {
		return Availability{}, err
	}
	return a, nil
}

// slotsFor sinh các khung giờ còn trống cho gói dài durationMinutes.
func (s *service) slotsFor(ctx context.Context, ownerID string, a Availability, durationMinutes int, now time.Time) ([]Slot, error) {
	a = effectiveAvailability(a)
	loc, err := a.location()
	if err != nil {
		return nil, err
	}
	nowLocal := now.In(loc)
	today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	horizonEnd := today.AddDate(0, 0, a.DaysAhead+1)
	booked, err := s.repo.SlotBookings(ctx, ownerID, now, horizonEnd.UTC(), now)
	if err != nil {
		return nil, err
	}
	return GenerateSlots(a, durationMinutes, booked, now)
}

// createRequest kiểm dữ liệu khách, chụp gói vào yêu cầu và lưu idempotent. Chế
// độ slots bắt buộc gửi khung giờ; chế độ tự do giữ nguyên luật TN-22.
func (s *service) createRequest(ctx context.Context, link BookingLink, in RequestInput, ip string) (BookingRequest, bool, error) {
	if err := s.allowCreate(link.ID, ip); err != nil {
		return BookingRequest{}, false, err
	}
	key := strings.TrimSpace(in.IdempotencyKey)
	if !idemKeyRe.MatchString(key) {
		return BookingRequest{}, false, fmt.Errorf("%w: thiếu hoặc sai khoá chống gửi trùng", ErrInvalid)
	}
	// Gửi lại cùng khoá trả yêu cầu cũ kể cả khi khung giờ đã qua/hết chỗ.
	if old, err := s.repo.RequestByKey(ctx, link.ID, key); err == nil {
		return old, true, nil
	} else if !errors.Is(err, ErrNotFound) {
		return BookingRequest{}, false, err
	}
	cust, err := cleanGuestCustomer(in.Customer)
	if err != nil {
		return BookingRequest{}, false, err
	}
	if !validID(in.PackageID) {
		return BookingRequest{}, false, fmt.Errorf("%w: gói dịch vụ không còn", ErrInvalid)
	}
	pkg, err := s.repo.Package(ctx, link.OwnerID, in.PackageID)
	if errors.Is(err, ErrNotFound) || (err == nil && !pkg.Active) {
		return BookingRequest{}, false, fmt.Errorf("%w: gói dịch vụ không còn", ErrInvalid)
	}
	if err != nil {
		return BookingRequest{}, false, err
	}
	now := s.clock()
	avail, err := s.availabilityOrDefault(ctx, link.OwnerID)
	if err != nil {
		return BookingRequest{}, false, err
	}
	var (
		day                time.Time
		clock              string
		slotStart, slotEnd *time.Time
		slotTimezone       string
		holdExpiresAt      *time.Time
	)
	if avail.SlotsEnabled {
		raw := strings.TrimSpace(in.SlotStart)
		if raw == "" {
			return BookingRequest{}, false, fmt.Errorf("%w: hãy chọn khung giờ còn trống", ErrInvalid)
		}
		start, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return BookingRequest{}, false, fmt.Errorf("%w: khung giờ phải theo dạng ISO 8601 (RFC3339)", ErrInvalid)
		}
		slot, ok, err := SlotInSchedule(avail, start, pkg.DurationMinutes, now)
		if err != nil {
			return BookingRequest{}, false, err
		}
		if !ok {
			return BookingRequest{}, false, fmt.Errorf("%w: khung giờ không thuộc lịch làm việc, đã qua hoặc vào giờ nghỉ", ErrSlotUnavailable)
		}
		loc, err := avail.location()
		if err != nil {
			return BookingRequest{}, false, err
		}
		local := slot.Start.In(loc)
		day = time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
		clock = local.Format("15:04")
		st, en := slot.Start, slot.End
		hold := now.Add(time.Duration(avail.HoldHours) * time.Hour)
		slotStart, slotEnd, slotTimezone, holdExpiresAt = &st, &en, avail.Timezone, &hold
	} else {
		if strings.TrimSpace(in.SlotStart) != "" {
			return BookingRequest{}, false, fmt.Errorf("%w: link đang dùng chế độ tự do, hãy chọn ngày giờ mong muốn", ErrInvalid)
		}
		day, clock, err = parseDesired(in.DesiredDate, in.DesiredTime, now)
		if err != nil {
			return BookingRequest{}, false, err
		}
	}
	if pkg.Deposit > 0 {
		st, err := s.repo.Settings(ctx, link.OwnerID)
		if errors.Is(err, ErrNotFound) || (err == nil && !st.Complete()) {
			return BookingRequest{}, false, fmt.Errorf("%w: studio chưa cấu hình nhận chuyển khoản", ErrInvalid)
		}
		if err != nil {
			return BookingRequest{}, false, err
		}
	}
	for attempt := 0; attempt < requestCodeAttempts; attempt++ {
		code, err := newRequestCode()
		if err != nil {
			return BookingRequest{}, false, err
		}
		r := BookingRequest{
			ID: ids.New(), Code: code, LinkID: link.ID, OwnerID: link.OwnerID, IdempotencyKey: key,
			PackageID: pkg.ID, PackageName: pkg.Name, PackageDescription: pkg.Description,
			DurationMinutes: pkg.DurationMinutes, Price: pkg.Price, Deposit: pkg.Deposit,
			CustomerName: cust.Name, CustomerPhone: cust.Phone, CustomerEmail: cust.Email, CustomerNote: cust.Note,
			DesiredDate: day, DesiredTime: clock, Status: StatusPending,
			SlotStart: slotStart, SlotEnd: slotEnd, SlotTimezone: slotTimezone, HoldExpiresAt: holdExpiresAt,
			History:   []HistoryEntry{{Status: StatusPending, At: now}},
			CreatedAt: now, UpdatedAt: now,
		}
		replayed, err := s.repo.CreateRequest(ctx, link, &r, maxRequestsPerLink, maxOpenPerDay)
		if errors.Is(err, errCodeClash) {
			continue
		}
		if err != nil {
			return BookingRequest{}, false, err
		}
		return r, replayed, nil
	}
	return BookingRequest{}, false, errors.New("không sinh được mã yêu cầu không trùng")
}

// paymentFor dựng thông tin chuyển khoản + VietQR tiền cọc. Tiền cọc 0 hoặc studio
// chưa có thông tin ngân hàng thì không có mã (nil).
func (s *service) paymentFor(ctx context.Context, r BookingRequest) (*paymentPayload, error) {
	if r.Deposit <= 0 {
		return nil, nil
	}
	st, err := s.repo.Settings(ctx, r.OwnerID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Complete() {
		return nil, nil
	}
	payload, err := vietqr.BuildPayload(st.BankBIN, st.BankAccount, st.BankAccountName, r.Deposit, r.Code)
	if err != nil {
		return nil, err
	}
	qr, err := vietqr.Snapshot(payload)
	if err != nil {
		return nil, err
	}
	return &paymentPayload{
		Currency: CurrencyVND, BankBIN: st.BankBIN, BankAccount: st.BankAccount, BankAccountName: st.BankAccountName,
		Amount: r.Deposit, Content: r.Code, VietQR: payload, QR: qr, Message: st.Message,
	}, nil
}

// convertRequest tạo khách + buổi chụp từ yêu cầu, idempotent; huỷ yêu cầu không
// xoá khách/buổi đã tạo.
func (s *service) convertRequest(ctx context.Context, ownerID, requestID string) (BookingRequest, store.Client, store.Session, bool, error) {
	if !validID(requestID) {
		return BookingRequest{}, store.Client{}, store.Session{}, false, ErrNotFound
	}
	req, err := s.repo.Request(ctx, ownerID, requestID)
	if err != nil {
		return BookingRequest{}, store.Client{}, store.Session{}, false, err
	}
	sessionName := strings.TrimSpace(req.PackageName + " · " + req.CustomerName)
	if len([]rune(sessionName)) > 120 {
		sessionName = string([]rune(sessionName)[:120])
	}
	return s.repo.ConvertRequest(ctx, ownerID, requestID, sessionName, s.clock())
}
