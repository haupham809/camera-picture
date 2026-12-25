package culling

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// scene dựng một "bức ảnh" tổng hợp: các hình chữ nhật chồng nhau với kích thước
// ngẫu nhiên. Có cạnh ở nhiều cỡ như ảnh thật, và xác định theo seed.
func scene(w, h int, seed uint64, lo, hi float64) gray {
	r := rand.New(rand.NewPCG(seed, 7))
	g := gray{w, h, make([]float32, w*h)}
	for i := range g.pix {
		g.pix[i] = float32((lo + hi) / 2)
	}
	for range 150 {
		rw, rh := 10+r.IntN(w/4), 10+r.IntN(h/4)
		x0, y0 := r.IntN(w)-rw/2, r.IntN(h)-rh/2
		v := float32(lo + r.Float64()*(hi-lo))
		for y := max(0, y0); y < min(h, y0+rh); y++ {
			for x := max(0, x0); x < min(w, x0+rw); x++ {
				g.pix[y*w+x] = v
			}
		}
	}
	return g
}

func addNoise(g gray, sigma float64, seed uint64) gray {
	r := rand.New(rand.NewPCG(seed, 9))
	out := gray{g.w, g.h, make([]float32, len(g.pix))}
	for i, v := range g.pix {
		out.pix[i] = v + float32(r.NormFloat64()*sigma)
	}
	return out
}

func toImage(g gray) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, g.w, g.h))
	for i, v := range g.pix {
		img.Pix[i] = uint8(min(max(v+0.5, 0), 255))
	}
	return img
}

