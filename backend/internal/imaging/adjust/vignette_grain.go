package adjust

import (
	"encoding/json"
	"math"
)

// Khoá overrides của tối góc và hạt phim. Đủ bảy khoá phẳng như bộ chỉnh màu:
// chúng đi cùng đường qua sanitize, preset Basic, chép/dán look và lịch sử.
const (
	VignetteAmountKey    = "vignetteAmount"
	VignetteMidpointKey  = "vignetteMidpoint"
	VignetteRoundnessKey = "vignetteRoundness"
	VignetteFeatherKey   = "vignetteFeather"
	GrainAmountKey       = "grainAmount"
	GrainSizeKey         = "grainSize"
	GrainRoughnessKey    = "grainRoughness"
)

// Hệ số công thức. PHẢI khớp các hằng cùng tên trong vignetteGrain.ts; công thức
// và lý do chọn nằm ở docs/adjustments.md.
const (
	// VignetteMidpointBase/Span: tâm chuyển tiếp d ∈ [0,40, 1,10] theo midpoint.
	VignetteMidpointBase = 0.75
	VignetteMidpointSpan = 0.35
	// VignetteFeatherBase/Span: bề rộng chuyển tiếp ∈ [0,20, 0,80].
	VignetteFeatherBase = 0.50
	VignetteFeatherSpan = 0.30
	// GrainBaseFreq: số ô hạt trên cạnh ngắn khi grainSize = 0. Cố định theo
	// khung chuẩn hoá nên xuất 1000px hay 3000px vẫn cùng một mẫu hạt.
	GrainBaseFreq = 280.0
	// GrainSizeStops: grainSize = ±1 nhân tần số cho 2^∓1.
	GrainSizeStops = 1.0
	// GrainStrength: biên độ tương đối của hạt khi grainAmount = 1.
	GrainStrength = 0.25

	// Các hằng của hàm băm toạ độ ô; PHẢI khớp HASH_* trong vignetteGrain.ts. Giữ
	// nhỏ để mọi tích số < 2^24, tức float32 trên GPU tính CHÍNH XÁC như float64
	// dưới đây — cùng một mẫu hạt hai bên.
	vgModX   = 251.0
	vgModY   = 241.0
	vgModP   = 8191.0
	vgSaltK  = 53.0
	vgKeyOne = 131.0
	vgKeyTwo = 197.0
)

// VignetteGrain là bảy tham số tối góc và hạt phim, nhúng vào Adjustments để
// chúng nằm phẳng trong JSON và mọi bảng khoá xử lý chúng như các thanh kia.
type VignetteGrain struct {
	VignetteAmount    float64 `json:"vignetteAmount"`
	VignetteMidpoint  float64 `json:"vignetteMidpoint"`
	VignetteRoundness float64 `json:"vignetteRoundness"`
	VignetteFeather   float64 `json:"vignetteFeather"`
	GrainAmount       float64 `json:"grainAmount"`
	GrainSize         float64 `json:"grainSize"`
	GrainRoughness    float64 `json:"grainRoughness"`
}

// Range trả khoảng hợp lệ của một khoá chỉnh. Khác Limit ở chỗ khoảng có thể lệch
// (grainAmount ≥ 0); look.Check và preset Basic dùng hàm này để không nhận giá trị
// sẽ bị kẹp về mặc định lúc áp.
func Range(key string) (min, max float64, ok bool) {
	switch key {
	case VignetteAmountKey, VignetteMidpointKey, VignetteRoundnessKey, VignetteFeatherKey,
		GrainSizeKey, GrainRoughnessKey:
		return -1, 1, true
	case GrainAmountKey:
		return 0, 1, true
	}
	if l := Limit(key); l > 0 {
		return -l, l, true
	}
	return 0, 0, false
}

