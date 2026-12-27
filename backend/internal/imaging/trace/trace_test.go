package trace

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"math/rand"
	"os"
	"testing"

	xdraw "golang.org/x/image/draw"
)

var key = []byte("khoa-thu-nghiem-cho-truy-vet-anh-01")

func codeOf(shareID string) Code { return Derive(key, shareID) }

// ---- ảnh tổng hợp ----

func grayGradient(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r := uint8(255 * x / max(1, w-1))
			g := uint8(255 * y / max(1, h-1))
			b := uint8(90 + 100*float64((x+y)%(w+h))/float64(w+h))
			img.SetRGBA(x, y, color.RGBA{r, g, b, 255})
		}
	}
	return img
}

func photoPattern(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			r := 110 + 70*math.Sin(fx*6+fy*3) + 30*math.Cos(fy*11)
			g := 100 + 60*math.Sin(fy*7+0.8) + 25*math.Sin(fx*13)
			b := 90 + 50*math.Cos(fx*5-fy*4)
			if (x/90+y/70)%2 == 0 {
				r, g, b = r*1.15, g*0.9, b*1.1
			}
			img.SetRGBA(x, y, color.RGBA{clamp8(r), clamp8(g), clamp8(b), 255})
		}
	}
	return img
}

// randomTexture: nhiễu vừa phải (60..199) — ảnh khó nhất cho tương quan vì mọi
// tần số đều có năng lượng.
func randomTexture(w, h int, seed int64) *image.RGBA {
	rng := rand.New(rand.NewSource(seed))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				uint8(60 + rng.Intn(140)), uint8(60 + rng.Intn(140)), uint8(60 + rng.Intn(140)), 255,
			})
		}
	}
	return img
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Rect)
	copy(dst.Pix, src.Pix)
	return dst
}

func encodeJPEG(t *testing.T, img image.Image, q int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func decodeJPEG(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func resize(src image.Image, w, h int, kernel xdraw.Interpolator) image.Image {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	kernel.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Src, nil)
	return dst
}

func adjust(src image.Image, bright, contrast float64) image.Image {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			adj := func(v uint32) uint8 { return clamp8((float64(v>>8)-128)*contrast + 128 + bright) }
			dst.SetRGBA(x, y, color.RGBA{adj(r), adj(g), adj(bl), uint8(a >> 8)})
		}
	}
	return dst
}

// embedded tạo ảnh JPEG q85 đã nhúng mã, giống đường dựng ảnh album.
func embedded(t *testing.T, src *image.RGBA, code Code) ([]byte, *image.RGBA) {
	t.Helper()
	work := cloneRGBA(src)
	if !Embed(work, code) {
		t.Fatal("Embed từ chối ảnh đủ lớn")
	}
	return encodeJPEG(t, work, 85), work
}

func psnr(t *testing.T, a, b image.Image) float64 {
	t.Helper()
	ab, bb := a.Bounds(), b.Bounds()
	if ab.Dx() != bb.Dx() || ab.Dy() != bb.Dy() {
		t.Fatalf("PSNR cần cùng kích thước: %v và %v", ab, bb)
	}
	var mse float64
	for y := 0; y < ab.Dy(); y++ {
		for x := 0; x < ab.Dx(); x++ {
			ar, ag, al, _ := a.At(ab.Min.X+x, ab.Min.Y+y).RGBA()
			br, bg, bl, _ := b.At(bb.Min.X+x, bb.Min.Y+y).RGBA()
			for _, d := range [3]float64{
				float64(int(ar>>8) - int(br>>8)),
				float64(int(ag>>8) - int(bg>>8)),
				float64(int(al>>8) - int(bl>>8)),
			} {
				mse += d * d
			}
		}
	}
	mse /= float64(ab.Dx() * ab.Dy() * 3)
	if mse == 0 {
		return 99
	}
	return 10 * math.Log10(255*255/mse)
}

