package store

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// FoldText bỏ dấu và hạ chữ thường để tìm kiếm: gõ "cuoi" phải ra "Tiệc cưới".
//
// Bản Postgres có biểu thức SQL tương đương (foldSQL). Sửa một bên thì sửa cả bên kia;
// bộ test tuân thủ chạy cùng các ca tiếng Việt trên cả hai.
func FoldText(s string) string {
	return strings.ToLower(strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Mn, r):
			return -1
		// đ là một chữ cái riêng chứ không phải d cộng dấu, nên NFD không tách ra.
		case r == 'đ' || r == 'Đ':
			return 'd'
		}
		return r
	}, norm.NFD.String(s)))
}

// SearchWords tách từ khoá thành từng từ đã bỏ dấu. Một buổi chụp khớp khi chứa ĐỦ mọi
// từ, ở tên buổi hoặc tên khách, theo thứ tự bất kỳ: không ai nhớ mình đã đặt là "Đức &
// Hạnh" hay "Hạnh - Đức". Rỗng là không lọc.
func SearchWords(query string) []string {
	return strings.Fields(FoldText(query))
}
