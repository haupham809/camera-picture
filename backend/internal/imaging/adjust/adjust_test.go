package adjust

import (
	"encoding/json"
	"flag"
	"math"
	"os"
	"testing"
)

var update = flag.Bool("update", false, "ghi lại testdata/golden.json từ công thức hiện tại")

const goldenPath = "testdata/golden.json"

type goldenFile struct {
	Note  string       `json:"note"`
	Cases []goldenCase `json:"cases"`
}

type goldenCase struct {
	Name      string         `json:"name"`
	Overrides map[string]any `json:"overrides"`
	// Sanitized được ghi lại để quy tắc đọc overrides cũng nằm trong đối chiếu,
	// không chỉ phần toán.
	Sanitized Adjustments  `json:"sanitized"`
	In        [][3]float64 `json:"in"`
	Out       [][3]float64 `json:"out"`
}

func allHSL(channel string, v float64) map[string]any {
	m := map[string]any{}
	for _, b := range []string{"Red", "Orange", "Yellow", "Green", "Aqua", "Blue", "Purple", "Magenta"} {
		m["hsl"+b+channel] = v
	}
	return m
}

func goldenInputs() []goldenCase {
	mk := func(name string, o map[string]any) goldenCase { return goldenCase{Name: name, Overrides: o} }
	cases := []goldenCase{
		mk("trống", map[string]any{}),
		mk("chỉ có amount", map[string]any{"amount": 0.4}),
		mk("vượt biên bị kẹp", map[string]any{"exposure": 99.0, "contrast": -7.0, "amount": 3.0}),
		mk("sai kiểu bị bỏ qua", map[string]any{"exposure": "2", "tint": nil, "saturation": true, "lạ": 1.0, "shadows": 0.5}),
		mk("tổng hợp 1", map[string]any{"exposure": 0.7, "contrast": 0.35, "temperature": 0.4, "tint": -0.2, "saturation": 0.25, "highlights": -0.6, "shadows": 0.45}),
		mk("tổng hợp 2", map[string]any{"exposure": -1.3, "contrast": -0.5, "temperature": -0.8, "tint": 0.9, "saturation": -0.4, "highlights": 0.8, "shadows": -0.7}),
	}
	for _, k := range []string{"contrast", "temperature", "tint", "saturation", "highlights", "shadows"} {
		cases = append(cases, mk(k+" = 1", map[string]any{k: 1.0}), mk(k+" = -1", map[string]any{k: -1.0}))
	}
	cases = append(cases, mk("exposure = 3", map[string]any{"exposure": 3.0}), mk("exposure = -3", map[string]any{"exposure": -3.0}))

	cases = append(cases,
		mk("hsl vượt biên và sai kiểu", map[string]any{"hslRedHue": 99.0, "hslBlueSat": -7.0, "hslGreenLum": "1", "hslMagentaHue": nil}),
		mk("hsl hue = 1 toàn bộ", allHSL("Hue", 1.0)),
		mk("hsl hue = -1 toàn bộ", allHSL("Hue", -1.0)),
		mk("hsl sat = -1 toàn bộ", allHSL("Sat", -1.0)),
		mk("hsl lum = 1 toàn bộ", allHSL("Lum", 1.0)),
		mk("hsl lum = -1 toàn bộ", allHSL("Lum", -1.0)),
		mk("hsl tổng hợp", map[string]any{
			"exposure": 0.4, "contrast": 0.2, "saturation": 0.3, "tint": 0.2,
			"hslRedHue": 0.6, "hslOrangeSat": -0.5, "hslYellowLum": 0.4,
			"hslGreenHue": -0.7, "hslAquaSat": 0.8, "hslBlueLum": -0.3,
			"hslPurpleHue": 1.0, "hslPurpleSat": 0.5, "hslMagentaLum": 0.9,
		}),
	)
	// Mỗi dải một ca riêng, dấu đổi luân phiên để cả hai chiều của mọi kênh đều chạy.
	for i, b := range []struct{ suffix, name string }{
		{"Red", "đỏ"}, {"Orange", "cam"}, {"Yellow", "vàng"}, {"Green", "lục"},
		{"Aqua", "ngọc"}, {"Blue", "lam"}, {"Purple", "tím"}, {"Magenta", "hồng tím"},
	} {
		sign := 1.0
		if i%2 == 1 {
			sign = -1
		}
		cases = append(cases, mk("hsl "+b.name, map[string]any{
			"hsl" + b.suffix + "Hue": 0.7 * sign,
			"hsl" + b.suffix + "Sat": 1.0 * sign,
			"hsl" + b.suffix + "Lum": 0.6 * sign,
		}))
	}

	levels := []float64{0, 0.02, 0.25, 0.5, 0.8, 1}
	for i := range cases {
		for _, r := range levels {
			for _, g := range levels {
				for _, b := range []float64{0, 0.3, 0.7, 1} {
					cases[i].In = append(cases[i].In, [3]float64{r, g, b})
				}
			}
		}
	}
	return cases
}

