package albumlayout

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// Item là ảnh chụp lại trạng thái một ảnh lúc bấm dàn trang: tham số màu và tỉ lệ
// ảnh đã tính cả crop sẵn có. Worker đọc lại file nguồn theo ImageID nhưng dùng
// màu trong snapshot này, giống cách công thức xuất chụp tham số lúc bấm.
type Item struct {
	ImageID       string         `json:"imageId"`
	Filename      string         `json:"filename"`
	CapturedAt    time.Time      `json:"capturedAt"`
	Rating        int            `json:"rating,omitempty"`
	Flagged       bool           `json:"flagged,omitempty"`
	Rejected      bool           `json:"rejected,omitempty"`
	Aspect        float64        `json:"aspect"`
	Missing       bool           `json:"missing,omitempty"`
	MissingCode   string         `json:"missingCode,omitempty"`
	MissingReason string         `json:"missingReason,omitempty"`
	PresetID      string         `json:"presetId,omitempty"`
	Overrides     map[string]any `json:"overrides,omitempty"`
}

// Mã lý do thiếu ảnh ổn định để client dịch được (reason chỉ để đọc).
const (
	MissingNoSource     = "no_source"
	MissingNoDimensions = "no_dimensions"
	MissingNotFound     = "not_found"
	MissingRender       = "render"
)

// ErrNoPhotos: bộ lọc không còn ảnh nào để dàn trang.
var ErrNoPhotos = errors.New("không có ảnh nào khớp bộ lọc để dàn trang")

// Rect trong hệ toạ độ trim của trang, đơn vị mm, gốc trên-trái, y hướng xuống.
type Rect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

// Slot là một khung ảnh trên trang.
type Slot struct {
	PhotoID       string  `json:"photoId,omitempty"`
	Filename      string  `json:"filename,omitempty"`
	Frame         Rect    `json:"frame"`
	Crop          float64 `json:"crop"`
	Missing       bool    `json:"missing,omitempty"`
	MissingCode   string  `json:"missingCode,omitempty"`
	MissingReason string  `json:"missingReason,omitempty"`
	// Side: 0 = trang trái (hoặc trang đơn), 1 = trang phải của spread.
	Side int `json:"side"`
}

// Page là một trang PDF. Kind: cover, content hoặc blank.
type Page struct {
	Index    int     `json:"index"`
	Kind     string  `json:"kind"`
	WidthMm  float64 `json:"widthMm"`
	HeightMm float64 `json:"heightMm"`
	Spread   bool    `json:"spread,omitempty"`
	Slots    []Slot  `json:"slots"`
}

// Missing mô tả một ảnh được chọn nhưng không có bản kết xuất được. Ảnh vẫn giữ
// khung giữ chỗ trong PDF để không ai nhận thiếu mà không biết.
type Missing struct {
	ImageID  string `json:"imageId"`
	Filename string `json:"filename"`
	Code     string `json:"code"`
	Reason   string `json:"reason"`
}

// Warning cảnh báo một ảnh bị cắt nhiều diện tích khi vào khung.
type Warning struct {
	ImageID     string  `json:"imageId"`
	Filename    string  `json:"filename"`
	Page        int     `json:"page"`
	CropPercent int     `json:"cropPercent"`
	Crop        float64 `json:"crop"`
}

// Layout là kết quả dàn trang tất định.
type Layout struct {
	Config        Config    `json:"config"`
	PerPage       int       `json:"perPage"`
	Pages         []Page    `json:"pages"`
	PhysicalPages int       `json:"physicalPages"`
	Missing       []Missing `json:"missing"`
	Warnings      []Warning `json:"warnings"`
}

// Select lọc ảnh của buổi chụp theo bộ lọc chọn ảnh sẵn có: luôn bỏ ảnh đã loại,
// rồi tới minRating, flaggedOnly và danh sách imageIds (nếu có). Trả về số ảnh bị
// loại để phản hồi nói rõ đã bỏ bao nhiêu.
func Select(items []Item, spec Spec) ([]Item, int, error) {
	if spec.MinRating < 0 || spec.MinRating > 5 {
		return nil, 0, fmt.Errorf("minRating phải từ 0 tới 5")
	}
	var wanted map[string]bool
	if len(spec.ImageIDs) > 0 {
		present := make(map[string]bool, len(items))
		for _, it := range items {
			present[it.ImageID] = true
		}
		wanted = make(map[string]bool, len(spec.ImageIDs))
		for _, id := range spec.ImageIDs {
			if id == "" {
				return nil, 0, fmt.Errorf("imageIds chứa id rỗng")
			}
			if !present[id] {
				return nil, 0, fmt.Errorf("imageIds có ảnh không thuộc buổi chụp: %s", id)
			}
			wanted[id] = true
		}
	}
	selected := make([]Item, 0, len(items))
	excluded := 0
	for _, it := range items {
		if wanted != nil && !wanted[it.ImageID] {
			excluded++
			continue
		}
		if it.Rejected || it.Rating < spec.MinRating || (spec.FlaggedOnly && !it.Flagged) {
			excluded++
			continue
		}
		selected = append(selected, it)
	}
	return selected, excluded, nil
}

