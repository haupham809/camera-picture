package booking

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/vietqr"
)

type ctxKey struct{}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

type bookEnv struct {
	t     *testing.T
	srv   *httptest.Server
	clock *testClock
	repo  *MemRepo
}

func newBookEnv(t *testing.T) *bookEnv {
	t.Helper()
	clk := &testClock{t: t0}
	repo := NewMemRepo()
	h, err := New(Deps{
		Repo: repo, PublicBaseURL: "http://book.test", Now: clk.now,
		ClientIP: func(r *http.Request) string {
			if ip := r.Header.Get("X-IP"); ip != "" {
				return ip
			}
			return "203.0.113.1"
		},
		RequireAuth: func(next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				u := r.Header.Get("X-User")
				next(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
			}
		},
		UserID: func(ctx context.Context) (string, bool) {
			u, _ := ctx.Value(ctxKey{}).(string)
			return u, u != ""
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	h.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &bookEnv{t: t, srv: srv, clock: clk, repo: repo}
}

type reply struct {
	status int
	header http.Header
	body   string
}

func (e *bookEnv) do(method, path, body string, hdr ...string) reply {
	e.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, r)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return reply{res.StatusCode, res.Header, string(b)}
}

func (e *bookEnv) as(user, method, path, body string) reply {
	return e.do(method, path, body, "X-User", user)
}

func (r reply) want(t *testing.T, status int) reply {
	t.Helper()
	if r.status != status {
		t.Fatalf("code = %d %s, muốn %d", r.status, r.body, status)
	}
	return r
}

func (r reply) into(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.body), v); err != nil {
		t.Fatalf("JSON %q: %v", r.body, err)
	}
}

func (r reply) code(t *testing.T) string {
	t.Helper()
	var e protocol.ErrorResponse
	r.into(t, &e)
	return e.Code
}