// TestGolden là nửa phía Go của phép đối chiếu; preview/adjust-test.ts là nửa kia.
//
// Đổi công thức có chủ đích thì chạy `go test ./internal/imaging/adjust -update`
// rồi sửa adjust.ts cho tới khi adjust-test.ts xanh lại.
func TestGolden(t *testing.T) {
	if *update {
		f := goldenFile{Note: "Sinh bởi go test ./internal/imaging/adjust -update. Đừng sửa tay."}
		for _, c := range goldenInputs() {
			c.Sanitized = FromOverrides(c.Overrides)
			for _, in := range c.In {
				r, g, b := c.Sanitized.Apply(in[0], in[1], in[2])
				c.Out = append(c.Out, [3]float64{round9(r), round9(g), round9(b)})
			}
			f.Cases = append(f.Cases, c)
		}
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("đọc golden: %v", err)
	}
	var f goldenFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	// Một file golden rỗng sẽ "qua" mọi so sánh.
	if want := len(goldenInputs()); len(f.Cases) != want {
		t.Fatalf("golden có %d ca, cần %d — chạy lại với -update", len(f.Cases), want)
	}
	for _, c := range f.Cases {
		got := FromOverrides(c.Overrides)
		if got != c.Sanitized {
			t.Errorf("%s: FromOverrides = %+v, golden %+v", c.Name, got, c.Sanitized)
		}
		if len(c.In) == 0 || len(c.In) != len(c.Out) {
			t.Fatalf("%s: golden hỏng", c.Name)
		}
		for i, in := range c.In {
			r, g, b := got.Apply(in[0], in[1], in[2])
			for ch, v := range [3]float64{r, g, b} {
				if math.Abs(v-c.Out[i][ch]) > 1e-6 {
					t.Fatalf("%s %v kênh %d: %v, golden %v", c.Name, in, ch, v, c.Out[i][ch])
				}
			}
		}
	}
}

func round9(v float64) float64 { return math.Round(v*1e9) / 1e9 }

func TestNeutralIsExact(t *testing.T) {
	a := FromOverrides(map[string]any{"amount": 0.3})
	if !a.IsNeutral() {
		t.Fatal("chỉ đổi amount vẫn phải là chưa chỉnh màu")
	}
	for i := 0; i < 256; i++ {
		v := float64(i) / 255
		w := float64(255-i) / 255
		if r, g, b := a.Apply(v, w, 0.5); r != v || g != w || b != 0.5 {
			t.Fatalf("mức %d bị đổi: %v %v %v", i, r, g, b)
		}
	}
	if (Adjustments{Shadows: 0.01}).IsNeutral() {
		t.Fatal("shadows khác 0 không phải trung tính")
	}
}

