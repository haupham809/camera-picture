package booking

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Đặt lịch buổi chụp có cọc: studio tự đặt gói dịch vụ và tạo link công khai;
// khách chọn gói, ngày giờ mong muốn (hoặc khung giờ còn trống khi studio bật
// lịch làm việc — availability.go), để lại liên hệ rồi nhận mã yêu cầu + VietQR
// tiền cọc. App không tự đối soát ngân hàng, không đồng bộ Google Calendar và
// không gửi email/SMS nhắc hẹn.

type RequestStatus string

const (
	StatusPending   RequestStatus = "pending"
	StatusConfirmed RequestStatus = "confirmed"
	StatusCancelled RequestStatus = "cancelled"
	StatusCompleted RequestStatus = "completed"

	CurrencyVND = "VND"

	maxPackages          = 50
	maxPackageName       = 80
	maxPackageDesc       = 500
	minDurationMinutes   = 15
	maxDurationMinutes   = 1440
	maxPriceVND          = 100_000_000
	maxBookingMessage    = 300
	maxBankName          = 50
	maxLinkTitle         = 120
	defaultLinkDays      = 30
	maxLinkDays          = 365
	maxActiveLinks       = 50
	maxRequestName       = 80
	maxRequestNote       = 500
	maxDepositReference  = 80
	maxRequestsPerLink   = 500
	maxOpenPerDay        = 30
	maxCreatePerWindow   = 20
	maxLookupPerWindow   = 120
	windowDuration       = 15 * time.Minute
	maxIdempotencyLength = 64

	codeBookingState = "booking_state"
)

var (
	ErrNotFound  = errors.New("không tìm thấy")
	ErrInvalid   = errors.New("dữ liệu không hợp lệ")
	ErrForbidden = errors.New("không đủ quyền")
	// ErrLimit: link đã nhận đủ yêu cầu (tổng hoặc trong ngày) hoặc rate limit.
	ErrLimit = errors.New("đã đạt giới hạn")
	// ErrState: chuyển trạng thái yêu cầu không hợp lệ.
	ErrState = errors.New("trạng thái yêu cầu không hợp lệ")
	// errCodeClash: mã yêu cầu trùng ngẫu nhiên — thử lại với mã mới.
	errCodeClash = errors.New("trùng mã yêu cầu")
)

