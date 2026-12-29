package albumlayout

import (
	"encoding/json"
	"flag"
	"math"
	"os"
	"path/filepath"
	"testing"
)

var updateGolden = flag.Bool("update", false, "ghi lại testdata/album-layout-golden.json")

type goldenFile struct {
	Note  string         `json:"note"`
	Cases []goldenLayout `json:"cases"`
}

type goldenLayout struct {
	Name          string       `json:"name"`
	PerPage       int          `json:"perPage"`
	PhysicalPages int          `json:"physicalPages"`
	Missing       []Missing    `json:"missing"`
	Warnings      []Warning    `json:"warnings"`
	Pages         []goldenPage `json:"pages"`
}

type goldenPage struct {
	Index    int          `json:"index"`
	Kind     string       `json:"kind"`
	WidthMm  float64      `json:"widthMm"`
	HeightMm float64      `json:"heightMm"`
	Spread   bool         `json:"spread,omitempty"`
	Slots    []goldenSlot `json:"slots"`
}

type goldenSlot struct {
	PhotoID     string     `json:"photoId,omitempty"`
	Filename    string     `json:"filename,omitempty"`
	Frame       [4]float64 `json:"frame"` // x, y, w, h (mm)
	Crop        float64    `json:"crop"`
	Missing     bool       `json:"missing,omitempty"`
	MissingCode string     `json:"missingCode,omitempty"`
	Side        int        `json:"side"`
}

func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}

func snapshot(name string, layout Layout) goldenLayout {
	out := goldenLayout{
		Name: name, PerPage: layout.PerPage, PhysicalPages: layout.PhysicalPages,
		Missing: layout.Missing, Warnings: layout.Warnings, Pages: []goldenPage{},
	}
	if out.Missing == nil {
		out.Missing = []Missing{}
	}
	if out.Warnings == nil {
		out.Warnings = []Warning{}
	}
	for _, p := range layout.Pages {
		gp := goldenPage{
			Index: p.Index, Kind: p.Kind, WidthMm: round3(p.WidthMm),
			HeightMm: round3(p.HeightMm), Spread: p.Spread, Slots: []goldenSlot{},
		}
		for _, s := range p.Slots {
			gp.Slots = append(gp.Slots, goldenSlot{
				PhotoID: s.PhotoID, Filename: s.Filename,
				Frame: [4]float64{round3(s.Frame.X), round3(s.Frame.Y), round3(s.Frame.W), round3(s.Frame.H)},
				Crop:  round3(s.Crop), Missing: s.Missing, MissingCode: s.MissingCode, Side: s.Side,
			})
		}
		out.Pages = append(out.Pages, gp)
	}
	return out
}

func TestLayoutGolden(t *testing.T) {
	items := baseItems()
	items[2].Missing = true
	items[2].MissingCode = MissingNoSource
	items[2].MissingReason = "chưa có ảnh"

	cases := []struct {
		name  string
		spec  Spec
		items []Item
	}{
		{name: "auto-mixed-20x20", spec: Spec{Size: "20x20", Order: "capture"}, items: items},
		{name: "spread-30x20-cover", spec: Spec{Size: "30x20", Spread: true, PerPage: 2, Cover: true, CoverImageID: "img-d", BlankPages: 1}, items: items[:6]},
		{name: "grid-30x30-four-filename", spec: Spec{Size: "30x30", PerPage: 4, Order: "filename", MarginMm: ptr(10), BleedMm: ptr(5), GutterMm: ptr(6)}, items: items[:5]},
		{name: "rating-cover-30x30", spec: Spec{Size: "30x30", Cover: true, PerPage: 1, Order: "rating"}, items: items[:4]},
	}
	var file goldenFile
	file.Note = "Sinh bởi go test ./internal/albumlayout -run TestLayoutGolden -update. Khung mm, gốc trên-trái của vùng trim."
	for _, tc := range cases {
		cfg := cfgOf(t, tc.spec)
		layout, err := Plan(cfg, tc.items)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		file.Cases = append(file.Cases, snapshot(tc.name, layout))
	}
	got, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "album-layout-golden.json")
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("đọc golden: %v (chạy lại với -update)", err)
	}
	if string(got) != string(want) {
		t.Errorf("bố cục lệch golden — nếu thay đổi là có chủ ý, chạy lại với -update\n%s", got)
	}
}
