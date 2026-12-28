package watermark

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	xdraw "golang.org/x/image/draw"
)

// Logo đóng dấu là ảnh raster của studio. Các trần dưới đây chặn ảnh khổng lồ và
// "bom giải nén": một file vài chục KB khai kích thước hàng trăm triệu pixel.
const (
	MaxLogoBytes  = 2 << 20
	MaxLogoEdge   = 2048
	MaxLogoPixels = 4_000_000
	// PNG lưu lại không nén mất dữ liệu: ảnh chụp nhiều chi tiết có thể phình to
	// dù file gốc (JPEG) nhỏ. Logo thật là hình vẽ nên hiếm khi tới gần mức này.
	MaxLogoPNG = 6 << 20

	MinLogoScale   = 0.08
	MaxLogoScale   = 0.5
	MinLogoOpacity = 0.1
	MaxLogoOpacity = 1.0

	DefaultLogoScale    = 0.22
	DefaultLogoOpacity  = 0.85
	DefaultLogoPosition = PosBottomLeft
)

// Position là góc đặt logo. Chữ đóng dấu luôn ở góc phải dưới; logo mặc định góc
// trái dưới, nhưng người dùng chọn được cả năm vị trí.
type Position string

const (
	PosTopLeft     Position = "top-left"
	PosTopRight    Position = "top-right"
	PosBottomLeft  Position = "bottom-left"
	PosBottomRight Position = "bottom-right"
	PosCenter      Position = "center"
)

func (p Position) Valid() bool {
	switch p {
	case PosTopLeft, PosTopRight, PosBottomLeft, PosBottomRight, PosCenter:
		return true
	}
	return false
}

// LogoConfig là vị trí và độ đậm của logo. Luôn đã qua CleanLogoConfig.
type LogoConfig struct {
	Position Position `json:"position"`
	// Scale là bề rộng logo chia cho cạnh NGẮN của ảnh.
	Scale float64 `json:"scale"`
	// Opacity nhân vào kênh alpha của logo, 1 là giữ nguyên.
	Opacity float64 `json:"opacity"`
}

// CleanLogoConfig kiểm tra tuỳ chọn do client gửi. Bỏ trống trường nào thì dùng
// mặc định; gửi số 0 tường minh là sai khoảng và bị từ chối (chứ không âm thầm
// thành mặc định).
func CleanLogoConfig(position string, scale, opacity *float64) (LogoConfig, error) {
	c := LogoConfig{Position: DefaultLogoPosition, Scale: DefaultLogoScale, Opacity: DefaultLogoOpacity}
	if position != "" {
		c.Position = Position(position)
		if !c.Position.Valid() {
			return LogoConfig{}, fmt.Errorf("vị trí logo phải là một trong top-left, top-right, bottom-left, bottom-right, center")
		}
	}
	check := func(name string, v float64, lo, hi float64) error {
		if math.IsNaN(v) || v < lo || v > hi {
			return fmt.Errorf("%s phải trong khoảng %g..%g", name, lo, hi)
		}
		return nil
	}
	if scale != nil {
		if err := check("tỉ lệ logo", *scale, MinLogoScale, MaxLogoScale); err != nil {
			return LogoConfig{}, err
		}
		c.Scale = *scale
	}
	if opacity != nil {
		if err := check("độ rõ logo", *opacity, MinLogoOpacity, MaxLogoOpacity); err != nil {
			return LogoConfig{}, err
		}
		c.Opacity = *opacity
	}
	return c, nil
}

// LogoImage là logo sau khi đã giải mã, chuẩn hoá và mã hoá lại.
type LogoImage struct {
	PNG           []byte
	Width, Height int
	SHA256        []byte
}

// NormalizeLogo nhận PNG hoặc JPEG do người dùng tải lên và trả PNG chuẩn hoá.
//
// Re-encode toàn bộ thay vì lưu file gốc: EXIF, ICC, chú thích và chunk lạ đều
// biến mất, chỉ còn pixel 8-bit RGBA (NRGBA). Ảnh không còn profile màu nào thì
// mọi trình xem đều hiểu là sRGB — đó là chuẩn sRGB được nhắc trong tài liệu.
// Ảnh hỏng hoặc cắt cụt bị từ chối ở bước giải mã, không lưu phần đọc được.
func NormalizeLogo(data []byte) (LogoImage, error) {
	return NormalizeImage(data, "logo")
}

