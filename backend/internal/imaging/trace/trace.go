// Package trace nhúng một mã truy vết vô hình vào ảnh JPEG theo từng đường link
// album, để nhiếp ảnh gia tìm lại link nào đã làm lộ ảnh.
//
// Cách hoạt động: chia vùng giữa ảnh thành các ô TileSize×TileSize pixel. Mỗi ô
// mang một bit của khối mã 8 byte (5 byte mã link + 3 byte kiểm tra) bằng cách
// cộng một hoa văn cosin hai chiều tần số thấp, biên độ nhỏ, lên cả ba kênh màu
// cùng lúc. Bit được rải bằng hàm băm theo toạ độ ô nên mỗi bit nằm ở nhiều ô rải
// khắp ảnh. Giải mã cộng tương quan (mềm) theo từng bit rồi đối chiếu CRC.
//
// Vì sao chọn hoa văn tần số thấp chứ không QIM trên hệ số DCT 8×8: nén lại JPEG
// và đổi kích thước làm lệch lưới khối 8×8, còn hoa văn trải trên 32 pixel thì
// chịu được cả hai; đổi sáng/tương phản chỉ nhân biên độ, dấu tương quan không đổi.
package trace

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
)

const (
	// TileSize là cạnh ô mang một bit. Đủ lớn để nén JPEG q80 và đổi kích thước
	// không xoá hoa văn, đủ nhỏ để ảnh cạnh ngắn 800 px có hàng trăm ô.
	TileSize = 32

	// CodeBytes là độ dài mã link. 40 bit: một nhiếp ảnh gia có vài nghìn link thì
	// xác suất trùng cũng dưới 1/100 triệu, còn ảnh nhỏ vẫn đủ chỗ lặp.
	CodeBytes = 5
	// payloadBytes = mã + 3 byte kiểm tra (24 bit thấp của CRC-32). CRC để một lần
	// giải mã ngẫu nhiên không bị coi là hợp lệ; lúc xác minh còn so khớp đúng mã.
	payloadBytes = CodeBytes + 3
	payloadBits  = payloadBytes * 8

	// MinTiles: ít nhất 2× số bit để mỗi bit có mặt nhiều lần; dưới ngưỡng này ảnh
	// quá nhỏ để nhúng đáng tin nên thôi, thà không có dấu còn hơn đọc nhầm.
	MinTiles = 2 * payloadBits

	// amplitude là biên độ hoa văn trên thang 8-bit. 3 mức cho PSNR khoảng 44 dB
	// trên ảnh thường và vẫn sống qua nén q60 + thu/phóng 0.8–1.25 (trace_test.go).
	amplitude = 3.0

	// Khoảng tỉ lệ ảnh giải mã thử. Ảnh nghi rò rỉ có thể đã bị thu/phóng 0.8–1.25;
	// nới thêm hai đầu cho sai số làm tròn kích thước. Bước 0.005 là mức lớn nhất
	// còn giữ căn lưới lệch dưới nửa ô ở ảnh rộng 2000 px.
	minScale = 0.78
	maxScale = 1.28
	// Ảnh nhỏ (≤ 1100 px, đúng cỡ ảnh module chọn ảnh trả về) thử thêm xuống 0.30:
	// ứng dụng thu ảnh dày đặc hơn 1024 px có thể rơi xuống 640 px (tỉ lệ ~0.31).
	// Chỉ mở rộng cho ảnh nhỏ để ảnh lớn không tốn CPU/phóng to vô ích.
	smallScale   = 0.30
	smallMaxEdge = 1100
	scaleStep    = 0.005

	// Trần cho ảnh tải lên gửi đi xác minh: chặn ảnh khổng lồ và bom giải nén.
	// 8 MB đủ cho ảnh PNG 1024 px lớn nhất mà module chọn ảnh trả về, và cho một
	// ảnh JPEG tải về cỡ preview.
	MaxBytes  = 8 << 20
	MaxPixels = 12_000_000
)

// Code là mã truy vết của một link.
type Code [CodeBytes]byte

