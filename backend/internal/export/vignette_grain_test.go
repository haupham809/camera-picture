package export

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/imaging/geometry"
)

func TestVignetteGrainZeroKeepsBytes(t *testing.T) {
	src := encodeJPEG(t, solid(64, 48, color.RGBA{150, 110, 80, 255}))
	base, _ := mustRender(t, src, RenderOptions{Quality: 92})
	for name, o := range map[string]map[string]any{
		"bảy khoá bằng 0": {
			"vignetteAmount": 0.0, "vignetteMidpoint": 0.0, "vignetteRoundness": 0.0, "vignetteFeather": 0.0,
			"grainAmount": 0.0, "grainSize": 0.0, "grainRoughness": 0.0,
		},
		"cường độ 0, tham số phụ khác 0": {
			"vignetteMidpoint": 1.0, "vignetteFeather": -1.0, "grainSize": 1.0, "grainRoughness": 1.0,
		},
	} {
		out, _ := mustRender(t, src, RenderOptions{Adjust: adjust.FromOverrides(o), ImageID: "img-1", Quality: 92})
		if !bytes.Equal(out.Data, base.Data) {
			t.Errorf("%s: ảnh phải giống từng byte với lúc chưa chỉnh", name)
		}
	}
	// Ảnh chỉ đổi amount LUT / chỉnh màu cũ vẫn không bị hạt.
	if !adjust.FromOverrides(map[string]any{"vignetteMidpoint": 1.0, "grainSize": 1.0}).IsNeutral() {
		t.Error("tham số phụ khi cường độ 0 phải là trung tính")
	}
}

func lumaAt(c color.Color) float64 {
	r, g, b, _ := c.RGBA()
	return (0.2126*float64(r>>8) + 0.7152*float64(g>>8) + 0.0722*float64(b>>8))
}

// Tối góc phải bám khung SAU khi cắt: tâm ảnh xuất là tâm khung cắt, không phải
// tâm ảnh gốc.
func TestVignetteFollowsCropFrame(t *testing.T) {
	src := encodeJPEG(t, solid(200, 100, color.RGBA{170, 170, 170, 255}))
	crop := geometry.Crop{X: 0.5, Y: 0, W: 0.5, H: 1}
	plain, _ := mustRender(t, src, RenderOptions{Crop: crop, Quality: 95})
	a := adjust.FromOverrides(map[string]any{"vignetteAmount": 0.85})
	out, img := mustRender(t, src, RenderOptions{Crop: crop, Adjust: a, ImageID: "img-crop", Quality: 95})
	if out.Width != 100 || out.Height != 100 {
		t.Fatalf("khung xuất %d×%d, muốn 100×100", out.Width, out.Height)
	}
	plainDecoded, err := jpeg.Decode(bytes.NewReader(plain.Data))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	center := lumaAt(img.At(b.Min.X+50, b.Min.Y+50))
	baseCenter := lumaAt(plainDecoded.At(50, 50))
	if math.Abs(center-baseCenter) > 4 {
		t.Errorf("tâm khung cắt bị tối: %.1f, không tối %.1f", center, baseCenter)
	}
	// Bốn góc của khung cắt tối như nhau và tối hơn tâm rõ rệt.
	corners := []image.Point{{X: 2, Y: 2}, {X: 97, Y: 2}, {X: 2, Y: 97}, {X: 97, Y: 97}}
	for _, p := range corners {
		if l := lumaAt(img.At(b.Min.X+p.X, b.Min.Y+p.Y)); l > center-25 {
			t.Errorf("góc %v không tối hơn tâm: %.1f so với %.1f", p, l, center)
		}
	}
	l0, r0 := lumaAt(img.At(2, 2)), lumaAt(img.At(97, 2))
	if math.Abs(l0-r0) > 6 {
		t.Errorf("tối góc không đối xứng trái/phải: %.1f vs %.1f", l0, r0)
	}
}

