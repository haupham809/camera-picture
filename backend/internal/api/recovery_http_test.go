package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/mail"
	"github.com/hauph/camera/backend/internal/mail/smtptest"
	"github.com/hauph/camera/backend/internal/store/memory"
)

// lockedBuffer gom log của các worker chạy song song.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type mailEnv struct {
	h    http.Handler
	box  *smtptest.Server
	logs *lockedBuffer
	repo *memrepo.Repo
}

// newMailServer nối server với một máy chủ SMTP giả qua đúng Client và Queue của production.
func newMailServer(t *testing.T, opts smtptest.Options) *mailEnv {
	t.Helper()
	box := smtptest.Start(t, opts)
	client, err := mail.New(mail.Config{Host: box.Host, Port: box.Port, From: "hfoto <no-reply@example.com>", Security: mail.NoTLS})
	if err != nil {
		t.Fatal(err)
	}
	logs := &lockedBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	queue := mail.NewQueue(client, log)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		_ = queue.Shutdown(ctx)
	})
	repo := memrepo.New(time.Now)
	// Các test HTTP chạy song song dưới -race: băm cost production làm đầy hashGate và
	// trả 503 busy trên CI chậm. Chi phí băm production được kiểm riêng ở package auth.
	svc := auth.NewService(repo, nil, time.Now).WithHashCost(bcrypt.MinCost)
	svc.SetMailer(queue)
	srv := New(memory.New(func() string { return "id" }, time.Now), svc, StorageDeps{}, log)
	srv.SetClientIP(func(r *http.Request) string {
		if ip := r.Header.Get("X-Test-IP"); ip != "" {
			return ip
		}
		return remoteIP(r)
	})
	return &mailEnv{h: srv.Routes(), box: box, logs: logs, repo: repo}
}

const testPassword = "mat-khau-du-dai-12"

// seedUser tạo tài khoản với mật khẩu băm ở mức rẻ nhất; service trong test cũng
// dùng cùng mức này để tránh làm đầy hashGate khi chạy song song.
func seedUser(t *testing.T, repo *memrepo.Repo, email string, verified bool) {
	t.Helper()
	ctx := context.Background()
	u, err := repo.CreateUser(ctx, email, "Người Dùng", verified)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetPasswordHash(ctx, u.ID, hash); err != nil {
		t.Fatal(err)
	}
	if err := repo.LinkIdentity(ctx, auth.IdentityRecord{
		UserID: u.ID, Provider: auth.ProviderPassword, Subject: email, Email: email,
	}); err != nil {
		t.Fatal(err)
	}
}

func signInWith(t *testing.T, h http.Handler, email, password string) *testClient {
	t.Helper()
	rec := do(t, h, "POST", "/v1/auth/signin", map[string]string{"email": email, "password": password})
	if rec.Code != http.StatusOK {
		t.Fatalf("đăng nhập %s: %d %s", email, rec.Code, rec.Body)
	}
	return &testClient{h: h, token: decodeInto[authResponse](t, rec).Token}
}

// Các test dưới đây chạy song song: chúng độc lập hoàn toàn và một package test có hạn
// 10 phút, trong khi mỗi phép bcrypt ở mức production tốn vài giây khi bật -race.

func TestVerifyEmailOverSMTP(t *testing.T) {
	t.Parallel()
	env := newMailServer(t, smtptest.Options{})
	const email = "verify@example.com"
	seedUser(t, env.repo, email, false)
	c := signInWith(t, env.h, email, testPassword)

	if got := decodeInto[map[string]bool](t, do(t, env.h, "GET", "/v1/auth/providers", nil)); !got["email"] {
		t.Errorf("providers = %v, thiếu email", got)
	}
	if got := decodeInto[mePayload](t, c.do(t, "GET", "/v1/me", nil)); !got.HasPassword || got.EmailVerified || got.Email != email {
		t.Errorf("me = %+v", got)
	}

	if rec := c.do(t, "POST", "/v1/auth/email/verify/send", nil); rec.Code != http.StatusAccepted {
		t.Fatalf("xin mã xác minh: %d %s", rec.Code, rec.Body)
	}
	m := env.box.Wait(t, 1)
	verify := m.Code(t)
	if m.To != email || strings.Contains(m.Subject, verify) || !strings.Contains(m.HTML, verify) {
		t.Errorf("thư xác minh: tới %q, tiêu đề %q", m.To, m.Subject)
	}
	// Tên do người đăng ký tự gõ, có thể là nội dung lừa đảo gửi tới hộp thư người khác.
	if strings.Contains(m.Raw+m.Text+m.HTML, "Người Dùng") {
		t.Error("thư chứa tên do người dùng tự đặt")
	}
	if rec := c.do(t, "POST", "/v1/auth/email/verify", map[string]string{"code": "abc"}); rec.Code != http.StatusUnauthorized {
		t.Errorf("mã rác: %d", rec.Code)
	}
	rec := c.do(t, "POST", "/v1/auth/email/verify", map[string]string{"code": verify})
	if rec.Code != http.StatusOK || !decodeInto[userPayload](t, rec).EmailVerified {
		t.Fatalf("xác minh: %d %s", rec.Code, rec.Body)
	}
	if rec := c.do(t, "POST", "/v1/auth/email/verify/send", nil); rec.Code != http.StatusConflict {
		t.Errorf("xin mã khi đã xác minh: %d", rec.Code)
	}
	for _, secret := range []string{verify, email} {
		if strings.Contains(env.logs.String(), secret) {
			t.Errorf("log chứa %q:\n%s", secret, env.logs)
		}
	}
}

