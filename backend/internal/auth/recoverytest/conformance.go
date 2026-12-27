// Package recoverytest chạy CÙNG một bộ kịch bản đặt lại mật khẩu và xác minh email trên
// bản lưu trong bộ nhớ và bản Postgres. Cùng lý do với totptest.
package recoverytest

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/mail"
)

const (
	oldPassword = "mat-khau-cu-du-dai"
	newPassword = "mat-khau-moi-du-dai"
	ip          = "192.0.2.10"
)

type Factory func(t *testing.T, now func() time.Time) auth.Repo

// inbox gửi thư ngay tại chỗ và giữ lại để đọc mã. full giả lập hàng đợi đầy.
type inbox struct {
	mu    sync.Mutex
	mails []mail.Message
	full  bool
}

func (b *inbox) Enqueue(_ string, prepare mail.Prepare) error {
	if b.full {
		return mail.ErrQueueFull
	}
	m, err := prepare(context.Background())
	if err != nil || m == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.mails = append(b.mails, *m)
	return nil
}

func (b *inbox) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.mails)
}

type env struct {
	t     *testing.T
	ctx   context.Context
	svc   *auth.Service
	repo  auth.Repo
	inbox *inbox
	mu    sync.Mutex
	at    time.Time
}

func (e *env) now() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.at
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.at = e.at.Add(d)
}

func newEnv(t *testing.T, factory Factory) *env {
	t.Helper()
	e := &env{t: t, ctx: context.Background(), inbox: &inbox{}, at: time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)}
	e.repo = factory(t, e.now)
	e.svc = auth.NewService(e.repo, nil, e.now)
	e.svc.SetMailer(e.inbox)
	return e
}

