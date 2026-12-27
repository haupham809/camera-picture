package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage/gdrive"
	"github.com/hauph/camera/backend/internal/store/memory"
)

const testPassword = "mat-khau-du-dai-12"

// accountEnv là server có đủ hai nhà cung cấp đăng nhập giả.
type accountEnv struct {
	srv   *Server
	h     http.Handler
	users *memrepo.Repo
	store *memory.Store
	bills *billing.MemRepo
	key   *rsa.PrivateKey
}

func newAccountEnv(t *testing.T, sd StorageDeps) *accountEnv {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "k", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(jwks.Close)
	verifiers := map[auth.Provider]*auth.Verifier{}
	for _, p := range []auth.Provider{auth.ProviderApple, auth.ProviderGoogle} {
		verifiers[p] = auth.NewVerifier(p, string(p), jwks.URL, []string{"aud"}, jwks.Client())
	}
	e := &accountEnv{users: memrepo.New(time.Now), store: memory.New(ids.New, time.Now), bills: billing.NewMemRepo(), key: key}
	if sd.Billing == nil {
		sd.Billing = billing.NewService(e.bills, nil, nil, nil)
	}
	// Hạ chi phí băm: test này đăng ký/nhập nhiều lần, ở chi phí 12 dưới -race cả gói
	// vượt hạn 10 phút của go test.
	e.srv = New(e.store, auth.NewService(e.users, verifiers, time.Now).WithHashCost(bcrypt.MinCost), sd, slog.New(slog.DiscardHandler))
	e.srv.SetAccounts(account.NewMemRepo(e.users.DeleteUser, e.store.DeleteUser, e.bills.DeleteUser), nil)
	e.h = e.srv.Routes()
	return e
}

func (e *accountEnv) idToken(t *testing.T, provider, sub, nonce string, issued time.Time) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": provider, "aud": "aud", "sub": sub, "nonce": auth.HashNonce(nonce),
		"iat": issued.Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	})
	tok.Header["kid"] = "k"
	s, err := tok.SignedString(e.key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (e *accountEnv) oidcBody(t *testing.T, provider, sub string) map[string]any {
	return map[string]any{"provider": provider, "nonce": "n", "idToken": e.idToken(t, provider, sub, "n", time.Now())}
}

func (e *accountEnv) signInOIDC(t *testing.T, provider, sub string) *testClient {
	t.Helper()
	rec := do(t, e.h, "POST", "/v1/auth/oidc", e.oidcBody(t, provider, sub))
	if rec.Code != 200 {
		t.Fatalf("đăng nhập %s: %d %s", provider, rec.Code, rec.Body)
	}
	return &testClient{h: e.h, token: decodeInto[authResponse](t, rec).Token}
}

func (c *testClient) alive(t *testing.T) bool {
	t.Helper()
	return c.do(t, "GET", "/v1/me", nil).Code == http.StatusOK
}

func TestDeleteAccountWithPassword(t *testing.T) {
	e := newAccountEnv(t, StorageDeps{})
	c, other := signUpAs(t, e.h, "a@example.com"), signUpAs(t, e.h, "b@example.com")
	second := &testClient{h: e.h, token: decodeInto[authResponse](t, do(t, e.h, "POST", "/v1/auth/signin",
		map[string]any{"email": "a@example.com", "password": testPassword})).Token}
	sid := mkSession(t, c)

	if got := decodeInto[deletionInfoResponse](t, c.do(t, "GET", "/v1/me/deletion", nil)); got != (deletionInfoResponse{Password: true}) {
		t.Errorf("cách xác nhận = %+v", got)
	}
	// Chỉ có token phiên thì không được gì.
	wantError(t, c.do(t, "POST", "/v1/me/delete", map[string]any{}), 400, protocol.ErrCodeInvalidInput)
	wantError(t, c.do(t, "POST", "/v1/me/delete", map[string]any{"password": "sai-mat-khau-dai"}), 401, protocol.ErrCodeUnauthorized)
	// ID token của ai đó cũng không thay được mật khẩu.
	wantError(t, c.do(t, "POST", "/v1/me/delete", e.oidcBody(t, "google", "la")), 400, protocol.ErrCodeInvalidInput)
	if !c.alive(t) || !second.alive(t) {
		t.Fatal("xác nhận hỏng mà đã mất phiên")
	}

	if rec := c.do(t, "POST", "/v1/me/delete", map[string]any{"password": testPassword}); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá: %d %s", rec.Code, rec.Body)
	}
	if c.alive(t) || second.alive(t) {
		t.Error("phiên còn sống sau khi xoá tài khoản")
	}
	if !other.alive(t) {
		t.Error("người khác mất phiên")
	}
	if _, err := e.store.GetSession(context.Background(), sid); err == nil {
		t.Error("buổi chụp còn đó")
	}
	if rec := do(t, e.h, "POST", "/v1/auth/signin", map[string]any{"email": "a@example.com", "password": testPassword}); rec.Code != 401 {
		t.Errorf("đăng nhập lại: %d", rec.Code)
	}
	if again := signUpAs(t, e.h, "a@example.com"); !again.alive(t) {
		t.Error("không đăng ký lại được bằng email cũ")
	}
}

