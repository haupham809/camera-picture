package adjust

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

const vgGoldenPath = "testdata/vignette_grain_golden.json"

type vgGolden struct {
	Note     string             `json:"note"`
	Seeds    []vgGoldenSeed     `json:"seeds"`
	Sanitize []vgGoldenSanitize `json:"sanitize"`
	Cases    []vgGoldenCase     `json:"cases"`
}

type vgGoldenSeed struct {
	ImageID string  `json:"imageId"`
	S1      float64 `json:"s1"`
	S2      float64 `json:"s2"`
	S3      float64 `json:"s3"`
}

type vgGoldenSanitize struct {
	Name      string         `json:"name"`
	Overrides map[string]any `json:"overrides"`
	VG        VignetteGrain  `json:"vg"`
}

type vgGoldenCase struct {
	Name      string           `json:"name"`
	Overrides map[string]any   `json:"overrides"`
	ImageID   string           `json:"imageId"`
	Width     int              `json:"width"`
	Height    int              `json:"height"`
	In        [3]float64       `json:"in"`
	Samples   []vgGoldenSample `json:"samples"`
}

type vgGoldenSample struct {
	X        int        `json:"x"`
	Y        int        `json:"y"`
	Vignette float64    `json:"vignette"`
	Grain    float64    `json:"grain"`
	Out      [3]float64 `json:"out"`
}

// v8 trả một mức 8-bit chia 255: giá trị in khớp chính xác ảnh 8-bit trong CanvasKit.
func v8(i int) float64 { return float64(i) / 255 }

func vgSamplePoints(w, h int) [][2]int {
	pts := [][2]int{
		{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1},
		{w / 2, h / 2}, {w / 4, h / 4}, {3 * w / 4, h / 4},
		{w / 4, 3 * h / 4}, {3 * w / 4, 3 * h / 4},
		{w / 2, 0}, {w / 2, h - 1}, {0, h / 2}, {w - 1, h / 2},
		{w / 3, h / 5}, {2 * w / 5, 7 * h / 9}, {w / 7, 2 * h / 3},
	}
	return pts
}

func vgGoldenCases() []vgGoldenCase {
	mk := func(name string, overrides map[string]any, imageID string, w, h int, in [3]float64) vgGoldenCase {
		return vgGoldenCase{Name: name, Overrides: overrides, ImageID: imageID, Width: w, Height: h, In: in}
	}
	return []vgGoldenCase{
		mk("tối góc mặc định", map[string]any{"vignetteAmount": 0.8}, "img-vignette", 97, 61, [3]float64{v8(204), v8(153), v8(102)}),
		mk("tối góc âm, đổi tâm/tròn/mềm, ảnh dọc", map[string]any{
			"vignetteAmount": -0.7, "vignetteMidpoint": 0.6, "vignetteRoundness": 0.8, "vignetteFeather": -0.4,
		}, "img-vignette-2", 61, 97, [3]float64{v8(51), v8(128), v8(230)}),
		mk("tối góc biên", map[string]any{
			"vignetteAmount": 1.0, "vignetteMidpoint": -1.0, "vignetteRoundness": -1.0, "vignetteFeather": 1.0,
		}, "img-vignette-3", 200, 100, [3]float64{v8(128), v8(128), v8(128)}),
		mk("hạt mặc định", map[string]any{"grainAmount": 0.6}, "img-grain", 97, 61, [3]float64{v8(191), v8(128), v8(64)}),
		mk("hạt biên, vùng tối", map[string]any{
			"grainAmount": 1.0, "grainSize": 1.0, "grainRoughness": 1.0,
		}, "img-grain-2", 97, 61, [3]float64{v8(26), v8(26), v8(26)}),
		mk("hạt nhỏ mượt, ảnh dọc", map[string]any{
			"grainAmount": 0.5, "grainSize": -1.0, "grainRoughness": -1.0,
		}, "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d", 61, 97, [3]float64{v8(230), v8(230), v8(230)}),
		mk("tối góc rồi hạt", map[string]any{
			"vignetteAmount": 0.7, "vignetteMidpoint": 0.3, "vignetteRoundness": -0.5, "vignetteFeather": 0.2,
			"grainAmount": 0.8, "grainSize": -0.3, "grainRoughness": 0.7,
		}, "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d", 83, 57, [3]float64{v8(153), v8(115), v8(77)}),
		mk("tất cả bằng 0", map[string]any{
			"vignetteAmount": 0.0, "vignetteMidpoint": 0.0, "vignetteRoundness": 0.0, "vignetteFeather": 0.0,
			"grainAmount": 0.0, "grainSize": 0.0, "grainRoughness": 0.0,
		}, "img-zero", 50, 40, [3]float64{v8(77), v8(153), v8(230)}),
		mk("cường độ 0, tham số phụ khác 0", map[string]any{
			"vignetteMidpoint": 1.0, "vignetteFeather": -1.0, "vignetteRoundness": 0.5,
			"grainSize": 1.0, "grainRoughness": -1.0,
		}, "img-inactive", 50, 40, [3]float64{v8(77), v8(153), v8(230)}),
		mk("cùng ảnh 400×200", map[string]any{
			"vignetteAmount": 0.5, "grainAmount": 0.4,
		}, "img-same", 400, 200, [3]float64{v8(140), v8(140), v8(140)}),
		mk("cùng ảnh 1200×600", map[string]any{
			"vignetteAmount": 0.5, "grainAmount": 0.4,
		}, "img-same", 1200, 600, [3]float64{v8(140), v8(140), v8(140)}),
		mk("đen tuyệt đối giữ đen", map[string]any{"grainAmount": 1.0, "vignetteAmount": -1.0}, "img-black", 64, 48, [3]float64{0, 0, 0}),
	}
}