func (c Code) String() string { return hex.EncodeToString(c[:]) }

// Derive suy ra mã cho shareID bằng HMAC với khoá của máy chủ. Tách bằng nhãn
// riêng để khoá đang dùng cho mã hoá lưu trữ không vô tình bị dùng nhầm ngữ cảnh.
func Derive(key []byte, shareID string) Code {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("hfoto/leak-trace/v1\x00"))
	mac.Write([]byte(shareID))
	var c Code
	copy(c[:], mac.Sum(nil))
	return c
}

// ErrTooLarge: ảnh vượt trần byte hoặc số pixel cho phép; handler trả lỗi rõ
// thay vì để bộ giải mã chiếm hết bộ nhớ.
var ErrTooLarge = errors.New("ảnh quá lớn để xác minh")

// ErrUnsupported: không phải JPEG/PNG, hoặc file hỏng không giải mã được.
var ErrUnsupported = errors.New("chỉ nhận ảnh JPEG hoặc PNG hợp lệ")

var cosTab = func() [TileSize]float64 {
	var t [TileSize]float64
	for i := range t {
		// Nửa chu kỳ cos: tổng bằng 0 nên thành phần sáng đều của ô tự triệt tiêu.
		t[i] = math.Cos(math.Pi * (float64(i) + 0.5) / TileSize)
	}
	return t
}()

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// tileBitSign gán bit và dấu ký cho ô tại (tx, ty).
//
// Chỉ số bit là hàm tuyến tính của TOẠ ĐỘ, không phụ thuộc số cột ô: lúc giải mã
// sai số tỉ lệ có thể làm mất/thêm một cột ô ở mép phải, nếu đánh số theo hàng thì
// cả phần còn lại lệch bit. Bước nhảy 15 khi đi xuống dòng trải đủ 64 bit trên mọi
// lưới từ MinTiles ô trở lên; dấu ký lấy từ hàm băm để hoa văn không cộng hưởng
// với gradient tự nhiên của ảnh.
func tileBitSign(tx, ty int) (int, float64) {
	h := splitmix64(uint64(uint32(tx))<<32 | uint64(uint32(ty)))
	bit := (tx + 15*ty) % payloadBits
	if (h>>24)&1 == 1 {
		return bit, 1
	}
	return bit, -1
}

func encodePayload(c Code) (out [payloadBytes]byte) {
	copy(out[:CodeBytes], c[:])
	sum := crc32.ChecksumIEEE(c[:]) & 0xFFFFFF
	out[CodeBytes], out[CodeBytes+1], out[CodeBytes+2] = byte(sum>>16), byte(sum>>8), byte(sum)
	return out
}

func decodePayload(p [payloadBytes]byte) (Code, bool) {
	var c Code
	copy(c[:], p[:CodeBytes])
	sum := crc32.ChecksumIEEE(c[:]) & 0xFFFFFF
	want := uint32(p[CodeBytes])<<16 | uint32(p[CodeBytes+1])<<8 | uint32(p[CodeBytes+2])
	return c, sum == want
}

func payloadBit(p [payloadBytes]byte, i int) int { return int(p[i/8]>>(7-i%8)) & 1 }

// Embed cộng mã vào dst (đang là RGBA đục) tại chỗ. Trả false khi ảnh quá nhỏ để
// mang đủ số vòng lặp mỗi bit; ảnh khi đó giữ nguyên.
func Embed(dst *image.RGBA, code Code) bool {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	nx, ny := w/TileSize, h/TileSize
	if nx*ny < MinTiles {
		return false
	}
	payload := encodePayload(code)
	for ty := 0; ty < ny; ty++ {
		for tx := 0; tx < nx; tx++ {
			bitIdx, sign := tileBitSign(tx, ty)
			val := sign * amplitude * float64(2*payloadBit(payload, bitIdx)-1)
			x0, y0 := b.Min.X+tx*TileSize, b.Min.Y+ty*TileSize
			for y := 0; y < TileSize; y++ {
				cy := val * cosTab[y]
				o := dst.PixOffset(x0, y0+y)
				for x := 0; x < TileSize; x++ {
					add := cy * cosTab[x]
					p := dst.Pix[o : o+4 : o+4]
					p[0] = clamp8(float64(p[0]) + add)
					p[1] = clamp8(float64(p[1]) + add)
					p[2] = clamp8(float64(p[2]) + add)
					o += 4
				}
			}
		}
	}
	return true
}

