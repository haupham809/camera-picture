package export

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/geometry"
)

// Bộ số vàng dùng chung giữa Go và thiết bị (preview/crop-test.ts): vị trí nguồn
// mà Go ánh xạ cho vài pixel đầu ra, và màu Go vẽ ra ở đó trên một ảnh tổng hợp.
// Sinh lại bằng: go test ./internal/export -run TestCropGolden -update
//
// Ảnh tổng hợp là lưới ô màu phẳng (pattern bên dưới) để phép so màu không phụ
// thuộc bộ lọc nội suy: giữa ô, Lanczos của Go và bilinear của Skia phải ra cùng
// một màu; lệch ô là lệch hình học.

var updateGolden = flag.Bool("update", false, "ghi lại các file golden")

type goldenPattern struct {
	Cols   int      `json:"cols"`
	Rows   int      `json:"rows"`
	Colors [][3]int `json:"colors"`
}

type goldenSample struct {
	OX  int     `json:"ox"`
	OY  int     `json:"oy"`
	SX  float64 `json:"sx"`
	SY  float64 `json:"sy"`
	RGB [3]int  `json:"rgb"`
}

type goldenCase struct {
	Name        string         `json:"name"`
	SrcW        int            `json:"srcW"`
	SrcH        int            `json:"srcH"`
	Orientation int            `json:"orientation"`
	Overrides   map[string]any `json:"overrides"`
	Crop        geometry.Crop  `json:"crop"`
	OutW        int            `json:"outW"`
	OutH        int            `json:"outH"`
	FitW        int            `json:"fitW"`
	FitH        int            `json:"fitH"`
	Scale       float64        `json:"scale"`
	Samples     []goldenSample `json:"samples"`
}

type goldenFile struct {
	Pattern goldenPattern `json:"pattern"`
	Cases   []goldenCase  `json:"cases"`
}

var goldenPalette = [][3]int{
	{230, 40, 40}, {40, 210, 60}, {50, 70, 230}, {230, 200, 40},
	{40, 200, 220}, {220, 60, 210}, {150, 90, 40}, {90, 100, 110},
	{20, 140, 80}, {240, 140, 60}, {130, 200, 120}, {200, 150, 170},
}

var goldenPatternSpec = goldenPattern{Cols: 4, Rows: 3, Colors: goldenPalette}

// patternImage vẽ lưới ô màu trên ảnh đúng chiều theo EXIF.
func patternImage(w, h int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	p := goldenPatternSpec
	for y := range h {
		row := min(p.Rows-1, int((float64(y)+0.5)/float64(h)*float64(p.Rows)))
		for x := range w {
			col := min(p.Cols-1, int((float64(x)+0.5)/float64(w)*float64(p.Cols)))
			c := p.Colors[row*p.Cols+col]
			im.SetRGBA(x, y, color.RGBA{uint8(c[0]), uint8(c[1]), uint8(c[2]), 255})
		}
	}
	return im
}

// blockMargin là khoảng cách (pixel đúng chiều) từ một điểm tới mép ô gần nhất.
func blockMargin(x, y float64, w, h int) float64 {
	p := goldenPatternSpec
	bw := float64(w) / float64(p.Cols)
	bh := float64(h) / float64(p.Rows)
	mod := func(v, m float64) float64 {
		r := math.Mod(v, m)
		if r < 0 {
			r += m
		}
		return math.Min(r, m-r)
	}
	return math.Min(mod(x, bw), mod(y, bh))
}

// sensorJPEGForPattern dựng ảnh cảm biến sao cho sau khi xoay theo EXIF ra đúng
// ảnh đúng chiều patternImage(w,h), rồi mã hoá JPEG kèm thẻ hướng.
func sensorJPEGForPattern(t testing.TB, w, h, orientation int) ([]byte, int, int) {
	oriented := patternImage(w, h)
	srcW, srcH := w, h
	if orientation >= 5 {
		srcW, srcH = h, w
	}
	src := image.NewRGBA(image.Rect(0, 0, srcW, srcH))
	for sy := range srcH {
		for sx := range srcW {
			dx, dy := sx, sy
			switch orientation {
			case 2:
				dx = srcW - 1 - sx
			case 3:
				dx, dy = srcW-1-sx, srcH-1-sy
			case 4:
				dy = srcH - 1 - sy
			case 5:
				dx, dy = sy, sx
			case 6:
				dx, dy = srcH-1-sy, sx
			case 7:
				dx, dy = srcH-1-sy, srcW-1-sx
			case 8:
				dx, dy = sy, srcW-1-sx
			}
			src.Set(sx, sy, oriented.At(dx, dy))
		}
	}
	data := encodeJPEG(t, src)
	if orientation != 1 {
		data = insertSegments(data, exifSegment(binary.BigEndian, uint16(orientation)))
	}
	return data, srcW, srcH
}