var (
	packageNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,15}$`)
	bankBINRe      = regexp.MustCompile(`^[0-9]{6}$`)
	bankAccountRe  = regexp.MustCompile(`^[0-9]{6,19}$`)
	bookingCodeRe  = regexp.MustCompile(`^BK-[A-Z0-9]{8}$`)
	idemKeyRe      = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	phoneClean     = strings.NewReplacer(" ", "", "-", "", ".", "", "(", "", ")", "")
	phoneRe        = regexp.MustCompile(`^\+?[0-9]{7,15}$`)
	emailRe        = regexp.MustCompile(`^[^\s@<>()",;:]+@[^\s@<>()",;:]+\.[A-Za-z]{2,}$`)
	timeRe         = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	dateLayout     = "2006-01-02"
	maxAdvanceDays = 365
)

// ServicePackage là một gói dịch vụ do studio tự đặt. Giá và tiền cọc là số
// nguyên VND; tiền cọc <= giá. Không có giá mặc định nào trong mã nguồn.
type ServicePackage struct {
	ID              string
	OwnerID         string
	Name            string
	Description     string
	DurationMinutes int
	Price           int64
	Deposit         int64
	Active          bool
	Position        int
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// PackageInput là thân tạo/sửa gói.
type PackageInput struct {
	Name            string `json:"name"`
	Description     string `json:"description"`
	DurationMinutes int    `json:"durationMinutes"`
	Price           int64  `json:"price"`
	Deposit         int64  `json:"deposit"`
	Active          bool   `json:"active"`
}

// BookingSettings: thông tin nhận chuyển khoản và lời nhắn của studio, cùng
// quy ước kiểm với cấu hình bán ảnh (TN-18).
type BookingSettings struct {
	BankBIN         string
	BankAccount     string
	BankAccountName string
	Message         string
	UpdatedAt       time.Time
}

// SettingsInput là thân PUT /v1/me/booking/settings.
type SettingsInput struct {
	BankBIN         string `json:"bankBin"`
	BankAccount     string `json:"bankAccount"`
	BankAccountName string `json:"bankAccountName"`
	Message         string `json:"message"`
}

// BookingLink là link công khai đặt lịch; chỉ lưu hash của token.
type BookingLink struct {
	ID        string
	OwnerID   string
	Title     string
	TokenHash []byte
	Enabled   bool
	ExpiresAt time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Active cho biết link còn nhận yêu cầu tại thời điểm now.
func (l BookingLink) Active(now time.Time) bool {
	return l.Enabled && l.RevokedAt == nil && now.Before(l.ExpiresAt)
}

// HistoryEntry là một lần đổi trạng thái yêu cầu.
type HistoryEntry struct {
	Status RequestStatus `json:"status"`
	At     time.Time     `json:"at"`
}

// GuestCustomer là liên hệ khách nhập trên trang công khai.
type GuestCustomer struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
	Email string `json:"email"`
	Note  string `json:"note"`
}

// RequestInput là thân POST /book/{token}/requests. Chế độ tự do dùng
// DesiredDate/DesiredTime như TN-22; chế độ chọn khung gửi SlotStart (RFC3339).
type RequestInput struct {
	IdempotencyKey string        `json:"idempotencyKey"`
	PackageID      string        `json:"packageId"`
	Customer       GuestCustomer `json:"customer"`
	DesiredDate    string        `json:"desiredDate"`
	DesiredTime    string        `json:"desiredTime"`
	SlotStart      string        `json:"slotStart"`
}

// BookingRequest là yêu cầu đặt lịch, kèm bản chụp gói lúc khách gửi.
type BookingRequest struct {
	ID                 string
	Code               string
	LinkID             string
	OwnerID            string
	IdempotencyKey     string
	PackageID          string
	PackageName        string
	PackageDescription string
	DurationMinutes    int
	Price              int64
	Deposit            int64
	CustomerName       string
	CustomerPhone      string
	CustomerEmail      string
	CustomerNote       string
	DesiredDate        time.Time // 00:00 UTC của ngày khách mong muốn (giờ studio)
	DesiredTime        string    // "HH:MM" hoặc rỗng (giờ studio)
	// Khung giờ đã chọn (chế độ slots); yêu cầu tự do để nil.
	SlotStart        *time.Time
	SlotEnd          *time.Time
	SlotTimezone     string
	HoldExpiresAt    *time.Time
	Status           RequestStatus
	DepositPaid      bool
	DepositPaidAt    *time.Time
	DepositReference string
	History          []HistoryEntry
	ClientID         string
	SessionID        string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// ValidPackageID kiểm mã gói (chữ thường, số, gạch ngang) — giống mã cỡ in.
func ValidPackageID(s string) bool { return packageNameRe.MatchString(s) }

func validID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	raw := strings.ReplaceAll(id, "-", "")
	if len(raw) != 32 || strings.ToLower(raw) != raw {
		return false
	}
	for _, c := range raw {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func cleanText(field, v string, maxRunes int, multiline bool) (string, error) {
	if !utf8.ValidString(v) {
		return "", fmt.Errorf("%w: %s chứa ký tự không hợp lệ", ErrInvalid, field)
	}
	v = strings.ReplaceAll(v, "\r\n", "\n")
	bad := false
	v = strings.Map(func(r rune) rune {
		switch {
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			return -1
		case multiline && (r == '\n' || r == '\t'):
			return r
		case unicode.IsControl(r):
			bad = true
		}
		return r
	}, v)
	if bad {
		return "", fmt.Errorf("%w: %s chứa ký tự không hợp lệ", ErrInvalid, field)
	}
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > maxRunes {
		return "", fmt.Errorf("%w: %s dài quá %d ký tự", ErrInvalid, field, maxRunes)
	}
	return v, nil
}

// ValidatePackage kiểm chặt một gói dịch vụ.
func ValidatePackage(in PackageInput) (ServicePackage, error) {
	name, err := cleanText("tên gói", in.Name, maxPackageName, false)
	if err != nil {
		return ServicePackage{}, err
	}
	if name == "" {
		return ServicePackage{}, fmt.Errorf("%w: hãy nhập tên gói", ErrInvalid)
	}
	desc, err := cleanText("mô tả gói", in.Description, maxPackageDesc, true)
	if err != nil {
		return ServicePackage{}, err
	}
	if in.DurationMinutes < minDurationMinutes || in.DurationMinutes > maxDurationMinutes {
		return ServicePackage{}, fmt.Errorf("%w: thời lượng phải trong khoảng %d..%d phút", ErrInvalid, minDurationMinutes, maxDurationMinutes)
	}
	if in.Price < 0 || in.Price > maxPriceVND {
		return ServicePackage{}, fmt.Errorf("%w: giá phải trong khoảng 0..%d VND", ErrInvalid, maxPriceVND)
	}
	if in.Deposit < 0 || in.Deposit > in.Price {
		return ServicePackage{}, fmt.Errorf("%w: tiền cọc phải từ 0 đến không quá giá gói", ErrInvalid)
	}
	return ServicePackage{
		Name: name, Description: desc, DurationMinutes: in.DurationMinutes,
		Price: in.Price, Deposit: in.Deposit, Active: in.Active,
	}, nil
}

// ValidateSettings kiểm thông tin nhận chuyển khoản và lời nhắn. Khi có bất kỳ
// trường ngân hàng nào, phải đủ cả ba để khách chuyển khoản được.
func ValidateSettings(in SettingsInput) (BookingSettings, error) {
	bin := strings.TrimSpace(in.BankBIN)
	if bin != "" && (!bankBINRe.MatchString(bin) || bin == "000000") {
		return BookingSettings{}, fmt.Errorf("%w: mã ngân hàng (BIN Napas) phải là 6 chữ số", ErrInvalid)
	}
	account := strings.TrimSpace(in.BankAccount)
	if account != "" && !bankAccountRe.MatchString(account) {
		return BookingSettings{}, fmt.Errorf("%w: số tài khoản phải gồm 6..19 chữ số", ErrInvalid)
	}
	name, err := cleanText("tên chủ tài khoản", in.BankAccountName, maxBankName, false)
	if err != nil {
		return BookingSettings{}, err
	}
	msg, err := cleanText("lời nhắn", in.Message, maxBookingMessage, true)
	if err != nil {
		return BookingSettings{}, err
	}
	if (bin != "" || account != "" || name != "") && (bin == "" || account == "" || name == "") {
		return BookingSettings{}, fmt.Errorf("%w: cần đủ mã ngân hàng, số tài khoản và tên chủ tài khoản", ErrInvalid)
	}
	return BookingSettings{BankBIN: bin, BankAccount: account, BankAccountName: name, Message: msg}, nil
}

// SettingsComplete: đủ thông tin nhận chuyển khoản hay chưa.
func (s BookingSettings) Complete() bool {
	return s.BankBIN != "" && s.BankAccount != "" && s.BankAccountName != ""
}

// ValidateLinkTitle chuẩn hoá tiêu đề link (có thể rỗng).
func ValidateLinkTitle(title string) (string, error) {
	return cleanText("tiêu đề link", title, maxLinkTitle, false)
}

// cleanGuestCustomer chuẩn hoá liên hệ khách: tên bắt buộc, SĐT bắt buộc,
// email tuỳ chọn, ghi chú tuỳ chọn.
func cleanGuestCustomer(in GuestCustomer) (GuestCustomer, error) {
	name, err := cleanText("tên khách", in.Name, maxRequestName, false)
	if err != nil {
		return GuestCustomer{}, err
	}
	if name == "" {
		return GuestCustomer{}, fmt.Errorf("%w: hãy nhập tên", ErrInvalid)
	}
	phone := phoneClean.Replace(strings.TrimSpace(in.Phone))
	if phone == "" || !phoneRe.MatchString(phone) {
		return GuestCustomer{}, fmt.Errorf("%w: số điện thoại không hợp lệ", ErrInvalid)
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email != "" && (len(email) > 254 || !emailRe.MatchString(email)) {
		return GuestCustomer{}, fmt.Errorf("%w: email không hợp lệ", ErrInvalid)
	}
	note, err := cleanText("ghi chú", in.Note, maxRequestNote, true)
	if err != nil {
		return GuestCustomer{}, err
	}
	return GuestCustomer{Name: name, Phone: phone, Email: email, Note: note}, nil
}

// parseDesired kiểm ngày/giờ mong muốn. Ngày bắt buộc, không được ở quá khứ
// (so theo ngày UTC của máy chủ) và không xa hơn 365 ngày; giờ rỗng hoặc HH:MM.
func parseDesired(date, clock string, now time.Time) (time.Time, string, error) {
	date = strings.TrimSpace(date)
	day, err := time.ParseInLocation(dateLayout, date, time.UTC)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("%w: ngày mong muốn phải theo dạng YYYY-MM-DD", ErrInvalid)
	}
	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	if day.Before(today) {
		return time.Time{}, "", fmt.Errorf("%w: ngày mong muốn không được ở quá khứ", ErrInvalid)
	}
	if day.After(today.AddDate(0, 0, maxAdvanceDays)) {
		return time.Time{}, "", fmt.Errorf("%w: ngày mong muốn xa quá %d ngày", ErrInvalid, maxAdvanceDays)
	}
	clock = strings.TrimSpace(clock)
	if clock != "" && !timeRe.MatchString(clock) {
		return time.Time{}, "", fmt.Errorf("%w: giờ mong muốn phải theo dạng HH:MM", ErrInvalid)
	}
	return day, clock, nil
}

// DesiredStart là thời điểm dùng làm ngày chụp cho buổi chụp tạo từ yêu cầu:
// có khung giờ thì đúng thời điểm khung (UTC); yêu cầu tự do giữ cách cũ — ngày
// mong muốn kèm giờ hiểu theo UTC vì máy chủ không biết múi giờ studio.
func (r BookingRequest) DesiredStart() time.Time {
	if r.SlotStart != nil {
		return r.SlotStart.UTC()
	}
	t := r.DesiredDate.UTC()
	if r.DesiredTime != "" {
		if d, err := time.Parse("15:04", r.DesiredTime); err == nil {
			t = t.Add(time.Duration(d.Hour())*time.Hour + time.Duration(d.Minute())*time.Minute)
		}
	}
	return t
}

// canTransition: cùng trạng thái là idempotent (thành công, không đổi gì).
func canTransition(from, to RequestStatus) bool {
	switch from {
	case StatusPending:
		return to == StatusConfirmed || to == StatusCancelled
	case StatusConfirmed:
		return to == StatusCompleted || to == StatusCancelled
	}
	return false
}

func validStatus(s string) (RequestStatus, bool) {
	switch RequestStatus(s) {
	case StatusPending, StatusConfirmed, StatusCancelled, StatusCompleted:
		return RequestStatus(s), true
	}
	return "", false
}

// newRequestCode sinh mã BK-XXXXXXXX từ bảng chữ không dễ nhầm.
func newRequestCode() (string, error) {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sinh mã yêu cầu: %w", err)
	}
	b := make([]byte, 8)
	for i, v := range raw {
		b[i] = alphabet[int(v)%len(alphabet)]
	}
	return "BK-" + string(b), nil
}
