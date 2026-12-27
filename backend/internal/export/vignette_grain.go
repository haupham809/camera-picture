package export

import (
	"image"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
)

// applyVignetteGrain áp tối góc rồi hạt phim lên toàn bộ ảnh đã dựng.
//
// Chạy sau màu/LUT và trên dst — ảnh ĐÃ cắt và xoay — nên cả hai hiệu ứng bám đúng
// khung người xem thấy chứ không theo ảnh gốc. Trước dấu để chữ/logo không bị hạt.
// Hai cường độ đều 0 thì không chạm vào một byte nào.
func applyVignetteGrain(dst *image.RGBA, a adjust.Adjustments, imageID string) {
	if dst == nil || (a.VignetteAmount == 0 && a.GrainAmount == 0) {
		return
	}
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return
	}
	seed := adjust.SeedFromImageID(imageID)
	short := float64(min(w, h))
	ax, ay := float64(w)/short, float64(h)/short
	for y := 0; y < h; y++ {
		v := (float64(y) + 0.5) / float64(h)
		row := dst.Pix[dst.PixOffset(b.Min.X, b.Min.Y+y):]
		for x := 0; x < w; x++ {
			u := (float64(x) + 0.5) / float64(w)
			o := x * 4
			r := float64(row[o]) / 255
			g := float64(row[o+1]) / 255
			bl := float64(row[o+2]) / 255
			r, g, bl = a.ApplyVignetteGrain(r, g, bl, seed, u, v, ax, ay)
			row[o], row[o+1], row[o+2] = quantize8(r), quantize8(g), quantize8(bl)
		}
	}
}