func TestPasswordResetOverSMTP(t *testing.T) {
	t.Parallel()
	env := newMailServer(t, smtptest.Options{})
	const email, newPw = "reset@example.com", "mat-khau-moi-du-dai"
	seedUser(t, env.repo, email, false)
	old := signInWith(t, env.h, email, testPassword)

	if rec := do(t, env.h, "POST", "/v1/auth/password/forgot", map[string]string{"email": email}); rec.Code != http.StatusAccepted {
		t.Fatalf("quên mật khẩu: %d %s", rec.Code, rec.Body)
	}
	reset := env.box.Wait(t, 1).Code(t)
	body := map[string]string{"email": email, "code": reset, "newPassword": newPw}
	if rec := do(t, env.h, "POST", "/v1/auth/password/reset", body); rec.Code != http.StatusNoContent {
		t.Fatalf("đặt lại: %d %s", rec.Code, rec.Body)
	}
	if rec := old.do(t, "GET", "/v1/me", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("phiên cũ sau khi đặt lại: %d", rec.Code)
	}
	if rec := do(t, env.h, "POST", "/v1/auth/password/reset", body); rec.Code != http.StatusUnauthorized {
		t.Errorf("dùng lại mã: %d", rec.Code)
	}
	env.box.Wait(t, 2) // thư báo

	rec := do(t, env.h, "POST", "/v1/auth/signin", map[string]string{"email": email, "password": newPw})
	if rec.Code != http.StatusOK || !decodeInto[authResponse](t, rec).User.EmailVerified {
		t.Fatalf("đăng nhập bằng mật khẩu mới: %d %s", rec.Code, rec.Body)
	}
	for _, secret := range []string{reset, email, testPassword, newPw} {
		if strings.Contains(env.logs.String(), secret) {
			t.Errorf("log chứa %q:\n%s", secret, env.logs)
		}
	}
}

func TestChangePasswordOverSMTP(t *testing.T) {
	t.Parallel()
	env := newMailServer(t, smtptest.Options{})
	const email, newPw = "change@example.com", "mat-khau-moi-du-dai"
	seedUser(t, env.repo, email, true)
	here := signInWith(t, env.h, email, testPassword)
	there := signInWith(t, env.h, email, testPassword)

	change := map[string]string{"currentPassword": "sai-mat-khau-dai", "newPassword": newPw}
	if rec := here.do(t, "POST", "/v1/auth/password/change", change); rec.Code != http.StatusUnauthorized {
		t.Errorf("đổi với mật khẩu sai: %d", rec.Code)
	}
	change["currentPassword"] = testPassword
	if rec := here.do(t, "POST", "/v1/auth/password/change", change); rec.Code != http.StatusNoContent {
		t.Fatalf("đổi mật khẩu: %d %s", rec.Code, rec.Body)
	}
	if rec := here.do(t, "GET", "/v1/me", nil); rec.Code != http.StatusOK {
		t.Errorf("phiên đang dùng bị đá ra sau khi đổi: %d", rec.Code)
	}
	if rec := there.do(t, "GET", "/v1/me", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("phiên máy khác còn sống sau khi đổi: %d", rec.Code)
	}
	env.box.Wait(t, 1) // thư báo
	for _, secret := range []string{email, testPassword, newPw} {
		if strings.Contains(env.logs.String(), secret) {
			t.Errorf("log chứa %q:\n%s", secret, env.logs)
		}
	}
}

