package adjust

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
)

var errInvalidCurve = errors.New("đường cong tông màu không hợp lệ")

// Đường cong tông màu: một đường tổng cộng ba đường kênh R, G, B.
//
// Mỗi đường là các điểm điều khiển (x, y) chuẩn hoá trong [0,1], nội suy bằng
// monotone cubic Hermite kiểu Fritsch–Carlson (PCHIP). Chọn PCHIP thay vì spline
// thường vì nó không vọt quá giữa hai điểm điều khiển: một điểm kéo lên không làm
// đoạn bên cạnh võng xuống, nên ảnh không bị gãy tông ở vùng tối/sáng.
//
// Công thức và thứ tự áp dụng: docs/adjustments.md. Bản TypeScript và SkSL phải
// cho cùng kết quả — preview/tone-curve-test.ts so cả hai với golden riêng.
const MaxToneCurvePoints = 8

// ToneCurve là một đường cong đã chuẩn hoá kèm độ dốc PCHIP tính sẵn.
type ToneCurve struct {
	n int
	x [MaxToneCurvePoints]float64
	y [MaxToneCurvePoints]float64
	m [MaxToneCurvePoints]float64
}

// Points trả các điểm điều khiển đã chuẩn hoá.
func (c *ToneCurve) Points() [][2]float64 {
	if c == nil || c.n == 0 {
		return nil
	}
	out := make([][2]float64, c.n)
	for i := range c.n {
		out[i] = [2]float64{c.x[i], c.y[i]}
	}
	return out
}

// Eval trả y tại x. Ngoài khoảng của điểm đầu/cuối thì kẹp về giá trị đầu/cuối.
func (c *ToneCurve) Eval(x float64) float64 {
	if c == nil || c.n < 2 {
		return x
	}
	if x <= c.x[0] {
		return c.y[0]
	}
	if x >= c.x[c.n-1] {
		return c.y[c.n-1]
	}
	i := 0
	for i < c.n-2 && x > c.x[i+1] {
		i++
	}
	h := c.x[i+1] - c.x[i]
	t := (x - c.x[i]) / h
	return hermite(t, h, c.y[i], c.y[i+1], c.m[i], c.m[i+1])
}

// hermite tính đa thức bậc ba trên một đoạn. Cùng thứ tự phép tính với bản TS
// và SkSL để sai lệch float chỉ còn từ độ chính xác của GPU.
func hermite(t, h, y0, y1, m0, m1 float64) float64 {
	t2 := t * t
	t3 := t2 * t
	return (2*t3-3*t2+1)*y0 +
		(t3-2*t2+t)*h*m0 +
		(-2*t3+3*t2)*y1 +
		(t3-t2)*h*m1
}

// newToneCurve dựng đường cong từ các điểm đã chuẩn hoá (x tăng dần, ít nhất 2 điểm).
func newToneCurve(pts [][2]float64) *ToneCurve {
	c := &ToneCurve{n: len(pts)}
	for i, p := range pts {
		c.x[i], c.y[i] = p[0], p[1]
	}
	n := c.n
	if n == 2 {
		d := (c.y[1] - c.y[0]) / (c.x[1] - c.x[0])
		c.m[0], c.m[1] = d, d
		return c
	}
	h := make([]float64, n-1)
	d := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		h[i] = c.x[i+1] - c.x[i]
		d[i] = (c.y[i+1] - c.y[i]) / h[i]
	}
	for i := 1; i < n-1; i++ {
		if d[i-1] == 0 || d[i] == 0 || (d[i-1] > 0) != (d[i] > 0) {
			c.m[i] = 0
			continue
		}
		w1 := 2*h[i] + h[i-1]
		w2 := h[i] + 2*h[i-1]
		c.m[i] = (w1 + w2) / (w1/d[i-1] + w2/d[i])
	}
	c.m[0] = endSlope(h[0], h[1], d[0], d[1])
	c.m[n-1] = endSlope(h[n-2], h[n-3], d[n-2], d[n-3])
	return c
}