func TestDeleteAccountNeedsSecondFactor(t *testing.T) {
	e := newAccountEnv(t, StorageDeps{})
	c := signUpAs(t, e.h, "a@example.com")
	setup := decodeInto[totpSetupResponse](t, c.do(t, "POST", "/v1/auth/totp/setup", map[string]any{"password": testPassword}))
	rec := c.do(t, "POST", "/v1/auth/totp/confirm", map[string]any{"code": totpCodeAt(t, setup.Secret, time.Now())})
	codes := decodeInto[totpConfirmResponse](t, rec).BackupCodes
	if len(codes) == 0 {
		t.Fatalf("bật TOTP: %d %s", rec.Code, rec.Body)
	}

	if got := decodeInto[deletionInfoResponse](t, c.do(t, "GET", "/v1/me/deletion", nil)); !got.TOTP {
		t.Errorf("không báo cần mã: %+v", got)
	}
	for name, tc := range map[string]struct {
		body map[string]any
		code int
	}{
		"chỉ mật khẩu":      {map[string]any{"password": testPassword}, 400},
		"chỉ mã":            {map[string]any{"backupCode": codes[0]}, 400},
		"mã sai":            {map[string]any{"password": testPassword, "code": wrongCode(t, setup.Secret, time.Now())}, 401},
		"mã đã dùng":        {map[string]any{"password": testPassword, "code": totpCodeAt(t, setup.Secret, time.Now())}, 401},
		"sai mật khẩu":      {map[string]any{"password": "sai-mat-khau-dai", "backupCode": codes[0]}, 401},
		"mã dự phòng bịa":   {map[string]any{"password": testPassword, "backupCode": "AAAA-AAAA-AAAA-AAAA"}, 401},
		"cả hai loại mã":    {map[string]any{"password": testPassword, "backupCode": codes[0], "code": "123456"}, 400},
		"trường không biết": {map[string]any{"password": testPassword, "force": true}, 400},
	} {
		if rec := c.do(t, "POST", "/v1/me/delete", tc.body); rec.Code != tc.code {
			t.Errorf("%s: %d %s, muốn %d", name, rec.Code, rec.Body, tc.code)
		}
	}
	// Sai mật khẩu ở trên không được tiêu mất mã dự phòng.
	if rec := c.do(t, "POST", "/v1/me/delete", map[string]any{"password": testPassword, "backupCode": codes[0]}); rec.Code != 204 {
		t.Fatalf("mã dự phòng: %d %s", rec.Code, rec.Body)
	}
}

