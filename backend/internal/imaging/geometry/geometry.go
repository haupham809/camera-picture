// Package geometry đặc tả phép cắt và xoay thẳng ảnh (crop & straighten).
//
// Toàn bộ hình học nằm ở đây để bản xuất phía server và bản vẽ trên thiết bị
// dùng cùng một công thức. Bản TypeScript: mobile/src/color/crop.ts; chung một bộ
// số vàng (testdata/crop-golden.json) do test của package này sinh ra và được
// preview/crop-test.ts kiểm lại.
//
// Quy ước trong Edit.overrides:
//
//	"crop": {"x": 0.1, "y": 0.1, "w": 0.8, "h": 0.8, "angle": 2.5}
//
// x, y, w, h là toạ độ CHUẨN HOÁ trong ảnh đã xoay đúng chiều theo EXIF (không
// phải theo cảm biến); (x,y) là góc trên trái, w/h là bề rộng/cao. angle tính
// bằng độ, dương là xoay NỘI DUNG ảnh theo chiều kim đồng hồ trên màn hình.
// Khung cắt đứng yên; ảnh xoay và tự phóng to (Scale) vừa đủ để không hở góc
// nào bên trong khung.
package geometry

import (
	"encoding/json"
	"math"
)

const (
	// Key là khoá trong overrides.
	Key = "crop"

	// MaxAngle là biên của góc xoay, tính bằng độ. 45° đủ cho mọi nhu cầu chỉnh
	// thẳng và tránh trường hợp ảnh bị xoay quá mức thành hướng khác.
	MaxAngle = 45.0

	// MinSide là cạnh nhỏ nhất của khung cắt, theo tỉ lệ ảnh. Chặn dưới để dữ
	// liệu hỏng không bao giờ tạo ra ảnh 0 pixel.
	MinSide = 0.01
)

// Crop là khung cắt và góc xoay, sau khi đã kẹp về khoảng hợp lệ.
type Crop struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Angle float64 `json:"angle"`
}

// Neutral là trạng thái không cắt, không xoay.
func Neutral() Crop { return Crop{W: 1, H: 1} }

// Clean kẹp một Crop về khoảng hợp lệ. Dùng cùng thứ tự với sanitize trong crop.ts.
func (c Crop) Clean() Crop {
	x := clamp(c.X, 0, 1-MinSide)
	y := clamp(c.Y, 0, 1-MinSide)
	return Crop{
		X:     cleanZero(x),
		Y:     cleanZero(y),
		W:     cleanZero(clamp(c.W, MinSide, 1-x)),
		H:     cleanZero(clamp(c.H, MinSide, 1-y)),
		Angle: cleanZero(clamp(c.Angle, -MaxAngle, MaxAngle)),
	}
}

// IsNeutral cho biết crop này không làm gì. Crop rỗng (zero value) cũng tính là
// trung tính: đó là giá trị mặc định của RenderOptions.Crop.
func (c Crop) IsNeutral() bool {
	if c == (Crop{}) {
		return true
	}
	c = c.Clean()
	return c.X == 0 && c.Y == 0 && c.W == 1 && c.H == 1 && c.Angle == 0
}

// FromOverrides đọc overrides["crop"], thiếu hay hỏng thì trả giá trị mặc định
// và kẹp về khoảng hợp lệ. Khoan dung như adjust.FromOverrides: overrides là
// JSON tự do có thể do bản app khác ghi.
func FromOverrides(m map[string]any) Crop {
	obj, ok := m[Key].(map[string]any)
	if !ok {
		return Neutral()
	}
	get := func(key string, def float64) float64 {
		var v float64
		switch n := obj[key].(type) {
		case float64:
			v = n
		case int:
			v = float64(n)
		case json.Number:
			f, err := n.Float64()
			if err != nil {
				return def
			}
			v = f
		default:
			return def
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return def
		}
		return v
	}
	return Crop{
		X:     get("x", 0),
		Y:     get("y", 0),
		W:     get("w", 1),
		H:     get("h", 1),
		Angle: get("angle", 0),
	}.Clean()
}

// View là phép biến đổi của một lần kết xuất: từ pixel nguồn (đã decode, chưa
// xoay theo EXIF) tới pixel đầu ra (đã cắt, đã xoay, đã tự phóng to).
type View struct {
	SrcW, SrcH int
	// Orientation theo EXIF, 1..8.
	Orientation int
	// RawW, RawH là kích thước sau khi thu theo LongEdge, chưa đổi trục theo EXIF.
	RawW, RawH int
	// FitW, FitH là kích thước ảnh đã xoay đúng chiều theo EXIF, trước khi cắt.
	FitW, FitH int
	Crop       Crop
	OutW, OutH int

	// Scale là hệ số tự phóng to quanh tâm khung cắt để ảnh xoay không hở góc.
	Scale float64
	// CenterX, CenterY là tâm khung cắt trong ảnh đã xoay, toạ độ mép pixel.
	CenterX, CenterY float64

	// Ánh xạ từ toạ độ MÉP pixel đầu ra (x ∈ [0,OutW], y ∈ [0,OutH]) sang toạ độ
	// CHỈ SỐ pixel nguồn (tâm pixel j nằm tại toạ độ j):
	//
	//	sx = A*x + B*y + C
	//	sy = D*x + E*y + F
	A, B, C, D, E, F float64
	// Width là bề rộng hạt nhân Lanczos, tính bằng pixel nguồn trên mỗi pixel đầu
	// ra. Luôn >= 1; lớn hơn 1 khi ảnh nguồn bị thu nhỏ.
	Width float64
}

