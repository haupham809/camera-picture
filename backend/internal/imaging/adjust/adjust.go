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

	// HSLHueRange là số độ xoay tông màu tối đa khi hue = 1.
	HSLHueRange = 30.0
	// HSLGreyFloor..HSLGreyFull: dưới độ bão hoà HSL này thì trọng số tác động
	// bằng 0, từ mức kia trở lên là đủ, ở giữa tăng tuyến tính. Sát xám thì tông
	// màu không ổn định — nhiễu 1/255 đủ xoay nó 180°.
	HSLGreyFloor = 0.05
	HSLGreyFull  = 0.15
)

// hslBands là tâm 8 dải màu theo góc màu (độ), PHẢI khớp với HSL_BANDS trong adjust.ts.
var hslBands = [8]float64{0, 30, 60, 120, 180, 240, 280, 320}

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

	// Bộ pha màu HSL: 8 dải, mỗi dải ba thanh tông màu / độ đậm / độ sáng.
	HSLRedHue     float64 `json:"hslRedHue"`
	HSLRedSat     float64 `json:"hslRedSat"`
	HSLRedLum     float64 `json:"hslRedLum"`
	HSLOrangeHue  float64 `json:"hslOrangeHue"`
	HSLOrangeSat  float64 `json:"hslOrangeSat"`
	HSLOrangeLum  float64 `json:"hslOrangeLum"`
	HSLYellowHue  float64 `json:"hslYellowHue"`
	HSLYellowSat  float64 `json:"hslYellowSat"`
	HSLYellowLum  float64 `json:"hslYellowLum"`
	HSLGreenHue   float64 `json:"hslGreenHue"`
	HSLGreenSat   float64 `json:"hslGreenSat"`
	HSLGreenLum   float64 `json:"hslGreenLum"`
	HSLAquaHue    float64 `json:"hslAquaHue"`
	HSLAquaSat    float64 `json:"hslAquaSat"`
	HSLAquaLum    float64 `json:"hslAquaLum"`
	HSLBlueHue    float64 `json:"hslBlueHue"`
	HSLBlueSat    float64 `json:"hslBlueSat"`
	HSLBlueLum    float64 `json:"hslBlueLum"`
	HSLPurpleHue  float64 `json:"hslPurpleHue"`
	HSLPurpleSat  float64 `json:"hslPurpleSat"`
	HSLPurpleLum  float64 `json:"hslPurpleLum"`
	HSLMagentaHue float64 `json:"hslMagentaHue"`
	HSLMagentaSat float64 `json:"hslMagentaSat"`
	HSLMagentaLum float64 `json:"hslMagentaLum"`

	// Đường cong tông màu: tổng rồi R, G, B. nil là đường thẳng y = x.
	// Không đưa vào JSON của Adjustments vì overrides là map riêng, còn golden
	// riêng của đường cong tự ghi điểm đã chuẩn hoá.
	ToneCurve      *ToneCurve `json:"-"`
	ToneCurveRed   *ToneCurve `json:"-"`
	ToneCurveGreen *ToneCurve `json:"-"`
	ToneCurveBlue  *ToneCurve `json:"-"`

	// Tối góc và hạt phim: hiệu ứng theo toạ độ khung sau cắt, xem vignette_grain.go.
	VignetteGrain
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
	master, red, green, blue := curveFromOverrides(m)
	return Adjustments{
		ToneCurve:      master,
		ToneCurveRed:   red,
		ToneCurveGreen: green,
		ToneCurveBlue:  blue,

		Amount:      get("amount", 0, 1, 1),
		Exposure:    get("exposure", -MaxExposure, MaxExposure, 0),
		Contrast:    get("contrast", -1, 1, 0),
		Temperature: get("temperature", -1, 1, 0),
		Tint:        get("tint", -1, 1, 0),
		Saturation:  get("saturation", -1, 1, 0),
		Highlights:  get("highlights", -1, 1, 0),
		Shadows:     get("shadows", -1, 1, 0),

		HSLRedHue:     get("hslRedHue", -1, 1, 0),
		HSLRedSat:     get("hslRedSat", -1, 1, 0),
		HSLRedLum:     get("hslRedLum", -1, 1, 0),
		HSLOrangeHue:  get("hslOrangeHue", -1, 1, 0),
		HSLOrangeSat:  get("hslOrangeSat", -1, 1, 0),
		HSLOrangeLum:  get("hslOrangeLum", -1, 1, 0),
		HSLYellowHue:  get("hslYellowHue", -1, 1, 0),
		HSLYellowSat:  get("hslYellowSat", -1, 1, 0),
		HSLYellowLum:  get("hslYellowLum", -1, 1, 0),
		HSLGreenHue:   get("hslGreenHue", -1, 1, 0),
		HSLGreenSat:   get("hslGreenSat", -1, 1, 0),
		HSLGreenLum:   get("hslGreenLum", -1, 1, 0),
		HSLAquaHue:    get("hslAquaHue", -1, 1, 0),
		HSLAquaSat:    get("hslAquaSat", -1, 1, 0),
		HSLAquaLum:    get("hslAquaLum", -1, 1, 0),
		HSLBlueHue:    get("hslBlueHue", -1, 1, 0),
		HSLBlueSat:    get("hslBlueSat", -1, 1, 0),
		HSLBlueLum:    get("hslBlueLum", -1, 1, 0),
		HSLPurpleHue:  get("hslPurpleHue", -1, 1, 0),
		HSLPurpleSat:  get("hslPurpleSat", -1, 1, 0),
		HSLPurpleLum:  get("hslPurpleLum", -1, 1, 0),
		HSLMagentaHue: get("hslMagentaHue", -1, 1, 0),
		HSLMagentaSat: get("hslMagentaSat", -1, 1, 0),
		HSLMagentaLum: get("hslMagentaLum", -1, 1, 0),

		VignetteGrain: fromOverridesVignetteGrain(m),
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
	case VignetteAmountKey, VignetteMidpointKey, VignetteRoundnessKey, VignetteFeatherKey,
		GrainAmountKey, GrainSizeKey, GrainRoughnessKey:
		return 1
	}
	if _, ok := hslKeySet[key]; ok {
		return 1
	}
	return 0
}

