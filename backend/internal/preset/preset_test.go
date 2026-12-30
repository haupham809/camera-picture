package preset_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/lut"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/preset/presettest"
)

func TestMemRepoConformance(t *testing.T) {
	f := func(*testing.T) (preset.Repo, func() string) {
		return preset.NewMemRepo(), ids.New
	}
	presettest.Run(t, f)
	presettest.RunStudio(t, f)
}

// cube dựng LUT n³ phi tuyến, để sai trục hay sai thứ tự đều lộ ra.
func cube(n int, eol string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "TITLE \"Thử\"%sLUT_3D_SIZE %d%s", eol, n, eol)
	d := float64(n - 1)
	for bl := range n {
		for g := range n {
			for r := range n {
				fmt.Fprintf(&b, "%.6f %.6f %.6f%s",
					math.Pow(float64(r)/d, 0.8), float64(g)/d*0.9, math.Sqrt(float64(bl)/d), eol)
			}
		}
	}
	return b.String()
}

// TestMatchesLutconv chạy chính binary lutconv rồi so từng pixel.
//
// So với một bản chép lại các bước của lutconv thì chỉ chứng minh hai bản chép
// giống nhau; ai đó sửa cmd/lutconv sẽ không làm test đó vỡ.
func TestMatchesLutconv(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "lutconv")
	if out, err := exec.Command("go", "build", "-o", bin,
		"github.com/hauph/camera/backend/cmd/lutconv").CombinedOutput(); err != nil {
		t.Fatalf("build lutconv: %v\n%s", err, out)
	}
	for _, n := range []int{2, 17, 33} {
		src := cube(n, "\n")
		in := filepath.Join(dir, "a.cube")
		if err := os.WriteFile(in, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, "-out", dir, in).CombinedOutput(); err != nil {
			t.Fatalf("lutconv: %v\n%s", err, out)
		}
		want, err := os.ReadFile(filepath.Join(dir, "a.png"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := preset.Convert(src)
		if err != nil {
			t.Fatal(err)
		}
		w, g := pixels(t, want), pixels(t, got.PNG)
		if g.Rect != image.Rect(0, 0, 512, 512) || !bytes.Equal(w.Pix, g.Pix) {
			t.Errorf("LUT %d³: pixel khác lutconv", n)
		}
	}
}

func pixels(t *testing.T, b []byte) *image.NRGBA {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	// LUT không có alpha nên PNG giải mã ra RGBA; đưa cả hai về cùng một dạng.
	out := image.NewNRGBA(img.Bounds())
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			out.Set(x, y, img.At(x, y))
		}
	}
	return out
}

func TestConvertRejectsBadCube(t *testing.T) {
	data := "0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n1 1 1\n"
	cases := map[string]string{
		"rỗng":            "",
		"rác":             "xin chào",
		"thiếu entry":     "LUT_3D_SIZE 2\n0 0 0\n",
		"LUT 1D":          "LUT_1D_SIZE 2\n0 0 0\n1 1 1\n",
		"lưới 66":         "LUT_3D_SIZE 66\n",
		"khai báo lặp":    "LUT_3D_SIZE 2\nLUT_3D_SIZE 2\n" + data,
		"NaN":             "LUT_3D_SIZE 2\n" + strings.Replace(data, "1 1 1", "NaN 1 1", 1),
		"Inf":             "LUT_3D_SIZE 2\n" + strings.Replace(data, "1 1 1", "1 -Inf 1", 1),
		"DOMAIN NaN":      "DOMAIN_MAX NaN 1 1\nLUT_3D_SIZE 2\n" + data,
		"giá trị tràn số": "LUT_3D_SIZE 2\n" + strings.Replace(data, "1 1 1", "3e38 1 1", 1),
		"lưới 256 cuối":   "LUT_3D_SIZE 2\n" + data + "LUT_3D_SIZE 256\n",
		"thiếu LUT size":  "LUT_3D_SIZE\n" + data,
		"LUT size là chữ": "LUT_3D_SIZE hai\n" + data,
	}
	for name, src := range cases {
		if _, err := preset.Convert(src); !errors.Is(err, preset.ErrInvalid) {
			t.Errorf("%s: %v, muốn ErrInvalid", name, err)
		}
	}
	if _, err := preset.Convert("LUT_3D_SIZE 2\n" + data); err != nil {
		t.Errorf("LUT hợp lệ bị từ chối: %v", err)
	}
}

