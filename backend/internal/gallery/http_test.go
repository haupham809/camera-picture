package gallery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/notify"
	"github.com/hauph/camera/backend/internal/protocol"
)

const storageOrigin = "https://anh.storage.test"

type ctxKey struct{}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

type env struct {
	fixture
	t     *testing.T
	srv   *httptest.Server
	clock *clock
	logs  *bytes.Buffer
	owner string
	sess  string

	mu   sync.Mutex
	ip   string
	urls []string // "ownerID imageID tier" mỗi lần DownloadURL được gọi
	dl   func(tier protocol.AssetTier) (string, error)
	// render nil nghĩa là "ảnh này không có gì để áp".
	render func(RenderRequest) ([]byte, error)
	// renderCtx chạy ngoài khoá, cho test cần nhiều lượt dựng cùng lúc.
	renderCtx func(context.Context, RenderRequest) ([]byte, error)
	open      func() (io.ReadCloser, error)
	opens     int
	h         *Handler
	fetch     func() ([]byte, error)
	printFn   func(PrintRequest) ([]byte, error)

	// Tuỳ chọn cho test thông báo email.
	notifier   *notify.Notifier
	ownerEmail func(context.Context, string) string
}

// newEnv dựng server HTTP thật. Danh tính chủ album lấy từ header X-User: việc xác
// thực là của internal/api, ở đây chỉ cần biết route nào đi qua RequireAuth.
func newEnv(t *testing.T, f fixture) *env {
	t.Helper()
	return newEnvWithKey(t, f, testReceiptKey)
}

func newEnvWithKey(t *testing.T, f fixture, receiptKey []byte) *env {
	t.Helper()
	return newEnvWithKeys(t, f, receiptKey, nil)
}

func newEnvWithKeys(t *testing.T, f fixture, receiptKey []byte, oldKeys [][]byte) *env {
	t.Helper()
	return newEnvWithOptions(t, f, receiptKey, oldKeys, nil)
}

// newEnvWithOptions dựng env; tweak chạy trước khi tạo Handler để bật thêm tuỳ chọn.
func newEnvWithOptions(t *testing.T, f fixture, receiptKey []byte, oldKeys [][]byte, tweak func(*env)) *env {
	t.Helper()
	e := &env{fixture: f, t: t, clock: &clock{t: t0}, logs: &bytes.Buffer{}, ip: "203.0.113.1", ownerEmail: func(context.Context, string) string { return "" }}
	e.owner = f.user(t)
	e.sess = f.session(t, e.owner)
	mux := http.NewServeMux()
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	if tweak != nil {
		tweak(e)
	}
	h, err := New(Deps{
		Repo: f.repo(),
		DownloadURL: func(_ context.Context, ownerID, imageID string, tier protocol.AssetTier) (string, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.urls = append(e.urls, ownerID+" "+imageID+" "+string(tier))
			if e.dl != nil {
				return e.dl(tier)
			}
			return storageOrigin + "/obj?sig=1", nil
		},
		Open: func(_ context.Context, _, imageID string, tier protocol.AssetTier) (io.ReadCloser, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.opens++
			if e.open != nil {
				return e.open()
			}
			return io.NopCloser(bytes.NewReader(jpegOf("gốc " + imageID + " " + string(tier)))), nil
		},
		Fetch: func(context.Context, string, string, protocol.AssetTier) ([]byte, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			return e.fetch()
		},
		Print: func(_ context.Context, req PrintRequest) ([]byte, error) {
			e.mu.Lock()
			fn := e.printFn
			e.mu.Unlock()
			if fn == nil {
				return nil, errors.New("chưa nối đường dựng ảnh in")
			}
			return fn(req)
		},
		Render: func(ctx context.Context, req RenderRequest) ([]byte, error) {
			if e.renderCtx != nil {
				return e.renderCtx(ctx, req)
			}
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.render == nil {
				return nil, nil
			}
			return e.render(req)
		},
		PublicBaseURL:  e.srv.URL,
		ImageOrigins:   []string{storageOrigin},
		ReceiptKey:     receiptKey,
		ReceiptOldKeys: oldKeys,
		ClientIP:       func(*http.Request) string { e.mu.Lock(); defer e.mu.Unlock(); return e.ip },
		Now:            e.clock.now,
		RequireAuth: func(next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				uid := r.Header.Get("X-User")
				if uid == "" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, uid)))
			}
		},
		UserID: func(ctx context.Context) (string, bool) { v, ok := ctx.Value(ctxKey{}).(string); return v, ok },
		Log:    slog.New(slog.NewTextHandler(e.logs, nil)),
		Notify: e.notifier, OwnerEmail: e.ownerEmail,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.svc.cost = bcrypt.MinCost
	e.h = h
	h.Register(mux)
	return e
}

