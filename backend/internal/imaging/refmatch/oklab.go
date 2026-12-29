package refmatch

import "math"

// Chuyển đổi sRGB ↔ OKLab theo công thức của Björn Ottosson.
//
// Dùng OKLab thay vì Lab CIE vì phép chuyển đổi ngắn, không phụ thuộc điểm trắng
// rời rạc, và khoảng cách trong OKLab gần với cảm nhận hơn — nhờ vậy phép khớp
// phân vị ở các hướng cố định không đẩy màu qua những vùng trông lệch xa.

func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func linearToSRGB(c float64) float64 {
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1/2.4) - 0.055
}

func srgbToOKLab(r, g, b float64) (L, a, bb float64) {
	rl, gl, bl := srgbToLinear(r), srgbToLinear(g), srgbToLinear(b)
	l := 0.4122214708*rl + 0.5363325363*gl + 0.0514459929*bl
	m := 0.2119034982*rl + 0.6806995451*gl + 0.1073969566*bl
	s := 0.0883024619*rl + 0.2817188376*gl + 0.6299787005*bl
	l_, m_, s_ := math.Cbrt(l), math.Cbrt(m), math.Cbrt(s)
	L = 0.2104542553*l_ + 0.7936177850*m_ - 0.0040720468*s_
	a = 1.9779984951*l_ - 2.4285922050*m_ + 0.4505937099*s_
	bb = 0.0259040371*l_ + 0.7827717662*m_ - 0.8086757660*s_
	return L, a, bb
}

func oklabToLinear(L, a, b float64) (r, g, bl float64) {
	l_ := L + 0.3963377774*a + 0.2158037573*b
	m_ := L - 0.1055613458*a - 0.0638541728*b
	s_ := L - 0.0894841775*a - 1.2914855480*b
	l, m, s := l_*l_*l_, m_*m_*m_, s_*s_*s_
	r = 4.0767416621*l - 3.3077115913*m + 0.2309699292*s
	g = -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
	bl = -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
	return r, g, bl
}

func inGamut(L, a, b float64) bool {
	r, g, bl := oklabToLinear(L, a, b)
	const eps = 1e-7
	return r >= -eps && r <= 1+eps && g >= -eps && g <= 1+eps && bl >= -eps && bl <= 1+eps
}

// oklabToSRGB đổi về sRGB đã mã hoá, kẹp gamut bằng cách giảm độ sắc giữ nguyên
// độ sáng và tông màu. Kẹp từng kênh sẽ xoay tông và làm mất chi tiết ở vùng bão
// hoà; giảm chroma theo tia về trục xám thì giữ được cả hai.
func oklabToSRGB(L, a, b float64) (r, g, bl float64) {
	L = clamp01(L)
	if !inGamut(L, a, b) {
		lo, hi := 0.0, 1.0
		for i := 0; i < 20; i++ {
			mid := (lo + hi) / 2
			if inGamut(L, a*mid, b*mid) {
				lo = mid
			} else {
				hi = mid
			}
		}
		a, b = a*lo, b*lo
	}
	rl, gl, bl := oklabToLinear(L, a, b)
	return clamp01(linearToSRGB(clamp01(rl))), clamp01(linearToSRGB(clamp01(gl))), clamp01(linearToSRGB(clamp01(bl)))
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func smoothstep(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		return 0
	}
	t := clamp01((x - edge0) / (edge1 - edge0))
	return t * t * (3 - 2*t)
}
