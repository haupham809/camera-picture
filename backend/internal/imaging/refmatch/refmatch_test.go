package refmatch

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"os"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/lut"
	"github.com/hauph/camera/backend/internal/preset"
)

var update = flag.Bool("update", false, "ghi lại testdata/golden.json")

func clampF(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func rgb8(v float64) uint8 { return uint8(math.Round(clampF(v) * 255)) }

// synthPair sinh hai ảnh cùng khung cảnh nhưng ảnh tham chiếu đã qua một chỉnh
// màu toàn cục (lạnh hơn, sáng hơn, tương phản hơn). Đủ màu và đủ kết cấu để
// không bị coi là ảnh trơn.
func synthPair(w, h int) (src, ref *image.NRGBA) {
	src = image.NewNRGBA(image.Rect(0, 0, w, h))
	ref = image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			u := float64(x) / float64(w-1)
			v := float64(y) / float64(h-1)
			wave := 0.5 + 0.25*math.Sin(u*9+v*4) + 0.15*math.Cos(v*11-u*3)
			r := 0.12 + 0.62*u + 0.12*wave
			g := 0.10 + 0.55*v + 0.10*wave
			b := 0.18 + 0.35*(1-u)*v + 0.18*wave
			// Vài mảng màu để phủ gamut rộng hơn một gradient tuyến tính.
			if (x/17+y/13)%7 == 0 {
				r = clampF(r + 0.12)
				b = clampF(b - 0.08)
			}
			so := src.PixOffset(x, y)
			src.Pix[so+0], src.Pix[so+1], src.Pix[so+2], src.Pix[so+3] = rgb8(r), rgb8(g), rgb8(b), 255

			// Chỉnh mẫu: lạnh hơn (giảm đỏ, tăng lam) và sáng nhẹ vùng lam.
			lr := 0.86 * r
			lg := 0.98 * g
			lb := 1.05*b + 0.06
			ro := ref.PixOffset(x, y)
			ref.Pix[ro+0], ref.Pix[ro+1], ref.Pix[ro+2], ref.Pix[ro+3] = rgb8(lr), rgb8(lg), rgb8(lb), 255
		}
	}
	return src, ref
}

func noiseImage(w, h int, seed int64) *image.NRGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		o := i * 4
		img.Pix[o+0] = uint8(rng.Intn(256))
		img.Pix[o+1] = uint8(rng.Intn(256))
		img.Pix[o+2] = uint8(rng.Intn(256))
		img.Pix[o+3] = 255
	}
	return img
}

