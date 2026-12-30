package gallery

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Bán ảnh & đặt in cho khách. Mọi giá và tổng tiền do máy chủ tự tính từ bảng
// giá studio đặt trong photo_order_settings; yêu cầu của client chỉ nói ảnh nào,
// cỡ nào, số lượng bao nhiêu. Không lưu địa chỉ mạng của khách.
//
// Đây KHÔNG phải cổng thanh toán: app chỉ ghi nhận đơn, in mã VietQR để khách
// chuyển khoản, và studio tự xác nhận đã nhận tiền bằng tay. Không đối soát ngân
// hàng, không hoàn tiền tự động.

type OrderStatus string

const (
	OrderPending   OrderStatus = "pending"
	OrderConfirmed OrderStatus = "confirmed"
	OrderPreparing OrderStatus = "preparing"
	OrderDelivered OrderStatus = "delivered"
	OrderCancelled OrderStatus = "cancelled"
)

const (
	OrderKindPrint   = "print"
	OrderKindDigital = "digital"

	CurrencyVND = "VND"

	maxOrderSizes        = 20
	maxOrderSizeLabel    = 40
	minOrderSizeMM       = 20
	maxOrderSizeMM       = 2000
	maxOrderPriceVND     = 100_000_000
	maxOrderMessageRunes = 300
	maxOrderNameRunes    = 60
	maxOrderNoteRunes    = 500
	maxOrderBankName     = 50

	maxOrderItems        = 40
	maxOrderQuantity     = 50
	maxOrderTotalQty     = 150
	maxOrderTotalVND     = 500_000_000
	maxOrdersPerShare    = 300
	maxOrdersClient      = 20
	maxOrderQuotesClient = 120
	maxIdempotencyKey    = 64

	codePhotoOrderState    = "order_state"
	codePhotoOrdersClosed  = "orders_closed"
	codePhotoOrderNotFound = "order_not_found"
)

var (
	// ErrOrdersClosed: studio đã tắt nhận đơn (hoặc chưa cấu hình xong).
	ErrOrdersClosed = errors.New("studio đang tạm đóng nhận đơn")
	// ErrOrderState: chuyển trạng thái không hợp lệ.
	ErrOrderState = errors.New("không chuyển được sang trạng thái đó")
	// errOrderCodeClash: mã đơn trùng ngẫu nhiên — thử lại với mã mới.
	errOrderCodeClash = errors.New("trùng mã đơn")
)

// PrintSize là một cỡ in trong bảng giá của studio. Giá là số nguyên VND cho
// một bản in, do studio tự đặt, KHÔNG có giá mặc định nào trong mã nguồn.
type PrintSize struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	WidthMM  int    `json:"widthMm"`
	HeightMM int    `json:"heightMm"`
	Price    int64  `json:"price"`
}

// OrderSettings là cấu hình bán hàng của một studio (tài khoản chủ).
// DigitalPrice = 0 nghĩa là không bán bản số.
type OrderSettings struct {
	Enabled         bool
	Sizes           []PrintSize
	DigitalPrice    int64
	BankBIN         string
	BankAccount     string
	BankAccountName string
	Message         string
	UpdatedAt       time.Time
}

