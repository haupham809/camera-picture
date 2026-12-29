package albumlayout

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"
)

func ptr(v float64) *float64 { return &v }

func baseItems() []Item {
	t0 := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	aspects := []float64{1.5, 0.667, 1.0, 1.5, 0.667, 1.5, 1.0}
	ratings := []int{5, 0, 3, 4, 0, 2, 5}
	out := make([]Item, len(aspects))
	for i := range aspects {
		out[i] = Item{
			ImageID:    "img-" + string(rune('a'+i)),
			Filename:   "DSC_000" + string(rune('1'+i)) + ".JPG",
			CapturedAt: t0.Add(time.Duration(i) * time.Second),
			Rating:     ratings[i],
			Flagged:    i%2 == 0,
			Aspect:     aspects[i],
		}
	}
	return out
}

func cfgOf(t *testing.T, s Spec) Config {
	t.Helper()
	cfg, err := Normalize(s)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	return cfg
}

func TestNormalizeAndValidation(t *testing.T) {
	c := cfgOf(t, Spec{})
	if c.Size != "20x20" || c.WidthMm != 200 || c.HeightMm != 200 ||
		c.MarginMm != DefaultMarginMm || c.BleedMm != DefaultBleedMm ||
		c.GutterMm != DefaultGutterMm || c.DPI != DefaultDPI || c.Order != "capture" {
		t.Fatalf("mặc định sai: %+v", c)
	}
	c = cfgOf(t, Spec{Size: "30X20", PerPage: 3, Cover: true, MarginMm: ptr(0), BleedMm: ptr(0), GutterMm: ptr(0), DPI: 150, Order: "rating", BlankPages: 2})
	if c.Size != "30x20" || c.WidthMm != 300 || c.HeightMm != 200 || c.PerPage != 3 ||
		c.MarginMm != 0 || c.BleedMm != 0 || c.GutterMm != 0 || c.DPI != 150 || c.BlankPages != 2 {
		t.Fatalf("tham số tường minh sai: %+v", c)
	}
	bad := []Spec{
		{Size: "40x40"},
		{PerPage: -1},
		{PerPage: 5},
		{MarginMm: ptr(-1)},
		{MarginMm: ptr(45)},
		{MarginMm: ptr(95)}, // còn trong khoảng nhưng vùng nội dung < 20mm
		{BleedMm: ptr(11)},
		{GutterMm: ptr(31)},
		{GutterMm: ptr(99), MarginMm: ptr(20)},
		{Order: "random"},
		{BlankPages: -1},
		{BlankPages: MaxBlankPages + 1},
		{DPI: 50},
		{MinRating: 6},
		{ImageIDs: []string{" "}},
		{Spread: true, MarginMm: ptr(45)},
	}
	for _, s := range bad {
		if _, err := Normalize(s); err == nil {
			t.Errorf("chấp nhận tham số sai: %+v", s)
		}
	}
}