func clamp8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

// DecodeBytes giải mã ảnh tải lên (JPEG hoặc PNG) rồi tìm mã truy vết.
//
// PNG được nhận vì module chọn ảnh trên iOS trả ảnh đã thu nhỏ dạng PNG, còn
// ảnh chụp màn hình cũng thường là PNG. PNG không làm mất dấu: nó không nén mất
// dữ liệu, chỉ khác tỉ lệ nếu ảnh đã bị thu nhỏ (xem DecodeImage).
// ok=false nghĩa là không có mã nào vượt kiểm tra toàn vẹn.
func DecodeBytes(data []byte) (code Code, ok bool, err error) {
	if len(data) > MaxBytes {
		return Code{}, false, ErrTooLarge
	}
	head := data
	if len(head) > 8 {
		head = head[:8]
	}
	switch {
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
	case bytes.HasPrefix(head, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
	default:
		return Code{}, false, ErrUnsupported
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return Code{}, false, ErrUnsupported
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return Code{}, false, ErrTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Code{}, false, ErrUnsupported
	}
	code, ok = DecodeImage(img)
	return code, ok, nil
}

// DecodeImage tìm mã trong ảnh đã giải mã, thử nhiều tỉ lệ vì ảnh bị lộ có thể đã
// bị thu/phóng. Ảnh chưa đổi kích thước được thử trước (không tốn bước nội suy).
func DecodeImage(img image.Image) (Code, bool) {
	plane, w, h := lumaPlane(img)
	if w < TileSize || h < TileSize {
		return Code{}, false
	}
	if c, ok := correlate(plane, w, h); ok {
		return c, true
	}
	// Thử từ 1.0 ra hai phía để ảnh gần như nguyên gốc thoát sớm.
	low := minScale
	if max(w, h) <= smallMaxEdge {
		low = smallScale
	}
	maxK := int(math.Floor(math.Max(1-low, maxScale-1) / scaleStep))
	for k := 1; k <= maxK; k++ {
		for _, s := range []float64{1 - float64(k)*scaleStep, 1 + float64(k)*scaleStep} {
			if s < low-1e-9 || s > maxScale+1e-9 {
				continue
			}
			gw := int(math.Round(float64(w) / s))
			gh := int(math.Round(float64(h) / s))
			if gw < TileSize || gh < TileSize || (gw/TileSize)*(gh/TileSize) < MinTiles {
				continue
			}
			res := resample(plane, w, h, gw, gh)
			if c, ok := correlate(res, gw, gh); ok {
				return c, true
			}
		}
	}
	return Code{}, false
}

// lumaPlane đổi ảnh về mặt phẳng độ sáng float32 (0..255). Dùng độ sáng kiểu
// JPEG để ảnh đã giải mã *image.YCbCr đi thẳng, không qua chuyển màu.
func lumaPlane(img image.Image) ([]float32, int, int) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]float32, w*h)
	put := func(x, y int, v float32) { out[y*w+x] = v }
	switch m := img.(type) {
	case *image.YCbCr:
		for y := 0; y < h; y++ {
			row := (y+b.Min.Y-m.Rect.Min.Y)*m.YStride + (b.Min.X - m.Rect.Min.X)
			for x := 0; x < w; x++ {
				put(x, y, float32(m.Y[row+x]))
			}
		}
	case *image.Gray:
		for y := 0; y < h; y++ {
			row := (y+b.Min.Y-m.Rect.Min.Y)*m.Stride + (b.Min.X - m.Rect.Min.X)
			for x := 0; x < w; x++ {
				put(x, y, float32(m.Pix[row+x]))
			}
		}
	case *image.RGBA:
		for y := 0; y < h; y++ {
			o := m.PixOffset(b.Min.X, b.Min.Y+y)
			for x := 0; x < w; x++ {
				put(x, y, 0.299*float32(m.Pix[o])+0.587*float32(m.Pix[o+1])+0.114*float32(m.Pix[o+2]))
				o += 4
			}
		}
	case *image.NRGBA:
		// RGBA gốc có alpha nhân sẵn; nếu ảnh đục thì công thức giống trên.
		for y := 0; y < h; y++ {
			o := m.PixOffset(b.Min.X, b.Min.Y+y)
			for x := 0; x < w; x++ {
				a := float32(m.Pix[o+3]) / 255
				put(x, y, a*(0.299*float32(m.Pix[o])+0.587*float32(m.Pix[o+1])+0.114*float32(m.Pix[o+2])))
				o += 4
			}
		}
	default:
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				put(x, y, float32(0.299*float64(r>>8)+0.587*float64(g>>8)+0.114*float64(bl>>8)))
			}
		}
	}
	return out, w, h
}