// NormalizeImage là quy tắc chuẩn hoá dùng chung cho ảnh thương hiệu (logo đóng
// dấu, logo album, ảnh bìa): cùng trần và cùng đường loại bỏ metadata. Nhãn chỉ
// đổi câu báo lỗi để người dùng biết ảnh nào bị từ chối.
func NormalizeImage(data []byte, label string) (LogoImage, error) {
	if len(data) == 0 {
		return LogoImage{}, fmt.Errorf("ảnh %s rỗng", label)
	}
	if len(data) > MaxLogoBytes {
		return LogoImage{}, fmt.Errorf("%s lớn hơn %d MB", label, MaxLogoBytes>>20)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg") {
		return LogoImage{}, fmt.Errorf("%s phải là ảnh PNG hoặc JPEG hợp lệ", label)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return LogoImage{}, fmt.Errorf("%s không có kích thước hợp lệ", label)
	}
	if cfg.Width > MaxLogoEdge || cfg.Height > MaxLogoEdge {
		return LogoImage{}, fmt.Errorf("%s %d×%d quá lớn, mỗi cạnh tối đa %d px", label, cfg.Width, cfg.Height, MaxLogoEdge)
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxLogoPixels {
		return LogoImage{}, fmt.Errorf("%s %d×%d vượt quá %d triệu pixel", label, cfg.Width, cfg.Height, MaxLogoPixels/1_000_000)
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return LogoImage{}, fmt.Errorf("%s bị hỏng hoặc cắt cụt", label)
	}
	b := img.Bounds()
	if b.Dx() != cfg.Width || b.Dy() != cfg.Height {
		return LogoImage{}, fmt.Errorf("%s bị hỏng hoặc cắt cụt", label)
	}
	out := image.NewNRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
	draw.Draw(out, out.Rect, img, b.Min, draw.Src)

	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return LogoImage{}, fmt.Errorf("mã hoá %s: %w", label, err)
	}
	if buf.Len() > MaxLogoPNG {
		return LogoImage{}, fmt.Errorf("%s quá nhiều chi tiết: PNG sau khi chuẩn hoá vượt %d MB, hãy dùng ảnh nhỏ hoặc đơn giản hơn", label, MaxLogoPNG>>20)
	}
	sum := sha256.Sum256(buf.Bytes())
	return LogoImage{PNG: buf.Bytes(), Width: cfg.Width, Height: cfg.Height, SHA256: sum[:]}, nil
}

// DrawLogo vẽ logo lên dst. pos phải hợp lệ, scale và opacity trong khoảng cho phép.
//
// Bề rộng đích là scale × cạnh NGẮN của ảnh, chiều cao giữ đúng tỉ lệ logo. Ảnh
// quá nhỏ để logo có dù chỉ 1 px thì bỏ qua (không phải lỗi), cũng như logo quá
// cao: mọi thứ được kẹp trong dst, không bao giờ tràn ra ngoài.
func DrawLogo(dst draw.Image, logo image.Image, pos Position, scale, opacity float64) error {
	if dst == nil {
		return errors.New("ảnh đích rỗng")
	}
	db := dst.Bounds()
	if db.Empty() {
		return errors.New("ảnh đích rỗng")
	}
	if logo == nil || logo.Bounds().Empty() {
		return errors.New("logo rỗng")
	}
	if !pos.Valid() {
		return fmt.Errorf("vị trí logo không hợp lệ: %q", pos)
	}
	if math.IsNaN(scale) || scale < MinLogoScale || scale > MaxLogoScale {
		return fmt.Errorf("tỉ lệ logo phải trong khoảng %g..%g", MinLogoScale, MaxLogoScale)
	}
	if math.IsNaN(opacity) || opacity < MinLogoOpacity || opacity > MaxLogoOpacity {
		return fmt.Errorf("độ rõ logo phải trong khoảng %g..%g", MinLogoOpacity, MaxLogoOpacity)
	}

	lb := logo.Bounds()
	short := float64(min(db.Dx(), db.Dy()))
	fw := short * scale
	w := int(math.Round(fw))
	if w < 1 {
		return nil
	}
	h := int(math.Round(fw * float64(lb.Dy()) / float64(lb.Dx())))
	if h < 1 {
		h = 1
	}
	margin := int(short*marginRatio + 0.5)
	// Logo rất cao (hoặc ảnh rất hẹp) có thể vượt cạnh còn lại; thu lại cho vừa
	// thay vì cắt mất một phần logo hay tràn ra ngoài ảnh.
	if maxH := max(1, db.Dy()-2*margin); h > maxH {
		w = max(1, int(math.Round(float64(w)*float64(maxH)/float64(h))))
		h = maxH
	}
	if maxW := max(1, db.Dx()-2*margin); w > maxW {
		h = max(1, int(math.Round(float64(h)*float64(maxW)/float64(w))))
		w = maxW
	}

	var x, y int
	switch pos {
	case PosTopLeft:
		x, y = db.Min.X+margin, db.Min.Y+margin
	case PosTopRight:
		x, y = db.Max.X-margin-w, db.Min.Y+margin
	case PosBottomLeft:
		x, y = db.Min.X+margin, db.Max.Y-margin-h
	case PosBottomRight:
		x, y = db.Max.X-margin-w, db.Max.Y-margin-h
	case PosCenter:
		x, y = db.Min.X+(db.Dx()-w)/2, db.Min.Y+(db.Dy()-h)/2
	}
	x = min(max(x, db.Min.X), db.Max.X-w)
	y = min(max(y, db.Min.Y), db.Max.Y-h)

	// CatmullRom chứ không ApproxBiLinear: logo là nét chữ và đường viền sắc, hạ
	// cấp bằng bilinear gần nhất làm nhoè mép. Chi phí tỉ lệ với số pixel ĐÍCH —
	// tối đa 0,5 × cạnh ngắn của bản preview (~2MP) — nên chỉ vài chục ms mỗi lần
	// dựng; bộ đệm tạm của kernel bị giải phóng ngay sau khi vẽ.
	//
	// Thu vào RGBA (alpha đã nhân sẵn) chứ không NRGBA: phép nội suy trộn pixel
	// trong không gian nhân sẵn, nếu không quầng trong suốt sẽ kéo màu RGB rác của
	// pixel trong suốt vào mép logo.
	scaled := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.CatmullRom.Scale(scaled, scaled.Rect, logo, lb, xdraw.Src, nil)
	composite(dst, image.Rect(x, y, x+w, y+h), scaled, opacity)
	return nil
}

