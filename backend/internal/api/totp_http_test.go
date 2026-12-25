package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func newTOTPServer(repo auth.Repo, now func() time.Time) http.Handler {
	n := 0
	mem := memory.New(func() string { n++; return fmt.Sprintf("id-%03d", n) }, now)
	svc := auth.NewService(repo, map[auth.Provider]*auth.Verifier{}, now)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(mem, svc, StorageDeps{}, log)
	srv.SetClientIP(func(r *http.Request) string {
		if ip := r.Header.Get("X-Test-IP"); ip != "" {
			return ip
		}
		return remoteIP(r)
	})
	return srv.Routes()
}

func postWithIP(t *testing.T, h http.Handler, ip, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	req := httptest.NewRequest("POST", path, bytes.NewReader(b))
	req.Header.Set("X-Test-IP", ip)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func totpCodeAt(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	c, err := auth.TOTPCode(secret, at)
	if err != nil {
		t.Fatalf("tính mã TOTP: %v", err)
	}
	return c
}

// TestTOTPFlowHTTP đi hết vòng đời qua HTTP: bật, xác nhận, đăng nhập hai nhịp,
// sai mã, phát lại, mã dự phòng dùng một lần, tạo lại mã, tắt.
func TestTOTPFlowHTTP(t *testing.T) {
	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }
	h := newTOTPServer(memrepo.New(clock), clock)
	c := signUpAs(t, h, "totp@example.com")
	const password = "mat-khau-du-dai-12"

	// Trạng thái ban đầu: tắt.
	rec := c.do(t, "GET", "/v1/auth/totp", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET totp: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("thiếu Cache-Control: no-store ở GET /v1/auth/totp")
	}
	st := decodeInto[totpStatusResponse](t, rec)
	if st.Enabled || st.Pending || st.BackupCodesRemaining != 0 {
		t.Fatalf("trạng thái ban đầu = %+v", st)
	}

	// setup sai mật khẩu hiện tại → 401; đúng → bí mật + URI.
	if rec := c.do(t, "POST", "/v1/auth/totp/setup", map[string]any{"password": "sai-mat-khau-dai"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("setup sai mật khẩu: %d %s", rec.Code, rec.Body.String())
	}
	rec = c.do(t, "POST", "/v1/auth/totp/setup", map[string]any{"password": password})
	if rec.Code != http.StatusOK {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("thiếu Cache-Control: no-store ở setup")
	}
	setup := decodeInto[totpSetupResponse](t, rec)
	if setup.Secret == "" || !strings.HasPrefix(setup.URI, "otpauth://totp/hfoto:totp@example.com?") ||
		!strings.Contains(setup.URI, "secret="+setup.Secret) {
		t.Fatalf("setup = %+v", setup)
	}
	if st := decodeInto[totpStatusResponse](t, c.do(t, "GET", "/v1/auth/totp", nil)); !st.Pending || st.Enabled {
		t.Fatalf("sau setup trạng thái = %+v, muốn pending", st)
	}

	// Xác nhận: mã sai 401, mã đúng 200 kèm 10 mã dự phòng.
	if rec := c.do(t, "POST", "/v1/auth/totp/confirm", map[string]any{"code": wrongCode(t, setup.Secret, now)}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("confirm mã sai: %d %s", rec.Code, rec.Body.String())
	}
	rec = c.do(t, "POST", "/v1/auth/totp/confirm", map[string]any{"code": totpCodeAt(t, setup.Secret, now)})
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
	backup := decodeInto[totpConfirmResponse](t, rec).BackupCodes
	if len(backup) != 10 {
		t.Fatalf("nhận %d mã dự phòng, muốn 10", len(backup))
	}
	if st := decodeInto[totpStatusResponse](t, c.do(t, "GET", "/v1/auth/totp", nil)); !st.Enabled || st.Pending || st.BackupCodesRemaining != 10 {
		t.Fatalf("sau confirm trạng thái = %+v", st)
	}

	// Sai mật khẩu vẫn là 401 giống hệt email chưa đăng ký — không lộ TOTP.
	wrongPass := do(t, h, "POST", "/v1/auth/signin", map[string]any{"email": "totp@example.com", "password": "sai-mat-khau-dai"})
	noAccount := do(t, h, "POST", "/v1/auth/signin", map[string]any{"email": "chua-dang-ky@example.com", "password": "sai-mat-khau-dai"})
	if wrongPass.Code != http.StatusUnauthorized || wrongPass.Body.String() != noAccount.Body.String() {
		t.Fatalf("sai mật khẩu khác email lạ:\n  %d %s\n  %d %s", wrongPass.Code, wrongPass.Body, noAccount.Code, noAccount.Body)
	}

	// Đúng mật khẩu → 200 mfaRequired, KHÔNG có token.
	signIn := func() map[string]any {
		t.Helper()
		rec := do(t, h, "POST", "/v1/auth/signin", map[string]any{"email": "totp@example.com", "password": password})
		if rec.Code != http.StatusOK {
			t.Fatalf("signin: %d %s", rec.Code, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Error("thiếu Cache-Control: no-store ở signin")
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("giải mã signin: %v", err)
		}
		return out
	}
	mfa := signIn()
	if mfa["mfaRequired"] != true {
		t.Fatalf("signin = %v, muốn mfaRequired", mfa)
	}
	if _, ok := mfa["token"]; ok {
		t.Fatal("signin trả token khi còn thiếu TOTP")
	}
	ticket, _ := mfa["ticket"].(string)
	if ticket == "" {
		t.Fatal("thiếu ticket")
	}
	methods := fmt.Sprint(mfa["methods"])
	if methods != "[totp backup_code]" {
		t.Errorf("methods = %v", mfa["methods"])
	}

	// Mã sai → 401; mã dùng để xác nhận (đã tiêu) → 401 phát lại; phiếu lạ → 401
	// cùng một thân; phiếu hết hạn → 401 cùng một thân.
	badCode := wrongCode(t, setup.Secret, now)
	wrong := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": ticket, "code": badCode})
	wantError(t, wrong, http.StatusUnauthorized, protocol.ErrCodeUnauthorized)
	replayConfirm := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": ticket, "code": totpCodeAt(t, setup.Secret, now)})
	wantError(t, replayConfirm, http.StatusUnauthorized, protocol.ErrCodeUnauthorized)
	unknown := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": "phieu-khong-ton-tai", "code": badCode})
	if unknown.Code != wrong.Code || unknown.Body.String() != wrong.Body.String() {
		t.Errorf("phiếu lạ khác mã sai:\n  %d %s\n  %d %s", unknown.Code, unknown.Body, wrong.Code, wrong.Body)
	}
	if unknown.Header().Get("Cache-Control") != "no-store" {
		t.Error("thiếu Cache-Control: no-store ở signin/totp")
	}

	expiredTicket, _ := signIn()["ticket"].(string)
	now = now.Add(auth.ChallengeTTL + time.Second)
	expired := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": expiredTicket, "code": totpCodeAt(t, setup.Secret, now)})
	if expired.Code != wrong.Code || expired.Body.String() != wrong.Body.String() {
		t.Errorf("phiếu hết hạn khác mã sai:\n  %d %s\n  %d %s", expired.Code, expired.Body, wrong.Code, wrong.Body)
	}

	// Mã đúng → token dùng được trên /v1/me.
	now = now.Add(30 * time.Second) // sang bước mới để mã không trùng bước xác nhận
	tk := signIn()["ticket"].(string)
	code := totpCodeAt(t, setup.Secret, now)
	rec = do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": tk, "code": code})
	if rec.Code != http.StatusOK {
		t.Fatalf("signin/totp mã đúng: %d %s", rec.Code, rec.Body.String())
	}
	token := decodeInto[authResponse](t, rec).Token
	if token == "" {
		t.Fatal("signin/totp không trả token")
	}
	if rec := doAuth(t, h, token, "GET", "/v1/me", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "totp@example.com") {
		t.Fatalf("/v1/me với token TOTP: %d %s", rec.Code, rec.Body.String())
	}

	// Phát lại cùng mã ở phiếu mới → 401.
	tk = signIn()["ticket"].(string)
	if rec := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": tk, "code": code}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("phát lại mã: %d %s", rec.Code, rec.Body.String())
	}

	// Mã dự phòng trên cùng phiếu đó (còn 3 lượt) → token; dùng lại → 401.
	rec = do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": tk, "backupCode": backup[0]})
	if rec.Code != http.StatusOK {
		t.Fatalf("signin/totp mã dự phòng: %d %s", rec.Code, rec.Body.String())
	}
	tk = signIn()["ticket"].(string)
	if rec := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": tk, "backupCode": backup[0]}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("dùng lại mã dự phòng: %d %s", rec.Code, rec.Body.String())
	}

	// Tạo lại mã dự phòng cần mã TOTP hiện tại.
	now = now.Add(30 * time.Second)
	rec = c.do(t, "POST", "/v1/auth/totp/backup-codes", map[string]any{"code": totpCodeAt(t, setup.Secret, now)})
	if rec.Code != http.StatusOK {
		t.Fatalf("tạo lại mã dự phòng: %d %s", rec.Code, rec.Body.String())
	}
	fresh := decodeInto[totpConfirmResponse](t, rec).BackupCodes
	if len(fresh) != 10 || fresh[0] == backup[0] {
		t.Fatalf("mã dự phòng mới = %d mã", len(fresh))
	}
	// Mã cũ vô hiệu; mã mới dùng được.
	tk = signIn()["ticket"].(string)
	if rec := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": tk, "backupCode": backup[1]}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("mã dự phòng cũ còn dùng được: %d %s", rec.Code, rec.Body.String())
	}
	rec = do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": tk, "backupCode": fresh[0]})
	if rec.Code != http.StatusOK {
		t.Fatalf("mã dự phòng mới: %d %s", rec.Code, rec.Body.String())
	}

	// Tắt bằng mật khẩu → 204, mã dự phòng mất, đăng nhập mật khẩu trả token ngay.
	if rec := c.do(t, "POST", "/v1/auth/totp/disable", map[string]any{"password": "sai-mat-khau-dai"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tắt sai mật khẩu: %d %s", rec.Code, rec.Body.String())
	}
	if rec := c.do(t, "POST", "/v1/auth/totp/disable", map[string]any{"password": password}); rec.Code != http.StatusNoContent {
		t.Fatalf("tắt: %d %s", rec.Code, rec.Body.String())
	}
	if st := decodeInto[totpStatusResponse](t, c.do(t, "GET", "/v1/auth/totp", nil)); st.Enabled || st.Pending || st.BackupCodesRemaining != 0 {
		t.Fatalf("sau tắt trạng thái = %+v", st)
	}
	rec = do(t, h, "POST", "/v1/auth/signin", map[string]any{"email": "totp@example.com", "password": password})
	if rec.Code != http.StatusOK {
		t.Fatalf("đăng nhập sau khi tắt: %d %s", rec.Code, rec.Body.String())
	}
	var plain authResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &plain); err != nil || plain.Token == "" {
		t.Fatalf("sau khi tắt phải trả token ngay: %s (%v)", rec.Body.String(), err)
	}
}