type client struct {
	e    *env
	http *http.Client
	user string
}

func (e *env) guest() *client {
	jar, _ := cookiejar.New(nil)
	return &client{e: e, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}}
}

func (e *env) as(user string) *client { c := e.guest(); c.user = user; return c }

type result struct {
	status int
	header http.Header
	body   string
}

func (r result) into(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.body), v); err != nil {
		t.Fatalf("JSON %q: %v", r.body, err)
	}
}

func (r result) code(t *testing.T) string {
	t.Helper()
	var e protocol.ErrorResponse
	r.into(t, &e)
	return e.Code
}

func (c *client) do(method, path, body string, hdr ...string) result {
	c.e.t.Helper()
	if !strings.HasPrefix(path, "http") {
		path = c.e.srv.URL + path
	}
	req, err := http.NewRequest(method, path, strings.NewReader(body))
	if err != nil {
		c.e.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.user != "" {
		req.Header.Set("X-User", c.user)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := c.http.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return result{res.StatusCode, res.Header, string(b)}
}

func (c *client) want(status int, method, path, body string, hdr ...string) result {
	c.e.t.Helper()
	r := c.do(method, path, body, hdr...)
	if r.status != status {
		c.e.t.Fatalf("%s %s = %d %s, muốn %d", method, path, r.status, r.body, status)
	}
	return r
}

func (e *env) share(body string) createResponse {
	e.t.Helper()
	var out createResponse
	e.as(e.owner).want(201, "POST", "/v1/sessions/"+e.sess+"/shares", body).into(e.t, &out)
	return out
}

func TestShareLifecycle(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{name: "BI_MAT.NEF"})
		owner := e.as(e.owner)

		sh := e.share("") // body rỗng = mặc định
		if !sh.ExpiresAt.Equal(t0.Add(30 * 24 * time.Hour)) {
			t.Errorf("hạn mặc định: %v", sh.ExpiresAt)
		}
		if sh.URL != e.srv.URL+"/g/"+sh.Token || !validToken(sh.Token) {
			t.Errorf("url %q token %q", sh.URL, sh.Token)
		}

		g := e.guest()
		var info struct {
			Locked            bool
			Total, Favourites int
		}
		g.want(200, "GET", sh.URL+"/info", "").into(t, &info)
		if info.Locked || info.Total != 1 || info.Favourites != 0 {
			t.Errorf("info: %+v", info)
		}
		page := g.want(200, "GET", sh.URL+"/photos", "")
		for _, secret := range []string{"BI_MAT", "secret-key", "example.test", e.owner, e.sess} {
			if strings.Contains(page.body, secret) {
				t.Errorf("lộ %q ra cho khách: %s", secret, page.body)
			}
		}
		base := sh.URL + "/photos/" + img
		g.want(204, "PUT", base+"/favourite", "")
		g.want(204, "PUT", base+"/favourite", "")
		g2 := e.guest()
		g2.want(200, "GET", sh.URL+"/info", "")
		g2.want(204, "PUT", base+"/favourite", "")
		text := `<script>alert(1)</script> & "đẹp"`
		body, _ := json.Marshal(map[string]string{"author": " Lan ", "text": text})
		g.want(201, "POST", base+"/comments", string(body))
		if r := g2.want(200, "GET", base+"/comments", ""); strings.Contains(r.body, "<script") {
			t.Errorf("nhận xét chưa được mã hoá trong JSON: %s", r.body)
		}

		r := owner.want(200, "GET", "/v1/shares/"+sh.ID+"/feedback", "")
		var fb struct {
			Favourites []struct {
				ImageID string
				Count   int
			}
			Comments []commentPayload
		}
		r.into(t, &fb)
		if len(fb.Favourites) != 1 || fb.Favourites[0].ImageID != img || fb.Favourites[0].Count != 2 {
			t.Errorf("yêu thích: %s", r.body)
		}
		if len(fb.Comments) != 1 || fb.Comments[0] != (commentPayload{img, "Lan", text, t0}) {
			t.Errorf("nhận xét: %s", r.body)
		}

		list := owner.want(200, "GET", "/v1/sessions/"+e.sess+"/shares", "")
		if strings.Contains(list.body, sh.Token) || strings.Contains(list.body, "oken") {
			t.Errorf("token xuất hiện lại sau khi tạo: %s", list.body)
		}
		if !strings.Contains(list.body, `"active":true`) || !strings.Contains(list.body, `"photoCount":1,"favouriteCount":1,"commentCount":1`) {
			t.Errorf("danh sách: %s", list.body)
		}

		owner.want(204, "DELETE", "/v1/shares/"+sh.ID, "")
		g.want(404, "GET", sh.URL+"/photos", "")
		owner.want(200, "GET", "/v1/shares/"+sh.ID+"/feedback", "") // phản hồi còn đọc được
		if e.logs.Len() > 0 {
			t.Errorf("log lỗi bất ngờ: %s", e.logs)
		}
	})
}