// FitLongEdge thu ảnh theo cạnh dài, không bao giờ phóng to.
func FitLongEdge(w, h, longEdge int) (int, int) {
	long := max(w, h)
	if longEdge <= 0 || longEdge >= long {
		return w, h
	}
	scale := float64(longEdge) / float64(long)
	fit := func(v int) int { return max(1, int(math.Round(float64(v)*scale))) }
	return fit(w), fit(h)
}

// NewView dựng phép biến đổi cho ảnh nguồn srcW×srcH, hướng EXIF orientation,
// cạnh dài tối đa longEdge (0 = giữ nguyên) và vùng cắt c.
//
// Vùng cắt được tính sau khi thu theo LongEdge: ảnh đầy đủ thu ra FitW×FitH, cắt
// w×h phần của nó thì đầu ra là round(w·FitW)×round(h·FitH). Nhờ vậy LongEdge
// luôn là cận trên của cạnh dài đầu ra.
func NewView(srcW, srcH, orientation, longEdge int, c Crop) View {
	if orientation < 1 || orientation > 8 {
		orientation = 1
	}
	if c == (Crop{}) {
		c = Neutral()
	}
	c = c.Clean()
	rawW, rawH := FitLongEdge(srcW, srcH, longEdge)
	v := View{
		SrcW: srcW, SrcH: srcH, Orientation: orientation,
		RawW: rawW, RawH: rawH, Crop: c,
	}
	flipX := orientation == 2 || orientation == 3 || orientation == 7 || orientation == 8
	flipY := orientation == 3 || orientation == 4 || orientation == 6 || orientation == 7
	swap := orientation >= 5
	// Vùng đã thu nhưng chưa đổi trục; magnitudes để tính toạ độ nguồn.
	wUn, hUn := rawW, rawH
	if swap {
		// Ảnh xoay 90°: trục của đầu ra đổi chỗ so với vùng đã thu.
		v.FitW, v.FitH = hUn, wUn
	} else {
		v.FitW, v.FitH = wUn, hUn
	}
	v.OutW = max(1, int(math.Round(c.W*float64(v.FitW))))
	v.OutH = max(1, int(math.Round(c.H*float64(v.FitH))))

	v.CenterX = (c.X + c.W/2) * float64(v.FitW)
	v.CenterY = (c.Y + c.H/2) * float64(v.FitH)

	rad := c.Angle * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	v.Scale = 1
	if c.Angle != 0 {
		a := c.W * float64(v.FitW) / 2
		b := c.H * float64(v.FitH) / 2
		v.Scale = math.Abs(cos) + math.Max(a/b, b/a)*math.Abs(sin)
	}
	s := v.Scale

	// mapEdge ánh xạ toạ độ mép đầu ra sang chỉ số pixel nguồn.
	mapEdge := func(x, y float64) (float64, float64) {
		ox := c.X*float64(v.FitW) + x*float64(v.FitW)/float64(v.OutW)*c.W
		oy := c.Y*float64(v.FitH) + y*float64(v.FitH)/float64(v.OutH)*c.H
		dx, dy := ox-v.CenterX, oy-v.CenterY
		// Nghịch đảo phép xoay nội dung theo chiều kim đồng hồ: R(-angle).
		qx := v.CenterX + (cos*dx+sin*dy)/s
		qy := v.CenterY + (-sin*dx+cos*dy)/s
		nx, ny := qx/float64(v.FitW), qy/float64(v.FitH)
		au, bu := nx, ny
		if swap {
			au, bu = ny, nx
		}
		if flipX {
			au = 1 - au
		}
		if flipY {
			bu = 1 - bu
		}
		return au*float64(srcW) - 0.5, bu*float64(srcH) - 0.5
	}
	x0, y0 := mapEdge(0, 0)
	x1, y1 := mapEdge(1, 0)
	x2, y2 := mapEdge(0, 1)
	v.A, v.B, v.C = x1-x0, x2-x0, x0
	v.D, v.E, v.F = y1-y0, y2-y0, y0
	v.Width = math.Max(1, math.Max(math.Hypot(v.A, v.D), math.Hypot(v.B, v.E)))
	return v
}

// SourceAt trả toạ độ chỉ số pixel nguồn cho toạ độ MÉP đầu ra (x, y). Tâm pixel
// đầu ra (u, v) là SourceAt(u+0.5, v+0.5).
func (v View) SourceAt(x, y float64) (float64, float64) {
	return v.A*x + v.B*y + v.C, v.D*x + v.E*y + v.F
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return math.Min(hi, math.Max(lo, v))
}

func cleanZero(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}
