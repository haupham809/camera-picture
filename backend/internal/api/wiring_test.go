package api

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/secrets"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/storage/gdrive"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func TestSignUpInputErrorsAre400(t *testing.T) {
	h := newTestServer()
	long := make([]byte, 73)
	for i := range long {
		long[i] = 'a'
	}
	for name, body := range map[string]map[string]any{
		"email không hợp lệ": {"email": "khong-phai-email", "password": "mat-khau-du-dai-12"},
		"email rỗng":         {"email": "", "password": "mat-khau-du-dai-12"},
		"mật khẩu quá dài":   {"email": "a@example.com", "password": string(long)},
	} {
		if rec := do(t, h, "POST", "/v1/auth/signup", body); rec.Code != 400 {
			t.Errorf("%s: %d %s, muốn 400", name, rec.Code, rec.Body.String())
		}
	}
}

func TestUnconfiguredOIDC(t *testing.T) {
	c := newAuthed(t)
	rec := do(t, c.h, "GET", "/v1/auth/providers", nil)
	got := decodeInto[map[string]bool](t, rec)
	if rec.Code != 200 || !got["password"] || got["apple"] || got["google"] || got["email"] || len(got) != 4 {
		t.Errorf("providers: %d %v", rec.Code, got)
	}
	body := map[string]any{"provider": "google", "idToken": "x", "nonce": "n"}
	for _, path := range []string{"/v1/auth/oidc", "/v1/auth/link"} {
		if rec := c.do(t, "POST", path, body); rec.Code != 501 {
			t.Errorf("%s: %d %s, muốn 501", path, rec.Code, rec.Body.String())
		}
	}
}