var (
	orderSizeKeyRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,15}$`)
	orderBankBINRe  = regexp.MustCompile(`^[0-9]{6}$`)
	orderAccountRe  = regexp.MustCompile(`^[0-9]{6,19}$`)
	orderCodeRe     = regexp.MustCompile(`^DH-[A-Z0-9]{8}$`)
	orderIdemKeyRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
	orderPhoneClean = strings.NewReplacer(" ", "", "-", "", ".", "", "(", "", ")", "")
	orderPhoneRe    = regexp.MustCompile(`^\+?[0-9]{9,15}$`)
	orderEmailRe    = regexp.MustCompile(`^[^\s@<>()",;:]+@[^\s@<>()",;:]+\.[A-Za-z]{2,}$`)
)

// ValidateOrderSettings kiểm chặt cấu hình bán hàng. Khi Enabled, mọi thứ cần
// để khách đặt được (ít nhất một cỡ, thông tin chuyển khoản) đều phải có.
func ValidateOrderSettings(in OrderSettings) (OrderSettings, error) {
	out := OrderSettings{Enabled: in.Enabled, DigitalPrice: in.DigitalPrice}
	if in.DigitalPrice < 0 || in.DigitalPrice > maxOrderPriceVND {
		return OrderSettings{}, fmt.Errorf("%w: giá bản số phải trong khoảng 0..%d VND", ErrInvalid, maxOrderPriceVND)
	}
	if len(in.Sizes) > maxOrderSizes {
		return OrderSettings{}, fmt.Errorf("%w: tối đa %d cỡ in", ErrInvalid, maxOrderSizes)
	}
	seen := map[string]bool{}
	out.Sizes = make([]PrintSize, 0, len(in.Sizes))
	for i, s := range in.Sizes {
		key := strings.ToLower(strings.TrimSpace(s.Key))
		if !orderSizeKeyRe.MatchString(key) {
			return OrderSettings{}, fmt.Errorf("%w: cỡ in thứ %d có mã không hợp lệ (chữ thường, số, gạch ngang, tối đa 16 ký tự)", ErrInvalid, i+1)
		}
		if seen[key] {
			return OrderSettings{}, fmt.Errorf("%w: mã cỡ in %q bị trùng", ErrInvalid, key)
		}
		seen[key] = true
		label, err := cleanText("tên cỡ in", s.Label, maxOrderSizeLabel, false)
		if err != nil {
			return OrderSettings{}, err
		}
		if label == "" {
			return OrderSettings{}, fmt.Errorf("%w: cỡ in thứ %d thiếu tên", ErrInvalid, i+1)
		}
		if s.WidthMM < minOrderSizeMM || s.WidthMM > maxOrderSizeMM || s.HeightMM < minOrderSizeMM || s.HeightMM > maxOrderSizeMM {
			return OrderSettings{}, fmt.Errorf("%w: kích thước cỡ in phải trong khoảng %d..%d mm", ErrInvalid, minOrderSizeMM, maxOrderSizeMM)
		}
		if s.Price < 1 || s.Price > maxOrderPriceVND {
			return OrderSettings{}, fmt.Errorf("%w: giá cỡ in phải trong khoảng 1..%d VND", ErrInvalid, maxOrderPriceVND)
		}
		out.Sizes = append(out.Sizes, PrintSize{Key: key, Label: label, WidthMM: s.WidthMM, HeightMM: s.HeightMM, Price: s.Price})
	}

	bin := strings.TrimSpace(in.BankBIN)
	if bin != "" && (!orderBankBINRe.MatchString(bin) || bin == "000000") {
		return OrderSettings{}, fmt.Errorf("%w: mã ngân hàng (BIN Napas) phải là 6 chữ số", ErrInvalid)
	}
	account := strings.TrimSpace(in.BankAccount)
	if account != "" && !orderAccountRe.MatchString(account) {
		return OrderSettings{}, fmt.Errorf("%w: số tài khoản phải gồm 6..19 chữ số", ErrInvalid)
	}
	name, err := cleanText("tên chủ tài khoản", in.BankAccountName, maxOrderBankName, false)
	if err != nil {
		return OrderSettings{}, err
	}
	msg, err := cleanText("lời nhắn", in.Message, maxOrderMessageRunes, true)
	if err != nil {
		return OrderSettings{}, err
	}
	out.BankBIN, out.BankAccount, out.BankAccountName, out.Message = bin, account, name, msg

	if out.Enabled {
		if len(out.Sizes) == 0 && out.DigitalPrice == 0 {
			return OrderSettings{}, fmt.Errorf("%w: cần ít nhất một cỡ in hoặc giá bản số trước khi bật nhận đơn", ErrInvalid)
		}
		if out.BankBIN == "" || out.BankAccount == "" || out.BankAccountName == "" {
			return OrderSettings{}, fmt.Errorf("%w: cần đủ mã ngân hàng, số tài khoản và tên chủ tài khoản trước khi bật nhận đơn", ErrInvalid)
		}
	}
	return out, nil
}

// OrderItemRequest là yêu cầu của khách cho một dòng; KHÔNG có trường giá.
type OrderItemRequest struct {
	ImageID  string `json:"imageId"`
	Kind     string `json:"kind"`
	SizeKey  string `json:"sizeKey"`
	Quantity int    `json:"quantity"`
}

// PhotoOrderItem là dòng đơn đã chụp lại (snapshot). Không có khoá ngoại tới ảnh.
type PhotoOrderItem struct {
	ID        string
	ImageID   string
	Filename  string
	Kind      string
	SizeKey   string
	SizeLabel string
	WidthMM   int
	HeightMM  int
	Quantity  int
	UnitPrice int64
	LineTotal int64
}

// OrderHistoryEntry là một lần đổi trạng thái.
type OrderHistoryEntry struct {
	Status OrderStatus `json:"status"`
	At     time.Time   `json:"at"`
}

// PhotoOrder là một đơn khách đặt trên link album.
type PhotoOrder struct {
	ID             string
	Code           string
	ShareID        string
	SessionID      string
	OwnerID        string
	IdempotencyKey string
	CustomerName   string
	CustomerPhone  string
	CustomerEmail  string
	CustomerNote   string
	Items          []PhotoOrderItem
	Total          int64
	Status         OrderStatus
	Paid           bool
	PaidAt         *time.Time
	// PaidAmount là số tiền thực nhận ghi từ đối soát chuyển khoản; nil khi chưa
	// có hoặc khi studio tự xác nhận nhận tiền bằng tay.
	PaidAmount *int64
	History    []OrderHistoryEntry
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// OrderQuote là kết quả tính tiền phía máy chủ.
type OrderQuote struct {
	Items    []PhotoOrderItem
	Total    int64
	Currency string
}

// CustomerInput là tên/SĐT/email/ghi chú khách nhập trên trang.
type CustomerInput struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
	Email string `json:"email"`
	Note  string `json:"note"`
}

// OrderCreateInput là thân POST /g/{token}/orders.
type OrderCreateInput struct {
	IdempotencyKey string             `json:"idempotencyKey"`
	Customer       CustomerInput      `json:"customer"`
	Items          []OrderItemRequest `json:"items"`
}

// canTransition cho biết có được chuyển từ -> sang không. Cùng trạng thái là
// idempotent (được coi là thành công, không đổi gì).
func canTransition(from, to OrderStatus) bool {
	switch from {
	case OrderPending:
		return to == OrderConfirmed || to == OrderCancelled
	case OrderConfirmed:
		return to == OrderPreparing || to == OrderDelivered || to == OrderCancelled
	case OrderPreparing:
		return to == OrderDelivered || to == OrderCancelled
	}
	return false
}

func validOrderStatus(s string) (OrderStatus, bool) {
	switch OrderStatus(s) {
	case OrderPending, OrderConfirmed, OrderPreparing, OrderDelivered, OrderCancelled:
		return OrderStatus(s), true
	}
	return "", false
}

// newOrderCode sinh mã đơn DH-XXXXXXXX từ bảng chữ không dễ nhầm (không có 0/O/1/I).
func newOrderCode() (string, error) {
	const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sinh mã đơn: %w", err)
	}
	b := make([]byte, 8)
	for i, v := range raw {
		b[i] = alphabet[int(v)%len(alphabet)]
	}
	return "DH-" + string(b), nil
}

// cleanCustomer chuẩn hoá và kiểm tên/SĐT/email/ghi chú. Phải có ít nhất một
// cách liên hệ (SĐT hoặc email) để studio giao ảnh.
func cleanCustomer(in CustomerInput) (CustomerInput, error) {
	name, err := cleanText("tên khách", in.Name, maxOrderNameRunes, false)
	if err != nil {
		return CustomerInput{}, err
	}
	if name == "" {
		return CustomerInput{}, fmt.Errorf("%w: hãy nhập tên", ErrInvalid)
	}
	phone := orderPhoneClean.Replace(strings.TrimSpace(in.Phone))
	if phone != "" && !orderPhoneRe.MatchString(phone) {
		return CustomerInput{}, fmt.Errorf("%w: số điện thoại không hợp lệ", ErrInvalid)
	}
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if email != "" && (len(email) > 254 || !orderEmailRe.MatchString(email)) {
		return CustomerInput{}, fmt.Errorf("%w: email không hợp lệ", ErrInvalid)
	}
	if phone == "" && email == "" {
		return CustomerInput{}, fmt.Errorf("%w: cần số điện thoại hoặc email để liên hệ", ErrInvalid)
	}
	note, err := cleanText("ghi chú", in.Note, maxOrderNoteRunes, true)
	if err != nil {
		return CustomerInput{}, err
	}
	return CustomerInput{Name: name, Phone: phone, Email: email, Note: note}, nil
}

// priceOrder tính từng dòng và tổng từ bảng giá studio. Ảnh phải lọt bộ lọc
// của link (qua lookup) — ảnh không được thấy không bao giờ vào đơn.
func priceOrder(settings OrderSettings, items []OrderItemRequest, lookup func(imageID string) (Photo, error)) (OrderQuote, error) {
	if !settings.Enabled {
		return OrderQuote{}, ErrOrdersClosed
	}
	if len(items) == 0 {
		return OrderQuote{}, fmt.Errorf("%w: đơn chưa có ảnh nào", ErrInvalid)
	}
	if len(items) > maxOrderItems {
		return OrderQuote{}, fmt.Errorf("%w: một đơn tối đa %d dòng", ErrInvalid, maxOrderItems)
	}
	sizes := map[string]PrintSize{}
	for _, s := range settings.Sizes {
		sizes[s.Key] = s
	}
	seen := map[string]bool{}
	totalQty, distinct := 0, map[string]bool{}
	out := make([]PhotoOrderItem, 0, len(items))
	var total int64
	for _, it := range items {
		p, err := lookup(it.ImageID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return OrderQuote{}, fmt.Errorf("%w: ảnh không còn trong album", ErrInvalid)
			}
			return OrderQuote{}, err
		}
		key := it.Kind + "|" + p.ID + "|" + it.SizeKey
		if seen[key] {
			return OrderQuote{}, fmt.Errorf("%w: ảnh bị lặp trong đơn, hãy gộp số lượng", ErrInvalid)
		}
		seen[key] = true
		distinct[p.ID] = true
		if len(distinct) > maxOrderItems {
			return OrderQuote{}, fmt.Errorf("%w: quá nhiều ảnh trong một đơn", ErrInvalid)
		}
		row := PhotoOrderItem{ImageID: p.ID, Filename: p.Filename, Kind: it.Kind, Quantity: it.Quantity}
		switch it.Kind {
		case OrderKindPrint:
			if it.Quantity < 1 || it.Quantity > maxOrderQuantity {
				return OrderQuote{}, fmt.Errorf("%w: số lượng mỗi dòng phải từ 1 đến %d", ErrInvalid, maxOrderQuantity)
			}
			sz, ok := sizes[it.SizeKey]
			if !ok {
				return OrderQuote{}, fmt.Errorf("%w: cỡ in không có trong bảng giá", ErrInvalid)
			}
			row.SizeKey, row.SizeLabel = sz.Key, sz.Label
			row.WidthMM, row.HeightMM = sz.WidthMM, sz.HeightMM
			row.UnitPrice = sz.Price
		case OrderKindDigital:
			if it.SizeKey != "" {
				return OrderQuote{}, fmt.Errorf("%w: bản số không có cỡ in", ErrInvalid)
			}
			if it.Quantity != 1 {
				return OrderQuote{}, fmt.Errorf("%w: bản số mỗi ảnh chỉ mua một bản", ErrInvalid)
			}
			if settings.DigitalPrice <= 0 {
				return OrderQuote{}, fmt.Errorf("%w: studio không bán bản số", ErrInvalid)
			}
			row.UnitPrice = settings.DigitalPrice
		default:
			return OrderQuote{}, fmt.Errorf("%w: loại hàng không hợp lệ", ErrInvalid)
		}
		row.LineTotal = row.UnitPrice * int64(row.Quantity)
		total += row.LineTotal
		totalQty += row.Quantity
		if totalQty > maxOrderTotalQty {
			return OrderQuote{}, fmt.Errorf("%w: tổng số lượng một đơn tối đa %d", ErrInvalid, maxOrderTotalQty)
		}
		if total > maxOrderTotalVND {
			return OrderQuote{}, fmt.Errorf("%w: tổng tiền một đơn vượt mức cho phép", ErrInvalid)
		}
		out = append(out, row)
	}
	return OrderQuote{Items: out, Total: total, Currency: CurrencyVND}, nil
}

// ---- VietQR (EMVCo / Napas 247) ----

// CRC16CCITT là CRC-16/CCITT-FALSE: đa thức 0x1021, khởi tạo 0xFFFF, không đảo.
func CRC16CCITT(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = crc<<1 ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func tlv(id, value string) (string, error) {
	if len(value) > 99 {
		return "", fmt.Errorf("trường VietQR %s dài quá 99 byte", id)
	}
	return id + fmt.Sprintf("%02d", len(value)) + value, nil
}

func mustTLV(id, value string) string {
	s, err := tlv(id, value)
	if err != nil {
		panic(err)
	}
	return s
}

// merchantNameASCII đổi tên chủ tài khoản sang ASCII hoa tối đa 25 ký tự cho
// trường 59 của VietQR; không có tên dùng nhãn chung.
func merchantNameASCII(name string) string {
	s := strings.NewReplacer("đ", "d", "Đ", "D").Replace(name)
	s = norm.NFD.String(s)
	var b strings.Builder
	lastSpace := false
	for _, r := range strings.ToUpper(s) {
		switch {
		case (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastSpace = false
		case r == ' ':
			if !lastSpace && b.Len() > 0 {
				b.WriteByte(' ')
				lastSpace = true
			}
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) > 25 {
		out = strings.TrimSpace(out[:25])
	}
	if out == "" {
		return "THANH TOAN DON HANG"
	}
	return out
}

// VietQRPayload dựng chuỗi EMVCo cho VietQR Napas 247: chuyển khoản vào tài
// khoản của studio, số tiền cố định và nội dung là mã đơn. Trả lỗi khi thiếu
// thông tin ngân hàng hoặc số tiền <= 0.
func VietQRPayload(s OrderSettings, amount int64, content string) (string, error) {
	if !orderBankBINRe.MatchString(s.BankBIN) || !orderAccountRe.MatchString(s.BankAccount) {
		return "", fmt.Errorf("%w: thiếu thông tin ngân hàng", ErrInvalid)
	}
	if amount <= 0 {
		return "", fmt.Errorf("%w: số tiền phải lớn hơn 0", ErrInvalid)
	}
	if content == "" || len(content) > 50 {
		return "", fmt.Errorf("%w: nội dung chuyển khoản không hợp lệ", ErrInvalid)
	}
	beneficiary, err := tlv("00", s.BankBIN)
	if err != nil {
		return "", err
	}
	acct, err := tlv("01", s.BankAccount)
	if err != nil {
		return "", err
	}
	merchantAccount, err := tlv("38", mustTLV("00", "A000000727")+mustTLV("01", beneficiary+acct)+mustTLV("02", "QRIBFTTA"))
	if err != nil {
		return "", err
	}
	additional, err := tlv("62", mustTLV("05", content))
	if err != nil {
		return "", err
	}
	body := mustTLV("00", "01") +
		mustTLV("01", "12") +
		merchantAccount +
		mustTLV("53", "704") +
		mustTLV("54", strconv.FormatInt(amount, 10)) +
		mustTLV("58", "VN") +
		mustTLV("59", merchantNameASCII(s.BankAccountName)) +
		additional +
		"6304"
	crc := CRC16CCITT([]byte(body))
	return body + fmt.Sprintf("%04X", crc), nil
}

// orderQRSnapshot là ma trận QR để trang khách vẽ phía client bằng canvas.
type orderQRSnapshot struct {
	Size int      `json:"size"`
	Rows []string `json:"rows"`
}

func encodeVietQRSnapshot(payload string) (orderQRSnapshot, error) {
	code, err := qrEncode(payload)
	if err != nil {
		return orderQRSnapshot{}, err
	}
	rows := make([]string, code.Size)
	for r := range code.Modules {
		var b strings.Builder
		b.Grow(code.Size)
		for _, dark := range code.Modules[r] {
			if dark {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows[r] = b.String()
	}
	return orderQRSnapshot{Size: code.Size, Rows: rows}, nil
}

// orderStatusText là nhãn hiển thị vi/en cho phiếu đơn CSV/PDF.
func orderStatusText(s OrderStatus, lang string) string {
	en := lang == "en"
	switch s {
	case OrderPending:
		if en {
			return "Pending confirmation"
		}
		return "Chờ xác nhận"
	case OrderConfirmed:
		if en {
			return "Confirmed"
		}
		return "Đã xác nhận"
	case OrderPreparing:
		if en {
			return "Preparing"
		}
		return "Đang chuẩn bị"
	case OrderDelivered:
		if en {
			return "Delivered"
		}
		return "Đã giao"
	case OrderCancelled:
		if en {
			return "Cancelled"
		}
		return "Đã huỷ"
	}
	return string(s)
}

func orderKindText(k string, lang string) string {
	if k == OrderKindDigital {
		if lang == "en" {
			return "Digital"
		}
		return "Bản số"
	}
	if lang == "en" {
		return "Print"
	}
	return "Bản in"
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}