func TestOwnerRoutesAreProtected(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		sh := e.share("{}")
		stranger := e.as(f.user(t))
		for _, rt := range [][2]string{
			{"POST", "/v1/sessions/" + e.sess + "/shares"}, {"GET", "/v1/sessions/" + e.sess + "/shares"},
			{"DELETE", "/v1/shares/" + sh.ID}, {"GET", "/v1/shares/" + sh.ID + "/feedback"},
			{"GET", "/v1/shares/" + sh.ID + "/insights"},
			{"POST", "/v1/sessions/rac/shares"}, {"DELETE", "/v1/shares/rac"},
		} {
			e.guest().want(401, rt[0], rt[1], "")
			if c := stranger.want(404, rt[0], rt[1], "").code(t); c != "not_found" {
				t.Errorf("%v: mã %q", rt, c)
			}
		}
		e.guest().want(200, "GET", sh.URL+"/info", "")
	})
}

func TestCreateValidation(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		for _, body := range []string{
			`{"expiresInDays":0}`, `{"expiresInDays":-1}`, `{"expiresInDays":366}`, `{"minRating":6}`, `{"minRating":-1}`,
			`{"password":"ngan"}`, `{"password":"` + strings.Repeat("a", 73) + `"}`, `{"title":"` + strings.Repeat("ă", 121) + `"}`,
			`{"title":"a\u0000b"}`, `{"la":1}`, `{} {}`, `{`, `{"title":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
		} {
			if c := e.as(e.owner).want(400, "POST", "/v1/sessions/"+e.sess+"/shares", body).code(t); c != "invalid_input" {
				t.Errorf("%.40s: mã %q", body, c)
			}
		}
		if sh := e.share(`{"expiresInDays":365,"title":"` + strings.Repeat("ă", 120) + `"}`); !sh.ExpiresAt.Equal(t0.AddDate(0, 0, 365)) {
			t.Errorf("hạn: %v", sh.ExpiresAt)
		}
	})
}

// Ai không có link hợp lệ phải KHÔNG phân biệt được sai, hết hạn hay thu hồi — kể
// cả qua header.
func TestUniform404(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		revoked, expired := e.share(`{"password":"mat-khau-dai"}`), e.share(`{"expiresInDays":1}`)
		alive := e.share("")
		e.as(e.owner).want(204, "DELETE", "/v1/shares/"+revoked.ID, "")
		e.clock.add(24 * time.Hour)
		e.guest().want(200, "GET", alive.URL, "")

		wrong, _ := newToken()
		for _, rt := range []struct{ method, path, body, accept string }{
			{"GET", "", "", "text/html"}, {"GET", "", "", "*/*"}, {"GET", "/info", "", "*/*"},
			{"GET", "/photos", "", "*/*"}, {"GET", "/live", "", "*/*"}, {"POST", "/unlock", `{"password":"mat-khau-dai"}`, "*/*"},
			{"GET", "/photos/" + img + "/image/thumb", "", "image/*"},
			{"GET", "/branding/logo", "", "image/*"}, {"GET", "/branding/cover", "", "image/*"},
			{"GET", "/download", "", "text/html"}, {"GET", "/photos/" + img + "/download", "", "*/*"},
			{"PUT", "/photos/" + img + "/favourite", "", "*/*"}, {"GET", "/photos/" + img + "/comments", "", "*/*"},
			{"POST", "/photos/" + img + "/comments", `{"text":"x"}`, "*/*"}, {"GET", "/khong-co", "", "*/*"},
			{"POST", "/insights", `{"events":[{"imageId":"` + img + `","dwellMs":100}]}`, "*/*"},
			{"POST", "/presence", `{"viewer":"khach-mot","imageId":""}`, "*/*"},
			{"POST", "/receipt", `{"name":"Lan","note":"","signaturePngBase64":"x"}`, "*/*"},
			{"GET", "/receipt/pdf", "", "*/*"},
		} {
			var first string
			for _, tok := range []string{wrong, revoked.Token, expired.Token, "ngan", strings.Repeat("!", 43)} {
				r := e.guest().want(404, rt.method, "/g/"+tok+rt.path, rt.body, "Accept", rt.accept)
				r.header.Del("Date")
				got := fmt.Sprint(r.header, r.body)
				if first == "" {
					first = got
				} else if got != first {
					t.Errorf("%s %s: phản hồi khác nhau\n%s\n%s", rt.method, rt.path, first, got)
				}
			}
		}
	})
}

func TestPublicHeaders(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		sh := e.share("")
		for path, status := range map[string]int{
			"": 200, "/info": 200, "/photos": 200, "/live": 404, "/photos/" + img + "/image/thumb": 302, "/rac": 404, "/": 404,
		} {
			h := e.guest().want(status, "GET", sh.URL+path, "").header
			for k, want := range map[string]string{
				"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY",
			} {
				if h.Get(k) != want {
					t.Errorf("%q: %s = %q", path, k, h.Get(k))
				}
			}
			if !strings.Contains(h.Get("X-Robots-Tag"), "noindex") {
				t.Errorf("%q thiếu noindex", path)
			}
			csp := h.Get("Content-Security-Policy")
			if !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "img-src 'self' "+storageOrigin+";") ||
				strings.Contains(csp, "unsafe") {
				t.Errorf("%q: CSP %s", path, csp)
			}
		}
	})
}

// Trang phải tự chứa, và hash trong CSP phải khớp đúng nội dung được nhúng.
func TestPageIsSelfContained(t *testing.T) {
	for name, doc := range map[string]string{"index": string(pageHTML), "404": string(notFoundHTML)} {
		if m := regexp.MustCompile(`(?i)(https?:)?//[a-z0-9.-]+\.[a-z]{2,}`).FindString(strings.ReplaceAll(doc, "http://www.w3.org/2000/svg", "")); m != "" {
			t.Errorf("%s: tham chiếu ra ngoài %q", name, m)
		}
		if regexp.MustCompile(`(?i)\son[a-z]+=|\sstyle=|innerHTML =|<link|<script src`).MatchString(doc) {
			t.Errorf("%s: có thuộc tính inline hoặc file ngoài mà CSP sẽ chặn", name)
		}
		csp := pageCSP(nil)
		for _, tag := range []string{"style", "script"} {
			for _, m := range regexp.MustCompile(`(?s)<`+tag+`>(.*?)</`+tag+`>`).FindAllStringSubmatch(doc, -1) {
				if !strings.Contains(csp, cspHash(m[1])) {
					t.Errorf("%s: khối <%s> không khớp hash trong CSP", name, tag)
				}
			}
		}
	}
	if strings.Contains(strings.ToLower(appJS), "</script") || strings.Contains(strings.ToLower(appCSS), "</style") {
		t.Error("nội dung nhúng tự đóng thẻ của nó")
	}
}

