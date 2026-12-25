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
