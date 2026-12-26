package watermark

import (
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
)

func TestClean(t *testing.T) {
	const all = "ăâđêôơưĂÂĐÊÔƠƯ áàảãạ ắằẳẵặ ấầẩẫậ éèẻẽẹ ếềểễệ íìỉĩị"
	for in, want := range map[string]string{
		"":                           "",
		"  © Ảnh Việt 2026 ":         "© Ảnh Việt 2026",
		all:                          all,
		norm.NFD.String("Tiệc cưới"): "Tiệc cưới",
		"óòỏõọ ốồổỗộ ớờởỡợ úùủũụ ứừửữự ýỳỷỹỵ": "óòỏõọ ốồổỗộ ớờởỡợ úùủũụ ứừửữự ýỳỷỹỵ",
	} {
		if got, err := Clean(in); err != nil || got != want {
			t.Errorf("Clean(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{strings.Repeat("a", MaxRunes+1), "studio 📷", "a\nb", "a\x00", "\xff"} {
		if got, err := Clean(bad); err == nil {
			t.Errorf("Clean(%q) = %q, muốn lỗi", bad, got)
		}
	}
}

func gray(w, h int, v uint8) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(im, im.Bounds(), image.NewUniform(color.Gray{v}), image.Point{}, draw.Src)
	return im
}

// changed trả vùng nhỏ nhất chứa mọi pixel đã đổi.
func changed(im *image.RGBA, v uint8) (r image.Rectangle) {
	for y := im.Rect.Min.Y; y < im.Rect.Max.Y; y++ {
		for x := im.Rect.Min.X; x < im.Rect.Max.X; x++ {
			if c := im.RGBAAt(x, y); c.R != v || c.A != 255 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

func TestDrawStaysInCorner(t *testing.T) {
	long := strings.Repeat("W", MaxRunes)
	for _, c := range []struct {
		w, h int
		text string
	}{{1200, 800, "© Ảnh Việt"}, {800, 1200, "© Ảnh Việt"}, {160, 107, "© Ảnh Việt"}, {300, 200, long}, {1, 1, "a"}} {
		// Trên nền trắng vẫn phải thấy: đó là việc của lớp bóng.
		for _, bg := range []uint8{0, 128, 255} {
			im := gray(c.w, c.h, bg)
			if err := Draw(im, c.text); err != nil {
				t.Fatal(err)
			}
			r := changed(im, bg)
			if c.w == 1 {
				continue // chỉ cần không sập
			}
			if r.Empty() {
				t.Errorf("%dx%d nền %d: không thấy chữ", c.w, c.h, bg)
				continue
			}
			if r.Min.X == 0 || r.Max.X >= c.w || r.Max.Y >= c.h || r.Min.Y < c.h/2 {
				t.Errorf("%dx%d nền %d %q: chữ ở %v", c.w, c.h, bg, c.text, r)
			}
		}
	}
	im := gray(50, 50, 9)
	if err := Draw(im, ""); err != nil || !changed(im, 9).Empty() {
		t.Error("chữ rỗng không được đổi ảnh")
	}
}

func TestExportedFontHelpers(t *testing.T) {
	for _, r := range []rune{'ệ', 'Đ', '—', '…', '·', ' ', '0'} {
		if !HasGlyph(r) {
			t.Errorf("HasGlyph(%q) = false, muốn true", r)
		}
	}
	// Phông nhúng không có ký hiệu sao/cờ/emoji: bảng ghép phải tự vẽ hoặc đổi ký tự.
	for _, r := range []rune{'★', '⚑', '📷'} {
		if HasGlyph(r) {
			t.Errorf("HasGlyph(%q) = true, muốn false", r)
		}
	}
	f, err := NewFace(14)
	if err != nil {
		t.Fatalf("NewFace: %v", err)
	}
	if f == nil {
		t.Fatal("NewFace trả nil")
	}
	f.Close()
}