// ---- kiểm tra ----

func TestDerive(t *testing.T) {
	a := codeOf("share-1")
	if a != codeOf("share-1") {
		t.Fatal("Derive không ổn định")
	}
	if a == codeOf("share-2") {
		t.Fatal("hai link khác nhau ra cùng mã")
	}
	if a == Derive([]byte("khoa-khac-cung-du-dai-0000000000"), "share-1") {
		t.Fatal("khoá khác ra cùng mã")
	}
	if got := a.String(); got != hex.EncodeToString(a[:]) || len(got) != 2*CodeBytes {
		t.Fatalf("String() = %q", got)
	}
}

func TestRoundTripSizes(t *testing.T) {
	code := codeOf("share-roundtrip")
	for _, sz := range [][2]int{{400, 400}, {800, 800}, {1200, 800}, {1001, 1500}, {1600, 1200}} {
		src := photoPattern(sz[0], sz[1])
		data, _ := embedded(t, src, code)
		got := decodeJPEG(t, data)
		if c, ok := DecodeImage(got); !ok || c != code {
			t.Errorf("%dx%d: DecodeImage = %s, %v", sz[0], sz[1], c, ok)
		}
		if c, ok, err := DecodeBytes(data); err != nil || !ok || c != code {
			t.Errorf("%dx%d: DecodeBytes = %s, %v, %v", sz[0], sz[1], c, ok, err)
		}
		if b := got.Bounds(); b.Dx() != sz[0] || b.Dy() != sz[1] {
			t.Errorf("%dx%d: kích thước đổi thành %v", sz[0], sz[1], b)
		}
	}
	// PNG (module chọn ảnh iOS trả PNG) cũng giữ dấu.
	src := photoPattern(800, 600)
	work := cloneRGBA(src)
	if !Embed(work, code) {
		t.Fatal("Embed 800x600 thất bại")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, work); err != nil {
		t.Fatal(err)
	}
	if c, ok, err := DecodeBytes(buf.Bytes()); err != nil || !ok || c != code {
		t.Errorf("PNG: %s, %v, %v", c, ok, err)
	}
}

func TestTooSmall(t *testing.T) {
	code := codeOf("share-nho")
	small := photoPattern(320, 320) // 10×10 = 100 ô < MinTiles
	if Embed(cloneRGBA(small), code) {
		t.Fatal("ảnh 320×320 phải bị từ chối nhúng")
	}
	// 384×384 = 12×12 = 144 ô ≥ MinTiles: nhúng được.
	ok := photoPattern(384, 384)
	if !Embed(cloneRGBA(ok), code) {
		t.Fatal("ảnh 384×384 phải nhúng được")
	}
	// Ảnh nhỏ không mang dấu thì không đọc ra gì.
	if c, found, err := DecodeBytes(encodeJPEG(t, small, 85)); err != nil || found {
		t.Errorf("ảnh nhỏ không dấu: nhận %s, %v, %v", c, found, err)
	}
}

func TestInvisible(t *testing.T) {
	code := codeOf("share-vo-hinh")
	makers := map[string]func(int, int) *image.RGBA{
		"gradient": func(w, h int) *image.RGBA { return grayGradient(w, h) },
		"photo":    func(w, h int) *image.RGBA { return photoPattern(w, h) },
		"noise":    func(w, h int) *image.RGBA { return randomTexture(w, h, 7) },
	}
	for name, mk := range makers {
		src := mk(1200, 800)
		base := encodeJPEG(t, src, 85)
		traced, _ := embedded(t, src, code)
		p := psnr(t, decodeJPEG(t, base), decodeJPEG(t, traced))
		t.Logf("%s: PSNR q85 = %.2f dB", name, p)
		if p < 40 {
			t.Errorf("%s: PSNR %.2f dB < 40 dB", name, p)
		}
	}
}