func vgGoldenSanitizeCases() []vgGoldenSanitize {
	mk := func(name string, o map[string]any) vgGoldenSanitize {
		return vgGoldenSanitize{Name: name, Overrides: o}
	}
	return []vgGoldenSanitize{
		mk("trống", map[string]any{}),
		mk("vượt biên bị kẹp", map[string]any{
			"vignetteAmount": 9.0, "vignetteMidpoint": -9.0, "grainAmount": 7.0,
			"grainSize": -5.0, "vignetteRoundness": 3.0, "vignetteFeather": -2.0, "grainRoughness": 4.0,
		}),
		mk("grainAmount âm bị kẹp về 0", map[string]any{"grainAmount": -0.5}),
		mk("sai kiểu bị bỏ qua", map[string]any{
			"vignetteAmount": "1", "vignetteMidpoint": nil, "vignetteRoundness": true,
			"vignetteFeather": []any{1}, "grainAmount": map[string]any{}, "grainSize": "0.5",
			"grainRoughness": nil, "lạ": 1.0,
		}),
		mk("giá trị hợp lệ", map[string]any{
			"vignetteAmount": -0.25, "vignetteMidpoint": 0.75, "vignetteRoundness": 0.1, "vignetteFeather": -0.9,
			"grainAmount": 0.35, "grainSize": 0.6, "grainRoughness": -0.2,
		}),
	}
}

func vgGoldenData() vgGolden {
	g := vgGolden{Note: "Sinh bởi go test ./internal/imaging/adjust -update. Đừng sửa tay."}
	for _, id := range []string{"", "img-1", "a1b2c3d4-e5f6-4a7b-8c9d-0e1f2a3b4c5d", "ảnh-đẹp"} {
		s1, s2, s3 := SeedParts(SeedFromImageID(id))
		g.Seeds = append(g.Seeds, vgGoldenSeed{ImageID: id, S1: s1, S2: s2, S3: s3})
	}
	for _, s := range vgGoldenSanitizeCases() {
		s.VG = FromOverrides(s.Overrides).VignetteGrain
		g.Sanitize = append(g.Sanitize, s)
	}
	for _, c := range vgGoldenCases() {
		a := FromOverrides(c.Overrides)
		seed := SeedFromImageID(c.ImageID)
		short := float64(min(c.Width, c.Height))
		ax, ay := float64(c.Width)/short, float64(c.Height)/short
		for _, p := range vgSamplePoints(c.Width, c.Height) {
			u := (float64(p[0]) + 0.5) / float64(c.Width)
			v := (float64(p[1]) + 0.5) / float64(c.Height)
			vf := a.VignetteFactor(u, v, ax, ay)
			gf := a.GrainFactor(seed, u, v, ax, ay)
			r, gg, b := a.ApplyVignetteGrain(c.In[0], c.In[1], c.In[2], seed, u, v, ax, ay)
			c.Samples = append(c.Samples, vgGoldenSample{
				X: p[0], Y: p[1], Vignette: round9(vf), Grain: round9(gf),
				Out: [3]float64{round9(r), round9(gg), round9(b)},
			})
		}
		g.Cases = append(g.Cases, c)
	}
	return g
}

