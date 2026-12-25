package export

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/imaging/geometry"
)

// nearCrop kiểm một màu có nằm trong bán kính tol quanh màu mong đợi không.
func nearRGB(c color.Color, r, g, b uint8, tol int) bool {
	cr, cg, cb, _ := c.RGBA()
	d := func(a uint32, s uint8) int { return int(math.Abs(float64(a>>8) - float64(s))) }
	return d(cr, r) <= tol && d(cg, g) <= tol && d(cb, b) <= tol
}

func TestCropOnly(t *testing.T) {
	// Bốn góc bốn màu trên ảnh 64×32.
	R, G, B, W := color.RGBA{220, 30, 30, 255}, color.RGBA{30, 200, 30, 255}, color.RGBA{30, 30, 220, 255}, color.RGBA{230, 230, 230, 255}
	src := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 64 {
			src.SetRGBA(x, y, [2][2]color.RGBA{{R, G}, {B, W}}[y/16][x/32])
		}
	}
	base := encodeJPEG(t, src)

	// Nửa trái: chỉ còn R ở trên và B ở dưới.
	out, img := mustRender(t, base, RenderOptions{Crop: geometry.Crop{X: 0, Y: 0, W: 0.5, H: 1}})
	if out.Width != 32 || out.Height != 32 {
		t.Fatalf("kích thước %d×%d", out.Width, out.Height)
	}
	for _, p := range []struct {
		x, y int
		c    color.RGBA
	}{{8, 8, R}, {24, 8, R}, {8, 24, B}, {24, 24, B}} {
		if !near(img.At(p.x, p.y), p.c, 10) {
			t.Errorf("(%d,%d) = %v, cần %v", p.x, p.y, img.At(p.x, p.y), p.c)
		}
	}

	// Nửa phải, nửa trên: chỉ còn G.
	out, img = mustRender(t, base, RenderOptions{Crop: geometry.Crop{X: 0.5, Y: 0, W: 0.5, H: 0.5}})
	if out.Width != 32 || out.Height != 16 {
		t.Fatalf("kích thước %d×%d", out.Width, out.Height)
	}
	for _, p := range []image.Point{{6, 4}, {26, 4}, {6, 12}, {26, 12}} {
		if !near(img.At(p.X, p.Y), G, 10) {
			t.Errorf("(%v) = %v, cần %v", p, img.At(p.X, p.Y), G)
		}
	}

	// Cạnh dài vẫn bị chặn sau khi cắt.
	out, _ = mustRender(t, base, RenderOptions{Crop: geometry.Crop{X: 0.25, Y: 0.25, W: 0.5, H: 0.5}, LongEdge: 16})
	if out.Width != 8 || out.Height != 4 {
		t.Errorf("LongEdge: %d×%d, cần 8×4", out.Width, out.Height)
	}
}

func TestCropOrientation(t *testing.T) {
	// Ảnh 64×32, bốn góc bốn màu. Với orientation 6 và 8, nửa TRÁI của ảnh đã
	// xoay đúng chiều gồm hai góc nào (xem TestOrientation).
	R, G, B, W := color.RGBA{220, 30, 30, 255}, color.RGBA{30, 200, 30, 255}, color.RGBA{30, 30, 220, 255}, color.RGBA{230, 230, 230, 255}
	src := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := range 32 {
		for x := range 64 {
			src.SetRGBA(x, y, [2][2]color.RGBA{{R, G}, {B, W}}[y/16][x/32])
		}
	}
	base := encodeJPEG(t, src)
	for _, tc := range []struct {
		o        uint16
		top, bot color.RGBA
	}{
		{6, B, W}, // 6: trên-trái B, dưới-trái W
		{8, G, R}, // 8: trên-trái G, dưới-trái R
	} {
		exif := insertSegments(base, exifSegment(binary.BigEndian, tc.o))
		out, img := mustRender(t, exif, RenderOptions{Crop: geometry.Crop{X: 0, Y: 0, W: 0.5, H: 1}})
		if out.Width != 16 || out.Height != 64 {
			t.Fatalf("orientation %d: %d×%d", tc.o, out.Width, out.Height)
		}
		if !near(img.At(8, 16), tc.top, 10) {
			t.Errorf("orientation %d trên: %v, cần %v", tc.o, img.At(8, 16), tc.top)
		}
		if !near(img.At(8, 48), tc.bot, 10) {
			t.Errorf("orientation %d dưới: %v, cần %v", tc.o, img.At(8, 48), tc.bot)
		}
	}
}

