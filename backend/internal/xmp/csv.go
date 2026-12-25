package xmp

import (
	"io"
	"strconv"
	"strings"
	"time"
)

var csvHeader = []string{
	"ten_file", "sidecar", "may_anh", "chup_luc_utc", "sao", "co", "loai",
	"phoi_sang_ev", "tuong_phan", "vung_sang", "vung_toi", "bao_hoa", "nhiet_do", "sac",
	"co_preset", "crs_gan_dung", "ghi_chu",
}

// writeCSV liệt kê các ảnh đã chỉnh với giá trị GỐC của hfoto, kể cả thứ không ghi được
// vào XMP: số sao của ảnh bị loại, cân bằng trắng của RAW, việc ảnh có preset.
func writeCSV(w io.Writer, photos []Photo, names []string, opts Options) error {
	// BOM để Excel nhận ra UTF-8; thiếu nó tiếng Việt thành ký tự lạ.
	if _, err := io.WriteString(w, "\ufeff"+csvLine(csvHeader)); err != nil {
		return err
	}
	for i, p := range photos {
		if !p.Edited {
			continue
		}
		a := p.Adjustments
		var mapped []string
		if opts.Adjustments {
			for _, f := range cameraRaw(a, p.IsRaw) {
				mapped = append(mapped, strings.TrimPrefix(f.name, "crs:")+"="+f.value)
			}
		}
		line := csvLine([]string{
			safeCell(p.Filename), safeCell(names[i]), safeCell(p.Camera),
			p.CapturedAt.UTC().Format(time.RFC3339),
			strconv.Itoa(p.Rating), yes(p.Flagged), yes(p.Rejected),
			number(a.Exposure), number(a.Contrast), number(a.Highlights), number(a.Shadows),
			number(a.Saturation), number(a.Temperature), number(a.Tint),
			yes(p.HasPreset), strings.Join(mapped, " "), strings.Join(notes(p, names[i], opts), ". "),
		})
		if _, err := io.WriteString(w, line); err != nil {
			return err
		}
	}
	return nil
}

func notes(p Photo, name string, opts Options) []string {
	var out []string
	if strings.HasPrefix(name, duplicateDir+"/") {
		out = append(out, "Trùng tên với ảnh khác, hãy tự chép sidecar vào đúng thư mục")
	}
	if !p.IsRaw {
		out = append(out, "Không phải RAW, Lightroom thường bỏ qua sidecar của loại file này")
	}
	if !p.Adjustments.IsNeutral() {
		if !opts.Adjustments {
			out = append(out, "Chỉnh màu không ghi vào XMP")
		} else {
			if cameraRaw(p.Adjustments, p.IsRaw) != nil {
				out = append(out, "Chỉnh màu trong XMP chỉ gần đúng, công thức của Adobe khác hfoto")
			}
			if p.IsRaw && hasWhiteBalance(p.Adjustments) {
				out = append(out, "Cân bằng trắng của RAW không ghi được, hãy chỉnh lại bằng tay")
			}
		}
	}
	if p.HasPreset {
		out = append(out, "Preset không chuyển sang XMP")
	}
	return out
}

// csvLine đặt MỌI ô trong ngoặc kép. encoding/csv chỉ làm vậy khi ô có dấu phẩy, nên
// trên máy dùng dấu chấm phẩy làm dấu ngăn, tên "a;=lenh()" sẽ tách ra thành công thức.
func csvLine(cells []string) string {
	var b strings.Builder
	for i, c := range cells {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + strings.ReplaceAll(c, `"`, `""`) + `"`)
	}
	b.WriteString("\r\n")
	return b.String()
}

// safeCell chặn chèn công thức: Excel chạy ô bắt đầu bằng một trong các ký tự này, và
// tên file là dữ liệu từ bên ngoài.
func safeCell(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if t := strings.TrimSpace(s); t != "" && strings.ContainsRune("=+-@＝＋－＠", []rune(t)[0]) {
		return "'" + s
	}
	return s
}

func yes(b bool) string {
	if b {
		return "x"
	}
	return ""
}

func number(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}