// OrderItems sắp thứ tự xác định; thứ tự tới từ store không quan trọng.
func OrderItems(items []Item, order string) []Item {
	out := append([]Item(nil), items...)
	less := func(a, b Item) bool {
		switch order {
		case "filename":
			if a.Filename != b.Filename {
				return a.Filename < b.Filename
			}
			if !a.CapturedAt.Equal(b.CapturedAt) {
				return a.CapturedAt.Before(b.CapturedAt)
			}
			return a.ImageID < b.ImageID
		case "rating":
			if a.Rating != b.Rating {
				return a.Rating > b.Rating
			}
			if !a.CapturedAt.Equal(b.CapturedAt) {
				return a.CapturedAt.Before(b.CapturedAt)
			}
			if a.Filename != b.Filename {
				return a.Filename < b.Filename
			}
			return a.ImageID < b.ImageID
		default: // capture
			if !a.CapturedAt.Equal(b.CapturedAt) {
				return a.CapturedAt.Before(b.CapturedAt)
			}
			if a.Filename != b.Filename {
				return a.Filename < b.Filename
			}
			return a.ImageID < b.ImageID
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return less(out[i], out[j]) })
	return out
}

type templateSlot struct {
	x, y, w, h float64
}

// Mẫu khung cho 1..4 ảnh trên một trang. Mỗi mẫu là các ô trong vùng an toàn,
// toạ độ chuẩn hoá; khe gutter được trừ quanh mọi cạnh tiếp giáp ô khác.
var templates = map[int][][]templateSlot{
	1: {
		{{0, 0, 1, 1}},
	},
	2: {
		{{0, 0, 0.5, 1}, {0.5, 0, 0.5, 1}}, // hai cột
		{{0, 0, 1, 0.5}, {0, 0.5, 1, 0.5}}, // hai hàng
	},
	3: {
		{{0, 0, 0.6, 1}, {0.6, 0, 0.4, 0.5}, {0.6, 0.5, 0.4, 0.5}}, // lớn bên trái
		{{0.4, 0, 0.6, 1}, {0, 0, 0.4, 0.5}, {0, 0.5, 0.4, 0.5}},   // lớn bên phải
		{{0, 0, 1, 0.6}, {0, 0.6, 0.5, 0.4}, {0.5, 0.6, 0.5, 0.4}}, // lớn trên
		{{0, 0, 0.5, 0.4}, {0.5, 0, 0.5, 0.4}, {0, 0.4, 1, 0.6}},   // lớn dưới
	},
	4: {
		{{0, 0, 0.5, 0.5}, {0.5, 0, 0.5, 0.5}, {0, 0.5, 0.5, 0.5}, {0.5, 0.5, 0.5, 0.5}},
	},
}

func aspectOf(it Item) float64 {
	if it.Aspect > 0 && !math.IsNaN(it.Aspect) && !math.IsInf(it.Aspect, 0) {
		return it.Aspect
	}
	return DefaultPhotoRatio
}

// CropFraction là phần diện tích ảnh bị cắt đi để lấp đầy khung (0..1).
func CropFraction(imgAspect, frameAspect float64) float64 {
	if imgAspect <= 0 || frameAspect <= 0 || math.IsNaN(imgAspect) || math.IsNaN(frameAspect) {
		return 0
	}
	r := imgAspect / frameAspect
	if r < 1 {
		r = 1 / r
	}
	c := 1 - 1/r
	if c < 0 {
		return 0
	}
	if c > 1 {
		return 1
	}
	return c
}

func sideSafeRect(cfg Config, side int) Rect {
	x := 0.0
	if cfg.Spread && side == 1 {
		x = cfg.WidthMm
	}
	r := Rect{
		X: x + cfg.MarginMm,
		Y: cfg.MarginMm,
		W: cfg.WidthMm - 2*cfg.MarginMm,
		H: cfg.HeightMm - 2*cfg.MarginMm,
	}
	if cfg.Spread {
		if side == 0 {
			r.W -= cfg.GutterMm / 2
		} else {
			r.X += cfg.GutterMm / 2
			r.W -= cfg.GutterMm / 2
		}
	}
	return r
}

