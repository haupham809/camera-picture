package export

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
)

type userKey struct{}

func (w *world) mux(repo Repo, wake func()) *http.ServeMux {
	mux := http.NewServeMux()
	NewHandler(Deps{
		Repo: repo, Lookup: w, Wake: wake, Log: quiet,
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

func call(t *testing.T, h http.Handler, user, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-User", user)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s %s: %v: %s", method, path, err, rec.Body)
	}
	return rec.Code, out
}

func TestExportImageHTTP(t *testing.T) {
	w := newWorld()
	woke := 0
	h := w.mux(w.repo, func() { woke++ })
	im := w.add(t, Image{PresetID: "p", Overrides: map[string]any{"exposure": 1.0}})
	path := "/v1/images/" + im.ID + "/export"

	code, out := call(t, h, w.user, "POST", path, `{"longEdge":2048,"quality":80}`)
	if code != 202 || out["status"] != "queued" || woke != 1 {
		t.Fatalf("%d %v woke=%d", code, out, woke)
	}
	id, _ := out["jobId"].(string)
	j, err := w.repo.Get(context.Background(), w.user, id)
	if err != nil || j.Payload.LongEdge != 2048 || j.Payload.Quality != 80 || j.Payload.PresetID != "p" || j.Payload.Overrides["exposure"] != 1.0 {
		t.Fatalf("payload phải chụp lại chỉnh sửa lúc bấm: %+v %v", j, err)
	}
	// Body rỗng dùng mặc định.
	code, out = call(t, h, w.user, "POST", path, "")
	if j, _ := w.repo.Get(context.Background(), w.user, out["jobId"].(string)); code != 202 || j.Payload.Quality != defaultQuality || j.Payload.LongEdge != 0 {
		t.Fatalf("%d %+v", code, j)
	}

	code, out = call(t, h, w.user, "GET", "/v1/jobs/"+id, "")
	if code != 200 || out["id"] != id || out["kind"] != "export" || out["imageId"] != im.ID || out["status"] != "queued" {
		t.Fatalf("%d %v", code, out)
	}
	if _, has := out["result"]; has {
		t.Error("chưa xong thì không có result")
	}
	claimed, _, _ := w.repo.Claim(context.Background())
	_ = w.repo.Complete(context.Background(), claimed, json.RawMessage(`{"width":5}`))
	if _, out = call(t, h, w.user, "GET", "/v1/jobs/"+id, ""); out["status"] != "done" || out["result"].(map[string]any)["width"] != 5.0 {
		t.Fatalf("%v", out)
	}

	onCard := w.add(t, Image{Assets: map[protocol.AssetTier]string{}})
	rawOnly := w.add(t, Image{IsRaw: true, Format: protocol.FormatNEF,
		Assets: map[protocol.AssetTier]string{protocol.TierOriginal: "nef"}})
	if code, out := call(t, h, w.user, "POST", "/v1/images/"+rawOnly.ID+"/export", ""); code != 202 {
		t.Errorf("ảnh chỉ có RAW phải được nhận: %d %v", code, out)
	}
	heif := w.add(t, Image{Format: protocol.FormatHEIF,
		Assets: map[protocol.AssetTier]string{protocol.TierOriginal: "heif"}})
	if code, out := call(t, h, w.user, "POST", "/v1/images/"+heif.ID+"/export", ""); code != 409 || !strings.Contains(out["message"].(string), "HEIF") {
		t.Errorf("HEIF: %d %v", code, out)
	}
	stranger := ids.New()
	for name, c := range map[string]struct {
		user, method, path, body string
		status                   int
		code                     string
	}{
		"ảnh của người khác":   {stranger, "POST", path, "", 404, "not_found"},
		"việc của người khác":  {stranger, "GET", "/v1/jobs/" + id, "", 404, "not_found"},
		"ảnh không tồn tại":    {w.user, "POST", "/v1/images/" + ids.New() + "/export", "", 404, "not_found"},
		"id rác":               {w.user, "GET", "/v1/jobs/abc", "", 404, "not_found"},
		"longEdge âm":          {w.user, "POST", path, `{"longEdge":-1}`, 400, "invalid_input"},
		"longEdge 0":           {w.user, "POST", path, `{"longEdge":0}`, 400, "invalid_input"},
		"quality quá lớn":      {w.user, "POST", path, `{"quality":101}`, 400, "invalid_input"},
		"trường lạ":            {w.user, "POST", path, `{"x":1}`, 400, "invalid_input"},
		"thừa dữ liệu":         {w.user, "POST", path, `{} {}`, 400, "invalid_input"},
		"body quá lớn":         {w.user, "POST", path, `{"quality":` + strings.Repeat(" ", maxBodyBytes) + `9}`, 400, "invalid_input"},
		"ảnh còn trên thẻ nhớ": {w.user, "POST", "/v1/images/" + onCard.ID + "/export", "", 409, "conflict"},
		"chưa đăng nhập":       {"", "POST", path, "", 401, "unauthorized"},
	} {
		if status, out := call(t, h, c.user, c.method, c.path, c.body); status != c.status || out["code"] != c.code {
			t.Errorf("%s: %d %v", name, status, out)
		}
	}

	if status, out := call(t, w.mux(nil, nil), w.user, "POST", path, ""); status != 501 || out["code"] != "not_configured" {
		t.Errorf("chưa bật: %d %v", status, out)
	}
}

func TestExportSessionHTTP(t *testing.T) {
	w := newWorld()
	h := w.mux(w.repo, nil)
	path := "/v1/sessions/" + w.sess + "/export"

	code, out := call(t, h, w.user, "POST", path, "")
	if ids, ok := out["jobIds"].([]any); code != 202 || !ok || len(ids) != 0 {
		t.Fatalf("buổi rỗng phải trả []: %d %v", code, out)
	}

	plain := w.add(t, Image{Rating: 1})
	four := w.add(t, Image{Rating: 4})
	flagged := w.add(t, Image{Rating: 5, Flagged: true})
	w.add(t, Image{Rating: 5, Flagged: true, Rejected: true})
	w.add(t, Image{Rating: 5, Flagged: true, Assets: map[protocol.AssetTier]string{}}) // còn trên thẻ

	for _, c := range []struct {
		body    string
		want    []string
		skipped float64
	}{
		{`{"quality":71}`, []string{plain.ID, four.ID, flagged.ID}, 1},
		{`{"minRating":4,"quality":72}`, []string{four.ID, flagged.ID}, 1},
		{`{"flaggedOnly":true,"longEdge":1000}`, []string{flagged.ID}, 1},
	} {
		code, out := call(t, h, w.user, "POST", path, c.body)
		if code != 202 || out["count"] != float64(len(c.want)) || out["skipped"] != c.skipped {
			t.Fatalf("%s: %d %v", c.body, code, out)
		}
		var got []string
		for _, id := range out["jobIds"].([]any) {
			j, err := w.repo.Get(context.Background(), w.user, id.(string))
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, j.ImageID)
		}
		slices.Sort(got)
		slices.Sort(c.want)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, cần %v", c.body, got, c.want)
		}
	}

	if code, _ := call(t, h, w.user, "POST", path, `{"minRating":6}`); code != 400 {
		t.Errorf("minRating 6: %d", code)
	}
	if code, _ := call(t, h, ids.New(), "POST", path, ""); code != 404 {
		t.Errorf("buổi của người khác: %d", code)
	}
}

func TestWatermarkOption(t *testing.T) {
	var o options
	o.Watermark = " © Ảnh Việt "
	if err := o.validate(); err != nil {
		t.Fatal(err)
	}
	if p := o.payload(Image{}); p.Watermark != "© Ảnh Việt" || !p.Changes() {
		t.Errorf("payload = %+v", p)
	}
	o.Watermark = "📷"
	if err := o.validate(); err == nil {
		t.Error("ký tự phông không có phải bị từ chối trước khi xếp hàng")
	}
	if (Payload{Quality: 90}).Changes() || (Payload{PresetID: "x", Overrides: map[string]any{"amount": 0.0}}).Changes() {
		t.Error("không có gì để áp mà báo là có")
	}
}
