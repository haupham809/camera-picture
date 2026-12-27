package export

import (
	"bytes"
	"context"
	"image/color"
	"math"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
)

func TestToneCurveRenderIdentityExact(t *testing.T) {
	src := encodeJPEG(t, solid(48, 32, color.RGBA{110, 140, 180, 255}))
	base, err := Render(context.Background(), src, RenderOptions{Quality: 100}, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	identities := []map[string]any{
		{},
		{"toneCurve": [][2]float64{}},
		{"toneCurve": [][2]float64{{0, 0}, {1, 1}}},
		{"toneCurve": [][2]float64{{0, 0}, {0.5, 0.5}, {1, 1}}},
		{"toneCurveRed": [][2]float64{{0, 0}, {1, 1}}, "toneCurveBlue": [][2]float64{{0, 0}, {0.3, 0.3}, {1, 1}}},
	}
	for _, o := range identities {
		out, err := Render(context.Background(), src, RenderOptions{Adjust: adjust.FromOverrides(o), Quality: 100}, DefaultLimits())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(base.Data, out.Data) {
			t.Errorf("%v làm đổi ảnh xuất ra dù là đường thẳng", o)
		}
	}
	// Có chỉnh màu khác: thêm đường thẳng cũng không được đổi một byte.
	edited := map[string]any{"exposure": 0.5, "contrast": 0.2, "saturation": 0.1}
	withCurve := map[string]any{"exposure": 0.5, "contrast": 0.2, "saturation": 0.1, "toneCurve": [][2]float64{{0, 0}, {1, 1}}}
	a, err := Render(context.Background(), src, RenderOptions{Adjust: adjust.FromOverrides(edited), Quality: 100}, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(context.Background(), src, RenderOptions{Adjust: adjust.FromOverrides(withCurve), Quality: 100}, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Data, b.Data) {
		t.Error("đường thẳng cộng thêm đổi byte ảnh đã chỉnh")
	}
}

func TestGraderToneCurveMatchesReference(t *testing.T) {
	cube := testCube()
	for _, o := range []map[string]any{
		{"toneCurve": [][2]float64{{0, 0}, {0.25, 0.18}, {0.75, 0.84}, {1, 1}}, "amount": 0.6},
		{"toneCurveRed": [][2]float64{{0, 0.05}, {0.5, 0.65}, {1, 1}}, "toneCurveBlue": [][2]float64{{0, 0}, {1, 0.8}}},
		{"exposure": 0.3, "contrast": 0.2, "saturation": 0.1, "hslRedHue": 0.8, "amount": 0.5,
			"toneCurve":      [][2]float64{{0, 0.02}, {0.5, 0.6}, {1, 0.98}},
			"toneCurveGreen": [][2]float64{{0, 0}, {0.4, 0.55}, {1, 1}},
			"toneCurveBlue":  [][2]float64{{0, 0.04}, {0.7, 0.6}, {1, 1}}},
	} {
		a := adjust.FromOverrides(o)
		g := newGrader(RenderOptions{Adjust: a, LUT: cube})
		for r := 0; r < 256; r += 17 {
			for gr := 0; gr < 256; gr += 17 {
				for b := 0; b < 256; b += 17 {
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

func TestRenderToneCurveApplied(t *testing.T) {
	srcColor := color.RGBA{100, 150, 200, 255}
	src := encodeJPEG(t, solid(32, 32, srcColor))
	o := map[string]any{
		"toneCurve":      [][2]float64{{0, 0}, {0.5, 0.72}, {1, 1}},
		"toneCurveRed":   [][2]float64{{0, 0.05}, {1, 0.95}},
		"toneCurveGreen": [][2]float64{{0, 0}, {0.5, 0.4}, {1, 1}},
	}
	_, img := mustRender(t, src, RenderOptions{Adjust: adjust.FromOverrides(o), Quality: 100})
	a := adjust.FromOverrides(o)
	wantR, wantG, wantB := a.Apply(float64(srcColor.R)/255, float64(srcColor.G)/255, float64(srcColor.B)/255)
	gotR, gotG, gotB, _ := img.At(16, 16).RGBA()
	got := [3]uint32{gotR >> 8, gotG >> 8, gotB >> 8}
	want := [3]float64{wantR * 255, wantG * 255, wantB * 255}
	for ch := range 3 {
		if math.Abs(float64(got[ch])-want[ch]) > 6 {
			t.Errorf("ảnh xuất %v, muốn %.1f,%.1f,%.1f", got, want[0], want[1], want[2])
			break
		}
	}
	if !(Payload{Overrides: map[string]any{"toneCurve": [][2]float64{{0, 0}, {0.5, 0.7}, {1, 1}}}}).Changes() {
		t.Error("payload chỉ có đường cong phải cần dựng ảnh")
	}
}