func TestImageRedirect(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		full := f.photo(t, e.sess, photoSpec{})
		previewOnly := f.photo(t, e.sess, photoSpec{tiers: []protocol.AssetTier{protocol.TierPreview, protocol.TierOriginal, protocol.TierProxy}})
		rejected := f.photo(t, e.sess, photoSpec{rejected: true})
		sh := e.share("")
		g := e.guest()
		img := func(id, tier string) string { return sh.URL + "/photos/" + id + "/image/" + tier }

		if loc := g.want(302, "GET", img(full, "preview"), "").header.Get("Location"); loc != storageOrigin+"/obj?sig=1" {
			t.Errorf("Location %q", loc)
		}
		g.want(302, "GET", img(previewOnly, "thumb"), "")
		if want := []string{e.owner + " " + full + " preview", e.owner + " " + previewOnly + " preview"}; fmt.Sprint(e.urls) != fmt.Sprint(want) {
			t.Errorf("DownloadURL được gọi với %v, muốn %v", e.urls, want)
		}
		for _, tier := range []string{"original", "proxy", "export", "THUMB", "x"} {
			g.want(404, "GET", img(full, tier), "")
		}
		g.want(404, "GET", img(rejected, "thumb"), "")
		g.want(404, "GET", img("rac", "thumb"), "")
		if len(e.urls) != 2 {
			t.Errorf("đã ký URL cho ảnh không được phép: %v", e.urls)
		}

		e.dl = func(protocol.AssetTier) (string, error) { return "", ErrUnavailable }
		g.want(404, "GET", img(full, "thumb"), "")
		e.dl = func(protocol.AssetTier) (string, error) { return "", ErrNoDirectURL }
		e.fetch = func() ([]byte, error) { return []byte("jpeg"), nil }
		if r := g.want(200, "GET", img(full, "thumb"), ""); r.body != "jpeg" || r.header.Get("Content-Type") != "image/jpeg" ||
			r.header.Get("Cache-Control") != "no-store" || r.header.Get("Location") != "" {
			t.Errorf("đọc hộ: %q %v", r.body, r.header)
		}
		e.fetch = func() ([]byte, error) { return nil, ErrStorageOffline }
		if r := g.want(503, "GET", img(full, "thumb"), ""); !strings.Contains(r.body, "storage_offline") {
			t.Errorf("mất quyền đọc kho phải khác ảnh đã xoá: %s", r.body)
		}
		// Lỗi thật: chi tiết vào log, không ra khách, và log không chứa token.
		for _, dl := range []func(protocol.AssetTier) (string, error){
			func(protocol.AssetTier) (string, error) { return "", errors.New("minio hỏng: bucket-noi-bo") },
			func(protocol.AssetTier) (string, error) { return "https://la.example/x", nil },
			func(protocol.AssetTier) (string, error) { return "javascript:alert(1)", nil },
		} {
			e.dl = dl
			r := g.want(500, "GET", img(full, "thumb"), "")
			if strings.Contains(r.body, "minio") || r.header.Get("Location") != "" {
				t.Errorf("lộ chi tiết: %s", r.body)
			}
		}
		if l := e.logs.String(); !strings.Contains(l, "bucket-noi-bo") || strings.Contains(l, sh.Token) {
			t.Errorf("log sai: %s", l)
		}
	})
}

