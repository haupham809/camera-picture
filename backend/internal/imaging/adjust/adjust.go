// Package adjust áp các chỉnh màu cơ bản (phơi sáng, tương phản, cân bằng trắng...).
//
// Công thức được đặc tả ở docs/adjustments.md. Bản chạy trên thiết bị nằm ở
// mobile/src/color/adjust.ts (SkSL và bản CPU tham chiếu). Hai bên phải cho cùng
// kết quả: testdata/golden.json do test của package này sinh ra và được
// preview/adjust-test.ts kiểm lại, nên sửa một bên mà quên bên kia là có test đỏ.
package adjust

import (
	"encoding/json"
	"math"
)

// Hệ số của công thức. PHẢI khớp với các hằng cùng tên trong adjust.ts.
const (
	// TempStops: số EV đẩy red lên và blue xuống khi temperature = 1.
	TempStops = 0.5
	// TintStops: số EV kéo green xuống khi tint = 1 (dương là ngả hồng tím).
	TintStops = 0.35
	// ToneStrength là độ mạnh của highlights và shadows. Phải < 1, nếu không độ
	// dốc ở vùng tối chạm 0 khi shadows = -1 và chi tiết bị bẹt thành một mảng.
	ToneStrength = 0.75
	// ContrastStrength phải < 1 vì cùng lý do, ở hai đầu đen và trắng.
	ContrastStrength = 0.9

	// Trọng số độ sáng Rec.709, áp trên giá trị đã mã hoá sRGB.
	LumaR = 0.2126
	LumaG = 0.7152
	LumaB = 0.0722

	// MaxExposure là biên của exposure, tính bằng EV.
	MaxExposure = 3.0
)

// Adjustments là các giá trị người dùng kéo trên slider.
//
// Amount là cường độ LUT, đi cùng ở đây vì nằm chung trong Edit.overrides, nhưng
// KHÔNG tham gia vào công thức chỉnh màu.
type Adjustments struct {
	Amount      float64 `json:"amount"`
	Exposure    float64 `json:"exposure"`
	Contrast    float64 `json:"contrast"`
	Temperature float64 `json:"temperature"`
	Tint        float64 `json:"tint"`
	Saturation  float64 `json:"saturation"`
	Highlights  float64 `json:"highlights"`
	Shadows     float64 `json:"shadows"`
}

// Neutral là trạng thái chưa chỉnh gì.
func Neutral() Adjustments { return Adjustments{Amount: 1} }

