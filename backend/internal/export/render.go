package export

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/imaging/geometry"
	"github.com/hauph/camera/backend/internal/imaging/lut"
	"github.com/hauph/camera/backend/internal/imaging/trace"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

// Limits chặn "bom giải nén": file vài KB khai kích thước hàng tỷ pixel.
type Limits struct {
	MaxBytes  int64
	MaxPixels int64
	// MaxProgressivePixels thấp hơn nhiều vì image/jpeg giữ toàn bộ hệ số DCT
	// dạng int32 của ảnh progressive trong bộ nhớ, tới khoảng 12 byte mỗi pixel.
	MaxProgressivePixels int64
}

// DefaultLimits đủ cho thân máy 45–61MP.
func DefaultLimits() Limits {
	return Limits{MaxBytes: 80 << 20, MaxPixels: 64_000_000, MaxProgressivePixels: 25_000_000}
}

// RenderOptions là tham số cho một lần kết xuất.
type RenderOptions struct {
	Adjust adjust.Adjustments
	// LUT là nil nếu ảnh không dùng preset.
	LUT      *lut.Cube
	LongEdge int
	Quality  int
	// Watermark phải đã qua watermark.Clean. Rỗng là không đóng dấu.
	Watermark string
	// WatermarkLogo là logo studio đóng lên ảnh album; nil là không đóng.
	WatermarkLogo *Logo
	// Orientation dùng khi JPEG nguồn không tự ghi hướng: JPEG nhúng trong RAW thường
	// để thẻ đó ở file RAW. 0 là không biết.
	Orientation int
	// Crop là vùng cắt và góc xoay thẳng. Zero value (W=H=0) được coi như không cắt.
	Crop geometry.Crop
	// Trace là mã truy vết vô hình nhúng lên ảnh album; rỗng là không nhúng.
	Trace []byte
	// ImageID là id ổn định của ảnh, làm seed hạt phim. Rỗng vẫn cho seed cố định
	// (không phụ thuộc thời gian) nhưng bản xem trước trên máy cần cùng id này.
	ImageID string
}

// Rendered là file JPEG kết quả.
type Rendered struct {
	Data          []byte
	Width, Height int
}