// endSlope là công thức ba điểm một phía của PCHIP, kèm điều kiện chặn để độ dốc
// đầu mút không đảo dấu và không vượt 3 lần độ dốc cát tuyến.
func endSlope(h0, h1, d0, d1 float64) float64 {
	if d0 == 0 {
		return 0
	}
	m := ((2*h0+h1)*d0 - h0*d1) / (h0 + h1)
	if (m > 0) != (d0 > 0) {
		return 0
	}
	if sign(d0) != sign(d1) && math.Abs(m) > 3*math.Abs(d0) {
		return 3 * d0
	}
	return m
}

func sign(v float64) int {
	if v > 0 {
		return 1
	}
	if v < 0 {
		return -1
	}
	return 0
}

func curveCoord(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int:
		f = float64(n)
	case int64:
		f = float64(n)
	case json.Number:
		x, err := n.Float64()
		if err != nil {
			return 0, false
		}
		f = x
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return math.Min(1, math.Max(0, f)), true
}

// curveFromValue đọc một đường cong từ giá trị overrides. Khoan dung như các tham
// số khác: sai kiểu hay NaN/vô cực thì bỏ điểm đó, ngoài khoảng thì kẹp, sắp xếp
// theo x, trùng x giữ điểm sau, tối đa MaxToneCurvePoints (giữ cả điểm cuối).
// Đường thẳng y = x được coi là vắng để phép áp dụng bỏ qua hoàn toàn.
func curveFromValue(v any) *ToneCurve {
	var pts [][2]float64
	switch raw := v.(type) {
	case [][2]float64:
		for _, p := range raw {
			x, okx := curveCoord(p[0])
			y, oky := curveCoord(p[1])
			if okx && oky {
				pts = append(pts, [2]float64{x, y})
			}
		}
	case []any:
		for _, e := range raw {
			var pair []any
			switch p := e.(type) {
			case []any:
				pair = p
			case [2]any:
				pair = p[:]
			case [2]float64:
				x, okx := curveCoord(p[0])
				y, oky := curveCoord(p[1])
				if okx && oky {
					pts = append(pts, [2]float64{x, y})
				}
				continue
			default:
				continue
			}
			if len(pair) != 2 {
				continue
			}
			x, okx := curveCoord(pair[0])
			y, oky := curveCoord(pair[1])
			if okx && oky {
				pts = append(pts, [2]float64{x, y})
			}
		}
	default:
		return nil
	}
	pts = normalizeCurve(pts)
	if len(pts) < 2 {
		return nil
	}
	return newToneCurve(pts)
}

// normalizeCurve sắp xếp, gộp x trùng và cắt bớt điểm thừa. Điểm cuối luôn được
// giữ để đường cong phủ hết [0,1] khi người dùng có điểm ở đó.
func normalizeCurve(pts [][2]float64) [][2]float64 {
	if len(pts) == 0 {
		return nil
	}
	sort.SliceStable(pts, func(i, j int) bool { return pts[i][0] < pts[j][0] })
	out := make([][2]float64, 0, len(pts))
	for _, p := range pts {
		if len(out) > 0 && out[len(out)-1][0] == p[0] {
			out[len(out)-1] = p
			continue
		}
		out = append(out, p)
	}
	if len(out) < 2 {
		return nil
	}
	if len(out) > MaxToneCurvePoints {
		trimmed := make([][2]float64, 0, MaxToneCurvePoints)
		trimmed = append(trimmed, out[:MaxToneCurvePoints-1]...)
		trimmed = append(trimmed, out[len(out)-1])
		out = trimmed
	}
	if out[0][0] == 0 && out[0][1] == 0 &&
		out[len(out)-1][0] == 1 && out[len(out)-1][1] == 1 {
		identity := true
		for _, p := range out {
			if p[0] != p[1] {
				identity = false
				break
			}
		}
		if identity {
			return nil
		}
	}
	return out
}