func TestCropRotationNoGaps(t *testing.T) {
	// Ảnh trơn: sau khi xoay và tự phóng to, không pixel nào được hở (đen) hay lệch màu.
	flat := color.RGBA{180, 120, 60, 255}
	base := encodeJPEG(t, solid(240, 160, flat))
	for _, c := range []geometry.Crop{
		{X: 0.1, Y: 0.1, W: 0.8, H: 0.8, Angle: 30},
		{X: 0.2, Y: 0.1, W: 0.5, H: 0.7, Angle: -45},
		{X: 0.3, Y: 0.3, W: 0.4, H: 0.4, Angle: 12.5},
	} {
		_, img := mustRender(t, base, RenderOptions{Crop: c})
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y += 3 {
			for x := b.Min.X; x < b.Max.X; x += 3 {
				if !near(img.At(x, y), flat, 6) {
					t.Fatalf("crop %+v: (%d,%d) = %v, cần %v", c, x, y, img.At(x, y), flat)
				}
			}
		}
	}
}

// TestCropGeometryMatchesRender đối chiếu từng pixel mẫu với vị trí nguồn mà
// package geometry tính: đây là chỗ bắt lỗi chiều xoay, thứ tự EXIF và hệ số tự phóng.
func TestCropGeometryMatchesRender(t *testing.T) {
	// Ảnh 4×3 ô màu khác nhau, mỗi ô 40×40; tránh mép ô khi so.
	palette := [3][4]color.RGBA{
		{{230, 40, 40, 255}, {40, 210, 60, 255}, {50, 70, 230, 255}, {230, 200, 40, 255}},
		{{40, 200, 220, 255}, {220, 60, 210, 255}, {150, 90, 40, 255}, {90, 100, 110, 255}},
		{{20, 140, 80, 255}, {240, 140, 60, 255}, {130, 200, 120, 255}, {200, 150, 170, 255}},
	}
	const w, h = 160, 120
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			src.SetRGBA(x, y, palette[min(2, y/40)][min(3, x/40)])
		}
	}
	baseJPEG := encodeJPEG(t, src)
	// orientation 6/8 cần nguồn đã xoay theo cách tương ứng; dựng ảnh cảm biến từ
	// ảnh đúng chiều rồi gắn thẻ.
	for _, tc := range []struct {
		name  string
		o     int
		bytes []byte
	}{
		{"1", 1, baseJPEG},
		{"6", 6, oriented6JPEG(t, src)},
		{"8", 8, oriented8JPEG(t, src)},
	} {
		for _, c := range []geometry.Crop{
			{X: 0.1, Y: 0.1, W: 0.8, H: 0.8},
			{X: 0.05, Y: 0.2, W: 0.7, H: 0.6, Angle: 11},
			{X: 0.25, Y: 0.1, W: 0.5, H: 0.8, Angle: -23.5},
			{X: 0.3, Y: 0.3, W: 0.4, H: 0.4, Angle: 37},
		} {
			sw, sh := w, h
			if tc.o >= 5 {
				sw, sh = h, w // đúng chiều: ảnh dọc 120×160
			}
			view := geometry.NewView(sw, sh, tc.o, 0, c)
			_, img := mustRender(t, tc.bytes, RenderOptions{Crop: c})
			if img.Bounds().Dx() != view.OutW || img.Bounds().Dy() != view.OutH {
				t.Fatalf("o=%s crop=%+v: %d×%d, cần %d×%d", tc.name, c, img.Bounds().Dx(), img.Bounds().Dy(), view.OutW, view.OutH)
			}
			checked := 0
			for _, fy := range []float64{0.15, 0.3, 0.5, 0.7, 0.85} {
				for _, fx := range []float64{0.15, 0.3, 0.5, 0.7, 0.85} {
					ox := int(fx * float64(view.OutW))
					oy := int(fy * float64(view.OutH))
					sx, sy := view.SourceAt(float64(ox)+0.5, float64(oy)+0.5)
					// Về toạ độ ảnh đúng chiều (pattern được vẽ trên ảnh đúng chiều).
					u, v := sensorIndexToOriented(sx, sy, sw, sh, tc.o)
					ux, uy := u+0.5, v+0.5
					// Bỏ điểm gần mép ô: JPEG làm nhoè màu ở đó.
					if m := math.Min(math.Mod(ux, 40), 40-math.Mod(ux, 40)); m < 8 {
						continue
					}
					if m := math.Min(math.Mod(uy, 40), 40-math.Mod(uy, 40)); m < 8 {
						continue
					}
					want := palette[min(2, max(0, int(uy/40)))][min(3, max(0, int(ux/40)))]
					if !near(img.At(ox, oy), want, 14) {
						t.Errorf("o=%s crop=%+v pixel (%d,%d): %v, cần %v (nguồn %v,%v)", tc.name, c, ox, oy, img.At(ox, oy), want, u, v)
					}
					checked++
				}
			}
			if checked < 4 {
				t.Fatalf("o=%s crop=%+v: chỉ %d điểm mẫu", tc.name, c, checked)
			}
		}
	}
}