func solidImage(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w*h; i++ {
		copy(img.Pix[i*4:i*4+4], []uint8{c.R, c.G, c.B, c.A})
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestStrengthZeroIsBitExactIdentity(t *testing.T) {
	src, ref := synthPair(96, 72)
	c, m, err := Match(src, ref, 0)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	const d = float64(LUTSize - 1)
	for b := 0; b < LUTSize; b++ {
		for g := 0; g < LUTSize; g++ {
			for r := 0; r < LUTSize; r++ {
				got := c.At(r, g, b)
				want := lut.RGB{R: float32(float64(r) / d), G: float32(float64(g) / d), B: float32(float64(b) / d)}
				if got != want {
					t.Fatalf("entry (%d,%d,%d) = %+v, muốn %+v", r, g, b, got, want)
				}
			}
		}
	}
	if m.Before != m.After || m.Reduced != 0 {
		t.Errorf("cường độ 0 phải không đổi màu: %+v", m)
	}
	// Áp qua đúng đường của server: pixel đi ra phải giống từng byte.
	got := lut.Apply(src, c, 1)
	if !bytes.Equal(got.Pix, src.Pix) {
		t.Fatal("cường độ 0: ảnh đi qua LUT bị đổi bit")
	}
	// Hald cũng phải là ảnh danh tính.
	hald := c.ToHald()
	if err := lut.ValidateHald(hald); err != nil {
		t.Fatal(err)
	}
	for _, v := range []float32{0, 0.1, 0.25, 0.5, 0.73, 0.9, 1} {
		got := lut.SampleHald(hald, v, v, v)
		if math.Abs(float64(got.R-v)) > 1.5/255 {
			t.Fatalf("hald tập trung identity lệch tại %v: %+v", v, got)
		}
	}
}

func TestDeterministicGolden(t *testing.T) {
	type goldenCase struct {
		Name     string  `json:"name"`
		Kind     string  `json:"kind"`
		Width    int     `json:"width"`
		Height   int     `json:"height"`
		Seed     int64   `json:"seed,omitempty"`
		Strength float64 `json:"strength"`
		SHA256   string  `json:"sha256"`
		Before   float64 `json:"before"`
		After    float64 `json:"after"`
	}
	type goldenFile struct {
		Note  string       `json:"note"`
		Cases []goldenCase `json:"cases"`
	}
	inputs := []goldenCase{
		{Name: "gradient 96x72 strength 0.85", Kind: "gradient", Width: 96, Height: 72, Strength: 0.85},
		{Name: "gradient 64x64 strength 0.35", Kind: "gradient", Width: 64, Height: 64, Strength: 0.35},
		{Name: "noise 48x40 strength 0.7", Kind: "noise", Width: 48, Height: 40, Seed: 7, Strength: 0.7},
		{Name: "gradient 64x64 strength 0", Kind: "gradient", Width: 64, Height: 64, Strength: 0},
	}
	compute := func(c goldenCase) goldenCase {
		var src, ref *image.NRGBA
		if c.Kind == "noise" {
			src, ref = noiseImage(c.Width, c.Height, c.Seed), noiseImage(c.Width, c.Height, c.Seed+1)
		} else {
			src, ref = synthPair(c.Width, c.Height)
		}
		cube, m, err := Match(src, ref, c.Strength)
		if err != nil {
			t.Fatalf("%s: Match: %v", c.Name, err)
		}
		text := EncodeCube(cube)
		sum := sha256.Sum256([]byte(text))
		c.SHA256 = hex.EncodeToString(sum[:])
		c.Before = math.Round(m.Before*1e6) / 1e6
		c.After = math.Round(m.After*1e6) / 1e6
		return c
	}
	const path = "testdata/golden.json"
	if *update {
		f := goldenFile{Note: "Sinh bởi go test ./internal/imaging/refmatch -update. Đừng sửa tay."}
		for _, in := range inputs {
			f.Cases = append(f.Cases, compute(in))
		}
		raw, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("đọc golden: %v (chạy lại với -update)", err)
	}
	var f goldenFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Cases) != len(inputs) {
		t.Fatalf("golden có %d ca, cần %d — chạy lại với -update", len(f.Cases), len(inputs))
	}
	for i, want := range inputs {
		got := compute(want)
		if f.Cases[i] != got {
			t.Errorf("%s: golden %+v nay %+v — nếu công thức đổi có chủ đích thì chạy lại -update và sửa docs/reference-look.md",
				want.Name, f.Cases[i], got)
		}
	}
	// Cùng đầu vào gọi hai lần phải ra cùng chuỗi byte.
	src, ref := synthPair(80, 60)
	c1, _, err1 := Match(src, ref, 0.6)
	c2, _, err2 := Match(src, ref, 0.6)
	if err1 != nil || err2 != nil || EncodeCube(c1) != EncodeCube(c2) {
		t.Fatal("cùng đầu vào nhưng LUT khác nhau")
	}
}

func TestNeutralGrayStaysNeutral(t *testing.T) {
	src, _ := synthPair(96, 72)
	src = copyWithGrayRamp(src)
	// Ảnh mẫu ngả màu mạnh (ấm và hồng) để chắc xám nguồn không bị nhuộm theo.
	ref := image.NewNRGBA(src.Rect)
	for y := 0; y < src.Rect.Dy(); y++ {
		for x := 0; x < src.Rect.Dx(); x++ {
			o := src.PixOffset(x, y)
			r, g, b := float64(src.Pix[o])/255, float64(src.Pix[o+1])/255, float64(src.Pix[o+2])/255
			ro := ref.PixOffset(x, y)
			ref.Pix[ro+0] = rgb8(1.1*r + 0.10)
			ref.Pix[ro+1] = rgb8(0.95 * g)
			ref.Pix[ro+2] = rgb8(0.75*b - 0.05)
			ref.Pix[ro+3] = 255
		}
	}
	c, _, err := Match(src, ref, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Điểm lưới đúng xám phải ra kênh bằng nhau đúng bit (không nhiễm sắc).
	for i := 0; i < LUTSize; i++ {
		v := c.At(i, i, i)
		spread := math.Max(math.Abs(float64(v.R-v.G)), math.Abs(float64(v.G-v.B)))
		if spread > 1e-5 {
			t.Fatalf("lưới xám %d nhuộm sắc: %+v", i, v)
		}
	}
	// Xám bất kỳ sau nội suy trilinear lệch kênh không quá 2 mức 8-bit.
	for _, v := range []float32{0.08, 0.2, 0.37, 0.5, 0.64, 0.81, 0.93} {
		out := c.Sample(v, v, v)
		spread := math.Max(math.Abs(float64(out.R-out.G)), math.Abs(float64(out.G-out.B)))
		if spread > 2.0/255 {
			t.Errorf("xám %.2f lệch kênh %.4f (%.2f mức)", v, spread, spread*255)
		}
	}
	// Điểm xám trong ảnh dùng LUT: cũng không ca màu rõ.
	gray := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := 0; i < 16*16; i++ {
		g := uint8(20 + i*215/(16*16))
		copy(gray.Pix[i*4:i*4+4], []uint8{g, g, g, 255})
	}
	applied := lut.Apply(gray, c, 1)
	var worst int
	for i := 0; i < 16*16; i++ {
		o := i * 4
		d1 := int(applied.Pix[o]) - int(applied.Pix[o+1])
		d2 := int(applied.Pix[o+1]) - int(applied.Pix[o+2])
		if d1 < 0 {
			d1 = -d1
		}
		if d2 < 0 {
			d2 = -d2
		}
		if d1 > worst {
			worst = d1
		}
		if d2 > worst {
			worst = d2
		}
	}
	if worst > 2 {
		t.Errorf("xám sau LUT lệch kênh tối đa %d mức 8-bit", worst)
	}
}

// copyWithGrayRamp vẽ một dải xám dọc lên cạnh phải ảnh để chắc có đủ điểm xám.
func copyWithGrayRamp(img *image.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(img.Rect)
	copy(out.Pix, img.Pix)
	w := img.Rect.Dx()
	for y := 0; y < img.Rect.Dy(); y++ {
		v := rgb8(float64(y) / float64(img.Rect.Dy()-1))
		for x := w - 12; x < w; x++ {
			o := out.PixOffset(x, y)
			out.Pix[o], out.Pix[o+1], out.Pix[o+2], out.Pix[o+3] = v, v, v, 255
		}
	}
	return out
}

func TestDistanceReducesOnSynthetic(t *testing.T) {
	src, ref := synthPair(120, 90)
	// Đổi ảnh tham chiếu sang xanh/lạnh hẳn để chắc hướng chỉnh khác rõ.
	ref2 := image.NewNRGBA(ref.Rect)
	for i := 0; i < len(ref.Pix); i += 4 {
		r, g, b := float64(ref.Pix[i])/255, float64(ref.Pix[i+1])/255, float64(ref.Pix[i+2])/255
		ref2.Pix[i+0] = rgb8(0.86 * r)
		ref2.Pix[i+1] = rgb8(0.98 * g)
		ref2.Pix[i+2] = rgb8(1.06*b + 0.05)
		ref2.Pix[i+3] = 255
	}
	c, m, err := Match(src, ref2, 0.9)
	if err != nil {
		t.Fatal(err)
	}
	if !(m.Before > 0.005) {
		t.Fatalf("khoảng cách trước quá nhỏ: %+v", m)
	}
	if !(m.After < m.Before*0.75) {
		t.Errorf("phân bố màu không được kéo gần mẫu: trước %.4f sau %.4f", m.Before, m.After)
	}
	if m.Reduced <= 0 {
		t.Errorf("Reduced = %v", m.Reduced)
	}
	// Kiểm độc lập bằng trung bình OKLab: sau LUT phải gần trung bình mẫu hơn.
	meanSrc, meanRef := meanLab(src), meanLab(ref2)
	applied := lut.Apply(src, c, 1)
	meanAfter := meanLab(applied)
	dist := func(a, b [3]float64) float64 {
		return math.Sqrt((a[0]-b[0])*(a[0]-b[0]) + (a[1]-b[1])*(a[1]-b[1]) + (a[2]-b[2])*(a[2]-b[2]))
	}
	if !(dist(meanAfter, meanRef) < dist(meanSrc, meanRef)) {
		t.Errorf("trung bình màu không tiến gần mẫu: trước %.4f sau %.4f",
			dist(meanSrc, meanRef), dist(meanAfter, meanRef))
	}
	// LUT phải ổn định: đổi ảnh nguồn một chút không làm nhảy màu kỳ dị.
	for _, p := range []struct{ r, g, b float32 }{{0.2, 0.2, 0.2}, {0.5, 0.5, 0.5}, {0.8, 0.7, 0.6}, {0.1, 0.8, 0.2}} {
		v := c.Sample(p.r, p.g, p.b)
		for _, ch := range []float32{v.R, v.G, v.B} {
			if math.IsNaN(float64(ch)) || ch < 0 || ch > 1 {
				t.Fatalf("LUT ra giá trị ngoài [0,1] tại %+v: %+v", p, v)
			}
		}
	}
}

func meanLab(img image.Image) [3]float64 {
	b := img.Bounds()
	var s [3]float64
	n := 0
	step := 1
	if b.Dx()*b.Dy() > 20000 {
		step = (b.Dx()*b.Dy() + 19999) / 20000
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if (y*b.Dx()+x)%step != 0 {
				continue
			}
			r, g, bl, _ := img.At(x, y).RGBA()
			L, a, bb := srgbToOKLab(float64(r)/65535, float64(g)/65535, float64(bl)/65535)
			s[0], s[1], s[2] = s[0]+L, s[1]+a, s[2]+bb
			n++
		}
	}
	return [3]float64{s[0] / float64(n), s[1] / float64(n), s[2] / float64(n)}
}

func TestLUTCompatibleWithPipeline(t *testing.T) {
	src, ref := synthPair(96, 72)
	cube, _, err := Match(src, ref, 0.85)
	if err != nil {
		t.Fatal(err)
	}
	text := EncodeCube(cube)
	if !strings.Contains(text, "LUT_3D_SIZE 33") || strings.Contains(text, "-0.000000") {
		t.Fatalf("định dạng .cube bất thường:\n%s", text[:min(200, len(text))])
	}
	parsed, err := lut.ParseCube(strings.NewReader(text))
	if err != nil {
		t.Fatalf("ParseCube: %v", err)
	}
	if parsed.Size != LUTSize || len(parsed.Data) != LUTSize*LUTSize*LUTSize {
		t.Fatalf("LUT sai cỡ: %d, %d", parsed.Size, len(parsed.Data))
	}
	// Đi qua đúng store preset hiện có (convert sang hald PNG) phải thành công.
	if _, err := preset.Convert(text); err != nil {
		t.Fatalf("preset.Convert: %v", err)
	}
	hald := parsed.ToHald()
	for _, p := range []struct{ r, g, b float32 }{{0.2, 0.2, 0.2}, {0.6, 0.5, 0.4}, {0.9, 0.2, 0.3}, {0.3, 0.7, 0.8}} {
		server := parsed.Sample(p.r, p.g, p.b)
		device := lut.SampleHald(hald, p.r, p.g, p.b)
		for _, d := range []float32{abs32(server.R - device.R), abs32(server.G - device.G), abs32(server.B - device.B)} {
			if d > 1.0/255 {
				t.Errorf("thiết bị/server lệch %.4f tại %+v", d, p)
			}
		}
	}
	// Áp thử điểm màu rất ấm: ảnh mẫu lạnh hơn nên LUT phải hạ đỏ và nâng lam.
	warm := lut.RGB{R: 0.75, G: 0.55, B: 0.35}
	out := parsed.Sample(warm.R, warm.G, warm.B)
	if !(out.B > warm.B && out.R < warm.R) {
		t.Errorf("LUT không kéo màu ấm về lạnh như mẫu: %+v -> %+v", warm, out)
	}
	applied := lut.Apply(src, parsed, 1)
	if bytes.Equal(applied.Pix, src.Pix) {
		t.Error("ảnh sau LUT không đổi gì")
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestRejectsBadInput(t *testing.T) {
	src, ref := synthPair(64, 64)
	for _, s := range []float64{math.NaN(), -0.01, 1.01, math.Inf(1)} {
		if _, _, err := Match(src, ref, s); !errors.Is(err, ErrInvalidStrength) {
			t.Errorf("strength %v: %v, muốn ErrInvalidStrength", s, err)
		}
	}
	if _, _, err := Match(solidImage(64, 64, color.NRGBA{120, 80, 200, 255}), ref, 0.8); !errors.Is(err, ErrFlat) {
		t.Errorf("ảnh nguồn trơn: %v, muốn ErrFlat", err)
	}
	if _, _, err := Match(src, solidImage(64, 64, color.NRGBA{20, 20, 20, 255}), 0.8); !errors.Is(err, ErrFlat) {
		t.Errorf("ảnh mẫu trơn: %v, muốn ErrFlat", err)
	}
	tiny := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for i := range tiny.Pix {
		tiny.Pix[i] = uint8(i)
	}
	if _, _, err := Match(tiny, ref, 0.8); !errors.Is(err, ErrTooSmall) {
		t.Errorf("ảnh nhỏ: %v, muốn ErrTooSmall", err)
	}
	// Decode: byte rác, PNG hỏng, quá dung lượng.
	if _, err := Decode([]byte("không phải ảnh")); !errors.Is(err, ErrUnsupported) {
		t.Errorf("byte rác: %v", err)
	}
	good := encodePNG(t, src)
	if _, err := Decode(good[:len(good)/2]); !errors.Is(err, ErrUnsupported) {
		t.Errorf("PNG hỏng: %v", err)
	}
	big := make([]byte, MaxBytes+1)
	copy(big, good)
	if _, err := Decode(big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("quá dung lượng: %v", err)
	}
	if _, _, err := MatchBytes(good, []byte("rác"), 0.5); !errors.Is(err, ErrUnsupported) {
		t.Errorf("MatchBytes rác: %v", err)
	}
	// Ảnh nhiễu và ảnh màu trơn (có chút biến thiên) vẫn xử lý được.
	noisy := noiseImage(64, 64, 3)
	c, m, err := Match(noisy, ref, 0.6)
	if err != nil {
		t.Fatalf("ảnh nhiễu: %v", err)
	}
	if c.Size != LUTSize || math.IsNaN(m.After) || math.IsInf(m.After, 0) {
		t.Errorf("ảnh nhiễu cho kết quả xấu: %+v", m)
	}
	// PNG có alpha: composite lên trắng, không treo, không ra NaN.
	alpha := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for i := 0; i < 48*48; i++ {
		alpha.Pix[i*4+0] = uint8(i % 256)
		alpha.Pix[i*4+1] = uint8((i * 7) % 256)
		alpha.Pix[i*4+2] = uint8((i * 13) % 256)
		alpha.Pix[i*4+3] = uint8((i * 3) % 256)
	}
	ab := encodePNG(t, alpha)
	rb := encodeJPEG(t, ref)
	if _, _, err := MatchBytes(ab, rb, 0.5); err != nil {
		t.Fatalf("PNG alpha + JPEG: %v", err)
	}
}