// composite phủ ảnh RGBA đã nhân sẵn lên dst với hệ số opacity, theo Porter-Duff
// Over. dst RGBA là nhân sẵn, NRGBA là chưa nhân — nhầm hai dạng này là lỗi kinh
// điển làm logo mờ đi hoặc sáng rực khi đặt lên nền trong suốt.
func composite(dst draw.Image, r image.Rectangle, src *image.RGBA, opacity float64) {
	var op [256]uint8
	for i := range op {
		op[i] = uint8(math.Round(float64(i) * opacity))
	}
	switch d := dst.(type) {
	case *image.RGBA:
		for y := 0; y < r.Dy(); y++ {
			sp := src.Pix[y*src.Stride:]
			for x := 0; x < r.Dx(); x++ {
				p := sp[x*4 : x*4+4]
				sa := op[p[3]]
				if sa == 0 {
					continue
				}
				sr, sg, sb := int(op[p[0]]), int(op[p[1]]), int(op[p[2]])
				o := d.PixOffset(r.Min.X+x, r.Min.Y+y)
				dp := d.Pix[o : o+4]
				inv := 255 - int(sa)
				dp[0] = uint8((sr*255 + int(dp[0])*inv + 127) / 255)
				dp[1] = uint8((sg*255 + int(dp[1])*inv + 127) / 255)
				dp[2] = uint8((sb*255 + int(dp[2])*inv + 127) / 255)
				dp[3] = uint8((int(sa)*255 + int(dp[3])*inv + 127) / 255)
			}
		}
	case *image.NRGBA:
		for y := 0; y < r.Dy(); y++ {
			sp := src.Pix[y*src.Stride:]
			for x := 0; x < r.Dx(); x++ {
				p := sp[x*4 : x*4+4]
				sa := int(op[p[3]])
				if sa == 0 {
					continue
				}
				sr, sg, sb := int(op[p[0]]), int(op[p[1]]), int(op[p[2]])
				o := d.PixOffset(r.Min.X+x, r.Min.Y+y)
				dp := d.Pix[o : o+4]
				da := int(dp[3])
				// Đưa nền về nhân sẵn rồi trộn, sau đó bỏ nhân sẵn để ghi lại.
				dr := (int(dp[0])*da + 127) / 255
				dg := (int(dp[1])*da + 127) / 255
				db := (int(dp[2])*da + 127) / 255
				inv := 255 - sa
				or := (sr*255 + dr*inv + 127) / 255
				og := (sg*255 + dg*inv + 127) / 255
				ob := (sb*255 + db*inv + 127) / 255
				oa := (sa*255 + da*inv + 127) / 255
				if oa == 0 {
					dp[0], dp[1], dp[2], dp[3] = 0, 0, 0, 0
					continue
				}
				un := func(v int) uint8 { return uint8(min(255, (v*255+oa/2)/oa)) }
				dp[0], dp[1], dp[2], dp[3] = un(or), un(og), un(ob), uint8(oa)
			}
		}
	default:
		for y := 0; y < r.Dy(); y++ {
			sp := src.Pix[y*src.Stride:]
			for x := 0; x < r.Dx(); x++ {
				p := sp[x*4 : x*4+4]
				sa := int(op[p[3]])
				if sa == 0 {
					continue
				}
				sr, sg, sb := int(op[p[0]]), int(op[p[1]]), int(op[p[2]])
				ax, ay := r.Min.X+x, r.Min.Y+y
				cr, cg, cb, ca := dst.At(ax, ay).RGBA()
				da := int(ca >> 8)
				dr, dg, db := int(cr>>8), int(cg>>8), int(cb>>8)
				inv := 255 - sa
				or := (sr*255 + dr*inv + 127) / 255
				og := (sg*255 + dg*inv + 127) / 255
				ob := (sb*255 + db*inv + 127) / 255
				oa := (sa*255 + da*inv + 127) / 255
				if oa == 0 {
					dst.Set(ax, ay, color.NRGBA{})
					continue
				}
				un := func(v int) uint8 { return uint8(min(255, (v*255+oa/2)/oa)) }
				dst.Set(ax, ay, color.NRGBA{R: un(or), G: un(og), B: un(ob), A: uint8(oa)})
			}
		}
	}
}
