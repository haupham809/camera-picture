// Package contactsheet dựng bảng ghép ảnh (proof sheet) của một buổi chụp thành
// một ảnh JPEG: các ô ảnh thu nhỏ đều nhau, tên file, dấu chấm sao/cờ/loại, đầu
// trang tên buổi chụp — khách và chân trang số trang.
//
// Gói này THUẦN: không đọc cơ sở dữ liệu, không chạm nơi lưu trữ. Người gọi truyền
// danh sách ảnh và một hàm nạp JPEG cho từng mục; mục nào không có ảnh đọc được sẽ
// thành ô giữ chỗ thay vì làm hỏng cả trang — phần lớn ảnh vẫn nằm trên thẻ nhớ
// (ADR 0001), lại có thể nằm trên iCloud mà server không đọc được.
package contactsheet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/jpeg"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/norm"

	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

const (
	DefaultCols = 4
	MinCols     = 1
	MaxCols     = 8

	DefaultCell = 320
	MinCell     = 96
	MaxCell     = 640

	// RowsPerPage cố định 4 hàng, nên mỗi trang có cols*4 ô (4..32). Cố định số hàng
	// để mọi trang cùng bộ tham số có kích thước giống hệt nhau, và để một buổi chụp
	// 2000 ảnh không bị ghép thành một ảnh khổng lồ.
	RowsPerPage = 4

	DefaultQuality = 85

	// MaxSourceBytes và MaxSourcePixels chặn "bom giải nén" từ file kẻ xấu tải lên.
	// Ảnh gốc JPEG không phải nguồn của bảng ghép khi buổi chụp còn RAW; nguồn thật
	// là thumb/preview vài trăm KB tới vài MB.
	MaxSourceBytes  = 20 << 20
	MaxSourcePixels = 16_000_000
)

// ErrEmpty trả khi buổi chụp không còn ảnh nào để ghép. Tầng HTTP đổi thành 409.
var ErrEmpty = errors.New("buổi chụp chưa có ảnh nào để ghép")

// Params là tham số của một trang bảng ghép.
type Params struct {
	Cols int // số cột, 1..8
	Cell int // cạnh ô ảnh vuông, pixel, 96..640
	Page int // trang, đánh số từ 1
}

// DefaultParams là cấu hình mặc định: 4 cột, ô 320 px, trang 1 (tối đa 16 ảnh/trang).
func DefaultParams() Params {
	return Params{Cols: DefaultCols, Cell: DefaultCell, Page: 1}
}

// Normalize kẹp tham số vào khoảng hợp lệ. Số 0 là "chưa đặt" nên lấy mặc định;
// số âm hoặc quá lớn thì kẹp về biên gần nhất. Tầng HTTP vẫn từ chối tham số ngoài
// khoảng bằng 400; hàm này chỉ để gói dựng ảnh không bao giờ nhận giá trị vô lý.
func (p Params) Normalize() Params {
	switch {
	case p.Cols == 0:
		p.Cols = DefaultCols
	case p.Cols < MinCols:
		p.Cols = MinCols
	case p.Cols > MaxCols:
		p.Cols = MaxCols
	}
	switch {
	case p.Cell == 0:
		p.Cell = DefaultCell
	case p.Cell < MinCell:
		p.Cell = MinCell
	case p.Cell > MaxCell:
		p.Cell = MaxCell
	}
	if p.Page < 1 {
		p.Page = 1
	}
	return p
}

// PageSize là số ô trên một trang với số cột cho trước.
func PageSize(cols int) int {
	return (Params{Cols: cols}).Normalize().Cols * RowsPerPage
}

// PageCount là số trang của total ảnh với số cột cho trước; 0 khi không có ảnh.
func PageCount(total, cols int) int {
	if total <= 0 {
		return 0
	}
	size := PageSize(cols)
	return (total + size - 1) / size
}

// Item là một ảnh trong bảng ghép. Không chứa pixel: ảnh được nạp qua Sheet.Load
// khi thật sự vẽ tới ô đó.
type Item struct {
	ID         string
	Filename   string
	CapturedAt time.Time
	Rating     int
	Flagged    bool
	Rejected   bool
}