// Đường cong không đơn điệu nghĩa là vùng sáng hơn trong cảnh lại tối hơn trong
// ảnh — hiện ra như viền solarize ở trời và da. Phải đúng ở mọi góc của slider.
func TestGrayRampStaysMonotonic(t *testing.T) {
	ends := []float64{-1, 0, 1}
	for _, c := range ends {
		for _, h := range ends {
			for _, s := range ends {
				for _, ev := range []float64{-3, 0, 3} {
					a := Adjustments{Contrast: c, Highlights: h, Shadows: s, Exposure: ev}
					prev := -1.0
					for i := 0; i <= 1000; i++ {
						v := float64(i) / 1000
						r, _, _ := a.Apply(v, v, v)
						if r < prev-1e-12 {
							t.Fatalf("%+v: đảo chiều tại %v", a, v)
						}
						prev = r
					}
				}
			}
		}
	}
}

func TestDirections(t *testing.T) {
	apply := func(a Adjustments, v float64) [3]float64 {
		r, g, b := a.Apply(v, v, v)
		return [3]float64{r, g, b}
	}
	if c := apply(Adjustments{Temperature: 1}, 0.5); !(c[0] > c[1] && c[1] > c[2]) {
		t.Errorf("temperature dương phải ấm hơn: %v", c)
	}
	if c := apply(Adjustments{Tint: 1}, 0.5); !(c[0] > c[1] && c[2] > c[1]) {
		t.Errorf("tint dương phải ngả hồng tím: %v", c)
	}
	// +1 EV là gấp đôi ánh sáng, tính trong không gian tuyến tính.
	if c := apply(Adjustments{Exposure: 1}, 0.4); math.Abs(Decode(c[0])-2*Decode(0.4)) > 1e-9 {
		t.Errorf("+1 EV phải gấp đôi ánh sáng: %v", c)
	}
	sh := Adjustments{Shadows: 1}
	if dark, light := apply(sh, 0.15)[0]-0.15, apply(sh, 0.9)[0]-0.9; dark < 5*light {
		t.Errorf("shadows phải tác động chủ yếu vùng tối: %v so với %v", dark, light)
	}
	hi := Adjustments{Highlights: -1}
	if dark, light := 0.1-apply(hi, 0.1)[0], 0.7-apply(hi, 0.7)[0]; light < 5*dark {
		t.Errorf("highlights phải tác động chủ yếu vùng sáng: %v so với %v", light, dark)
	}
	r, g, b := (Adjustments{Saturation: -1}).Apply(0.9, 0.2, 0.4)
	if math.Abs(r-g) > 1e-12 || math.Abs(g-b) > 1e-12 {
		t.Errorf("saturation -1 phải ra xám: %v %v %v", r, g, b)
	}
}

// Bộ HSL có đúng 24 khoá; tất cả phải được Limit nhận, được kẹp và bằng 0 thì là
// không đổi một bit nào.
func TestHSLKeys(t *testing.T) {
	for _, suffix := range []string{"Hue", "Sat", "Lum"} {
		for band := range hslBands {
			key := []string{"hslRed", "hslOrange", "hslYellow", "hslGreen",
				"hslAqua", "hslBlue", "hslPurple", "hslMagenta"}[band] + suffix
			if Limit(key) != 1 {
				t.Errorf("Limit(%q) = %v, muốn 1", key, Limit(key))
			}
			if hi, lo := FromOverrides(map[string]any{key: 9.0}), FromOverrides(map[string]any{key: 1.0}); hi != lo {
				t.Errorf("%s = 9 phải kẹp về 1: %+v", key, hi)
			}
			if lo, hi := FromOverrides(map[string]any{key: -9.0}), FromOverrides(map[string]any{key: -1.0}); lo != hi {
				t.Errorf("%s = -9 phải kẹp về -1: %+v", key, lo)
			}
			if (FromOverrides(map[string]any{key: 0.25})).IsNeutral() {
				t.Errorf("%s khác 0 không phải trung tính", key)
			}
		}
	}
	if Limit("hslRoseHue") != 0 || Limit("hslRed") != 0 {
		t.Error("khoá HSL lạ phải bị từ chối")
	}
	zero := allHSL("Hue", 0.0)
	for _, b := range []string{"Sat", "Lum"} {
		for k, v := range allHSL(b, 0.0) {
			zero[k] = v
		}
	}
	a := FromOverrides(zero)
	if !a.IsNeutral() {
		t.Fatal("đặt đủ 24 khoá HSL bằng 0 vẫn phải là trung tính")
	}
	for i := 0; i < 64; i++ {
		c := [3]float64{float64(i*37%256) / 255, float64(i*91%256) / 255, float64(i*53%256) / 255}
		r, g, b := a.Apply(c[0], c[1], c[2])
		if r != c[0] || g != c[1] || b != c[2] {
			t.Fatalf("HSL bằng 0 đổi màu %v thành %v %v %v", c, r, g, b)
		}
	}
}

