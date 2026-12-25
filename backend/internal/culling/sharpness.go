package culling

import (
	"math"
	"slices"
)

// Đo độ nét bằng cách ƯỚC LƯỢNG BỀ RỘNG VỆT MỜ của các cạnh, thay vì lấy phương sai
// Laplacian.
//
// Phương sai Laplacian tăng theo cả độ tương phản lẫn mật độ chi tiết, nên một tấm
// nét chụp trong phòng tối bị chấm thấp hơn một tấm mờ ngoài nắng; nó cũng coi
// nhiễu ISO cao là chi tiết cực nét. Ở đây làm mịn ảnh ở HAI mức rồi so độ dốc tại
// cùng một cạnh. Cạnh có tương phản C bị mờ sigma_b có độ dốc tỉ lệ với
// C / sqrt(s² + sigma_b²) ở mức làm mịn s; lấy tỉ số thì C triệt tiêu, chỉ còn
// sigma_b. (Ý tưởng "re-blur" của Zhuo & Sim, 2011.)
//
// Đo theo từng ô rồi lấy những ô nét nhất: chân dung xoá phông có 80% khung hình mờ
// CÓ CHỦ Ý. Điểm yếu đi kèm: nếu máy lấy nét nhầm vào hậu cảnh, ảnh vẫn được coi là
// nét, vì không có phát hiện khuôn mặt thì không biết chủ thể nằm đâu. Nhoè do
// chuyển động theo một hướng cũng bị đánh giá thấp: cạnh song song với hướng chuyển
// động vẫn nét.
const (
	analysisSide = 1600
	tileSide     = 64

	fineSigma   = 1.0
	coarseSigma = 2.0

	// Mỗi ô chỉ xét các điểm dốc nhất — khoảng một cạnh dài bằng chiều rộng ô. Lấy
	// rộng hơn sẽ gồm cả sườn cạnh, nơi tỉ số không còn phản ánh độ mờ.
	edgeFraction = 1.0 / tileSide

	// Độ dốc tối thiểu (mức xám trên mỗi px, ở mức làm mịn thô) để coi là cạnh thật.
	// Cao hơn nhiễu và vệt khối JPEG, thấp hơn cạnh nét có tương phản 15 mức.
	minEdgeSlope = 2.5

	// Cạnh còn phải dốc hơn mức nhiễu của ảnh chừng này lần; nếu không, ở ảnh ISO
	// cao mờ hẳn, chính nhiễu bị đọc thành cạnh nét.
	noiseSlope = 0.8

	// Lấy trung bình 2% số ô nét nhất, để một hạt bụi hay dòng chữ nhỏ không tự
	// mình quyết định điểm của cả ảnh.
	topTiles = 0.02

	// blurHalf là độ mờ (px trên khung 1600) cho điểm 0,5.
	blurHalf = 2.0
)

// measureSharpness trả thêm mức nhiễu, để phân biệt "mờ" với "nhiễu lấn át chi tiết".
func measureSharpness(g gray) (score float64, ok bool, noise float64) {
	fine := blur(g, fineSigma)
	coarse := blur(g, coarseSigma)

	// Ảnh nhỏ hơn 1600px: cùng một vệt mờ chiếm ít điểm ảnh hơn, nên quy đổi về
	// khung chuẩn để điểm của các kích thước preview khác nhau so sánh được. Chặn ở 2
	// lần: preview quá nhỏ không cho biết ảnh gốc nét tới đâu, và phóng đại sai số đo
	// của nó sẽ gắn cờ mờ cho ảnh nét.
	scale := min(2, analysisSide/float64(max(g.w, g.h)))

	// Bỏ 4px viền: bộ lọc ở đó đọc điểm ảnh lặp lại.
	const border = 4
	side := min(tileSide, g.w-2*border, g.h-2*border)
	edges := make([]edge, 0, side*side)
	noise = noiseLevel(g, fine, border, side)
	minSlope := max(minEdgeSlope, noiseSlope*noise)
	var scores []float64
	tiles := 0
	for y := border; y+side <= g.h-border; y += side {
		for x := border; x+side <= g.w-border; x += side {
			tiles++
			if ratio, ok := edgeRatio(fine, coarse, x, y, side, minSlope, edges); ok {
				scores = append(scores, sharpnessOf(blurSigma(ratio)*scale))
			}
		}
	}
	if len(scores) == 0 {
		return 0, false, noise
	}
	slices.Sort(scores)
	k := min(len(scores), max(2, int(math.Round(topTiles*float64(tiles)))))
	var sum float64
	for _, s := range scores[len(scores)-k:] {
		sum += s
	}
	return sum / float64(k), true, noise
}