// fromOverridesVignetteGrain đọc bảy khoá mới với đúng quy tắc khoan dung của
// FromOverrides: thiếu/sai kiểu/NaN/vô cực lấy mặc định, ngoài khoảng thì kẹp.
func fromOverridesVignetteGrain(m map[string]any) VignetteGrain {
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
	return VignetteGrain{
		VignetteAmount:    get(VignetteAmountKey, -1, 1, 0),
		VignetteMidpoint:  get(VignetteMidpointKey, -1, 1, 0),
		VignetteRoundness: get(VignetteRoundnessKey, -1, 1, 0),
		VignetteFeather:   get(VignetteFeatherKey, -1, 1, 0),
		GrainAmount:       get(GrainAmountKey, 0, 1, 0),
		GrainSize:         get(GrainSizeKey, -1, 1, 0),
		GrainRoughness:    get(GrainRoughnessKey, -1, 1, 0),
	}
}

// effective bỏ các tham số phụ khi cường độ của hiệu ứng bằng 0: chúng không đổi
// một bit nào nên ảnh vẫn là "chưa chỉnh gì".
func (g VignetteGrain) effective() VignetteGrain {
	if g.VignetteAmount == 0 {
		g.VignetteMidpoint, g.VignetteRoundness, g.VignetteFeather = 0, 0, 0
	}
	if g.GrainAmount == 0 {
		g.GrainSize, g.GrainRoughness = 0, 0
	}
	return g
}

// SeedFromImageID băm id ảnh (FNV-1a 32-bit, UTF-8) thành seed hạt cố định.
//
// Vì sao id ảnh chứ không phải nội dung file: ảnh xem trước trên máy có thể là
// bản thumb/preview khác byte với bản gốc server đọc, còn id thì hai bên luôn có
// chung. Không bao giờ dùng thời gian hay số ngẫu nhiên: xuất lại phải ra đúng ảnh cũ.
func SeedFromImageID(id string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	return h
}

// SeedParts tách seed thành ba số nguyên nhỏ hơn 8191 để truyền vào shader dưới
// dạng float (SkSL không có uint và số nguyên 32-bit không nằm chính xác trong float).
func SeedParts(seed uint32) (s1, s2, s3 float64) {
	a := uint64(seed)
	s1 = float64(a % 8191)
	a /= 8191
	s2 = float64(a % 8191)
	a /= 8191
	s3 = float64(a % 8191)
	return s1, s2, s3
}

// vgMod giống mod() của GLSL: kết quả luôn cùng dấu với số chia, kể cả x âm.
func vgMod(x, y float64) float64 { return x - y*math.Floor(x/y) }

// vgHash là hàm băm một điểm trên lưới ô, trả [0,1). Mọi phép nhân giữ nguyên
// dưới 2^24 nên Go, JS và SkSL float32 cho cùng một số nguyên trước khi chia.
func vgHash(ix, iy, salt, s1, s2, s3 float64) float64 {
	x := vgMod(ix, vgModX)
	y := vgMod(iy, vgModY)
	v := vgMod(x*vgKeyOne+y*vgKeyTwo+s1+salt*vgSaltK, vgModP)
	v = vgMod(v*97+s2, vgModP)
	v = vgMod(v*67+13+s3, vgModP)
	return v / vgModP
}

// vgValueNoise nội suy mượt (smoothstep) bốn giá trị băm quanh (cx, cy), trả [-1,1].
func vgValueNoise(cx, cy, salt, s1, s2, s3 float64) float64 {
	ix, iy := math.Floor(cx), math.Floor(cy)
	fx, fy := cx-ix, cy-iy
	sx := fx * fx * (3 - 2*fx)
	sy := fy * fy * (3 - 2*fy)
	n00 := vgHash(ix, iy, salt, s1, s2, s3)
	n10 := vgHash(ix+1, iy, salt, s1, s2, s3)
	n01 := vgHash(ix, iy+1, salt, s1, s2, s3)
	n11 := vgHash(ix+1, iy+1, salt, s1, s2, s3)
	a := n00 + (n10-n00)*sx
	b := n01 + (n11-n01)*sx
	return (a+(b-a)*sy)*2 - 1
}

