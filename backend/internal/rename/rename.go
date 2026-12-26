// Package rename chứa quy tắc đổi tên hàng loạt ảnh theo mẫu.
//
// Đây là NGUỒN DUY NHẤT của quy tắc: bản Go quyết định tên thật trên máy chủ,
// còn mobile/src/state/renamePattern.ts chỉ nhân bản đúng các quy tắc này để
// xem trước. Không có codegen giữa hai bên, nên sửa một bên thì phải sửa cả bên
// kia và chạy lại preview/rename-test.ts.
package rename

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// DefaultStart là số thứ tự bắt đầu khi client không gửi `start`.
	DefaultStart = 1
	// MaxStart chặn số thứ tự khổng lồ: vượt quá giới hạn an toàn của số nguyên
	// JavaScript (2^53-1) thì preview phía app bắt đầu làm tròn và lệch với server.
	MaxStart = 1_000_000_000
	// MinSeqDigits là độ rộng tối thiểu của {so}. Số lớn hơn tự nới rộng, không cắt.
	MinSeqDigits = 4
	// MaxNameLength tính theo ký tự Unicode (rune), không phải byte.
	MaxNameLength = 200
)

// Tên placeholder. Chỉ bốn cái này được chấp nhận; mọi thứ khác trong `{...}` là lỗi.
const (
	TokenSession  = "ten"  // tên buổi chụp đã slug hoá
	TokenDate     = "ngay" // YYYYMMDD theo UTC của CapturedAt
	TokenSeq      = "so"   // số thứ tự, ít nhất 4 chữ số
	TokenOriginal = "goc"  // tên gốc của file hiện tại, bỏ phần mở rộng
)

// Image là dữ liệu tối thiểu để tính tên mới cho một ảnh.
type Image struct {
	ID         string
	Filename   string
	CapturedAt time.Time
}

// Change là một ảnh và tên mới đã tính xong.
type Change struct {
	ID          string
	OldFilename string
	NewFilename string
}

// NormalizeStart chuyển `start` tuỳ chọn thành số bắt đầu hợp lệ.
func NormalizeStart(start *int) (int, error) {
	if start == nil {
		return DefaultStart, nil
	}
	if *start < 1 || *start > MaxStart {
		return 0, fmt.Errorf("start phải trong khoảng 1..%d", MaxStart)
	}
	return *start, nil
}

// Fold bỏ dấu và hạ chữ thường. Cùng quy tắc với store.FoldText.
func Fold(s string) string {
	return strings.ToLower(strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		// đ là chữ cái riêng, NFD không tách thành d + dấu.
		case r == 'đ' || r == 'Đ':
			return 'd'
		}
		return r
	}, norm.NFD.String(s)))
}

// Slug biến tên buổi chụp thành một đoạn tên file an toàn.
//
// Quy tắc: bỏ dấu tiếng Việt (đ/Đ -> d), hạ chữ thường, chỉ giữ [a-z0-9], mọi
// ký tự khác (khoảng trắng, dấu câu, chữ không phải Latin) trở thành một gạch
// ngang; gạch đầu/cuối bị cắt và các gạch liên tiếp gộp thành một. Tên không có
// ký tự ASCII nào cho ra chuỗi rỗng.
func Slug(sessionName string) string {
	var b strings.Builder
	pendingDash := false
	for _, r := range Fold(sessionName) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingDash && b.Len() > 0 {
				b.WriteByte('-')
			}
			pendingDash = false
			b.WriteRune(r)
		} else {
			pendingDash = true
		}
	}
	return b.String()
}

// SplitFilename tách phần mở rộng: dấu chấm CUỐI CÙNG, chỉ khi nó không nằm ở
// đầu tên và không nằm ở cuối tên. File không có mở rộng trả ext rỗng.
func SplitFilename(name string) (base, ext string) {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 || i == len(name)-1 {
		return name, ""
	}
	return name[:i], name[i:]
}

// Sort sắp ảnh theo thứ tự xác định dùng chung cho mọi bản triển khai store và
// cho preview phía app: CapturedAt tăng dần, rồi Filename, rồi ID.
func Sort(images []Image) {
	sort.Slice(images, func(i, j int) bool {
		a, b := images[i], images[j]
		if !a.CapturedAt.Equal(b.CapturedAt) {
			return a.CapturedAt.Before(b.CapturedAt)
		}
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}
		return a.ID < b.ID
	})
}

type tokenKind int

const (
	tokLiteral tokenKind = iota
	tokSession
	tokDate
	tokSeq
	tokOriginal
)

type token struct {
	kind tokenKind
	text string
}

