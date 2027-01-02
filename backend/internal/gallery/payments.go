package gallery

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Đối soát chuyển khoản cho đơn ảnh (TN-20). Sao kê CSV/dòng hoặc webhook cổng
// thanh toán có chữ ký đi vào cùng một đường: trích mã đơn `DH-XXXXXXXX` từ nội
// dung, chỉ xét đơn CHỜ THANH TOÁN của CHÍNH studio, số tiền nhận >= tổng đơn mới
// tự đánh dấu đã nhận tiền; lệch thiếu xếp vào xem xét, không tự xác nhận.
//
// Đây KHÔNG phải kết nối ngân hàng: không xác minh số dư, không gọi dịch vụ ngoài.
// Người giữ khoá webhook có thể giả một giao dịch hợp lệ.

type PaymentSource string

const (
	PaymentSourceCSV     PaymentSource = "csv"
	PaymentSourceWebhook PaymentSource = "webhook"
)

type PaymentMatchStatus string

const (
	PaymentUnmatched PaymentMatchStatus = "unmatched"
	PaymentAmbiguous PaymentMatchStatus = "ambiguous"
	PaymentUnderpaid PaymentMatchStatus = "underpaid"
	PaymentMatched   PaymentMatchStatus = "matched"
	PaymentDuplicate PaymentMatchStatus = "duplicate"
)

// PaymentOutcome là kết quả hiển thị của một dòng trong xem trước/áp dụng/import.
type PaymentOutcome string

const (
	PaymentOutcomeMatched   PaymentOutcome = "matched"
	PaymentOutcomeUnderpaid PaymentOutcome = "underpaid"
	PaymentOutcomeAmbiguous PaymentOutcome = "ambiguous"
	PaymentOutcomeNotFound  PaymentOutcome = "not_found"
	PaymentOutcomeDuplicate PaymentOutcome = "duplicate"
	PaymentOutcomeInvalid   PaymentOutcome = "invalid"
)

// Mã lý do ổn định để giao diện dịch; đừng đổi chuỗi đã phát hành.
const (
	reasonAlreadyImported  = "already_imported"
	reasonOtherSource      = "other_source"
	reasonSuspectedDup     = "suspected_duplicate"
	reasonNoCode           = "no_code"
	reasonMultipleCodes    = "multiple_codes"
	reasonOrderNotFound    = "order_not_found"
	reasonOrderNotPending  = "order_not_pending"
	reasonOrderAlreadyPaid = "order_already_paid"
	reasonOrderClaimed     = "order_claimed"
	reasonAmountShort      = "amount_short"
)

const (
	codePhotoPaymentState  = "payment_state"
	codeInvalidSignature   = "invalid_signature"
	codePayloadTooLarge    = "payload_too_large"
	maxPaymentListLimit    = 300
	defaultPaymentList     = 100
	maxAwaitingPaymentList = 200
)

var (
	// ErrPaymentState: giao dịch hoặc đơn không còn ở trạng thái gắn được (đã khớp,
	// là giao dịch nghi trùng, đơn đã thanh toán/huỷ/đã giao, hoặc đơn đã có giao dịch).
	ErrPaymentState = errors.New("giao dịch hoặc đơn không còn ở trạng thái gán được")
	// errPaymentWebhookOff: máy chủ chưa cấu hình PAYMENT_WEBHOOK_KEY.
	errPaymentWebhookOff = errors.New("máy chủ chưa cấu hình khoá webhook thanh toán")
	errInvalidSignature  = errors.New("chữ ký webhook không hợp lệ")
	errPaymentTooLarge   = errors.New("dữ liệu webhook quá lớn")
)

// PaymentRowInput là một giao dịch đã đọc được từ CSV hoặc webhook.
type PaymentRowInput struct {
	Line       int
	Source     PaymentSource
	ExternalID string
	Amount     int64
	Content    string
	OccurredAt time.Time
}

// PaymentTransaction là một giao dịch đã lưu của studio.
type PaymentTransaction struct {
	ID          string
	OwnerID     string
	Source      PaymentSource
	ExternalID  string
	Amount      int64
	Content     string
	OccurredAt  time.Time
	MatchStatus PaymentMatchStatus
	OrderID     string
	OrderCode   string
	MatchMethod string
	MatchedAt   *time.Time
	CreatedAt   time.Time
}