func TestSelectFilters(t *testing.T) {
	items := baseItems()
	items[0].Rejected = true
	sel, excluded, err := Select(items, Spec{MinRating: 3})
	if err != nil {
		t.Fatal(err)
	}
	if excluded != 4 || len(sel) != 3 { // img-b,img-e bị loại vì sao; img-a rejected, img-f 2 sao
		t.Fatalf("lọc sao: %d ảnh, loại %d — %+v", len(sel), excluded, idsOf(sel))
	}
	if !reflect.DeepEqual(idsOf(sel), []string{"img-c", "img-d", "img-g"}) {
		t.Fatalf("id sau lọc = %v", idsOf(sel))
	}
	sel, excluded, err = Select(items, Spec{FlaggedOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if excluded != 4 || len(sel) != 3 {
		t.Fatalf("lọc cờ: %d ảnh, loại %d", len(sel), excluded)
	}
	for _, it := range sel {
		if !it.Flagged || it.Rejected {
			t.Errorf("ảnh không hợp lệ lọt vào: %+v", it)
		}
	}
	sel, excluded, err = Select(items, Spec{ImageIDs: []string{"img-d", "img-b"}})
	if err != nil || excluded != 5 || len(sel) != 2 {
		t.Fatalf("lọc imageIds: %v %d %d", err, len(sel), excluded)
	}
	if _, _, err := Select(items, Spec{ImageIDs: []string{"khong-co"}}); err == nil {
		t.Error("imageIds lạ phải báo lỗi")
	}
	if _, _, err := Select(items, Spec{MinRating: 9}); err == nil {
		t.Error("minRating ngoài khoảng phải báo lỗi")
	}
}

func idsOf(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.ImageID
	}
	return out
}

func TestOrderDeterministic(t *testing.T) {
	items := baseItems()
	items[0].CapturedAt = items[2].CapturedAt
	for _, order := range []string{"capture", "filename", "rating"} {
		a := OrderItems(items, order)
		rev := append([]Item(nil), items...)
		for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
			rev[i], rev[j] = rev[j], rev[i]
		}
		b := OrderItems(rev, order)
		if !reflect.DeepEqual(idsOf(a), idsOf(b)) {
			t.Errorf("order %s không tất định: %v vs %v", order, idsOf(a), idsOf(b))
		}
	}
	// rating: cao trước, cùng hạng thì theo giờ chụp.
	r := OrderItems(baseItems(), "rating")
	if r[0].Rating != 5 || r[len(r)-1].Rating != 0 {
		t.Errorf("order rating sai: %v", []int{r[0].Rating, r[len(r)-1].Rating})
	}
}

func rectsOverlap(a, b Rect) bool {
	const eps = 1e-7
	ow := math.Min(a.X+a.W, b.X+b.W) - math.Max(a.X, b.X)
	oh := math.Min(a.Y+a.H, b.Y+b.H) - math.Max(a.Y, b.Y)
	return ow > eps && oh > eps
}

func checkLayoutInvariants(t *testing.T, cfg Config, items []Item, layout Layout) {
	t.Helper()
	seen := map[string]int{}
	for _, p := range layout.Pages {
		for i, s := range p.Slots {
			if s.PhotoID == "" {
				t.Errorf("trang %d khung %d không có ảnh", p.Index, i)
				continue
			}
			seen[s.PhotoID]++
			f := s.Frame
			if f.W <= 0 || f.H <= 0 {
				t.Errorf("khung rỗng: %+v", s)
			}
			var safe Rect
			if p.Kind == "cover" {
				coverCfg := cfg
				coverCfg.Spread = false
				coverCfg.GutterMm = 0
				safe = sideSafeRect(coverCfg, 0)
			} else {
				safe = sideSafeRect(cfg, s.Side)
			}
			const eps = 1e-6
			if f.X < safe.X-eps || f.Y < safe.Y-eps ||
				f.X+f.W > safe.X+safe.W+eps || f.Y+f.H > safe.Y+safe.H+eps {
				t.Errorf("trang %d ảnh %s ra ngoài vùng an toàn: frame=%+v safe=%+v", p.Index, s.PhotoID, f, safe)
			}
			if s.Side != 0 && s.Side != 1 {
				t.Errorf("side lạ: %d", s.Side)
			}
			if p.Spread && s.Side == 1 && f.X < cfg.WidthMm-eps {
				t.Errorf("ảnh bên phải spread không nằm ở nửa phải: %+v", f)
			}
			if !p.Spread && s.Side != 0 {
				t.Errorf("trang không spread có side %d", s.Side)
			}
		}
		for i := 0; i < len(p.Slots); i++ {
			for j := i + 1; j < len(p.Slots); j++ {
				if rectsOverlap(p.Slots[i].Frame, p.Slots[j].Frame) {
					t.Errorf("trang %d chồng lấn: %+v và %+v", p.Index, p.Slots[i].Frame, p.Slots[j].Frame)
				}
			}
		}
	}
	if len(items) > 0 {
		for _, it := range items {
			if seen[it.ImageID] != 1 {
				t.Errorf("ảnh %s xuất hiện %d lần (muốn đúng 1)", it.ImageID, seen[it.ImageID])
			}
		}
	}
	// Thứ tự trang liên tiếp và đúng chỉ số.
	for i, p := range layout.Pages {
		if p.Index != i+1 {
			t.Errorf("chỉ số trang %d, muốn %d", p.Index, i+1)
		}
	}
	// Cảnh báo crop khớp với khung.
	warn := map[string]Warning{}
	for _, w := range layout.Warnings {
		warn[w.ImageID] = w
	}
	for _, p := range layout.Pages {
		for _, s := range p.Slots {
			if s.Missing {
				if _, ok := warn[s.PhotoID]; ok {
					t.Errorf("cảnh báo crop cho ảnh thiếu %s", s.PhotoID)
				}
				continue
			}
			if s.Crop >= float64(CropWarnPercent)/100 {
				w, ok := warn[s.PhotoID]
				if !ok || w.Page != p.Index || w.CropPercent < CropWarnPercent {
					t.Errorf("thiếu cảnh báo crop cho %s: crop=%.3f warn=%+v", s.PhotoID, s.Crop, w)
				}
			} else if _, ok := warn[s.PhotoID]; ok {
				t.Errorf("cảnh báo crop thừa cho %s: crop=%.3f", s.PhotoID, s.Crop)
			}
		}
	}
	// Tất định: đảo thứ tự đầu vào cho ra đúng bố cục cũ.
	rev := append([]Item(nil), items...)
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	again, err := Plan(cfg, rev)
	if err != nil {
		t.Fatalf("Plan lần hai: %v", err)
	}
	a, _ := json.Marshal(layout)
	b, _ := json.Marshal(again)
	if string(a) != string(b) {
		t.Errorf("bố cục không tất định khi đảo đầu vào:\n%s\n%s", a, b)
	}
}

