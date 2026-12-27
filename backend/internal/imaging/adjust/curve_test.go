package adjust

import (
	"encoding/json"
	"errors"
	"flag"
	"math"
	"os"
	"testing"
)

var updateCurveGolden = flag.Bool("update-curve", false, "ghi lại testdata/tone_curve_golden.json")

const toneCurveGoldenPath = "testdata/tone_curve_golden.json"

type toneCurveGoldenFile struct {
	Note  string                `json:"note"`
	Cases []toneCurveGoldenCase `json:"cases"`
}

type toneCurveGoldenCase struct {
	Name      string                  `json:"name"`
	Overrides map[string]any          `json:"overrides"`
	Sanitized map[string][][2]float64 `json:"sanitized"`
	In        [][3]float64            `json:"in"`
	Out       [][3]float64            `json:"out"`
}

func curvePointsOrEmpty(c *ToneCurve) [][2]float64 {
	if p := c.Points(); p != nil {
		return p
	}
	return [][2]float64{}
}

func sanitizedCurves(a Adjustments) map[string][][2]float64 {
	return map[string][][2]float64{
		"toneCurve":      curvePointsOrEmpty(a.ToneCurve),
		"toneCurveRed":   curvePointsOrEmpty(a.ToneCurveRed),
		"toneCurveGreen": curvePointsOrEmpty(a.ToneCurveGreen),
		"toneCurveBlue":  curvePointsOrEmpty(a.ToneCurveBlue),
	}
}