// hslKeySet là đủ 24 khoá overrides của bộ HSL; Limit và look.Check dùng chung.
var hslKeySet = map[string]struct{}{
	"hslRedHue": {}, "hslRedSat": {}, "hslRedLum": {},
	"hslOrangeHue": {}, "hslOrangeSat": {}, "hslOrangeLum": {},
	"hslYellowHue": {}, "hslYellowSat": {}, "hslYellowLum": {},
	"hslGreenHue": {}, "hslGreenSat": {}, "hslGreenLum": {},
	"hslAquaHue": {}, "hslAquaSat": {}, "hslAquaLum": {},
	"hslBlueHue": {}, "hslBlueSat": {}, "hslBlueLum": {},
	"hslPurpleHue": {}, "hslPurpleSat": {}, "hslPurpleLum": {},
	"hslMagentaHue": {}, "hslMagentaSat": {}, "hslMagentaLum": {},
}

// hslShifts gom 24 giá trị HSL thành mảng [dải][kênh] để phần tính màu không phải
// rẽ nhánh theo từng trường.
func (a Adjustments) hslShifts() [8][3]float64 {
	return [8][3]float64{
		{a.HSLRedHue, a.HSLRedSat, a.HSLRedLum},
		{a.HSLOrangeHue, a.HSLOrangeSat, a.HSLOrangeLum},
		{a.HSLYellowHue, a.HSLYellowSat, a.HSLYellowLum},
		{a.HSLGreenHue, a.HSLGreenSat, a.HSLGreenLum},
		{a.HSLAquaHue, a.HSLAquaSat, a.HSLAquaLum},
		{a.HSLBlueHue, a.HSLBlueSat, a.HSLBlueLum},
		{a.HSLPurpleHue, a.HSLPurpleSat, a.HSLPurpleLum},
		{a.HSLMagentaHue, a.HSLMagentaSat, a.HSLMagentaLum},
	}
}

