package refmatch

import (
	"math"
	"strconv"
	"strings"

	"github.com/hauph/camera/backend/internal/imaging/lut"
)

// EncodeCube ghi LUT 3D ra định dạng .cube của Adobe/Resolve mà
// backend/internal/imaging/lut.ParseCube đọc lại được. Sáu chữ số thập phân là
// đủ cho lưới 33³ (một bước lưới bằng 0.03125) và giữ file dưới 1,3 MB; cùng LUT
// luôn ra cùng chuỗi nên SHA ổn định.
func EncodeCube(c *lut.Cube) string {
	if c == nil {
		return ""
	}
	var sb strings.Builder
	sb.Grow(160 + c.Size*c.Size*c.Size*26)
	title := c.Title
	if title == "" {
		title = "hfoto reference look"
	}
	sb.WriteString("TITLE \"")
	sb.WriteString(strings.ReplaceAll(strings.ReplaceAll(title, "\\", "\\\\"), "\"", "\\\""))
	sb.WriteString("\"\n")
	sb.WriteString("LUT_3D_SIZE ")
	sb.WriteString(strconv.Itoa(c.Size))
	sb.WriteString("\nDOMAIN_MIN 0.000000 0.000000 0.000000\nDOMAIN_MAX 1.000000 1.000000 1.000000\n")
	for b := 0; b < c.Size; b++ {
		for g := 0; g < c.Size; g++ {
			for r := 0; r < c.Size; r++ {
				v := c.At(r, g, b)
				writeValue(&sb, v.R)
				sb.WriteByte(' ')
				writeValue(&sb, v.G)
				sb.WriteByte(' ')
				writeValue(&sb, v.B)
				sb.WriteByte('\n')
			}
		}
	}
	return sb.String()
}

func writeValue(sb *strings.Builder, v float32) {
	f := float64(v)
	if math.IsNaN(f) || f <= 0 {
		f = 0
	} else if f >= 1 {
		f = 1
	}
	f = math.Round(f*1e6) / 1e6
	if f == 0 {
		f = 0 // tránh "-0.000000"
	}
	sb.WriteString(strconv.FormatFloat(f, 'f', 6, 64))
}