// oriented6JPEG / oriented8JPEG dựng ảnh cảm biến sao cho sau khi xoay theo EXIF
// thì ra đúng `oriented` (cùng chiều rộng/cao với oriented).
func oriented6JPEG(t testing.TB, oriented image.Image) []byte {
	// orientation 6: dest(dx,dy) = (srcH-1-sy, sx), với srcH = ow.
	ow, oh := oriented.Bounds().Dx(), oriented.Bounds().Dy()
	src := image.NewRGBA(image.Rect(0, 0, oh, ow))
	for sy := range ow {
		for sx := range oh {
			src.Set(sx, sy, oriented.At(ow-1-sy, sx))
		}
	}
	return insertSegments(encodeJPEG(t, src), exifSegment(binary.BigEndian, 6))
}

func oriented8JPEG(t testing.TB, oriented image.Image) []byte {
	// orientation 8: dest(dx,dy) = (sy, srcW-1-sx).
	ow, oh := oriented.Bounds().Dx(), oriented.Bounds().Dy()
	src := image.NewRGBA(image.Rect(0, 0, oh, ow))
	for sy := range ow {
		for sx := range oh {
			src.Set(sx, sy, oriented.At(sy, oh-1-sx))
		}
	}
	return insertSegments(encodeJPEG(t, src), exifSegment(binary.BigEndian, 8))
}

// sensorIndexToOriented đổi toạ độ chỉ số pixel trên cảm biến sang ảnh đúng
// chiều theo EXIF (cùng convention với geometry.View.SourceAt).
func sensorIndexToOriented(sx, sy float64, srcW, srcH, orientation int) (float64, float64) {
	su := (sx + 0.5) / float64(srcW)
	sv := (sy + 0.5) / float64(srcH)
	flipX := orientation == 2 || orientation == 3 || orientation == 7 || orientation == 8
	flipY := orientation == 3 || orientation == 4 || orientation == 6 || orientation == 7
	swap := orientation >= 5
	au, bu := su, sv
	if flipX {
		au = 1 - au
	}
	if flipY {
		bu = 1 - bu
	}
	ou, ov := au, bu
	w, h := srcW, srcH
	if swap {
		ou, ov = bu, au
		w, h = srcH, srcW
	}
	return ou*float64(w) - 0.5, ov*float64(h) - 0.5
}

func TestCropInvalidOverridesSafe(t *testing.T) {
	flat := color.RGBA{120, 80, 200, 255}
	base := encodeJPEG(t, solid(64, 48, flat))
	// Các giá trị rác phải bị kẹp thành crop hợp lệ, không panic, không ra ảnh 0 pixel.
	for name, o := range map[string]map[string]any{
		"rỗng":        {"crop": map[string]any{}},
		"sai kiểu":    {"crop": []any{1, 2, 3}},
		"nan":         {"crop": map[string]any{"x": math.NaN(), "w": math.NaN(), "angle": math.NaN()}},
		"vượt biên":   {"crop": map[string]any{"x": 5.0, "y": -3.0, "w": -1.0, "h": 99.0, "angle": 999.0}},
		"cạnh bằng 0": {"crop": map[string]any{"w": 0.0, "h": 0.0}},
	} {
		c := geometry.FromOverrides(o)
		out, img := mustRender(t, base, RenderOptions{Crop: c})
		if out.Width < 1 || out.Height < 1 || img.Bounds().Dx() != out.Width || img.Bounds().Dy() != out.Height {
			t.Fatalf("%s: kích thước %d×%d", name, out.Width, out.Height)
		}
		if out.Width > 64 || out.Height > 48 {
			t.Errorf("%s: đầu ra %d×%d lớn hơn nguồn", name, out.Width, out.Height)
		}
		if !near(img.At(out.Width/2, out.Height/2), flat, 10) {
			t.Errorf("%s: màu giữa %v, cần %v", name, img.At(out.Width/2, out.Height/2), flat)
		}
	}
}

func TestCropChangesFlag(t *testing.T) {
	cases := []struct {
		name string
		o    map[string]any
		want bool
	}{
		{"chỉ crop", map[string]any{"crop": map[string]any{"x": 0.1, "y": 0.0, "w": 0.8, "h": 1.0, "angle": 0.0}}, true},
		{"chỉ xoay", map[string]any{"crop": map[string]any{"x": 0.0, "y": 0.0, "w": 1.0, "h": 1.0, "angle": 2.0}}, true},
		{"crop trung tính", map[string]any{"crop": map[string]any{"x": 0.0, "y": 0.0, "w": 1.0, "h": 1.0, "angle": 0.0}}, false},
		{"crop hỏng", map[string]any{"crop": "hỏng"}, false},
		{"không có gì", nil, false},
	}
	for _, c := range cases {
		if got := (Payload{Overrides: c.o}).Changes(); got != c.want {
			t.Errorf("%s: Changes = %v, cần %v", c.name, got, c.want)
		}
	}
}

