// Package refmatch học màu từ một ảnh tham chiếu và sinh LUT 3D tất định để áp
// lên ảnh nguồn.
//
// Không dùng ML và không có mô hình nào: thống kê phân bố màu theo phân vị trên
// trục sáng và các hướng sắc độ cố định trong OKLab (sliced optimal transport),
// rồi lấy mẫu ánh xạ đó thành LUT 33³. Cùng ảnh + cùng cường độ luôn ra đúng một
// LUT từng byte. Công thức đầy đủ ở docs/reference-look.md.
//
// Ảnh chỉ được đọc trong bộ nhớ của lượt gọi; gói này không ghi đĩa, không log.
package refmatch

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"sort"

	"github.com/hauph/camera/backend/internal/imaging/lut"
)

const (
	// MaxBytes và MaxPixels chặn ảnh khổng lồ và bom giải nén trước khi giải mã.
	MaxBytes  = 8 << 20
	MaxPixels = 12_000_000

	// MinDim là cạnh nhỏ nhất để thống kê màu có ý nghĩa. Ảnh 16×16 quá ít mẫu
	// nên phân vị nhảy loạn, cho LUT kỳ dị dù dữ liệu đầu vào hợp lệ.
	MinDim = 32

	// LUTSize là lưới 33³: đủ mượt cho ảnh gradient (cùng cỡ Lightroom/Resolve hay
	// xuất) mà vẫn nhẹ hơn nhiều so với 65³ (mất 8MB chỉ riêng chữ .cube).
	LUTSize = 33

	// maxSamples giới hạn số pixel đọc vào thống kê để thời gian xử lý không phụ
	// thuộc kích thước ảnh. Lấy mẫu theo bước đều trên toàn ảnh, không ngẫu nhiên.
	maxSamples = 32768

	// quantiles là số điểm rời rạc của hàm phân vị. 32 điểm đủ mịn cho LUT 33³;
	// tăng lên không đổi kết quả nhìn thấy mà tốn CPU tìm kiếm nhị phân.
	quantiles = 32

	// chromaSlices là số hướng trong mặt phẳng a-b của OKLab. Hai mươi bốn hướng
	// cách đều 15° phủ kín vòng sắc độ; ít hơn thì trung bình dịch chuyển còn gợn
	// theo hướng, nhiều hơn không cải thiện thấy được mà tốn CPU.
	chromaSlices = 24

	// identityKeep là phần ánh xạ gốc luôn được giữ lại (15%), kể cả ở cường độ 1.
	// Nhờ nó độ dốc ánh xạ sáng không bao giờ bằng 0: vùng tối/sáng vẫn còn chi
	// tiết thay vì bị ép thành một mảng. Cũng là ngưỡng "không làm cháy/đen mất
	// chi tiết" trong tài liệu.
	identityKeep = 0.15

	// Khoảng chroma để tắt dịch màu cho điểm xám. Ô lưới 33³ kề đường xám đã có
	// chroma tới ~0.019; nội suy trilinear giữa chúng mà không chặn đủ mạnh sẽ
	// nhuộm xám thành vài mức 8-bit. Vì vậy tắt hẳn dưới 0.018 và chỉ bắt đầu
	// chỉnh sắc đầy đủ từ 0.045 — vẫn nằm dưới màu da/màu pastel thật trong OKLab.
	neutralLo = 0.018
	neutralHi = 0.045
)

var (
	// ErrTooLarge: vượt trần byte hoặc số pixel; handler trả 413.
	ErrTooLarge = errors.New("ảnh quá lớn")
	// ErrUnsupported: không phải JPEG/PNG hoặc file hỏng; handler trả 400.
	ErrUnsupported = errors.New("chỉ nhận ảnh JPEG hoặc PNG hợp lệ")
	// ErrTooSmall: ảnh nhỏ hơn MinDim; handler trả 400 kèm hướng dẫn.
	ErrTooSmall = errors.New("ảnh quá nhỏ")
	// ErrFlat: ảnh gần một màu, không có phân bố màu để học.
	ErrFlat = errors.New("ảnh quá trơn (gần một màu), không đủ thông tin màu")
	// ErrInvalidStrength: cường độ ngoài [0,1] hoặc NaN.
	ErrInvalidStrength = errors.New("cường độ phải nằm trong khoảng 0..1")
)

// Metrics là độ lệch màu trước/sau trên ảnh nguồn theo thước đo ở docs/reference-look.md:
// trung bình khoảng cách Wasserstein-1 theo phân vị trên trục L và 12 hướng sắc độ
// cố định trong OKLab. Càng nhỏ càng gần ảnh tham chiếu.
type Metrics struct {
	Before  float64
	After   float64
	Reduced float64
}