func TestLinkEndpoint(t *testing.T) {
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
	defer jwks.Close()

	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": "iss", "aud": "aud", "sub": "sub-1", "nonce": auth.HashNonce("n"),
		"exp": time.Now().Add(time.Hour).Unix(), "iat": time.Now().Unix(),
	})
	tok.Header["kid"] = "k"
	signed, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}

	svc := auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{
		auth.ProviderGoogle: auth.NewVerifier(auth.ProviderGoogle, "iss", jwks.URL, []string{"aud"}, jwks.Client()),
	}, time.Now)
	h := New(memory.New(ids.New, time.Now), svc, StorageDeps{}, slog.New(slog.NewTextHandler(io.Discard, nil))).Routes()

	if got := decodeInto[map[string]bool](t, do(t, h, "GET", "/v1/auth/providers", nil)); !got["google"] || got["apple"] {
		t.Errorf("providers = %v", got)
	}
	a, b := signUpAs(t, h, "a@example.com"), signUpAs(t, h, "b@example.com")
	body := map[string]any{"provider": "google", "idToken": signed, "nonce": "n"}
	for i, tc := range []struct {
		c    *testClient
		want int
	}{{a, 204}, {a, 204}, {b, 409}} {
		if rec := tc.c.do(t, "POST", "/v1/auth/link", body); rec.Code != tc.want {
			t.Errorf("bước %d: %d %s, muốn %d", i, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

func TestCORS(t *testing.T) {
	h := CORS([]string{"http://localhost:5173", "*"}, newTestServer())
	call := func(method, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/v1/sessions", nil)
		req.Header.Set("Origin", origin)
		if method == http.MethodOptions {
			req.Header.Set("Access-Control-Request-Method", "PUT")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	pre := call("OPTIONS", "http://localhost:5173")
	if pre.Code != 204 || pre.Header().Get("Access-Control-Allow-Origin") != "http://localhost:5173" ||
		pre.Header().Get("Access-Control-Allow-Methods") != "GET, POST, PUT, PATCH, DELETE" ||
		pre.Header().Get("Access-Control-Allow-Headers") != "Authorization, Content-Type" {
		t.Errorf("preflight: %d %v", pre.Code, pre.Header())
	}
	// Lỗi cũng phải có header, nếu không trình duyệt chỉ báo "network error".
	if got := call("GET", "http://localhost:5173"); got.Code != 401 || got.Header().Get("Access-Control-Allow-Origin") == "" {
		t.Errorf("GET: %d %v", got.Code, got.Header())
	}
	for _, origin := range []string{"https://ke-la.example", "http://localhost:51730", "null"} {
		for _, m := range []string{"OPTIONS", "GET"} {
			if got := call(m, origin).Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("%s từ %s được phép: %q", m, origin, got)
			}
		}
	}
}

type memTokens map[string]string

func (m memTokens) RefreshToken(_ context.Context, u string) (string, error) { return m[u], nil }
func (m memTokens) SaveRefreshToken(_ context.Context, u, t string) error    { m[u] = t; return nil }
func (m memTokens) RootFolderID(context.Context, string) (string, error)     { return "folder", nil }
func (m memTokens) SaveRootFolderID(context.Context, string, string) error   { return nil }

// TestDriveStateIsBoundAndExpires: không có ràng buộc này, kẻ tấn công gửi cho nạn nhân
// một đường dẫn hoàn tất luồng bằng mã của HẮN, và ảnh của nạn nhân đổ vào Drive của hắn.
func TestDriveStateIsBoundAndExpires(t *testing.T) {
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"a","refresh_token":"r","token_type":"Bearer","expires_in":3600}`))
	}))
	defer google.Close()

	tokens := memTokens{}
	drive := gdrive.New(gdrive.Config{ClientID: "id", TokenURL: google.URL}, tokens, google.Client())
	cipher, err := secrets.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := New(memory.New(ids.New, time.Now), auth.NewService(memrepo.New(time.Now), nil, time.Now),
		StorageDeps{Drive: drive, StateCipher: cipher, Registry: storage.NewRegistry(drive)},
		slog.New(slog.NewTextHandler(io.Discard, nil))).Routes()
	victim, attacker := signUpAs(t, h, "a@example.com"), signUpAs(t, h, "b@example.com")

	stateFor := func(c *testClient) string {
		rec := c.do(t, "GET", "/v1/storage/drive/auth-url", nil)
		u, err := url.Parse(decodeInto[map[string]string](t, rec)["url"])
		if err != nil || u.Query().Get("state") == "" {
			t.Fatalf("auth-url: %d %s", rec.Code, rec.Body.String())
		}
		return u.Query().Get("state")
	}
	me := decodeInto[userPayload](t, victim.do(t, "GET", "/v1/me", nil)).ID
	expired, err := cipher.Encrypt([]byte(time.Now().Add(-time.Second).UTC().Format(time.RFC3339)), driveStateContext(me))
	if err != nil {
		t.Fatal(err)
	}

	for name, state := range map[string]string{
		"thiếu": "", "rác": "abc", "userID trần": me, "của người khác": stateFor(attacker),
		"hết hạn": base64.RawURLEncoding.EncodeToString(expired),
	} {
		if rec := victim.do(t, "POST", "/v1/storage/drive/link", map[string]any{"code": "x", "state": state}); rec.Code != 400 {
			t.Errorf("state %s: %d, muốn 400", name, rec.Code)
		}
	}
	if len(tokens) != 0 {
		t.Fatal("đã liên kết dù state không hợp lệ")
	}
	if rec := victim.do(t, "POST", "/v1/storage/drive/link", map[string]any{"code": "x", "state": stateFor(victim)}); rec.Code != 204 {
		t.Errorf("state hợp lệ: %d %s", rec.Code, rec.Body.String())
	}
	if tokens[me] != "r" {
		t.Error("chưa lưu refresh token")
	}
}

// TestSignInRateLimit đi qua HTTP: mã lỗi, Retry-After và địa chỉ lấy đúng chỗ.
func TestSignInRateLimit(t *testing.T) {
	srv := New(memory.New(ids.New, time.Now), auth.NewService(memrepo.New(time.Now), nil, time.Now),
		StorageDeps{}, slog.New(slog.DiscardHandler))
	srv.SetClientIP(func(r *http.Request) string { return r.Header.Get("X-Test-IP") })
	h := srv.Routes()

	signIn := func(ip string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1/auth/signin",
			strings.NewReader(`{"email":"a@example.com","password":"sai-mat-khau"}`))
		r.Header.Set("X-Test-IP", ip)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	for i := range 10 {
		if rec := signIn("203.0.113.5"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("lượt %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	rec := signIn("203.0.113.5")
	wantError(t, rec, http.StatusTooManyRequests, protocol.ErrCodeRateLimited)
	if s, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || s < 1 || s > 900 {
		t.Errorf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	if rec := signIn("203.0.113.6"); rec.Code != http.StatusUnauthorized {
		t.Errorf("địa chỉ khác bị vạ lây: %d", rec.Code)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("thiếu header bảo vệ: %v", rec.Header())
	}
}

func TestAuthBodyIsSmall(t *testing.T) {
	h := newTestServer()
	for _, path := range []string{"signup", "signin", "oidc"} {
		rec := do(t, h, "POST", "/v1/auth/"+path, map[string]any{"email": strings.Repeat("a", maxAuthBodyBytes)})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "too large") {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
}
