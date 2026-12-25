package geometry

import (
	"encoding/json"
	"math"
	"testing"
)

func TestFromOverridesTolerant(t *testing.T) {
	if got := FromOverrides(nil); got != Neutral() {
		t.Errorf("nil: %+v", got)
	}
	if got := FromOverrides(map[string]any{"crop": "x"}); got != Neutral() {
		t.Errorf("sai kiểu: %+v", got)
	}
	for name, o := range map[string]map[string]any{
		"nan":       {"crop": map[string]any{"x": math.NaN(), "y": math.Inf(1), "w": math.NaN(), "h": -1.0, "angle": math.NaN()}},
		"rác":       {"crop": map[string]any{"x": "0.2", "y": true, "w": 0, "h": 5.0}},
		"rỗng":      {"crop": map[string]any{}},
		"số nguyên": {"crop": map[string]any{"x": 1, "y": 0, "w": 2, "h": 1, "angle": 99}},
	} {
		c := FromOverrides(o)
		if c.W < MinSide || c.H < MinSide || c.X < 0 || c.Y < 0 || c.X+c.W > 1+1e-12 || c.Y+c.H > 1+1e-12 {
			t.Errorf("%s: ngoài khoảng: %+v", name, c)
		}
		if c.Angle < -MaxAngle || c.Angle > MaxAngle {
			t.Errorf("%s: góc ngoài khoảng: %+v", name, c)
		}
	}
	// JSON thực tế: số là float64.
	var raw map[string]any
	if err := json.Unmarshal([]byte(`{"crop":{"x":0.1,"y":0.2,"w":0.5,"h":0.6,"angle":-12.5}}`), &raw); err != nil {
		t.Fatal(err)
	}
	want := Crop{X: 0.1, Y: 0.2, W: 0.5, H: 0.6, Angle: -12.5}
	if got := FromOverrides(raw); got != want {
		t.Errorf("JSON: %+v, cần %+v", got, want)
	}
	// w kéo dài quá mép phải thì bị cắt lại, không để tràn ảnh.
	c := Crop{X: 0.7, Y: 0.8, W: 0.9, H: 0.9}.Clean()
	if math.Abs(c.X+c.W-1) > 1e-12 || math.Abs(c.Y+c.H-1) > 1e-12 {
		t.Errorf("phải kẹp vào trong ảnh: %+v", c)
	}
	if Neutral().IsNeutral() == false || (Crop{W: 1, H: 1, Angle: 0.01}).IsNeutral() {
		t.Error("IsNeutral sai")
	}
	if (Crop{X: 0.1, W: 0.8, H: 1}).IsNeutral() {
		t.Error("cắt lệch phải là khác trung tính")
	}
}

func TestIdentityMapping(t *testing.T) {
	// Không cắt, không xoay: tâm pixel đầu ra trùng đúng tâm pixel nguồn cho mọi hướng EXIF.
	const sw, sh = 64, 32
	type pt struct{ ox, oy, sx, sy float64 }
	cases := map[int][]pt{
		1: {{0, 0, 0, 0}, {63, 31, 63, 31}, {20, 10, 20, 10}},
		2: {{0, 0, 63, 0}, {63, 31, 0, 31}, {20, 10, 43, 10}},
		3: {{0, 0, 63, 31}, {63, 31, 0, 0}, {20, 10, 43, 21}},
		4: {{0, 0, 0, 31}, {63, 31, 63, 0}, {20, 10, 20, 21}},
		5: {{0, 0, 0, 0}, {31, 63, 63, 31}, {10, 20, 20, 10}},
		6: {{0, 0, 0, 31}, {31, 63, 63, 0}, {10, 20, 20, 21}},
		7: {{0, 0, 63, 31}, {31, 63, 0, 0}, {10, 20, 43, 21}},
		8: {{0, 0, 63, 0}, {31, 63, 0, 31}, {10, 20, 43, 10}},
	}
	for o, pts := range cases {
		v := NewView(sw, sh, o, 0, Neutral())
		if (o >= 5) != (v.OutW == 32) || v.OutW*v.OutH != 64*32 {
			t.Fatalf("orientation %d: kích thước %d×%d", o, v.OutW, v.OutH)
		}
		if v.Scale != 1 || !v.Crop.IsNeutral() {
			t.Fatalf("orientation %d: scale %v", o, v.Scale)
		}
		for _, p := range pts {
			sx, sy := v.SourceAt(p.ox+0.5, p.oy+0.5)
			if math.Abs(sx-p.sx) > 1e-9 || math.Abs(sy-p.sy) > 1e-9 {
				t.Errorf("orientation %d, pixel (%v,%v): nguồn (%v,%v), cần (%v,%v)", o, p.ox, p.oy, sx, sy, p.sx, p.sy)
			}
		}
	}
}

func TestFitLongEdge(t *testing.T) {
	if w, h := FitLongEdge(40, 20, 400); w != 40 || h != 20 {
		t.Errorf("không được phóng to: %d×%d", w, h)
	}
	if w, h := FitLongEdge(400, 200, 100); w != 100 || h != 50 {
		t.Errorf("thu: %d×%d", w, h)
	}
	if w, h := FitLongEdge(10, 3, 5); w != 5 || h != 2 {
		t.Errorf("làm tròn: %d×%d", w, h)
	}
}