func buildGolden(t testing.TB) goldenFile {
	specs := []struct {
		name string
		w, h int
		o    int
		crop geometry.Crop
	}{
		{"crop-nửa-trái", 240, 160, 1, geometry.Crop{X: 0, Y: 0, W: 0.5, H: 1}},
		{"cắt-nghiêng", 240, 160, 1, geometry.Crop{X: 0.15, Y: 0.15, W: 0.6, H: 0.7, Angle: 8}},
		{"vuông-45", 200, 200, 1, geometry.Crop{X: 0.2, Y: 0.2, W: 0.6, H: 0.6, Angle: -45}},
		{"nghiêng-âm", 240, 160, 1, geometry.Crop{X: 0.1, Y: 0.2, W: 0.7, H: 0.6, Angle: -12.5}},
		{"dọc-3-2", 180, 240, 1, geometry.Crop{X: 0.15, Y: 0.25, W: 0.7, H: 0.5, Angle: 3}},
		{"exif-6", 240, 160, 6, geometry.Crop{X: 0.1, Y: 0.1, W: 0.8, H: 0.8, Angle: 5}},
		{"exif-8", 240, 160, 8, geometry.Crop{X: 0.25, Y: 0.15, W: 0.5, H: 0.6, Angle: -7.5}},
		{"crop-nhỏ-xoay", 240, 160, 1, geometry.Crop{X: 0.4, Y: 0.4, W: 0.2, H: 0.2, Angle: 15}},
	}
	out := goldenFile{Pattern: goldenPatternSpec}
	for _, sp := range specs {
		jpegData, srcW, srcH := sensorJPEGForPattern(t, sp.w, sp.h, sp.o)
		crop := sp.crop.Clean()
		overrides := map[string]any{"crop": map[string]any{
			"x": crop.X, "y": crop.Y, "w": crop.W, "h": crop.H, "angle": crop.Angle,
		}}
		rendered, err := Render(context.Background(), jpegData, RenderOptions{Crop: crop, Quality: 100}, DefaultLimits())
		if err != nil {
			t.Fatalf("%s: %v", sp.name, err)
		}
		img, err := jpeg.Decode(bytes.NewReader(rendered.Data))
		if err != nil {
			t.Fatal(err)
		}
		view := geometry.NewView(srcW, srcH, sp.o, 0, crop)
		if view.OutW != rendered.Width || view.OutH != rendered.Height {
			t.Fatalf("%s: view %d×%d, xuất %d×%d", sp.name, view.OutW, view.OutH, rendered.Width, rendered.Height)
		}
		gc := goldenCase{
			Name: sp.name, SrcW: srcW, SrcH: srcH, Orientation: sp.o,
			Overrides: overrides, Crop: crop,
			OutW: view.OutW, OutH: view.OutH, FitW: view.FitW, FitH: view.FitH, Scale: view.Scale,
		}
		// Chọn điểm mẫu nằm giữa ô màu (tránh JPEG nhoè mép ô).
		const grid = 6
		for gy := 0; gy < grid; gy++ {
			for gx := 0; gx < grid; gx++ {
				if len(gc.Samples) >= 12 {
					break
				}
				ox := min(view.OutW-1, int((float64(gx)+0.5)/grid*float64(view.OutW)))
				oy := min(view.OutH-1, int((float64(gy)+0.5)/grid*float64(view.OutH)))
				dup := false
				for _, s := range gc.Samples {
					if s.OX == ox && s.OY == oy {
						dup = true
					}
				}
				if dup {
					continue
				}
				sx, sy := view.SourceAt(float64(ox)+0.5, float64(oy)+0.5)
				// Ảnh đầu ra được vẽ từ ảnh đúng chiều, nên khoảng cách tới mép ô
				// tính trên toạ độ đúng chiều.
				ou, ov := sensorIndexToOriented(sx, sy, srcW, srcH, sp.o)
				if blockMargin(ou+0.5, ov+0.5, sp.w, sp.h) < 7 {
					continue
				}
				r, g, b, _ := img.At(ox, oy).RGBA()
				gc.Samples = append(gc.Samples, goldenSample{
					OX: ox, OY: oy, SX: sx, SY: sy,
					RGB: [3]int{int(r >> 8), int(g >> 8), int(b >> 8)},
				})
			}
		}
		if len(gc.Samples) < 4 {
			t.Fatalf("%s: chỉ có %d điểm mẫu giữa ô", sp.name, len(gc.Samples))
		}
		out.Cases = append(out.Cases, gc)
	}
	return out
}

// orientationFixture là ảnh JPEG 40×20 bốn góc màu kèm EXIF orientation 6. Phía
// thiết bị dùng nó để khẳng định Skia tự xoay theo EXIF khi giải mã — cả hình học
// trên máy dựa vào giả định đó.
func orientationFixture(t testing.TB) []byte {
	R, G, B, W := color.RGBA{220, 30, 30, 255}, color.RGBA{30, 200, 30, 255}, color.RGBA{30, 30, 220, 255}, color.RGBA{230, 230, 230, 255}
	src := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			src.SetRGBA(x, y, [2][2]color.RGBA{{R, G}, {B, W}}[y/10][x/20])
		}
	}
	return insertSegments(encodeJPEG(t, src), exifSegment(binary.BigEndian, 6))
}