// Màu ở tâm một dải chỉ chịu tác động của dải đó; các dải khác để nguyên từng bit.
func TestHSLBandIsolation(t *testing.T) {
	// Mọi dải TRỪ dải đang xét, đặt hết về ±1.
	others := func(except string) Adjustments {
		m := map[string]any{}
		for _, band := range []string{"Red", "Orange", "Yellow", "Green", "Aqua", "Blue", "Purple", "Magenta"} {
			if band == except {
				continue
			}
			m["hsl"+band+"Hue"] = 1.0
			m["hsl"+band+"Sat"] = 1.0
			m["hsl"+band+"Lum"] = 1.0
		}
		return FromOverrides(m)
	}
	if r, g, b := others("Red").Apply(1, 0, 0); r != 1 || g != 0 || b != 0 {
		t.Errorf("đỏ thuần bị các dải khác đổi: %v %v %v", r, g, b)
	}
	if r, g, b := others("Green").Apply(0, 1, 0); r != 0 || g != 1 || b != 0 {
		t.Errorf("lục thuần bị các dải khác đổi: %v %v %v", r, g, b)
	}
	if r, g, b := others("Blue").Apply(0, 0, 1); r != 0 || g != 0 || b != 1 {
		t.Errorf("lam thuần bị các dải khác đổi: %v %v %v", r, g, b)
	}
	// Dải đỏ không được đụng tới lục thuần hay lam thuần.
	redOnly := Adjustments{HSLRedHue: 1, HSLRedSat: 1, HSLRedLum: 1}
	if r, g, b := redOnly.Apply(0, 1, 0); r != 0 || g != 1 || b != 0 {
		t.Errorf("dải đỏ đổi màu lục thuần: %v %v %v", r, g, b)
	}
	if r, g, b := redOnly.Apply(0, 0, 1); r != 0 || g != 0 || b != 1 {
		t.Errorf("dải đỏ đổi màu lam thuần: %v %v %v", r, g, b)
	}
	red := Adjustments{HSLRedHue: 1, HSLRedSat: 0.5, HSLRedLum: 0.5}
	if r, g, b := red.Apply(1, 0, 0); r == 1 && g == 0 && b == 0 {
		t.Error("đỏ thuần phải đổi khi kéo dải đỏ")
	}
	green := Adjustments{HSLGreenHue: -1}
	if r, g, b := green.Apply(0, 1, 0); r == 0 && g == 1 && b == 0 {
		t.Error("lục thuần phải đổi khi kéo dải lục")
	}

	// Màu ở giữa hai tâm (hue 15 = đỏ 0 và cam 30) chịu nửa trọng số từ mỗi dải.
	mid := [3]float64{1, 0.25, 0}
	r1, g1, b1 := (Adjustments{HSLRedLum: 1}).Apply(mid[0], mid[1], mid[2])
	r2, g2, b2 := (Adjustments{HSLOrangeLum: 1}).Apply(mid[0], mid[1], mid[2])
	if r1 != r2 || g1 != g2 || b1 != b2 {
		t.Errorf("hue 15 phải nhận trọng số bằng nhau từ đỏ và cam: %v vs %v", [3]float64{r1, g1, b1}, [3]float64{r2, g2, b2})
	}
	if r1 == mid[0] && g1 == mid[1] && b1 == mid[2] {
		t.Error("hue 15 phải đổi khi kéo một trong hai dải kề")
	}
}