// Render dựng bản xuất: giải mã, thu nhỏ, chỉnh màu, LUT, xoay theo EXIF, mã hoá.
//
// Ảnh nguồn được xử lý từng dòng và màu giữ ở độ chính xác cao cho tới lúc ghi ra:
// lượng tử hoá về 8-bit giữa bước chỉnh màu và bước LUT sẽ gây banding.
//
// EXIF KHÔNG được chép sang bản xuất: nó có thể chứa toạ độ GPS, và đây là file
// gửi cho khách. ICC profile thì được giữ.
func Render(ctx context.Context, src []byte, opt RenderOptions, lim Limits) (Rendered, error) {
	if len(src) < 3 || src[0] != 0xFF || src[1] != 0xD8 || src[2] != 0xFF {
		return Rendered{}, Permanent("máy chủ chỉ kết xuất được ảnh JPEG, chưa hỗ trợ RAW hay HEIF", nil)
	}
	if int64(len(src)) > lim.MaxBytes {
		return Rendered{}, Permanent("file nguồn quá lớn để kết xuất", nil)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return Rendered{}, Permanent("file JPEG hỏng", err)
	}
	meta := scanJPEG(src)
	maxPixels := lim.MaxPixels
	if meta.progressive {
		maxPixels = min(maxPixels, lim.MaxProgressivePixels)
	}
	if px := int64(cfg.Width) * int64(cfg.Height); px <= 0 || px > maxPixels {
		return Rendered{}, Permanent(
			fmt.Sprintf("ảnh %d×%d vượt quá kích thước kết xuất được", cfg.Width, cfg.Height), nil)
	}
	img, err := jpeg.Decode(bytes.NewReader(src))
	if err != nil {
		return Rendered{}, Permanent("file JPEG hỏng", err)
	}

	// Kích thước trước khi xoay. Cạnh dài không đổi khi xoay nên tính ở đây được.
	b := img.Bounds()
	orientation := cmp.Or(meta.orientation, opt.Orientation)
	grade := newGrader(opt)
	var dst *image.RGBA
	if opt.Crop.IsNeutral() {
		w, h := geometry.FitLongEdge(b.Dx(), b.Dy(), opt.LongEdge)
		place := newPlacer(orientation, w, h)
		// RGBA chứ không phải NRGBA: jpeg.Encode chỉ có đường nhanh cho RGBA, và ảnh
		// đục hoàn toàn nên hai dạng giống hệt nhau.
		dst = image.NewRGBA(image.Rect(0, 0, place.w, place.h))
		row := make([]uint16, w*3)
		rs := newResampler(img, w, h)
		for y := 0; y < h; y++ {
			if err := ctx.Err(); err != nil {
				return Rendered{}, err
			}
			rs.row(y, row)
			for x := 0; x < w; x++ {
				r, g, bl := grade.at(row[x*3], row[x*3+1], row[x*3+2])
				o := place.offset(x, y, dst.Stride)
				dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = r, g, bl, 255
			}
		}
	} else {
		view := geometry.NewView(b.Dx(), b.Dy(), orientation, opt.LongEdge, opt.Crop)
		dst = image.NewRGBA(image.Rect(0, 0, view.OutW, view.OutH))
		if err := renderCropped(ctx, img, view, grade, dst); err != nil {
			return Rendered{}, err
		}
	}

	// Tối góc và hạt phim theo khung ĐÃ cắt/xoay (dst), sau màu và LUT, trước dấu.
	applyVignetteGrain(dst, opt.Adjust, opt.ImageID)

	// Sau khi xoay: dấu phải nằm ở góc người xem thấy, không phải góc của cảm biến.
	// Logo vẽ trước, chữ vẽ sau nên khi người dùng chọn góc phải dưới cho cả hai thì
	// chữ nằm trên logo. Giải mã logo mỗi lần dựng chứ không giữ cache: một logo
	// 2048 px đã giải mã là 16 MB, còn giải mã lại chỉ vài ms so với cả ảnh.
	if opt.WatermarkLogo != nil {
		logo, err := png.Decode(bytes.NewReader(opt.WatermarkLogo.PNG))
		if err != nil {
			return Rendered{}, Permanent("logo đóng dấu bị hỏng", err)
		}
		if err := watermark.DrawLogo(dst, logo, opt.WatermarkLogo.Position, opt.WatermarkLogo.Scale, opt.WatermarkLogo.Opacity); err != nil {
			return Rendered{}, Permanent("không vẽ được logo đóng dấu", err)
		}
	}
	if err := watermark.Draw(dst, opt.Watermark); err != nil {
		return Rendered{}, err
	}
	// Nhúng sau khi vẽ chữ/logo để chữ và logo giữ nguyên nét; hoa văn chỉ 3 mức
	// nên không làm hỏng chúng, và nằm trong cùng lần mã hoá JPEG nên không nén hai lần.
	if len(opt.Trace) > 0 {
		if len(opt.Trace) != trace.CodeBytes {
			return Rendered{}, Permanent("mã truy vết không hợp lệ", nil)
		}
		var code trace.Code
		copy(code[:], opt.Trace)
		trace.Embed(dst, code)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: opt.Quality}); err != nil {
		return Rendered{}, fmt.Errorf("mã hoá JPEG: %w", err)
	}
	out := buf.Bytes()
	if len(meta.icc) > 0 {
		// Chèn ngay sau SOI, trước mọi đoạn khác.
		withICC := make([]byte, 0, len(out)+len(meta.icc))
		withICC = append(withICC, out[:2]...)
		withICC = append(withICC, meta.icc...)
		out = append(withICC, out[2:]...)
	}
	return Rendered{Data: out, Width: dst.Rect.Dx(), Height: dst.Rect.Dy()}, nil
}

// placer ánh xạ toạ độ ảnh gốc sang ảnh đã xoay đúng chiều theo EXIF.
type placer struct {
	srcW, srcH     int
	w, h           int
	flipX, flipY   bool
	swapDimensions bool
}

func newPlacer(orientation, srcW, srcH int) placer {
	p := placer{srcW: srcW, srcH: srcH, w: srcW, h: srcH}
	// Mỗi giá trị EXIF là một phép lật theo trục của ảnh gốc, sau đó đổi trục.
	switch orientation {
	case 2:
		p.flipX = true
	case 3:
		p.flipX, p.flipY = true, true
	case 4:
		p.flipY = true
	case 5:
		p.swapDimensions = true
	case 6:
		p.flipY, p.swapDimensions = true, true
	case 7:
		p.flipX, p.flipY, p.swapDimensions = true, true, true
	case 8:
		p.flipX, p.swapDimensions = true, true
	}
	if p.swapDimensions {
		p.w, p.h = srcH, srcW
	}
	return p
}

