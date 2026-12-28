package export

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/recipe"
)

func (w *world) recipeMux(recipes recipe.Repo) *http.ServeMux {
	mux := http.NewServeMux()
	NewHandler(Deps{
		Repo: w.repo, Lookup: w, Objects: w, Recipes: recipes, Log: quiet,
		RequireAuth: func(next http.HandlerFunc) http.HandlerFunc {
			return func(rw http.ResponseWriter, r *http.Request) {
				u := r.Header.Get("X-User")
				if u == "" {
					fail(rw, http.StatusUnauthorized, protocol.ErrCodeUnauthorized, "")
					return
				}
				next(rw, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
			}
		},
		UserID: func(ctx context.Context) (string, bool) { u, ok := ctx.Value(userKey{}).(string); return u, ok },
	}).Register(mux)
	return mux
}

func TestRecipesHTTP(t *testing.T) {
	w := newWorld()
	recipes := recipe.NewMemRepo()
	h := w.recipeMux(recipes)

	// CRUD cơ bản.
	code, out := call(t, h, w.user, "POST", "/v1/export-recipes", `{"name":"  Bản in  ","longEdge":3000,"quality":95,"watermark":"© Studio","watermarkLogo":{"position":"top-right","scale":0.3,"opacity":0.5},"filenamePattern":"{goc}-{so}"}`)
	if code != 201 || out["name"] != "Bản in" || out["longEdge"] != 3000.0 || out["quality"] != 95.0 || out["filenamePattern"] != "{goc}-{so}" {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	logo := out["watermarkLogo"].(map[string]any)
	if logo["position"] != "top-right" || logo["scale"] != 0.3 || logo["opacity"] != 0.5 {
		t.Errorf("logo = %v", logo)
	}
	if _, has := out["watermark"]; !has {
		t.Errorf("thiếu watermark: %v", out)
	}

	code, out = call(t, h, w.user, "POST", "/v1/export-recipes", `{"name":"Mặc định"}`)
	if code != 201 || out["quality"] != float64(recipe.DefaultQuality) || out["longEdge"] != 0.0 || out["filenamePattern"] != "{goc}" {
		t.Fatalf("mặc định: %d %v", code, out)
	}

	code, out = call(t, h, w.user, "GET", "/v1/export-recipes", "")
	if code != 200 || len(out["recipes"].([]any)) != 2 {
		t.Fatalf("list: %d %v", code, out)
	}
	code, out = call(t, h, w.user, "PUT", "/v1/export-recipes/"+id, `{"name":"Bản in mới","quality":80,"filenamePattern":"{ten}-{so}"}`)
	if code != 200 || out["name"] != "Bản in mới" || out["quality"] != 80.0 || out["watermarkLogo"] != nil {
		t.Fatalf("update: %d %v", code, out)
	}
	code, out = call(t, h, w.user, "GET", "/v1/export-recipes", "")
	if code != 200 || len(out["recipes"].([]any)) != 2 {
		t.Fatalf("list sau update: %d %v", code, out)
	}
	if code, _ := callRaw(t, h, w.user, "DELETE", "/v1/export-recipes/"+id); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	if code, out = call(t, h, w.user, "GET", "/v1/export-recipes", ""); code != 200 || len(out["recipes"].([]any)) != 1 {
		t.Fatalf("list sau delete: %d %v", code, out)
	}

	// Validation nghiêm như preset.
	for name, body := range map[string]string{
		"tên rỗng":        `{"name":"   "}`,
		"longEdge 0":      `{"name":"a","longEdge":0}`,
		"longEdge lớn":    `{"name":"a","longEdge":99999}`,
		"quality 0":       `{"name":"a","quality":0}`,
		"quality 101":     `{"name":"a","quality":101}`,
		"chữ ngoài font":  `{"name":"a","watermark":"📷"}`,
		"mẫu đường dẫn":   `{"name":"a","filenamePattern":"../x"}`,
		"mẫu ký tự cấm":   `{"name":"a","filenamePattern":"a?b"}`,
		"placeholder lạ":  `{"name":"a","filenamePattern":"{tacgia}"}`,
		"logo vị trí sai": `{"name":"a","watermarkLogo":{"position":"giữa"}}`,
		"trường lạ":       `{"name":"a","x":1}`,
	} {
		if code, out := call(t, h, w.user, "POST", "/v1/export-recipes", body); code != 400 || out["code"] != "invalid_input" {
			t.Errorf("%s: %d %v", name, code, out)
		}
	}

	// Cách ly người dùng: sửa/xoá của người khác trả 404, danh sách rỗng.
	other := ids.New()
	if code, out := call(t, h, other, "PUT", "/v1/export-recipes/"+id, `{"name":"cướp"}`); code != 404 || out["code"] != "not_found" {
		t.Errorf("sửa của người khác: %d %v", code, out)
	}
	if code, _ := callRaw(t, h, other, "DELETE", "/v1/export-recipes/"+id); code != 404 {
		t.Errorf("xoá của người khác: %d", code)
	}
	if _, out := call(t, h, other, "GET", "/v1/export-recipes", ""); len(out["recipes"].([]any)) != 0 {
		t.Errorf("người khác thấy danh sách: %v", out)
	}
	for _, bad := range []string{"abc", ids.New()} {
		if code, _ := call(t, h, w.user, "PUT", "/v1/export-recipes/"+bad, `{"name":"x"}`); code != 404 {
			t.Errorf("PUT id %q: %d", bad, code)
		}
		if code, _ := callRaw(t, h, w.user, "DELETE", "/v1/export-recipes/"+bad); code != 404 {
			t.Errorf("DELETE id %q: %d", bad, code)
		}
	}
	if code, _ := callRaw(t, h, w.user, "PUT", "/v1/export-recipes/"); code != 404 {
		t.Errorf("PUT id rỗng: %d", code)
	}

	// Giới hạn 20 công thức mỗi người.
	for i := 0; i < recipe.MaxPerUser+2; i++ {
		code, out := call(t, h, w.user, "POST", "/v1/export-recipes", `{"name":"Thêm"}`)
		if i < recipe.MaxPerUser-1 && code != 201 {
			t.Fatalf("lần %d: %d %v", i, code, out)
		}
		if i == recipe.MaxPerUser-1 && (code != 409 || out["code"] != "conflict") {
			t.Fatalf("vượt giới hạn: %d %v", code, out)
		}
	}
	// Người khác vẫn tạo được.
	if code, _ := call(t, h, other, "POST", "/v1/export-recipes", `{"name":"Của họ"}`); code != 201 {
		t.Errorf("người khác bị chặn: %d", code)
	}

	// Chưa bật tính năng.
	off := w.recipeMux(nil)
	if code, out := call(t, off, w.user, "GET", "/v1/export-recipes", ""); code != 501 || out["code"] != "not_configured" {
		t.Errorf("chưa bật: %d %v", code, out)
	}
}

func TestRecipeRunAndZip(t *testing.T) {
	w := newWorld()
	recipes := recipe.NewMemRepo()
	h := w.recipeMux(recipes)
	ctx := context.Background()

	// Ba ảnh: hai ảnh trùng tên gốc, một ảnh chưa có file nguồn.
	t0 := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	w.add(t, Image{Filename: "DSC_0001.NEF", CapturedAt: t0, SessionName: "Đám cưới"})
	w.add(t, Image{Filename: "DSC_0001.NEF", CapturedAt: t0.Add(time.Second), SessionName: "Đám cưới"})
	w.add(t, Image{Filename: "DSC_0002.NEF", CapturedAt: t0.Add(2 * time.Second), SessionName: "Đám cưới"})
	c := w.add(t, Image{Filename: "chua-tai.NEF", CapturedAt: t0.Add(2 * time.Second), SessionName: "Đám cưới", Rating: 5, Flagged: true,
		Assets: map[protocol.AssetTier]string{}})
	// Ảnh đã loại không bị đếm vào skipped.
	w.add(t, Image{Filename: "bo.NEF", CapturedAt: t0.Add(3 * time.Second), Rejected: true})

	r1, err := recipe.NewService(recipes, nil).Create(ctx, w.user, recipe.Draft{Name: "Bản in", LongEdge: ptrInt(1200), Quality: ptrInt(95), Watermark: "© Studio", FilenamePattern: "{goc}"})
	if err != nil {
		t.Fatal(err)
	}
	// Tên trùng sau khi hạ chữ thường → thư mục thứ hai nhận " (2)".
	r2, err := recipe.NewService(recipes, nil).Create(ctx, w.user, recipe.Draft{Name: "bản in", LongEdge: ptrInt(800), Quality: ptrInt(80), FilenamePattern: "{goc}"})
	if err != nil {
		t.Fatal(err)
	}
	r3, err := recipe.NewService(recipes, nil).Create(ctx, w.user, recipe.Draft{Name: "Gửi khách", FilenamePattern: "{ten}-{so}"})
	if err != nil {
		t.Fatal(err)
	}
	wake := 0
	if code, out := call(t, h, w.user, "POST", "/v1/sessions/"+w.sess+"/export-recipes",
		`{"recipeIds":["`+r1.ID+`","`+r2.ID+`","`+r3.ID+`","`+r1.ID+`"]}`); code != 202 {
		t.Fatalf("run: %d %v", code, out)
	} else if out["count"] != 9.0 || out["skipped"] != 1.0 || out["runId"] == "" {
		t.Fatalf("run đếm sai: %v", out)
	}
	_ = wake

	// Đọc lại các việc: payload chụp đúng công thức, thư mục không trùng, tên file đúng mẫu.
	runs, err := w.repo.RunJobs(ctx, w.user, runIDOf(t, w, h))
	if err != nil || len(runs) != 9 {
		t.Fatalf("RunJobs = %d, %v", len(runs), err)
	}
	folders := map[string]string{}
	for _, j := range runs {
		folders[j.Payload.RecipeID] = j.Payload.Folder
		if j.Payload.RunID == "" || j.Payload.OutputName == "" || !strings.HasSuffix(j.Payload.OutputName, ".jpg") {
			t.Errorf("payload thiếu trường: %+v", j.Payload)
		}
	}
	if folders[r1.ID] != "Bản in" || folders[r2.ID] != "bản in (2)" || folders[r3.ID] != "Gửi khách" {
		t.Errorf("thư mục = %v", folders)
	}
	for _, j := range runs {
		switch j.Payload.RecipeID {
		case r1.ID:
			if j.Payload.LongEdge != 1200 || j.Payload.Quality != 95 || j.Payload.Watermark != "© Studio" {
				t.Errorf("r1 snapshot sai: %+v", j.Payload)
			}
		case r2.ID:
			if j.Payload.LongEdge != 800 || j.Payload.Quality != 80 {
				t.Errorf("r2 snapshot sai: %+v", j.Payload)
			}
		case r3.ID:
			if !strings.HasPrefix(j.Payload.OutputName, "dam-cuoi-000") {
				t.Errorf("tên theo mẫu sai: %q", j.Payload.OutputName)
			}
		}
	}

	// ZIP khi còn việc chưa xong → 409.
	if code, out := call(t, h, w.user, "GET", "/v1/export-runs/"+runIDOf(t, w, h)+"/zip", ""); code != 409 || out["code"] != "conflict" {
		t.Fatalf("ZIP chưa xong: %d %v", code, out)
	}

	// Kết thúc mọi việc như worker: mỗi bản một khoá lưu khác nhau.
	runID := runIDOf(t, w, h)
	byFolder := map[string]int{}
	jpegData := encodeJPEG(t, solid(32, 24, color.RGBA{180, 60, 30, 255}))
	for {
		j, ok, err := w.repo.Claim(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			break
		}
		key := j.Payload.Folder + "/" + j.ID + ".jpg"
		w.mu.Lock()
		w.files[key] = jpegData
		w.mu.Unlock()
		res, _ := json.Marshal(Result{Tier: protocol.TierExport, Width: 32, Height: 24,
			ByteSize: int64(len(jpegData)), SourceTier: protocol.TierPreview, StorageKey: key})
		if err := w.repo.Complete(ctx, j, res); err != nil {
			t.Fatal(err)
		}
		byFolder[j.Payload.Folder]++
	}

	code, zipData := callRaw(t, h, w.user, "GET", "/v1/export-runs/"+runID+"/zip")
	if code != 200 {
		t.Fatalf("ZIP: %d %s", code, zipData)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
	if err != nil {
		t.Fatalf("ZIP hỏng: %v", err)
	}
	names := map[string]bool{}
	seen := map[string]bool{}
	for _, f := range zr.File {
		if seen[strings.ToLower(f.Name)] {
			t.Errorf("trùng tên trong ZIP: %q", f.Name)
		}
		seen[strings.ToLower(f.Name)] = true
		names[f.Name] = true
	}
	for _, want := range []string{
		"Bản in/DSC_0001.jpg",
		"Bản in/DSC_0001-2.jpg",
		"Bản in/DSC_0002.jpg",
		"bản in (2)/DSC_0001.jpg",
		"bản in (2)/DSC_0001-2.jpg",
		"bản in (2)/DSC_0002.jpg",
		"Gửi khách/dam-cuoi-0001.jpg",
		"Gửi khách/dam-cuoi-0002.jpg",
		"Gửi khách/dam-cuoi-0003.jpg",
	} {
		if !names[want] {
			t.Errorf("ZIP thiếu %q; có: %v", want, keys(names))
		}
	}
	if len(names) != 9 {
		t.Errorf("ZIP có %d mục, muốn 9", len(names))
	}
	// Nội dung giải nén đúng là JPEG.
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		rc.Close()
		if !bytes.Equal(buf.Bytes(), jpegData) {
			t.Errorf("%s: nội dung sai", f.Name)
		}
	}

	// Người khác không tải được ZIP, không xem được lượt xuất; dùng công thức
	// của người khác cũng 404.
	other := ids.New()
	if code, _ := call(t, h, other, "GET", "/v1/export-runs/"+runID+"/zip", ""); code != 404 {
		t.Errorf("ZIP người khác: %d", code)
	}
	if code, _ := call(t, h, w.user, "GET", "/v1/export-runs/"+ids.New()+"/zip", ""); code != 404 {
		t.Errorf("ZIP không có: %d", code)
	}
	if code, _ := call(t, h, w.user, "GET", "/v1/export-runs/abc/zip", ""); code != 404 {
		t.Errorf("ZIP id rác: %d", code)
	}
	if code, _ := call(t, h, other, "POST", "/v1/sessions/"+w.sess+"/export-recipes",
		`{"recipeIds":["`+r1.ID+`"]}`); code != 404 {
		t.Errorf("dùng công thức người khác: %d", code)
	}

	// Một ảnh: xuất theo công thức, chụp lại chỉnh sửa và không đụng asset thường.
	editImage := w.add(t, Image{Filename: "mot.NEF", CapturedAt: t0, SessionName: "Đám cưới",
		PresetID: "p1", Overrides: map[string]any{"exposure": 1.0}})
	if code, out := call(t, h, w.user, "POST", "/v1/images/"+editImage.ID+"/export-recipes",
		`{"recipeIds":["`+r1.ID+`"]}`); code != 202 || out["count"] != 1.0 {
		t.Fatalf("run một ảnh: %d %v", code, out)
	} else if out["runId"] == "" {
		t.Fatalf("thiếu runId: %v", out)
	}
	imgJobs, _ := w.repo.RunJobs(ctx, w.user, lastRunID(t, w, h))
	if len(imgJobs) != 1 || imgJobs[0].ImageID != editImage.ID || imgJobs[0].Payload.PresetID != "p1" ||
		imgJobs[0].Payload.Overrides["exposure"] != 1.0 || imgJobs[0].Payload.RunID == "" {
		t.Errorf("job một ảnh sai: %+v", imgJobs)
	}
	if len(w.stored) != 0 {
		t.Errorf("bản công thức không được ghi đè asset ảnh: %+v", w.stored)
	}

	// Giới hạn: ảnh không có nguồn trả 409; thiếu recipeIds trả 400; quá số công thức trả 400.
	if code, _ := call(t, h, w.user, "POST", "/v1/images/"+c.ID+"/export-recipes", `{"recipeIds":["`+r1.ID+`"]}`); code != 409 {
		t.Errorf("ảnh không có nguồn: %d", code)
	}
	if code, _ := call(t, h, w.user, "POST", "/v1/sessions/"+w.sess+"/export-recipes", `{"recipeIds":[]}`); code != 400 {
		t.Errorf("rỗng: %d", code)
	}
	if code, _ := call(t, h, w.user, "POST", "/v1/sessions/"+w.sess+"/export-recipes", `{"recipeIds":["x"],"minRating":6}`); code != 400 {
		t.Errorf("minRating 6: %d", code)
	}
	var many []string
	for i := 0; i < maxRecipesPerRun+1; i++ {
		id := ids.New()
		if err := recipes.Create(ctx, recipe.Recipe{ID: id, UserID: w.user, Name: "R", Quality: 90, FilenamePattern: "{goc}",
			CreatedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute)}, 100); err != nil {
			t.Fatal(err)
		}
		many = append(many, `"`+id+`"`)
	}
	if code, _ := call(t, h, w.user, "POST", "/v1/sessions/"+w.sess+"/export-recipes", `{"recipeIds":[`+strings.Join(many, ",")+`]}`); code != 400 {
		t.Errorf("quá %d công thức: %d", maxRecipesPerRun, code)
	}
}

// runIDOf lấy runId của lượt xuất mới nhất trong MemRepo của world.
func runIDOf(t *testing.T, w *world, _ http.Handler) string {
	t.Helper()
	w.repo.mu.Lock()
	defer w.repo.mu.Unlock()
	for i := len(w.repo.jobs) - 1; i >= 0; i-- {
		if id := w.repo.jobs[i].Payload.RunID; id != "" {
			return id
		}
	}
	t.Fatal("không có lượt xuất nào")
	return ""
}

func lastRunID(t *testing.T, w *world, h http.Handler) string {
	t.Helper()
	return runIDOf(t, w, h)
}

func callRaw(t *testing.T, h http.Handler, user, method, path string) (int, []byte) {
	t.Helper()
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("X-User", user)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Code, rec.Body.Bytes()
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func ptrInt(v int) *int { return &v }
