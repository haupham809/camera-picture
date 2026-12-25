package export

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/imaging/lut"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

func encodeJPEG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func solid(w, h int, c color.RGBA) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			im.SetRGBA(x, y, c)
		}
	}
	return im
}

// insertSegments chèn các đoạn ngay sau SOI.
func insertSegments(j []byte, segs ...[]byte) []byte {
	out := append([]byte{}, j[:2]...)
	for _, s := range segs {
		out = append(out, s...)
	}
	return append(out, j[2:]...)
}

func segment(marker byte, body []byte) []byte {
	return append(binary.BigEndian.AppendUint16([]byte{0xFF, marker}, uint16(len(body)+2)), body...)
}

func exifSegment(bo binary.AppendByteOrder, orientation uint16) []byte {
	b := []byte("Exif\x00\x00")
	if bo == binary.AppendByteOrder(binary.LittleEndian) {
		b = append(b, "II"...)
	} else {
		b = append(b, "MM"...)
	}
	b = bo.AppendUint16(b, 42)
	b = bo.AppendUint32(b, 8)
	b = bo.AppendUint16(b, 1)
	b = bo.AppendUint16(b, 0x0112)
	b = bo.AppendUint16(b, 3)
	b = bo.AppendUint32(b, 1)
	b = bo.AppendUint16(b, orientation)
	b = bo.AppendUint16(b, 0)
	b = bo.AppendUint32(b, 0)
	return segment(0xE1, b)
}

func mustRender(t testing.TB, src []byte, opt RenderOptions) (Rendered, image.Image) {
	t.Helper()
	if opt.Quality == 0 {
		opt.Quality = 100
	}
	out, err := Render(context.Background(), src, opt, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out.Data))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds().Dx() != out.Width || img.Bounds().Dy() != out.Height {
		t.Fatalf("kích thước khai %d×%d, thật %v", out.Width, out.Height, img.Bounds())
	}
	return out, img
}

func near(c color.Color, want color.RGBA, tol int) bool {
	r, g, b, _ := c.RGBA()
	d := func(a uint32, b uint8) int { return int(math.Abs(float64(a>>8) - float64(b))) }
	return d(r, want.R) <= tol && d(g, want.G) <= tol && d(b, want.B) <= tol
}

func TestOrientation(t *testing.T) {
	// Bốn góc bốn màu, ảnh 64×32: mọi phép xoay/lật đều phân biệt được.
	R, G, B, W := color.RGBA{220, 30, 30, 255}, color.RGBA{30, 200, 30, 255}, color.RGBA{30, 30, 220, 255}, color.RGBA{230, 230, 230, 255}
	src := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 64 {
			c := [2][2]color.RGBA{{R, G}, {B, W}}[y/16][x/32]
			src.SetRGBA(x, y, c)
		}
	}
	base := encodeJPEG(t, src)
	// Thứ tự: trên-trái, trên-phải, dưới-trái, dưới-phải sau khi hiển thị đúng chiều.
	want := map[uint16][4]color.RGBA{
		1: {R, G, B, W}, 2: {G, R, W, B}, 3: {W, B, G, R}, 4: {B, W, R, G},
		5: {R, B, G, W}, 6: {B, R, W, G}, 7: {W, G, B, R}, 8: {G, W, R, B},
	}
	for o, corners := range want {
		var bo binary.AppendByteOrder = binary.LittleEndian
		if o%2 == 0 {
			bo = binary.BigEndian
		}
		for _, longEdge := range []int{0, 32} {
			out, img := mustRender(t, insertSegments(base, exifSegment(bo, o)), RenderOptions{LongEdge: longEdge})
			if portrait := out.Height > out.Width; portrait != (o >= 5) || (longEdge > 0 && max(out.Width, out.Height) != longEdge) {
				t.Fatalf("orientation %d: kích thước %d×%d", o, out.Width, out.Height)
			}
			for i, c := range corners {
				x, y := out.Width*(1+2*(i%2))/4, out.Height*(1+2*(i/2))/4
				if !near(img.At(x, y), c, 12) {
					t.Errorf("orientation %d, longEdge %d, góc %d: %v cần %v", o, longEdge, i, img.At(x, y), c)
				}
			}
			if scanJPEG(out.Data).orientation != 0 {
				t.Error("bản xuất đã xoay sẵn, không được mang thẻ orientation")
			}
		}
	}
}