func toneCurveGoldenInputs() []toneCurveGoldenCase {
	mk := func(name string, o map[string]any) toneCurveGoldenCase {
		return toneCurveGoldenCase{Name: name, Overrides: o}
	}
	cases := []toneCurveGoldenCase{
		mk("trống", map[string]any{}),
		mk("đường thẳng rỗng", map[string]any{"toneCurve": [][2]float64{}}),
		mk("đường thẳng hai điểm", map[string]any{"toneCurve": [][2]float64{{0, 0}, {1, 1}}}),
		mk("đường thẳng ba điểm", map[string]any{"toneCurve": [][2]float64{{0, 0}, {0.25, 0.25}, {1, 1}}}),
		mk("master chữ S", map[string]any{"toneCurve": [][2]float64{{0, 0}, {0.25, 0.18}, {0.75, 0.82}, {1, 1}}}),
		mk("master đảo", map[string]any{"toneCurve": [][2]float64{{0, 1}, {1, 0}}}),
		mk("master hai điểm cong", map[string]any{"toneCurve": [][2]float64{{0, 0}, {1, 0.5}}}),
		mk("master có điểm gấp", map[string]any{"toneCurve": [][2]float64{{0, 0}, {0.3, 0.2}, {0.5, 0.7}, {0.7, 0.2}, {1, 1}}}),
		mk("ba kênh riêng", map[string]any{
			"toneCurveRed":   [][2]float64{{0, 0}, {0.5, 0.65}, {1, 1}},
			"toneCurveGreen": [][2]float64{{0, 0.05}, {0.5, 0.5}, {1, 0.95}},
			"toneCurveBlue":  [][2]float64{{0, 0}, {0.5, 0.35}, {1, 1}},
		}),
		mk("tổng hợp với thanh khác", map[string]any{
			"exposure": 0.3, "contrast": 0.2, "saturation": 0.1, "hslRedHue": 0.4,
			"toneCurve":      [][2]float64{{0, 0}, {0.3, 0.22}, {0.7, 0.8}, {1, 1}},
			"toneCurveRed":   [][2]float64{{0, 0.05}, {1, 0.95}},
			"toneCurveBlue":  [][2]float64{{0, 0.1}, {0.5, 0.4}, {1, 1}},
			"toneCurveGreen": [][2]float64{{0, 0}, {0.4, 0.55}, {1, 1}},
		}),
		mk("vượt biên bị kẹp", map[string]any{"toneCurve": [][2]float64{{-0.5, -0.2}, {0.5, 1.4}, {1.2, 0.8}}}),
		mk("sai thứ tự và trùng x", map[string]any{"toneCurve": [][2]float64{{1, 0.9}, {0.4, 0.6}, {0.4, 0.2}, {0, 0.1}}}),
		mk("quá số điểm", map[string]any{"toneCurve": [][2]float64{
			{0, 0}, {0.1, 0.05}, {0.2, 0.1}, {0.3, 0.2}, {0.4, 0.25},
			{0.5, 0.4}, {0.6, 0.55}, {0.7, 0.7}, {0.8, 0.85}, {1, 1},
		}}),
		mk("điểm sai kiểu bị bỏ", map[string]any{
			"toneCurve":      []any{[]any{0.0, 0.0}, "hỏng", []any{0.5, 0.6, 0.7}, []any{1.0}, []any{0.5, 0.7}, []any{"0.5", 0.4}, []any{1.0, 1.0}},
			"toneCurveRed":   "x",
			"toneCurveGreen": map[string]any{"a": 1.0},
			"toneCurveBlue":  nil,
		}),
		mk("chỉ một điểm", map[string]any{"toneCurve": [][2]float64{{0.5, 0.8}}}),
	}

	levels := []float64{0, 0.1, 0.25, 0.5, 0.75, 0.9, 1}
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

func TestToneCurveGolden(t *testing.T) {
	if *updateCurveGolden {
		f := toneCurveGoldenFile{Note: "Sinh bởi go test ./internal/imaging/adjust -run TestToneCurveGolden -update-curve. Đừng sửa tay."}
		for _, c := range toneCurveGoldenInputs() {
			a := FromOverrides(c.Overrides)
			c.Sanitized = sanitizedCurves(a)
			for _, in := range c.In {
				r, g, b := a.Apply(in[0], in[1], in[2])
				c.Out = append(c.Out, [3]float64{round9(r), round9(g), round9(b)})
			}
			f.Cases = append(f.Cases, c)
		}
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(toneCurveGoldenPath, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	raw, err := os.ReadFile(toneCurveGoldenPath)
	if err != nil {
		t.Fatalf("đọc golden đường cong: %v", err)
	}
	var f toneCurveGoldenFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if want := len(toneCurveGoldenInputs()); len(f.Cases) != want {
		t.Fatalf("golden đường cong có %d ca, cần %d — chạy lại với -update-curve", len(f.Cases), want)
	}
	for _, c := range f.Cases {
		a := FromOverrides(c.Overrides)
		gotSan := sanitizedCurves(a)
		for _, key := range []string{"toneCurve", "toneCurveRed", "toneCurveGreen", "toneCurveBlue"} {
			if !curvesEqual(gotSan[key], c.Sanitized[key]) {
				t.Errorf("%s: %s chuẩn hoá = %v, golden %v", c.Name, key, gotSan[key], c.Sanitized[key])
			}
		}
		if len(c.In) == 0 || len(c.In) != len(c.Out) {
			t.Fatalf("%s: golden hỏng", c.Name)
		}
		for i, in := range c.In {
			r, g, b := a.Apply(in[0], in[1], in[2])
			for ch, v := range [3]float64{r, g, b} {
				if math.Abs(v-c.Out[i][ch]) > 1e-6 {
					t.Fatalf("%s %v kênh %d: %v, golden %v", c.Name, in, ch, v, c.Out[i][ch])
				}
			}
		}
	}
}

func curvesEqual(a, b [][2]float64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestToneCurveIdentityExact(t *testing.T) {
	identities := []map[string]any{
		{},
		{"toneCurve": [][2]float64{}},
		{"toneCurve": [][2]float64{{0, 0}, {1, 1}}},
		{"toneCurve": [][2]float64{{0, 0}, {0.5, 0.5}, {1, 1}}},
		{"toneCurveRed": [][2]float64{{0, 0}, {1, 1}}, "toneCurveBlue": [][2]float64{{0, 0}, {0.3, 0.3}, {1, 1}}},
	}
	for _, o := range identities {
		a := FromOverrides(o)
		if !a.IsNeutral() {
			t.Errorf("%v phải là trung tính: %+v", o, sanitizedCurves(a))
		}
	}
	plain := FromOverrides(map[string]any{"exposure": 0.4, "contrast": 0.3, "saturation": -0.2})
	for _, o := range identities {
		o2 := map[string]any{}
		for k, v := range o {
			o2[k] = v
		}
		o2["exposure"], o2["contrast"], o2["saturation"] = 0.4, 0.3, -0.2
		a := FromOverrides(o2)
		if !plain.Equal(a) {
			t.Fatalf("%v không được đổi Adjustments", o)
		}
		for i := 0; i < 256; i++ {
			v := float64(i) / 255
			w := float64(255-i) / 255
			r1, g1, b1 := plain.Apply(v, w, 0.5)
			r2, g2, b2 := a.Apply(v, w, 0.5)
			if r1 != r2 || g1 != g2 || b1 != b2 {
				t.Fatalf("%v làm đổi bit ở mức %d: %v %v %v so với %v %v %v", o, i, r1, g1, b1, r2, g2, b2)
			}
		}
	}
}

func TestToneCurveSanitizeRules(t *testing.T) {
	// NaN/vô cực ở từng toạ độ bị bỏ, không làm hỏng cả đường.
	a := FromOverrides(map[string]any{"toneCurve": []any{
		[]any{0.0, 0.0},
		[]any{math.NaN(), 0.3},
		[]any{0.4, math.Inf(1)},
		[]any{0.5, 0.7},
		[]any{1.0, 1.0},
	}})
	if got, want := a.ToneCurve.Points(), [][2]float64{{0, 0}, {0.5, 0.7}, {1, 1}}; !curvesEqual(got, want) {
		t.Errorf("NaN/vô cực: %v, muốn %v", got, want)
	}
	// Sắp xếp theo x, trùng x giữ điểm sau.
	a = FromOverrides(map[string]any{"toneCurve": [][2]float64{{1, 0.9}, {0.4, 0.6}, {0.4, 0.2}, {0, 0.1}}})
	if got, want := a.ToneCurve.Points(), [][2]float64{{0, 0.1}, {0.4, 0.2}, {1, 0.9}}; !curvesEqual(got, want) {
		t.Errorf("sắp xếp/trùng x: %v, muốn %v", got, want)
	}
	// Quá 8 điểm: giữ 7 điểm đầu và điểm cuối.
	pts := [][2]float64{{0, 0}, {0.1, 0.05}, {0.2, 0.1}, {0.3, 0.2}, {0.4, 0.25}, {0.5, 0.4}, {0.6, 0.55}, {0.7, 0.7}, {0.8, 0.85}, {1, 1}}
	a = FromOverrides(map[string]any{"toneCurve": pts})
	got := a.ToneCurve.Points()
	if len(got) != MaxToneCurvePoints || got[MaxToneCurvePoints-1] != [2]float64{1, 1} || got[MaxToneCurvePoints-2] != pts[6] {
		t.Errorf("quá số điểm: %v", got)
	}
	// Ngoài khoảng bị kẹp.
	a = FromOverrides(map[string]any{"toneCurve": [][2]float64{{-1, -2}, {0.5, 2}, {3, 0.5}}})
	if got, want := a.ToneCurve.Points(), [][2]float64{{0, 0}, {0.5, 1}, {1, 0.5}}; !curvesEqual(got, want) {
		t.Errorf("kẹp: %v, muốn %v", got, want)
	}
	// Thiếu điểm hay sai kiểu là đường thẳng.
	for _, v := range []any{
		nil, "x", 1.0, []any{[]any{0.5, 0.8}}, [][2]float64{{0, 0}},
	} {
		if a := FromOverrides(map[string]any{"toneCurve": v}); a.ToneCurve != nil {
			t.Errorf("%v phải là đường thẳng, nhận %v", v, a.ToneCurve.Points())
		}
	}
	// Giá trị ngoài điểm đầu/cuối thì kẹp về giá trị đầu/cuối.
	c := FromOverrides(map[string]any{"toneCurve": [][2]float64{{0.2, 0.3}, {0.8, 0.7}}}).ToneCurve
	if c.Eval(0) != 0.3 || c.Eval(0.2) != 0.3 || c.Eval(0.8) != 0.7 || c.Eval(1) != 0.7 {
		t.Errorf("kẹp hai đầu: %v %v %v %v", c.Eval(0), c.Eval(0.2), c.Eval(0.8), c.Eval(1))
	}
}

func TestToneCurveMonotonicAndNoOvershoot(t *testing.T) {
	a := FromOverrides(map[string]any{"toneCurve": [][2]float64{{0, 0}, {0.2, 0.1}, {0.4, 0.45}, {0.6, 0.5}, {0.8, 0.9}, {1, 1}}})
	prev := -1.0
	for i := 0; i <= 2000; i++ {
		x := float64(i) / 2000
		y := a.ToneCurve.Eval(x)
		if y < prev-1e-12 {
			t.Fatalf("không đơn điệu tại %v: %v rồi %v", x, prev, y)
		}
		if y < 0 || y > 1 {
			t.Fatalf("vọt khỏi [0,1] tại %v: %v", x, y)
		}
		prev = y
	}
	// Một điểm nhô giữa hai điểm phẳng không được tạo vọt âm.
	bump := FromOverrides(map[string]any{"toneCurve": [][2]float64{{0, 0.5}, {0.5, 0.7}, {1, 0.5}}}).ToneCurve
	for i := 0; i <= 1000; i++ {
		x := float64(i) / 1000
		y := bump.Eval(x)
		if y < 0.5-1e-12 || y > 0.7+1e-12 {
			t.Fatalf("vọt khoảng điểm điều khiển tại %v: %v", x, y)
		}
	}
}

func TestToneCurveChannelIsolation(t *testing.T) {
	red := FromOverrides(map[string]any{"toneCurveRed": [][2]float64{{0, 0}, {0.5, 0.8}, {1, 1}}})
	r, g, b := red.Apply(0.5, 0.4, 0.3)
	if r == 0.5 || g != 0.4 || b != 0.3 {
		t.Errorf("chỉ kênh đỏ được đổi: %v %v %v", r, g, b)
	}
	master := FromOverrides(map[string]any{"toneCurve": [][2]float64{{0, 0}, {0.5, 0.8}, {1, 1}}})
	r2, g2, b2 := master.Apply(0.5, 0.5, 0.5)
	if r2 != g2 || g2 != b2 || r2 <= 0.5 {
		t.Errorf("master áp cả ba kênh: %v %v %v", r2, g2, b2)
	}
}

func TestToneCurveOrderAfterOtherSteps(t *testing.T) {
	o := map[string]any{
		"exposure": 0.4, "contrast": 0.2, "saturation": 0.1,
		"toneCurve":      [][2]float64{{0, 0}, {0.5, 0.7}, {1, 1}},
		"toneCurveRed":   [][2]float64{{0, 0.1}, {1, 0.9}},
		"toneCurveGreen": [][2]float64{{0, 0}, {0.5, 0.6}, {1, 1}},
	}
	a := FromOverrides(o)
	base := FromOverrides(map[string]any{"exposure": 0.4, "contrast": 0.2, "saturation": 0.1})
	r, g, b := base.Apply(0.3, 0.2, 0.7)
	wantR := a.ToneCurveRed.Eval(a.ToneCurve.Eval(clamp01(r)))
	wantG := a.ToneCurveGreen.Eval(a.ToneCurve.Eval(clamp01(g)))
	wantB := clamp01(a.ToneCurve.Eval(clamp01(b)))
	gotR, gotG, gotB := a.Apply(0.3, 0.2, 0.7)
	if math.Abs(gotR-wantR) > 1e-12 || math.Abs(gotG-wantG) > 1e-12 || math.Abs(gotB-wantB) > 1e-12 {
		t.Errorf("thứ tự đường cong: %v %v %v, muốn %v %v %v", gotR, gotG, gotB, wantR, wantG, wantB)
	}
}

func TestValidateToneCurve(t *testing.T) {
	ok := [][2]float64{{0, 0}, {0.5, 0.6}, {1, 1}}
	if err := ValidateToneCurve(nil); err != nil {
		t.Errorf("rỗng phải hợp lệ: %v", err)
	}
	if err := ValidateToneCurve(ok); err != nil {
		t.Errorf("hợp lệ bị từ chối: %v", err)
	}
	for name, pts := range map[string][][2]float64{
		"một điểm":     {{0, 0}},
		"quá 8 điểm":   {{0, 0}, {.1, .1}, {.2, .2}, {.3, .3}, {.4, .4}, {.5, .5}, {.6, .6}, {.7, .7}, {1, 1}},
		"x ngoài":      {{-0.1, 0}, {1, 1}},
		"y ngoài":      {{0, 0}, {1, 1.1}},
		"NaN":          {{0, 0}, {math.NaN(), 0.5}, {1, 1}},
		"vô cực":       {{0, 0}, {0.5, math.Inf(-1)}, {1, 1}},
		"x không tăng": {{0, 0}, {0.5, 0.5}, {0.5, 0.6}, {1, 1}},
		"x giảm":       {{0, 0}, {0.6, 0.5}, {0.4, 0.6}, {1, 1}},
	} {
		if err := ValidateToneCurve(pts); !errors.Is(err, errInvalidCurve) {
			t.Errorf("%s: %v, muốn lỗi", name, err)
		}
	}
}
