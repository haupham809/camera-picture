package watermark

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"strings"
	"testing"
)

func nrgbaLogo(w, h int, c color.NRGBA) *image.NRGBA {
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(im, im.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	return im
}

func encodePNG(t *testing.T, im image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// addPNGChunk chèn chunk lạ ngay trước IEND, giống chú thích hay EXIF trong PNG thật.
func addPNGChunk(data []byte, typ string, payload []byte) []byte {
	out := append([]byte{}, data[:len(data)-12]...)
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[:4], uint32(len(payload)))
	copy(hdr[4:], typ)
	out = append(out, hdr[:]...)
	out = append(out, payload...)
	crc := crc32.ChecksumIEEE(append([]byte(typ), payload...))
	var tail [4]byte
	binary.BigEndian.PutUint32(tail[:], crc)
	out = append(out, tail[:]...)
	return append(out, data[len(data)-12:]...)
}

// pngHeader chỉ có chữ ký và IHDR: đủ để DecodeConfig đọc kích thước mà không
// phải mã hoá ảnh hàng triệu pixel.
func pngHeader(w, h uint32) []byte {
	ihdr := make([]byte, 25)
	binary.BigEndian.PutUint32(ihdr[0:4], 13)
	copy(ihdr[4:8], "IHDR")
	binary.BigEndian.PutUint32(ihdr[8:12], w)
	binary.BigEndian.PutUint32(ihdr[12:16], h)
	ihdr[16], ihdr[17] = 8, 6
	crc := crc32.ChecksumIEEE(ihdr[4:21])
	binary.BigEndian.PutUint32(ihdr[21:25], crc)
	return append([]byte("\x89PNG\r\n\x1a\n"), ihdr...)
}

func TestNormalizeLogo(t *testing.T) {
	src := nrgbaLogo(4, 2, color.NRGBA{255, 0, 0, 128})
	src.SetNRGBA(0, 0, color.NRGBA{10, 20, 30, 0}) // pixel trong suốt vẫn có RGB
	raw := addPNGChunk(encodePNG(t, src), "tEXt", []byte("Author\x00bi-mat-studio"))
	got, err := NormalizeLogo(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Width != 4 || got.Height != 2 || len(got.SHA256) != sha256.Size {
		t.Fatalf("metadata: %+v", got)
	}
	if want := sha256.Sum256(got.PNG); !bytes.Equal(got.SHA256, want[:]) {
		t.Error("SHA không khớp PNG đã lưu")
	}
	if !bytes.HasPrefix(got.PNG, []byte("\x89PNG")) || bytes.Contains(got.PNG, []byte("bi-mat-studio")) || bytes.Contains(got.PNG, []byte("tEXt")) {
		t.Error("chunk lạ còn sót trong PNG đã chuẩn hoá")
	}
	img, err := png.Decode(bytes.NewReader(got.PNG))
	if err != nil {
		t.Fatal(err)
	}
	n, ok := img.(*image.NRGBA)
	if !ok {
		t.Fatalf("PNG chuẩn hoá phải là NRGBA, got %T", img)
	}
	if c := n.NRGBAAt(0, 0); c != (color.NRGBA{10, 20, 30, 0}) {
		t.Errorf("pixel trong suốt đổi màu: %+v", c)
	}
	if c := n.NRGBAAt(3, 1); c != (color.NRGBA{255, 0, 0, 128}) {
		t.Errorf("pixel bán trong suốt đổi màu: %+v", c)
	}

	// JPEG: đầu ra vẫn là PNG, kích thước giữ nguyên.
	opaque := image.NewRGBA(image.Rect(0, 0, 30, 20))
	draw.Draw(opaque, opaque.Rect, image.NewUniform(color.RGBA{200, 100, 50, 255}), image.Point{}, draw.Src)
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, opaque, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	jp, err := NormalizeLogo(jb.Bytes())
	if err != nil {
		t.Fatalf("JPEG hợp lệ: %v", err)
	}
	if jp.Width != 30 || jp.Height != 20 || !bytes.HasPrefix(jp.PNG, []byte("\x89PNG")) {
		t.Errorf("JPEG chuẩn hoá: %d×%d, magic %q", jp.Width, jp.Height, jp.PNG[:4])
	}
	if _, err := png.Decode(bytes.NewReader(jp.PNG)); err != nil {
		t.Errorf("PNG từ JPEG không giải mã được: %v", err)
	}
}

func TestNormalizeLogoRejects(t *testing.T) {
	good := encodePNG(t, nrgbaLogo(16, 16, color.NRGBA{255, 0, 0, 255}))
	goodJ := func() []byte {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, nrgbaLogo(16, 16, color.NRGBA{255, 0, 0, 255}), nil); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}()
	if _, err := NormalizeLogo(good); err != nil {
		t.Fatalf("ảnh mẫu hỏng: %v", err)
	}
	bad := map[string][]byte{
		"rỗng":            {},
		"vượt byte":       make([]byte, MaxLogoBytes+1),
		"không phải ảnh":  []byte("day khong phai anh"),
		"gif":             []byte("GIF89a\x01\x00\x01\x00"),
		"png cắt cụt":     good[:len(good)-12],
		"jpeg cắt cụt":    goodJ[:len(goodJ)/2],
		"cạnh quá lớn":    pngHeader(MaxLogoEdge+1, 10),
		"quá nhiều pixel": pngHeader(2048, 2048), // 4.194.304 > 4.000.000
		"chỉ có header":   pngHeader(10, 10),
	}
	for name, data := range bad {
		if _, err := NormalizeLogo(data); err == nil {
			t.Errorf("%s: chấp nhận ảnh hỏng/quá cỡ", name)
		}
	}
}

func TestCleanLogoConfig(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	if c, err := CleanLogoConfig("", nil, nil); err != nil ||
		c.Position != PosBottomLeft || c.Scale != DefaultLogoScale || c.Opacity != DefaultLogoOpacity {
		t.Errorf("mặc định: %+v %v", c, err)
	}
	if c, err := CleanLogoConfig("center", f(MinLogoScale), f(MinLogoOpacity)); err != nil ||
		c.Position != PosCenter || c.Scale != MinLogoScale || c.Opacity != MinLogoOpacity {
		t.Errorf("biên dưới: %+v %v", c, err)
	}
	if c, err := CleanLogoConfig("top-right", f(MaxLogoScale), f(MaxLogoOpacity)); err != nil ||
		c.Position != PosTopRight || c.Scale != MaxLogoScale || c.Opacity != MaxLogoOpacity {
		t.Errorf("biên trên: %+v %v", c, err)
	}
	for name, call := range map[string]func() (LogoConfig, error){
		"vị trí lạ":      func() (LogoConfig, error) { return CleanLogoConfig("middle", nil, nil) },
		"scale 0":        func() (LogoConfig, error) { return CleanLogoConfig("", f(0), nil) },
		"scale nhỏ":      func() (LogoConfig, error) { return CleanLogoConfig("", f(MinLogoScale-0.01), nil) },
		"scale lớn":      func() (LogoConfig, error) { return CleanLogoConfig("", f(MaxLogoScale+0.01), nil) },
		"scale NaN":      func() (LogoConfig, error) { return CleanLogoConfig("", f(math.NaN()), nil) },
		"opacity 0":      func() (LogoConfig, error) { return CleanLogoConfig("", nil, f(0)) },
		"opacity nhỏ":    func() (LogoConfig, error) { return CleanLogoConfig("", nil, f(MinLogoOpacity-0.01)) },
		"opacity lớn":    func() (LogoConfig, error) { return CleanLogoConfig("", nil, f(MaxLogoOpacity+0.01)) },
		"opacity vô cực": func() (LogoConfig, error) { return CleanLogoConfig("", nil, f(math.Inf(1))) },
	} {
		if _, err := call(); err == nil {
			t.Errorf("%s: chấp nhận", name)
		}
	}
}

func TestDrawLogoPositions(t *testing.T) {
	const bg = 50
	logo := nrgbaLogo(100, 50, color.NRGBA{255, 0, 0, 255})
	// 400×300, cạnh ngắn 300, scale 0.5 → 150×75, lề 9.
	cases := []struct {
		pos  Position
		want image.Rectangle
	}{
		{PosTopLeft, image.Rect(9, 9, 159, 84)},
		{PosTopRight, image.Rect(400-9-150, 9, 400-9, 84)},
		{PosBottomLeft, image.Rect(9, 300-9-75, 159, 300-9)},
		{PosBottomRight, image.Rect(400-9-150, 300-9-75, 400-9, 300-9)},
		{PosCenter, image.Rect((400-150)/2, (300-75)/2, (400-150)/2+150, (300-75)/2+75)},
	}
	for _, c := range cases {
		im := gray(400, 300, bg)
		if err := DrawLogo(im, logo, c.pos, 0.5, 1); err != nil {
			t.Fatalf("%s: %v", c.pos, err)
		}
		if got := changed(im, bg); got != c.want {
			t.Errorf("%s: vùng đổi %v, muốn %v", c.pos, got, c.want)
		}
		if p := im.RGBAAt(c.want.Min.X+3, c.want.Min.Y+3); p != (color.RGBA{255, 0, 0, 255}) {
			t.Errorf("%s: pixel trong logo %+v", c.pos, p)
		}
		if p := im.RGBAAt(0, 0); p != (color.RGBA{bg, bg, bg, 255}) {
			t.Errorf("%s: đổi pixel ngoài logo: %+v", c.pos, p)
		}
	}
}

func TestDrawLogoScaleRoundingAndBounds(t *testing.T) {
	const bg = 20
	red := nrgbaLogo(100, 50, color.NRGBA{255, 0, 0, 255})
	// 333×500, cạnh ngắn 333, scale 0.08 → 26,64 px → 27×13, lề 10.
	im := gray(333, 500, bg)
	if err := DrawLogo(im, red, PosBottomLeft, 0.08, 1); err != nil {
		t.Fatal(err)
	}
	if got, want := changed(im, bg), image.Rect(10, 500-10-13, 37, 490); got != want {
		t.Errorf("làm tròn: vùng đổi %v, muốn %v", got, want)
	}

	// Logo cao gấp 100 lần rộng: phải thu cho vừa ảnh chứ không tràn.
	tall := nrgbaLogo(10, 1000, color.NRGBA{0, 255, 0, 255})
	im = gray(200, 100, bg)
	if err := DrawLogo(im, tall, PosTopLeft, 0.5, 1); err != nil {
		t.Fatal(err)
	}
	r := changed(im, bg)
	if r.Dx() != 1 || r.Dy() != 94 || r.Min.X != 3 || r.Min.Y != 3 || r.Max.X > 200 || r.Max.Y > 100 {
		t.Errorf("logo cao: vùng đổi %v", r)
	}

	// Logo siêu dẹt: chiều cao làm tròn về 0 được kẹp lên 1 px.
	wide := nrgbaLogo(1000, 2, color.NRGBA{0, 0, 255, 255})
	im = gray(100, 200, bg)
	if err := DrawLogo(im, wide, PosTopRight, 0.5, 1); err != nil {
		t.Fatal(err)
	}
	if r := changed(im, bg); r.Dx() != 50 || r.Dy() != 1 || r.Max.X != 97 {
		t.Errorf("logo dẹt: vùng đổi %v", r)
	}

	// Ảnh quá nhỏ để có dù chỉ 1 px: bỏ qua, không phải lỗi.
	im = gray(1, 1, bg)
	if err := DrawLogo(im, red, PosCenter, 0.08, 1); err != nil || !changed(im, bg).Empty() {
		t.Errorf("ảnh 1×1: %v, đổi %v", err, changed(im, bg))
	}

	// 10×10: 0,8 px làm tròn thành 1 px.
	im = gray(10, 10, bg)
	if err := DrawLogo(im, red, PosBottomLeft, 0.08, 1); err != nil {
		t.Fatal(err)
	}
	if got := changed(im, bg); got != image.Rect(0, 9, 1, 10) {
		t.Errorf("ảnh 10×10: vùng đổi %v", got)
	}

	// dst là ảnh con lệch gốc toạ độ: vẫn phải nằm trong ảnh con, đúng góc của nó.
	base := gray(160, 180, 255)
	sub := base.SubImage(image.Rect(30, 40, 130, 140)).(*image.RGBA)
	sq := nrgbaLogo(100, 100, color.NRGBA{255, 0, 0, 255})
	if err := DrawLogo(sub, sq, PosBottomRight, 0.5, 1); err != nil {
		t.Fatal(err)
	}
	// Cạnh ngắn 100 → 50×50, lề 3 → x 130-3-50=77, y 140-3-50=87.
	r = image.Rectangle{}
	for y := 0; y < 180; y++ {
		for x := 0; x < 160; x++ {
			if c := base.RGBAAt(x, y); c != (color.RGBA{255, 255, 255, 255}) {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if want := image.Rect(77, 87, 127, 137); r != want {
		t.Errorf("ảnh con: vùng đổi %v, muốn %v", r, want)
	}
}

func TestDrawLogoAlphaAndOpacity(t *testing.T) {
	const bg = 100
	// Bán trong suốt 128/255 phủ lên xám 100: R = 128 + 100×127/255 ≈ 178, G = B ≈ 50.
	im := gray(200, 100, bg)
	half := nrgbaLogo(50, 50, color.NRGBA{255, 0, 0, 128})
	if err := DrawLogo(im, half, PosBottomLeft, 0.4, 1); err != nil {
		t.Fatal(err)
	}
	r, g, b, a := im.RGBAAt(10, 70).RGBA()
	if absDiff(int(r>>8), 178) > 1 || absDiff(int(g>>8), 50) > 1 || absDiff(int(b>>8), 50) > 1 || a != 0xffff {
		t.Errorf("alpha 128: %d,%d,%d,%d", r>>8, g>>8, b>>8, a>>8)
	}

	// Đỏ đặc, opacity 0.5: alpha hiệu dụng 128 → cùng kết quả.
	im = gray(200, 100, bg)
	full := nrgbaLogo(50, 50, color.NRGBA{255, 0, 0, 255})
	if err := DrawLogo(im, full, PosBottomLeft, 0.4, 0.5); err != nil {
		t.Fatal(err)
	}
	r, g, b, _ = im.RGBAAt(10, 70).RGBA()
	if absDiff(int(r>>8), 178) > 1 || absDiff(int(g>>8), 50) > 1 || absDiff(int(b>>8), 50) > 1 {
		t.Errorf("opacity 0.5: %d,%d,%d", r>>8, g>>8, b>>8)
	}

	// Opacity tối thiểu 0.1: alpha hiệu dụng 26 → R ≈ 26 + 100×229/255 ≈ 116, G = B ≈ 90.
	im = gray(200, 100, bg)
	if err := DrawLogo(im, full, PosBottomLeft, 0.4, 0.1); err != nil {
		t.Fatal(err)
	}
	r, g, b, _ = im.RGBAAt(10, 70).RGBA()
	if absDiff(int(r>>8), 116) > 1 || absDiff(int(g>>8), 90) > 1 || absDiff(int(b>>8), 90) > 1 {
		t.Errorf("opacity 0.1: %d,%d,%d", r>>8, g>>8, b>>8)
	}
}

// Pixel trong suốt thường mang RGB trắng; nội suy thiếu nhân sẵn sẽ kéo màu trắng
// đó vào mép logo thành quầng sáng.
func TestDrawLogoNoFringeFromTransparentPixels(t *testing.T) {
	logo := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	// Cột trái trong suốt (RGB trắng), cột phải đỏ đặc.
	for y := 0; y < 2; y++ {
		logo.SetNRGBA(0, y, color.NRGBA{255, 255, 255, 0})
		logo.SetNRGBA(1, y, color.NRGBA{255, 0, 0, 255})
	}
	// 2×2 thu về 1×1: phép nội suy trộn cột trong suốt với cột đỏ.
	im := gray(4, 4, 0)
	if err := DrawLogo(im, logo, PosBottomLeft, 0.25, 1); err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := im.RGBAAt(0, 3).RGBA()
	if r>>8 < 115 || r>>8 > 135 || g>>8 > 1 || b>>8 > 1 {
		t.Errorf("mép logo bị pha trắng: %d,%d,%d", r>>8, g>>8, b>>8)
	}
}

// Nền NRGBA bán trong suốt: trộn đúng phải cho ra màu và alpha nhân sẵn, không
// kéo sáng màu nền hay đè mất alpha cũ.
func TestDrawLogoOverTranslucentNRGBA(t *testing.T) {
	dst := image.NewNRGBA(image.Rect(0, 0, 100, 100))
	draw.Draw(dst, dst.Rect, image.NewUniform(color.NRGBA{0, 0, 255, 128}), image.Point{}, draw.Src)
	red := nrgbaLogo(10, 10, color.NRGBA{255, 0, 0, 255})
	if err := DrawLogo(dst, red, PosBottomLeft, 0.2, 0.5); err != nil {
		t.Fatal(err)
	}
	// Nền xanh alpha 128 (premult 0,0,128), đỏ alpha hiệu dụng 128 (premult 128,0,0).
	// Ra: alpha ≈ 192, đỏ nhân sẵn ≈ 128, xanh nhân sẵn ≈ 64 → thẳng 170, 0, 85.
	const px, py = 5, 85
	c := dst.NRGBAAt(px, py)
	if absDiff(int(c.A), 192) > 1 || absDiff(int(c.R), 170) > 2 || c.G > 1 || absDiff(int(c.B), 85) > 2 {
		t.Errorf("trộn trên nền trong suốt: %+v", c)
	}
	if c.R > c.A || c.B > c.A {
		t.Errorf("kênh màu vượt alpha: %+v", c)
	}
	out := dst.NRGBAAt(0, 0)
	if out != (color.NRGBA{0, 0, 255, 128}) {
		t.Errorf("ngoài logo bị đổi: %+v", out)
	}
}

func TestDrawLogoGenericImage(t *testing.T) {
	dst := image.NewRGBA64(image.Rect(0, 0, 100, 100))
	draw.Draw(dst, dst.Rect, image.NewUniform(color.Gray16{Y: 0x4000}), image.Point{}, draw.Src)
	red := nrgbaLogo(10, 10, color.NRGBA{255, 0, 0, 255})
	if err := DrawLogo(dst, red, PosCenter, 0.2, 1); err != nil {
		t.Fatal(err)
	}
	r, g, b, a := dst.At(50, 50).RGBA()
	if r>>8 < 250 || g>>8 > 5 || b>>8 > 5 || a>>8 != 255 {
		t.Errorf("logo trên RGBA64: %d,%d,%d,%d", r>>8, g>>8, b>>8, a>>8)
	}
}

func TestDrawLogoInvalid(t *testing.T) {
	im := gray(100, 100, 50)
	logo := nrgbaLogo(10, 10, color.NRGBA{255, 0, 0, 255})
	empty := image.NewRGBA(image.Rect(0, 0, 0, 0))
	for name, call := range map[string]func() error{
		"dst nil":           func() error { return DrawLogo(nil, logo, PosCenter, 0.2, 1) },
		"dst rỗng":          func() error { return DrawLogo(empty, logo, PosCenter, 0.2, 1) },
		"logo nil":          func() error { return DrawLogo(im, nil, PosCenter, 0.2, 1) },
		"logo rỗng":         func() error { return DrawLogo(im, empty, PosCenter, 0.2, 1) },
		"vị trí lạ":         func() error { return DrawLogo(im, logo, Position("middle"), 0.2, 1) },
		"scale nhỏ":         func() error { return DrawLogo(im, logo, PosCenter, MinLogoScale-0.001, 1) },
		"scale lớn":         func() error { return DrawLogo(im, logo, PosCenter, MaxLogoScale+0.001, 1) },
		"scale NaN":         func() error { return DrawLogo(im, logo, PosCenter, math.NaN(), 1) },
		"opacity nhỏ":       func() error { return DrawLogo(im, logo, PosCenter, 0.2, MinLogoOpacity-0.001) },
		"opacity lớn":       func() error { return DrawLogo(im, logo, PosCenter, 0.2, MaxLogoOpacity+0.001) },
		"opacity NaN":       func() error { return DrawLogo(im, logo, PosCenter, 0.2, math.NaN()) },
		"opacity âm vô cực": func() error { return DrawLogo(im, logo, PosCenter, 0.2, math.Inf(-1)) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s: không báo lỗi", name)
		} else if strings.TrimSpace(err.Error()) == "" {
			t.Errorf("%s: lỗi rỗng", name)
		}
	}
}

func absDiff(a, b int) int {
	d := a - b
	if d < 0 {
		return -d
	}
	return d
}