func templateFrame(safe Rect, t templateSlot, gutter float64) Rect {
	const eps = 1e-9
	x0 := safe.X + t.x*safe.W
	x1 := safe.X + (t.x+t.w)*safe.W
	y0 := safe.Y + t.y*safe.H
	y1 := safe.Y + (t.y+t.h)*safe.H
	if t.x > eps {
		x0 += gutter / 2
	}
	if t.x+t.w < 1-eps {
		x1 -= gutter / 2
	}
	if t.y > eps {
		y0 += gutter / 2
	}
	if t.y+t.h < 1-eps {
		y1 -= gutter / 2
	}
	return Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// bestPageLayout chọn mẫu khung và cách gán ảnh vào khung ít cắt nhất cho một
// trang. Thứ tự duyệt cố định nên hoà điểm luôn rơi vào cùng một mẫu/cách gán.
func bestPageLayout(group []Item, safe Rect, gutter float64, side int) ([]Slot, float64) {
	n := len(group)
	bestCost := math.Inf(1)
	var bestSlots []Slot
	for _, tpl := range templates[n] {
		frames := make([]Rect, n)
		for i, t := range tpl {
			frames[i] = templateFrame(safe, t, gutter)
		}
		aspects := make([]float64, n)
		for i, r := range frames {
			if r.W <= 0 || r.H <= 0 {
				aspects[i] = 1
			} else {
				aspects[i] = r.W / r.H
			}
		}
		perm := make([]int, n)
		for i := range perm {
			perm[i] = i
		}
		var walk func(k int)
		walk = func(k int) {
			if k == n {
				cost := 0.0
				for j := 0; j < n; j++ {
					cost += CropFraction(aspectOf(group[perm[j]]), aspects[j])
				}
				if cost < bestCost-1e-12 {
					bestCost = cost
					bestSlots = make([]Slot, n)
					for j := 0; j < n; j++ {
						it := group[perm[j]]
						bestSlots[j] = Slot{
							PhotoID: it.ImageID, Filename: it.Filename,
							Frame: frames[j], Crop: CropFraction(aspectOf(it), aspects[j]),
							Missing: it.Missing, MissingCode: it.MissingCode,
							MissingReason: it.MissingReason, Side: side,
						}
					}
				}
				return
			}
			for i := k; i < n; i++ {
				perm[k], perm[i] = perm[i], perm[k]
				walk(k + 1)
				perm[k], perm[i] = perm[i], perm[k]
			}
		}
		walk(0)
	}
	return bestSlots, bestCost
}

func balancedGroups(n, perPage int) []int {
	if n <= 0 {
		return nil
	}
	if perPage < 1 {
		perPage = 1
	}
	pages := (n + perPage - 1) / perPage
	base, rem := n/pages, n%pages
	out := make([]int, pages)
	for i := range out {
		out[i] = base
		if i < rem {
			out[i]++
		}
	}
	return out
}

func interiorPhysical(items []Item, k int, cfg Config) ([]Page, float64) {
	counts := balancedGroups(len(items), k)
	pages := make([]Page, 0, len(counts))
	cropSum := 0.0
	at := 0
	for i, cnt := range counts {
		side := 0
		if cfg.Spread && i%2 == 1 {
			side = 1
		}
		group := items[at : at+cnt]
		at += cnt
		width := cfg.WidthMm
		if cfg.Spread {
			width = 2 * cfg.WidthMm
		}
		slots, cost := bestPageLayout(group, sideSafeRect(cfg, side), cfg.GutterMm, side)
		cropSum += cost
		if slots == nil {
			slots = []Slot{}
		}
		pages = append(pages, Page{
			Kind: "content", WidthMm: width, HeightMm: cfg.HeightMm,
			Spread: cfg.Spread, Slots: slots,
		})
	}
	return pages, cropSum
}

// Plan dàn trang tất định từ danh sách ảnh đã lọc. Không sửa items đầu vào.
func Plan(cfg Config, items []Item) (Layout, error) {
	if len(items) == 0 {
		return Layout{}, ErrNoPhotos
	}
	ordered := OrderItems(items, cfg.Order)
	layout := Layout{
		Config: cfg, Pages: []Page{}, Missing: []Missing{}, Warnings: []Warning{},
	}
	for _, it := range ordered {
		if it.Missing {
			layout.Missing = append(layout.Missing, Missing{
				ImageID: it.ImageID, Filename: it.Filename,
				Code: it.MissingCode, Reason: it.MissingReason,
			})
		}
	}

	remaining := ordered
	if cfg.Cover {
		idx := 0
		if cfg.CoverImageID != "" {
			idx = -1
			for i := range ordered {
				if ordered[i].ImageID == cfg.CoverImageID {
					idx = i
					break
				}
			}
			if idx < 0 {
				return Layout{}, fmt.Errorf("coverImageId không nằm trong danh sách ảnh được chọn")
			}
		}
		chosen := ordered[idx]
		remaining = make([]Item, 0, len(ordered)-1)
		remaining = append(remaining, ordered[:idx]...)
		remaining = append(remaining, ordered[idx+1:]...)

		// Bìa luôn là một trang đơn, kể cả khi nội dung in trải.
		safe := sideSafeRect(Config{
			WidthMm: cfg.WidthMm, HeightMm: cfg.HeightMm, MarginMm: cfg.MarginMm,
		}, 0)
		aspect := aspectOf(chosen)
		crop := CropFraction(aspect, safe.W/safe.H)
		slots := []Slot{{
			PhotoID: chosen.ImageID, Filename: chosen.Filename, Frame: safe,
			Crop: crop, Missing: chosen.Missing, MissingCode: chosen.MissingCode,
			MissingReason: chosen.MissingReason, Side: 0,
		}}
		layout.Pages = append(layout.Pages, Page{
			Kind: "cover", WidthMm: cfg.WidthMm, HeightMm: cfg.HeightMm, Slots: slots,
		})
	}

	k := cfg.PerPage
	var physical []Page
	if len(remaining) > 0 {
		if k == 0 {
			bestK, bestMean, bestPages := 0, math.Inf(1), 0
			for candidate := 1; candidate <= MaxPerPage; candidate++ {
				pages, cropSum := interiorPhysical(remaining, candidate, cfg)
				mean := cropSum / float64(len(remaining))
				// Ít cắt nhất; hoà thì ít trang nhất (album gọn); vẫn hoà thì số ảnh
				// mỗi trang nhỏ hơn (cùng bố cục thì đừng nhận con số cao hơn).
				better := mean < bestMean-1e-9
				if math.Abs(mean-bestMean) <= 1e-9 {
					better = len(pages) < bestPages || (len(pages) == bestPages && candidate < bestK)
				}
				if better {
					bestK, bestMean, bestPages = candidate, mean, len(pages)
				}
			}
			k = bestK
		}
		physical, _ = interiorPhysical(remaining, k, cfg)
	}
	layout.PerPage = k

	for i := 0; i < cfg.BlankPages; i++ {
		width := cfg.WidthMm
		if cfg.Spread {
			width = 2 * cfg.WidthMm
		}
		physical = append(physical, Page{
			Kind: "blank", WidthMm: width, HeightMm: cfg.HeightMm,
			Spread: cfg.Spread, Slots: []Slot{},
		})
	}

	if cfg.Spread {
		for i := 0; i < len(physical); i += 2 {
			left := physical[i]
			page := Page{
				Kind: left.Kind, WidthMm: 2 * cfg.WidthMm, HeightMm: cfg.HeightMm,
				Spread: true, Slots: append([]Slot{}, left.Slots...),
			}
			if i+1 < len(physical) {
				page.Slots = append(page.Slots, physical[i+1].Slots...)
				if len(physical[i+1].Slots) > 0 {
					page.Kind = "content"
				}
			}
			layout.Pages = append(layout.Pages, page)
		}
	} else {
		for _, p := range physical {
			p.Spread = false
			layout.Pages = append(layout.Pages, p)
		}
	}

	for i := range layout.Pages {
		layout.Pages[i].Index = i + 1
		for _, s := range layout.Pages[i].Slots {
			if !s.Missing && s.Crop >= float64(CropWarnPercent)/100 {
				layout.Warnings = append(layout.Warnings, Warning{
					ImageID: s.PhotoID, Filename: s.Filename, Page: layout.Pages[i].Index,
					CropPercent: int(math.Round(s.Crop * 100)), Crop: math.Round(s.Crop*10000) / 10000,
				})
			}
		}
	}

	physicalCount := len(physical)
	if cfg.Spread && physicalCount%2 == 1 {
		physicalCount++
	}
	if cfg.Cover {
		physicalCount++
	}
	layout.PhysicalPages = physicalCount
	if len(layout.Pages) > MaxPages {
		return Layout{}, fmt.Errorf("album quá %d trang — hãy tăng số ảnh mỗi trang", MaxPages)
	}
	return layout, nil
}