// Kẻ dò email chỉ thấy hai câu trả lời y hệt nhau, kể cả khi máy chủ thư đang chết: việc
// gửi nằm ngoài request nên lỗi và độ trễ của nó không lộ ra.
func TestRecoveryDoesNotRevealAccounts(t *testing.T) {
	t.Parallel()
	env := newMailServer(t, smtptest.Options{Respond: func(cmd string) string {
		if strings.HasPrefix(cmd, "RCPT") {
			time.Sleep(2 * time.Second)
			return "550 5.1.1 " + cmd
		}
		return ""
	}})
	const known, unknown = "co-that@example.com", "khong-co@example.com"
	seedUser(t, env.repo, known, true)

	same := func(what, path string, body func(email string) any, want int) {
		t.Helper()
		var recs []*httptest.ResponseRecorder
		for i, email := range []string{known, unknown} {
			start := time.Now()
			recs = append(recs, postWithIP(t, env.h, "198.51.100."+string(rune('1'+i)), path, body(email)))
			if d := time.Since(start); want == http.StatusAccepted && d > time.Second {
				t.Errorf("%s: phản hồi mất %v, có vẻ đợi gửi thư", what, d)
			}
		}
		a, b := recs[0], recs[1]
		if a.Code != want || b.Code != want || a.Body.String() != b.Body.String() || !reflect.DeepEqual(a.Header(), b.Header()) {
			t.Errorf("%s khác nhau: %d %s %v / %d %s %v", what,
				a.Code, a.Body, a.Header(), b.Code, b.Body, b.Header())
		}
	}
	forgot := func(email string) any { return map[string]string{"email": email} }
	same("xin mã", "/v1/auth/password/forgot", forgot, http.StatusAccepted)
	same("mã sai", "/v1/auth/password/reset", func(email string) any {
		return map[string]string{"email": email, "code": "00000000", "newPassword": "mat-khau-moi-du-dai"}
	}, http.StatusUnauthorized)
	same("xin mã lần 2", "/v1/auth/password/forgot", forgot, http.StatusAccepted)
	same("xin mã lần 3", "/v1/auth/password/forgot", forgot, http.StatusAccepted)

	for _, email := range []string{known, unknown} {
		ip := map[string]string{known: "198.51.100.1", unknown: "198.51.100.2"}[email]
		rec := postWithIP(t, env.h, ip, "/v1/auth/password/forgot", forgot(email))
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s lần 4: %d", email, rec.Code)
		}
	}
	if rec := do(t, env.h, "POST", "/v1/auth/password/forgot", forgot("a@example.com\r\nBcc: b@example.com")); rec.Code != http.StatusBadRequest {
		t.Errorf("email chèn header: %d", rec.Code)
	}

	deadline := time.Now().Add(15 * time.Second)
	for !strings.Contains(env.logs.String(), "không gửi được thư") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	for _, c := range env.box.Commands() {
		if strings.Contains(c, unknown) {
			t.Error("đã thử gửi thư cho email không có tài khoản")
		}
	}
	if out := env.logs.String(); !strings.Contains(out, "550 5.1.1") || strings.Contains(out, known) {
		t.Errorf("log phải có mã lỗi và không có địa chỉ:\n%s", out)
	}
}

func TestRecoveryNotConfigured(t *testing.T) {
	t.Parallel()
	h := newTestServer()
	c := signUpAs(t, h, "a@example.com")
	if got := decodeInto[map[string]bool](t, do(t, h, "GET", "/v1/auth/providers", nil)); got["email"] {
		t.Error("providers báo có email khi chưa cấu hình")
	}
	for path, body := range map[string]any{
		"/v1/auth/password/forgot":   map[string]string{"email": "a@example.com"},
		"/v1/auth/password/reset":    map[string]string{"email": "a@example.com", "code": "12345678", "newPassword": "mat-khau-moi-du-dai"},
		"/v1/auth/email/verify/send": nil,
		"/v1/auth/email/verify":      map[string]string{"code": "12345678"},
	} {
		if rec := c.do(t, "POST", path, body); rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), "not_configured") {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	// Đổi mật khẩu không cần email.
	rec := c.do(t, "POST", "/v1/auth/password/change",
		map[string]string{"currentPassword": testPassword, "newPassword": "mat-khau-moi-du-dai"})
	if rec.Code != http.StatusNoContent {
		t.Errorf("đổi mật khẩu khi không có SMTP: %d %s", rec.Code, rec.Body)
	}
}