// Decode giải mã JPEG/PNG an toàn: kiểm dung lượng, magic, kích thước và số pixel
// bằng DecodeConfig trước khi giải mã pixel.
func Decode(data []byte) (image.Image, error) {
	if len(data) > MaxBytes {
		return nil, fmt.Errorf("%w: tối đa %d MB", ErrTooLarge, MaxBytes>>20)
	}
	head := data
	if len(head) > 8 {
		head = head[:8]
	}
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
	case bytes.HasPrefix(head, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
	default:
		return nil, ErrUnsupported
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, ErrUnsupported
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return nil, fmt.Errorf("%w: tối đa %d triệu pixel", ErrTooLarge, MaxPixels/1_000_000)
	}
	if cfg.Width < MinDim || cfg.Height < MinDim {
		return nil, fmt.Errorf("%w: cần ít nhất %dx%d pixel", ErrTooSmall, MinDim, MinDim)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrUnsupported
	}
	return img, nil
}

// MatchBytes giải mã hai ảnh rồi khớp màu. Hàm dùng cho handler HTTP.
func MatchBytes(sourceData, referenceData []byte, strength float64) (*lut.Cube, Metrics, error) {
	src, err := Decode(sourceData)
	if err != nil {
		return nil, Metrics{}, fmt.Errorf("ảnh nguồn: %w", err)
	}
	ref, err := Decode(referenceData)
	if err != nil {
		return nil, Metrics{}, fmt.Errorf("ảnh tham chiếu: %w", err)
	}
	return Match(src, ref, strength)
}

type colorSample struct {
	srgb [3]float64
	lab  [3]float64
}

// sampleImage lấy mẫu đều toàn ảnh, composite alpha lên nền trắng nếu có, và
// chặn ảnh trơn. Trả lỗi rõ theo từng ảnh để handler nói được bên nào hỏng.
func sampleImage(img image.Image, which string) ([]colorSample, error) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < MinDim || h < MinDim {
		return nil, fmt.Errorf("%w: %s cần ít nhất %dx%d pixel", ErrTooSmall, which, MinDim, MinDim)
	}
	total := w * h
	step := 1
	if total > maxSamples {
		step = (total + maxSamples - 1) / maxSamples
	}
	out := make([]colorSample, 0, (total+step-1)/step)
	for i := 0; i < total; i += step {
		x, y := b.Min.X+i%w, b.Min.Y+i/w
		r16, g16, b16, a16 := img.At(x, y).RGBA()
		var r, g, bl float64
		if a16 == 0 {
			r, g, bl = 1, 1, 1
		} else {
			a := float64(a16) / 65535
			r = float64(r16)/65535 + (1 - a)
			g = float64(g16)/65535 + (1 - a)
			bl = float64(b16)/65535 + (1 - a)
		}
		// Lượng tử về 8-bit như pixel thật rời bộ giải mã: cùng đầu vào với LUT
		// mà người dùng sẽ áp lên ảnh.
		r = math.Round(clamp01(r)*255) / 255
		g = math.Round(clamp01(g)*255) / 255
		bl = math.Round(clamp01(bl)*255) / 255
		L, a, bb := srgbToOKLab(r, g, bl)
		out = append(out, colorSample{srgb: [3]float64{r, g, bl}, lab: [3]float64{L, a, bb}})
	}
	if err := checkNotFlat(out, which); err != nil {
		return nil, err
	}
	return out, nil
}

func checkNotFlat(samples []colorSample, which string) error {
	var meanL, meanA, meanB float64
	for _, s := range samples {
		meanL += s.lab[0]
		meanA += s.lab[1]
		meanB += s.lab[2]
	}
	n := float64(len(samples))
	meanL, meanA, meanB = meanL/n, meanA/n, meanB/n
	var varL, varA, varB float64
	for _, s := range samples {
		dl, da, db := s.lab[0]-meanL, s.lab[1]-meanA, s.lab[2]-meanB
		varL += dl * dl
		varA += da * da
		varB += db * db
	}
	varL, varA, varB = varL/n, varA/n, varB/n
	if math.Sqrt(varL) < 0.008 && math.Sqrt(varA) < 0.004 && math.Sqrt(varB) < 0.004 {
		return fmt.Errorf("%w: %s", ErrFlat, which)
	}
	return nil
}