func TestICCKept(t *testing.T) {
	icc := func(space string) []byte {
		p := make([]byte, 128)
		copy(p[16:], space)
		return segment(0xE2, append([]byte("ICC_PROFILE\x00\x01\x01"), p...))
	}
	base := encodeJPEG(t, solid(16, 16, color.RGBA{90, 90, 90, 255}))
	out, _ := mustRender(t, insertSegments(base, icc("RGB ")), RenderOptions{})
	if !bytes.Contains(out.Data, icc("RGB ")) {
		t.Error("mất ICC profile")
	}
	out, _ = mustRender(t, insertSegments(base, icc("CMYK")), RenderOptions{})
	if bytes.Contains(out.Data, []byte("ICC_PROFILE")) {
		t.Error("không được gắn profile CMYK vào ảnh RGB")
	}
}

// grader đi đường tắt bằng bảng tra; nó phải khớp công thức tham chiếu, và phải
// trả lại đúng từng mức khi không chỉnh gì.
func TestGraderMatchesReference(t *testing.T) {
	neutral := newGrader(RenderOptions{Adjust: adjust.Neutral()})
	for v := range 256 {
		l := linear16[v]
		if r, g, b := neutral.at(l, l, l); r != uint8(v) || g != uint8(v) || b != uint8(v) {
			t.Fatalf("trung tính đổi mức %d thành %d,%d,%d", v, r, g, b)
		}
	}
	cube := testCube()
	for _, o := range []map[string]any{
		{"exposure": 0.7, "contrast": 0.35, "temperature": 0.4, "tint": -0.2, "saturation": 0.25, "highlights": -0.6, "shadows": 0.45, "amount": 0.6},
		{"exposure": -2.0, "saturation": -1.0},
		{"exposure": 0.3, "hslRedHue": 0.8, "hslOrangeSat": -0.5, "hslBlueLum": 0.6, "hslGreenHue": -1.0},
	} {
		a := adjust.FromOverrides(o)
		g := newGrader(RenderOptions{Adjust: a, LUT: cube})
		for r := 0; r < 256; r += 15 {
			for gr := 0; gr < 256; gr += 15 {
				for b := 0; b < 256; b += 15 {
					x, y, z := a.Apply(float64(r)/255, float64(gr)/255, float64(b)/255)
					s := cube.Sample(float32(x), float32(y), float32(z))
					want := [3]float64{x + (float64(s.R)-x)*a.Amount, y + (float64(s.G)-y)*a.Amount, z + (float64(s.B)-z)*a.Amount}
					p, q, w := g.at(linear16[r], linear16[gr], linear16[b])
					for ch, got := range [3]uint8{p, q, w} {
						if math.Abs(float64(got)-want[ch]*255) > 0.75 {
							t.Fatalf("%v (%d,%d,%d) kênh %d: %d, cần %.3f", o, r, gr, b, ch, got, want[ch]*255)
						}
					}
				}
			}
		}
	}
}

// testCube là LUT đảo kênh kèm cong nhẹ: thứ tự trục sai là lộ ngay.
func testCube() *lut.Cube {
	const n = 17
	c := &lut.Cube{Size: n, DomainMax: lut.RGB{R: 1, G: 1, B: 1}}
	for b := range n {
		for g := range n {
			for r := range n {
				f := func(i int) float32 { return float32(i) / (n - 1) }
				c.Data = append(c.Data, lut.RGB{R: f(b) * f(b), G: f(r), B: 1 - f(g)})
			}
		}
	}
	return c
}

