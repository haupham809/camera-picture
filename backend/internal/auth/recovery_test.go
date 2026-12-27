package auth_test

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/mail"
)

// racingRepo chen một việc vào đúng khoảnh khắc trước khi phiên hoặc phiếu được ghi.
type racingRepo struct {
	auth.Repo
	between func()
}

func (r *racingRepo) fire() {
	if f := r.between; f != nil {
		r.between = nil
		f()
	}
}

func (r *racingRepo) CreateSession(ctx context.Context, userID string, h []byte, exp time.Time) error {
	r.fire()
	return r.Repo.CreateSession(ctx, userID, h, exp)
}

func (r *racingRepo) CreateSignInChallenge(ctx context.Context, userID string, h []byte, exp, at time.Time) error {
	r.fire()
	return r.Repo.CreateSignInChallenge(ctx, userID, h, exp, at)
}

var eightDigits = regexp.MustCompile(`(?m)^\d{8}$`)

type mailFunc func(*mail.Message)

func (f mailFunc) Enqueue(_ string, p mail.Prepare) error {
	if m, err := p(context.Background()); err == nil && m != nil {
		f(m)
	}
	return nil
}

// Mật khẩu bị đặt lại SAU khi mật khẩu cũ vừa được chấp nhận nhưng TRƯỚC khi phiên được
// ghi: việc thu hồi không thấy phiên này, nên chính lượt đăng nhập phải tự huỷ.
func TestSignInLosesRaceWithPasswordReset(t *testing.T) {
	ctx := context.Background()
	const email, ip = "a@example.com", "192.0.2.1"
	const oldPw, newPw = "mat-khau-cu-du-dai", "mat-khau-moi-du-dai"
	e := newLinkEnv(t)
	repo := &racingRepo{Repo: e.repo}
	svc := auth.NewService(repo, nil, time.Now)
	_, user, err := svc.SignUpWithPassword(ctx, email, oldPw, "", ip)
	if err != nil {
		t.Fatal(err)
	}
	current := oldPw
	change := func(to string) func() {
		return func() {
			tok, _, err := auth.NewService(e.repo, nil, time.Now).SignInWithPassword(ctx, email, current, ip)
			if err != nil && !errors.Is(err, auth.ErrMFARequired) {
				t.Errorf("đăng nhập phụ: %v", err)
			}
			if err := svc.ChangePassword(ctx, user, tok, current, to, ip); err != nil {
				t.Errorf("đổi mật khẩu: %v", err)
			}
			current = to
		}
	}

	repo.between = change(newPw)
	if res, err := svc.SignIn(ctx, email, oldPw, ip); !errors.Is(err, auth.ErrWrongCredentials) || res.Token != "" {
		t.Errorf("đăng nhập thua cuộc đua: token=%q err=%v", res.Token, err)
	}

	setup, err := svc.SetupTOTP(ctx, user.ID, newPw, ip)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := auth.TOTPCode(setup.Secret, time.Now())
	if _, err := svc.ConfirmTOTP(ctx, user.ID, code, ip); err != nil {
		t.Fatal(err)
	}
	repo.between = change(oldPw)
	if res, err := svc.SignIn(ctx, email, newPw, ip); !errors.Is(err, auth.ErrWrongCredentials) || res.MFA != nil {
		t.Errorf("phiếu TOTP sinh sau khi mật khẩu đã đổi: %+v, %v", res.MFA, err)
	}
}

// Nối luồng này với quy tắc ghép của ADR 0002: "chỉ tự ghép khi CẢ HAI phía đã xác minh".
func TestVerifiedEmailFeedsLinkingRule(t *testing.T) {
	ctx := context.Background()
	const email, ip, pw = "a@example.com", "192.0.2.1", "mat-khau-du-dai-12"
	e := newLinkEnv(t)
	var last *mail.Message
	e.svc.SetMailer(mailFunc(func(m *mail.Message) { last = m }))
	code := func() string {
		t.Helper()
		if last == nil {
			t.Fatal("không có thư")
		}
		return eightDigits.FindString(last.Text)
	}
	google := func(sub string) (auth.User, error) {
		_, u, err := e.svc.SignInWithOIDC(ctx, auth.ProviderGoogle, e.mint(t, sub, email, true), linkNonce, "")
		return u, err
	}

	_, user, err := e.svc.SignUpWithPassword(ctx, email, pw, "", ip)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := google("g-1"); !errors.Is(err, auth.ErrLinkRequiresSignIn) {
		t.Fatalf("chưa xác minh mà đã ghép: %v", err)
	}

	// Kẻ đăng ký trước gắn Google của họ; chủ hộp thư đặt lại mật khẩu.
	if err := e.svc.LinkOIDC(ctx, user.ID, auth.ProviderGoogle, e.mint(t, "g-la", "khac@example.net", true), linkNonce); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestPasswordReset(ctx, email, ip); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ResetPassword(ctx, email, code(), "mat-khau-moi-du-dai", ip); err != nil {
		t.Fatal(err)
	}
	if _, u, err := e.svc.SignInWithOIDC(ctx, auth.ProviderGoogle,
		e.mint(t, "g-la", "khac@example.net", true), linkNonce, ""); err != nil || u.ID == user.ID {
		t.Errorf("Google của kẻ đăng ký trước vào được tài khoản: %q, %v", u.ID, err)
	}
	if u, err := google("g-1"); err != nil || u.ID != user.ID {
		t.Errorf("chủ hộp thư đã xác minh mà không ghép được: %q, %v", u.ID, err)
	}
}

// Ai đọc được hộp thư cũng lập được một tài khoản Google bằng email đó. Tự ghép nó vào
// tài khoản bật TOTP là đi vòng qua lớp thứ hai.
func TestTOTPAccountIsNotAutoLinked(t *testing.T) {
	ctx := context.Background()
	const email, ip, pw = "a@example.com", "192.0.2.1", "mat-khau-du-dai-12"
	e := newLinkEnv(t)
	var last *mail.Message
	e.svc.SetMailer(mailFunc(func(m *mail.Message) { last = m }))
	_, user, err := e.svc.SignUpWithPassword(ctx, email, pw, "", ip)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestEmailVerification(ctx, user, ip); err != nil {
		t.Fatal(err)
	}
	if user, err = e.svc.VerifyEmail(ctx, user, eightDigits.FindString(last.Text), ip); err != nil || !user.EmailVerified {
		t.Fatalf("xác minh: %+v, %v", user, err)
	}
	setup, err := e.svc.SetupTOTP(ctx, user.ID, pw, ip)
	if err != nil {
		t.Fatal(err)
	}
	code, _ := auth.TOTPCode(setup.Secret, time.Now())
	if _, err := e.svc.ConfirmTOTP(ctx, user.ID, code, ip); err != nil {
		t.Fatal(err)
	}

	tok := e.mint(t, "g-moi", email, true)
	if _, _, err := e.svc.SignInWithOIDC(ctx, auth.ProviderGoogle, tok, linkNonce, ""); !errors.Is(err, auth.ErrLinkRequiresSignIn) {
		t.Fatalf("tự ghép vào tài khoản bật TOTP: %v", err)
	}
	// Liên kết tường minh từ trong tài khoản thì vẫn được.
	if err := e.svc.LinkOIDC(ctx, user.ID, auth.ProviderGoogle, tok, linkNonce); err != nil {
		t.Fatal(err)
	}
	if _, u, err := e.svc.SignInWithOIDC(ctx, auth.ProviderGoogle, tok, linkNonce, ""); err != nil || u.ID != user.ID {
		t.Errorf("sau khi tự liên kết: %q, %v", u.ID, err)
	}
}