// Xám và gần xám (bão hoà HSL dưới ngưỡng) không được đổi dù kéo mọi thanh HSL.
func TestHSLGreyUntouched(t *testing.T) {
	all := FromOverrides(map[string]any{
		"hslRedHue": 1.0, "hslRedSat": 1.0, "hslRedLum": 1.0,
		"hslOrangeHue": -1.0, "hslOrangeSat": 1.0, "hslOrangeLum": -1.0,
		"hslYellowHue": 1.0, "hslYellowSat": -1.0, "hslYellowLum": 1.0,
		"hslGreenHue": -1.0, "hslGreenSat": 1.0, "hslGreenLum": -1.0,
		"hslAquaHue": 1.0, "hslAquaSat": -1.0, "hslAquaLum": 1.0,
		"hslBlueHue": -1.0, "hslBlueSat": 1.0, "hslBlueLum": -1.0,
		"hslPurpleHue": 1.0, "hslPurpleSat": -1.0, "hslPurpleLum": 1.0,
		"hslMagentaHue": -1.0, "hslMagentaSat": 1.0, "hslMagentaLum": -1.0,
	})
	for _, c := range [][3]float64{
		{0, 0, 0}, {1, 1, 1}, {0.5, 0.5, 0.5}, {0.1, 0.1, 0.1},
		{0.5, 0.52, 0.5}, {0.2, 0.21, 0.20},
	} {
		_, s, _ := rgbToHSL(c[0], c[1], c[2])
		if s > HSLGreyFloor {
			t.Fatalf("màu thử %v có bão hoà %.3f, phải dưới ngưỡng", c, s)
		}
		r, g, b := all.Apply(c[0], c[1], c[2])
		if r != c[0] || g != c[1] || b != c[2] {
			t.Errorf("xám %v bị đổi thành %v %v %v", c, r, g, b)
		}
	}
	// Màu đủ bão hoà thì có đổi.
	if r, g, b := (Adjustments{HSLRedLum: 1}).Apply(0.8, 0.2, 0.2); r == 0.8 && g == 0.2 && b == 0.2 {
		t.Error("màu bão hoà phải chịu tác động của HSL")
	}
}

// Tông màu quay vòng qua 360°/0°, không kẹp và không sinh NaN.
func TestHSLHueWraps(t *testing.T) {
	// Hue 350 nằm giữa hồng tím 320 và đỏ 360: trọng số đỏ = 0.75. Xoay +30° × 0.75
	// = +22.5° → 372.5 → 12.5.
	r, g, b := hslToRGB(350, 1, 0.5)
	or, og, ob := (Adjustments{HSLRedHue: 1}).Apply(r, g, b)
	h, _, _ := rgbToHSL(or, og, ob)
	if want := 12.5; math.Abs(h-want) > 1e-9 {
		t.Errorf("hue 350 + 22.5° = %v, muốn %v", h, want)
	}
	// Hue 5 nằm trong dải đỏ với trọng số 1 - 5/30 = 5/6. Xoay -30° × 5/6 = -25° → -20° → 340°.
	r, g, b = hslToRGB(5, 1, 0.5)
	or, og, ob = (Adjustments{HSLRedHue: -1}).Apply(r, g, b)
	h, _, _ = rgbToHSL(or, og, ob)
	if want := 340.0; math.Abs(h-want) > 1e-9 {
		t.Errorf("hue 5 - 25° = %v, muốn %v", h, want)
	}
	// Xoay dương làm tông tăng (trước khi vòng), xoay âm làm giảm.
	r, g, b = hslToRGB(100, 1, 0.5)
	hPos, _, _ := rgbToHSL(applyOne(t, r, g, b, Adjustments{HSLGreenHue: 1}))
	hNeg, _, _ := rgbToHSL(applyOne(t, r, g, b, Adjustments{HSLGreenHue: -1}))
	if !(hPos > 100 && hNeg < 100) {
		t.Errorf("chiều xoay sai: +1 → %v, -1 → %v", hPos, hNeg)
	}
}