func encode(t testing.TB, g gray) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, toImage(g), &jpeg.Options{Quality: 88}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func analyzed(t testing.TB, g gray) Metrics {
	t.Helper()
	m, err := Analyze(context.Background(), bytes.NewReader(encode(t, g)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// shift dịch khung hình sang ngang, như tay máy hơi rung giữa hai phát trong một loạt.
func shift(g gray, dx int) gray {
	out := gray{g.w, g.h, make([]float32, len(g.pix))}
	for y := range g.h {
		for x := range g.w {
			out.pix[y*g.w+x] = g.pix[y*g.w+min(x+dx, g.w-1)]
		}
	}
	return out
}

func scaled(g gray, gain, offset float32) gray {
	out := gray{g.w, g.h, make([]float32, len(g.pix))}
	for i, v := range g.pix {
		out.pix[i] = min(max(v*gain+offset, 0), 255)
	}
	return out
}

func has(m Metrics, f Flag) bool { return slices.Contains(Flags(m), f) }

func TestSharpnessFallsAsKnownBlurGrows(t *testing.T) {
	for _, tc := range []struct {
		name   string
		lo, hi float64
		noise  float64
	}{
		{"tương phản cao", 20, 235, 0},
		{"thiếu tương phản", 20, 60, 0},
		{"nhiễu mạnh", 20, 235, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			base := scene(1100, 733, 1, tc.lo, tc.hi)
			prev := 2.0
			for _, sigma := range []float64{0, 1, 2, 4} {
				g := base
				if sigma > 0 {
					g = blur(g, sigma)
				}
				m := analyzed(t, addNoise(g, tc.noise, 3))
				if m.Sharpness >= prev-0.05 {
					t.Errorf("sigma %v: độ nét %.2f không giảm rõ so với %.2f", sigma, m.Sharpness, prev)
				}
				prev = m.Sharpness
				if sigma <= 1 && has(m, FlagBlurry) {
					t.Errorf("sigma %v bị gắn cờ mờ (%.2f)", sigma, m.Sharpness)
				}
				if sigma == 4 && tc.noise == 0 && !has(m, FlagBlurry) {
					t.Errorf("sigma %v không bị gắn cờ mờ (%.2f)", sigma, m.Sharpness)
				}
			}
		})
	}
}

// Lý do tồn tại của việc đo theo vùng: chân dung xoá phông không phải ảnh mờ.
func TestSharpSubjectOnBokehIsNotBlurry(t *testing.T) {
	t.Parallel()
	const w, h = 1600, 1066
	sharp := scene(w, h, 1, 20, 235)
	g := blur(scene(w, h, 2, 20, 235), 12)
	soft := blur(sharp, 5)
	missed := gray{w, h, slices.Clone(g.pix)}
	// Chủ thể chiếm khoảng 6% khung hình.
	for y := 380; y < 700; y++ {
		for x := 640; x < 960; x++ {
			g.pix[y*w+x] = sharp.pix[y*w+x]
			missed.pix[y*w+x] = soft.pix[y*w+x]
		}
	}
	if m := analyzed(t, g); has(m, FlagBlurry) || m.Sharpness < 0.7 {
		t.Errorf("chủ thể nét trên nền mờ: %+v", m)
	}
	// Đối chứng: cùng bố cục nhưng chủ thể cũng mờ.
	if m := analyzed(t, blur(missed, 3)); !has(m, FlagBlurry) {
		t.Errorf("chủ thể mờ trên nền mờ không bị phát hiện: %+v", m)
	}
}

func TestFlatFrameIsNotCalledBlurry(t *testing.T) {
	g := scene(1200, 800, 1, 120, 120)
	if m := analyzed(t, g); m.HasDetail || has(m, FlagBlurry) {
		t.Errorf("khung hình phẳng: %+v %v", m, Flags(m))
	}
}

// Ảnh tối nhiễu tới mức không đo được: không biết thì không kết luận.
func TestNoiseOverDetailIsNotCalledBlurry(t *testing.T) {
	m := analyzed(t, addNoise(scene(1600, 1066, 1, 20, 60), 12, 1))
	if has(m, FlagBlurry) {
		t.Errorf("%+v", m)
	}
}

// Cùng một ảnh ở hai kích thước preview phải cho điểm gần nhau, nếu không ảnh nào có
// preview nhỏ hơn sẽ luôn thắng.
func TestSharpnessComparableAcrossPreviewSizes(t *testing.T) {
	t.Parallel()
	soft := blur(scene(1600, 1066, 1, 20, 235), 4)
	small, _ := downscaleLuma(toImage(soft), 1000)
	a, b := analyzed(t, soft).Sharpness, analyzed(t, small).Sharpness
	if d := a - b; d > 0.12 || d < -0.12 {
		t.Errorf("1600px: %.2f, 1000px: %.2f", a, b)
	}
}

func TestExposure(t *testing.T) {
	const w, h = 1000, 600
	base := scene(w, h, 1, 40, 200)
	half := func(v float32) gray { // nửa trái là màu v
		g := gray{w, h, slices.Clone(base.pix)}
		for i := range g.pix {
			if i%w < w/2 {
				g.pix[i] = v
			}
		}
		return g
	}
	if m := analyzed(t, base); len(Flags(m)) != 0 || m.Mean < 0.3 || m.Mean > 0.7 {
		t.Errorf("phơi sáng đúng: %+v %v", m, Flags(m))
	}
	m := analyzed(t, half(255))
	if m.ClippedHighlights < 0.48 || m.ClippedHighlights > 0.52 || !has(m, FlagOverexposed) {
		t.Errorf("cháy nửa khung: %+v", m)
	}
	m = analyzed(t, scaled(base, 0.2, 0))
	if !has(m, FlagUnderexposed) || has(m, FlagBlurry) {
		t.Errorf("thiếu sáng nhưng nét: %+v %v", m, Flags(m))
	}
	// Nền đen có chủ ý, chủ thể vẫn sáng: không phải ảnh thiếu sáng.
	m = analyzed(t, half(0))
	if m.ClippedShadows < 0.48 || has(m, FlagUnderexposed) {
		t.Errorf("chân dung nền đen: %+v %v", m, Flags(m))
	}
}

func TestPerceptualHash(t *testing.T) {
	t.Parallel()
	base := scene(800, 533, 1, 60, 180)
	h := analyzed(t, base).Hash
	for name, g := range map[string]gray{
		"rung tay":   shift(base, 10),
		"sáng hơn":   scaled(base, 1.2, 10),
		"mờ hơn":     blur(base, 2.5),
		"nhỏ hơn":    func() gray { s, _ := downscaleLuma(toImage(base), 450); return s }(),
		"nhiễu thêm": addNoise(base, 6, 1),
	} {
		if d := hashDistance(h, analyzed(t, g).Hash); d > 10 {
			t.Errorf("%s: khoảng cách %d", name, d)
		}
	}
	for seed := uint64(2); seed < 8; seed++ {
		if d := hashDistance(h, analyzed(t, scene(800, 533, seed, 60, 180)).Hash); d < 20 {
			t.Errorf("cảnh khác %d: khoảng cách chỉ %d", seed, d)
		}
	}
}

// Ảnh demo của bản preview là các mảng màu mờ mịn, không cạnh nào nét. Bài test này
// ghi lại đúng điều đó: chúng PHẢI bị coi là mờ, và không có cặp nào trùng nhau.
func TestPreviewShots(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("../../../preview/public/shot-*.jpg")
	if err != nil || len(files) == 0 {
		t.Fatalf("không thấy ảnh demo: %v", err)
	}
	var hashes []uint64
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		m, err := Analyze(context.Background(), bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if got := Flags(m); !slices.Equal(got, []Flag{FlagBlurry}) {
			t.Errorf("%s: cờ %v, số đo %+v", filepath.Base(f), got, m)
		}
		for i, h := range hashes {
			if d := hashDistance(h, m.Hash); d <= maxHashDistance(0) {
				t.Errorf("%s bị coi là trùng với ảnh %d (khoảng cách %d)", f, i, d)
			}
		}
		hashes = append(hashes, m.Hash)
	}
}

func TestAnalyzeRejectsUnsafeInput(t *testing.T) {
	valid := encode(t, scene(200, 200, 1, 0, 255))

	// Bom giải nén: sửa kích thước khai báo trong phần đầu SOF0 thành 65535x65535.
	bomb := slices.Clone(valid)
	i := bytes.Index(bomb, []byte{0xFF, 0xC0})
	copy(bomb[i+5:], []byte{0xFF, 0xFF, 0xFF, 0xFF})

	for name, tc := range map[string]struct {
		data []byte
		want error
	}{
		"RAW (TIFF)":  {[]byte("II*\x00 nội dung NEF"), ErrUnsupported},
		"rỗng":        {nil, ErrUnsupported},
		"cụt":         {valid[:len(valid)/2], ErrBadImage},
		"bom":         {bomb, ErrBadImage},
		"file quá to": {append(slices.Clone(valid), make([]byte, MaxFileBytes)...), ErrBadImage},
		"quá nhỏ":     {encode(t, scene(20, 20, 1, 0, 255)), ErrBadImage},
	} {
		if _, err := Analyze(context.Background(), bytes.NewReader(tc.data)); !errors.Is(err, tc.want) {
			t.Errorf("%s: lỗi %v, muốn %v", name, err, tc.want)
		}
	}
}

// expiring là context tự hết hạn sau n lần được hỏi, để cắt ĐÚNG GIỮA lúc giải mã.
type expiring struct {
	context.Context
	n int
}

func (e *expiring) Err() error {
	if e.n--; e.n < 0 {
		return context.DeadlineExceeded
	}
	return nil
}

// Hết giờ phải cắt được việc giải mã đang chạy, và là lỗi thử lại được chứ không phải
// "ảnh hỏng".
func TestDecodeStopsOnDeadline(t *testing.T) {
	data := encode(t, addNoise(scene(800, 800, 1, 0, 255), 20, 1))
	ctx := &expiring{context.Background(), 3}
	_, err := Analyze(ctx, bytes.NewReader(data))
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrBadImage) {
		t.Errorf("lỗi %v", err)
	}
	if ctx.n < -3 {
		t.Errorf("vẫn đọc tiếp %d lần sau khi hết giờ", -ctx.n)
	}
}

// Ảnh nét chỉ có preview nhỏ không được bị gắn cờ mờ.
func TestSmallSharpPreviewIsNotBlurry(t *testing.T) {
	if m := analyzed(t, scene(400, 300, 1, 20, 60)); has(m, FlagBlurry) {
		t.Errorf("%+v", m)
	}
}

func TestSmallestAcceptedImage(t *testing.T) {
	for _, wh := range [][2]int{{minSide, minSide}, {minSide, 3000}, {3000, minSide}} {
		analyzed(t, scene(wh[0], wh[1], 1, 0, 255)) // không được panic
	}
}