func TestRobust(t *testing.T) {
	code := codeOf("share-ben")
	makers := map[string]func(int, int) *image.RGBA{
		"gradient": func(w, h int) *image.RGBA { return grayGradient(w, h) },
		"photo":    func(w, h int) *image.RGBA { return photoPattern(w, h) },
	}
	for name, mk := range makers {
		for _, sz := range [][2]int{{800, 800}, {1200, 800}, {1000, 1500}} {
			data, _ := embedded(t, mk(sz[0], sz[1]), code)
			img := decodeJPEG(t, data)
			check := func(label string, jpegBytes []byte) {
				t.Helper()
				got, ok, err := DecodeBytes(jpegBytes)
				if err != nil || !ok || got != code {
					t.Errorf("%s %dx%d %s: %s, %v, %v", name, sz[0], sz[1], label, got, ok, err)
				}
			}
			// Nén lại JPEG q80 (và q60 để biết còn dư địa).
			check("q80", encodeJPEG(t, img, 80))
			check("q60", encodeJPEG(t, img, 60))
			// Đổi sáng/tương phản nhẹ rồi nén q80.
			check("sang+8 tuong-phan1.08 q80", encodeJPEG(t, adjust(img, 8, 1.08), 80))
			check("sang-10 tuong-phan0.9 q80", encodeJPEG(t, adjust(img, -10, 0.9), 80))
			// Thu/phóng 0.8× và 1.25× (cả hai chiều) rồi nén q80.
			for _, s := range []float64{0.8, 1.25} {
				w := int(float64(sz[0])*s + 0.5)
				h := int(float64(sz[1])*s + 0.5)
				check("resize"+map[float64]string{0.8: "0.8", 1.25: "1.25"}[s]+" q80",
					encodeJPEG(t, resize(img, w, h, xdraw.ApproxBiLinear), 80))
			}
		}
	}
}

// TestPickerDownscale: module chọn ảnh iOS thu ảnh về tối đa 1024 px (đôi khi 640)
// rồi trả PNG; dấu phải đọc được ở các tỉ lệ đó.
func TestPickerDownscale(t *testing.T) {
	code := codeOf("share-picker")
	for _, s := range []float64{0.5, 0.3125} {
		src := photoPattern(1600, 1200)
		data, _ := embedded(t, src, code)
		img := decodeJPEG(t, data)
		w, h := int(1600*s+0.5), int(1200*s+0.5)
		small := resize(img, w, h, xdraw.CatmullRom)
		var buf bytes.Buffer
		if err := png.Encode(&buf, small); err != nil {
			t.Fatal(err)
		}
		if got, ok, err := DecodeBytes(buf.Bytes()); err != nil || !ok || got != code {
			t.Errorf("tỉ lệ %.4f: %s, %v, %v", s, got, ok, err)
		}
	}
}

func TestNoFalsePositives(t *testing.T) {
	code := codeOf("share-khong-co")
	// Nhiều mặt phẳng nhiễu ngẫu nhiên không mang dấu: không được qua CRC.
	rng := rand.New(rand.NewSource(99))
	plane := make([]float32, 512*512)
	for i := range 40 {
		for j := range plane {
			plane[j] = float32(rng.Intn(256))
		}
		if c, ok := correlate(plane, 512, 512); ok {
			t.Fatalf("dương tính giả thứ %d: %s (mã thật %s)", i, c, code)
		}
	}
	// Ảnh không có dấu đi trọn đường DecodeBytes (tìm mọi tỉ lệ).
	makers := []func(int, int) *image.RGBA{
		func(w, h int) *image.RGBA { return grayGradient(w, h) },
		func(w, h int) *image.RGBA { return photoPattern(w, h) },
		func(w, h int) *image.RGBA { return randomTexture(w, h, 3) },
	}
	for i, mk := range makers {
		b := encodeJPEG(t, mk(800, 600), 85)
		if c, ok, err := DecodeBytes(b); err != nil || ok {
			t.Fatalf("ảnh thường %d: nhận %s, %v, %v", i, c, ok, err)
		}
	}
	// Ảnh có dấu của LINK KHÁC không được nhận nhầm là link này.
	other, _ := embedded(t, photoPattern(800, 600), codeOf("share-khac"))
	if c, ok, err := DecodeBytes(other); err != nil || !ok || c != codeOf("share-khac") || c == code {
		t.Fatalf("mã link khác: %s, %v, %v", c, ok, err)
	}
}