// totpOffRepo mô phỏng bản Postgres không có STORAGE_SECRET_KEY.
type totpOffRepo struct{ *memrepo.Repo }

func (totpOffRepo) TOTPConfigured() bool { return false }

// TestTOTPNotConfiguredHTTP: thiếu khoá mã hoá thì các endpoint TOTP trả 501
// not_configured (client ẩn phần bảo mật), không bao giờ ghi bí mật dạng thô.
func TestTOTPNotConfiguredHTTP(t *testing.T) {
	h := newTOTPServer(totpOffRepo{memrepo.New(time.Now)}, time.Now)
	c := signUpAs(t, h, "plain@example.com")

	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/v1/auth/totp", nil},
		{"POST", "/v1/auth/totp/setup", map[string]any{"password": "mat-khau-du-dai-12"}},
		{"POST", "/v1/auth/totp/confirm", map[string]any{"code": "123456"}},
		{"POST", "/v1/auth/totp/disable", map[string]any{"password": "mat-khau-du-dai-12"}},
		{"POST", "/v1/auth/totp/backup-codes", map[string]any{"code": "123456"}},
	} {
		rec := c.do(t, tc.method, tc.path, tc.body)
		wantError(t, rec, http.StatusNotImplemented, protocol.ErrCodeNotConfigured)
	}

	// Đăng nhập mật khẩu của tài khoản chưa bật TOTP vẫn chạy.
	rec := do(t, h, "POST", "/v1/auth/signin", map[string]any{"email": "plain@example.com", "password": "mat-khau-du-dai-12"})
	if rec.Code != http.StatusOK || decodeInto[authResponse](t, rec).Token == "" {
		t.Fatalf("signin khi thiếu khoá TOTP: %d %s", rec.Code, rec.Body.String())
	}
}

