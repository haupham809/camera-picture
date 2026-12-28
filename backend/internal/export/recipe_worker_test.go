package export

import (
	"bytes"
	"encoding/json"
	"image/color"
	"image/png"
	"testing"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

func tinyLogo(t *testing.T) []byte {
	t.Helper()
	// PNG 8x8 đục, đủ để vẽ logo và khác hẳn nền ảnh.
	im := solid(8, 8, color.RGBA{255, 255, 255, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWorkerRecipeVariant(t *testing.T) {
	w := newWorld()
	w.logo = tinyLogo(t)
	im := w.add(t, Image{Filename: "DSC_0001.NEF", SessionName: "Cưới"})
	cfg := w.config()
	cfg.Logos = w

	_, stop := w.start(cfg)
	defer stop()
	normal := w.enqueue(t, im, Payload{Quality: 90})
	run1 := ids.New()
	v1 := w.enqueue(t, im, Payload{Quality: 80, LongEdge: 32, Watermark: "© Studio", RunID: run1,
		RecipeID: "r1", Folder: "Bản in", OutputName: "DSC_0001.jpg",
		WatermarkLogoConfig: &LogoConfig{Position: watermark.PosTopRight, Scale: 0.3, Opacity: 0.9}})
	w.wait(t, normal, StatusDone)
	j1 := w.wait(t, v1, StatusDone)
	var res Result
	if err := json.Unmarshal(j1.Result, &res); err != nil || res.StorageKey == "" || res.Width != 32 {
		t.Fatalf("result = %s, %v", j1.Result, err)
	}
	if data := w.files[res.StorageKey]; len(data) == 0 {
		t.Fatalf("không có file ở StorageKey %q", res.StorageKey)
	}
	// Bản thường vẫn ghi asset ảnh; bản công thức thì không.
	if len(w.stored) != 1 || w.stored[0].ImageID != im.ID {
		t.Errorf("chỉ bản thường được ghi asset: %+v", w.stored)
	}
	if res.StorageKey == w.user+"/"+w.sess+"/"+im.ID+"/export.jpg" {
		t.Errorf("bản công thức ghi đè key của bản thường: %q", res.StorageKey)
	}
	// Hai lượt/công thức khác nhau trên cùng ảnh có khoá khác nhau.
	run2 := ids.New()
	v2 := w.enqueue(t, im, Payload{Quality: 70, RunID: run2, RecipeID: "r1", Folder: "Bản in", OutputName: "DSC_0001.jpg"})
	j2 := w.wait(t, v2, StatusDone)
	var res2 Result
	_ = json.Unmarshal(j2.Result, &res2)
	if res2.StorageKey == "" || res2.StorageKey == res.StorageKey {
		t.Errorf("khoá trùng nhau: %q và %q", res.StorageKey, res2.StorageKey)
	}
}

func TestWorkerRecipeMissingLogoFailsPermanently(t *testing.T) {
	w := newWorld()
	im := w.add(t, Image{Filename: "a.NEF"})
	cfg := w.config()
	cfg.Logos = w // chưa có logo → ErrNotFound
	_, stop := w.start(cfg)
	defer stop()
	id := w.enqueue(t, im, Payload{Quality: 90, RunID: ids.New(), RecipeID: "r",
		Folder: "X", OutputName: "a.jpg",
		WatermarkLogoConfig: &LogoConfig{Position: watermark.PosCenter, Scale: 0.2, Opacity: 0.8}})
	j := w.wait(t, id, StatusFailed)
	if j.Attempts != 1 || !stringsContain(j.Error, "logo") {
		t.Errorf("job = %+v", j)
	}
	if len(w.stored) != 0 {
		t.Errorf("không được ghi asset: %+v", w.stored)
	}
}

func stringsContain(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