func TestDecodeBytesRejects(t *testing.T) {
	if _, _, err := DecodeBytes(make([]byte, MaxBytes+1)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("byte quá lớn: %v", err)
	}
	for _, bad := range [][]byte{
		nil, []byte("khong phai anh"), []byte{0xFF, 0xD8, 0xFF, 0x00, 0x01},
		[]byte("GIF89a khong nhan"),
	} {
		if _, _, err := DecodeBytes(bad); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%q: %v, muốn ErrUnsupported", bad, err)
		}
	}
	// PNG khai 5000×5000 px nhưng không có dữ liệu ảnh: phải chặn theo số pixel
	// trước khi giải mã.
	var pngHead bytes.Buffer
	pngHead.Write([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A})
	ihdr := make([]byte, 25)
	binary.BigEndian.PutUint32(ihdr[0:], 13)
	copy(ihdr[4:], "IHDR")
	binary.BigEndian.PutUint32(ihdr[8:], 5000)
	binary.BigEndian.PutUint32(ihdr[12:], 5000)
	ihdr[16] = 8 // 8-bit, RGB
	ihdr[17] = 2
	crc := crc32IEEE(append([]byte("IHDR"), ihdr[8:21]...))
	binary.BigEndian.PutUint32(ihdr[21:], crc)
	pngHead.Write(ihdr)
	if _, _, err := DecodeBytes(pngHead.Bytes()); !errors.Is(err, ErrTooLarge) {
		t.Errorf("PNG 5000×5000: %v, muốn ErrTooLarge", err)
	}
}

func crc32IEEE(b []byte) uint32 {
	var h uint32 = 0xffffffff
	for _, c := range b {
		h ^= uint32(c)
		for i := 0; i < 8; i++ {
			if h&1 != 0 {
				h = (h >> 1) ^ 0xedb88320
			} else {
				h >>= 1
			}
		}
	}
	return ^h
}

// ---- golden ----

var update = flag.Bool("update", false, "ghi lại testdata/golden.json")

type goldenFile struct {
	Note  string       `json:"note"`
	Cases []goldenCase `json:"cases"`
}

type goldenCase struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Width   int    `json:"width"`
	Height  int    `json:"height"`
	Seed    int64  `json:"seed"`
	ShareID string `json:"shareId"`
	Code    string `json:"code"`
	// SHA256 của pixel RGBA sau Embed (trước mã hoá JPEG): bắt mọi thay đổi thuật
	// toán dù nhỏ.
	SHA256 string `json:"sha256"`
	// PSNR giữa JPEG q85 có dấu và không dấu.
	PSNR float64 `json:"psnr"`
}

const goldenPath = "testdata/golden.json"

func goldenInputs() []goldenCase {
	return []goldenCase{
		{Name: "gradient 400x400", Kind: "gradient", Width: 400, Height: 400, Seed: 1, ShareID: "share-0001"},
		{Name: "photo 800x600", Kind: "photo", Width: 800, Height: 600, Seed: 2, ShareID: "share-0002"},
		{Name: "noise 640x480", Kind: "noise", Width: 640, Height: 480, Seed: 3, ShareID: "share-0003"},
	}
}

func goldenImage(c goldenCase) *image.RGBA {
	switch c.Kind {
	case "gradient":
		return grayGradient(c.Width, c.Height)
	case "photo":
		return photoPattern(c.Width, c.Height)
	default:
		return randomTexture(c.Width, c.Height, c.Seed)
	}
}