// FromOverrides đọc Edit.overrides, thay giá trị thiếu hoặc hỏng bằng mặc định và
// kẹp về khoảng hợp lệ.
//
// Khoan dung thay vì trả lỗi: overrides được lưu dạng JSON tự do và có thể do bản
// app cũ hơn hoặc mới hơn ghi. Quy tắc phải giống hệt sanitize() trong adjust.ts,
// nếu không cùng một bản ghi sẽ ra hai màu.
func FromOverrides(m map[string]any) Adjustments {
	get := func(key string, min, max, def float64) float64 {
		var v float64
		switch n := m[key].(type) {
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
		return math.Min(max, math.Max(min, v))
	}
	return Adjustments{
		Amount:      get("amount", 0, 1, 1),
		Exposure:    get("exposure", -MaxExposure, MaxExposure, 0),
		Contrast:    get("contrast", -1, 1, 0),
		Temperature: get("temperature", -1, 1, 0),
		Tint:        get("tint", -1, 1, 0),
		Saturation:  get("saturation", -1, 1, 0),
		Highlights:  get("highlights", -1, 1, 0),
		Shadows:     get("shadows", -1, 1, 0),
	}
}

// Limit là biên tuyệt đối của một thanh chỉnh, 0 nếu không có thanh nào tên đó.
// Amount không tính: nó là cường độ LUT, không phải chỉnh màu.
func Limit(key string) float64 {
	switch key {
	case "exposure":
		return MaxExposure
	case "contrast", "temperature", "tint", "saturation", "highlights", "shadows":
		return 1
	}
	return 0
}

// IsNeutral cho biết phần chỉnh màu không làm gì. Không xét Amount: cường độ LUT
// vô nghĩa khi không có LUT, nên nó không khiến ảnh thành "đã chỉnh màu".
func (a Adjustments) IsNeutral() bool {
	a.Amount = 0
	return a == Adjustments{}
}

// Gain trả hệ số nhân từng kênh trong không gian TUYẾN TÍNH, gộp phơi sáng và cân
// bằng trắng.
//
// Chia cho độ sáng của chính bộ hệ số cân bằng trắng để kéo temperature không làm
// ảnh sáng lên hay tối đi — người dùng đã có slider riêng cho việc đó.
func (a Adjustments) Gain() [3]float64 {
	if a.Exposure == 0 && a.Temperature == 0 && a.Tint == 0 {
		// Trả đúng 1: phép chia bên dưới có thể lệch một ulp, và "không chỉnh gì"
		// phải là không đổi một bit nào.
		return [3]float64{1, 1, 1}
	}
	r := math.Exp2(TempStops * a.Temperature)
	g := math.Exp2(-TintStops * a.Tint)
	b := math.Exp2(-TempStops * a.Temperature)
	k := math.Exp2(a.Exposure) / (LumaR*r + LumaG*g + LumaB*b)
	return [3]float64{r * k, g * k, b * k}
}

// Tone áp phần còn lại của công thức lên màu đã mã hoá sRGB, SAU khi nhân Gain.
//
// Tách khỏi Apply vì bộ render tính phần Gain bằng bảng tra (pow rất đắt trên
// hàng chục triệu pixel), còn phần này thì trộn các kênh nên không lập bảng được.
// Đầu vào có thể vượt 1; đầu ra luôn nằm trong [0,1].
func (a Adjustments) Tone(r, g, b float64) (float64, float64, float64) {
	// Highlights/shadows nhân chung một hệ số cho cả ba kênh để giữ nguyên sắc độ.
	y := clamp01(LumaR*r + LumaG*g + LumaB*b)
	ratio := 1 + ToneStrength*(a.Shadows*(1-y)*(1-y)+a.Highlights*y*(1-y))
	r, g, b = r*ratio, g*ratio, b*ratio

	r, g, b = a.contrast(r), a.contrast(g), a.contrast(b)

	y = LumaR*r + LumaG*g + LumaB*b
	r += (r - y) * a.Saturation
	g += (g - y) * a.Saturation
	b += (b - y) * a.Saturation

	return clamp01(r), clamp01(g), clamp01(b)
}

// contrast là đường cong chữ S cố định tại 0, 0.5 và 1, nên tăng tương phản không
// làm cháy trắng hay bết đen như phép nhân tuyến tính quanh điểm giữa.
func (a Adjustments) contrast(v float64) float64 {
	t := clamp01(v)
	return v + a.Contrast*ContrastStrength*t*(1-t)*(2*t-1)
}

// Apply áp toàn bộ công thức lên một màu sRGB trong [0,1]. Đây là bản tham chiếu.
func (a Adjustments) Apply(r, g, b float64) (float64, float64, float64) {
	if k := a.Gain(); k != [3]float64{1, 1, 1} {
		r = Encode(Decode(r) * k[0])
		g = Encode(Decode(g) * k[1])
		b = Encode(Decode(b) * k[2])
	}
	return a.Tone(r, g, b)
}

// Decode chuyển sRGB sang tuyến tính.
func Decode(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// Encode chuyển tuyến tính sang sRGB. Nhận cả giá trị > 1.
func Encode(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return 1.055*math.Pow(v, 1/2.4) - 0.055
}

func clamp01(v float64) float64 {
	return math.Min(1, math.Max(0, v))
}
