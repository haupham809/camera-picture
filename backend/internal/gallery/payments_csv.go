package gallery

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Đọc sao kê ngân hàng dạng CSV (hoặc dán từng dòng) để đối soát đơn ảnh.
//
// Tiêu đề cột nhận diện linh hoạt vi/en, có dấu hay không dấu, kèm đơn vị; dấu phân
// cách ô tự đoán giữa , ; tab |; tệp UTF-8 có thể có BOM. Dòng hỏng không làm hỏng
// cả tệp: mỗi dòng lỗi được trả kèm số dòng và lý do ổn định để giao diện dịch.

const (
	maxPaymentCSVRows        = 2000
	maxPaymentCSVBytes       = 400 << 10
	maxPaymentContentRunes   = 500
	maxPaymentExternalIDRune = 128
	maxPaymentAmountVND      = 1_000_000_000_000
)

// PaymentCSVError là một dòng không đọc được. Reason là mã ổn định cho client dịch;
// Message là câu tiếng Việt cho log/thông báo phía máy chủ.
type PaymentCSVError struct {
	Line    int
	Reason  string
	Message string
}

// PaymentCSVResult là kết quả đọc tệp: các dòng hợp lệ và danh sách dòng lỗi.
type PaymentCSVResult struct {
	Rows   []PaymentRowInput
	Errors []PaymentCSVError
}

type paymentColumn int

const (
	paymentColNone paymentColumn = iota
	paymentColDate
	paymentColAmount
	paymentColContent
	paymentColExternal
)

// paymentHeaderColumn nhận diện một tên cột. Ứng viên được đưa về chữ thường không
// dấu trước khi so, nên "Ngày giao dịch", "NGAY GIAO DICH" và "Transaction Date"
// cùng khớp.
func paymentHeaderColumn(raw string) paymentColumn {
	h := foldHeader(raw)
	if h == "" {
		return paymentColNone
	}
	// Ngày đứng đầu: "ngày giao dịch/ghi có" cũng chứa chữ "ghi có" của số tiền.
	for _, k := range []string{"ngay", "date", "thoi gian", "time"} {
		if strings.Contains(h, k) {
			return paymentColDate
		}
	}
	for _, k := range []string{"ma giao dich", "ma gd", "tham chieu", "reference", "transaction id", "transactionid",
		"so chung tu", "so giao dich", "ma chung tu", "txid", "ma gd ngan hang"} {
		if strings.Contains(h, k) {
			return paymentColExternal
		}
	}
	if h == "id" || h == "ref" || h == "ref no" {
		return paymentColExternal
	}
	for _, k := range []string{"noi dung", "mo ta", "dien giai", "description", "content", "memo", "chi tiet", "remark", "details"} {
		if strings.Contains(h, k) {
			return paymentColContent
		}
	}
	for _, k := range []string{"so tien", "amount", "credit", "ghi co", "gia tri", "tien vao"} {
		if strings.Contains(h, k) {
			return paymentColAmount
		}
	}
	return paymentColNone
}

