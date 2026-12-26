// Package watermark đóng dấu chữ và logo studio lên ảnh.
//
// Phông được nhúng vào binary thay vì lấy của hệ điều hành: container chạy server
// thường không có phông nào, và phông mặc định hay thiếu chữ có dấu tiếng Việt.
// Be Vietnam Pro dùng giấy phép SIL OFL — xem OFL.txt, phải đi kèm file phông.
package watermark

import (
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"
	"unicode/utf8"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"
)

// MaxRunes đủ cho "© Tên Studio 2026 · studio.vn"; dài hơn thì chữ nhỏ tới mức vô ích.
const MaxRunes = 60

//go:embed BeVietnamPro-Medium.ttf
var fontData []byte

var face = func() *opentype.Font {
	f, err := opentype.Parse(fontData)
	if err != nil {
		panic("watermark: phông nhúng hỏng: " + err.Error())
	}
	return f
}()

// Clean chuẩn hoá và kiểm tra chữ do người dùng nhập. Rỗng nghĩa là không đóng dấu.
//
// Ký tự phông không có bị từ chối ngay ở đây: nếu không, khách sẽ nhận cả trăm ảnh
// đóng dấu bằng ô vuông trống.
func Clean(text string) (string, error) {
	if !utf8.ValidString(text) {
		return "", fmt.Errorf("chữ đóng dấu chứa ký tự không hợp lệ")
	}
	// iOS gửi chữ tách dấu (NFD); phông chỉ vẽ đúng chữ có dấu dựng sẵn.
	text = norm.NFC.String(strings.TrimSpace(text))
	if n := utf8.RuneCountInString(text); n > MaxRunes {
		return "", fmt.Errorf("chữ đóng dấu dài %d ký tự, tối đa %d", n, MaxRunes)
	}
	var buf sfnt.Buffer
	for _, r := range text {
		if i, err := face.GlyphIndex(&buf, r); err != nil || i == 0 {
			return "", fmt.Errorf("không đóng dấu được ký tự %q", r)
		}
	}
	return text, nil
}

const (
	heightRatio = 0.032 // cỡ chữ theo cạnh NGẮN, để ảnh dọc và ngang trông như nhau
	marginRatio = 0.03
	minSize     = 9
)

// Draw vẽ chữ ở góc phải dưới. text phải đã qua Clean.
func Draw(dst draw.Image, text string) error {
	if text == "" {
		return nil
	}
	b := dst.Bounds()
	short := float64(min(b.Dx(), b.Dy()))
	margin := int(short*marginRatio + 0.5)
	size := max(minSize, short*heightRatio)

	f, err := newFace(size)
	if err != nil {
		return err
	}
	// Chữ dài trên ảnh nhỏ thì thu cho vừa, không để tràn mất chữ đầu. Lặp lại vì ở cỡ
	// rất nhỏ bề rộng không tỉ lệ thuận với cỡ chữ: mỗi ký tự bị làm tròn riêng.
	for room := b.Dx() - 2*margin; room > 0; {
		w := font.MeasureString(f, text).Ceil()
		if w <= room || size < 1 {
			break
		}
		f.Close()
		size *= 0.99 * float64(room) / float64(w)
		if f, err = newFace(size); err != nil {
			return err
		}
	}
	defer f.Close()

	x := b.Max.X - margin - font.MeasureString(f, text).Ceil()
	y := b.Max.Y - margin - f.Metrics().Descent.Ceil()
	// Bóng tối phía sau để chữ trắng vẫn đọc được trên váy cưới và trời sáng.
	off := max(1, int(size/18+0.5))
	for _, p := range []struct {
		d int
		c color.Color
	}{{off, color.NRGBA{0, 0, 0, 140}}, {0, color.NRGBA{255, 255, 255, 215}}} {
		d := font.Drawer{Dst: dst, Src: image.NewUniform(p.c), Face: f,
			Dot: fixed.P(x+p.d, y+p.d)}
		d.DrawString(text)
	}
	return nil
}

// NewFace dựng font.Face từ phông nhúng ở cỡ size pixel (DPI 72). Người gọi phải
// Close. Để các chỗ vẽ chữ khác (bảng ghép ảnh) dùng chung một phông và một cách nạp
// thay vì nhúng thêm một bản TTF nữa.
func NewFace(size float64) (font.Face, error) { return newFace(size) }

// HasGlyph báo phông nhúng có ký tự r không. Ký tự thiếu glyph sẽ thành ô vuông
// trống, nên chỗ nào ghép chữ từ tên file do người dùng đặt cần lọc trước.
func HasGlyph(r rune) bool {
	if r == ' ' || r == '\t' {
		return true
	}
	var buf sfnt.Buffer
	i, err := face.GlyphIndex(&buf, r)
	return err == nil && i != 0
}

func newFace(size float64) (font.Face, error) {
	f, err := opentype.NewFace(face, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return nil, fmt.Errorf("dựng phông đóng dấu: %w", err)
	}
	return f, nil
}