// TestStolenTokenCannotDeleteOIDCAccount: LinkOIDC chỉ cần phiên đăng nhập, nên kẻ cầm token
// gắn được tài khoản Google của chính hắn. Danh tính đó không được dùng để xác nhận.
func TestStolenTokenCannotDeleteOIDCAccount(t *testing.T) {
	e := newAccountEnv(t, StorageDeps{})
	c := e.signInOIDC(t, "apple", "nan-nhan")
	for _, p := range []string{"google", "apple"} {
		if rec := c.do(t, "POST", "/v1/auth/link", e.oidcBody(t, p, "ke-trom")); rec.Code != 204 {
			t.Fatalf("liên kết %s: %d %s", p, rec.Code, rec.Body)
		}
	}
	if got := decodeInto[deletionInfoResponse](t, c.do(t, "GET", "/v1/me/deletion", nil)); got != (deletionInfoResponse{Provider: "apple"}) {
		t.Errorf("cách xác nhận = %+v", got)
	}

	fresh := e.idToken(t, "apple", "nan-nhan", "n", time.Now())
	for name, tc := range map[string]struct {
		body map[string]any
		code int
	}{
		"không gì cả":              {map[string]any{}, 400},
		"mật khẩu":                 {map[string]any{"password": testPassword}, 400},
		"Google của kẻ trộm":       {e.oidcBody(t, "google", "ke-trom"), 401},
		"Apple của kẻ trộm":        {e.oidcBody(t, "apple", "ke-trom"), 401},
		"thiếu nonce":              {map[string]any{"provider": "apple", "idToken": fresh}, 400},
		"nonce khác":               {map[string]any{"provider": "apple", "idToken": fresh, "nonce": "khac"}, 401},
		"token cũ bị chặn từ lâu":  {map[string]any{"provider": "apple", "nonce": "n", "idToken": e.idToken(t, "apple", "nan-nhan", "n", time.Now().Add(-10*time.Minute))}, 401},
		"ký cho nhà cung cấp khác": {map[string]any{"provider": "apple", "nonce": "n", "idToken": e.idToken(t, "google", "nan-nhan", "n", time.Now())}, 401},
	} {
		if rec := c.do(t, "POST", "/v1/me/delete", tc.body); rec.Code != tc.code {
			t.Errorf("%s: %d %s, muốn %d", name, rec.Code, rec.Body, tc.code)
		}
	}
	if !c.alive(t) {
		t.Fatal("tài khoản đã mất")
	}
	if rec := c.do(t, "POST", "/v1/me/delete", e.oidcBody(t, "apple", "nan-nhan")); rec.Code != 204 {
		t.Errorf("chính chủ: %d %s", rec.Code, rec.Body)
	}
}

func TestDeleteAccountIsRateLimited(t *testing.T) {
	e := newAccountEnv(t, StorageDeps{})
	c := signUpAs(t, e.h, "a@example.com")
	for i := range 10 {
		if rec := c.do(t, "POST", "/v1/me/delete", map[string]any{"password": "sai-mat-khau-dai"}); rec.Code != 401 {
			t.Fatalf("lượt %d: %d", i, rec.Code)
		}
	}
	rec := c.do(t, "POST", "/v1/me/delete", map[string]any{"password": testPassword})
	wantError(t, rec, http.StatusTooManyRequests, protocol.ErrCodeRateLimited)
	if rec.Header().Get("Retry-After") == "" {
		t.Error("thiếu Retry-After")
	}
	// Chung bộ đếm với đăng nhập: không có ngân sách đoán riêng.
	if rec := do(t, e.h, "POST", "/v1/auth/signin", map[string]any{"email": "a@example.com", "password": testPassword}); rec.Code != 429 {
		t.Errorf("đăng nhập: %d, muốn 429", rec.Code)
	}
}

