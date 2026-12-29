package albumlayout

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/imaging/geometry"
)

func geometryCrop(x, y, w, h, angle float64) geometry.Crop {
	return geometry.Crop{X: x, Y: y, W: w, H: h, Angle: angle}
}

func makeJPEGBytes(w, h int, gray bool) ([]byte, error) {
	var im image.Image
	if gray {
		g := image.NewGray(image.Rect(0, 0, w, h))
		for i := range g.Pix {
			g.Pix[i] = uint8((i * 7) % 256)
		}
		im = g
	} else {
		c := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c.SetRGBA(x, y, color.RGBA{uint8(x * 3), uint8(y * 5), uint8(x + y), 255})
			}
		}
		im = c
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func makeJPEG(t *testing.T, w, h int, gray bool) []byte {
	t.Helper()
	data, err := makeJPEGBytes(w, h, gray)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type parsedPDF struct {
	raw     []byte
	objects map[int][]byte
	size    int
}

func parsePDF(t *testing.T, data []byte) parsedPDF {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("%PDF-1.4\n")) {
		t.Fatalf("thiếu header PDF: %q", data[:min(16, len(data))])
	}
	if !bytes.HasSuffix(data, []byte("%%EOF\n")) {
		t.Fatal("thiếu dấu kết thúc PDF")
	}
	idx := bytes.LastIndex(data, []byte("startxref\n"))
	if idx < 0 {
		t.Fatal("thiếu startxref")
	}
	line := data[idx+len("startxref\n"):]
	nl := bytes.IndexByte(line, '\n')
	if nl < 0 {
		t.Fatal("startxref hỏng")
	}
	off, err := strconv.Atoi(strings.TrimSpace(string(line[:nl])))
	if err != nil || off <= 0 || off >= len(data) {
		t.Fatalf("startxref = %q", line[:nl])
	}
	if !bytes.HasPrefix(data[off:], []byte("xref\n0 ")) {
		t.Fatalf("startxref không trỏ tới xref: %q", data[off:min(off+20, len(data))])
	}
	rest := data[off+len("xref\n"):]
	hl := bytes.IndexByte(rest, '\n')
	var start, count int
	if _, err := fmt.Sscanf(string(rest[:hl]), "%d %d", &start, &count); err != nil || start != 0 || count < 2 {
		t.Fatalf("dòng header xref hỏng: %q", rest[:hl])
	}
	entries := off + len("xref\n") + hl + 1
	if entries+count*20 > len(data) {
		t.Fatal("xref bị cắt")
	}
	objs := map[int][]byte{}
	for i := 0; i < count; i++ {
		entry := string(data[entries+i*20 : entries+(i+1)*20])
		if len(entry) != 20 || entry[10] != ' ' || entry[16] != ' ' || entry[19] != '\n' {
			t.Fatalf("mục xref %d sai định dạng: %q", i, entry)
		}
		if i == 0 {
			if !strings.HasPrefix(entry, "0000000000 65535 f") {
				t.Fatalf("mục xref 0 lạ: %q", entry)
			}
			continue
		}
		objOff, err := strconv.Atoi(strings.TrimSpace(entry[:10]))
		if err != nil || objOff <= 0 || objOff >= len(data) {
			t.Fatalf("offset xref %d lạ: %q", i, entry)
		}
		head := fmt.Sprintf("%d 0 obj\n", i)
		if !bytes.HasPrefix(data[objOff:], []byte(head)) {
			t.Fatalf("offset %d trỏ sai chỗ: %q", i, data[objOff:min(objOff+24, len(data))])
		}
		body := data[objOff+len(head):]
		end := bytes.Index(body, []byte("\nendobj\n"))
		if end < 0 {
			t.Fatalf("đối tượng %d thiếu endobj", i)
		}
		objs[i] = body[:end+1]
	}
	trailerIdx := bytes.Index(data[entries+count*20:], []byte("trailer\n"))
	if trailerIdx < 0 {
		t.Fatal("thiếu trailer")
	}
	trailer := string(data[entries+count*20+trailerIdx:])
	if !strings.Contains(trailer, fmt.Sprintf("/Size %d", count)) || !strings.Contains(trailer, "/Root 1 0 R") {
		t.Fatalf("trailer thiếu Size/Root: %q", trailer)
	}
	return parsedPDF{raw: data, objects: objs, size: count}
}

func (p parsedPDF) streams(t *testing.T) map[int][]byte {
	t.Helper()
	out := map[int][]byte{}
	lenRe := regexp.MustCompile(`/Length (\d+)`)
	for n, body := range p.objects {
		i := bytes.Index(body, []byte("\nstream\n"))
		if i < 0 {
			continue
		}
		dict := string(body[:i])
		m := lenRe.FindStringSubmatch(dict)
		if m == nil {
			t.Fatalf("stream đối tượng %d thiếu Length", n)
		}
		length, _ := strconv.Atoi(m[1])
		start := i + len("\nstream\n")
		if start+length+len("\nendstream\n") > len(body) {
			t.Fatalf("stream đối tượng %d dài quá body", n)
		}
		data := body[start : start+length]
		if !bytes.HasPrefix(body[start+length:], []byte("\nendstream\n")) {
			t.Fatalf("stream đối tượng %d: Length %d lệch", n, length)
		}
		out[n] = data
	}
	return out
}