func (p placer) offset(x, y, stride int) int {
	if p.flipX {
		x = p.srcW - 1 - x
	}
	if p.flipY {
		y = p.srcH - 1 - y
	}
	if p.swapDimensions {
		x, y = y, x
	}
	return y*stride + x*4
}

// grader áp chỉnh màu rồi LUT lên từng pixel, đầu vào là ánh sáng tuyến tính 16-bit.
type grader struct {
	adjust  adjust.Adjustments
	neutral bool
	lut     *lut.Cube
	amount  float64
	// encode[ch][v] gộp nhân Gain và mã hoá sRGB. Lập bảng vì pow cho từng kênh
	// của từng pixel chiếm phần lớn thời gian kết xuất nếu tính trực tiếp.
	encode [3][]float32
}

func newGrader(opt RenderOptions) *grader {
	g := &grader{adjust: opt.Adjust, neutral: opt.Adjust.IsNeutral(), amount: opt.Adjust.Amount}
	if opt.LUT != nil && g.amount > 0 {
		g.lut = opt.LUT
	}
	for ch, k := range opt.Adjust.Gain() {
		g.encode[ch] = make([]float32, 1<<16)
		for v := range g.encode[ch] {
			g.encode[ch][v] = float32(adjust.Encode(float64(v) / 65535 * k))
		}
	}
	return g
}

func (g *grader) at(lr, lg, lb uint16) (uint8, uint8, uint8) {
	r, gr, b := float64(g.encode[0][lr]), float64(g.encode[1][lg]), float64(g.encode[2][lb])
	if !g.neutral {
		r, gr, b = g.adjust.Tone(r, gr, b)
	}
	if g.lut != nil {
		v := g.lut.Sample(float32(r), float32(gr), float32(b))
		r += (float64(v.R) - r) * g.amount
		gr += (float64(v.G) - gr) * g.amount
		b += (float64(v.B) - b) * g.amount
	}
	return quantize8(r), quantize8(gr), quantize8(b)
}

func quantize8(v float64) uint8 {
	return uint8(math.Min(1, math.Max(0, v))*255 + 0.5)
}

// linear16 chuyển sRGB 8-bit sang tuyến tính 16-bit. 16-bit đủ để mọi mức 8-bit
// khứ hồi chính xác qua grader khi không chỉnh gì.
var linear16 = func() (t [256]uint16) {
	for i := range t {
		t[i] = uint16(adjust.Decode(float64(i)/255)*65535 + 0.5)
	}
	return t
}()

// resampler thu nhỏ ảnh bằng Lanczos3 trong không gian tuyến tính.
//
// Tuyến tính vì trung bình cộng các giá trị đã mã hoá gamma làm tối chi tiết nhỏ
// sáng (tóc ngược sáng, đèn dây). Chỉ giữ trong bộ nhớ số dòng đang cần, nên ảnh
// 60MP không kéo theo một bản sao float hàng trăm MB.
type resampler struct {
	src      image.Image
	bounds   image.Rectangle
	identity bool
	cols     []kernel
	rows     []kernel
	line     []uint16
	ring     [][]float32
	next     int // dòng nguồn kế tiếp chưa đọc
}

type kernel struct {
	start   int
	weights []float32
}

func newResampler(src image.Image, w, h int) *resampler {
	b := src.Bounds()
	r := &resampler{src: src, bounds: b, line: make([]uint16, b.Dx()*3)}
	if w == b.Dx() && h == b.Dy() {
		r.identity = true
		return r
	}
	r.cols, r.rows = lanczos(b.Dx(), w), lanczos(b.Dy(), h)
	depth := 0
	for _, k := range r.rows {
		depth = max(depth, len(k.weights))
	}
	r.ring = make([][]float32, depth)
	for i := range r.ring {
		r.ring[i] = make([]float32, w*3)
	}
	return r
}

// row ghi dòng đích y vào out. Phải gọi với y tăng dần.
func (r *resampler) row(y int, out []uint16) {
	if r.identity {
		readRow(r.src, r.bounds, y, out)
		return
	}
	k := r.rows[y]
	for ; r.next < k.start+len(k.weights); r.next++ {
		readRow(r.src, r.bounds, r.next, r.line)
		dst := r.ring[r.next%len(r.ring)]
		for x, c := range r.cols {
			var s0, s1, s2 float32
			p := c.start * 3
			for _, w := range c.weights {
				s0 += w * float32(r.line[p])
				s1 += w * float32(r.line[p+1])
				s2 += w * float32(r.line[p+2])
				p += 3
			}
			dst[x*3], dst[x*3+1], dst[x*3+2] = s0, s1, s2
		}
	}
	for i := range out {
		var s float32
		for j, w := range k.weights {
			s += w * r.ring[(k.start+j)%len(r.ring)][i]
		}
		// Lanczos có thuỳ âm nên tổng có thể vượt khoảng ở cạnh tương phản mạnh.
		out[i] = uint16(min(65535, max(0, s)) + 0.5)
	}
}