// foldHeader bỏ dấu tiếng Việt (kể cả đ/Đ), đổi về chữ thường và gộp khoảng trắng.
func foldHeader(s string) string {
	s = strings.ReplaceAll(s, "đ", "d")
	s = strings.ReplaceAll(s, "Đ", "D")
	s = norm.NFD.String(s)
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
		case unicode.IsSpace(r) || r == '_' || r == '-' || r == '/' || r == '.' || r == '(' || r == ')':
			if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
				b.WriteByte(' ')
			}
		default:
			if b.Len() > 0 && !strings.HasSuffix(b.String(), " ") {
				b.WriteByte(' ')
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// ParsePaymentCSV đọc toàn bộ tệp. Lỗi trả về chỉ dành cho tệp không dùng được
// (không phải UTF-8, trống, thiếu cột bắt buộc, quá nhiều dòng); lỗi từng dòng nằm
// trong PaymentCSVResult.Errors.
func ParsePaymentCSV(raw []byte) (PaymentCSVResult, error) {
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if len(raw) == 0 || len(bytes.TrimSpace(raw)) == 0 {
		return PaymentCSVResult{}, fmt.Errorf("%w: tệp CSV trống", ErrInvalid)
	}
	if len(raw) > maxPaymentCSVBytes {
		return PaymentCSVResult{}, fmt.Errorf("%w: tệp CSV quá lớn (tối đa %d KB)", ErrInvalid, maxPaymentCSVBytes>>10)
	}
	if !utf8.Valid(raw) {
		return PaymentCSVResult{}, fmt.Errorf("%w: tệp CSV phải mã hoá UTF-8", ErrInvalid)
	}
	// Chuẩn hoá xuống dòng để số dòng vật lý khớp với báo lỗi.
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	raw = bytes.ReplaceAll(raw, []byte("\r"), []byte("\n"))

	r := csv.NewReader(bytes.NewReader(raw))
	r.Comma = detectDelimiter(raw)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	r.TrimLeadingSpace = true

	header, err := r.Read()
	if err != nil {
		return PaymentCSVResult{}, fmt.Errorf("%w: không đọc được dòng tiêu đề CSV", ErrInvalid)
	}
	col := map[paymentColumn]int{}
	for i, h := range header {
		c := paymentHeaderColumn(h)
		if c != paymentColNone {
			if _, seen := col[c]; !seen {
				col[c] = i
			}
		}
	}
	var missing []string
	for _, need := range []struct {
		c    paymentColumn
		name string
	}{
		{paymentColDate, "ngày"},
		{paymentColAmount, "số tiền"},
		{paymentColContent, "nội dung"},
		{paymentColExternal, "mã giao dịch"},
	} {
		if _, ok := col[need.c]; !ok {
			missing = append(missing, need.name)
		}
	}
	if len(missing) > 0 {
		return PaymentCSVResult{}, fmt.Errorf("%w: thiếu cột %s trong tiêu đề CSV", ErrInvalid, strings.Join(missing, ", "))
	}

	var out PaymentCSVResult
	get := func(rec []string, c paymentColumn) string {
		i, ok := col[c]
		if !ok || i >= len(rec) {
			return ""
		}
		return rec[i]
	}
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		var pe *csv.ParseError
		if err != nil {
			if errors.As(err, &pe) {
				out.Errors = append(out.Errors, PaymentCSVError{
					Line: pe.Line, Reason: "bad_row", Message: "dòng CSV không đọc được",
				})
				continue
			}
			return PaymentCSVResult{}, fmt.Errorf("%w: không đọc được CSV", ErrInvalid)
		}
		if len(out.Rows)+len(out.Errors) >= maxPaymentCSVRows {
			return PaymentCSVResult{}, fmt.Errorf("%w: tệp CSV quá nhiều dòng (tối đa %d)", ErrInvalid, maxPaymentCSVRows)
		}
		blank := true
		for _, f := range rec {
			if strings.TrimSpace(f) != "" {
				blank = false
				break
			}
		}
		if blank {
			continue
		}
		line, _ := r.FieldPos(0)
		if line <= 0 {
			line = len(out.Rows) + len(out.Errors) + 2
		}
		row, rowErr := parsePaymentCSVRecord(rec, line, get)
		if rowErr != nil {
			out.Errors = append(out.Errors, *rowErr)
			continue
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

func parsePaymentCSVRecord(rec []string, line int, get func([]string, paymentColumn) string) (PaymentRowInput, *PaymentCSVError) {
	fail := func(reason, msg string) *PaymentCSVError {
		return &PaymentCSVError{Line: line, Reason: reason, Message: msg}
	}
	extRaw := strings.TrimSpace(get(rec, paymentColExternal))
	if extRaw == "" {
		return PaymentRowInput{}, fail("missing_external_id", "thiếu mã giao dịch")
	}
	ext, err := cleanText("mã giao dịch", extRaw, maxPaymentExternalIDRune, false)
	if err != nil {
		reason := "bad_external_id"
		if utf8.RuneCountInString(extRaw) > maxPaymentExternalIDRune {
			reason = "long_external_id"
		}
		return PaymentRowInput{}, fail(reason, "mã giao dịch không hợp lệ hoặc quá dài")
	}
	dateRaw := strings.TrimSpace(get(rec, paymentColDate))
	if dateRaw == "" {
		return PaymentRowInput{}, fail("missing_date", "thiếu ngày giao dịch")
	}
	at, ok := parsePaymentDate(dateRaw)
	if !ok {
		return PaymentRowInput{}, fail("bad_date", "ngày giao dịch không đúng định dạng")
	}
	amountRaw := strings.TrimSpace(get(rec, paymentColAmount))
	if amountRaw == "" {
		return PaymentRowInput{}, fail("missing_amount", "thiếu số tiền")
	}
	amount, ok := parsePaymentAmount(amountRaw)
	if !ok {
		return PaymentRowInput{}, fail("bad_amount", "số tiền không hợp lệ (phải là số nguyên VND dương)")
	}
	content, err := cleanText("nội dung chuyển khoản", get(rec, paymentColContent), maxPaymentContentRunes, true)
	if err != nil {
		return PaymentRowInput{}, fail("bad_content", "nội dung chuyển khoản không hợp lệ hoặc quá dài")
	}
	return PaymentRowInput{Line: line, ExternalID: ext, Amount: amount, Content: content, OccurredAt: at}, nil
}

// detectDelimiter chọn dấu phân cách xuất hiện nhiều nhất ở dòng tiêu đề. Ngân hàng
// ở Việt Nam dùng cả dấu phẩy lẫn chấm phẩy nên không thể cố định một loại.
func detectDelimiter(raw []byte) rune {
	line := raw
	if i := bytes.IndexByte(raw, '\n'); i >= 0 {
		line = raw[:i]
	}
	best, bestN := ',', bytes.Count(line, []byte{','})
	for _, c := range []byte{';', '\t', '|'} {
		if n := bytes.Count(line, []byte{c}); n > bestN {
			best, bestN = rune(c), n
		}
	}
	return best
}

// parsePaymentAmount nhận số nguyên VND có dấu phân cách nghìn (., khoảng trắng)
// hoặc đuôi đơn vị (VND, đ, ₫, đồng). Chỉ chấp nhận số dương; phần thập phân nếu
// có phải bằng 0.
func parsePaymentAmount(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = strings.ReplaceAll(s, "\u202f", " ")
	if s == "" {
		return 0, false
	}
	// Bỏ đơn vị tiền tệ trước để "105.000 đ" và "105,000 VND" cùng về chữ số.
	lower := strings.ToLower(s)
	for _, unit := range []string{"vnđ", "vnd", "đồng", "dong", "₫", "đ"} {
		lower = strings.ReplaceAll(lower, unit, " ")
	}
	s = strings.TrimSpace(lower)
	s = strings.ReplaceAll(s, " ", "")
	if s == "" {
		return 0, false
	}
	if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	if strings.ContainsAny(s, "-−–()") || s == "" {
		return 0, false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9') && r != '.' && r != ',' {
			return 0, false
		}
	}
	dotN, commaN := strings.Count(s, "."), strings.Count(s, ",")
	if dotN == 0 && commaN == 0 {
		return parsePaymentDigits(s)
	}
	// Dấu thập phân (nếu có) là dấu xuất hiện sau cùng khi cả hai loại cùng có mặt,
	// hoặc dấu duy nhất không đứng trước đúng ba chữ số.
	var decSep rune
	if dotN > 0 && commaN > 0 {
		if strings.LastIndex(s, ".") > strings.LastIndex(s, ",") {
			decSep = '.'
		} else {
			decSep = ','
		}
	} else {
		sep := '.'
		n := dotN
		if commaN > 0 {
			sep, n = ',', commaN
		}
		if n > 1 {
			// "1.234.567": mọi dấu là phân cách nghìn.
			return parsePaymentDigits(strings.NewReplacer(string(sep), "").Replace(s))
		}
		idx := strings.IndexByte(s, byte(sep))
		if idx <= 0 || len(s)-idx-1 == 0 {
			return 0, false
		}
		if len(s)-idx-1 == 3 && idx <= 3 {
			// "105.000" / "1,500": ba chữ số sau dấu là phân cách nghìn.
			return parsePaymentDigits(s[:idx] + s[idx+1:])
		}
		decSep = sep
	}
	thousands := ','
	if decSep == ',' {
		thousands = '.'
	}
	idx := strings.LastIndexByte(s, byte(decSep))
	intPart := strings.ReplaceAll(s[:idx], string(thousands), "")
	frac := s[idx+1:]
	if intPart == "" || len(frac) > 2 || strings.ContainsAny(intPart, ".,") {
		return 0, false
	}
	// VND không có phần lẻ khác 0; "105.000,00" vẫn là 105.000 đồng.
	if strings.Trim(frac, "0") != "" {
		return 0, false
	}
	return parsePaymentDigits(intPart)
}

func parsePaymentDigits(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 || n > maxPaymentAmountVND {
		return 0, false
	}
	return n, true
}

// Các định dạng ngày gặp trong sao kê Việt Nam và xuất khẩu ISO. Ngày không kèm
// múi giờ được hiểu là UTC để hai bản lưu trữ và bản ghi nhớ so khớp nhau.
var paymentDateLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006/01/02 15:04:05",
	"2006/01/02 15:04",
	"2006/01/02",
	"02/01/2006 15:04:05",
	"02/01/2006 15:04",
	"02/01/2006",
	"2/1/2006 15:04:05",
	"2/1/2006 15:04",
	"2/1/2006",
	"02-01-2006 15:04:05",
	"02-01-2006 15:04",
	"02-01-2006",
	"2-1-2006 15:04:05",
	"2-1-2006 15:04",
	"2-1-2006",
}

func parsePaymentDate(raw string) (time.Time, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range paymentDateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