// TestCropDirectMatchesWork: hai đường lấy mẫu (qua bản thu và đọc thẳng nguồn)
// phải cho kết quả gần như nhau.
func TestCropDirectMatchesWork(t *testing.T) {
	src := syntheticBlocks(160, 120)
	view := geometry.NewView(160, 120, 1, 0, geometry.Crop{X: 0.1, Y: 0.15, W: 0.75, H: 0.7, Angle: 17})
	grade := newGrader(RenderOptions{Adjust: adjust.Neutral()})
	work := image.NewRGBA(image.Rect(0, 0, view.OutW, view.OutH))
	if err := renderCroppedViaWork(context.Background(), src, view, grade, work); err != nil {
		t.Fatal(err)
	}
	direct := image.NewRGBA(image.Rect(0, 0, view.OutW, view.OutH))
	if err := renderCroppedDirect(context.Background(), src, view, grade, direct); err != nil {
		t.Fatal(err)
	}
	maxDiff := 0
	for i := 0; i < len(work.Pix); i += 4 {
		for ch := 0; ch < 3; ch++ {
			d := int(math.Abs(float64(work.Pix[i+ch]) - float64(direct.Pix[i+ch])))
			maxDiff = max(maxDiff, d)
		}
	}
	// Khác biệt duy nhất được phép: thứ tự thu nhỏ/lấy mẫu khác nhau ở mép tương
	// phản mạnh. Ảnh ô màu có mép như vậy nên ngưỡng nới hơn ảnh trơn.
	if maxDiff > 40 {
		t.Errorf("hai đường lệch %d mức", maxDiff)
	}
	// Ảnh trơn phải khớp gần như tuyệt đối.
	flat := solid(160, 120, color.RGBA{140, 90, 60, 255})
	work = image.NewRGBA(image.Rect(0, 0, view.OutW, view.OutH))
	direct = image.NewRGBA(image.Rect(0, 0, view.OutW, view.OutH))
	if err := renderCroppedViaWork(context.Background(), flat, view, grade, work); err != nil {
		t.Fatal(err)
	}
	if err := renderCroppedDirect(context.Background(), flat, view, grade, direct); err != nil {
		t.Fatal(err)
	}
	maxDiff = 0
	for i := 0; i < len(work.Pix); i += 4 {
		for ch := 0; ch < 3; ch++ {
			maxDiff = max(maxDiff, int(math.Abs(float64(work.Pix[i+ch])-float64(direct.Pix[i+ch]))))
		}
	}
	if maxDiff > 1 {
		t.Errorf("ảnh trơn: hai đường lệch %d mức", maxDiff)
	}
}

func syntheticBlocks(w, h int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			im.SetRGBA(x, y, color.RGBA{
				uint8(40 + 190*(x*3/w)%2 + 10*(y*5/h)),
				uint8(30 + 200*(y*3/h)%2 + 10*(x*2/w)),
				uint8(50 + 180*((x+y)*2/max(1, w+h))%2),
				255,
			})
		}
	}
	return im
}

func TestCropContextCancel(t *testing.T) {
	base := encodeJPEG(t, solid(64, 64, color.RGBA{10, 20, 30, 255}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Render(ctx, base, RenderOptions{Crop: geometry.Crop{X: 0.1, Y: 0.1, W: 0.8, H: 0.8, Angle: 10}, Quality: 90}, DefaultLimits()); err == nil {
		t.Fatal("phải dừng khi bị huỷ")
	}
	// Direct path cũng phải dừng.
	src := image.NewRGBA(image.Rect(0, 0, 64, 64))
	view := geometry.NewView(64, 64, 1, 0, geometry.Crop{X: 0.1, Y: 0.1, W: 0.8, H: 0.8, Angle: 10})
	dst := image.NewRGBA(image.Rect(0, 0, view.OutW, view.OutH))
	if err := renderCroppedDirect(ctx, src, view, newGrader(RenderOptions{}), dst); err == nil {
		t.Fatal("direct: phải dừng khi bị huỷ")
	}
}

func BenchmarkRender24MPCrop(b *testing.B) {
	src := encodeJPEG(b, solid(6000, 4000, color.RGBA{120, 90, 60, 255}))
	crop := geometry.Crop{X: 0.05, Y: 0.05, W: 0.9, H: 0.9, Angle: 7}
	for _, le := range []int{0, 2048} {
		name := map[int]string{0: "full", 2048: "2048"}[le]
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Render(context.Background(), src, RenderOptions{Crop: crop, LongEdge: le, Quality: 90}, DefaultLimits()); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
