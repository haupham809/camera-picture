// Package tags chuẩn hoá và kiểm tra thẻ ảnh (photo tags).
//
// Một luật duy nhất dùng chung cho cả server (tầng HTTP) và app (TypeScript:
// mobile/src/tags/normalize.ts). Hai bên đối chiếu nhau bằng
// testdata/golden.json, cùng cách bộ số vàng của cắt/xoay làm — nếu lệch luật,
// app hiện một thẻ mà server từ chối, hoặc ngược lại.
package tags

import (
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// MaxPerImage là số thẻ tối đa của một ảnh, sau khi đã gộp trùng.
	MaxPerImage = 16
	// MaxRunes là độ dài tối đa của một thẻ, tính bằng rune sau khi chuẩn hoá.
	MaxRunes = 32
)

// Normalize trả danh sách thẻ ở dạng chuẩn, đã gộp trùng và sắp xếp.
//
// Luật (khớp từng bước với bản TypeScript):
//
//  1. Chuẩn hoá Unicode về NFC để "cưới" gõ bằng bộ gõ dựng sẵn và bộ gõ tổ hợp
//     là cùng một thẻ.
//  2. Chữ thường hoá (không phân biệt hoa thường).
//  3. Ký tự điều khiển (kể cả xuống dòng, tab, NUL) và mọi ký tự không phải chữ,
//     chữ số, '-' hoặc '_' đều bị từ chối. Khoảng trắng Unicode ở giữa được gộp
//     thành một dấu cách ASCII duy nhất; khoảng trắng hai đầu bị bỏ.
//  4. Thẻ rỗng hoặc dài quá MaxRunes rune bị từ chối.
//  5. Thẻ trùng sau chuẩn hoá được gộp; quá MaxPerImage thẻ khác nhau bị từ chối.
//  6. Kết quả sắp xếp theo thứ tự điểm mã Unicode, nên cùng một tập thẻ luôn cho
//     cùng một mảng — kể cả khi client gửi theo thứ tự khác. Nhờ vậy so trạng thái
//     để tránh bản lịch sử trùng là phép so mảng đơn giản.
//
// Đầu vào rỗng hoặc nil nghĩa là xoá hết thẻ và trả về nil.
func Normalize(in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		tag, err := normalizeOne(raw)
		if err != nil {
			return nil, err
		}
		if seen[tag] {
			continue
		}
		seen[tag] = true
		out = append(out, tag)
	}
	if len(out) > MaxPerImage {
		return nil, fmt.Errorf("quá %d thẻ cho một ảnh", MaxPerImage)
	}
	sort.Strings(out)
	return out, nil
}

func normalizeOne(raw string) (string, error) {
	s := norm.NFC.String(raw)
	var b strings.Builder
	pendingSpace := false
	for _, r := range s {
		switch {
		case unicode.IsControl(r):
			return "", fmt.Errorf("thẻ chứa ký tự không hợp lệ")
		case unicode.IsSpace(r):
			pendingSpace = true
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			if pendingSpace && b.Len() > 0 {
				b.WriteByte(' ')
			}
			pendingSpace = false
			b.WriteRune(unicode.ToLower(r))
		default:
			return "", fmt.Errorf("thẻ chứa ký tự không hợp lệ")
		}
	}
	tag := b.String()
	if tag == "" {
		return "", fmt.Errorf("thẻ không được rỗng")
	}
	if utf8.RuneCountInString(tag) > MaxRunes {
		return "", fmt.Errorf("thẻ dài quá %d ký tự", MaxRunes)
	}
	return tag, nil
}

// Equal so hai tập thẻ đã chuẩn hoá, không phụ thuộc thứ tự hay nil/empty.
//
// Store dùng hàm này để quyết định một lần ghi có tạo phiên bản lịch sử mới hay
// không: gửi lại cùng tập thẻ theo thứ tự khác vẫn là cùng một trạng thái.
func Equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	if len(a) == 0 {
		return true
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}