func TestGrainDeterministicPerImage(t *testing.T) {
	src := encodeJPEG(t, solid(96, 64, color.RGBA{140, 140, 140, 255}))
	a := adjust.FromOverrides(map[string]any{"grainAmount": 0.8, "grainSize": 0.2, "grainRoughness": 0.3})
	opt := RenderOptions{Adjust: a, ImageID: "a1b2c3d4", Quality: 95}
	first, _ := mustRender(t, src, opt)
	again, _ := mustRender(t, src, opt)
	if !bytes.Equal(first.Data, again.Data) {
		t.Fatal("xuất lại cùng ảnh phải ra đúng từng byte")
	}
	other, _ := mustRender(t, src, RenderOptions{Adjust: a, ImageID: "id-khac", Quality: 95})
	if bytes.Equal(first.Data, other.Data) {
		t.Fatal("ảnh khác phải có mẫu hạt khác")
	}
	// Hạt có làm đổi pixel so với không hạt, nhưng đen tuyệt đối vẫn đen.
	plain, _ := mustRender(t, src, RenderOptions{Quality: 95})
	if bytes.Equal(first.Data, plain.Data) {
		t.Fatal("bật hạt mà ảnh không đổi")
	}
	black := encodeJPEG(t, solid(64, 48, color.RGBA{0, 0, 0, 255}))
	_, bimg := mustRender(t, black, RenderOptions{
		Adjust: adjust.FromOverrides(map[string]any{"grainAmount": 1.0}), ImageID: "b", Quality: 95,
	})
	bb := bimg.Bounds()
	for y := bb.Min.Y; y < bb.Max.Y; y++ {
		for x := bb.Min.X; x < bb.Max.X; x++ {
			if l := lumaAt(bimg.At(x, y)); l > 3 {
				t.Fatalf("hạt làm đen tuyệt đối sáng lên ở (%d,%d): %.1f", x, y, l)
			}
		}
	}
}

// Đường kết xuất thật phải cho cùng công thức với bản tham chiếu: tối góc và hạt
// được áp lên pixel nhìn thấy sau khi nén JPEG (dung sai vài mức 8-bit vì JPEG).
func TestExportPipelineMatchesSpatialFormula(t *testing.T) {
	src := encodeJPEG(t, solid(100, 80, color.RGBA{153, 153, 153, 255}))
	a := adjust.FromOverrides(map[string]any{
		"vignetteAmount": 0.6, "grainAmount": 0.5, "grainSize": 0.2, "grainRoughness": 0.1,
	})
	const imageID = "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d"
	_, img := mustRender(t, src, RenderOptions{Adjust: a, ImageID: imageID, Quality: 100})
	seed := adjust.SeedFromImageID(imageID)
	maxDiff := 0
	for _, p := range [][2]int{{0, 0}, {99, 0}, {0, 79}, {99, 79}, {50, 40}, {25, 20}, {73, 61}} {
		r, g, b := a.ApplyVignetteGrainAtPixel(153.0/255, 153.0/255, 153.0/255, seed, p[0], p[1], 100, 80)
		want := [3]uint8{quantize8(r), quantize8(g), quantize8(b)}
		got := img.At(p[0], p[1])
		gr, gg, gb, _ := got.RGBA()
		got8 := [3]int{int(gr >> 8), int(gg >> 8), int(gb >> 8)}
		for ch := range 3 {
			if d := absInt(got8[ch] - int(want[ch])); d > maxDiff {
				maxDiff = d
			}
		}
	}
	// JPEG chất lượng 100 + làm tròn 8-bit trước bước pha: vài mức là giới hạn thực tế.
	if maxDiff > 4 {
		t.Errorf("ảnh xuất lệch công thức tới %d mức 8-bit", maxDiff)
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Renderer phải chuyển ImageID vào Render để seed hạt khớp bản xem trước trên máy.
func TestRendererPassesImageID(t *testing.T) {
	src := encodeJPEG(t, solid(64, 48, color.RGBA{120, 100, 90, 255}))
	p := Payload{
		Overrides: map[string]any{"grainAmount": 0.6},
		Quality:   92,
		ImageID:   "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d",
	}
	objs := memObjects{"src.jpg": src}
	viaRenderer, err := (Renderer{Objects: objs, Limits: DefaultLimits()}).Render(
		context.Background(), "u1", "src.jpg", p)
	if err != nil {
		t.Fatal(err)
	}
	direct, _ := mustRender(t, src, RenderOptions{
		Adjust:  adjust.FromOverrides(p.Overrides),
		ImageID: p.ImageID,
		Quality: 92,
	})
	if !bytes.Equal(viaRenderer.Data, direct.Data) {
		t.Fatal("Renderer không truyền ImageID xuống bước kết xuất")
	}
}