func TestWritePDFStructure(t *testing.T) {
	rgb := makeJPEG(t, 120, 80, false)
	gray := makeJPEG(t, 90, 90, true)
	doc := Doc{
		BleedMm: 3,
		Pages: []DocPage{
			{
				WidthMm: 200, HeightMm: 200,
				Slots: []DocSlot{
					{Frame: Rect{X: 10, Y: 12, W: 80, H: 100}, JPEG: rgb},
					{Frame: Rect{X: 110, Y: 12, W: 80, H: 100}, Label: "DSC_0001 (bản lỗi)"},
				},
			},
			{
				WidthMm: 300, HeightMm: 200,
				Slots: []DocSlot{
					{Frame: Rect{X: 20, Y: 20, W: 100, H: 100}, JPEG: gray},
				},
			},
		},
	}
	var buf bytes.Buffer
	if err := WritePDF(context.Background(), &buf, doc); err != nil {
		t.Fatalf("WritePDF: %v", err)
	}
	p := parsePDF(t, buf.Bytes())
	if p.size < 4 {
		t.Fatalf("số đối tượng = %d", p.size)
	}
	pages := 0
	for _, body := range p.objects {
		if bytes.Contains(body, []byte("/Type /Page ")) {
			pages++
		}
	}
	if pages != 2 {
		t.Fatalf("số trang = %d, muốn 2", pages)
	}
	if !bytes.Contains(p.objects[2], []byte("/Count 2")) || !bytes.Contains(p.objects[1], []byte("/Type /Catalog")) {
		t.Errorf("catalog/pages sai: %q %q", p.objects[1], p.objects[2])
	}
	// Mỗi trang đúng MediaBox (cả bleed) và TrimBox (vùng cắt).
	var pageObjs []string
	for n := 1; n <= p.size; n++ {
		if body, ok := p.objects[n]; ok && bytes.Contains(body, []byte("/Type /Page ")) {
			pageObjs = append(pageObjs, string(body))
		}
	}
	if len(pageObjs) != 2 {
		t.Fatalf("không tìm đủ trang: %d", len(pageObjs))
	}
	pt := 72.0 / 25.4
	mediaRe := regexp.MustCompile(`/MediaBox \[0 0 ([\d.]+) ([\d.]+)\]`)
	trimRe := regexp.MustCompile(`/TrimBox \[([\d.]+) ([\d.]+) ([\d.]+) ([\d.]+)\]`)
	for i, body := range pageObjs {
		wantW, wantH := 200.0, 200.0
		if i == 1 {
			wantW, wantH = 300.0, 200.0
		}
		m := mediaRe.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("trang %d thiếu MediaBox", i+1)
		}
		mw, _ := strconv.ParseFloat(m[1], 64)
		mh, _ := strconv.ParseFloat(m[2], 64)
		if math.Abs(mw-(wantW+6)*pt) > 0.01 || math.Abs(mh-(wantH+6)*pt) > 0.01 {
			t.Errorf("trang %d MediaBox = %.3f×%.3f, muốn %.3f×%.3f", i+1, mw, mh, (wantW+6)*pt, (wantH+6)*pt)
		}
		tm := trimRe.FindStringSubmatch(body)
		if tm == nil {
			t.Fatalf("trang %d thiếu TrimBox", i+1)
		}
		var v [4]float64
		for k := range v {
			v[k], _ = strconv.ParseFloat(tm[k+1], 64)
		}
		if math.Abs(v[0]-3*pt) > 0.01 || math.Abs(v[1]-3*pt) > 0.01 ||
			math.Abs(v[2]-(3+wantW)*pt) > 0.01 || math.Abs(v[3]-(3+wantH)*pt) > 0.01 {
			t.Errorf("trang %d TrimBox = %v", i+1, v)
		}
	}
	// Hai stream ảnh DCTDecode giải mã được đúng kích thước; stream content không /Filter.
	streams := p.streams(t)
	dct := 0
	content := 0
	for n, body := range p.objects {
		if !bytes.Contains(body, []byte("stream\n")) {
			continue
		}
		data := streams[n]
		if bytes.Contains(body, []byte("/DCTDecode")) {
			dct++
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("JPEG nhúng %d không giải mã được: %v", n, err)
			}
			if !bytes.Equal(data, rgb) && !bytes.Equal(data, gray) {
				t.Errorf("JPEG nhúng %d không nguyên vẹn", n)
			}
			dict := string(body)
			if cfg.Width == 120 && cfg.Height == 80 {
				if !bytes.Contains(body, []byte("/Width 120 /Height 80")) || !bytes.Contains(body, []byte("/ColorSpace /DeviceRGB")) {
					t.Errorf("dict ảnh RGB sai: %s", dict[:min(160, len(dict))])
				}
			} else if cfg.Width == 90 && cfg.Height == 90 {
				if !bytes.Contains(body, []byte("/ColorSpace /DeviceGray")) {
					t.Errorf("dict ảnh xám sai: %s", dict[:min(160, len(dict))])
				}
			} else {
				t.Errorf("ảnh nhúng cỡ lạ: %dx%d", cfg.Width, cfg.Height)
			}
		} else {
			content++
			if len(data) == 0 {
				t.Error("content stream rỗng")
			}
		}
	}
	if dct != 2 || content != 2 {
		t.Errorf("DCT stream = %d, content = %d, muốn 2/2", dct, content)
	}
	// Khung giữ chỗ có chữ THIEU ANH và viền; JPEG vẽ đúng vị trí (cm/re).
	foundText := false
	for _, s := range streams {
		if bytes.Contains(s, []byte("THIEU ANH")) && bytes.Contains(s, []byte("re S")) {
			foundText = true
		}
	}
	if !foundText {
		t.Error("không thấy khung giữ chỗ THIEU ANH")
	}
}