// LoadFunc trả ảnh nguồn dạng JPEG cho một mục. Nil, lỗi hoặc dữ liệu không giải
// mã được đều thành ô giữ chỗ; chỉ việc huỷ context mới làm dừng cả trang.
type LoadFunc func(ctx context.Context, it Item) ([]byte, error)

// Sheet là nội dung cần dựng.
type Sheet struct {
	Name       string
	ClientName string
	Items      []Item
	Load       LoadFunc
}

// Result là ảnh JPEG đã mã hoá kèm thông tin trang.
type Result struct {
	Data          []byte
	Width, Height int
	Page, Pages   int
	Cols, Cell    int
	Total         int
}

// Sorted trả bản sao danh sách đã sắp xếp: theo CapturedAt tăng dần, hoà thì ID
// tăng dần. Thứ tự tất định để hai lần dựng cùng dữ liệu ra cùng một trang.
func Sorted(items []Item) []Item {
	out := append([]Item(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CapturedAt.Equal(out[j].CapturedAt) {
			return out[i].CapturedAt.Before(out[j].CapturedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Layout là kích thước và khoảng cách của một trang.
type Layout struct {
	Width, Height            int
	Cols, Cell               int
	Margin, Gap              int
	LabelH, HeaderH, FooterH int
}

// ComputeLayout tính kích thước trang từ tham số (đã chuẩn hoá). Mọi trang cùng
// tham số có cùng kích thước, kể cả trang cuối chỉ có một ảnh.
func ComputeLayout(p Params) Layout {
	p = p.Normalize()
	margin := max(8, p.Cell/16)
	gap := max(4, p.Cell/40)
	labelH := max(38, p.Cell*15/100)
	headerH := max(24, p.Cell/10)
	footerH := max(18, p.Cell/14)
	width := 2*margin + p.Cols*p.Cell + (p.Cols-1)*gap
	height := 2*margin + headerH + gap +
		RowsPerPage*(p.Cell+labelH) + (RowsPerPage-1)*gap +
		gap + footerH
	return Layout{
		Width: width, Height: height, Cols: p.Cols, Cell: p.Cell,
		Margin: margin, Gap: gap, LabelH: labelH, HeaderH: headerH, FooterH: footerH,
	}
}

var (
	colBackground  = color.RGBA{255, 255, 255, 255}
	colPlaceholder = color.RGBA{238, 238, 238, 255}
	colBorder      = color.RGBA{205, 205, 205, 255}
	colText        = color.RGBA{24, 24, 24, 255}
	colMuted       = color.RGBA{100, 100, 100, 255}
	colStar        = color.RGBA{208, 144, 8, 255}
	colFlag        = color.RGBA{24, 122, 66, 255}
	colReject      = color.RGBA{190, 52, 40, 255}
)

type faces struct {
	header, label, marker, footer font.Face
}

func newFaces(l Layout) (faces, error) {
	sizes := [4]float64{
		math.Max(14, float64(l.HeaderH)*0.58),
		clampFloat(float64(l.LabelH)*0.38, 10, 18),
		clampFloat(float64(l.LabelH)*0.28, 9, 13),
		clampFloat(float64(l.FooterH)*0.55, 9, 13),
	}
	var out [4]font.Face
	for i, size := range sizes {
		f, err := watermark.NewFace(size)
		if err != nil {
			for _, g := range out {
				if g != nil {
					g.Close()
				}
			}
			return faces{}, err
		}
		out[i] = f
	}
	return faces{header: out[0], label: out[1], marker: out[2], footer: out[3]}, nil
}

func (f faces) close() {
	for _, g := range []font.Face{f.header, f.label, f.marker, f.footer} {
		if g != nil {
			g.Close()
		}
	}
}

// Render dựng một trang bảng ghép và trả JPEG.
//
// Thứ tự ảnh luôn được sắp lại theo CapturedAt rồi ID. Trang ngoài khoảng bị kẹp
// vào trang cuối (tầng HTTP kiểm và trả 400 trước khi gọi). Chỉ những ảnh thuộc
// trang này mới được nạp nguồn.
func Render(ctx context.Context, sheet Sheet, p Params, quality int) (Result, error) {
	p = p.Normalize()
	if quality < 1 || quality > 100 {
		quality = DefaultQuality
	}
	items := Sorted(sheet.Items)
	total := len(items)
	if total == 0 {
		return Result{}, ErrEmpty
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	pages := PageCount(total, p.Cols)
	page := min(max(p.Page, 1), pages)
	size := PageSize(p.Cols)
	start := (page - 1) * size
	pageItems := items[start:min(start+size, total)]

	lay := ComputeLayout(p)
	dst := image.NewRGBA(image.Rect(0, 0, lay.Width, lay.Height))
	stddraw.Draw(dst, dst.Rect, image.NewUniform(colBackground), image.Point{}, stddraw.Src)

	fc, err := newFaces(lay)
	if err != nil {
		return Result{}, fmt.Errorf("dựng phông bảng ghép: %w", err)
	}
	defer fc.close()

	drawHeader(dst, lay, fc.header, sheet.Name, sheet.ClientName)
	drawFooter(dst, lay, fc.footer, page, pages)

	for i, it := range pageItems {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		var src image.Image
		if sheet.Load != nil {
			data, loadErr := sheet.Load(ctx, it)
			if err := ctx.Err(); err != nil {
				return Result{}, err
			}
			if loadErr == nil {
				src = decodeJPEG(data)
			}
		}
		col, row := i%p.Cols, i/p.Cols
		x := lay.Margin + col*(lay.Cell+lay.Gap)
		y := lay.Margin + lay.HeaderH + lay.Gap + row*(lay.Cell+lay.LabelH+lay.Gap)
		drawCell(dst, lay, fc, x, y, it, src)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: quality}); err != nil {
		return Result{}, fmt.Errorf("mã hoá JPEG: %w", err)
	}
	return Result{
		Data: buf.Bytes(), Width: lay.Width, Height: lay.Height,
		Page: page, Pages: pages, Cols: p.Cols, Cell: p.Cell, Total: total,
	}, nil
}

// decodeJPEG trả ảnh đã giải mã, hoặc nil nếu dữ liệu không phải JPEG đọc được.
// Không trả lỗi: ảnh hỏng chỉ làm ô đó thành ô giữ chỗ.
func decodeJPEG(data []byte) image.Image {
	if len(data) < 3 || len(data) > MaxSourceBytes ||
		data[0] != 0xff || data[1] != 0xd8 || data[2] != 0xff {
		return nil
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxSourcePixels {
		return nil
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return img
}

func drawHeader(dst *image.RGBA, l Layout, f font.Face, name, client string) {
	title := sanitize(name, 120)
	if title == "" {
		title = "Buổi chụp"
	}
	if c := sanitize(client, 120); c != "" {
		title += " — " + c
	}
	m := f.Metrics()
	base := l.Margin + (l.HeaderH-m.Height.Ceil())/2 + m.Ascent.Ceil()
	if base < l.Margin+m.Ascent.Ceil() {
		base = l.Margin + m.Ascent.Ceil()
	}
	drawText(dst, f, title, l.Margin, base, l.Width-2*l.Margin, colText)
}

func drawFooter(dst *image.RGBA, l Layout, f font.Face, page, pages int) {
	top := l.Height - l.Margin - l.FooterH
	m := f.Metrics()
	base := top + (l.FooterH-m.Height.Ceil())/2 + m.Ascent.Ceil()
	if base < top+m.Ascent.Ceil() {
		base = top + m.Ascent.Ceil()
	}
	drawText(dst, f, "Bảng ghép ảnh", l.Margin, base, l.Width/2-l.Margin, colMuted)
	label := fmt.Sprintf("Trang %d/%d", page, pages)
	w := font.MeasureString(f, label).Ceil()
	x := max(l.Width-l.Margin-w, l.Width/2)
	drawText(dst, f, label, x, base, l.Width-l.Margin-x, colText)
}

func drawCell(dst *image.RGBA, l Layout, fc faces, x, y int, it Item, src image.Image) {
	box := image.Rect(x, y, x+l.Cell, y+l.Cell)
	if src == nil {
		stddraw.Draw(dst, box, image.NewUniform(colPlaceholder), image.Point{}, stddraw.Src)
		fillBorder(dst, box, colBorder)
		m := fc.label.Metrics()
		base := y + l.Cell/2 + (m.Ascent.Ceil()-m.Descent.Ceil())/2
		pad := max(4, l.Cell/20)
		drawText(dst, fc.label, "Chưa có bản xem trước", x+pad, base, l.Cell-2*pad, colMuted)
	} else {
		fillBorder(dst, box, colBorder)
		sb := src.Bounds()
		sw, sh := sb.Dx(), sb.Dy()
		if sw > 0 && sh > 0 {
			scale := math.Min(float64(l.Cell)/float64(sw), float64(l.Cell)/float64(sh))
			dw := max(1, int(math.Round(float64(sw)*scale)))
			dh := max(1, int(math.Round(float64(sh)*scale)))
			dx := x + (l.Cell-dw)/2
			dy := y + (l.Cell-dh)/2
			xdraw.CatmullRom.Scale(dst, image.Rect(dx, dy, dx+dw, dy+dh), src, sb, xdraw.Src, nil)
		}
	}

	labelTop := y + l.Cell
	name := sanitize(it.Filename, 160)
	if name == "" {
		name = "(không tên)"
	}
	m := fc.label.Metrics()
	base := labelTop + 2 + m.Ascent.Ceil()
	drawText(dst, fc.label, name, x+2, base, l.Cell-4, colText)
	drawMarkers(dst, l, fc.marker, x, y, it)
}

// drawMarkers vẽ sao chấm, cờ và loại ở dòng thứ hai dưới tên file. Phông nhúng
// không có ★/⚑ nên ngôi sao được vẽ bằng đa giác; chữ dùng tiếng Việt có dấu.
func drawMarkers(dst *image.RGBA, l Layout, f font.Face, x, y int, it Item) {
	rating := min(max(it.Rating, 0), 5)
	if rating == 0 && !it.Flagged && !it.Rejected {
		return
	}
	m := f.Metrics()
	base := y + l.Cell + l.LabelH - 2 - m.Descent.Ceil()
	cursor, limit := x+2, x+l.Cell-2

	separate := func() {
		if cursor > x+2 {
			w := font.MeasureString(f, " · ").Ceil()
			if cursor+w > limit {
				return
			}
			drawText(dst, f, " · ", cursor, base, w, colMuted)
			cursor += w
		}
	}
	write := func(text string, c color.RGBA) {
		w := font.MeasureString(f, text).Ceil()
		if cursor+w > limit {
			return
		}
		drawText(dst, f, text, cursor, base, w, c)
		cursor += w
	}

	if rating > 0 {
		starR := math.Max(3, float64(m.Ascent.Ceil())*0.48)
		starW := int(math.Ceil(starR * 2))
		num := fmt.Sprint(rating)
		numW := font.MeasureString(f, num).Ceil()
		need := starW + 2 + numW
		if cursor > x+2 {
			need += font.MeasureString(f, " · ").Ceil()
		}
		if cursor+need <= limit {
			separate()
			cx := float64(cursor) + math.Ceil(starR)
			cy := float64(base) - float64(m.Ascent.Ceil())*0.42
			drawStar(dst, cx, cy, starR, colStar)
			cursor += starW + 2
			write(num, colStar)
		}
	}
	if it.Flagged {
		separate()
		write("Cờ", colFlag)
	}
	if it.Rejected {
		separate()
		write("Loại", colReject)
	}
}

// sanitize làm sạch chuỗi do người dùng đặt (tên buổi chụp, tên file) trước khi vẽ:
// NFC để chữ có dấu dựng sẵn, bỏ ký tự điều khiển, gộp khoảng trắng, và thay rune
// phông không vẽ được bằng '?' để không ra ô vuông trống.
func sanitize(s string, maxRunes int) string {
	s = norm.NFC.String(s)
	var b strings.Builder
	lastSpace := false
	n := 0
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		if r == 0 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if unicode.IsSpace(r) {
			if lastSpace || b.Len() == 0 {
				continue
			}
			lastSpace = true
			b.WriteByte(' ')
		} else {
			lastSpace = false
			if !watermark.HasGlyph(r) {
				r = '?'
			}
			b.WriteRune(r)
		}
		n++
		if maxRunes > 0 && n >= maxRunes {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func drawText(dst *image.RGBA, f font.Face, text string, x, baseline, maxW int, c color.RGBA) int {
	if maxW <= 0 {
		return 0
	}
	text = fitText(f, text, maxW)
	if text == "" {
		return 0
	}
	d := font.Drawer{Dst: dst, Src: image.NewUniform(c), Face: f, Dot: fixed.P(x, baseline)}
	d.DrawString(text)
	return font.MeasureString(f, text).Ceil()
}

func fitText(f font.Face, s string, maxW int) string {
	if maxW <= 0 || s == "" {
		return ""
	}
	if font.MeasureString(f, s).Ceil() <= maxW {
		return s
	}
	rs := []rune(s)
	for len(rs) > 0 {
		rs = rs[:len(rs)-1]
		cand := strings.TrimRight(string(rs), " ") + "…"
		if font.MeasureString(f, cand).Ceil() <= maxW {
			return cand
		}
	}
	return "…"
}

func fillBorder(dst *image.RGBA, r image.Rectangle, c color.RGBA) {
	for x := r.Min.X; x < r.Max.X; x++ {
		setPixel(dst, x, r.Min.Y, c)
		setPixel(dst, x, r.Max.Y-1, c)
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		setPixel(dst, r.Min.X, y, c)
		setPixel(dst, r.Max.X-1, y, c)
	}
}

func setPixel(dst *image.RGBA, x, y int, c color.RGBA) {
	if !image.Pt(x, y).In(dst.Rect) {
		return
	}
	o := dst.PixOffset(x, y)
	dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = c.R, c.G, c.B, 255
}

// drawStar vẽ ngôi sao 5 cánh đặc, khử răng cưa bằng lấy mẫu 2×2 mỗi pixel.
func drawStar(dst *image.RGBA, cx, cy, r float64, c color.RGBA) {
	var pts [10][2]float64
	for i := range pts {
		rad := r
		if i%2 == 1 {
			rad = r * 0.42
		}
		a := -math.Pi/2 + float64(i)*math.Pi/5
		pts[i] = [2]float64{cx + rad*math.Cos(a), cy + rad*math.Sin(a)}
	}
	b := dst.Bounds()
	x0, x1 := max(int(math.Floor(cx-r)), b.Min.X), min(int(math.Ceil(cx+r)), b.Max.X)
	y0, y1 := max(int(math.Floor(cy-r)), b.Min.Y), min(int(math.Ceil(cy+r)), b.Max.Y)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			hits := 0
			for sy := 0; sy < 2; sy++ {
				for sx := 0; sx < 2; sx++ {
					px := float64(x) + (float64(sx)+0.5)/2
					py := float64(y) + (float64(sy)+0.5)/2
					if inPolygon(pts[:], px, py) {
						hits++
					}
				}
			}
			if hits == 0 {
				continue
			}
			blend(dst, x, y, c, uint8(hits*255/4))
		}
	}
}

func inPolygon(pts [][2]float64, x, y float64) bool {
	inside := false
	for i, j := 0, len(pts)-1; i < len(pts); j, i = i, i+1 {
		xi, yi := pts[i][0], pts[i][1]
		xj, yj := pts[j][0], pts[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

// blend trộn màu c với một pixel RGBA đục (đã nhân sẵn alpha) theo hệ số a/255.
func blend(dst *image.RGBA, x, y int, c color.RGBA, a uint8) {
	o := dst.PixOffset(x, y)
	aa, inv := uint32(a), uint32(255-a)
	ch := func(src, dst uint8) uint8 {
		return uint8((uint32(src)*aa + uint32(dst)*inv + 127) / 255)
	}
	dst.Pix[o] = ch(c.R, dst.Pix[o])
	dst.Pix[o+1] = ch(c.G, dst.Pix[o+1])
	dst.Pix[o+2] = ch(c.B, dst.Pix[o+2])
}

func clampFloat(v, lo, hi float64) float64 {
	return math.Min(hi, math.Max(lo, v))
}