func haldPNG(t testing.TB) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, testCube().ToHald()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCubeFromHald(t *testing.T) {
	c, err := cubeFromHald(haldPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	hald := testCube().ToHald()
	for _, p := range [][3]float32{{0, 0, 0}, {1, 1, 1}, {0.2, 0.7, 0.4}, {0.93, 0.11, 0.51}} {
		got, want := c.Sample(p[0], p[1], p[2]), lut.SampleHald(hald, p[0], p[1], p[2])
		for _, d := range []float32{got.R - want.R, got.G - want.G, got.B - want.B} {
			if math.Abs(float64(d)) > 1e-4 {
				t.Errorf("%v: %v, thiết bị thấy %v", p, got, want)
			}
		}
	}
	var small bytes.Buffer
	_ = png.Encode(&small, image.NewNRGBA(image.Rect(0, 0, 8, 8)))
	if _, err := cubeFromHald(small.Bytes()); err == nil {
		t.Error("hald sai kích thước phải bị từ chối")
	}
}

func TestResize(t *testing.T) {
	// Phẳng phải giữ nguyên màu tới tận mép: trọng số không chuẩn hoá ở biên sẽ
	// làm viền ảnh tối đi.
	flat := color.RGBA{180, 120, 60, 255}
	out, img := mustRender(t, encodeJPEG(t, solid(300, 200, flat)), RenderOptions{LongEdge: 90})
	if out.Width != 90 || out.Height != 60 {
		t.Fatalf("%d×%d", out.Width, out.Height)
	}
	for _, p := range []image.Point{{0, 0}, {89, 0}, {0, 59}, {89, 59}, {45, 30}} {
		if !near(img.At(p.X, p.Y), flat, 3) {
			t.Errorf("%v: %v", p, img.At(p.X, p.Y))
		}
	}
	// Không phóng to.
	if out, _ := mustRender(t, encodeJPEG(t, solid(40, 20, flat)), RenderOptions{LongEdge: 400}); out.Width != 40 {
		t.Errorf("đã phóng to thành %d", out.Width)
	}
	// Ô cờ đen trắng 1px trung bình ra 50% ÁNH SÁNG (188), không phải mức 128. Dùng
	// ảnh xám nguồn trực tiếp vì JPEG làm sai lệch hoạ tiết 1px.
	chk := image.NewGray(image.Rect(0, 0, 64, 64))
	for i := range chk.Pix {
		chk.Pix[i] = uint8((i%64+i/64)%2) * 255
	}
	rs := newResampler(chk, 8, 8)
	row := make([]uint16, 24)
	for y := range 8 {
		rs.row(y, row)
	}
	if v := adjust.Encode(float64(row[12])/65535) * 255; math.Abs(v-188) > 3 {
		t.Errorf("trung bình = %.0f, cần khoảng 188", v)
	}
}

func TestRenderRejects(t *testing.T) {
	ok := encodeJPEG(t, solid(64, 64, color.RGBA{1, 2, 3, 255}))
	// Sửa kích thước khai trong SOF0: bom giải nén điển hình.
	bomb := bytes.Clone(ok)
	i := bytes.Index(bomb, []byte{0xFF, 0xC0})
	binary.BigEndian.PutUint16(bomb[i+5:], 60000)
	binary.BigEndian.PutUint16(bomb[i+7:], 60000)
	lim := DefaultLimits()
	prog := bytes.Clone(ok)
	prog[i+1] = 0xC2
	tight := lim
	tight.MaxProgressivePixels = 1000
	small := lim
	small.MaxBytes = 100

	for name, c := range map[string]struct {
		src []byte
		lim Limits
	}{
		"RAW":                    {append([]byte("MM\x00\x2a"), make([]byte, 64)...), lim},
		"rỗng":                   {nil, lim},
		"cụt":                    {ok[:len(ok)/2], lim},
		"bom":                    {bomb, lim},
		"quá nhiều byte":         {ok, small},
		"progressive vượt trần":  {prog, tight},
		"đoạn khai dài hơn file": {append(bytes.Clone(ok[:2]), 0xFF, 0xE1, 0xFF, 0xFF, 1), lim},
	} {
		_, err := Render(context.Background(), c.src, RenderOptions{Quality: 90}, c.lim)
		var p *permanentError
		if !errors.As(err, &p) || p.message == "" {
			t.Errorf("%s: cần lỗi vĩnh viễn, nhận %v", name, err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Render(ctx, ok, RenderOptions{Quality: 90}, lim); !errors.Is(err, context.Canceled) {
		t.Errorf("phải dừng khi bị huỷ: %v", err)
	}
}

func FuzzScanJPEG(f *testing.F) {
	f.Add(insertSegments([]byte{0xFF, 0xD8, 0xFF, 0xD9}, exifSegment(binary.LittleEndian, 6)))
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x10Exif\x00\x00II*\x00\xff\xff\xff\xff"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if o := scanJPEG(b).orientation; o < 0 || o > 8 {
			t.Fatalf("orientation = %d", o)
		}
	})
}

func BenchmarkRender24MP(b *testing.B) {
	src := encodeJPEG(b, solid(6000, 4000, color.RGBA{120, 90, 60, 255}))
	a := adjust.FromOverrides(map[string]any{"exposure": 0.5, "contrast": 0.3})
	for _, le := range []int{0, 2048} {
		b.Run(map[int]string{0: "full", 2048: "2048"}[le], func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Render(context.Background(), src, RenderOptions{Adjust: a, LUT: testCube(), LongEdge: le, Quality: 90}, DefaultLimits()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestRenderLogo(t *testing.T) {
	src := encodeJPEG(t, solid(200, 200, color.RGBA{100, 100, 100, 255}))
	logo := solid(80, 40, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, logo); err != nil {
		t.Fatal(err)
	}
	norm, err := watermark.NormalizeLogo(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	opt := RenderOptions{
		Watermark: "© Studio", WatermarkLogo: &Logo{
			PNG: norm.PNG, SHA256: norm.SHA256, Position: watermark.PosTopLeft, Scale: 0.5, Opacity: 1,
		},
	}
	if !(Payload{WatermarkLogo: &Logo{}}).Changes() {
		t.Error("payload có logo phải cần dựng")
	}
	_, img := mustRender(t, src, opt)
	if !near(img.At(50, 50), color.RGBA{255, 0, 0, 255}, 12) {
		t.Errorf("góc trái trên không có logo đỏ: %v", img.At(50, 50))
	}
	if !near(img.At(50, 150), color.RGBA{100, 100, 100, 255}, 10) {
		t.Errorf("góc trái dưới bị đổi: %v", img.At(50, 150))
	}
	text := false
	for x := 100; x < 200 && !text; x++ {
		for y := 180; y < 200; y++ {
			if r, _, _, _ := img.At(x, y).RGBA(); r>>8 > 170 {
				text = true
			}
		}
	}
	if !text {
		t.Error("mất chữ đóng dấu khi có logo")
	}

	// Logo hỏng là lỗi chứ không lặng lẽ bỏ qua.
	bad := opt
	bad.WatermarkLogo = &Logo{PNG: []byte("khong phai png"), Position: watermark.PosCenter, Scale: 0.2, Opacity: 1}
	if _, err := Render(context.Background(), src, bad, DefaultLimits()); err == nil {
		t.Error("PNG hỏng không báo lỗi")
	}
	bad.WatermarkLogo = &Logo{PNG: norm.PNG, Position: watermark.Position("giua"), Scale: 0.2, Opacity: 1}
	if _, err := Render(context.Background(), src, bad, DefaultLimits()); err == nil {
		t.Error("vị trí lạ không báo lỗi")
	}
}