func applyOne(t *testing.T, r, g, b float64, a Adjustments) (float64, float64, float64) {
	t.Helper()
	or, og, ob := a.Apply(r, g, b)
	for _, v := range []float64{or, og, ob} {
		if math.IsNaN(v) || v < 0 || v > 1 {
			t.Fatalf("%+v cho màu ngoài [0,1]: %v %v %v", a, or, og, ob)
		}
	}
	return or, og, ob
}

// Độ sáng phải tăng đơn điệu theo thanh luminance ở cả tám dải: đảo chiều nghĩa là
// chỗ sáng hơn trong cảnh lại tối đi trong ảnh.
func TestHSLLuminanceMonotonic(t *testing.T) {
	bands := []string{"Red", "Orange", "Yellow", "Green", "Aqua", "Blue", "Purple", "Magenta"}
	set := func(band string, v float64) Adjustments {
		a := Adjustments{}
		switch band {
		case "Red":
			a.HSLRedLum = v
		case "Orange":
			a.HSLOrangeLum = v
		case "Yellow":
			a.HSLYellowLum = v
		case "Green":
			a.HSLGreenLum = v
		case "Aqua":
			a.HSLAquaLum = v
		case "Blue":
			a.HSLBlueLum = v
		case "Purple":
			a.HSLPurpleLum = v
		case "Magenta":
			a.HSLMagentaLum = v
		}
		return a
	}
	for i, band := range bands {
		r, g, b := hslToRGB(hslBands[i], 0.8, 0.4)
		prev := -1.0
		for step := -20; step <= 20; step++ {
			or, og, ob := set(band, float64(step)/20).Apply(r, g, b)
			_, _, l := rgbToHSL(or, og, ob)
			if l < prev-1e-12 {
				t.Fatalf("%s: độ sáng đảo chiều tại %v: %v rồi %v", band, float64(step)/20, prev, l)
			}
			prev = l
		}
		or, og, ob := set(band, -1).Apply(r, g, b)
		if or > 1e-9 || og > 1e-9 || ob > 1e-9 {
			t.Errorf("%s lum = -1 phải ra đen: %v %v %v", band, or, og, ob)
		}
		or, og, ob = set(band, 1).Apply(r, g, b)
		if or < 1-1e-9 || og < 1-1e-9 || ob < 1-1e-9 {
			t.Errorf("%s lum = 1 phải ra trắng: %v %v %v", band, or, og, ob)
		}
	}
}

func TestHSLSaturationAndHue(t *testing.T) {
	r, g, b := hslToRGB(0, 0.5, 0.5)
	or, og, ob := (Adjustments{HSLRedSat: -1}).Apply(r, g, b)
	if or != og || og != ob {
		t.Errorf("sat = -1 phải ra xám: %v %v %v", or, og, ob)
	}
	_, s0, _ := rgbToHSL(r, g, b)
	br, bg, bb := (Adjustments{HSLRedSat: 1}).Apply(r, g, b)
	_, s1, _ := rgbToHSL(br, bg, bb)
	if !(s1 > s0) {
		t.Errorf("sat = 1 phải tăng độ bão hoà: %v → %v", s0, s1)
	}
	// Hue xoay đủ 30° ở tâm dải (đỏ thuần) khi thanh đúng 1.
	rr, rg, rb := (Adjustments{HSLRedHue: 1}).Apply(1, 0, 0)
	h, _, _ := rgbToHSL(rr, rg, rb)
	if math.Abs(h-30) > 1e-9 {
		t.Errorf("hue 0 + 30° = %v, muốn 30", h)
	}
}