func TestGolden(t *testing.T) {
	compute := func(c goldenCase) goldenCase {
		code := codeOf(c.ShareID)
		c.Code = code.String()
		work := cloneRGBA(goldenImage(c))
		if !Embed(work, code) {
			t.Fatalf("%s: Embed từ chối", c.Name)
		}
		sum := sha256.Sum256(work.Pix)
		c.SHA256 = hex.EncodeToString(sum[:])
		base := encodeJPEG(t, goldenImage(c), 85)
		withCode := encodeJPEG(t, work, 85)
		c.PSNR = math.Round(psnr(t, decodeJPEG(t, base), decodeJPEG(t, withCode))*100) / 100
		return c
	}
	if *update {
		f := goldenFile{Note: "Sinh bởi go test ./internal/imaging/trace -update. Đừng sửa tay."}
		for _, c := range goldenInputs() {
			f.Cases = append(f.Cases, compute(c))
		}
		raw, err := json.MarshalIndent(f, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("đọc golden: %v", err)
	}
	var f goldenFile
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	want := goldenInputs()
	if len(f.Cases) != len(want) {
		t.Fatalf("golden có %d ca, cần %d — chạy lại với -update", len(f.Cases), len(want))
	}
	for i, w := range want {
		got := compute(w)
		g := f.Cases[i]
		if g.Name != w.Name {
			t.Fatalf("golden ca %d là %q, muốn %q", i, g.Name, w.Name)
		}
		// Ảnh phải khớp từng bit (SHA256), còn PSNR chỉ là số đo chất lượng: phép
		// log10/float làm tròn khác nhau giữa kiến trúc nên lệch 0,01 dB là bình thường.
		if g.Code != got.Code || g.SHA256 != got.SHA256 || math.Abs(g.PSNR-got.PSNR) > 0.05 {
			t.Errorf("%s: golden %+v, nay %+v", w.Name, g, got)
		}
		work := cloneRGBA(goldenImage(w))
		Embed(work, codeOf(w.ShareID))
		if roundTrip, ok, err := DecodeBytes(encodeJPEG(t, work, 85)); err != nil || !ok || roundTrip.String() != g.Code {
			t.Errorf("%s: giải mã golden = %s, %v, %v", w.Name, roundTrip, ok, err)
		}
	}
}

// ---- benchmark ----

func BenchmarkEmbed(b *testing.B) {
	src := photoPattern(2048, 1365)
	code := codeOf("share-bench")
	b.ReportAllocs()
	for b.Loop() {
		work := cloneRGBA(src)
		if !Embed(work, code) {
			b.Fatal("Embed từ chối")
		}
	}
}

func BenchmarkDecodeAligned(b *testing.B) {
	code := codeOf("share-bench")
	work := cloneRGBA(photoPattern(2048, 1365))
	Embed(work, code)
	img, err := jpeg.Decode(bytes.NewReader(encodeJPEGBench(work)))
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for b.Loop() {
		if got, ok := DecodeImage(img); !ok || got != code {
			b.Fatal("không đọc ra mã")
		}
	}
}

func BenchmarkDecodeResized(b *testing.B) {
	code := codeOf("share-bench")
	work := cloneRGBA(photoPattern(2048, 1365))
	Embed(work, code)
	img, err := jpeg.Decode(bytes.NewReader(encodeJPEGBench(work)))
	if err != nil {
		b.Fatal(err)
	}
	small := resize(img, 1638, 1092, xdraw.ApproxBiLinear)
	data := encodeJPEGBench(small)
	b.ResetTimer()
	for b.Loop() {
		if got, ok, err := DecodeBytes(data); err != nil || !ok || got != code {
			b.Fatalf("không đọc ra mã: %v %v", ok, err)
		}
	}
}

func encodeJPEGBench(img image.Image) []byte {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
