package contactsheet

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	stddraw "image/draw"
	"image/jpeg"
	"strings"
	"testing"
	"time"
)

func jpegOf(t *testing.T, w, h int, c color.RGBA) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	stddraw.Draw(im, im.Rect, image.NewUniform(c), image.Point{}, stddraw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, im, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decode(t *testing.T, data []byte) image.Image {
	t.Helper()
	im, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("JPEG không giải mã được: %v", err)
	}
	return im
}

func rgbAt(im image.Image, x, y int) (int, int, int) {
	c := color.RGBAModel.Convert(im.At(x, y)).(color.RGBA)
	return int(c.R), int(c.G), int(c.B)
}

func TestParamsNormalize(t *testing.T) {
	if got := DefaultParams(); got != (Params{Cols: 4, Cell: 320, Page: 1}) {
		t.Errorf("mặc định = %+v", got)
	}
	if got := (Params{}).Normalize(); got != DefaultParams() {
		t.Errorf("zero = %+v, muốn mặc định", got)
	}
	if got := (Params{Cols: 99, Cell: 10, Page: 0}).Normalize(); got != (Params{Cols: 8, Cell: 96, Page: 1}) {
		t.Errorf("kẹp trên/dưới = %+v", got)
	}
	if got := (Params{Cols: -2, Cell: -9, Page: -5}).Normalize(); got != (Params{Cols: 1, Cell: 96, Page: 1}) {
		t.Errorf("số âm = %+v", got)
	}
	if got := (Params{Cols: 1, Cell: 640, Page: 7}).Normalize(); got != (Params{Cols: 1, Cell: 640, Page: 7}) {
		t.Errorf("biên hợp lệ bị đổi = %+v", got)
	}
}

func TestPagesArithmetic(t *testing.T) {
	if PageSize(4) != 16 || PageSize(1) != 4 || PageSize(8) != 32 {
		t.Errorf("PageSize sai: %d %d %d", PageSize(4), PageSize(1), PageSize(8))
	}
	for _, tc := range []struct{ total, cols, want int }{
		{0, 4, 0}, {1, 4, 1}, {16, 4, 1}, {17, 4, 2}, {40, 1, 10}, {64, 8, 2}, {65, 8, 3},
	} {
		if got := PageCount(tc.total, tc.cols); got != tc.want {
			t.Errorf("PageCount(%d,%d) = %d, muốn %d", tc.total, tc.cols, got, tc.want)
		}
	}
}

func TestSorted(t *testing.T) {
	base := time.Date(2026, 8, 30, 9, 0, 0, 0, time.UTC)
	in := []Item{
		{ID: "c", CapturedAt: base.Add(2 * time.Second)},
		{ID: "b", CapturedAt: base},
		{ID: "a", CapturedAt: base},
		{ID: "d", CapturedAt: base.Add(-1 * time.Second)},
	}
	got := Sorted(in)
	want := []string{"d", "a", "b", "c"}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("thứ tự = %v, muốn %v", ids(got), want)
		}
	}
	// Không sửa mảng của người gọi.
	if in[0].ID != "c" {
		t.Error("Sorted đã sửa mảng đầu vào")
	}
}

func ids(items []Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.ID
	}
	return out
}

func TestComputeLayout(t *testing.T) {
	l := ComputeLayout(DefaultParams())
	margin, gap := 20, 8
	labelH, headerH, footerH := 48, 32, 22
	wantW := 2*margin + 4*320 + 3*gap
	wantH := 2*margin + headerH + gap + 4*(320+labelH) + 3*gap + gap + footerH
	if l.Width != wantW || l.Height != wantH {
		t.Errorf("layout mặc định = %dx%d, muốn %dx%d", l.Width, l.Height, wantW, wantH)
	}
	if l.Cols != 4 || l.Cell != 320 || l.Margin != margin || l.Gap != gap {
		t.Errorf("layout = %+v", l)
	}
	small := ComputeLayout(Params{Cols: 1, Cell: 96, Page: 1})
	big := ComputeLayout(Params{Cols: 8, Cell: 640, Page: 1})
	if small.Width >= l.Width || small.Height >= l.Height {
		t.Errorf("ô 96/cột 1 phải nhỏ hơn mặc định: %dx%d", small.Width, small.Height)
	}
	if big.Width <= l.Width || big.Height <= l.Height {
		t.Errorf("ô 640/cột 8 phải lớn hơn mặc định: %dx%d", big.Width, big.Height)
	}
	// Cùng tham số (trừ page) luôn cùng kích thước.
	if other := ComputeLayout(Params{Cols: 4, Cell: 320, Page: 9}); other != l {
		t.Errorf("số trang làm đổi kích thước: %+v", other)
	}
}