func TestOrientationFixtureUpToDate(t *testing.T) {
	path := filepath.Join("..", "imaging", "geometry", "testdata", "orient6.jpg")
	want := orientationFixture(t)
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, want, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (chạy: go test ./internal/export -run TestOrientationFixtureUpToDate -update)", err)
	}
	// Không so từng byte: bộ mã hoá JPEG của Go đổi vài đơn vị giữa các kiến trúc
	// (FMA), nên trên CI Linux ảnh có thể khác bản macOS dù nội dung như nhau.
	// Phần phải khớp là thẻ EXIF orientation và màu các góc sau khi giải mã.
	if !bytes.Equal(got, want) {
		if !bytes.Contains(got, exifSegment(binary.BigEndian, 6)) {
			t.Error("orient6.jpg thiếu EXIF orientation 6; chạy lại với -update")
		} else if d := maxPixelDiff(t, got, want); d > 4 {
			t.Errorf("orient6.jpg đã cũ: lệch tới %d mức 8-bit; chạy lại với -update", d)
		}
	}
}

func TestCropGolden(t *testing.T) {
	path := filepath.Join("..", "imaging", "geometry", "testdata", "crop-golden.json")
	got := buildGolden(t)
	data, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (chạy: go test ./internal/export -run TestCropGolden -update)", err)
	}
	// So theo giá trị kèm dung sai chứ không so từng byte: các hình thức biên
	// dịch và kiến trúc khác nhau (vd. -race, CI Linux amd64) bật/tắt FMA và làm
	// toạ độ lệch cỡ 1e-12, màu lệch một hai mức 8-bit; cả hai đều đúng.
	var have goldenFile
	if err := json.Unmarshal(want, &have); err != nil {
		t.Fatalf("crop-golden.json hỏng: %v", err)
	}
	if err := diffGolden(have, got); err != nil {
		t.Errorf("crop-golden.json đã cũ: %v (chạy: go test ./internal/export -run TestCropGolden -update)", err)
	}
}

func diffGolden(have, want goldenFile) error {
	if !reflect.DeepEqual(have.Pattern, want.Pattern) {
		return fmt.Errorf("pattern khác")
	}
	if len(have.Cases) != len(want.Cases) {
		return fmt.Errorf("%d ca, cần %d", len(have.Cases), len(want.Cases))
	}
	near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-6 }
	for i, h := range have.Cases {
		w := want.Cases[i]
		if h.Name != w.Name || h.SrcW != w.SrcW || h.SrcH != w.SrcH || h.Orientation != w.Orientation ||
			h.OutW != w.OutW || h.OutH != w.OutH || h.FitW != w.FitW || h.FitH != w.FitH ||
			!near(h.Scale, w.Scale) || h.Crop != w.Crop {
			return fmt.Errorf("ca %q khác", w.Name)
		}
		ho, _ := json.Marshal(h.Overrides)
		wo, _ := json.Marshal(w.Overrides)
		if !bytes.Equal(ho, wo) {
			return fmt.Errorf("ca %q: overrides khác", w.Name)
		}
		if len(h.Samples) != len(w.Samples) {
			return fmt.Errorf("ca %q: %d điểm mẫu, cần %d", w.Name, len(h.Samples), len(w.Samples))
		}
		for j, hs := range h.Samples {
			ws := w.Samples[j]
			if hs.OX != ws.OX || hs.OY != ws.OY || !near(hs.SX, ws.SX) || !near(hs.SY, ws.SY) ||
				!rgbNear(hs.RGB, ws.RGB, 3) {
				return fmt.Errorf("ca %q điểm mẫu %d khác: nhận %v, cần %v", w.Name, j, hs.RGB, ws.RGB)
			}
		}
	}
	return nil
}

// rgbNear cho phép lệch tối đa tol mức 8-bit trên từng kênh.
func rgbNear(a, b [3]int, tol int) bool {
	for i := range a {
		if d := a[i] - b[i]; d > tol || d < -tol {
			return false
		}
	}
	return true
}

// maxPixelDiff giải mã hai JPEG và trả lệch lớn nhất trên một kênh (thang 8-bit).
func maxPixelDiff(t testing.TB, a, b []byte) int {
	t.Helper()
	ia, err := jpeg.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatalf("giải mã ảnh mới: %v", err)
	}
	ib, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("giải mã ảnh đã lưu: %v", err)
	}
	if ia.Bounds() != ib.Bounds() {
		return math.MaxInt
	}
	worst := 0
	for y := ia.Bounds().Min.Y; y < ia.Bounds().Max.Y; y++ {
		for x := ia.Bounds().Min.X; x < ia.Bounds().Max.X; x++ {
			ra, ga, ba, _ := ia.At(x, y).RGBA()
			rb, gb, bb, _ := ib.At(x, y).RGBA()
			for _, d := range [3]int{int(ra>>8) - int(rb>>8), int(ga>>8) - int(gb>>8), int(ba>>8) - int(bb>>8)} {
				if d < 0 {
					d = -d
				}
				worst = max(worst, d)
			}
		}
	}
	return worst
}