// channelMatch ánh xạ một chiều theo phân vị: đưa giá trị nguồn về cùng hạng
// trong phân bố tham chiếu. Nhờ dùng hạng (CDF → phân vị nghịch) chứ không dùng
// trung bình/độ lệch chuẩn, một vùng tối nhỏ trong ảnh mẫu vẫn kéo được vùng tối
// của ảnh nguồn mà không cần giả định phân bố hình chuông.
type channelMatch struct {
	src  []float64 // đã sắp xếp
	refQ []float64 // phân vị của tham chiếu tại p = 0, 1/Q, ..., 1
}

func newChannelMatch(src, ref []float64) channelMatch {
	s := append([]float64(nil), src...)
	r := append([]float64(nil), ref...)
	sort.Float64s(s)
	sort.Float64s(r)
	q := make([]float64, quantiles+1)
	for i := 0; i <= quantiles; i++ {
		q[i] = quantileSorted(r, float64(i)/quantiles)
	}
	return channelMatch{src: s, refQ: q}
}

func quantileSorted(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return sorted[0]
	}
	pos := clamp01(p) * float64(n-1)
	lo := int(math.Floor(pos))
	if lo >= n-1 {
		return sorted[n-1]
	}
	frac := pos - float64(lo)
	return sorted[lo] + (sorted[lo+1]-sorted[lo])*frac
}

// cdf trả vị trí tương đối của x trong mảng nguồn đã sắp xếp, ∈ [0,1].
func cdf(sorted []float64, x float64) float64 {
	n := len(sorted)
	if n < 2 {
		return 0
	}
	if x <= sorted[0] {
		return 0
	}
	if x >= sorted[n-1] {
		return 1
	}
	j := sort.Search(n, func(i int) bool { return sorted[i] >= x })
	if sorted[j] == x {
		return float64(j) / float64(n-1)
	}
	frac := (x - sorted[j-1]) / (sorted[j] - sorted[j-1])
	return (float64(j-1) + frac) / float64(n-1)
}

func (m channelMatch) apply(x float64) float64 {
	p := cdf(m.src, x)
	pos := clamp01(p) * quantiles
	lo := int(math.Floor(pos))
	if lo >= quantiles {
		return m.refQ[quantiles]
	}
	frac := pos - float64(lo)
	return m.refQ[lo] + (m.refQ[lo+1]-m.refQ[lo])*frac
}

type chromaSlice struct {
	cos, sin float64
	match    channelMatch
}

type matchModel struct {
	l        channelMatch
	chroma   []chromaSlice
	strength float64
}

func buildModel(src, ref []colorSample) matchModel {
	sl, sa, sb := splitLab(src)
	rl, ra, rb := splitLab(ref)
	m := matchModel{l: newChannelMatch(sl, rl), chroma: make([]chromaSlice, chromaSlices)}
	for i := range chromaSlices {
		theta := 2 * math.Pi * float64(i) / float64(chromaSlices)
		ca, sa2 := math.Cos(theta), math.Sin(theta)
		sp := make([]float64, len(sa))
		rp := make([]float64, len(ra))
		for j := range sa {
			sp[j] = sa[j]*ca + sb[j]*sa2
		}
		for j := range ra {
			rp[j] = ra[j]*ca + rb[j]*sa2
		}
		m.chroma[i] = chromaSlice{cos: ca, sin: sa2, match: newChannelMatch(sp, rp)}
	}
	return m
}

func splitLab(samples []colorSample) (l, a, b []float64) {
	l = make([]float64, len(samples))
	a = make([]float64, len(samples))
	b = make([]float64, len(samples))
	for i, s := range samples {
		l[i], a[i], b[i] = s.lab[0], s.lab[1], s.lab[2]
	}
	return
}

// mapColor ánh xạ một màu OKLab. strength ngoài [0,1] không tới đây.
//
// Sáng: phân vị L → phân vị L của mẫu, pha 15% giá trị gốc để giữ độ dốc tối thiểu.
// Sắc độ: trung bình dịch chuyển sliced-OT theo 12 hướng, nhân trọng số chroma
// để điểm xám giữ nguyên a = b = 0.
func (m *matchModel) mapColor(L, a, b float64) (float64, float64, float64) {
	w := 1 - identityKeep
	lout := clamp01(L + m.strength*w*(m.l.apply(L)-L))
	c0 := math.Hypot(a, b)
	weight := smoothstep(neutralLo, neutralHi, c0)
	var da, db float64
	if weight > 0 {
		for _, s := range m.chroma {
			t := a*s.cos + b*s.sin
			d := s.match.apply(t) - t
			da += d * s.cos
			db += d * s.sin
		}
		inv := 1 / float64(len(m.chroma))
		da *= inv * weight
		db *= inv * weight
	}
	aout := a + m.strength*w*da
	bout := b + m.strength*w*db
	return lout, aout, bout
}