// ValidateToneCurve kiểm đường cong do client gửi lên preset hoặc màu buổi chụp.
// Chặt hơn đường đọc overrides: rỗng là hợp lệ (không có đường cong), còn đã gửi
// thì phải đúng số điểm, trong [0,1] và x tăng dần — kẹp êm ở đây sẽ che mất lỗi
// giữa app và server.
func ValidateToneCurve(pts [][2]float64) error {
	if len(pts) == 0 {
		return nil
	}
	if len(pts) < 2 || len(pts) > MaxToneCurvePoints {
		return errInvalidCurve
	}
	prev := 0.0
	for i, p := range pts {
		for _, v := range p {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
				return errInvalidCurve
			}
		}
		if i > 0 && p[0] <= prev {
			return errInvalidCurve
		}
		prev = p[0]
	}
	return nil
}

// StrictCurveValue đọc đường cong từ JSON đã giải mã (hoặc [][2]float64) mà không
// kẹp: dùng cho preset và màu buổi chụp, nơi dữ liệu lạ phải bị từ chối.
func StrictCurveValue(v any) ([][2]float64, error) {
	coord := func(x any) (float64, bool) {
		f, ok := x.(float64)
		if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 1 {
			return 0, false
		}
		return f, true
	}
	switch raw := v.(type) {
	case [][2]float64:
		pts := make([][2]float64, 0, len(raw))
		for _, p := range raw {
			x, okx := coord(p[0])
			y, oky := coord(p[1])
			if !okx || !oky {
				return nil, errInvalidCurve
			}
			pts = append(pts, [2]float64{x, y})
		}
		if err := ValidateToneCurve(pts); err != nil {
			return nil, err
		}
		return pts, nil
	case []any:
		pts := make([][2]float64, 0, len(raw))
		for _, e := range raw {
			pair, ok := e.([]any)
			if !ok || len(pair) != 2 {
				return nil, errInvalidCurve
			}
			x, okx := coord(pair[0])
			y, oky := coord(pair[1])
			if !okx || !oky {
				return nil, errInvalidCurve
			}
			pts = append(pts, [2]float64{x, y})
		}
		if err := ValidateToneCurve(pts); err != nil {
			return nil, err
		}
		return pts, nil
	default:
		return nil, errInvalidCurve
	}
}

func curveFromOverrides(m map[string]any) (master, red, green, blue *ToneCurve) {
	return curveFromValue(m["toneCurve"]),
		curveFromValue(m["toneCurveRed"]),
		curveFromValue(m["toneCurveGreen"]),
		curveFromValue(m["toneCurveBlue"])
}

func equalCurve(a, b *ToneCurve) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Equal so sánh hai Adjustments kể cả đường cong (pointer khác địa chỉ nhưng cùng
// giá trị). Dùng trong test; IsNeutral vẫn dựa trên đường cong đã chuẩn hoá nil.
func (a Adjustments) Equal(b Adjustments) bool {
	ac, bc := a, b
	ac.ToneCurve, bc.ToneCurve = nil, nil
	ac.ToneCurveRed, bc.ToneCurveRed = nil, nil
	ac.ToneCurveGreen, bc.ToneCurveGreen = nil, nil
	ac.ToneCurveBlue, bc.ToneCurveBlue = nil, nil
	if ac != bc {
		return false
	}
	return equalCurve(a.ToneCurve, b.ToneCurve) &&
		equalCurve(a.ToneCurveRed, b.ToneCurveRed) &&
		equalCurve(a.ToneCurveGreen, b.ToneCurveGreen) &&
		equalCurve(a.ToneCurveBlue, b.ToneCurveBlue)
}

func (a Adjustments) applyCurves(r, g, b float64) (float64, float64, float64) {
	if a.ToneCurve != nil {
		r, g, b = a.ToneCurve.Eval(r), a.ToneCurve.Eval(g), a.ToneCurve.Eval(b)
	}
	if a.ToneCurveRed != nil {
		r = a.ToneCurveRed.Eval(r)
	}
	if a.ToneCurveGreen != nil {
		g = a.ToneCurveGreen.Eval(g)
	}
	if a.ToneCurveBlue != nil {
		b = a.ToneCurveBlue.Eval(b)
	}
	return clamp01(r), clamp01(g), clamp01(b)
}

func (a Adjustments) hasCurves() bool {
	return a.ToneCurve != nil || a.ToneCurveRed != nil || a.ToneCurveGreen != nil || a.ToneCurveBlue != nil
}