// noiseLevel ước lượng nhiễu (độ lệch chuẩn, mức xám) bằng phần bị bộ lọc mịn bỏ
// đi. Lấy trung vị giữa các ô để vài ô nhiều chi tiết không bị tính là nhiễu.
//
// Ảnh nhiễu vừa phải thì JPEG đã xoá nhiễu ở vùng phẳng nên con số này thấp hơn
// thật; nhiễu còn sót quanh cạnh làm ảnh mờ được chấm cao hơn đáng có một chút.
func noiseLevel(g, fine gray, border, side int) float64 {
	var levels []float64
	for y := border; y+side <= g.h-border; y += side {
		for x := border; x+side <= g.w-border; x += side {
			var sum float64
			for yy := y; yy < y+side; yy++ {
				for i := yy*g.w + x; i < yy*g.w+x+side; i++ {
					d := float64(g.pix[i] - fine.pix[i])
					sum += d * d
				}
			}
			levels = append(levels, math.Sqrt(sum/float64(side*side)))
		}
	}
	slices.Sort(levels)
	return levels[len(levels)/2]
}

type edge struct{ coarse, fine float64 }

// edgeRatio trả tỉ số độ dốc mịn/thô tại những cạnh rõ nhất của một ô.
//
// Độ dốc mịn được CHIẾU lên hướng của độ dốc thô rồi mới cộng: nhiễu có dấu ngẫu
// nhiên nên tự triệt tiêu, còn cộng độ lớn thì nhiễu luôn làm ảnh trông nét hơn.
func edgeRatio(fine, coarse gray, x0, y0, side int, minSlope float64, buf []edge) (float64, bool) {
	buf = buf[:0]
	w := coarse.w
	for y := y0; y < y0+side; y++ {
		for i := y*w + x0; i < y*w+x0+side; i++ {
			cx := float64(coarse.pix[i+1]-coarse.pix[i-1]) / 2
			cy := float64(coarse.pix[i+w]-coarse.pix[i-w]) / 2
			c := math.Sqrt(cx*cx + cy*cy)
			if c < minSlope {
				continue
			}
			fx := float64(fine.pix[i+1]-fine.pix[i-1]) / 2
			fy := float64(fine.pix[i+w]-fine.pix[i-w]) / 2
			buf = append(buf, edge{coarse: c, fine: (fx*cx + fy*cy) / c})
		}
	}
	n := int(edgeFraction * float64(side*side))
	// Quá ít điểm thì chỉ là một chấm, không đủ để tin.
	if len(buf) < max(8, n/2) {
		return 0, false
	}
	slices.SortFunc(buf, func(a, b edge) int {
		switch {
		case a.coarse > b.coarse:
			return -1
		case a.coarse < b.coarse:
			return 1
		}
		return 0
	})
	var f, c float64
	for _, e := range buf[:min(n, len(buf))] {
		f += e.fine
		c += e.coarse
	}
	return f / c, true
}

func sharpnessOf(sigma float64) float64 {
	return 1 / (1 + sigma*sigma/(blurHalf*blurHalf))
}

// blurSigma đảo ngược công thức tỉ số độ dốc ở đầu file.
func blurSigma(ratio float64) float64 {
	const maxSigma = 20
	if ratio <= 1 {
		return maxSigma
	}
	q := ratio * ratio
	s2 := (coarseSigma*coarseSigma - q*fineSigma*fineSigma) / (q - 1)
	if s2 <= 0 {
		return 0
	}
	return math.Min(maxSigma, math.Sqrt(s2))
}

func gaussKernel(sigma float64) []float32 {
	r := int(math.Ceil(3 * sigma))
	k := make([]float32, 2*r+1)
	var sum float64
	for i := range k {
		d := float64(i - r)
		v := math.Exp(-d * d / (2 * sigma * sigma))
		k[i] = float32(v)
		sum += v
	}
	for i := range k {
		k[i] /= float32(sum)
	}
	return k
}

func blur(g gray, sigma float64) gray {
	k := gaussKernel(sigma)
	r := len(k) / 2
	tmp := gray{g.w, g.h, make([]float32, len(g.pix))}
	out := gray{g.w, g.h, make([]float32, len(g.pix))}
	row := make([]float32, g.w+2*r) // một dòng cộng viền lặp lại hai bên
	for y := 0; y < g.h; y++ {
		src := g.pix[y*g.w : (y+1)*g.w]
		copy(row[r:], src)
		for i := range r {
			row[i], row[r+g.w+i] = src[0], src[g.w-1]
		}
		for i, c := range k {
			addScaled(tmp.pix[y*g.w:(y+1)*g.w], row[i:i+g.w], c)
		}
	}
	for y := 0; y < g.h; y++ {
		dst := out.pix[y*g.w : (y+1)*g.w]
		for i, c := range k {
			sy := min(max(y+i-r, 0), g.h-1)
			addScaled(dst, tmp.pix[sy*g.w:(sy+1)*g.w], c)
		}
	}
	return out
}
