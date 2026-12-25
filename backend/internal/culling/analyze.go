package culling

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"math/bits"
	"sort"
)

const (
	// MaxFileBytes chặn file quá lớn trước khi đọc hết vào bộ nhớ.
	MaxFileBytes = 25 << 20

	// MaxPixels chặn "bom giải nén": vài KB JPEG có thể khai báo 65535x65535.
	//
	// JPEG luỹ tiến là trường hợp tốn nhất vì thư viện giữ toàn bộ hệ số trong bộ
	// nhớ (tới 12 byte mỗi điểm ảnh), nên 25MP là khoảng 400MB cho mỗi worker.
	// Preview bình thường chỉ khoảng 2MP.
	MaxPixels = 25_000_000

	minSide = 32
)

var (
	// ErrUnsupported: không phải JPEG (RAW, HEIF...). Server không có bộ giải mã
	// RAW, và thử lại không thay đổi được điều đó.
	ErrUnsupported = errors.New("định dạng chưa được hỗ trợ: chỉ phân tích được JPEG")
	// ErrBadImage: file hỏng hoặc vượt giới hạn an toàn. Cũng không thử lại.
	ErrBadImage = errors.New("ảnh không đọc được")
)

// Metrics là số đo thô của một ảnh. Lưu số đo, không lưu kết luận.
type Metrics struct {
	// Sharpness 0..1, đo ở những vùng nét nhất. Xem measureSharpness.
	Sharpness float64 `json:"sharpness"`
	// HasDetail = false khi không vùng nào đủ chi tiết để đo; Sharpness khi đó là 0.
	HasDetail bool `json:"hasDetail"`
	// StdDev là độ lệch chuẩn độ sáng, thang 0..255.
	StdDev float64 `json:"stdDev"`
	// Noise là mức nhiễu ước lượng, cùng thang với StdDev.
	Noise float64 `json:"noise"`

	Mean              float64 `json:"mean"` // 0..1
	P95               float64 `json:"p95"`  // 0..1
	ClippedHighlights float64 `json:"clippedHighlights"`
	ClippedShadows    float64 `json:"clippedShadows"`

	// Hash để dạng chuỗi trong JSON: số 64 bit bị làm tròn ở mọi công cụ đọc JSON
	// bằng số thực.
	Hash uint64 `json:"hash,string"`
}

// Analyze đo một file JPEG. ctx được kiểm tra ngay trong lúc giải mã.
func Analyze(ctx context.Context, r io.Reader) (Metrics, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if err != nil {
		return Metrics{}, fmt.Errorf("đọc ảnh: %w", err)
	}
	if len(data) > MaxFileBytes {
		return Metrics{}, fmt.Errorf("%w: file vượt %dMB", ErrBadImage, MaxFileBytes>>20)
	}
	if !bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}) {
		return Metrics{}, ErrUnsupported
	}

	// Đọc kích thước TRƯỚC khi giải mã: đến lúc Decode trả về thì bộ nhớ đã cấp rồi.
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Metrics{}, fmt.Errorf("%w: %v", ErrBadImage, err)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return Metrics{}, fmt.Errorf("%w: %dx%d vượt giới hạn %d triệu điểm ảnh",
			ErrBadImage, cfg.Width, cfg.Height, MaxPixels/1_000_000)
	}
	if cfg.Width < minSide || cfg.Height < minSide {
		return Metrics{}, fmt.Errorf("%w: %dx%d quá nhỏ để phân tích", ErrBadImage, cfg.Width, cfg.Height)
	}

	img, err := jpeg.Decode(&ctxReader{ctx: ctx, r: bytes.NewReader(data)})
	if ctx.Err() != nil {
		return Metrics{}, ctx.Err()
	}
	if err != nil {
		return Metrics{}, fmt.Errorf("%w: %v", ErrBadImage, err)
	}
	return measure(img), nil
}

// ctxReader cắt ngang việc giải mã khi hết giờ.
//
// Giới hạn điểm ảnh chưa đủ: một JPEG luỹ tiến có thể chứa hàng trăm nghìn lượt
// quét, mỗi lượt vài chục byte nhưng buộc duyệt lại toàn khung. jpeg.Decode không
// nhận context, nên chỗ duy nhất chen vào được là lúc nó đọc byte tiếp theo.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func measure(img image.Image) Metrics {
	g, hist := downscaleLuma(img, analysisSide)

	var m Metrics
	total, sum := 0, 0
	for v, n := range hist {
		total += n
		sum += v * n
		if v >= highlightLevel {
			m.ClippedHighlights += float64(n)
		}
		if v <= shadowLevel {
			m.ClippedShadows += float64(n)
		}
	}
	mean := float64(sum) / float64(total)
	var variance float64
	seen, p95 := 0, -1
	for v, n := range hist {
		d := float64(v) - mean
		variance += d * d * float64(n)
		seen += n
		if p95 < 0 && float64(seen) >= 0.95*float64(total) {
			p95 = v
		}
	}
	m.Mean = mean / 255
	m.P95 = float64(p95) / 255
	m.StdDev = math.Sqrt(variance / float64(total))
	m.ClippedHighlights /= float64(total)
	m.ClippedShadows /= float64(total)

	m.Sharpness, m.HasDetail, m.Noise = measureSharpness(g)
	m.Hash = perceptualHash(g)
	return m
}

