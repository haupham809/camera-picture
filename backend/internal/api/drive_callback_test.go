package api

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestDriveCallbackReturnsToApp(t *testing.T) {
	code, state := `4/0A"><script>x</script>&b`, "st-1_2"
	rec := do(t, newTestServer(), "GET", "/v1/storage/drive/callback?"+url.Values{
		"code": {code}, "state": {state}, "scope": {"https://www.googleapis.com/auth/drive.file"},
	}.Encode(), nil)
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, "<script") {
		t.Fatalf("%d %s", rec.Code, body)
	}
	m := regexp.MustCompile(`<a href="([^"]+)"`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("không có link về app: %s", body)
	}
	u, err := url.Parse(html.UnescapeString(m[1]))
	if err != nil {
		t.Fatal(err)
	}
	if q := u.Query(); u.Scheme != "hfoto" || u.Host != "drive" ||
		q.Get("code") != code || q.Get("state") != state || len(q) != 2 {
		t.Errorf("link về app sai: %s", u)
	}
	if !strings.Contains(html.UnescapeString(body), `content="0;url=hfoto://drive?`) {
		t.Errorf("không tự chuyển về app: %s", body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" ||
		!strings.HasPrefix(rec.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Errorf("thiếu header bảo vệ mã uỷ quyền: %v", rec.Header())
	}
}

func TestDriveCallbackPassesDenial(t *testing.T) {
	rec := do(t, newTestServer(), "GET", "/v1/storage/drive/callback?error=access_denied&state=s", nil)
	if body := html.UnescapeString(rec.Body.String()); !strings.Contains(body, "hfoto://drive?error=access_denied&state=s") {
		t.Errorf("app không biết người dùng đã từ chối: %s", body)
	}
}