func TestDeletionInfoWarnsAboutActivePurchase(t *testing.T) {
	e := newAccountEnv(t, StorageDeps{})
	c := signUpAs(t, e.h, "a@example.com")
	me := decodeInto[userPayload](t, c.do(t, "GET", "/v1/me", nil)).ID
	for _, tc := range []struct {
		expires time.Duration
		want    bool
	}{{-time.Hour, false}, {time.Hour, true}} {
		if _, err := e.bills.Upsert(context.Background(), billing.Entitlement{UserID: me, Platform: billing.PlatformApple,
			TransactionID: "tx", ExpiresAt: time.Now().Add(tc.expires)}); err != nil {
			t.Fatal(err)
		}
		if got := decodeInto[deletionInfoResponse](t, c.do(t, "GET", "/v1/me/deletion", nil)); got.ActivePurchase != tc.want {
			t.Errorf("hết hạn sau %v: activePurchase = %v", tc.expires, got.ActivePurchase)
		}
	}
}

func TestDeletingAccountEndsEventStreams(t *testing.T) {
	s := newEventServer(t, nil) // recheck mặc định 30 giây: luồng phải đứt vì bị ngắt, không vì kiểm lại
	st := s.open(t, s.client.token)
	st.until("event: revision")
	if rec := s.client.do(t, "POST", "/v1/me/delete", map[string]any{"password": testPassword}); rec.Code != 204 {
		t.Fatalf("xoá: %d %s", rec.Code, rec.Body)
	}
	st.until("")
}

type fakeGoogle struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []string
	status int
}

func newFakeGoogle(t *testing.T) *fakeGoogle {
	g := &fakeGoogle{status: 200}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		g.mu.Lock()
		defer g.mu.Unlock()
		g.calls = append(g.calls, r.Method+" "+r.URL.Path+" "+r.PostForm.Get("token"))
		w.WriteHeader(g.status)
	}))
	t.Cleanup(g.Close)
	return g
}

func (g *fakeGoogle) seen() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return strings.Join(g.calls, "; ")
}

func TestDeletingAccountRevokesDrive(t *testing.T) {
	for _, status := range []int{200, 400, 503} {
		google, tokens := newFakeGoogle(t), memTokens{}
		google.status = status
		drive := gdrive.New(gdrive.Config{RevokeURL: google.URL + "/revoke", APIBase: google.URL, TokenURL: google.URL}, tokens, google.Client())
		e := newAccountEnv(t, StorageDeps{Drive: drive})
		linked, plain := signUpAs(t, e.h, "a@example.com"), signUpAs(t, e.h, "b@example.com")
		tokens[decodeInto[userPayload](t, linked.do(t, "GET", "/v1/me", nil)).ID] = "refresh-cua-a"

		// Xác nhận sai thì Drive không bị đụng tới.
		linked.do(t, "POST", "/v1/me/delete", map[string]any{"password": "sai-mat-khau-dai"})
		if got := google.seen(); got != "" {
			t.Fatalf("đã gọi Google khi chưa xác nhận: %s", got)
		}
		for _, c := range []*testClient{linked, plain} {
			// Google từ chối hay sập cũng không giữ tài khoản lại.
			if rec := c.do(t, "POST", "/v1/me/delete", map[string]any{"password": testPassword}); rec.Code != 204 {
				t.Errorf("Google trả %d: %d %s", status, rec.Code, rec.Body)
			}
		}
		// Đúng một lượt thu hồi, không có lệnh xoá file nào.
		if got := google.seen(); got != "POST /revoke refresh-cua-a" {
			t.Errorf("các lượt gọi Google = %q", got)
		}
	}
}

type brokenAccounts struct{}

func (brokenAccounts) Delete(context.Context, string) error {
	return errors.New("cơ sở dữ liệu sập")
}

func TestFailedDeletionKeepsDriveLinked(t *testing.T) {
	google, tokens := newFakeGoogle(t), memTokens{}
	e := newAccountEnv(t, StorageDeps{Drive: gdrive.New(gdrive.Config{RevokeURL: google.URL}, tokens, google.Client())})
	e.srv.SetAccounts(brokenAccounts{}, nil)
	c := signUpAs(t, e.h, "a@example.com")
	tokens[decodeInto[userPayload](t, c.do(t, "GET", "/v1/me", nil)).ID] = "r"
	rec := c.do(t, "POST", "/v1/me/delete", map[string]any{"password": testPassword})
	wantError(t, rec, 500, protocol.ErrCodeInternal)
	if strings.Contains(rec.Body.String(), "cơ sở") || google.seen() != "" || !c.alive(t) {
		t.Errorf("sau khi xoá hỏng: %s, Google %q", rec.Body, google.seen())
	}
}

