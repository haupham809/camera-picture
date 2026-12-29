// Package albumlayout dàn trang album in từ ảnh của một buổi chụp và xuất PDF sẵn sàng in.
//
// Phần thuần (spec.go, layout.go, pdf.go) không biết gì về DB, storage hay HTTP:
// cùng một danh sách ảnh và tham số luôn cho ra đúng một bố cục và đúng từng byte
// PDF. Phần job/worker/HTTP dùng lại hàng đợi jobs, kho managed và lớp authz studio
// của export — xem docs/album-layout.md.
package albumlayout

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Khổ trang tính bằng milimét, theo chiều rộng × chiều cao của MỘT trang vật lý.
type Size struct {
	Key      string
	WidthMm  float64
	HeightMm float64
}

// Sizes là các khổ đã chốt. Khổ lạ bị từ chối thay vì đoán.
var Sizes = []Size{
	{Key: "20x20", WidthMm: 200, HeightMm: 200},
	{Key: "30x30", WidthMm: 300, HeightMm: 300},
	{Key: "30x20", WidthMm: 300, HeightMm: 200},
	{Key: "20x30", WidthMm: 200, HeightMm: 300},
}

// Giới hạn và mặc định. Mọi con số ở đây nằm trong docs/album-layout.md.
const (
	DefaultSize       = "20x20"
	DefaultMarginMm   = 8.0
	DefaultBleedMm    = 3.0
	DefaultGutterMm   = 4.0
	DefaultDPI        = 300
	DefaultOrder      = "capture"
	MinMarginMm       = 0.0
	MaxMarginMm       = 40.0
	MinBleedMm        = 0.0
	MaxBleedMm        = 10.0
	MinGutterMm       = 0.0
	MaxGutterMm       = 30.0
	MinDPI            = 100
	MaxDPI            = 600
	MinPerPage        = 0 // 0 = tự động
	MaxPerPage        = 4
	MaxBlankPages     = 20
	MaxImages         = 150
	MaxPages          = 200
	CropWarnPercent   = 30
	JPEGQuality       = 92
	DefaultPhotoRatio = 3.0 / 2.0
	minContentMm      = 20.0
)

// Spec là thân request của API dàn trang (các trường bỏ trống lấy mặc định).
type Spec struct {
	Size         string   `json:"size,omitempty"`
	Spread       bool     `json:"spread,omitempty"`
	PerPage      int      `json:"perPage,omitempty"`
	Cover        bool     `json:"cover,omitempty"`
	CoverImageID string   `json:"coverImageId,omitempty"`
	MarginMm     *float64 `json:"marginMm,omitempty"`
	BleedMm      *float64 `json:"bleedMm,omitempty"`
	GutterMm     *float64 `json:"gutterMm,omitempty"`
	Order        string   `json:"order,omitempty"`
	BlankPages   int      `json:"blankPages,omitempty"`
	MinRating    int      `json:"minRating,omitempty"`
	FlaggedOnly  bool     `json:"flaggedOnly,omitempty"`
	ImageIDs     []string `json:"imageIds,omitempty"`
	DPI          int      `json:"dpi,omitempty"`
}

// Config là tham số dàn trang đã kiểm và chuẩn hoá, chụp vào payload của việc.
type Config struct {
	Size         string  `json:"size"`
	WidthMm      float64 `json:"widthMm"`
	HeightMm     float64 `json:"heightMm"`
	Spread       bool    `json:"spread"`
	PerPage      int     `json:"perPage"`
	Cover        bool    `json:"cover"`
	CoverImageID string  `json:"coverImageId,omitempty"`
	MarginMm     float64 `json:"marginMm"`
	BleedMm      float64 `json:"bleedMm"`
	GutterMm     float64 `json:"gutterMm"`
	Order        string  `json:"order"`
	BlankPages   int     `json:"blankPages"`
	DPI          int     `json:"dpi"`
}