func buildCube(m *matchModel, strength float64) *lut.Cube {
	const n = LUTSize
	d := float64(n - 1)
	c := &lut.Cube{
		Title:     "hfoto reference look",
		Size:      n,
		DomainMin: lut.RGB{R: 0, G: 0, B: 0},
		DomainMax: lut.RGB{R: 1, G: 1, B: 1},
		Data:      make([]lut.RGB, n*n*n),
	}
	for bi := 0; bi < n; bi++ {
		bf := float64(bi) / d
		for gi := 0; gi < n; gi++ {
			gf := float64(gi) / d
			for ri := 0; ri < n; ri++ {
				rf := float64(ri) / d
				var r, g, b float64
				if strength == 0 {
					// Đường danh tính phải chính xác từng bit, không đi qua OKLab
					// rồi vòng về để tránh sai số làm tròn.
					r, g, b = rf, gf, bf
				} else {
					L, a, bb := srgbToOKLab(rf, gf, bf)
					L, a, bb = m.mapColor(L, a, bb)
					r, g, b = oklabToSRGB(L, a, bb)
				}
				c.Data[ri+gi*n+bi*n*n] = lut.RGB{R: float32(r), G: float32(g), B: float32(b)}
			}
		}
	}
	return c
}

// Match tính LUT 3D (33³) khớp màu ảnh nguồn sang ảnh tham chiếu ở cường độ
// strength ∈ [0,1]. strength = 0 trả LUT danh tính đúng bit.
func Match(source, reference image.Image, strength float64) (*lut.Cube, Metrics, error) {
	if math.IsNaN(strength) || strength < 0 || strength > 1 {
		return nil, Metrics{}, ErrInvalidStrength
	}
	src, err := sampleImage(source, "ảnh nguồn")
	if err != nil {
		return nil, Metrics{}, err
	}
	ref, err := sampleImage(reference, "ảnh tham chiếu")
	if err != nil {
		return nil, Metrics{}, err
	}
	m := buildModel(src, ref)
	m.strength = strength
	c := buildCube(&m, strength)
	before := slicedDistance(src, ref)
	after := before
	if strength > 0 {
		after = slicedDistance(applyCubeSamples(src, c), ref)
	}
	if after < 0 {
		after = 0
	}
	return c, Metrics{Before: before, After: after, Reduced: before - after}, nil
}

func applyCubeSamples(src []colorSample, c *lut.Cube) []colorSample {
	out := make([]colorSample, len(src))
	for i, s := range src {
		v := c.Sample(float32(s.srgb[0]), float32(s.srgb[1]), float32(s.srgb[2]))
		L, a, b := srgbToOKLab(clamp01(float64(v.R)), clamp01(float64(v.G)), clamp01(float64(v.B)))
		out[i] = colorSample{srgb: [3]float64{float64(v.R), float64(v.G), float64(v.B)}, lab: [3]float64{L, a, b}}
	}
	return out
}

// slicedDistance là trung bình khoảng cách phân vị (Wasserstein-1 rời rạc) trên
// trục L và 12 hướng sắc độ cố định. Đây là thước đo "độ lệch màu" trả cho client.
func slicedDistance(a, b []colorSample) float64 {
	dirs := make([][3]float64, 0, 1+chromaSlices)
	dirs = append(dirs, [3]float64{1, 0, 0})
	for i := 0; i < chromaSlices; i++ {
		theta := 2 * math.Pi * float64(i) / float64(chromaSlices)
		dirs = append(dirs, [3]float64{0, math.Cos(theta), math.Sin(theta)})
	}
	var total float64
	for _, d := range dirs {
		pa := project(a, d)
		pb := project(b, d)
		sort.Float64s(pa)
		sort.Float64s(pb)
		var sum float64
		for i := 0; i <= quantiles; i++ {
			p := float64(i) / quantiles
			sum += math.Abs(quantileSorted(pa, p) - quantileSorted(pb, p))
		}
		total += sum / float64(quantiles+1)
	}
	return total / float64(len(dirs))
}

func project(samples []colorSample, d [3]float64) []float64 {
	out := make([]float64, len(samples))
	for i, s := range samples {
		out[i] = s.lab[0]*d[0] + s.lab[1]*d[1] + s.lab[2]*d[2]
	}
	return out
}
