package provenance

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
)

const (
	// MaxPixels chặn "bom giải nén": file vài KB khai kích thước hàng tỷ pixel.
	MaxPixels = 64_000_000
	// MaxProgressivePixels thấp hơn nhiều vì image/jpeg giữ hệ số DCT dạng int32,
	// tới khoảng 12 byte mỗi pixel (cùng ngưỡng với export).
	MaxProgressivePixels = 25_000_000
)

// DigestJPEG tính SHA-256 của ảnh theo quy tắc pixels-rgb8-v1:
//
//	"SHA256(\"hfoto-provenance-pixels-v1\\n\" || width(u32 BE) || height(u32 BE) ||
//	  các pixel RGB 8-bit, hàng trước cột sau)"
//
// Pixel lấy từ ảnh ĐÃ giải mã bằng image/jpeg (YCbCr -> RGB theo BT.601 như
// color.YCbCrToRGB), bỏ qua EXIF orientation. Nhờ vậy ghi lại EXIF/XMP hay đổi
// thứ tự đoạn metadata không đổi digest, còn sửa một pixel hoặc nén lại JPEG
// (kể cả cùng chất lượng) là khác digest.
func DigestJPEG(data []byte) (string, error) {
	if !IsJPEG(data) {
		return "", ErrNotJPEG
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrCorruptJPEG, err)
	}
	px := int64(cfg.Width) * int64(cfg.Height)
	if px <= 0 || px > MaxPixels {
		return "", ErrTooLarge
	}
	progressive := false
	if err := walkHeader(data, func(marker byte, _, _ []byte) error {
		switch marker {
		case 0xC2, 0xC6, 0xCA, 0xCE:
			progressive = true
		}
		return nil
	}); err != nil {
		return "", err
	}
	if progressive && px > MaxProgressivePixels {
		return "", ErrTooLarge
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrCorruptJPEG, err)
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	hsh := sha256.New()
	hsh.Write([]byte("hfoto-provenance-pixels-v1\n"))
	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[:4], uint32(w))
	binary.BigEndian.PutUint32(hdr[4:], uint32(h))
	hsh.Write(hdr[:])

	row := make([]byte, w*3)
	for y := 0; y < h; y++ {
		fillRGBRow(img, b, b.Min.Y+y, row)
		hsh.Write(row)
	}
	return hex.EncodeToString(hsh.Sum(nil)), nil
}

// fillRGBRow ghi một hàng RGB 8-bit. Cùng phép chuyển màu với color.YCbCrToRGB
// mà image/jpeg dùng, nhưng tránh gọi At() từng pixel qua interface.
func fillRGBRow(img image.Image, b image.Rectangle, y int, out []byte) {
	switch im := img.(type) {
	case *image.YCbCr:
		for x := 0; x < b.Dx(); x++ {
			yi, ci := im.YOffset(b.Min.X+x, y), im.COffset(b.Min.X+x, y)
			r, g, bl := color.YCbCrToRGB(im.Y[yi], im.Cb[ci], im.Cr[ci])
			out[x*3], out[x*3+1], out[x*3+2] = r, g, bl
		}
	case *image.Gray:
		for x := 0; x < b.Dx(); x++ {
			v := im.Pix[im.PixOffset(b.Min.X+x, y)]
			out[x*3], out[x*3+1], out[x*3+2] = v, v, v
		}
	default:
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := img.At(b.Min.X+x, y).RGBA()
			out[x*3], out[x*3+1], out[x*3+2] = uint8(r>>8), uint8(g>>8), uint8(bl>>8)
		}
	}
}