func parsePattern(pattern string) ([]token, error) {
	if !utf8.ValidString(pattern) {
		return nil, errors.New("mẫu chứa UTF-8 không hợp lệ")
	}
	var toks []token
	var lit strings.Builder
	flush := func() {
		if lit.Len() == 0 {
			return
		}
		toks = append(toks, token{kind: tokLiteral, text: lit.String()})
		lit.Reset()
	}
	for i := 0; i < len(pattern); {
		switch pattern[i] {
		case '{':
			if i+1 < len(pattern) && pattern[i+1] == '{' {
				lit.WriteByte('{')
				i += 2
				continue
			}
			flush()
			end := strings.IndexByte(pattern[i+1:], '}')
			if end < 0 {
				return nil, errors.New("thiếu '}' đóng placeholder")
			}
			name := pattern[i+1 : i+1+end]
			var kind tokenKind
			switch name {
			case TokenSession:
				kind = tokSession
			case TokenDate:
				kind = tokDate
			case TokenSeq:
				kind = tokSeq
			case TokenOriginal:
				kind = tokOriginal
			case "":
				return nil, errors.New("placeholder rỗng '{}'")
			default:
				return nil, fmt.Errorf("placeholder không hợp lệ: {%s}", name)
			}
			toks = append(toks, token{kind: kind})
			i += 1 + end + 1
		case '}':
			if i+1 < len(pattern) && pattern[i+1] == '}' {
				lit.WriteByte('}')
				i += 2
				continue
			}
			return nil, errors.New("dấu '}' lẻ — dùng '}}' nếu muốn chữ '}'")
		default:
			lit.WriteByte(pattern[i])
			i++
		}
	}
	if lit.Len() > 0 {
		text := lit.String()
		if err := validateLiteral(text); err != nil {
			return nil, err
		}
		toks = append(toks, token{kind: tokLiteral, text: text})
	}
	return toks, nil
}

// validateLiteral từ chối ký tự cấm ngay trong phần chữ của mẫu, kể cả khi buổi
// chụp chưa có ảnh nào — để mẫu hỏng luôn là lỗi, không phải tuỳ dữ liệu.
func validateLiteral(s string) error {
	for _, r := range s {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return fmt.Errorf("mẫu chứa ký tự không được phép: %q", r)
		}
	}
	return nil
}

func validateName(name string) error {
	if !utf8.ValidString(name) {
		return errors.New("tên chứa UTF-8 không hợp lệ")
	}
	if n := utf8.RuneCountInString(name); n > MaxNameLength {
		return fmt.Errorf("tên dài %d ký tự, vượt quá %d", n, MaxNameLength)
	}
	for _, r := range name {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return fmt.Errorf("tên chứa ký tự không được phép: %q", r)
		}
	}
	if name == "." || name == ".." {
		return errors.New("tên không hợp lệ")
	}
	return nil
}

// Eval tính tên mới cho từng ảnh theo thứ tự đã cho (người gọi sắp bằng Sort
// trước). Phần mở rộng của file GỐC luôn được giữ nguyên; mẫu chỉ quyết định
// phần tên. Trả lỗi nếu mẫu sai cú pháp, tên rỗng, có ký tự cấm, quá dài, hoặc
// hai ảnh trong cùng lô ra cùng một tên.
func Eval(pattern, sessionName string, start int, images []Image) ([]Change, error) {
	if strings.TrimSpace(pattern) == "" {
		return nil, errors.New("mẫu không được rỗng")
	}
	if start < 1 || start > MaxStart {
		return nil, fmt.Errorf("start phải trong khoảng 1..%d", MaxStart)
	}
	toks, err := parsePattern(pattern)
	if err != nil {
		return nil, err
	}
	slug := Slug(sessionName)
	out := make([]Change, 0, len(images))
	seen := make(map[string]int, len(images))
	for i, img := range images {
		baseName, ext := SplitFilename(img.Filename)
		var b strings.Builder
		for _, t := range toks {
			switch t.kind {
			case tokLiteral:
				b.WriteString(t.text)
			case tokSession:
				b.WriteString(slug)
			case tokDate:
				b.WriteString(img.CapturedAt.UTC().Format("20060102"))
			case tokSeq:
				// int64 để start gần MaxStart cộng số ảnh không tràn int trên nền 32-bit.
				b.WriteString(fmt.Sprintf("%0*d", MinSeqDigits, int64(start)+int64(i)))
			case tokOriginal:
				b.WriteString(baseName)
			}
		}
		expanded := b.String()
		if strings.TrimSpace(expanded) == "" {
			return nil, errors.New("mẫu cho ra tên rỗng")
		}
		name := expanded + ext
		if err := validateName(name); err != nil {
			return nil, err
		}
		if j, dup := seen[name]; dup {
			return nil, fmt.Errorf("tên %q bị trùng (ảnh thứ %d và thứ %d)", name, j+1, i+1)
		}
		seen[name] = i
		out = append(out, Change{ID: img.ID, OldFilename: img.Filename, NewFilename: name})
	}
	return out, nil
}
