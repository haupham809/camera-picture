package export

import (
	"context"
	"image"
	"image/color"
	"math"

	"github.com/hauph/camera/backend/internal/imaging/geometry"
)

// renderCropped vẽ ảnh đã cắt và xoay thẳng. Thay vì thu nhỏ từng dòng như đường
// cũ, mỗi pixel đầu ra ánh xạ ngược qua phép biến đổi hình học về một điểm trong
// nguồn rồi lấy mẫu bằng hạt nhân Lanczos3 hai chiều.
//
// Bộ nhớ được chặn theo hai cách, tuỳ kích thước:
//
//   - Ảnh vừa đủ nhỏ để giữ một bản đã thu theo LongEdge (tối đa maxWorkPixels):
//     thu trước bằng bộ thu nhỏ phân ly sẵn có, rồi xoay trên bản thu đó. Lúc đó
//     hạt nhân rộng 1 pixel nên mỗi pixel chỉ 7×7 điểm mẫu.
//   - Ảnh lớn hơn: đọc nguồn theo từng mảng đầu ra, mỗi mảng chỉ giữ đúng cửa sổ
//     nguồn cần dùng (≤ maxWindowPixels), nên không có bản sao toàn ảnh.
//
// Cùng một hạt nhân và cùng công thức với bộ thu nhỏ cũ; kết quả tất định.
const (
	// Đủ cho ảnh đã thu tới ~4000 px cạnh dài: 16M pixel × 6 byte = 96MB.
	maxWorkPixels = 16_000_000
	// Cửa sổ nguồn cho mỗi mảng ở đường đọc trực tiếp: 1,5M pixel × 6 byte = 9MB.
	maxWindowPixels = 1_500_000
	kernelPhases    = 4096
)

func renderCropped(ctx context.Context, src image.Image, v geometry.View, grade *grader, dst *image.RGBA) error {
	if src.Bounds().Empty() {
		return nil
	}
	if int64(v.RawW)*int64(v.RawH) <= maxWorkPixels {
		return renderCroppedViaWork(ctx, src, v, grade, dst)
	}
	return renderCroppedDirect(ctx, src, v, grade, dst)
}

// renderCroppedViaWork thu ảnh về kích thước làm việc (RawW×RawH, chưa đổi trục
// theo EXIF) rồi lấy mẫu từ bản thu đó. Vì đầu ra không bao giờ lớn hơn bản thu
// nhân Scale ≥ 1, hạt nhân luôn rộng 1 pixel — nhanh và không bị răng cưa.
func renderCroppedViaWork(ctx context.Context, src image.Image, v geometry.View, grade *grader, dst *image.RGBA) error {
	work := make([]uint16, v.RawW*v.RawH*3)
	rs := newResampler(src, v.RawW, v.RawH)
	row := make([]uint16, v.RawW*3)
	for y := 0; y < v.RawH; y++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		rs.row(y, row)
		copy(work[y*v.RawW*3:(y+1)*v.RawW*3], row)
	}
	// Toạ độ nguồn đầy đủ -> toạ độ chỉ số pixel trong bản đã thu, vẫn theo hệ
	// tâm-pixel-tại-số-nguyên.
	sx := float64(v.RawW) / float64(v.SrcW)
	sy := float64(v.RawH) / float64(v.SrcH)
	ax, bx := v.A*sx, v.B*sx
	cx := (v.C+0.5)*sx - 0.5
	ay, by := v.D*sy, v.E*sy
	cy := (v.F+0.5)*sy - 0.5
	width := math.Max(1, math.Max(math.Hypot(ax, ay), math.Hypot(bx, by)))
	if width < 1.001 {
		width = 1
	}
	win := &linearWindow{pix: work, w: v.RawW, h: v.RawH}
	return sampleAffine(ctx, win, ax, bx, cx, ay, by, cy, width, image.Rect(0, 0, v.OutW, v.OutH), dst, grade)
}