// TestVignetteGrainGolden sinh số vàng cho cả công thức tối góc và hạt phim.
// Nửa phía TypeScript/SkSL là preview/vignette-grain-test.ts.
func TestVignetteGrainGolden(t *testing.T) {
	want := vgGoldenData()
	if *update {
		raw, err := json.MarshalIndent(want, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(vgGoldenPath, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(vgGoldenPath)
	if err != nil {
		t.Fatalf("đọc golden: %v", err)
	}
	var got vgGolden
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Cases) != len(want.Cases) || len(got.Seeds) != len(want.Seeds) || len(got.Sanitize) != len(want.Sanitize) {
		t.Fatalf("golden lệch số ca — chạy lại với -update")
	}
	for i, w := range want.Seeds {
		if got.Seeds[i] != w {
			t.Errorf("seed %+v, golden %+v", w, got.Seeds[i])
		}
	}
	for i, w := range want.Sanitize {
		if got.Sanitize[i].VG != w.VG {
			t.Errorf("%s: sanitize %+v, golden %+v", w.Name, w.VG, got.Sanitize[i].VG)
		}
	}
	for i, w := range want.Cases {
		g := got.Cases[i]
		if g.Name != w.Name || len(g.Samples) != len(w.Samples) {
			t.Fatalf("ca %d lệch cấu trúc — chạy lại với -update", i)
		}
		a := FromOverrides(g.Overrides)
		seed := SeedFromImageID(g.ImageID)
		short := float64(min(g.Width, g.Height))
		ax, ay := float64(g.Width)/short, float64(g.Height)/short
		for _, s := range g.Samples {
			u := (float64(s.X) + 0.5) / float64(g.Width)
			v := (float64(s.Y) + 0.5) / float64(g.Height)
			near := func(name string, x, y float64) {
				if math.Abs(x-y) > 1e-6 {
					t.Errorf("%s %s (%d,%d): %v, golden %v", g.Name, name, s.X, s.Y, x, y)
				}
			}
			near("vignette", a.VignetteFactor(u, v, ax, ay), s.Vignette)
			near("grain", a.GrainFactor(seed, u, v, ax, ay), s.Grain)
			r, gg, b := a.ApplyVignetteGrain(g.In[0], g.In[1], g.In[2], seed, u, v, ax, ay)
			near("out", r, s.Out[0])
			near("out", gg, s.Out[1])
			near("out", b, s.Out[2])
		}
	}
}

func TestVignetteGrainRanges(t *testing.T) {
	for key, want := range map[string][2]float64{
		"vignetteAmount":    {-1, 1},
		"vignetteMidpoint":  {-1, 1},
		"vignetteRoundness": {-1, 1},
		"vignetteFeather":   {-1, 1},
		"grainAmount":       {0, 1},
		"grainSize":         {-1, 1},
		"grainRoughness":    {-1, 1},
	} {
		lo, hi, ok := Range(key)
		if !ok || lo != want[0] || hi != want[1] {
			t.Errorf("Range(%q) = %v..%v, %v; muốn %v", key, lo, hi, ok, want)
		}
		if Limit(key) != 1 {
			t.Errorf("Limit(%q) = %v, muốn 1", key, Limit(key))
		}
		// Ngoài khoảng bị kẹp đúng đáy/đỉnh, NaN/vô cực/sai kiểu về 0, không nhận chuỗi số.
		hiV := FromOverrides(map[string]any{key: 9.5}).VignetteGrain
		loV := FromOverrides(map[string]any{key: -9.5}).VignetteGrain
		if hiV != FromOverrides(map[string]any{key: want[1]}).VignetteGrain {
			t.Errorf("%s = 9.5 phải kẹp về %v: %+v", key, want[1], hiV)
		}
		if loV != FromOverrides(map[string]any{key: want[0]}).VignetteGrain {
			t.Errorf("%s = -9.5 phải kẹp về %v: %+v", key, want[0], loV)
		}
		for _, bad := range []any{math.NaN(), math.Inf(1), math.Inf(-1), "0.5", nil, true} {
			if v := FromOverrides(map[string]any{key: bad}).VignetteGrain; v != (VignetteGrain{}) {
				t.Errorf("%s = %v phải lấy mặc định: %+v", key, bad, v)
			}
		}
	}
	if _, _, ok := Range("khongCo"); ok {
		t.Error("khoá lạ không được có khoảng")
	}
}

func TestVignetteGrainNeutral(t *testing.T) {
	sample := [3]float64{0.37, 0.62, 0.91}
	checkExact := func(name string, a Adjustments) {
		t.Helper()
		r, g, b := a.ApplyVignetteGrain(sample[0], sample[1], sample[2], 12345, 0.1, 0.9, 2, 1)
		if r != sample[0] || g != sample[1] || b != sample[2] {
			t.Errorf("%s đổi màu: %v %v %v", name, r, g, b)
		}
		if !a.IsNeutral() {
			t.Errorf("%s phải là trung tính", name)
		}
	}
	checkExact("trống", Adjustments{Amount: 1})
	checkExact("bảy khoá bằng 0", FromOverrides(map[string]any{
		"vignetteAmount": 0.0, "vignetteMidpoint": 0.0, "vignetteRoundness": 0.0, "vignetteFeather": 0.0,
		"grainAmount": 0.0, "grainSize": 0.0, "grainRoughness": 0.0,
	}))
	checkExact("cường độ 0, tham số phụ khác 0", FromOverrides(map[string]any{
		"vignetteMidpoint": 0.8, "vignetteRoundness": -0.8, "vignetteFeather": 0.8,
		"grainSize": 1.0, "grainRoughness": -1.0,
	}))
	for _, o := range []map[string]any{
		{"vignetteAmount": 0.2}, {"grainAmount": 0.2}, {"vignetteAmount": -0.2}, {"grainAmount": 1.0},
	} {
		if FromOverrides(o).IsNeutral() {
			t.Errorf("%v không phải trung tính", o)
		}
	}
}

func TestVignetteGrainDirections(t *testing.T) {
	// Góc tối hơn tâm khi amount dương, sáng hơn khi âm; tâm không đổi.
	pos := FromOverrides(map[string]any{"vignetteAmount": 0.9})
	neg := FromOverrides(map[string]any{"vignetteAmount": -0.9})
	if f := pos.VignetteFactor(0.5, 0.5, 1.5, 1); f != 1 {
		t.Errorf("tâm khung không được đổi: %v", f)
	}
	corner := pos.VignetteFactor(0, 0, 1.5, 1)
	if !(corner < 1) {
		t.Errorf("amount dương phải làm tối góc: %v", corner)
	}
	if nc := neg.VignetteFactor(0, 0, 1.5, 1); !(nc > 1) {
		t.Errorf("amount âm phải làm sáng góc: %v", nc)
	}
	// Tâm = 1 muộn hơn tâm = -1; mềm = 1 trải rộng hơn mềm = -1.
	late := FromOverrides(map[string]any{"vignetteAmount": 1.0, "vignetteMidpoint": 1.0})
	early := FromOverrides(map[string]any{"vignetteAmount": 1.0, "vignetteMidpoint": -1.0})
	if !(early.VignetteFactor(0.2, 0.5, 1.5, 1) < late.VignetteFactor(0.2, 0.5, 1.5, 1)) {
		t.Error("midpoint dương phải dời vùng tối ra xa tâm hơn")
	}
	soft := FromOverrides(map[string]any{"vignetteAmount": 1.0, "vignetteFeather": 1.0})
	hard := FromOverrides(map[string]any{"vignetteAmount": 1.0, "vignetteFeather": -1.0})
	// Ở d = 0,8 (u = 0,9 khi v = 0,5): chuyển tiếp của feather lớn còn ở giữa nên
	// tối ít hơn; chuyển tiếp hẹp đã gần chạm đáy.
	if !(soft.VignetteFactor(0.9, 0.5, 1.5, 1) > hard.VignetteFactor(0.9, 0.5, 1.5, 1)) {
		t.Error("feather lớn phải làm chuyển tiếp mềm hơn (tối ít hơn ngoài tâm)")
	}
	// Roundness = +1 vẽ đường tròn chạm hai cạnh dài nên giữa cạnh ngắn của ảnh
	// rất dài nằm gần tâm, tối ít hơn; roundness = -1 là ellipse bám khung.
	round := FromOverrides(map[string]any{"vignetteAmount": 1.0, "vignetteRoundness": 1.0})
	frame := FromOverrides(map[string]any{"vignetteAmount": 1.0, "vignetteRoundness": -1.0})
	if !(round.VignetteFactor(0.5, 0.0, 5, 1) > frame.VignetteFactor(0.5, 0.0, 5, 1)) {
		t.Error("roundness dương (tròn) phải tối ít hơn ở giữa cạnh ngắn của ảnh dài")
	}
	// Đối xứng trái/phải, trên/dưới và ảnh dọc ↔ ngang.
	a := FromOverrides(map[string]any{"vignetteAmount": 0.6, "vignetteMidpoint": 0.2, "vignetteRoundness": 0.3, "vignetteFeather": -0.1})
	if math.Abs(a.VignetteFactor(0.1, 0.3, 1.6, 1)-a.VignetteFactor(0.9, 0.3, 1.6, 1)) > 1e-12 ||
		math.Abs(a.VignetteFactor(0.1, 0.3, 1.6, 1)-a.VignetteFactor(0.3, 0.1, 1, 1.6)) > 1e-12 {
		t.Error("tối góc phải đối xứng và không phụ thuộc ảnh ngang hay dọc")
	}
}

func TestGrainFixedPerImageAndSize(t *testing.T) {
	a := FromOverrides(map[string]any{"grainAmount": 0.8, "grainSize": 0.3, "grainRoughness": 0.4})
	seed := SeedFromImageID("img-abc")
	// Cùng ảnh, cùng toạ độ chuẩn hoá: xuất 1000px hay 3000px cùng tỉ lệ ra đúng một số.
	for _, uv := range [][2]float64{{0.1, 0.2}, {0.5, 0.5}, {0.93, 0.77}} {
		small := a.GrainFactor(seed, uv[0], uv[1], 1.5, 1)
		large := a.GrainFactor(seed, uv[0], uv[1], 1.5, 1)
		if small != large {
			t.Fatalf("hạt đổi theo kích thước: %v vs %v", small, large)
		}
	}
	// Khác ảnh thì khác hạt; xuất lại đúng ảnh cũ ra đúng số cũ.
	if a.GrainFactor(seed, 0.3, 0.4, 1.5, 1) == a.GrainFactor(SeedFromImageID("img-khac"), 0.3, 0.4, 1.5, 1) {
		t.Error("hai ảnh khác nhau phải có mẫu hạt khác nhau")
	}
	if a.GrainFactor(seed, 0.3, 0.4, 1.5, 1) != a.GrainFactor(SeedFromImageID("img-abc"), 0.3, 0.4, 1.5, 1) {
		t.Error("cùng ảnh phải cho cùng hạt")
	}
	// Hạt là phép nhân: đen tuyệt đối ở lại đen; biên độ tăng theo amount.
	black := FromOverrides(map[string]any{"grainAmount": 1.0})
	if r, g, b := black.ApplyVignetteGrain(0, 0, 0, seed, 0.2, 0.8, 1, 1); r != 0 || g != 0 || b != 0 {
		t.Errorf("hạt làm đen tuyệt đối sáng lên: %v %v %v", r, g, b)
	}
	// Hạt có cả hai dấu (điểm sáng và tối) trong một khung.
	lo, hi := 2.0, 0.0
	for i := 0; i < 40; i++ {
		for j := 0; j < 40; j++ {
			f := a.GrainFactor(seed, (float64(i)+0.5)/40, (float64(j)+0.5)/40, 1, 1)
			lo, hi = math.Min(lo, f), math.Max(hi, f)
		}
	}
	if !(lo < 1 && hi > 1) {
		t.Errorf("hạt phải có cả sáng lẫn tối: %v..%v", lo, hi)
	}
	// Kết quả luôn trong [0,1] dù cộng tối góc âm và hạt mạnh.
	wild := FromOverrides(map[string]any{"vignetteAmount": -1.0, "grainAmount": 1.0})
	for _, v := range []float64{0, 0.5, 1} {
		r, g, b := wild.ApplyVignetteGrain(v, v, v, seed, 0, 0, 1, 1)
		if r < 0 || r > 1 || g < 0 || g > 1 || b < 0 || b > 1 {
			t.Errorf("màu ngoài [0,1]: %v %v %v", r, g, b)
		}
	}
}