func TestPasswordGate(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		sh := e.share(`{"password":"hoa-hong-2026","title":"Bí mật"}`)
		other := e.share(`{"password":"mat-khau-khac"}`)
		g := e.guest()

		if r := g.want(200, "GET", sh.URL+"/info", ""); r.body != "{\"locked\":true}\n" {
			t.Errorf("info khi khoá: %s", r.body)
		}
		locked := [][3]string{
			{"GET", "/photos"}, {"GET", "/live"}, {"GET", "/photos/" + img + "/image/thumb"}, {"PUT", "/photos/" + img + "/favourite"},
			{"DELETE", "/photos/" + img + "/favourite"}, {"GET", "/photos/" + img + "/comments"},
			{"GET", "/branding/logo"}, {"GET", "/branding/cover"},
			{"POST", "/photos/" + img + "/comments", `{"text":"x"}`},
		}
		assertLocked := func(c *client, url string) {
			t.Helper()
			for _, rt := range locked {
				if code := c.want(401, rt[0], url+rt[1], rt[2]).code(t); code != codePasswordRequired {
					t.Errorf("%v: mã %q", rt, code)
				}
			}
		}
		assertLocked(g, sh.URL)
		if c := g.want(401, "POST", sh.URL+"/unlock", `{"password":"sai"}`).code(t); c != codeWrongPassword {
			t.Errorf("mã %q", c)
		}
		r := g.want(204, "POST", sh.URL+"/unlock", `{"password":"hoa-hong-2026"}`)
		ck := r.header.Get("Set-Cookie")
		for _, want := range []string{"HttpOnly", "SameSite=Strict", "Path=/g/" + sh.Token} {
			if !strings.Contains(ck, want) {
				t.Errorf("cookie thiếu %s: %s", want, ck)
			}
		}
		if !strings.Contains(g.want(200, "GET", sh.URL+"/info", "").body, "Bí mật") {
			t.Error("mở khoá rồi vẫn không thấy tiêu đề")
		}
		g.want(200, "GET", sh.URL+"/photos", "")

		// Dán cookie của album này sang album kia không mở được.
		u, _ := url.Parse(sh.URL)
		var val string
		for _, c := range g.http.Jar.Cookies(u) {
			if c.Name == unlockCookie {
				val = c.Value
			}
		}
		e.guest().want(401, "GET", other.URL+"/photos", "", "Cookie", unlockCookie+"="+val)
		e.guest().want(200, "GET", sh.URL+"/photos", "", "Cookie", unlockCookie+"="+val)
		e.guest().want(401, "GET", sh.URL+"/photos", "", "Cookie", unlockCookie+"=rac")

		e.clock.add(viewerSessionTTL)
		e.guest().want(401, "GET", sh.URL+"/photos", "", "Cookie", unlockCookie+"="+val)
	})
}