// resample thu ảnh độ sáng về kích thước gw×gh bằng bilinear tách hai chiều.
func resample(src []float32, w, h, gw, gh int) []float32 {
	if gw == w && gh == h {
		return src
	}
	tmp := make([]float32, h*gw)
	x0 := make([]int, gw)
	x1 := make([]int, gw)
	fx := make([]float32, gw)
	for x := 0; x < gw; x++ {
		sx := (float64(x)+0.5)*float64(w)/float64(gw) - 0.5
		if sx < 0 {
			sx = 0
		}
		if sx > float64(w-1) {
			sx = float64(w - 1)
		}
		i := int(sx)
		j := min(i+1, w-1)
		x0[x], x1[x], fx[x] = i, j, float32(sx-float64(i))
	}
	for y := 0; y < h; y++ {
		row := src[y*w : (y+1)*w]
		out := tmp[y*gw : (y+1)*gw]
		for x := 0; x < gw; x++ {
			a, b := row[x0[x]], row[x1[x]]
			out[x] = a + (b-a)*fx[x]
		}
	}
	dst := make([]float32, gw*gh)
	for y := 0; y < gh; y++ {
		sy := (float64(y)+0.5)*float64(h)/float64(gh) - 0.5
		if sy < 0 {
			sy = 0
		}
		if sy > float64(h-1) {
			sy = float64(h - 1)
		}
		i := int(sy)
		j := min(i+1, h-1)
		f := float32(sy - float64(i))
		a, b := tmp[i*gw:(i+1)*gw], tmp[j*gw:(j+1)*gw]
		out := dst[y*gw : (y+1)*gw]
		for x := 0; x < gw; x++ {
			out[x] = a[x] + (b[x]-a[x])*f
		}
	}
	return dst
}

// correlate cộng tương quan từng ô vào 64 bit rồi kiểm CRC.
func correlate(plane []float32, w, h int) (Code, bool) {
	nx, ny := w/TileSize, h/TileSize
	if nx*ny < MinTiles {
		return Code{}, false
	}
	var acc [payloadBits]float64
	for ty := 0; ty < ny; ty++ {
		y0 := ty * TileSize
		for tx := 0; tx < nx; tx++ {
			x0 := tx * TileSize
			var sum float64
			for y := 0; y < TileSize; y++ {
				cy := cosTab[y]
				row := plane[(y0+y)*w+x0 : (y0+y)*w+x0+TileSize]
				for x := 0; x < TileSize; x++ {
					sum += float64(row[x]) * cy * cosTab[x]
				}
			}
			bit, sign := tileBitSign(tx, ty)
			acc[bit] += sign * sum
		}
	}
	var payload [payloadBytes]byte
	for i := 0; i < payloadBits; i++ {
		if acc[i] > 0 {
			payload[i/8] |= 1 << (7 - i%8)
		}
	}
	return decodePayload(payload)
}