func TestCropAndAutoScale(t *testing.T) {
	// Khung 2:1, xoay 20°: mọi góc của khung cắt phải nằm trong ảnh nguồn sau khi
	// ánh xạ ngược; hệ số phóng phải nhỏ nhất thoả điều kiện đó.
	const sw, sh = 800, 600
	c := Crop{X: 0.1, Y: 0.2, W: 0.6, H: 0.4, Angle: 20}
	v := NewView(sw, sh, 1, 0, c)
	if v.OutW != int(math.Round(0.6*sw)) || v.OutH != int(math.Round(0.4*sh)) {
		t.Fatalf("kích thước đầu ra %d×%d", v.OutW, v.OutH)
	}
	// Kiểm tra ở toạ độ chuẩn hoá của ảnh đã xoay.
	x0, y0 := c.X, c.Y
	x1, y1 := c.X+c.W, c.Y+c.H
	margin := 1e-9
	for _, pt := range [][2]float64{{0, 0}, {float64(v.OutW), 0}, {0, float64(v.OutH)}, {float64(v.OutW), float64(v.OutH)}} {
		sx, sy := v.SourceAt(pt[0], pt[1])
		ux, uy := (sx+0.5)/sw, (sy+0.5)/sh
		if ux < x0-margin || ux > x1+margin || uy < y0-margin || uy > y1+margin {
			t.Errorf("góc (%v,%v) ánh xạ ra ngoài khung: (%v,%v) không thuộc [%v,%v]×[%v,%v]", pt[0], pt[1], ux, uy, x0, x1, y0, y1)
		}
	}
	// Công thức: a = 0.3·800 = 240, b = 0.2·600 = 120; max(a/b,b/a) = 2.
	rad := 20 * math.Pi / 180
	want := math.Cos(rad) + 2*math.Sin(rad)
	if math.Abs(v.Scale-want) > 1e-12 {
		t.Errorf("scale = %v, cần %v", v.Scale, want)
	}
	// Xoay tròn vuông 45°: scale = √2 và điểm giữa cạnh trên đi đúng vào giữa cạnh phải.
	sq := NewView(400, 400, 1, 0, Crop{W: 1, H: 1, Angle: 45})
	if math.Abs(sq.Scale-math.Sqrt2) > 1e-12 {
		t.Errorf("vuông 45°: scale = %v", sq.Scale)
	}
	sx, sy := sq.SourceAt(400, 0) // góc trên-phải đầu ra = giữa cạnh trên nguồn
	if math.Abs(sx-199.5) > 1e-9 || math.Abs(sy+0.5) > 1e-9 {
		t.Errorf("vuông 45°: (%v,%v), cần (199.5,-0.5)", sx, sy)
	}
}

func TestAngleSignClockwise(t *testing.T) {
	// Góc dương = nội dung xoay theo chiều kim đồng hồ: điểm gần đỉnh ảnh (trên
	// tâm) chuyển sang bên phải.
	v := NewView(100, 100, 1, 0, Crop{W: 1, H: 1, Angle: 10})
	rad := 10 * math.Pi / 180
	// Điểm nguồn (50, 10) (phía trên tâm) xuất hiện tại đâu trong khung đầu ra?
	// p = c + s·R(θ)·(q - c), với R xoay theo chiều kim đồng hồ trên màn hình (y hướng xuống).
	s := v.Scale
	// Toạ độ mép nguồn: (50, 10) nằm phía trên tâm ảnh.
	qx, qy := 50.0, 10.0
	px := 50 + s*(math.Cos(rad)*(qx-50)-math.Sin(rad)*(qy-50))
	py := 50 + s*(math.Sin(rad)*(qx-50)+math.Cos(rad)*(qy-50))
	if px <= 51 || py >= 49 {
		t.Fatalf("phép tính kỳ vọng sai: %v,%v", px, py)
	}
	sx, sy := v.SourceAt(px, py)
	if math.Abs(sx-(qx-0.5)) > 1e-9 || math.Abs(sy-(qy-0.5)) > 1e-9 {
		t.Errorf("SourceAt(%v,%v) = (%v,%v), cần (%v,%v) — chiều xoay sai", px, py, sx, sy, qx-0.5, qy-0.5)
	}
}

func TestLongEdgeWithCropAndOrientation(t *testing.T) {
	// Cạnh dài vẫn bị chặn bởi LongEdge sau khi cắt và đổi trục.
	v := NewView(6000, 4000, 6, 1200, Crop{X: 0.25, Y: 0.25, W: 0.5, H: 0.5, Angle: 5})
	// orientation 6 đổi trục: ảnh dọc 800×1200, thu theo cạnh dài 1200.
	if v.FitW != 800 || v.FitH != 1200 {
		t.Fatalf("Fit = %d×%d", v.FitW, v.FitH)
	}
	if v.OutW != 400 || v.OutH != 600 || max(v.OutW, v.OutH) > 1200 {
		t.Errorf("Out = %d×%d", v.OutW, v.OutH)
	}
}

func TestDegenerateNeverZero(t *testing.T) {
	for _, c := range []Crop{{0, 0, 0, 0, 0}, {-5, -5, -1, -1, 1000}, {0.999, 0.999, 0.5, 0.5, -1000}} {
		c = c.Clean()
		if c.W < MinSide || c.H < MinSide {
			t.Errorf("%+v: cạnh quá nhỏ", c)
		}
		v := NewView(3, 2, 1, 0, c)
		if v.OutW < 1 || v.OutH < 1 {
			t.Errorf("%+v: đầu ra %d×%d", c, v.OutW, v.OutH)
		}
		for _, f := range []float64{v.A, v.B, v.C, v.D, v.E, v.F, v.Scale, v.Width} {
			if math.IsNaN(f) || math.IsInf(f, 0) {
				t.Fatalf("%+v: hệ số không hữu hạn", c)
			}
		}
	}
}