func TestPasswordRateLimit(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		sh := e.share(`{"password":"hoa-hong-2026"}`)
		try := func(ip, pw string) result {
			e.mu.Lock()
			e.ip = ip
			e.mu.Unlock()
			return e.guest().do("POST", sh.URL+"/unlock", `{"password":"`+pw+`"}`)
		}

		// Bắn song song: đúng maxPasswordTriesClient lần được xét, không hơn.
		var wg sync.WaitGroup
		codes := make([]int, 30)
		for i := range codes {
			wg.Go(func() { codes[i] = try("203.0.113.1", "sai").status })
		}
		wg.Wait()
		n := 0
		for _, c := range codes {
			if c == 401 {
				n++
			} else if c != 429 {
				t.Fatalf("mã lạ %d", c)
			}
		}
		if n != maxPasswordTriesClient {
			t.Errorf("%d lần thử lọt qua, muốn %d", n, maxPasswordTriesClient)
		}
		r := try("203.0.113.1", "hoa-hong-2026")
		if r.status != 429 || r.header.Get("Retry-After") != "900" || r.code(t) != codeRateLimited {
			t.Errorf("mật khẩu đúng sau khi bị chặn: %d %v", r.status, r.header)
		}
		// Địa chỉ đã bị chặn không ăn vào hạn mức chung: khách thật vẫn vào được.
		if r := try("198.51.100.7", "hoa-hong-2026"); r.status != 204 {
			t.Errorf("khách khác bị vạ lây: %d", r.status)
		}
		// Đổi IP liên tục (và nhảy trong cùng /64) vẫn đụng trần theo link.
		blocked := false
		for i := range maxPasswordTriesShare {
			blocked = blocked || try(fmt.Sprintf("192.0.2.%d", i), "sai").status == 429
		}
		if !blocked {
			t.Error("đổi IP là dò mật khẩu được vô hạn")
		}
		e.clock.add(hitWindow)
		if r := try("203.0.113.1", "hoa-hong-2026"); r.status != 204 {
			t.Errorf("hết cửa sổ vẫn bị chặn: %d", r.status)
		}
	})
}

func TestHitKeyGroupsIPv6(t *testing.T) {
	a, b, c := hitKey("pw", "s", "2001:db8::1"), hitKey("pw", "s", "2001:db8::ffff:2"), hitKey("pw", "s", "2001:db8:0:1::1")
	if a != b || a == c {
		t.Error("IPv6 phải gộp theo /64")
	}
	if hitKey("pw", "s", "::ffff:1.2.3.4") != hitKey("pw", "s", "1.2.3.4") {
		t.Error("IPv4-mapped phải trùng với IPv4")
	}
	if strings.Contains(a, "2001") {
		t.Error("địa chỉ IP nằm thô trong bộ đếm")
	}
}

func TestCrossSiteWritesRejected(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		sh := e.share("")
		g := e.guest()
		g.want(200, "GET", sh.URL+"/info", "")
		p := sh.URL + "/photos/" + img
		for _, hdr := range [][]string{{"Sec-Fetch-Site", "cross-site"}, {"Origin", "https://la.example"}, {"Origin", "null"}} {
			g.want(403, "PUT", p+"/favourite", "", hdr...)
			g.want(403, "POST", p+"/comments", `{"text":"x"}`, hdr...)
		}
		// Form HTML không gửi được application/json; text/plain phải bị từ chối.
		g.want(400, "POST", p+"/comments", `{"text":"x"}`, "Content-Type", "text/plain")
		g.want(204, "PUT", p+"/favourite", "", "Origin", e.srv.URL)
		g.want(204, "DELETE", p+"/favourite", "", "Sec-Fetch-Site", "same-origin")
	})
}