// VignetteFactor trả hệ số nhân cho màu tại toạ độ chuẩn hoá (u, v) của khung SAU
// khi cắt; u, v ở mép khung là 0 và 1. aspectX/aspectY là W/min(W,H), H/min(W,H)
// của chính khung đó. Trả đúng 1 khi vignetteAmount = 0.
func (a Adjustments) VignetteFactor(u, v, aspectX, aspectY float64) float64 {
	if a.VignetteAmount == 0 {
		return 1
	}
	ux := (u - 0.5) * 2
	vy := (v - 0.5) * 2
	dRect := math.Sqrt(ux*ux + vy*vy)
	maxAspect := math.Max(aspectX, aspectY)
	cx := ux * aspectX / maxAspect
	cy := vy * aspectY / maxAspect
	dCircle := math.Sqrt(cx*cx + cy*cy)
	w := 0.5 * (a.VignetteRoundness + 1)
	d := dRect*(1-w) + dCircle*w
	mid := VignetteMidpointBase + VignetteMidpointSpan*a.VignetteMidpoint
	fw := VignetteFeatherBase + VignetteFeatherSpan*a.VignetteFeather
	t := math.Min(1, math.Max(0, (d-(mid-0.5*fw))/fw))
	s := t * t * (3 - 2*t)
	return 1 - a.VignetteAmount*s
}

// GrainFactor trả hệ số nhân hạt phim tại (u, v) của khung sau cắt. Tần số ô tính
// theo cạnh NGẮN của khung nên hai lần xuất cùng tỉ lệ ảnh, khác cỡ pixel, cho
// cùng một mẫu hạt tại cùng toạ độ chuẩn hoá. Trả đúng 1 khi grainAmount = 0.
func (a Adjustments) GrainFactor(seed uint32, u, v, aspectX, aspectY float64) float64 {
	if a.GrainAmount == 0 {
		return 1
	}
	s1, s2, s3 := SeedParts(seed)
	freq := GrainBaseFreq * math.Exp2(GrainSizeStops*a.GrainSize)
	cx := (u - 0.5) * aspectX * freq
	cy := (v - 0.5) * aspectY * freq
	rw := 0.5 * (a.GrainRoughness + 1)
	n1 := vgValueNoise(cx, cy, 1, s1, s2, s3)
	n2 := vgValueNoise(cx*2+17, cy*2+31, 2, s1, s2, s3)
	n := (n1 + rw*n2) / (1 + rw)
	return 1 + GrainStrength*a.GrainAmount*n
}

// ApplyVignetteGrain áp tối góc rồi hạt phim lên một màu sRGB đã mã hoá tại (u, v)
// của khung sau cắt, rồi kẹp về [0,1]. Cả hai đều là phép nhân nên giữ nguyên sắc
// độ; màu đen tuyệt đối (0) ở lại đúng 0. Cả hai bằng 0 thì trả nguyên đầu vào.
func (a Adjustments) ApplyVignetteGrain(r, g, b float64, seed uint32, u, v, aspectX, aspectY float64) (float64, float64, float64) {
	if a.VignetteAmount == 0 && a.GrainAmount == 0 {
		return r, g, b
	}
	k := a.VignetteFactor(u, v, aspectX, aspectY) * a.GrainFactor(seed, u, v, aspectX, aspectY)
	return clamp01(r * k), clamp01(g * k), clamp01(b * k)
}

// ApplyVignetteGrainAtPixel như ApplyVignetteGrain nhưng nhận pixel (x, y) trong
// khung w×h sau cắt và tự tính toạ độ chuẩn hoá tại TÂM pixel, cùng quy ước với
// shader và bản xuất.
func (a Adjustments) ApplyVignetteGrainAtPixel(r, g, b float64, seed uint32, x, y, w, h int) (float64, float64, float64) {
	if w <= 0 || h <= 0 || (a.VignetteAmount == 0 && a.GrainAmount == 0) {
		return r, g, b
	}
	short := float64(min(w, h))
	aspectX := float64(w) / short
	aspectY := float64(h) / short
	u := (float64(x) + 0.5) / float64(w)
	v := (float64(y) + 0.5) / float64(h)
	return a.ApplyVignetteGrain(r, g, b, seed, u, v, aspectX, aspectY)
}