// gray là ảnh độ sáng 0..255.
type gray struct {
	w, h int
	pix  []float32
}

// downscaleLuma thu ảnh về cạnh dài tối đa maxSide bằng trung bình diện tích, và
// đếm histogram trên điểm ảnh GỐC — thu nhỏ trước rồi mới đếm sẽ xoá mất các đốm
// cháy nhỏ.
//
// Xử lý từng dòng nên không cần bản sao float của ảnh gốc.
func downscaleLuma(img image.Image, maxSide int) (gray, [256]int) {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := sw, sh
	if long := max(sw, sh); long > maxSide {
		dw = max(1, int(math.Round(float64(sw)*float64(maxSide)/float64(long))))
		dh = max(1, int(math.Round(float64(sh)*float64(maxSide)/float64(long))))
	}

	out := gray{dw, dh, make([]float32, dw*dh)}
	var hist [256]int
	row := make([]uint8, sw)
	line := make([]float32, dw)
	xs, ys := boxSpans(sw, dw), boxSpans(sh, dh)

	for y := 0; y < sh; y++ {
		lumaRow(img, b.Min.X, b.Min.Y+y, row)
		for _, v := range row {
			hist[v]++
		}
		clear(line)
		for x, v := range row {
			s := xs[x]
			line[s.i] += float32(v) * s.a
			if s.b > 0 {
				line[s.i+1] += float32(v) * s.b
			}
		}
		s := ys[y]
		addScaled(out.pix[s.i*dw:(s.i+1)*dw], line, s.a)
		if s.b > 0 {
			addScaled(out.pix[(s.i+1)*dw:(s.i+2)*dw], line, s.b)
		}
	}
	return out, hist
}

// span cho biết một điểm nguồn đóng góp vào ô đích i (trọng số a) và i+1 (b).
type span struct {
	i    int
	a, b float32
}

func boxSpans(src, dst int) []span {
	out := make([]span, src)
	scale := float64(dst) / float64(src) // <= 1 nên một điểm chạm tối đa hai ô
	for x := range out {
		lo, hi := float64(x)*scale, float64(x+1)*scale
		i := min(int(lo), dst-1)
		edge := float64(i + 1)
		if hi <= edge || i == dst-1 {
			out[x] = span{i: i, a: float32(hi - lo)}
		} else {
			out[x] = span{i: i, a: float32(edge - lo), b: float32(hi - edge)}
		}
	}
	return out
}

func addScaled(dst, src []float32, k float32) {
	for i, v := range src {
		dst[i] += v * k
	}
}

func lumaRow(img image.Image, x0, y int, dst []uint8) {
	switch p := img.(type) {
	case *image.YCbCr:
		o := p.YOffset(x0, y)
		copy(dst, p.Y[o:o+len(dst)])
	case *image.Gray:
		o := p.PixOffset(x0, y)
		copy(dst, p.Pix[o:o+len(dst)])
	default: // JPEG dạng RGB hoặc CMYK: hiếm, chấp nhận đường chậm
		for i := range dst {
			dst[i] = color.GrayModel.Convert(img.At(x0+i, y)).(color.Gray).Y
		}
	}
}

// perceptualHash là pHash 64 bit: DCT của ảnh 32x32, giữ các tần số thấp.
//
// Chọn pHash thay vì so sánh từng cặp điểm kề (dHash) vì ảnh có nền mờ mịn khiến
// các cặp điểm gần bằng nhau, và nhiễu quyết định bit thay vì nội dung.
func perceptualHash(g gray) uint64 {
	const n, keep = 32, 9
	var small [n][n]float64
	var count [n][n]float64
	for y := 0; y < g.h; y++ {
		for x := 0; x < g.w; x++ {
			sy, sx := y*n/g.h, x*n/g.w
			small[sy][sx] += float64(g.pix[y*g.w+x])
			count[sy][sx]++
		}
	}
	var basis [keep][n]float64
	for u := range basis {
		for x := range basis[u] {
			basis[u][x] = math.Cos(math.Pi * float64(u) * (2*float64(x) + 1) / (2 * n))
		}
	}
	var tmp [n][keep]float64
	for y := 0; y < n; y++ {
		for u := 0; u < keep; u++ {
			for x := 0; x < n; x++ {
				tmp[y][u] += small[y][x] / math.Max(1, count[y][x]) * basis[u][x]
			}
		}
	}
	// Bỏ hàng và cột tần số 0: chúng mang độ sáng tổng thể và chuyển sáng theo một
	// chiều, những thứ đổi khi chỉ thay đổi phơi sáng.
	coef := make([]float64, 0, 64)
	for v := 1; v < keep; v++ {
		for u := 1; u < keep; u++ {
			var c float64
			for y := 0; y < n; y++ {
				c += tmp[y][u] * basis[v][y]
			}
			coef = append(coef, c)
		}
	}
	sorted := append([]float64(nil), coef...)
	sort.Float64s(sorted)
	median := (sorted[31] + sorted[32]) / 2
	var h uint64
	for i, c := range coef {
		if c > median {
			h |= 1 << i
		}
	}
	return h
}

func hashDistance(a, b uint64) int { return bits.OnesCount64(a ^ b) }