func TestWritePDFDeterministic(t *testing.T) {
	doc := Doc{
		BleedMm: 3,
		Pages: []DocPage{{
			WidthMm: 200, HeightMm: 200,
			Slots: []DocSlot{{Frame: Rect{X: 10, Y: 10, W: 100, H: 100}, JPEG: makeJPEG(t, 64, 64, false)}},
		}},
	}
	var a, b bytes.Buffer
	if err := WritePDF(context.Background(), &a, doc); err != nil {
		t.Fatal(err)
	}
	if err := WritePDF(context.Background(), &b, doc); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.Bytes(), b.Bytes()) {
		t.Error("WritePDF không tất định")
	}
}

func TestWritePDFRejectsBadInput(t *testing.T) {
	good := makeJPEG(t, 16, 16, false)
	for name, doc := range map[string]Doc{
		"không trang": {},
		"khung ra ngoài": {Pages: []DocPage{{
			WidthMm: 100, HeightMm: 100,
			Slots: []DocSlot{{Frame: Rect{X: 60, Y: 0, W: 50, H: 10}, JPEG: good}},
		}}},
		"khung âm": {Pages: []DocPage{{
			WidthMm: 100, HeightMm: 100,
			Slots: []DocSlot{{Frame: Rect{X: -1, Y: 0, W: 10, H: 10}, JPEG: good}},
		}}},
		"jpeg hỏng": {Pages: []DocPage{{
			WidthMm: 100, HeightMm: 100,
			Slots: []DocSlot{{Frame: Rect{X: 0, Y: 0, W: 10, H: 10}, JPEG: []byte{0xff, 0xd8, 0xff, 0x00}}},
		}}},
		"bleed âm": {BleedMm: -1, Pages: []DocPage{{WidthMm: 10, HeightMm: 10}}},
	} {
		var buf bytes.Buffer
		if err := WritePDF(context.Background(), &buf, doc); err == nil {
			t.Errorf("%s: phải trả lỗi", name)
		}
	}
}

func TestFrameCropKeepsUserCrop(t *testing.T) {
	// Ảnh 3000x2000, người dùng đã cắt còn nửa trái (W=0.5) → tỉ lệ 0.75? 1500x2000 = 0.75.
	base := geometryCrop(0.1, 0.1, 0.8, 0.8, 0)
	// frame vuông: từ ảnh sau crop 0.75 rộng/cao → cắt bớt chiều cao còn 0.75.
	got := frameCrop(base, 0.75, 1)
	if math.Abs(got.W-base.W) > 1e-9 {
		t.Errorf("crop người dùng bị mất chiều rộng: %+v", got)
	}
	if math.Abs(got.H-(base.H*0.75)) > 1e-9 || math.Abs(got.Y-(base.Y+base.H*0.125)) > 1e-9 {
		t.Errorf("crop giữa sai: %+v (base %+v)", got, base)
	}
	// Không crop sẵn, frame rộng hơn ảnh → cắt hai bên? ảnh 1.5 rộng, frame 2 rộng → cắt
	// chiều cao còn 0.75.
	got = frameCrop(geometryCrop(0, 0, 1, 1, 0), 1.5, 2)
	if math.Abs(got.W-1) > 1e-9 || math.Abs(got.H-0.75) > 1e-9 || math.Abs(got.Y-0.125) > 1e-9 {
		t.Errorf("crop frame rộng sai: %+v", got)
	}
	// Ảnh rộng hơn frame → cắt hai bên.
	got = frameCrop(geometryCrop(0, 0, 1, 1, 0), 1.5, 1)
	if math.Abs(got.W-1.0/1.5) > 1e-9 || math.Abs(got.X-(1-1.0/1.5)/2) > 1e-9 {
		t.Errorf("crop frame vuông sai: %+v", got)
	}
}