// renderCroppedDirect lấy mẫu thẳng từ ảnh nguồn theo từng mảng đầu ra. Mỗi mảng
// chỉ đọc cửa sổ nguồn bao quanh nó nên bộ nhớ tạm luôn bị chặn.
func renderCroppedDirect(ctx context.Context, src image.Image, v geometry.View, grade *grader, dst *image.RGBA) error {
	b := src.Bounds()
	width := v.Width
	half := int(math.Ceil(3 * width))
	// Chọn cỡ mảng sao cho cửa sổ nguồn không vượt trần.
	tile := 256
	for {
		ww := math.Abs(v.A)*float64(tile) + math.Abs(v.B)*float64(tile) + float64(2*half+2)
		wh := math.Abs(v.D)*float64(tile) + math.Abs(v.E)*float64(tile) + float64(2*half+2)
		if ww*wh <= maxWindowPixels || tile <= 16 {
			break
		}
		tile /= 2
	}
	var win *linearWindow
	for ty := 0; ty < v.OutH; ty += tile {
		for tx := 0; tx < v.OutW; tx += tile {
			if err := ctx.Err(); err != nil {
				return err
			}
			rect := image.Rect(tx, ty, min(tx+tile, v.OutW), min(ty+tile, v.OutH))
			// Bao hình của mảng trong toạ độ nguồn, cộng bán kính hạt nhân.
			r := float64(half) + 1
			minX, minY := math.Inf(1), math.Inf(1)
			maxX, maxY := math.Inf(-1), math.Inf(-1)
			for _, c := range [4][2]float64{
				{float64(rect.Min.X), float64(rect.Min.Y)},
				{float64(rect.Max.X), float64(rect.Min.Y)},
				{float64(rect.Min.X), float64(rect.Max.Y)},
				{float64(rect.Max.X), float64(rect.Max.Y)},
			} {
				sx := v.A*c[0] + v.B*c[1] + v.C
				sy := v.D*c[0] + v.E*c[1] + v.F
				minX, maxX = math.Min(minX, sx), math.Max(maxX, sx)
				minY, maxY = math.Min(minY, sy), math.Max(maxY, sy)
			}
			wx0 := max(0, int(math.Floor(minX-r)))
			wy0 := max(0, int(math.Floor(minY-r)))
			wx1 := min(v.SrcW-1, int(math.Ceil(maxX+r)))
			wy1 := min(v.SrcH-1, int(math.Ceil(maxY+r)))
			if wx1 < wx0 || wy1 < wy0 {
				// Mảng nằm ngoài ảnh (chỉ xảy ra với crop hỏng): tô đen.
				fillBlack(dst, rect)
				continue
			}
			w, h := wx1-wx0+1, wy1-wy0+1
			if win == nil || len(win.pix) < w*h*3 {
				win = &linearWindow{pix: make([]uint16, w*h*3)}
			}
			win.w, win.h = w, h
			loadWindow(src, b, wx0, wy0, w, h, win.pix[:w*h*3])
			if err := sampleAffine(ctx, win,
				v.A, v.B, v.C-float64(wx0), v.D, v.E, v.F-float64(wy0),
				width, rect, dst, grade); err != nil {
				return err
			}
		}
	}
	return nil
}

func fillBlack(dst *image.RGBA, rect image.Rectangle) {
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		o := dst.PixOffset(rect.Min.X, y)
		for x := rect.Min.X; x < rect.Max.X; x++ {
			dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = 0, 0, 0, 255
			o += 4
		}
	}
}

// linearWindow là ảnh nguồn dạng RGB tuyến tính 16-bit, đã cắt ra một cửa sổ.
type linearWindow struct {
	pix  []uint16
	w, h int
}

// kernelTable là trọng số Lanczos3 cho một bề rộng cố định, lập bảng theo pha
// của phần lẻ toạ độ mẫu. Mỗi hàng đã chuẩn hoá tổng bằng 1.
type kernelTable struct {
	half int
	taps int
	data []float32
}

func newKernelTable(width float64) *kernelTable {
	half := int(math.Ceil(3 * width))
	taps := 2*half + 1
	data := make([]float32, kernelPhases*taps)
	for p := 0; p < kernelPhases; p++ {
		frac := float64(p) / kernelPhases
		row := data[p*taps : (p+1)*taps]
		var sum float64
		for k := -half; k <= half; k++ {
			w := lanczos3((float64(k) - frac) / width)
			row[k+half] = float32(w)
			sum += w
		}
		if sum != 0 {
			inv := float32(1 / sum)
			for i := range row {
				row[i] *= inv
			}
		}
	}
	return &kernelTable{half: half, taps: taps, data: data}
}

func (k *kernelTable) row(sx float64) (base int, w []float32) {
	r := math.Floor(sx)
	frac := sx - r
	p := int(frac * kernelPhases)
	if p >= kernelPhases {
		p = kernelPhases - 1
	}
	return int(r), k.data[p*k.taps : (p+1)*k.taps]
}