// PaymentResultRow là kết quả của một dòng khi xem trước hoặc áp dụng.
type PaymentResultRow struct {
	Line       int
	Status     PaymentOutcome
	Reason     string
	ExternalID string
	Amount     int64
	OccurredAt *time.Time
	Content    string
	OrderID    string
	OrderCode  string
	ShareID    string
	OrderTotal int64
	PaymentID  string
	Message    string
	// Inserted: áp dụng thật đã ghi giao dịch mới. Xem trước luôn false.
	Inserted bool
	// WouldImport: sẽ ghi mới (xem trước) hoặc đã ghi mới (áp dụng).
	WouldImport bool
}

// PaymentReconcileResult là kết quả của một lượt xem trước/áp dụng các dòng.
type PaymentReconcileResult struct {
	Rows     []PaymentResultRow
	Imported int
}

// PaymentFilter là bộ lọc danh sách giao dịch.
type PaymentFilter string

const (
	PaymentFilterAll       PaymentFilter = ""
	PaymentFilterUnmatched PaymentFilter = "unmatched"
	PaymentFilterMatched   PaymentFilter = "matched"
	PaymentFilterDuplicate PaymentFilter = "duplicate"
)

// paymentOrderInfo là phần đơn cần để quyết định khớp.
type paymentOrderInfo struct {
	OrderID string
	Code    string
	ShareID string
	Total   int64
	Status  OrderStatus
	Paid    bool
}

func (o paymentOrderInfo) awaitingPayment() bool {
	return !o.Paid && o.Status != OrderCancelled && o.Status != OrderDelivered
}

// orderAwaitingPayment dùng chung định nghĩa "còn chờ thanh toán" cho gắn thủ công
// và danh sách đơn chờ.
func orderAwaitingPayment(o PhotoOrder) bool {
	return !o.Paid && o.Status != OrderCancelled && o.Status != OrderDelivered
}

// paymentLookup tra dữ liệu của một studio trong giao dịch hiện tại (hoặc ảnh chụp
// trong bộ nhớ). Hai bản Repo dùng chung planPaymentRow để luật không lệch nhau.
type paymentLookup interface {
	externalSources(ctx context.Context, externalID string) ([]PaymentSource, error)
	fingerprintExists(ctx context.Context, amount int64, at time.Time, content string) (bool, error)
	orderByCode(ctx context.Context, code string) (paymentOrderInfo, bool, error)
}

type paymentPlan struct {
	Status      PaymentOutcome
	Reason      string
	StoreStatus PaymentMatchStatus
	OrderID     string
	OrderCode   string
	ShareID     string
	OrderTotal  int64
	Message     string
	Insert      bool
}

var orderCodeInContentRe = regexp.MustCompile(`(?i)\bDH[\s._-]*([A-Z0-9]{8})\b`)

// ExtractOrderCodes trích các mã đơn duy nhất trong nội dung chuyển khoản, chịu
// hoa-thường và khoảng trắng/dấu phân cách giữa DH và 8 ký tự.
func ExtractOrderCodes(content string) []string {
	matches := orderCodeInContentRe.FindAllStringSubmatch(content, -1)
	var out []string
	seen := map[string]bool{}
	for _, m := range matches {
		code := "DH-" + strings.ToUpper(m[1])
		if !seen[code] {
			seen[code] = true
			out = append(out, code)
		}
	}
	return out
}

// paymentFingerprint nhận diện cùng một khoản tiền chuyển (khác mã giao dịch nguồn).
func paymentFingerprint(amount int64, at time.Time, content string) string {
	return strconv.FormatInt(amount, 10) + "|" + strconv.FormatInt(at.UTC().Truncate(time.Microsecond).UnixMicro(), 10) + "|" + content
}