func TestCommentRules(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img, rejected := f.photo(t, e.sess, photoSpec{}), f.photo(t, e.sess, photoSpec{rejected: true})
		sh := e.share("")
		g := e.guest()
		path := sh.URL + "/photos/" + img + "/comments"
		for _, body := range []string{
			`{"text":""}`, `{"text":"  \n "}`, `{"text":"` + strings.Repeat("ă", 1001) + `"}`,
			`{"text":"x","author":"` + strings.Repeat("a", 61) + `"}`, `{"text":"a\u0000"}`, `{"text":"x","author":"a\nb"}`, `{"text":"x","la":1}`,
		} {
			g.want(400, "POST", path, body)
		}
		g.want(404, "POST", sh.URL+"/photos/"+rejected+"/comments", `{"text":"x"}`)
		var c commentPayload
		g.want(201, "POST", path, `{"text":"dòng 1\r\ndòng 2 \u202egiả"}`).into(t, &c)
		if c.Author != "Khách" || c.Text != "dòng 1\ndòng 2 giả" {
			t.Errorf("%+v", c)
		}
		for i := 1; i < maxCommentsClient; i++ {
			g.want(201, "POST", path, `{"text":"`+strings.Repeat("ă", 1000)+`"}`)
		}
		g.want(429, "POST", path, `{"text":"spam"}`)
	})
}

func TestFavouriteNeedsViewerCookie(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		p := e.share("").URL + "/photos/" + img + "/favourite"
		e.guest().want(400, "PUT", p, "")
		e.guest().want(400, "PUT", p, "", "Cookie", viewerCookie+"=rac")
	})
}

func TestPhotosPagingAndFilenames(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		for i := range 5 {
			f.photo(t, e.sess, photoSpec{name: fmt.Sprintf("DSC_%d.NEF", i), at: t0.Add(time.Duration(i) * time.Second)})
		}
		sh := e.share(`{"showFilenames":true}`)
		g := e.guest()
		var names []string
		next := ""
		for range 5 {
			var page struct {
				Photos []photoPayload
				Next   string
			}
			g.want(200, "GET", sh.URL+"/photos?limit=2&cursor="+next, "").into(t, &page)
			for _, p := range page.Photos {
				names = append(names, p.Filename)
			}
			if next = page.Next; next == "" {
				break
			}
		}
		if fmt.Sprint(names) != "[DSC_0.NEF DSC_1.NEF DSC_2.NEF DSC_3.NEF DSC_4.NEF]" {
			t.Errorf("%v", names)
		}
		for _, q := range []string{"cursor=!!", "cursor=YWJj", "limit=0", "limit=x",
			"cursor=" + encodeCursor(Photo{ID: "x"}),
			"cursor=OTk5OTk5OTk5OTk5OTk5OTk5fDAxOTAwMDAwLTAwMDAtNzAwMC04MDAwLTAwMDAwMDAwMDAwMA"} {
			g.want(400, "GET", sh.URL+"/photos?"+q, "")
		}
		if r := g.want(200, "GET", e.share(`{"minRating":5}`).URL+"/photos", ""); r.body != "{\"next\":\"\",\"photos\":[]}\n" {
			t.Errorf("album rỗng: %s", r.body)
		}
	})
}

func TestNewRejectsBadConfig(t *testing.T) {
	ok := Deps{
		Repo: NewMemRepo(nil), PublicBaseURL: "https://anh.example/app/", ImageOrigins: []string{"https://s3.example:443/"},
		DownloadURL: func(context.Context, string, string, protocol.AssetTier) (string, error) { return "", nil },
		RequireAuth: func(h http.HandlerFunc) http.HandlerFunc { return h },
		UserID:      func(context.Context) (string, bool) { return "", false },
	}
	h, err := New(ok)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.csp, "img-src 'self' https://s3.example;") || h.base.String() != "https://anh.example/app" {
		t.Errorf("csp %s base %s", h.csp, h.base)
	}
	// https thì cookie phải Secure, và Path phải kể cả tiền tố của PublicBaseURL.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/g/tok", nil)
	req.SetPathValue("token", "tok")
	h.setCookie(rec, req, "x", "y", time.Now().Add(time.Hour))
	if c := rec.Result().Cookies()[0]; !c.Secure || c.Path != "/app/g/tok" {
		t.Errorf("cookie %+v", c)
	}
	for _, base := range []string{"", "anh.example", "ftp://x", "https://u:p@x", "https://x?a=1"} {
		d := ok
		d.PublicBaseURL = base
		if _, err := New(d); err == nil {
			t.Errorf("PublicBaseURL %q được chấp nhận", base)
		}
	}
	for _, o := range []string{"*", "https:", "https://x/path", "https://x; script-src *", "data:", "https://*.x"} {
		d := ok
		d.ImageOrigins = []string{o}
		if _, err := New(d); err == nil {
			t.Errorf("ImageOrigins %q được chấp nhận", o)
		}
	}
	bad := ok
	bad.DownloadURL = nil
	if _, err := New(bad); err == nil {
		t.Error("thiếu DownloadURL được chấp nhận")
	}
}