// sampleAffine lấy mẫu cửa sổ nguồn cho vùng đầu ra rect. Hệ số ánh xạ tính theo
// toạ độ chỉ số pixel của cửa sổ (tâm pixel tại số nguyên):
//
//	sx = ax*x + bx*y + cx ; sy = ay*x + by*y + cy  (x, y là toạ độ MÉP pixel)
func sampleAffine(
	ctx context.Context,
	src *linearWindow,
	ax, bx, cx, ay, by, cy, width float64,
	rect image.Rectangle,
	dst *image.RGBA,
	grade *grader,
) error {
	kt := newKernelTable(width)
	half := kt.half
	sw, sh := src.w, src.h
	// Ảnh lớn: accumulator float32 đủ chính xác cho tổng ≤ 49 số hạng 16-bit.
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		fy := float64(y) + 0.5
		rowSX := ax*0.5 + bx*fy + cx
		rowSY := ay*0.5 + by*fy + cy
		dstRow := dst.Pix[dst.PixOffset(rect.Min.X, y):]
		o := 0
		for x := rect.Min.X; x < rect.Max.X; x++ {
			sx := rowSX + ax*float64(x)
			sy := rowSY + ay*float64(x)
			ix, wx := kt.row(sx)
			iy, wy := kt.row(sy)
			var r, g, b float32
			if ix-half >= 0 && ix+half < sw && iy-half >= 0 && iy+half < sh {
				base := iy - half
				for j := 0; j < kt.taps; j++ {
					wj := wy[j]
					p := ((base+j)*sw + ix - half) * 3
					var sr, sg, sb float32
					for i := 0; i < kt.taps; i++ {
						wi := wx[i]
						sr += wi * float32(src.pix[p])
						sg += wi * float32(src.pix[p+1])
						sb += wi * float32(src.pix[p+2])
						p += 3
					}
					r += wj * sr
					g += wj * sg
					b += wj * sb
				}
			} else {
				// Sát mép ảnh: bỏ điểm mẫu nằm ngoài rồi chuẩn hoá lại trọng số.
				var sumX, sumY float32
				for i := 0; i < kt.taps; i++ {
					if ii := ix - half + i; ii >= 0 && ii < sw {
						sumX += wx[i]
					}
				}
				for j := 0; j < kt.taps; j++ {
					jj := iy - half + j
					if jj < 0 || jj >= sh {
						continue
					}
					wj := wy[j]
					sumY += wj
					var sr, sg, sb float32
					for i := 0; i < kt.taps; i++ {
						ii := ix - half + i
						if ii < 0 || ii >= sw {
							continue
						}
						wi := wx[i]
						p := (jj*sw + ii) * 3
						sr += wi * float32(src.pix[p])
						sg += wi * float32(src.pix[p+1])
						sb += wi * float32(src.pix[p+2])
					}
					r += wj * sr
					g += wj * sg
					b += wj * sb
				}
				if sumX > 0 && sumY > 0 {
					inv := 1 / (sumX * sumY)
					r, g, b = r*inv, g*inv, b*inv
				} else {
					jj := min(sh-1, max(0, iy))
					ii := min(sw-1, max(0, ix))
					p := (jj*sw + ii) * 3
					r, g, b = float32(src.pix[p]), float32(src.pix[p+1]), float32(src.pix[p+2])
				}
			}
			lr := clamp16(r)
			lg := clamp16(g)
			lb := clamp16(b)
			rr, gg, bb := grade.at(lr, lg, lb)
			dstRow[o], dstRow[o+1], dstRow[o+2], dstRow[o+3] = rr, gg, bb, 255
			o += 4
		}
	}
	return nil
}

func clamp16(v float32) uint16 {
	if v <= 0 {
		return 0
	}
	if v >= 65535 {
		return 65535
	}
	return uint16(v + 0.5)
}

// loadWindow ghi cửa sổ [x0,x1)×[y0,y1) của ảnh nguồn thành RGB tuyến tính 16-bit.
func loadWindow(src image.Image, b image.Rectangle, x0, y0, w, h int, out []uint16) {
	ox, oy := b.Min.X, b.Min.Y
	switch im := src.(type) {
	case *image.YCbCr:
		for yy := 0; yy < h; yy++ {
			row := out[yy*w*3 : (yy+1)*w*3]
			sy := oy + y0 + yy
			for xx := 0; xx < w; xx++ {
				sx := ox + x0 + xx
				yi, ci := im.YOffset(sx, sy), im.COffset(sx, sy)
				r, g, bl := color.YCbCrToRGB(im.Y[yi], im.Cb[ci], im.Cr[ci])
				row[xx*3], row[xx*3+1], row[xx*3+2] = linear16[r], linear16[g], linear16[bl]
			}
		}
	case *image.Gray:
		for yy := 0; yy < h; yy++ {
			row := out[yy*w*3 : (yy+1)*w*3]
			sy := oy + y0 + yy
			for xx := 0; xx < w; xx++ {
				v := linear16[im.Pix[im.PixOffset(ox+x0+xx, sy)]]
				row[xx*3], row[xx*3+1], row[xx*3+2] = v, v, v
			}
		}
	case *image.RGBA:
		for yy := 0; yy < h; yy++ {
			row := out[yy*w*3 : (yy+1)*w*3]
			sy := oy + y0 + yy
			for xx := 0; xx < w; xx++ {
				p := im.Pix[im.PixOffset(ox+x0+xx, sy):]
				row[xx*3], row[xx*3+1], row[xx*3+2] = linear16[p[0]], linear16[p[1]], linear16[p[2]]
			}
		}
	case *image.NRGBA:
		for yy := 0; yy < h; yy++ {
			row := out[yy*w*3 : (yy+1)*w*3]
			sy := oy + y0 + yy
			for xx := 0; xx < w; xx++ {
				p := im.Pix[im.PixOffset(ox+x0+xx, sy):]
				row[xx*3], row[xx*3+1], row[xx*3+2] = linear16[p[0]], linear16[p[1]], linear16[p[2]]
			}
		}
	default:
		for yy := 0; yy < h; yy++ {
			row := out[yy*w*3 : (yy+1)*w*3]
			sy := oy + y0 + yy
			for xx := 0; xx < w; xx++ {
				r, g, bl, _ := src.At(ox+x0+xx, sy).RGBA()
				row[xx*3], row[xx*3+1], row[xx*3+2] = linear16[r>>8], linear16[g>>8], linear16[bl>>8]
			}
		}
	}
}