// TestTOTPCodeAttemptsShareRateLimitHTTP: lượt thử mã tính chung bộ đếm với lượt
// thử mật khẩu, trả 429 kèm Retry-After.
func TestTOTPCodeAttemptsShareRateLimitHTTP(t *testing.T) {
	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }
	h := newTOTPServer(memrepo.New(clock), clock)
	c := signUpAs(t, h, "limited@example.com")
	const password = "mat-khau-du-dai-12"

	setup := decodeInto[totpSetupResponse](t, c.do(t, "POST", "/v1/auth/totp/setup", map[string]any{"password": password}))
	if rec := c.do(t, "POST", "/v1/auth/totp/confirm", map[string]any{"code": totpCodeAt(t, setup.Secret, now)}); rec.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}

	// 2 phiếu × 5 mã sai = 10 lượt sai, chạm trần cặp địa chỉ–tài khoản.
	for i := range 10 {
		rec := do(t, h, "POST", "/v1/auth/signin", map[string]any{"email": "limited@example.com", "password": password})
		if rec.Code != http.StatusOK {
			t.Fatalf("signin %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
		ticket := decodeInto[map[string]any](t, rec)["ticket"].(string)
		bad := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": ticket, "code": "000000"})
		if bad.Code != http.StatusUnauthorized {
			t.Fatalf("lượt mã sai %d: %d %s", i+1, bad.Code, bad.Body.String())
		}
	}
	rec := do(t, h, "POST", "/v1/auth/signin", map[string]any{"email": "limited@example.com", "password": password})
	wantError(t, rec, http.StatusTooManyRequests, protocol.ErrCodeRateLimited)
	if rec.Header().Get("Retry-After") == "" {
		t.Error("thiếu Retry-After")
	}
	// Phiếu lạ chỉ tính theo địa chỉ (trần cao hơn), nên vẫn là 401.
	if rec := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": "phieu-bat-ky", "code": "000000"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("phiếu lạ sau khi chạm trần cặp: %d %s", rec.Code, rec.Body.String())
	}
	// Lấy một phiếu thật từ địa chỉ khác (cặp mới), rồi thử mã từ địa chỉ đang bị
	// chặn: phải là 429 — mã thử dùng chung bộ đếm với mật khẩu.
	rec = postWithIP(t, h, "192.0.2.99", "/v1/auth/signin",
		map[string]any{"email": "limited@example.com", "password": password})
	if rec.Code != http.StatusOK {
		t.Fatalf("signin địa chỉ khác: %d %s", rec.Code, rec.Body.String())
	}
	ticket := decodeInto[map[string]any](t, rec)["ticket"].(string)
	rec = postWithIP(t, h, "192.0.2.1", "/v1/auth/signin/totp", map[string]any{"ticket": ticket, "code": "000000"})
	wantError(t, rec, http.StatusTooManyRequests, protocol.ErrCodeRateLimited)
	if rec.Header().Get("Retry-After") == "" {
		t.Error("thiếu Retry-After ở signin/totp")
	}
}

func TestTOTPSignInBodyIsSmall(t *testing.T) {
	h := newTOTPServer(memrepo.New(time.Now), time.Now)
	rec := do(t, h, "POST", "/v1/auth/signin/totp", map[string]any{"ticket": strings.Repeat("a", maxAuthBodyBytes)})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "too large") {
		t.Errorf("signin/totp body lớn: %d %s", rec.Code, rec.Body)
	}
}

func wrongCode(t *testing.T, secret string, at time.Time) string {
	t.Helper()
	right := totpCodeAt(t, secret, at)
	for _, c := range []string{"000000", "111111", "222222"} {
		if c != right {
			return c
		}
	}
	t.Fatal("không chọn được mã sai")
	return ""
}