// planPaymentRow quyết định một dòng đã qua kiểm tra định dạng. seenExternal/seenFP
// theo dõi các dòng trước trong cùng lượt để nhập lại trong cùng tệp cũng bị coi là
// trùng; claimed là các đơn đã được gán trong cùng lượt nên không gán lần hai.
func planPaymentRow(ctx context.Context, look paymentLookup, source PaymentSource, row PaymentRowInput,
	seenExternal map[string]bool, seenFP map[string]bool, claimed map[string]bool) (paymentPlan, error) {
	// Cùng mã giao dịch, cùng nguồn: đã nhập rồi thì bỏ qua (idempotent).
	if seenExternal[row.ExternalID] {
		return paymentPlan{Status: PaymentOutcomeDuplicate, Reason: reasonAlreadyImported, StoreStatus: PaymentDuplicate}, nil
	}
	sources, err := look.externalSources(ctx, row.ExternalID)
	if err != nil {
		return paymentPlan{}, err
	}
	for _, s := range sources {
		if s == source {
			return paymentPlan{Status: PaymentOutcomeDuplicate, Reason: reasonAlreadyImported, StoreStatus: PaymentDuplicate}, nil
		}
	}
	if len(sources) > 0 {
		return paymentPlan{Status: PaymentOutcomeDuplicate, Reason: reasonOtherSource, StoreStatus: PaymentDuplicate, Insert: true}, nil
	}
	fp := paymentFingerprint(row.Amount, row.OccurredAt, row.Content)
	if seenFP[fp] {
		return paymentPlan{Status: PaymentOutcomeDuplicate, Reason: reasonSuspectedDup, StoreStatus: PaymentDuplicate, Insert: true}, nil
	}
	exists, err := look.fingerprintExists(ctx, row.Amount, row.OccurredAt, row.Content)
	if err != nil {
		return paymentPlan{}, err
	}
	if exists {
		return paymentPlan{Status: PaymentOutcomeDuplicate, Reason: reasonSuspectedDup, StoreStatus: PaymentDuplicate, Insert: true}, nil
	}

	codes := ExtractOrderCodes(row.Content)
	switch len(codes) {
	case 0:
		return paymentPlan{Status: PaymentOutcomeNotFound, Reason: reasonNoCode, StoreStatus: PaymentUnmatched, Insert: true,
			Message: "nội dung không có mã đơn DH-XXXXXXXX"}, nil
	case 1:
	default:
		return paymentPlan{Status: PaymentOutcomeAmbiguous, Reason: reasonMultipleCodes, StoreStatus: PaymentAmbiguous, Insert: true,
			Message: "nội dung có nhiều mã đơn khác nhau"}, nil
	}
	order, ok, err := look.orderByCode(ctx, codes[0])
	if err != nil {
		return paymentPlan{}, err
	}
	if !ok {
		return paymentPlan{Status: PaymentOutcomeNotFound, Reason: reasonOrderNotFound, StoreStatus: PaymentUnmatched, Insert: true,
			Message: "không tìm thấy đơn " + codes[0] + " trong studio này"}, nil
	}
	base := paymentPlan{OrderID: order.OrderID, OrderCode: order.Code, ShareID: order.ShareID, OrderTotal: order.Total, Insert: true}
	if claimed[order.OrderID] {
		base.Status, base.Reason, base.StoreStatus = PaymentOutcomeNotFound, reasonOrderClaimed, PaymentUnmatched
		base.Message = "đơn " + order.Code + " đã được gán cho giao dịch khác trong cùng lượt"
		return base, nil
	}
	if order.Paid {
		base.Status, base.Reason, base.StoreStatus = PaymentOutcomeNotFound, reasonOrderAlreadyPaid, PaymentUnmatched
		base.Message = "đơn " + order.Code + " đã được ghi nhận thanh toán"
		return base, nil
	}
	if !order.awaitingPayment() {
		base.Status, base.Reason, base.StoreStatus = PaymentOutcomeNotFound, reasonOrderNotPending, PaymentUnmatched
		base.Message = "đơn " + order.Code + " không còn chờ thanh toán"
		return base, nil
	}
	if row.Amount < order.Total {
		base.Status, base.Reason, base.StoreStatus = PaymentOutcomeUnderpaid, reasonAmountShort, PaymentUnderpaid
		base.Message = fmt.Sprintf("số tiền nhận %d đ ít hơn tổng đơn %d đ", row.Amount, order.Total)
		return base, nil
	}
	claimed[order.OrderID] = true
	base.Status, base.StoreStatus = PaymentOutcomeMatched, PaymentMatched
	return base, nil
}

// cleanPaymentExternalID chuẩn hoá mã giao dịch từ webhook.
func cleanPaymentExternalID(raw string) (string, error) {
	return cleanText("mã giao dịch", strings.TrimSpace(raw), maxPaymentExternalIDRune, false)
}

// cleanPaymentContent chuẩn hoá nội dung chuyển khoản từ webhook.
func cleanPaymentContent(raw string) (string, error) {
	return cleanText("nội dung chuyển khoản", raw, maxPaymentContentRunes, true)
}

func validPaymentAmount(n int64) bool {
	return n > 0 && n <= maxPaymentAmountVND
}

func paymentResultFromPlan(row PaymentRowInput, plan paymentPlan) PaymentResultRow {
	at := row.OccurredAt.UTC().Truncate(time.Microsecond)
	return PaymentResultRow{
		Line: row.Line, Status: plan.Status, Reason: plan.Reason,
		ExternalID: row.ExternalID, Amount: row.Amount, OccurredAt: &at, Content: row.Content,
		OrderID: plan.OrderID, OrderCode: plan.OrderCode, ShareID: plan.ShareID, OrderTotal: plan.OrderTotal,
		Message: plan.Message, WouldImport: plan.Insert,
	}
}