// TestRenderedImages: khi link có áp màu hoặc đóng dấu, mọi đường hỏng đều phải kết
// thúc bằng "không có ảnh", không bao giờ bằng ảnh gốc chưa đóng dấu.
func TestRenderedImages(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		e := newEnv(t, f)
		img := f.photo(t, e.sess, photoSpec{})
		owner := e.as(e.owner)
		open := func(body string) string {
			r := owner.do("POST", "/v1/sessions/"+e.sess+"/shares", body)
			if r.status != 201 {
				t.Fatalf("tạo link %s: %d %s", body, r.status, r.body)
			}
			var v struct{ Token string }
			r.into(t, &v)
			return "/g/" + v.Token + "/photos/" + img + "/image/preview"
		}
		plain := open(`{}`)
		graded := open(`{"graded":true}`)
		marked := open(`{"watermark":"  © Ảnh Việt "}`)

		var got []RenderRequest
		e.render = func(r RenderRequest) ([]byte, error) { got = append(got, r); return []byte("JPEG"), nil }
		if r := e.guest().do("GET", plain, ""); r.status != 302 || len(got) != 0 {
			t.Errorf("link thường: %d, dựng %d lần", r.status, len(got))
		}
		for _, p := range []string{graded, marked} {
			r := e.guest().do("GET", p, "")
			if r.status != 200 || r.body != "JPEG" || r.header.Get("Content-Type") != "image/jpeg" ||
				r.header.Get("Cache-Control") != "no-store" {
				t.Errorf("%d %q %v", r.status, r.body, r.header)
			}
		}
		want := []RenderRequest{
			{OwnerID: e.owner, ImageID: img, Tier: protocol.TierPreview, Graded: true},
			{OwnerID: e.owner, ImageID: img, Tier: protocol.TierPreview, Watermark: "© Ảnh Việt"},
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("yêu cầu dựng = %+v, muốn %+v", got, want)
		}

		e.urls = nil
		for _, fail := range []struct {
			err  error
			code int
		}{{ErrUnavailable, 404}, {errors.New("hỏng"), 500}} {
			e.render = func(RenderRequest) ([]byte, error) { return nil, fail.err }
			if r := e.guest().do("GET", marked, ""); r.status != fail.code || r.header.Get("Location") != "" {
				t.Errorf("%v: %d %q", fail.err, r.status, r.header.Get("Location"))
			}
		}
		if len(e.urls) != 0 {
			t.Errorf("dựng hỏng mà vẫn cấp URL ảnh gốc: %v", e.urls)
		}

		var list struct {
			Shares []struct {
				Graded    bool
				Watermark string
			}
		}
		owner.do("GET", "/v1/sessions/"+e.sess+"/shares", "").into(t, &list)
		g, m := 0, 0
		for _, s := range list.Shares {
			if s.Graded {
				g++
			}
			if s.Watermark == "© Ảnh Việt" {
				m++
			}
		}
		if g != 1 || m != 1 {
			t.Errorf("danh sách link: %+v", list.Shares)
		}
		if r := owner.do("POST", "/v1/sessions/"+e.sess+"/shares", `{"watermark":"📷"}`); r.status != 400 {
			t.Errorf("ký tự phông không có: %d %s", r.status, r.body)
		}
	})
}

func TestShareNeedsRenderer(t *testing.T) {
	s := &service{now: time.Now, cost: bcrypt.MinCost}
	for _, in := range []createInput{{Graded: true}, {Watermark: "x"}, {AllowDownload: true}} {
		if _, _, err := s.createShare(context.Background(), ids.New(), ids.New(), in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v, muốn ErrInvalid", in, err)
		}
	}
}