func TestAccountRoutesNotConfigured(t *testing.T) {
	c := newAuthed(t)
	for _, r := range [][2]string{{"GET", "/v1/me/deletion"}, {"POST", "/v1/me/delete"}, {"GET", "/v1/me/export"}} {
		wantError(t, c.do(t, r[0], r[1], map[string]any{}), 501, protocol.ErrCodeNotConfigured)
	}
}

type exporterFunc func(ctx context.Context, userID string, w io.Writer) error

func (f exporterFunc) Export(ctx context.Context, userID string, w io.Writer) error {
	return f(ctx, userID, w)
}

func TestExportAccount(t *testing.T) {
	e := newAccountEnv(t, StorageDeps{})
	a, b, d := signUpAs(t, e.h, "a@example.com"), signUpAs(t, e.h, "b@example.com"), signUpAs(t, e.h, "d@example.com")
	hold, entered := make(chan struct{}), make(chan string, 4)
	e.srv.SetAccounts(nil, exporterFunc(func(_ context.Context, user string, w io.Writer) error {
		entered <- user
		<-hold
		_, err := io.WriteString(w, `{"complete":true}`)
		return err
	}))

	results := make(chan *httptest.ResponseRecorder, 2)
	for _, c := range []*testClient{a, b} {
		go func() { results <- c.do(t, "GET", "/v1/me/export", nil) }()
	}
	seen := map[string]bool{<-entered: true, <-entered: true}
	if me := decodeInto[userPayload](t, a.do(t, "GET", "/v1/me", nil)).ID; !seen[me] || len(seen) != 2 {
		t.Errorf("xuất dữ liệu của %v", seen)
	}
	// Lượt thứ hai của cùng người, và lượt vượt trần của cả server.
	for _, c := range []*testClient{a, d} {
		rec := c.do(t, "GET", "/v1/me/export", nil)
		wantError(t, rec, 503, protocol.ErrCodeBusy)
		if rec.Header().Get("Retry-After") == "" {
			t.Error("thiếu Retry-After")
		}
	}
	close(hold)
	for range 2 {
		rec := <-results
		if rec.Code != 200 || rec.Body.String() != `{"complete":true}` || rec.Header().Get("Cache-Control") != "no-store" ||
			!strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
			t.Errorf("tải về: %d %v %s", rec.Code, rec.Header(), rec.Body)
		}
	}
	if rec := d.do(t, "GET", "/v1/me/export", nil); rec.Code != 200 {
		t.Errorf("suất không được trả lại: %d", rec.Code)
	}
}

// TestBrokenExportIsNotMistakenForComplete: đứt giữa chừng thì client phải thấy lỗi mạng,
// không phải một file cụt trả về với mã 200 trọn vẹn.
func TestBrokenExportIsNotMistakenForComplete(t *testing.T) {
	e := newAccountEnv(t, StorageDeps{})
	c := signUpAs(t, e.h, "a@example.com")
	size := 0
	e.srv.SetAccounts(nil, exporterFunc(func(_ context.Context, _ string, w io.Writer) error {
		_, _ = w.Write(make([]byte, size))
		return errors.New("đứt")
	}))
	wantError(t, c.do(t, "GET", "/v1/me/export", nil), 500, protocol.ErrCodeInternal)

	size = dataExportBuffer * 2
	ts := httptest.NewUnstartedServer(e.h)
	ts.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
	ts.Start()
	defer ts.Close()
	req, _ := http.NewRequest("GET", ts.URL+"/v1/me/export", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return // đứt trước cả khi có header cũng là lỗi rõ ràng
	}
	defer res.Body.Close()
	if _, err := io.ReadAll(res.Body); err == nil {
		t.Error("client đọc hết mà không thấy lỗi")
	}
}