func TestPlanInvariantsManyCases(t *testing.T) {
	items := baseItems()
	// Một ảnh thiếu bản in: vẫn giữ khung giữ chỗ và có trong danh sách missing.
	items[2].Missing = true
	items[2].MissingCode = MissingNoSource
	items[2].MissingReason = "chưa có ảnh"
	cases := []Spec{
		{PerPage: 1},
		{PerPage: 2},
		{PerPage: 3},
		{PerPage: 4},
		{PerPage: 0},
		{Size: "30x30", PerPage: 2},
		{Size: "30x20", PerPage: 2},
		{Size: "20x30", PerPage: 3},
		{Size: "30x30", PerPage: 2, Cover: true},
		{Size: "30x30", PerPage: 2, Cover: true, CoverImageID: "img-d"},
		{Size: "30x30", PerPage: 4, Cover: true, BlankPages: 2},
		{Size: "30x20", PerPage: 1, Spread: true},
		{Size: "30x20", PerPage: 2, Spread: true, Cover: true, BlankPages: 1},
		{Size: "20x20", PerPage: 1, Spread: true},
		{Order: "filename", PerPage: 3, MarginMm: ptr(12), BleedMm: ptr(5), GutterMm: ptr(6)},
		{Order: "rating", PerPage: 0, Cover: true},
	}
	for _, spec := range cases {
		cfg := cfgOf(t, spec)
		layout, err := Plan(cfg, items)
		if err != nil {
			t.Fatalf("%+v: Plan: %v", spec, err)
		}
		checkLayoutInvariants(t, cfg, items, layout)
		if spec.Cover {
			if len(layout.Pages) == 0 || layout.Pages[0].Kind != "cover" || layout.Pages[0].Spread || layout.Pages[0].WidthMm != cfg.WidthMm {
				t.Errorf("%+v: trang bìa sai: %+v", spec, layout.Pages[0])
			}
			if len(layout.Pages[0].Slots) != 1 {
				t.Errorf("%+v: bìa phải 1 ảnh", spec)
			}
		}
		if spec.Spread {
			for _, p := range layout.Pages {
				if p.Kind == "cover" {
					continue
				}
				if !p.Spread || p.WidthMm != 2*cfg.WidthMm {
					t.Errorf("%+v: trang spread sai kích thước: %+v", spec, p)
				}
			}
		}
		// Ảnh thiếu luôn được báo, không âm thầm bỏ.
		if len(layout.Missing) != 1 || layout.Missing[0].ImageID != "img-c" || layout.Missing[0].Code != MissingNoSource {
			t.Errorf("%+v: missing = %+v", spec, layout.Missing)
		}
	}
}

