package recipe_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/recipe"
)

func ptr[T any](v T) *T { return &v }

func TestDraftValidation(t *testing.T) {
	svc := recipe.NewService(recipe.NewMemRepo(), nil)
	_, err := svc.Create(nil, "u", recipe.Draft{Name: "Bản in", LongEdge: ptr(2048), Quality: ptr(85)})
	if err != nil {
		t.Fatalf("draft hợp lệ bị từ chối: %v", err)
	}
	_ = svc

	cases := map[string]struct {
		d    recipe.Draft
		want string
	}{
		"tên rỗng":           {recipe.Draft{Name: "  "}, "tên không được rỗng"},
		"tên quá dài":        {recipe.Draft{Name: strings.Repeat("ệ", 81)}, "dài quá"},
		"tên có NUL":         {recipe.Draft{Name: "a\x00b"}, "ký tự không hợp lệ"},
		"longEdge nhỏ":       {recipe.Draft{Name: "a", LongEdge: ptr(1)}, "longEdge"},
		"longEdge 0":         {recipe.Draft{Name: "a", LongEdge: ptr(0)}, "longEdge"},
		"longEdge lớn":       {recipe.Draft{Name: "a", LongEdge: ptr(20001)}, "longEdge"},
		"quality 0":          {recipe.Draft{Name: "a", Quality: ptr(0)}, "quality"},
		"quality 101":        {recipe.Draft{Name: "a", Quality: ptr(101)}, "quality"},
		"chữ ngoài font":     {recipe.Draft{Name: "a", Watermark: "📷"}, "không đóng dấu được"},
		"mẫu có /":           {recipe.Draft{Name: "a", FilenamePattern: "../x"}, "ký tự không được phép"},
		"mẫu có *":           {recipe.Draft{Name: "a", FilenamePattern: "anh*"}, "ký tự không được phép"},
		"mẫu placeholder lạ": {recipe.Draft{Name: "a", FilenamePattern: "{tacgia}"}, "placeholder"},
		"mẫu ngoặc hở":       {recipe.Draft{Name: "a", FilenamePattern: "{so"}, "thiếu '}'"},
		"logo sai vị trí":    {recipe.Draft{Name: "a", WatermarkLogo: &recipe.LogoDraft{Position: "giữa"}}, "vị trí logo"},
	}
	for name, c := range cases {
		_, err := svc.Create(nil, "u", c.d)
		if !errors.Is(err, recipe.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, mong đợi ErrInvalid chứa %q", name, err, c.want)
		}
	}
}

func TestDraftDefaultsAndNormalize(t *testing.T) {
	calls := 0
	svc := recipe.NewService(recipe.NewMemRepo(), func() time.Time { calls++; return time.Unix(100, 123456789) })
	r, err := svc.Create(nil, "u", recipe.Draft{Name: "  Bản Facebook  ", Watermark: "  © Ảnh Việt  "})
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "Bản Facebook" || r.LongEdge != 0 || r.Quality != recipe.DefaultQuality ||
		r.Watermark != "© Ảnh Việt" || r.FilenamePattern != recipe.DefaultFilenamePattern || r.WatermarkLogo != nil {
		t.Errorf("mặc định sai: %+v", r)
	}
	if r.CreatedAt.Nanosecond()%1000 != 0 {
		t.Errorf("thời gian không cắt về micro giây: %v", r.CreatedAt)
	}
	scale, opacity := 0.3, 0.5
	r2, err := svc.Create(nil, "u", recipe.Draft{Name: "Logo", WatermarkLogo: &recipe.LogoDraft{
		Position: "top-right", Scale: &scale, Opacity: &opacity,
	}})
	if err != nil || r2.WatermarkLogo == nil || r2.WatermarkLogo.Position != "top-right" ||
		r2.WatermarkLogo.Scale != 0.3 || r2.WatermarkLogo.Opacity != 0.5 {
		t.Errorf("logo = %+v, %v", r2.WatermarkLogo, err)
	}
	// Logo mặc định đúng như link album khi chỉ gửi {}.
	r3, err := svc.Create(nil, "u", recipe.Draft{Name: "Logo mặc định", WatermarkLogo: &recipe.LogoDraft{}})
	if err != nil || r3.WatermarkLogo == nil || r3.WatermarkLogo.Position != "bottom-left" ||
		r3.WatermarkLogo.Scale != 0.22 || r3.WatermarkLogo.Opacity != 0.85 {
		t.Errorf("logo mặc định = %+v, %v", r3.WatermarkLogo, err)
	}
}

func TestPatternAndNames(t *testing.T) {
	at := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	for _, c := range []struct{ pattern, original, want string }{
		{"{goc}", "DSC_0001.NEF", "DSC_0001.jpg"},
		{"{goc}-web", "DSC_0001.NEF", "DSC_0001-web.jpg"},
		{"{ten}-{ngay}-{so}", "DSC_0001.NEF", "dam-cuoi-20260824-0001.jpg"},
		{"{{ten}}-{so}", "anh.jpg", "{ten}-0001.jpg"},
		// Tên gốc có ký tự lạ vẫn ra tên file dùng được.
		{"{goc}", `khach:1?.NEF`, "khach_1_.jpg"},
	} {
		got, err := recipe.FileName(c.pattern, "Đám cưới", 1, c.original, at)
		if err != nil || got != c.want {
			t.Errorf("FileName(%q, %q) = %q, %v; muốn %q", c.pattern, c.original, got, err, c.want)
		}
	}
	if _, err := recipe.FileName("{goc}", "x", 1, "a.NEF", at); err != nil {
		t.Errorf("mẫu rỗng: %v", err)
	}
	if got := recipe.SafeFolder(`Bản/in*`); got != "Bản_in_" {
		t.Errorf("SafeFolder = %q", got)
	}
	got := recipe.UniqueFolders([]string{"Bản in", "bản in", "Bản in", "  ", "Bản in (2)"})
	want := []string{"Bản in", "bản in (2)", "Bản in (3)", "cong-thuc", "Bản in (2) (2)"}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("UniqueFolders[%d] = %q, muốn %q (tất cả: %q)", i, got[i], want[i], got)
		}
	}
}