func lanczos(src, dst int) []kernel {
	const lobes = 3
	scale := float64(src) / float64(dst)
	// Khi cạnh này không thu nhỏ (chỉ do làm tròn), giữ độ rộng tối thiểu.
	width := math.Max(1, scale)
	out := make([]kernel, dst)
	for i := range out {
		center := (float64(i)+0.5)*scale - 0.5
		lo := max(0, int(math.Ceil(center-lobes*width)))
		hi := min(src-1, int(math.Floor(center+lobes*width)))
		ws := make([]float32, hi-lo+1)
		var sum float64
		for j := range ws {
			v := lanczos3((float64(lo+j) - center) / width)
			ws[j] = float32(v)
			sum += v
		}
		for j := range ws {
			ws[j] = float32(float64(ws[j]) / sum)
		}
		out[i] = kernel{lo, ws}
	}
	return out
}

func lanczos3(x float64) float64 {
	if x == 0 {
		return 1
	}
	if x <= -3 || x >= 3 {
		return 0
	}
	p := math.Pi * x
	return 3 * math.Sin(p) * math.Sin(p/3) / (p * p)
}

// readRow đọc một dòng nguồn sang tuyến tính 16-bit.
func readRow(src image.Image, b image.Rectangle, y int, out []uint16) {
	y += b.Min.Y
	switch im := src.(type) {
	case *image.YCbCr:
		// Đường nhanh cho gần như mọi JPEG: gọi At() từng pixel qua interface cấp
		// phát bộ nhớ hàng chục triệu lần.
		for x := 0; x < b.Dx(); x++ {
			yi, ci := im.YOffset(b.Min.X+x, y), im.COffset(b.Min.X+x, y)
			r, g, bl := color.YCbCrToRGB(im.Y[yi], im.Cb[ci], im.Cr[ci])
			out[x*3], out[x*3+1], out[x*3+2] = linear16[r], linear16[g], linear16[bl]
		}
	case *image.Gray:
		for x := 0; x < b.Dx(); x++ {
			v := linear16[im.Pix[im.PixOffset(b.Min.X+x, y)]]
			out[x*3], out[x*3+1], out[x*3+2] = v, v, v
		}
	default:
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := src.At(b.Min.X+x, y).RGBA()
			out[x*3], out[x*3+1], out[x*3+2] = linear16[r>>8], linear16[g>>8], linear16[bl>>8]
		}
	}
}

// cubeFromHald dựng lại lưới 64³ từ hald PNG mà thiết bị dùng.
//
// Server chỉ lưu hald chứ không lưu .cube gốc. Nội suy trilinear trên lưới này là
// đúng phép toán shader làm, nên bản xuất khớp với ảnh người dùng thấy trên máy.
func cubeFromHald(data []byte) (*lut.Cube, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("đọc hald: %w", err)
	}
	if cfg.Width != lut.HaldDim || cfg.Height != lut.HaldDim {
		return nil, fmt.Errorf("hald phải là %d×%d, nhận %d×%d", lut.HaldDim, lut.HaldDim, cfg.Width, cfg.Height)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("đọc hald: %w", err)
	}
	n, ok := img.(*image.NRGBA)
	if !ok {
		n = image.NewNRGBA(img.Bounds())
		draw.Draw(n, n.Rect, img, img.Bounds().Min, draw.Src)
	}

	const N, T = lut.HaldSize, lut.HaldTiles
	c := &lut.Cube{Size: N, DomainMax: lut.RGB{R: 1, G: 1, B: 1}, Data: make([]lut.RGB, 0, N*N*N)}
	for b := 0; b < N; b++ {
		for g := 0; g < N; g++ {
			o := n.PixOffset((b%T)*N, (b/T)*N+g)
			for r := 0; r < N; r++ {
				p := n.Pix[o+r*4:]
				c.Data = append(c.Data, lut.RGB{
					R: float32(p[0]) / 255, G: float32(p[1]) / 255, B: float32(p[2]) / 255,
				})
			}
		}
	}
	return c, nil
}