// Normalize kiểm tham số và trả cấu hình cụ thể. Lỗi trả về đã là câu cho người dùng.
func Normalize(s Spec) (Config, error) {
	key := strings.ToLower(strings.TrimSpace(s.Size))
	if key == "" {
		key = DefaultSize
	}
	var size Size
	found := false
	for _, sz := range Sizes {
		if sz.Key == key {
			size, found = sz, true
			break
		}
	}
	if !found {
		keys := make([]string, len(Sizes))
		for i, sz := range Sizes {
			keys[i] = sz.Key
		}
		return Config{}, fmt.Errorf("size phải là một trong %s", strings.Join(keys, ", "))
	}
	if s.PerPage < MinPerPage || s.PerPage > MaxPerPage {
		return Config{}, fmt.Errorf("perPage phải từ %d (tự động) tới %d", MinPerPage, MaxPerPage)
	}
	margin := DefaultMarginMm
	if s.MarginMm != nil {
		if math.IsNaN(*s.MarginMm) || math.IsInf(*s.MarginMm, 0) {
			return Config{}, fmt.Errorf("marginMm không hợp lệ")
		}
		margin = *s.MarginMm
	}
	if margin < MinMarginMm || margin > MaxMarginMm {
		return Config{}, fmt.Errorf("marginMm phải từ %.0f tới %.0f", MinMarginMm, MaxMarginMm)
	}
	bleed := DefaultBleedMm
	if s.BleedMm != nil {
		if math.IsNaN(*s.BleedMm) || math.IsInf(*s.BleedMm, 0) {
			return Config{}, fmt.Errorf("bleedMm không hợp lệ")
		}
		bleed = *s.BleedMm
	}
	if bleed < MinBleedMm || bleed > MaxBleedMm {
		return Config{}, fmt.Errorf("bleedMm phải từ %.0f tới %.0f", MinBleedMm, MaxBleedMm)
	}
	gutter := DefaultGutterMm
	if s.GutterMm != nil {
		if math.IsNaN(*s.GutterMm) || math.IsInf(*s.GutterMm, 0) {
			return Config{}, fmt.Errorf("gutterMm không hợp lệ")
		}
		gutter = *s.GutterMm
	}
	if gutter < MinGutterMm || gutter > MaxGutterMm {
		return Config{}, fmt.Errorf("gutterMm phải từ %.0f tới %.0f", MinGutterMm, MaxGutterMm)
	}
	order := strings.ToLower(strings.TrimSpace(s.Order))
	if order == "" {
		order = DefaultOrder
	}
	switch order {
	case "capture", "filename", "rating":
	default:
		return Config{}, fmt.Errorf("order phải là capture, filename hoặc rating")
	}
	if s.BlankPages < 0 || s.BlankPages > MaxBlankPages {
		return Config{}, fmt.Errorf("blankPages phải từ 0 tới %d", MaxBlankPages)
	}
	if s.MinRating < 0 || s.MinRating > 5 {
		return Config{}, fmt.Errorf("minRating phải từ 0 tới 5")
	}
	dpi := s.DPI
	if dpi == 0 {
		dpi = DefaultDPI
	}
	if dpi < MinDPI || dpi > MaxDPI {
		return Config{}, fmt.Errorf("dpi phải từ %d tới %d", MinDPI, MaxDPI)
	}
	if strings.Contains(s.CoverImageID, "\x00") {
		return Config{}, fmt.Errorf("coverImageId không hợp lệ")
	}
	for _, id := range s.ImageIDs {
		if strings.TrimSpace(id) == "" || strings.Contains(id, "\x00") {
			return Config{}, fmt.Errorf("imageIds chứa id rỗng")
		}
	}
	// Vùng an toàn mỗi trang (trừ thêm nửa gutter phía gáy khi in trải) phải đủ chỗ
	// cho khung nhỏ nhất và khe giữa các khung.
	inner := 0.0
	if s.Spread {
		inner = gutter / 2
	}
	safeW := size.WidthMm - 2*margin - inner
	safeH := size.HeightMm - 2*margin
	if safeW < minContentMm || safeH < minContentMm {
		return Config{}, fmt.Errorf("lề an toàn (%.0fmm) quá lớn so với khổ %s", margin, size.Key)
	}
	if gutter >= math.Min(safeW, safeH)/2 {
		return Config{}, fmt.Errorf("gutter (%.0fmm) quá lớn so với vùng nội dung", gutter)
	}
	return Config{
		Size: size.Key, WidthMm: size.WidthMm, HeightMm: size.HeightMm,
		Spread: s.Spread, PerPage: s.PerPage, Cover: s.Cover, CoverImageID: s.CoverImageID,
		MarginMm: margin, BleedMm: bleed, GutterMm: gutter,
		Order: order, BlankPages: s.BlankPages, DPI: dpi,
	}, nil
}

// SizeKeys trả danh sách khổ cho thông báo lỗi/doc.
func SizeKeys() []string {
	out := make([]string, len(Sizes))
	for i, s := range Sizes {
		out[i] = s.Key
	}
	sort.Strings(out)
	return out
}