// TestHugeGridDoesNotAllocate: ParseCube cấp phát ~200MB ngay khi gặp
// LUT_3D_SIZE 256, nên chặn SAU khi parse là đã muộn.
//
// "ſ" (U+017F) viết hoa thành "S": ParseCube coi đó là từ khoá, nên bộ kiểm tra
// phải coi như vậy, nếu không đây là đường vòng.
func TestHugeGridDoesNotAllocate(t *testing.T) {
	for _, src := range []string{
		"LUT_3D_SIZE 256\n", "\t lut_3d_size\t+256\r\n", "LUT_3D_ſIZE 256\n",
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := preset.Convert(src)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, preset.ErrInvalid) {
			t.Errorf("%q: %v", src, err)
		}
		if got := after.TotalAlloc - before.TotalAlloc; got > 10<<20 {
			t.Errorf("%q cấp phát %d MB", src, got>>20)
		}
	}
}

// Preset thanh chỉnh nhận cả 24 khoá HSL với cùng biên ±1; khoá lạ vẫn bị từ chối.
func TestCreateBasicHSL(t *testing.T) {
	ctx := context.Background()
	svc := preset.NewService(preset.NewMemRepo(), nil)
	p, err := svc.CreateBasic(ctx, "u", "Cưới", map[string]float64{"hslRedHue": 0.4, "hslBlueLum": -1, "hslMagentaSat": 1})
	if err != nil || p.Basic["hslRedHue"] != 0.4 || p.Basic["hslBlueLum"] != -1 {
		t.Fatalf("CreateBasic HSL: %+v, %v", p, err)
	}
	for _, k := range []string{"hslRedHue", "hslAquaSat", "hslPurpleLum"} {
		for _, bad := range []float64{1.01, -1.01} {
			if _, err := svc.CreateBasic(ctx, "u", "x", map[string]float64{k: bad}); !errors.Is(err, preset.ErrInvalid) {
				t.Errorf("%s = %v: %v, muốn ErrInvalid", k, bad, err)
			}
		}
	}
	if _, err := svc.CreateBasic(ctx, "u", "x", map[string]float64{"hslRoseHue": 0.5}); !errors.Is(err, preset.ErrInvalid) {
		t.Errorf("khoá HSL lạ phải bị từ chối: %v", err)
	}
}

func TestNameRules(t *testing.T) {
	ctx := context.Background()
	svc := preset.NewService(preset.NewMemRepo(), nil)
	src := cube(2, "\n")

	for _, bad := range []string{"", "  \t ", strings.Repeat("ấ", 81), "a\x00b", "a\nb", "a\xff"} {
		if _, err := svc.Create(ctx, "u", bad, src); !errors.Is(err, preset.ErrInvalid) {
			t.Errorf("Create(%q) = %v", bad, err)
		}
	}
	long := strings.Repeat("ấ", 80)
	p, err := svc.Create(ctx, "u", "  "+long+" ", src)
	if err != nil || p.Name != long {
		t.Fatalf("tên 80 ký tự có dấu: %q, %v", p.Name, err)
	}
	if _, err := svc.Rename(ctx, "u", p.ID, " "); !errors.Is(err, preset.ErrInvalid) {
		t.Errorf("Rename rỗng = %v", err)
	}
	// Thời gian trả về phải bằng thời gian đọc lại được từ Postgres (micro giây).
	if p.CreatedAt.Nanosecond()%1000 != 0 {
		t.Error("createdAt còn phần nano giây")
	}
}

func TestCreateFromCubeMatchesConvert(t *testing.T) {
	ctx := context.Background()
	repo := preset.NewMemRepo()
	svc := preset.NewService(repo, nil)
	c, err := lut.ParseCube(strings.NewReader(cube(2, "\n")))
	if err != nil {
		t.Fatal(err)
	}
	p, err := svc.CreateFromCube(ctx, "u", "Từ lưới", c)
	if err != nil {
		t.Fatalf("CreateFromCube: %v", err)
	}
	want, err := preset.Convert(cube(2, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.LUT(ctx, "u", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.PNG, want.PNG) || got.SHA256 != want.SHA256 {
		t.Error("CreateFromCube phải cho cùng PNG/SHA như Convert trên cùng LUT")
	}
	if _, err := svc.CreateFromCube(ctx, "u", "Thiếu", nil); !errors.Is(err, preset.ErrInvalid) {
		t.Errorf("cube nil: %v", err)
	}
}
