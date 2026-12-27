package pg

import "strings"

// ExportSQL gộp mọi truy vấn của file dữ liệu cá nhân, khoảng trắng đã chuẩn hoá.
func ExportSQL() string {
	var b strings.Builder
	for _, sec := range exportSections {
		b.WriteString(sec.sql + " ")
	}
	return strings.Join(strings.Fields(strings.NewReplacer("(", " ", ")", " ").Replace(b.String())), " ")
}