type linkResp struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Enabled   bool      `json:"enabled"`
	Active    bool      `json:"active"`
	URL       string    `json:"url"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type pkgResp struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	DurationMinutes int    `json:"durationMinutes"`
	Price           int64  `json:"price"`
	Deposit         int64  `json:"deposit"`
	Active          bool   `json:"active"`
}

type reqResp struct {
	ID               string `json:"id"`
	Code             string `json:"code"`
	LinkID           string `json:"linkId"`
	Status           string `json:"status"`
	DepositPaid      bool   `json:"depositPaid"`
	DepositReference string `json:"depositReference"`
	ClientID         string `json:"clientId"`
	SessionID        string `json:"sessionId"`
	Deposit          int64  `json:"deposit"`
	Price            int64  `json:"price"`
	DesiredTime      string `json:"desiredTime"`
	Customer         struct {
		Name  string `json:"name"`
		Phone string `json:"phone"`
		Email string `json:"email"`
		Note  string `json:"note"`
	} `json:"customer"`
	History []struct {
		Status string `json:"status"`
	} `json:"history"`
}

type payResp struct {
	Currency    string `json:"currency"`
	BankBIN     string `json:"bankBin"`
	BankAccount string `json:"bankAccount"`
	Amount      int64  `json:"amount"`
	Content     string `json:"content"`
	VietQR      string `json:"vietQr"`
	QR          struct {
		Size int      `json:"size"`
		Rows []string `json:"rows"`
	} `json:"qr"`
}

const goodSettings = `{"bankBin":"970436","bankAccount":"0123456789","bankAccountName":"Nguyễn Văn Anh","message":"Ghi mã yêu cầu khi chuyển khoản"}`

var goodPackage = `{"name":"Cưới căn bản","description":"Chụp 2 giờ ngoài trời","durationMinutes":120,"price":3000000,"deposit":500000,"active":true}`

func (e *bookEnv) setupStudio(owner string) (pkg pkgResp, link linkResp) {
	e.t.Helper()
	e.as(owner, "PUT", "/v1/me/booking/settings", goodSettings).want(e.t, 200)
	e.as(owner, "POST", "/v1/booking/packages", goodPackage).want(e.t, 201).into(e.t, &pkg)
	e.as(owner, "POST", "/v1/booking/links", `{"title":"Đặt lịch cưới","expiresInDays":7}`).want(e.t, 201).into(e.t, &link)
	return
}

func TestBookingStudioAPI(t *testing.T) {
	e := newBookEnv(t)
	owner, other := ids.New(), ids.New()

	// Chưa đặt gì: settings mặc định; người lạ không thấy dữ liệu studio khác vì id chưa có.
	var def settingsPayload
	e.as(owner, "GET", "/v1/me/booking/settings", "").want(t, 200).into(t, &def)
	if def.BankBIN != "" || def.Message != "" || !def.UpdatedAt.IsZero() {
		t.Errorf("settings mặc định sai: %+v", def)
	}
	for _, bad := range []string{
		`{"bankBin":"12","bankAccount":"0123456789","bankAccountName":"A"}`,
		`{"bankBin":"970436","bankAccount":"abc","bankAccountName":"A"}`,
		`{"bankBin":"970436"}`,
		`{"bankAccountName":"A"}`,
		`{"bankBin":"970436","bankAccount":"0123456789","bankAccountName":"A","extra":1}`,
	} {
		r := e.as(owner, "PUT", "/v1/me/booking/settings", bad)
		if r.status != 400 || r.code(t) != "invalid_input" {
			t.Errorf("settings xấu %s: %d %s", bad, r.status, r.body)
		}
	}
	// Gói có cọc đang bật đòi thông tin ngân hàng trước.
	e.as(owner, "POST", "/v1/booking/packages", goodPackage).want(t, 400).codeIs(t, "invalid_input")
	// Gói không cọc thì bật được ngay.
	var free pkgResp
	e.as(owner, "POST", "/v1/booking/packages", `{"name":"Tư vấn","durationMinutes":30,"price":0,"deposit":0,"active":true}`).want(t, 201).into(t, &free)
	if free.Deposit != 0 || !free.Active {
		t.Errorf("gói miễn phí sai: %+v", free)
	}
	var saved settingsPayload
	e.as(owner, "PUT", "/v1/me/booking/settings", goodSettings).want(t, 200).into(t, &saved)
	if saved.BankBIN != "970436" || saved.Message == "" || saved.UpdatedAt.IsZero() {
		t.Errorf("lưu settings sai: %+v", saved)
	}
	for _, bad := range []string{
		`{"name":"","durationMinutes":60,"price":100,"deposit":0}`,
		`{"name":"A","durationMinutes":0,"price":100,"deposit":0}`,
		`{"name":"A","durationMinutes":60,"price":100,"deposit":101}`,
		`{"name":"A","durationMinutes":60,"price":100,"deposit":-1}`,
		`{"name":"A","durationMinutes":60,"price":100,"deposit":0,"extra":1}`,
	} {
		r := e.as(owner, "POST", "/v1/booking/packages", bad)
		if r.status != 400 || r.code(t) != "invalid_input" {
			t.Errorf("gói xấu %s: %d %s", bad, r.status, r.body)
		}
	}
	var pkg pkgResp
	e.as(owner, "POST", "/v1/booking/packages", goodPackage).want(t, 201).into(t, &pkg)
	if pkg.ID == "" || pkg.Price != 3_000_000 || pkg.Deposit != 500_000 {
		t.Errorf("tạo gói sai: %+v", pkg)
	}
	var listed struct {
		Packages []pkgResp `json:"packages"`
	}
	e.as(owner, "GET", "/v1/booking/packages", "").want(t, 200).into(t, &listed)
	if len(listed.Packages) != 2 {
		t.Errorf("danh sách gói: %+v", listed.Packages)
	}
	// Người khác không thấy/sửa/xoá gói của studio.
	if r := e.as(other, "PUT", "/v1/booking/packages/"+pkg.ID, strings.Replace(goodPackage, "Cưới căn bản", "Đổi", 1)); r.status != 404 || r.code(t) != "not_found" {
		t.Errorf("người khác sửa gói: %d %s", r.status, r.body)
	}
	if r := e.as(other, "DELETE", "/v1/booking/packages/"+pkg.ID, ""); r.status != 404 {
		t.Errorf("người khác xoá gói: %d", r.status)
	}
	var updated pkgResp
	e.as(owner, "PUT", "/v1/booking/packages/"+pkg.ID, `{"name":"Cưới nâng cao","description":"","durationMinutes":180,"price":4000000,"deposit":1000000,"active":true}`).want(t, 200).into(t, &updated)
	if updated.Name != "Cưới nâng cao" || updated.Price != 4_000_000 || updated.Deposit != 1_000_000 {
		t.Errorf("sửa gói sai: %+v", updated)
	}
	// Xoá gói phụ; gói đã xoá trả 404 khi sửa.
	e.as(owner, "DELETE", "/v1/booking/packages/"+free.ID, "").want(t, 204)
	if r := e.as(owner, "PUT", "/v1/booking/packages/"+free.ID, goodPackage); r.status != 404 {
		t.Errorf("sửa gói đã xoá: %d", r.status)
	}
	e.as(owner, "DELETE", "/v1/booking/packages/"+free.ID, "").want(t, 404)

	// Link: tạo trả token đúng một lần, danh sách không có token.
	var link linkResp
	e.as(owner, "POST", "/v1/booking/links", `{"title":"Đặt lịch","expiresInDays":7}`).want(t, 201).into(t, &link)
	if link.ID == "" || !validToken(link.Token) || link.URL != "http://book.test/book/"+link.Token || !link.Enabled || !link.Active {
		t.Errorf("tạo link sai: %+v", link)
	}
	for _, bad := range []string{`{"expiresInDays":0}`, `{"expiresInDays":366}`, `{"enabled":"x"}`, `{"extra":1}`} {
		r := e.as(owner, "POST", "/v1/booking/links", bad)
		if r.status != 400 || r.code(t) != "invalid_input" {
			t.Errorf("link xấu %s: %d %s", bad, r.status, r.body)
		}
	}
	var links struct {
		Links []map[string]any `json:"links"`
	}
	e.as(owner, "GET", "/v1/booking/links", "").want(t, 200).into(t, &links)
	if len(links.Links) != 1 || links.Links[0]["id"] != link.ID {
		t.Errorf("danh sách link: %v", links.Links)
	}
	if _, hasToken := links.Links[0]["token"]; hasToken {
		t.Error("danh sách link lộ token")
	}
	if r := e.as(other, "PATCH", "/v1/booking/links/"+link.ID, `{"enabled":false}`); r.status != 404 {
		t.Errorf("người khác sửa link: %d", r.status)
	}
	if r := e.as(other, "DELETE", "/v1/booking/links/"+link.ID, ""); r.status != 404 {
		t.Errorf("người khác thu hồi link: %d", r.status)
	}
	var patched map[string]any
	e.as(owner, "PATCH", "/v1/booking/links/"+link.ID, `{"title":"Tên mới","enabled":false}`).want(t, 200).into(t, &patched)
	if patched["title"] != "Tên mới" || patched["enabled"] != false || patched["active"] != false {
		t.Errorf("sửa link sai: %v", patched)
	}
	e.as(owner, "PATCH", "/v1/booking/links/"+link.ID, `{"enabled":true}`).want(t, 200)
	e.as(owner, "DELETE", "/v1/booking/links/"+link.ID, "").want(t, 204)
	e.as(owner, "DELETE", "/v1/booking/links/"+link.ID, "").want(t, 204) // idempotent
	var dead map[string]any
	e.as(owner, "GET", "/v1/booking/links", "").want(t, 200).into(t, &dead)
	for _, l := range dead["links"].([]any) {
		m := l.(map[string]any)
		if m["id"] == link.ID && (m["active"] != false || m["revokedAt"] == nil) {
			t.Errorf("link thu hồi vẫn hiện active: %v", m)
		}
	}
}

func (r reply) codeIs(t *testing.T, want string) {
	t.Helper()
	if got := r.code(t); got != want {
		t.Fatalf("mã lỗi = %q, muốn %q (body=%s)", got, want, r.body)
	}
}

func TestBookingPublicFlow(t *testing.T) {
	e := newBookEnv(t)
	owner := ids.New()
	pkg, link := e.setupStudio(owner)
	// Thêm gói tắt và gói không hoạt động.
	pkgInactive := pkgResp{}
	e.as(owner, "POST", "/v1/booking/packages", `{"name":"Ẩn","durationMinutes":60,"price":2000000,"deposit":0,"active":false}`).want(t, 201).into(t, &pkgInactive)
	free := pkgResp{}
	e.as(owner, "POST", "/v1/booking/packages", `{"name":"Chụp thử","durationMinutes":30,"price":500000,"deposit":0,"active":true}`).want(t, 201).into(t, &free)
	base := "/book/" + link.Token

	// ---- trang công khai vi/en + CSP hash + Trusted Types ----
	vi := e.do("GET", base, "").want(t, 200)
	if vi.header.Get("Content-Language") != "vi" || !strings.Contains(vi.body, `<html lang="vi">`) || !strings.Contains(vi.body, "<title>Đặt lịch chụp</title>") {
		t.Errorf("trang vi sai: %q", vi.header.Get("Content-Language"))
	}
	en := e.do("GET", base, "", "Accept-Language", "en-US,en;q=0.9").want(t, 200)
	if en.header.Get("Content-Language") != "en" || !strings.Contains(en.body, `<html lang="en">`) || !strings.Contains(en.body, "<title>Book a photo session</title>") ||
		!strings.Contains(en.header.Get("Vary"), "Accept-Language") {
		t.Errorf("trang en sai: %q", en.header.Get("Content-Language"))
	}
	staticEn := regexp.MustCompile(`(?s)<(style|script)>.*?</(style|script)>`).ReplaceAllString(en.body, "")
	if regexp.MustCompile(`[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐ]`).MatchString(staticEn) {
		t.Errorf("HTML tĩnh bản en còn chữ Việt")
	}
	for _, doc := range []string{vi.body, en.body} {
		if strings.Contains(doc, "{{") || strings.Contains(doc, "}}") {
			t.Error("còn token chưa thay")
		}
		if regexp.MustCompile(`\sstyle=`).MatchString(doc) || regexp.MustCompile(`\.innerHTML\s*=`).MatchString(doc) {
			t.Error("trang có style nội tuyến hoặc innerHTML")
		}
		for _, tag := range []string{"style", "script"} {
			blocks := regexp.MustCompile(`(?s)<`+tag+`>(.*?)</`+tag+`>`).FindAllStringSubmatch(doc, -1)
			if len(blocks) != 1 {
				t.Fatalf("muốn đúng một khối <%s>, có %d", tag, len(blocks))
			}
			if !strings.Contains(vi.header.Get("Content-Security-Policy"), cspHash(blocks[0][1])) {
				t.Errorf("khối <%s> không khớp hash CSP", tag)
			}
		}
	}
	csp := vi.header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "require-trusted-types-for 'script'") || !strings.Contains(csp, "trusted-types 'none'") ||
		!strings.Contains(csp, "script-src 'sha256-") || strings.Contains(csp, "unsafe") {
		t.Errorf("CSP thiếu hash/Trusted Types hoặc lỏng: %s", csp)
	}
	for _, h := range []string{"X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy", "Content-Security-Policy"} {
		if vi.header.Get(h) == "" {
			t.Errorf("thiếu header %s", h)
		}
	}

	// ---- link sai / hết hạn / thu hồi / tắt đều 404 giống hệt nhau ----
	expired := linkResp{}
	e.as(owner, "POST", "/v1/booking/links", `{"title":"Hết hạn","expiresInDays":1}`).want(t, 201).into(t, &expired)
	revoked := linkResp{}
	e.as(owner, "POST", "/v1/booking/links", `{"title":"Thu hồi","expiresInDays":7}`).want(t, 201).into(t, &revoked)
	disabled := linkResp{}
	e.as(owner, "POST", "/v1/booking/links", `{"title":"Tắt","expiresInDays":7}`).want(t, 201).into(t, &disabled)
	e.as(owner, "DELETE", "/v1/booking/links/"+revoked.ID, "").want(t, 204)
	e.as(owner, "PATCH", "/v1/booking/links/"+disabled.ID, `{"enabled":false}`).want(t, 200)
	e.clock.add(8 * 24 * time.Hour) // link gốc và link hết hạn 1 ngày đều quá hạn; tạo link mới cho phần sau
	freshLink := linkResp{}
	e.as(owner, "POST", "/v1/booking/links", `{"title":"Mới","expiresInDays":30}`).want(t, 201).into(t, &freshLink)

	html404 := func(token string) reply {
		return e.do("GET", "/book/"+token, "", "Accept", "text/html", "Accept-Language", "en-US")
	}
	bad := html404("rac")
	bad.want(t, 404)
	if bad.header.Get("Content-Language") != "en" || !strings.Contains(bad.body, "Could not open booking page") {
		t.Errorf("404 en sai: %q", bad.header.Get("Content-Language"))
	}
	badVi := e.do("GET", "/book/"+link.Token, "", "Accept", "text/html")
	badVi.want(t, 404)
	if badVi.header.Get("Content-Language") != "vi" || !strings.Contains(badVi.body, "Không mở được trang đặt lịch") {
		t.Error("404 vi sai")
	}
	if regexp.MustCompile(`[àáảãạăằắẳẵặâầấẩẫậèéẻẽẹêềếểễệìíỉĩịòóỏõọôồốổỗộơờớởỡợùúủũụưừứửữựỳýỷỹỵđĐ]`).MatchString(regexp.MustCompile(`(?s)<(style|script)>.*?</(style|script)>`).ReplaceAllString(bad.body, "")) {
		t.Error("404 bản en còn chữ Việt")
	}
	for name, token := range map[string]string{"hết hạn": expired.Token, "thu hồi": revoked.Token, "đã tắt": disabled.Token, "link cũ hết hạn": link.Token} {
		got := html404(token)
		if got.status != 404 || got.body != bad.body || got.header.Get("Content-Security-Policy") != bad.header.Get("Content-Security-Policy") {
			t.Errorf("404 %s khác 404 link sai: %d %q", name, got.status, got.body[:min(60, len(got.body))])
		}
		js := e.do("GET", "/book/"+token+"/info", "")
		if js.status != 404 || js.code(t) != "not_found" || js.body != e.do("GET", "/book/rac/info", "").body {
			t.Errorf("info %s không 404 đồng nhất: %d %s", name, js.status, js.body)
		}
	}
	if r := e.do("GET", "/book/"+freshLink.Token+"/duong-la", "", "Accept", "text/html", "Accept-Language", "en-US"); r.status != 404 || r.body != bad.body {
		t.Errorf("đường lạ dưới /book/ phải cùng 404: %d", r.status)
	}

	// ---- /info ----
	during := freshLink
	infoBase := "/book/" + during.Token
	var info struct {
		Title    string `json:"title"`
		Packages []struct {
			ID              string `json:"id"`
			Name            string `json:"name"`
			DurationMinutes int    `json:"durationMinutes"`
			Price           int64  `json:"price"`
			Deposit         int64  `json:"deposit"`
		} `json:"packages"`
		Bank struct {
			BIN         string `json:"bin"`
			Account     string `json:"account"`
			AccountName string `json:"accountName"`
		} `json:"bank"`
		Message  string `json:"message"`
		Currency string `json:"currency"`
	}
	e.do("GET", infoBase+"/info", "").want(t, 200).into(t, &info)
	if info.Title != "Mới" || len(info.Packages) != 2 || info.Bank.BIN != "970436" || info.Bank.Account != "0123456789" ||
		info.Message == "" || info.Currency != "VND" {
		t.Errorf("/info sai: %+v", info)
	}
	for _, p := range info.Packages {
		if p.ID == pkgInactive.ID {
			t.Error("/info lộ gói đang tắt")
		}
	}

	// ---- validate chặt khi gửi yêu cầu ----
	post := func(body string) reply { return e.do("POST", infoBase+"/requests", body) }
	validBody := func(key, pkgID, name, phone, email, date, clock string) string {
		return fmt.Sprintf(`{"idempotencyKey":%q,"packageId":%q,"customer":{"name":%q,"phone":%q,"email":%q,"note":"Chụp buổi sáng"},"desiredDate":%q,"desiredTime":%q}`,
			key, pkgID, name, phone, email, date, clock)
	}
	today := e.clock.now().UTC().Format(dateLayout)
	for name, body := range map[string]string{
		"thiếu khoá":    validBody("", pkg.ID, "Lan", "0900000001", "", today, "09:00"),
		"khoá ngắn":     validBody("short", pkg.ID, "Lan", "0900000001", "", today, "09:00"),
		"gói rác":       validBody("key-aaaaaaaa", "khong-co", "Lan", "0900000001", "", today, "09:00"),
		"gói đang tắt":  validBody("key-aaaaaaaa", pkgInactive.ID, "Lan", "0900000001", "", today, "09:00"),
		"thiếu tên":     validBody("key-aaaaaaaa", pkg.ID, " ", "0900000001", "", today, "09:00"),
		"thiếu sđt":     validBody("key-aaaaaaaa", pkg.ID, "Lan", "", "lan@example.test", today, "09:00"),
		"sđt sai":       validBody("key-aaaaaaaa", pkg.ID, "Lan", "123", "", today, "09:00"),
		"email sai":     validBody("key-aaaaaaaa", pkg.ID, "Lan", "0900000001", "khong-phai-email", today, "09:00"),
		"ngày sai":      validBody("key-aaaaaaaa", pkg.ID, "Lan", "0900000001", "", "15/01/2027", "09:00"),
		"ngày quá khứ":  validBody("key-aaaaaaaa", pkg.ID, "Lan", "0900000001", "", e.clock.now().Add(-48*time.Hour).UTC().Format(dateLayout), "09:00"),
		"giờ sai":       validBody("key-aaaaaaaa", pkg.ID, "Lan", "0900000001", "", today, "25:99"),
		"trường giá lạ": strings.Replace(validBody("key-aaaaaaaa", pkg.ID, "Lan", "0900000001", "", today, "09:00"), `"desiredTime"`, `"price":1,"desiredTime"`, 1),
		"body quá lớn":  validBody("key-aaaaaaaa", pkg.ID, "Lan", "0900000001", "", today, strings.Repeat("x", 17000)),
	} {
		r := post(body)
		if r.status != 400 || r.code(t) != "invalid_input" {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}

	// ---- gửi yêu cầu có cọc → mã + VietQR + tra cứu ----
	wantDate := e.clock.now().AddDate(0, 0, 10).UTC().Format(dateLayout)
	body := validBody("key-booking-0001", pkg.ID, "  Cô dâu Lan ", "090 000 0001", "LAN@Example.COM", wantDate, "09:30")
	var created struct {
		Request  reqResp `json:"request"`
		Payment  payResp `json:"payment"`
		Customer struct {
			Name  string `json:"name"`
			Phone string `json:"phone"`
			Email string `json:"email"`
			Note  string `json:"note"`
		} `json:"customer"`
	}
	post(body).want(t, 201).into(t, &created)
	code := created.Request.Code
	if !bookingCodeRe.MatchString(code) || created.Request.Status != "pending" || created.Request.Price != 3_000_000 ||
		created.Request.Deposit != 500_000 || created.Customer.Name != "Cô dâu Lan" || created.Customer.Phone != "0900000001" ||
		created.Customer.Email != "lan@example.com" || created.Customer.Note != "Chụp buổi sáng" {
		t.Fatalf("yêu cầu tạo sai: %+v %+v", created.Request, created.Customer)
	}
	pay := created.Payment
	if pay.Amount != 500_000 || pay.Content != code || pay.BankBIN != "970436" || pay.BankAccount != "0123456789" ||
		pay.Currency != "VND" || !strings.HasPrefix(pay.VietQR, "000201") || !strings.Contains(pay.VietQR, "5303704") ||
		!strings.Contains(pay.VietQR, "5802VN") || !strings.Contains(pay.VietQR, "5406500000") || !strings.Contains(pay.VietQR, code) ||
		pay.QR.Size < 21 || len(pay.QR.Rows) != pay.QR.Size {
		t.Errorf("VietQR cọc sai: %+v", pay)
	}
	bodyCRC := pay.VietQR[:len(pay.VietQR)-4]
	if got, want := pay.VietQR[len(pay.VietQR)-4:], fmt.Sprintf("%04X", vietqr.CRC16CCITT([]byte(bodyCRC))); got != want {
		t.Errorf("CRC VietQR %s, muốn %s", got, want)
	}
	// Gửi lại cùng khoá idempotency: 200, cùng mã, không nhân bản.
	var replay struct {
		Request reqResp `json:"request"`
		Payment payResp `json:"payment"`
	}
	post(body).want(t, 200).into(t, &replay)
	if replay.Request.Code != code || replay.Payment.Content != code || replay.Payment.VietQR != pay.VietQR {
		t.Errorf("gửi lại cùng khoá sinh yêu cầu mới: %+v", replay.Request)
	}
	// Tra cứu bằng mã.
	var lookup struct {
		Request reqResp `json:"request"`
		Payment payResp `json:"payment"`
	}
	e.do("GET", infoBase+"/requests/"+code, "").want(t, 200).into(t, &lookup)
	if lookup.Request.Code != code || lookup.Request.Status != "pending" || lookup.Payment.Amount != 500_000 {
		t.Errorf("tra cứu sai: %+v", lookup)
	}
	if r := e.do("GET", infoBase+"/requests/BK-ZZZZZZZZ", ""); r.status != 404 || r.code(t) != "not_found" {
		t.Errorf("mã sai phải 404: %d %s", r.status, r.body)
	}
	// Link mới không thấy mã của link khác.
	if r := e.do("GET", "/book/"+revoked.Token+"/requests/"+code, ""); r.status != 404 {
		t.Errorf("link khác không tra được mã: %d", r.status)
	}

	// Gói không cọc: không có VietQR trong phản hồi.
	var freeCreated map[string]any
	post(validBody("key-free-000001", free.ID, "Minh", "0912345678", "", wantDate, "")).want(t, 201).into(t, &freeCreated)
	if _, has := freeCreated["payment"]; has {
		t.Errorf("gói không cọc không được có VietQR: %v", freeCreated)
	}
	freeCode := freeCreated["request"].(map[string]any)["code"].(string)
	var freeLookup map[string]any
	e.do("GET", infoBase+"/requests/"+freeCode, "").want(t, 200).into(t, &freeLookup)
	if _, has := freeLookup["payment"]; has {
		t.Error("tra cứu gói không cọc không được có payment")
	}

	// ---- studio: danh sách, trạng thái, cọc thủ công, tạo khách + buổi chụp ----
	other := ids.New()
	var list struct {
		Requests []reqResp `json:"requests"`
	}
	e.as(owner, "GET", "/v1/booking/requests?linkId="+during.ID, "").want(t, 200).into(t, &list)
	if len(list.Requests) != 2 {
		t.Errorf("studio thấy %d yêu cầu, muốn 2", len(list.Requests))
	}
	var reqID string
	for _, x := range list.Requests {
		if x.Code == code {
			reqID = x.ID
		}
	}
	if reqID == "" {
		t.Fatal("không thấy yêu cầu của khách trong danh sách studio")
	}
	var mine reqResp
	e.as(owner, "GET", "/v1/booking/requests/"+reqID, "").want(t, 200).into(t, &mine)
	if mine.Code != code || mine.Customer.Note != "Chụp buổi sáng" || mine.DesiredTime != "09:30" {
		t.Errorf("chi tiết yêu cầu sai: %+v", mine)
	}
	var otherList struct {
		Requests []reqResp `json:"requests"`
	}
	e.as(other, "GET", "/v1/booking/requests", "").want(t, 200).into(t, &otherList)
	if len(otherList.Requests) != 0 {
		t.Errorf("người khác thấy yêu cầu studio: %+v", otherList.Requests)
	}
	for _, c := range []struct {
		method, path, body string
	}{
		{"GET", "/v1/booking/requests/" + reqID, ""},
		{"POST", "/v1/booking/requests/" + reqID + "/status", `{"status":"confirmed"}`},
		{"PUT", "/v1/booking/requests/" + reqID + "/deposit", `{"paid":true}`},
		{"POST", "/v1/booking/requests/" + reqID + "/convert", ""},
	} {
		r := e.as(other, c.method, c.path, c.body)
		if r.status != 404 || r.code(t) != "not_found" {
			t.Errorf("người khác %s %s: %d %s", c.method, c.path, r.status, r.body)
		}
	}
	// Trạng thái không nhảy cóc, cùng trạng thái idempotent.
	if r := e.as(owner, "POST", "/v1/booking/requests/"+reqID+"/status", `{"status":"completed"}`); r.status != 409 || r.code(t) != "booking_state" {
		t.Errorf("pending→completed: %d %s", r.status, r.body)
	}
	if r := e.as(owner, "POST", "/v1/booking/requests/"+reqID+"/status", `{"status":"la"}`); r.status != 400 || r.code(t) != "invalid_input" {
		t.Errorf("trạng thái lạ: %d %s", r.status, r.body)
	}
	var conf reqResp
	e.as(owner, "POST", "/v1/booking/requests/"+reqID+"/status", `{"status":"confirmed"}`).want(t, 200).into(t, &conf)
	if conf.Status != "confirmed" || len(conf.History) != 2 {
		t.Errorf("xác nhận sai: %+v", conf)
	}
	e.clock.add(time.Minute)
	var confAgain reqResp
	e.as(owner, "POST", "/v1/booking/requests/"+reqID+"/status", `{"status":"confirmed"}`).want(t, 200).into(t, &confAgain)
	if len(confAgain.History) != len(conf.History) {
		t.Error("xác nhận lần hai không idempotent")
	}
	// Cọc thủ công.
	var paid reqResp
	e.as(owner, "PUT", "/v1/booking/requests/"+reqID+"/deposit", `{"paid":true,"reference":"FT-123"}`).want(t, 200).into(t, &paid)
	if !paid.DepositPaid || paid.DepositReference != "FT-123" {
		t.Errorf("xác nhận cọc sai: %+v", paid)
	}
	if r := e.as(owner, "PUT", "/v1/booking/requests/"+reqID+"/deposit", `{"reference":"x"}`); r.status != 400 {
		t.Errorf("thiếu paid phải 400: %d", r.status)
	}
	if r := e.as(owner, "PUT", "/v1/booking/requests/"+reqID+"/deposit", `{"paid":true,"reference":"`+strings.Repeat("r", 81)+`"}`); r.status != 400 {
		t.Errorf("mã giao dịch quá dài phải 400: %d", r.status)
	}

	// Tạo khách + buổi chụp từ yêu cầu (idempotent).
	var conv struct {
		Request reqResp `json:"request"`
		Client  struct {
			ID    string `json:"ID"`
			Name  string `json:"Name"`
			Phone string `json:"Phone"`
			Email string `json:"Email"`
			Note  string `json:"Note"`
		} `json:"client"`
		Session struct {
			ID         string `json:"ID"`
			Name       string `json:"Name"`
			ClientID   string `json:"ClientID"`
			ClientName string `json:"ClientName"`
			StartedAt  string `json:"StartedAt"`
		} `json:"session"`
		Created bool `json:"created"`
	}
	e.as(owner, "POST", "/v1/booking/requests/"+reqID+"/convert", "").want(t, 200).into(t, &conv)
	if !conv.Created || conv.Client.ID == "" || conv.Session.ID == "" || conv.Request.ClientID != conv.Client.ID ||
		conv.Request.SessionID != conv.Session.ID || conv.Client.Name != "Cô dâu Lan" || conv.Client.Phone != "0900000001" ||
		conv.Session.ClientID != conv.Client.ID || conv.Session.ClientName != "Cô dâu Lan" ||
		!strings.HasPrefix(conv.Session.StartedAt, wantDate) || !strings.Contains(conv.Session.StartedAt, "T09:30") {
		t.Errorf("convert sai: %+v", conv)
	}
	var conv2 struct {
		Request reqResp `json:"request"`
		Client  struct {
			ID string `json:"ID"`
		} `json:"client"`
		Session struct {
			ID string `json:"ID"`
		} `json:"session"`
		Created bool `json:"created"`
	}
	e.as(owner, "POST", "/v1/booking/requests/"+reqID+"/convert", "").want(t, 200).into(t, &conv2)
	if conv2.Created || conv2.Client.ID != conv.Client.ID || conv2.Session.ID != conv.Session.ID {
		t.Errorf("convert lần hai nhân bản: %+v", conv2)
	}
	// Lọc theo khách và theo buổi chụp (liên kết hai chiều).
	var byClient, bySession struct {
		Requests []reqResp `json:"requests"`
	}
	e.as(owner, "GET", "/v1/booking/requests?clientId="+conv.Client.ID, "").want(t, 200).into(t, &byClient)
	e.as(owner, "GET", "/v1/booking/requests?sessionId="+conv.Session.ID, "").want(t, 200).into(t, &bySession)
	if len(byClient.Requests) != 1 || len(bySession.Requests) != 1 || byClient.Requests[0].ID != reqID {
		t.Errorf("lọc liên kết khách/buổi sai: %+v %+v", byClient, bySession)
	}
	// Huỷ yêu cầu KHÔNG xoá khách/buổi đã tạo.
	e.as(owner, "POST", "/v1/booking/requests/"+reqID+"/status", `{"status":"cancelled"}`).want(t, 200)
	var afterCancel reqResp
	e.as(owner, "GET", "/v1/booking/requests/"+reqID, "").want(t, 200).into(t, &afterCancel)
	if afterCancel.Status != "cancelled" || afterCancel.ClientID != conv.Client.ID || afterCancel.SessionID != conv.Session.ID {
		t.Errorf("huỷ yêu cầu làm mất liên kết khách/buổi: %+v", afterCancel)
	}
	// Khách tra lại thấy đã huỷ, không còn mã QR.
	var cancelledGuest map[string]any
	e.do("GET", infoBase+"/requests/"+code, "").want(t, 200).into(t, &cancelledGuest)
	if cancelledGuest["request"].(map[string]any)["status"] != "cancelled" {
		t.Errorf("khách không thấy trạng thái đã huỷ: %v", cancelledGuest)
	}
	if _, has := cancelledGuest["payment"]; has {
		t.Error("yêu cầu đã huỷ không được trả mã QR")
	}
	// Yêu cầu đã huỷ chưa chuyển thì không tạo được khách/buổi.
	var all struct {
		Requests []reqResp `json:"requests"`
	}
	e.as(owner, "GET", "/v1/booking/requests?linkId="+during.ID, "").want(t, 200).into(t, &all)
	freeID := ""
	for _, x := range all.Requests {
		if x.Code == freeCode {
			freeID = x.ID
		}
	}
	if freeID == "" {
		t.Fatal("không thấy yêu cầu gói miễn phí trong danh sách studio")
	}
	e.as(owner, "POST", "/v1/booking/requests/"+freeID+"/status", `{"status":"cancelled"}`).want(t, 200)
	if r := e.as(owner, "POST", "/v1/booking/requests/"+freeID+"/convert", ""); r.status != 409 || r.code(t) != "booking_state" {
		t.Errorf("convert yêu cầu đã huỷ phải 409: %d %s", r.status, r.body)
	}
}

func TestBookingRateLimitAndDailyCap(t *testing.T) {
	e := newBookEnv(t)
	owner := ids.New()
	pkg, link := e.setupStudio(owner)
	base := "/book/" + link.Token
	date := e.clock.now().AddDate(0, 0, 5).UTC().Format(dateLayout)
	body := func(key, pkgID string) string {
		return fmt.Sprintf(`{"idempotencyKey":%q,"packageId":%q,"customer":{"name":"Lan","phone":"0900000001"},"desiredDate":%q}`, key, pkgID, date)
	}
	// Rate limit theo link + địa chỉ: 20 lượt/15 phút, lượt 21 nhận 429 + Retry-After.
	for i := 0; i < maxCreatePerWindow; i++ {
		r := e.do("POST", base+"/requests", body(fmt.Sprintf("rate-key-%04d", i), pkg.ID), "X-IP", "198.51.100.7")
		if r.status != 201 {
			t.Fatalf("lượt %d: %d %s", i+1, r.status, r.body)
		}
	}
	r := e.do("POST", base+"/requests", body("rate-key-over", pkg.ID), "X-IP", "198.51.100.7")
	if r.status != 429 || r.code(t) != "rate_limited" || r.header.Get("Retry-After") == "" {
		t.Errorf("rate limit: %d %s retry=%q", r.status, r.body, r.header.Get("Retry-After"))
	}
	// Địa chỉ khác vẫn gửi được, nhưng tổng yêu cầu mở trong ngày của link bị chặn ở 30.
	// 20 ở trên đã chiếm, nên 10 địa chỉ khác đi tiếp (tới 30), địa chỉ thứ 11 nhận 429.
	for i := 0; i < maxOpenPerDay-maxCreatePerWindow; i++ {
		ip := fmt.Sprintf("198.51.100.%d", 20+i)
		rr := e.do("POST", base+"/requests", body(fmt.Sprintf("day-key-%04d", i), pkg.ID), "X-IP", ip)
		if rr.status != 201 {
			t.Fatalf("lượt ngày %d: %d %s", i+1, rr.status, rr.body)
		}
	}
	over := e.do("POST", base+"/requests", body("day-key-over", pkg.ID), "X-IP", "198.51.100.200")
	if over.status != 429 || over.code(t) != "rate_limited" {
		t.Errorf("vượt trần yêu cầu mở trong ngày: %d %s", over.status, over.body)
	}
	// Tra cứu cũng có trần riêng theo link + địa chỉ.
	for i := 0; i < maxLookupPerWindow; i++ {
		rr := e.do("GET", base+"/requests/BK-ZZZZZZZZ", "", "X-IP", "198.51.100.7")
		if rr.status != 404 {
			t.Fatalf("tra cứu %d: %d", i+1, rr.status)
		}
	}
	if rr := e.do("GET", base+"/requests/BK-ZZZZZZZZ", "", "X-IP", "198.51.100.7"); rr.status != 429 || rr.code(t) != "rate_limited" {
		t.Errorf("rate limit tra cứu: %d %s", rr.status, rr.body)
	}
}

func TestBookingPageConstants(t *testing.T) {
	// Mọi khoá i18n động được app.js dùng phải có trong cả hai bảng chữ.
	for _, key := range []string{"statusPending", "statusConfirmed", "statusCancelled", "statusCompleted", "bank", "account", "accountName", "amount", "content",
		"slotRequired", "slotInvalid", "slotsTz", "slotsEmpty", "slotsLoadFailed", "err.slotFull", "err.slotUnavailable",
		"holdHeld", "holdExpired", "holdConfirmed", "holdReleased", "summarySlot", "weekday1", "weekday7"} {
		if !strings.Contains(bookingI18nJS, key+":") && !strings.Contains(bookingI18nJS, "'"+key+"':") {
			t.Errorf("i18n.js thiếu khoá %q", key)
		}
	}
	if regexp.MustCompile(`\.innerHTML\s*=`).MatchString(appJS) || strings.Contains(appJS, "document.write") {
		t.Error("JS trang đặt lịch dùng innerHTML/document.write")
	}
	if !strings.Contains(appJS, "require-trusted-types") && !strings.Contains(pageCSP(), "require-trusted-types-for 'script'") {
		t.Error("thiếu Trusted Types")
	}
}