func (e *env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

var oldHash, _ = bcrypt.GenerateFromPassword([]byte(oldPassword), bcrypt.MinCost)

// user tạo tài khoản. withPassword = false là tài khoản chỉ có Google.
func (e *env) user(email string, verified, withPassword bool) auth.User {
	e.t.Helper()
	u, err := e.repo.CreateUser(e.ctx, email, "Người Dùng", verified)
	e.must(err)
	if withPassword {
		e.must(e.repo.SetPasswordHash(e.ctx, u.ID, oldHash))
		e.must(e.repo.LinkIdentity(e.ctx, auth.IdentityRecord{
			UserID: u.ID, Provider: auth.ProviderPassword, Subject: email, Email: email}))
	}
	return u
}

func (e *env) google(u auth.User, sub string) {
	e.t.Helper()
	e.must(e.repo.LinkIdentity(e.ctx, auth.IdentityRecord{
		UserID: u.ID, Provider: auth.ProviderGoogle, Subject: sub, Email: "nguoi-la@example.net"}))
}

func (e *env) hasGoogle(u auth.User) bool {
	e.t.Helper()
	ids, err := e.repo.IdentitiesOf(e.ctx, u.ID)
	e.must(err)
	for _, id := range ids {
		if id.Provider == auth.ProviderGoogle {
			return true
		}
	}
	return false
}

func (e *env) signIn(email, password string) auth.SignInResult {
	e.t.Helper()
	res, err := e.svc.SignIn(e.ctx, email, password, ip)
	e.must(err)
	return res
}

func (e *env) alive(token string) bool {
	_, err := e.svc.Authenticate(e.ctx, token)
	return err == nil
}

var codeLine = regexp.MustCompile(`(?m)^\d{8}$`)

// lastCode đọc mã trong thư mới nhất.
func (e *env) lastCode() string {
	e.t.Helper()
	if e.inbox.count() == 0 {
		e.t.Fatal("không có thư nào")
	}
	code := codeLine.FindString(e.inbox.mails[len(e.inbox.mails)-1].Text)
	if code == "" {
		e.t.Fatal("thư mới nhất không có mã")
	}
	return code
}

func (e *env) forgot(email string) string {
	e.t.Helper()
	e.must(e.svc.RequestPasswordReset(e.ctx, email, ip))
	return e.lastCode()
}

func (e *env) reset(email, code, password string) error {
	return e.svc.ResetPassword(e.ctx, email, code, password, ip)
}

func (e *env) enableTOTP(u auth.User, password string) string {
	e.t.Helper()
	setup, err := e.svc.SetupTOTP(e.ctx, u.ID, password, ip)
	e.must(err)
	code, err := auth.TOTPCode(setup.Secret, e.now())
	e.must(err)
	_, err = e.svc.ConfirmTOTP(e.ctx, u.ID, code, ip)
	e.must(err)
	return setup.Secret
}

func (e *env) wantErr(what string, got, want error) {
	e.t.Helper()
	if !errors.Is(got, want) {
		e.t.Errorf("%s: %v, muốn %v", what, got, want)
	}
}

func wrong(code string) string {
	if code[0] == '9' {
		return "0" + code[1:]
	}
	return string(code[0]+1) + code[1:]
}

func Run(t *testing.T, factory Factory) {
	t.Run("đặt lại: thu hồi phiên, xác minh email, báo cho chủ tài khoản", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", false, true)
		old := e.signIn(u.Email, oldPassword).Token

		code := e.forgot(" A@Example.com ")
		e.wantErr("mã sai", e.reset(u.Email, wrong(code), newPassword), auth.ErrEmailCodeInvalid)
		if !e.alive(old) {
			t.Error("mã sai mà phiên đã mất")
		}
		e.wantErr("mật khẩu yếu", e.reset(u.Email, code, "ngan"), auth.ErrWeakPassword)
		e.must(e.reset(u.Email, code[:4]+" - "+code[4:], newPassword))

		if e.alive(old) {
			t.Error("phiên cũ còn sống sau khi đặt lại mật khẩu")
		}
		if _, err := e.svc.SignIn(e.ctx, u.Email, oldPassword, ip); !errors.Is(err, auth.ErrWrongCredentials) {
			t.Errorf("mật khẩu cũ: %v", err)
		}
		if res := e.signIn(u.Email, newPassword); !res.User.EmailVerified {
			t.Error("đọc được mã trong hộp thư mà email vẫn chưa xác minh")
		}
		e.wantErr("dùng lại mã", e.reset(u.Email, code, newPassword), auth.ErrEmailCodeInvalid)
		if n := e.inbox.count(); n != 2 {
			t.Fatalf("%d thư, muốn 2 (mã và thư báo)", n)
		}
		if m := e.inbox.mails[1]; m.To != u.Email || codeLine.MatchString(m.Text) {
			t.Errorf("thư báo đổi mật khẩu = %+v", m)
		}
	})

	t.Run("mã hết hạn, bị thay, hết lượt", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", true, true)

		code := e.forgot(u.Email)
		e.advance(auth.EmailCodeTTL)
		e.wantErr("hết hạn", e.reset(u.Email, code, newPassword), auth.ErrEmailCodeInvalid)

		first := e.forgot(u.Email)
		second := e.forgot(u.Email)
		if first != second {
			e.wantErr("mã cũ", e.reset(u.Email, first, newPassword), auth.ErrEmailCodeInvalid)
		}
		for range auth.MaxEmailCodeAttempts {
			_ = e.reset(u.Email, wrong(second), newPassword)
		}
		e.wantErr("hết lượt thì mã đúng cũng vô dụng", e.reset(u.Email, second, newPassword), auth.ErrEmailCodeInvalid)
	})

	t.Run("mã gắn với mục đích và với tài khoản", func(t *testing.T) {
		e := newEnv(t, factory)
		a := e.user("a@example.com", false, true)
		b := e.user("b@example.com", false, true)

		e.must(e.svc.RequestEmailVerification(e.ctx, a, ip))
		verify := e.lastCode()
		e.wantErr("mã xác minh dùng để đặt lại mật khẩu", e.reset(a.Email, verify, newPassword), auth.ErrEmailCodeInvalid)
		_, err := e.svc.VerifyEmail(e.ctx, b, verify, ip)
		e.wantErr("mã của người khác", err, auth.ErrEmailCodeInvalid)

		reset := e.forgot(a.Email)
		e.wantErr("mã của A cho B", e.reset(b.Email, reset, newPassword), auth.ErrEmailCodeInvalid)
		if reset != verify {
			_, err = e.svc.VerifyEmail(e.ctx, a, reset, ip)
			e.wantErr("mã đặt lại dùng để xác minh", err, auth.ErrEmailCodeInvalid)
		}

		got, err := e.svc.VerifyEmail(e.ctx, a, verify, ip)
		if err != nil || !got.EmailVerified {
			t.Fatalf("xác minh: %+v, %v", got, err)
		}
		e.wantErr("xin mã khi đã xác minh", e.svc.RequestEmailVerification(e.ctx, got, ip), auth.ErrEmailVerified)
		if u, _ := e.repo.UserByID(e.ctx, b.ID); u.EmailVerified {
			t.Error("B được xác minh theo A")
		}
	})

	t.Run("một mã, nhiều request cùng lúc: chỉ một thắng", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", false, true)
		code := e.forgot(u.Email)
		rec, err := e.repo.ClaimEmailCode(e.ctx, auth.PurposeReset, u.Email, e.now())
		e.must(err)
		_ = code

		var wg sync.WaitGroup
		wins := make(chan bool, 8)
		for i := range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ok, err := e.repo.ResetPassword(e.ctx, rec, []byte{byte(i)}, e.now())
				if err != nil {
					t.Errorf("ResetPassword: %v", err)
				}
				wins <- ok
			}()
		}
		wg.Wait()
		close(wins)
		n := 0
		for ok := range wins {
			if ok {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%d request cùng dùng được một mã", n)
		}
	})

	t.Run("lượt thử song song không vượt trần", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", false, true)
		e.forgot(u.Email)
		var wg sync.WaitGroup
		var mu sync.Mutex
		claimed := 0
		for range 20 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := e.repo.ClaimEmailCode(e.ctx, auth.PurposeReset, u.Email, e.now()); err == nil {
					mu.Lock()
					claimed++
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		if claimed != auth.MaxEmailCodeAttempts {
			t.Errorf("giữ được %d lượt, muốn %d", claimed, auth.MaxEmailCodeAttempts)
		}
	})

	t.Run("TOTP vẫn chặn sau khi đặt lại", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", false, true)
		e.google(u, "g-1")
		secret := e.enableTOTP(u, oldPassword)
		pending := e.signIn(u.Email, oldPassword).MFA.Ticket

		e.must(e.reset(u.Email, e.forgot(u.Email), newPassword))
		e.advance(time.Minute)
		code, err := auth.TOTPCode(secret, e.now())
		e.must(err)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx, pending, code, "", ip); err == nil {
			t.Error("phiếu cấp bằng mật khẩu cũ vẫn đổi được phiên")
		}
		res := e.signIn(u.Email, newPassword)
		if res.MFA == nil || res.Token != "" {
			t.Fatal("đặt lại mật khẩu đi vòng qua TOTP")
		}
		if _, _, err := e.svc.SignInWithTOTP(e.ctx, res.MFA.Ticket, code, "", ip); err != nil {
			t.Errorf("mã TOTP đúng: %v", err)
		}
		// Đã xác minh thì một tài khoản Google lập bằng hộp thư này sẽ được tự ghép, mà
		// đường Google không hỏi TOTP.
		if got, _ := e.repo.UserByID(e.ctx, u.ID); got.EmailVerified {
			t.Error("đặt lại mật khẩu tự xác minh email của tài khoản bật TOTP")
		}
		if !e.hasGoogle(u) {
			t.Error("mất liên kết Google: người mất điện thoại hết đường vào")
		}
	})

	t.Run("kẻ đăng ký trước không giữ được đường quay lại", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("nan-nhan@example.com", false, true)
		e.google(u, "google-cua-ke-tan-cong")
		e.must(e.reset(u.Email, e.forgot(u.Email), newPassword))
		if e.hasGoogle(u) {
			t.Error("Google của kẻ tấn công vẫn mở được tài khoản")
		}
	})

	t.Run("tài khoản chỉ có Apple hoặc Google", func(t *testing.T) {
		e := newEnv(t, factory)
		// Nhà cung cấp KHÔNG xác nhận email: chủ hộp thư có thể là người khác.
		loose := e.user("chua-xac-minh@example.com", false, false)
		e.google(loose, "g-1")
		e.must(e.svc.RequestPasswordReset(e.ctx, loose.Email, ip))
		if e.inbox.count() != 0 {
			t.Fatal("gửi mã cho hộp thư chưa chứng minh là của chủ tài khoản")
		}

		u := e.user("a@example.com", true, false)
		e.google(u, "g-2")
		e.wantErr("đổi mật khẩu khi chưa có",
			e.svc.ChangePassword(e.ctx, u, "x", "", newPassword, ip), auth.ErrNoPassword)
		e.must(e.reset(u.Email, e.forgot(u.Email), newPassword))
		if res := e.signIn(u.Email, newPassword); res.User.ID != u.ID {
			t.Errorf("đăng nhập ra %q, muốn %q", res.User.ID, u.ID)
		}
		if !e.hasGoogle(u) {
			t.Error("email đã xác minh từ trước mà vẫn mất liên kết Google")
		}
		if got, err := e.repo.UserByIdentity(e.ctx, auth.ProviderPassword, u.Email); err != nil || got.ID != u.ID {
			t.Errorf("thiếu danh tính mật khẩu: %+v, %v", got, err)
		}
	})

	t.Run("đổi mật khẩu khi đang đăng nhập", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", false, true)
		here, there := e.signIn(u.Email, oldPassword).Token, e.signIn(u.Email, oldPassword).Token
		reset := e.forgot(u.Email)

		e.wantErr("sai mật khẩu hiện tại",
			e.svc.ChangePassword(e.ctx, u, here, "sai-mat-khau-dai", newPassword, ip), auth.ErrWrongPassword)
		e.wantErr("mật khẩu mới yếu",
			e.svc.ChangePassword(e.ctx, u, here, oldPassword, "ngan", ip), auth.ErrWeakPassword)
		if !e.alive(there) {
			t.Fatal("đổi hỏng mà phiên khác đã mất")
		}
		e.must(e.svc.ChangePassword(e.ctx, u, here, oldPassword, newPassword, ip))
		if !e.alive(here) || e.alive(there) {
			t.Errorf("phiên này sống=%v (muốn true), phiên khác sống=%v (muốn false)", e.alive(here), e.alive(there))
		}
		e.wantErr("mã đặt lại xin từ trước", e.reset(u.Email, reset, oldPassword), auth.ErrEmailCodeInvalid)
		if n := e.inbox.count(); n != 2 {
			t.Errorf("%d thư, muốn có thêm thư báo", n)
		}
		ok, err := e.repo.ChangePassword(e.ctx, u.ID, oldHash, []byte("x"), nil, e.now())
		if err != nil || ok {
			t.Errorf("ghi đè bằng hash đã cũ: %v, %v", ok, err)
		}
	})

	t.Run("đăng nhập bằng mật khẩu cũ đua với đặt lại", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", false, true)
		code := e.forgot(u.Email)

		var wg sync.WaitGroup
		tokens := make(chan string, 200)
		stop := make(chan struct{})
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 40; i++ {
					select {
					case <-stop:
						return
					default:
					}
					if res, err := e.svc.SignIn(e.ctx, u.Email, oldPassword, ip); err == nil {
						tokens <- res.Token
					}
				}
			}()
		}
		err := e.reset(u.Email, code, newPassword)
		close(stop)
		wg.Wait()
		close(tokens)
		e.must(err)
		for tok := range tokens {
			if e.alive(tok) {
				t.Fatal("phiên lấy bằng mật khẩu cũ còn sống sau khi đặt lại")
			}
		}
	})

	t.Run("giới hạn thư tới một hộp thư", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", true, true)
		e.signIn(u.Email, oldPassword) // ip trở thành địa chỉ quen

		var limited auth.RateLimitError
		sent := map[string]int{}
		for _, email := range []string{u.Email, "khong-ton-tai@example.com"} {
			for i := range 30 {
				err := e.svc.RequestPasswordReset(e.ctx, email, "198.51.100."+string(rune('1'+i%9)))
				if err == nil {
					sent[email]++
				} else if !errors.As(err, &limited) {
					t.Fatalf("%s lần %d: %v", email, i, err)
				}
			}
		}
		if sent[u.Email] != 6 || sent["khong-ton-tai@example.com"] != 6 {
			t.Errorf("số lượt nhận = %v; hai email phải bị chặn y như nhau ở lượt 7", sent)
		}
		if n := e.inbox.count(); n != 6 {
			t.Errorf("nạn nhân nhận %d thư", n)
		}
		// Chủ tài khoản từ địa chỉ quen vẫn xin được mã, nhưng cũng có trần.
		for range 3 {
			e.must(e.svc.RequestPasswordReset(e.ctx, u.Email, ip))
		}
		if err := e.svc.RequestPasswordReset(e.ctx, u.Email, ip); !errors.As(err, &limited) {
			t.Errorf("địa chỉ quen không có trần: %v", err)
		} else if limited.RetryAfter > time.Hour {
			t.Errorf("RetryAfter = %v", limited.RetryAfter)
		}
	})

	t.Run("hàng đợi đầy trả bận và không tính lượt", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com", true, true)
		e.inbox.full = true
		for _, email := range []string{u.Email, "khong-ton-tai@example.com"} {
			for range 5 {
				e.wantErr(email, e.svc.RequestPasswordReset(e.ctx, email, ip), auth.ErrBusy)
			}
		}
	})
}