func TestPlanBalancedPagination(t *testing.T) {
	items := baseItems()[:5]
	cfg := cfgOf(t, Spec{PerPage: 2})
	layout, err := Plan(cfg, items)
	if err != nil {
		t.Fatal(err)
	}
	counts := make([]int, len(layout.Pages))
	for i, p := range layout.Pages {
		counts[i] = len(p.Slots)
	}
	// 5 ảnh / 2 mỗi trang → 3 trang chia 2,2,1 thay vì 2,2,1 là cân bằng nhất.
	if !reflect.DeepEqual(counts, []int{2, 2, 1}) {
		t.Errorf("phân trang = %v", counts)
	}
	items6 := baseItems()[:6]
	for _, perPage := range []int{2, 3, 4} {
		cfg := cfgOf(t, Spec{PerPage: perPage})
		l, _ := Plan(cfg, items6)
		for i := 1; i < len(l.Pages); i++ {
			if d := abs(len(l.Pages[i].Slots) - len(l.Pages[i-1].Slots)); d > 1 {
				t.Errorf("perPage %d: trang %d và %d lệch %d ảnh", perPage, i, i+1, d)
			}
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestPlanAutoPerPageAndCrop(t *testing.T) {
	landscapes := []Item{
		{ImageID: "a", Filename: "a", Aspect: 1.5},
		{ImageID: "b", Filename: "b", Aspect: 1.5},
		{ImageID: "c", Filename: "c", Aspect: 1.5},
		{ImageID: "d", Filename: "d", Aspect: 1.5},
	}
	cfg := cfgOf(t, Spec{Size: "20x20", PerPage: 0})
	layout, err := Plan(cfg, landscapes)
	if err != nil {
		t.Fatal(err)
	}
	// Trang vuông: 2 ảnh nằm hai hàng có tỉ lệ gần 3:2 hơn 1 ảnh hay 4 ảnh.
	if layout.PerPage != 2 {
		t.Errorf("tự động chọn %d ảnh/trang, muốn 2", layout.PerPage)
	}
	// Mỗi khung ít cắt hơn hẳn so với một ảnh phủ cả trang.
	for _, p := range layout.Pages {
		for _, s := range p.Slots {
			if s.Crop >= 0.30 {
				t.Errorf("cắt nhiều bất thường: %+v", s)
			}
		}
	}
	// Một ảnh vuông trên trang vuông không bị cắt và không cảnh báo.
	sqCfg := cfgOf(t, Spec{Size: "20x20", PerPage: 1})
	l, _ := Plan(sqCfg, []Item{{ImageID: "sq", Filename: "sq", Aspect: 1}})
	if len(l.Warnings) != 0 || l.Pages[0].Slots[0].Crop > 1e-9 {
		t.Errorf("ảnh vuông bị cắt: %+v %+v", l.Warnings, l.Pages[0].Slots[0])
	}
	// Ảnh 3:2 vào trang vuông 1 ảnh bị cắt 33% → cảnh báo.
	l, _ = Plan(sqCfg, []Item{{ImageID: "wide", Filename: "wide", Aspect: 1.5}})
	if len(l.Warnings) != 1 || l.Warnings[0].CropPercent < 30 || l.Warnings[0].Page != 1 {
		t.Errorf("thiếu cảnh báo cắt nhiều: %+v (slot=%+v)", l.Warnings, l.Pages[0].Slots[0])
	}
}

func TestPlanCoverAndBlank(t *testing.T) {
	items := baseItems()[:4]
	cfg := cfgOf(t, Spec{PerPage: 2, Cover: true, CoverImageID: "img-d", BlankPages: 2})
	layout, err := Plan(cfg, items)
	if err != nil {
		t.Fatal(err)
	}
	if layout.Pages[0].Kind != "cover" || layout.Pages[0].Slots[0].PhotoID != "img-d" {
		t.Fatalf("bìa sai: %+v", layout.Pages[0])
	}
	// 3 ảnh còn lại → 2 trang nội dung (2,1) + 2 trang trống = 1 bìa + 4 = 5 trang.
	if len(layout.Pages) != 5 {
		t.Fatalf("số trang = %d, muốn 5", len(layout.Pages))
	}
	if layout.Pages[3].Kind != "blank" || layout.Pages[4].Kind != "blank" || len(layout.Pages[4].Slots) != 0 {
		t.Errorf("trang trống sai: %+v", layout.Pages[3:])
	}
	if layout.PhysicalPages != 5 || layout.PerPage != 2 {
		t.Errorf("physical=%d perPage=%d", layout.PhysicalPages, layout.PerPage)
	}
	// Ảnh bìa không nằm lại trang nội dung.
	for _, p := range layout.Pages[1:] {
		for _, s := range p.Slots {
			if s.PhotoID == "img-d" {
				t.Error("ảnh bìa bị đặt trùng ở trang nội dung")
			}
		}
	}
	// coverImageId không được chọn phải báo lỗi rõ.
	if _, err := Plan(cfgOf(t, Spec{Cover: true, CoverImageID: "khong-co"}), items); err == nil {
		t.Error("coverImageId lạ phải báo lỗi")
	}
	// Album chỉ có bìa: 1 trang.
	one, err := Plan(cfgOf(t, Spec{Cover: true}), items[:1])
	if err != nil || len(one.Pages) != 1 || one.Pages[0].Kind != "cover" {
		t.Errorf("album một ảnh: %+v %v", one.Pages, err)
	}
	if _, err := Plan(cfgOf(t, Spec{}), nil); !errors.Is(err, ErrNoPhotos) {
		t.Errorf("rỗng phải trả ErrNoPhotos: %v", err)
	}
}

func TestPlanSpreadPairsPages(t *testing.T) {
	items := baseItems()[:5]
	cfg := cfgOf(t, Spec{Size: "30x20", Spread: true, PerPage: 2, BlankPages: 1})
	layout, err := Plan(cfg, items)
	if err != nil {
		t.Fatal(err)
	}
	// 5 ảnh / 2 mỗi trang = 3 trang vật lý (2,2,1) + 1 trống = 4 → 2 spread.
	if len(layout.Pages) != 2 {
		t.Fatalf("số spread = %d, muốn 2", len(layout.Pages))
	}
	if layout.PhysicalPages != 4 {
		t.Errorf("physical = %d, muốn 4", layout.PhysicalPages)
	}
	if len(layout.Pages[0].Slots) != 4 || len(layout.Pages[1].Slots) != 1 {
		t.Errorf("số ảnh mỗi spread = %d, %d", len(layout.Pages[0].Slots), len(layout.Pages[1].Slots))
	}
	if layout.Pages[0].WidthMm != 600 || layout.Pages[0].HeightMm != 200 {
		t.Errorf("kích thước spread = %.0fx%.0f", layout.Pages[0].WidthMm, layout.Pages[0].HeightMm)
	}
	// Ảnh bên trái nằm nửa trái, bên phải nằm nửa phải, không chạm gáy.
	for _, s := range layout.Pages[0].Slots {
		mid := s.Frame.X + s.Frame.W/2
		if s.Side == 0 && mid >= 300 {
			t.Errorf("ảnh trái vắt qua gáy: %+v", s.Frame)
		}
		if s.Side == 1 && mid <= 300 {
			t.Errorf("ảnh phải vắt qua gáy: %+v", s.Frame)
		}
	}
}

func TestPlanCropFraction(t *testing.T) {
	for _, tc := range []struct {
		img, frame, want float64
	}{
		{1.5, 1.5, 0},
		{1, 1, 0},
		{1.5, 1, 1 - 1.0/1.5},
		{1, 1.5, 1 - 1.0/1.5},
		{2, 1, 0.5},
		{0, 2, 0},
	} {
		got := CropFraction(tc.img, tc.frame)
		if math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("CropFraction(%v,%v)=%v, muốn %v", tc.img, tc.frame, got, tc.want)
		}
	}
}