// IsNeutral cho biết phần chỉnh màu không làm gì. Không xét Amount: cường độ LUT
// vô nghĩa khi không có LUT, nên nó không khiến ảnh thành "đã chỉnh màu".
func (a Adjustments) IsNeutral() bool {
	a.Amount = 0
	a.VignetteGrain = a.VignetteGrain.effective()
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

	r, g, b = clamp01(r), clamp01(g), clamp01(b)
	if shifts := a.hslShifts(); shifts != ([8][3]float64{}) {
		r, g, b = applyHSL(r, g, b, shifts)
	}
	if a.hasCurves() {
		r, g, b = a.applyCurves(r, g, b)
	}
	return r, g, b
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

// applyHSL là bước pha màu theo dải, trên giá trị sRGB đã mã hoá trong [0,1].
//
// Mỗi dải có tâm tại hslBands[i]; giữa hai tâm kề nhau, độ thuộc của màu cho hai
// dải là hai trọng số tuyến tính cộng lại bằng 1 (hàm tam giác). Nhờ vậy một góc
// màu luôn nhận đúng trọng số 1 cho một dải tại tâm dải đó, 0 cho mọi dải khác.
func applyHSL(r, g, b float64, shifts [8][3]float64) (float64, float64, float64) {
	h, s, l := rgbToHSL(r, g, b)
	// Sát xám thì tông màu là nhiễu; giảm dần tác động về 0.
	gate := clamp01((s - HSLGreyFloor) / (HSLGreyFull - HSLGreyFloor))
	if gate == 0 {
		return r, g, b
	}

	idx, next, t := hslInterval(h)
	sh := [3]float64{}
	for c := range sh {
		sh[c] = (shifts[idx][c] + (shifts[next][c]-shifts[idx][c])*t) * gate
	}
	if sh[0] == 0 && sh[1] == 0 && sh[2] == 0 {
		// Không dải nào tác động tới góc màu này: giữ nguyên từng bit.
		return r, g, b
	}

	h += HSLHueRange * sh[0]
	h -= 360 * math.Floor(h/360)
	s = clamp01(s * (1 + sh[1]))
	if sh[2] >= 0 {
		l += (1 - l) * sh[2]
	} else {
		l *= 1 + sh[2]
	}
	return hslToRGB(h, s, l)
}

// hslInterval trả chỉ số dải bên trái, bên phải và trọng số (0..1) của màu có
// tông h trong [0,360). Dải cuối nối vòng về dải đầu qua 360°.
func hslInterval(h float64) (idx, next int, t float64) {
	idx = len(hslBands) - 1
	for i := 0; i < len(hslBands)-1; i++ {
		if h < hslBands[i+1] {
			idx = i
			break
		}
	}
	next = (idx + 1) % len(hslBands)
	hi := 360.0
	if next != 0 {
		hi = hslBands[next]
	}
	return idx, next, (h - hslBands[idx]) / (hi - hslBands[idx])
}

func rgbToHSL(r, g, b float64) (h, s, l float64) {
	mx := math.Max(r, math.Max(g, b))
	mn := math.Min(r, math.Min(g, b))
	l = (mx + mn) / 2
	d := mx - mn
	if d == 0 {
		return 0, 0, l
	}
	if denom := 1 - math.Abs(2*l-1); denom != 0 {
		s = d / denom
	}
	var hh float64
	if mx == r {
		hh = (g - b) / d
		if hh < 0 {
			hh += 6
		}
	} else if mx == g {
		hh = (b-r)/d + 2
	} else {
		hh = (r-g)/d + 4
	}
	h = hh * 60
	if h >= 360 {
		h -= 360
	}
	return h, s, l
}

func hslToRGB(h, s, l float64) (float64, float64, float64) {
	if s == 0 {
		return clamp01(l), clamp01(l), clamp01(l)
	}
	q := l * (1 + s)
	if l >= 0.5 {
		q = l + s - l*s
	}
	p := 2*l - q
	hk := h / 360
	r := hue2rgb(p, q, hk+1.0/3.0)
	g := hue2rgb(p, q, hk)
	b := hue2rgb(p, q, hk-1.0/3.0)
	return clamp01(r), clamp01(g), clamp01(b)
}

func hue2rgb(p, q, t float64) float64 {
	t -= math.Floor(t)
	if t < 1.0/6.0 {
		return p + (q-p)*6*t
	}
	if t < 0.5 {
		return q
	}
	if t < 2.0/3.0 {
		return p + (q-p)*(2.0/3.0-t)*6
	}
	return p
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