func TestRenderEmpty(t *testing.T) {
	if _, err := Render(context.Background(), Sheet{Name: "Cưới"}, DefaultParams(), 85); !errors.Is(err, ErrEmpty) {
		t.Errorf("buổi rỗng: %v, muốn ErrEmpty", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Render(ctx, Sheet{Items: []Item{{ID: "a"}}}, DefaultParams(), 85); !errors.Is(err, context.Canceled) {
		t.Errorf("context đã huỷ: %v", err)
	}
}

func TestRenderJPEGDimensionsAndPlaceholder(t *testing.T) {
	base := time.Date(2026, 8, 30, 9, 0, 0, 0, time.UTC)
	items := []Item{
		{ID: "a", Filename: "DSC_4001.NEF", CapturedAt: base, Rating: 4, Flagged: true},
		{ID: "b", Filename: "DSC_4002.NEF", CapturedAt: base.Add(time.Second)}, // không có asset
		{ID: "c", Filename: "DSC_4003.NEF", CapturedAt: base.Add(2 * time.Second)},
	}
	gray := jpegOf(t, 300, 200, color.RGBA{120, 120, 120, 255})
	sheet := Sheet{
		Name: "Cưới", ClientName: "Minh & Lan", Items: items,
		Load: func(_ context.Context, it Item) ([]byte, error) {
			switch it.ID {
			case "a":
				return gray, nil
			case "c":
				return []byte("không phải jpeg"), nil
			}
			return nil, errors.New("chưa có asset")
		},
	}
	p := Params{Cols: 2, Cell: 160, Page: 1}
	res, err := Render(context.Background(), sheet, p, 85)
	if err != nil {
		t.Fatal(err)
	}
	lay := ComputeLayout(p)
	if res.Width != lay.Width || res.Height != lay.Height || res.Page != 1 || res.Pages != 1 || res.Total != 3 {
		t.Errorf("kết quả = %+v", res)
	}
	im := decode(t, res.Data)
	if im.Bounds().Dx() != lay.Width || im.Bounds().Dy() != lay.Height {
		t.Errorf("ảnh = %v, muốn %dx%d", im.Bounds(), lay.Width, lay.Height)
	}
	cellX := func(col int) int { return lay.Margin + col*(lay.Cell+lay.Gap) }
	top := lay.Margin + lay.HeaderH + lay.Gap
	// Ô đầu có ảnh xám 120; hai ô sau không có nguồn/khoá hỏng nên là ô giữ chỗ.
	if r, g, b := rgbAt(im, cellX(0)+lay.Cell/2, top+lay.Cell/2); abs(r-120) > 12 || abs(g-120) > 12 || abs(b-120) > 12 {
		t.Errorf("ô 0 = %d,%d,%d, muốn xám 120", r, g, b)
	}
	cellY := func(row int) int { return top + row*(lay.Cell+lay.LabelH+lay.Gap) }
	for _, pt := range [][2]int{{1, 0}, {0, 1}} {
		r, g, b := rgbAt(im, cellX(pt[0])+4, cellY(pt[1])+4)
		if abs(r-238) > 8 || abs(g-238) > 8 || abs(b-238) > 8 {
			t.Errorf("ô (%d,%d) không phải nền giữ chỗ: %d,%d,%d", pt[0], pt[1], r, g, b)
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestRenderLetterboxKeepsAspect(t *testing.T) {
	// Ảnh 400×200 đỏ đặc: vừa ô vuông 320×320 thành 320×160 ở giữa, hai dải trên/dưới trắng.
	red := jpegOf(t, 400, 200, color.RGBA{220, 20, 20, 255})
	sheet := Sheet{
		Name: "Thử", Items: []Item{{ID: "a", Filename: "a.JPG"}},
		Load: func(context.Context, Item) ([]byte, error) { return red, nil },
	}
	p := Params{Cols: 1, Cell: 160, Page: 1}
	res, err := Render(context.Background(), sheet, p, 90)
	if err != nil {
		t.Fatal(err)
	}
	im := decode(t, res.Data)
	l := ComputeLayout(p)
	x0 := l.Margin
	y0 := l.Margin + l.HeaderH + l.Gap
	// Giữa ô là ảnh đỏ.
	r, g, b := rgbAt(im, x0+l.Cell/2, y0+l.Cell/2)
	if r < 180 || g > 60 || b > 60 {
		t.Errorf("giữa ô = %d,%d,%d, muốn đỏ", r, g, b)
	}
	// Dải trên và dưới (cách mép 10 px) phải là nền trắng, không bị kéo giãn ảnh.
	for _, y := range []int{y0 + 10, y0 + l.Cell - 10} {
		r, g, b := rgbAt(im, x0+l.Cell/2, y)
		if r < 235 || g < 235 || b < 235 {
			t.Errorf("dải letterbox y=%d = %d,%d,%d, muốn trắng", y, r, g, b)
		}
	}
}

func TestRenderPaginationAndOrder(t *testing.T) {
	base := time.Date(2026, 8, 30, 9, 0, 0, 0, time.UTC)
	var items []Item
	for i := 0; i < 10; i++ {
		items = append(items, Item{ID: string(rune('a' + i)), Filename: "f.NEF", CapturedAt: base.Add(time.Duration(i) * time.Second)})
	}
	// Đưa mảng theo thứ tự ngược và hai mục cùng thời điểm để kiểm tra hoà theo ID.
	items[3].CapturedAt = items[2].CapturedAt
	rev := []Item{items[9], items[8], items[3], items[2], items[7], items[6], items[5], items[4], items[1], items[0]}

	var loaded []string
	sheet := Sheet{
		Name: "Cưới", Items: rev,
		Load: func(_ context.Context, it Item) ([]byte, error) {
			loaded = append(loaded, it.ID)
			return nil, nil
		},
	}
	p := Params{Cols: 1, Cell: 96, Page: 1}
	if PageCount(len(rev), p.Cols) != 3 || PageSize(p.Cols) != 4 {
		t.Fatalf("phân trang sai: pages=%d size=%d", PageCount(len(rev), p.Cols), PageSize(p.Cols))
	}
	// Thứ tự sau khi sort: a,b (cùng mốc base, base), c,d (cùng mốc +2s), e..j.
	wantOrder := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	if got := ids(Sorted(items)); strings.Join(got, "") != strings.Join(wantOrder, "") {
		// d ở +3s, c ở +2s: c rồi d. items[2]=c, items[3]=d đổi về cùng mốc +2s.
		t.Fatalf("thứ tự sort = %v", got)
	}

	for page, want := range map[int][]string{
		1:  {"a", "b", "c", "d"},
		2:  {"e", "f", "g", "h"},
		3:  {"i", "j"},
		99: {"i", "j"}, // trang vượt quá bị kẹp vào trang cuối
	} {
		loaded = nil
		res, err := Render(context.Background(), sheet, Params{Cols: 1, Cell: 96, Page: page}, 80)
		if err != nil {
			t.Fatalf("trang %d: %v", page, err)
		}
		wantPage := min(page, 3)
		if res.Page != wantPage || res.Pages != 3 || res.Total != 10 {
			t.Errorf("trang %d: kết quả %+v", page, res)
		}
		if strings.Join(loaded, "") != strings.Join(want, "") {
			t.Errorf("trang %d nạp [%s], muốn [%s]", page, strings.Join(loaded, ","), strings.Join(want, ","))
		}
		decode(t, res.Data)
	}
}

// Tên file và tên buổi chụp đến từ người dùng: dấu tiếng Việt, emoji, ký tự điều
// khiển, chuỗi rất dài, rỗng — không được làm panic hay hỏng trang.
func TestRenderTextEdgeCases(t *testing.T) {
	names := []string{
		"", "DSC_0001.NEF", "Tiệc cưới Minh & Lan — Đà Lạt 2026", strings.Repeat("ệ", 300),
		"a\nb\tc\x00d", "studio 📷✨.jpg", "\xff\xfe",
	}
	for i, name := range names {
		items := []Item{
			{ID: "a", Filename: name, Rating: 5, Flagged: true},
			{ID: "b", Filename: name, Rating: 1, Rejected: true},
			{ID: "c", Filename: name, Rating: 99, Flagged: true, Rejected: true},
			{ID: "d", Filename: name, Rating: -3},
		}
		for _, p := range []Params{{Cols: 4, Cell: 160, Page: 1}, {Cols: 1, Cell: 96, Page: 1}, {Cols: 8, Cell: 96, Page: 1}} {
			res, err := Render(context.Background(), Sheet{Name: name, ClientName: name, Items: items}, p, 60)
			if err != nil {
				t.Fatalf("ca %d: %v", i, err)
			}
			im := decode(t, res.Data)
			if im.Bounds().Dx() != res.Width || im.Bounds().Dy() != res.Height {
				t.Errorf("ca %d: ảnh %v khác kết quả %dx%d", i, im.Bounds(), res.Width, res.Height)
			}
		}
	}
}

func TestRenderStampsMarkers(t *testing.T) {
	// Ảnh hoàn toàn trắng, không nguồn (ô giữ chỗ xám nhạt). Dòng dấu nằm dưới tên file;
	// so pixel có màu mực trên cả dòng nhãn với ảnh không có sao/cờ/loại.
	p := Params{Cols: 1, Cell: 160, Page: 1}
	render := func(it Item) image.Image {
		res, err := Render(context.Background(), Sheet{Name: "S", Items: []Item{it}}, p, 95)
		if err != nil {
			t.Fatal(err)
		}
		return decode(t, res.Data)
	}
	plain := render(Item{ID: "a", Filename: "DSC_1.NEF"})
	marked := render(Item{ID: "a", Filename: "DSC_1.NEF", Rating: 3, Flagged: true, Rejected: true})
	l := ComputeLayout(p)
	// Dòng dấu nằm ở nửa dưới khoảng nhãn của ô đầu tiên.
	y0 := l.Margin + l.HeaderH + l.Gap + l.Cell + l.LabelH/2
	y1 := l.Margin + l.HeaderH + l.Gap + l.Cell + l.LabelH - 1
	diff := 0
	for y := y0; y < y1; y++ {
		for x := l.Margin + 1; x < l.Margin+l.Cell; x++ {
			pr, pg, pb := rgbAt(plain, x, y)
			mr, mg, mb := rgbAt(marked, x, y)
			if abs(pr-mr) > 20 || abs(pg-mg) > 20 || abs(pb-mb) > 20 {
				diff++
			}
		}
	}
	if diff < 20 {
		t.Errorf("không thấy dấu sao/cờ/loại (chỉ %d pixel khác)", diff)
	}
	// Có ít nhất pixel vàng (sao) và xanh (cờ) / đỏ (loại) ở dòng dấu.
	yellow, green, red := false, false, false
	for y := y0; y < y1; y++ {
		for x := l.Margin + 1; x < l.Margin+l.Cell; x++ {
			r, g, b := rgbAt(marked, x, y)
			if r > 170 && g > 100 && g < 190 && b < 80 {
				yellow = true
			}
			if g > 90 && g > r+30 && g > b+20 {
				green = true
			}
			if r > 140 && r > g+60 && r > b+60 {
				red = true
			}
		}
	}
	if !yellow || !green || !red {
		t.Errorf("màu dấu: vàng=%v xanh=%v đỏ=%v", yellow, green, red)
	}
}

func TestRenderDeterministic(t *testing.T) {
	base := time.Date(2026, 8, 30, 9, 0, 0, 0, time.UTC)
	sheet := Sheet{
		Name: "Cưới", ClientName: "Lan",
		Items: []Item{
			{ID: "b", Filename: "b.NEF", CapturedAt: base.Add(time.Second)},
			{ID: "a", Filename: "a.NEF", CapturedAt: base, Rating: 2},
		},
	}
	p := Params{Cols: 2, Cell: 160, Page: 1}
	a, err := Render(context.Background(), sheet, p, 85)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(context.Background(), sheet, p, 85)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Data, b.Data) {
		t.Error("cùng dữ liệu phải ra cùng ảnh")
	}
}
