// Package totptest chạy CÙNG một bộ kịch bản TOTP trên bản lưu trong bộ nhớ và
// bản Postgres.
//
// Hai bản lưu phải hành xử giống nhau ở mọi quy tắc bảo mật — chống phát lại,
// phiếu dùng một lần, mã dự phòng dùng một lần, khoá sau 5 lần sai. Nếu chúng
// khác nhau thì test bộ nhớ xanh trong khi production hở.
package totptest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/auth"
)

const (
	testPassword = "mat-khau-du-dai-12"
	testIP       = "192.0.2.10"
)

var testHash = func() []byte {
	h, err := bcrypt.GenerateFromPassword([]byte(testPassword), bcrypt.MinCost)
	if err != nil {
		panic(err)
	}
	return h
}()

// Factory tạo một Repo rỗng mới. Mỗi subtest một Repo để dùng chung được một
// Pool Postgres mà không giẫm lên nhau.
type Factory func(t *testing.T, now func() time.Time) auth.Repo

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type env struct {
	t     *testing.T
	svc   *auth.Service
	repo  auth.Repo
	clock *clock
}

func newEnv(t *testing.T, factory Factory) *env {
	t.Helper()
	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	c := &clock{t: base}
	// Repo Postgres dùng now của nó cho created_at; service dùng đồng hồ tiêm vào.
	repo := factory(t, c.Now)
	return &env{t: t, svc: auth.NewService(repo, map[auth.Provider]*auth.Verifier{}, c.Now), repo: repo, clock: c}
}

func (e *env) ctx() context.Context { return context.Background() }

func (e *env) user(email string) auth.User {
	e.t.Helper()
	u, err := e.repo.CreateUser(e.ctx(), email, "Người Dùng", false)
	if err != nil {
		e.t.Fatalf("tạo người dùng %s: %v", email, err)
	}
	if err := e.repo.SetPasswordHash(e.ctx(), u.ID, testHash); err != nil {
		e.t.Fatalf("đặt mật khẩu: %v", err)
	}
	return u
}

func (e *env) code(secret string) string {
	e.t.Helper()
	c, err := auth.TOTPCode(secret, e.clock.Now())
	if err != nil {
		e.t.Fatalf("tính mã TOTP: %v", err)
	}
	return c
}

// enable bật TOTP cho user và trả bí mật cùng 10 mã dự phòng.
func (e *env) enable(userID string) (string, []string) {
	e.t.Helper()
	setup, err := e.svc.SetupTOTP(e.ctx(), userID, testPassword, testIP)
	if err != nil {
		e.t.Fatalf("SetupTOTP: %v", err)
	}
	codes, err := e.svc.ConfirmTOTP(e.ctx(), userID, e.code(setup.Secret), testIP)
	if err != nil {
		e.t.Fatalf("ConfirmTOTP: %v", err)
	}
	return setup.Secret, codes
}

// ticket đăng nhập mật khẩu và lấy phiếu MFA.
func (e *env) ticket(email, ip string) string {
	e.t.Helper()
	res, err := e.svc.SignIn(e.ctx(), email, testPassword, ip)
	if err != nil {
		e.t.Fatalf("SignIn: %v", err)
	}
	if res.MFA == nil || res.MFA.Ticket == "" {
		e.t.Fatalf("SignIn không trả phiếu MFA (token=%q)", res.Token)
	}
	if res.Token != "" {
		e.t.Fatal("SignIn trả cả token khi còn thiếu TOTP")
	}
	return res.MFA.Ticket
}

// Run chạy toàn bộ bộ tuân thủ trên một bản lưu.
func Run(t *testing.T, factory Factory) {
	t.Run("bật, đăng nhập, chống phát lại, mã dự phòng, tắt", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")

		st, err := e.svc.TOTPStatus(e.ctx(), u.ID)
		if err != nil || st.Enabled || st.Pending || st.BackupCodesRemaining != 0 {
			t.Fatalf("trạng thái ban đầu = %+v, %v", st, err)
		}

		secret, codes := e.enable(u.ID)
		if secret == "" || len(codes) != 10 {
			t.Fatalf("bí mật rỗng hoặc số mã dự phòng = %d", len(codes))
		}
		st, err = e.svc.TOTPStatus(e.ctx(), u.ID)
		if err != nil || !st.Enabled || st.Pending || st.BackupCodesRemaining != 10 {
			t.Fatalf("trạng thái sau bật = %+v, %v", st, err)
		}

		// Mã dùng để xác nhận không được dùng lại để đăng nhập.
		tk := e.ticket("a@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, e.code(secret), "", testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Fatalf("phát lại mã xác nhận: lỗi = %v, muốn ErrTOTPInvalidCode", err)
		}

		// Sang bước sau: mã mới vào được, rồi chính mã đó không dùng lại được.
		e.clock.Advance(30 * time.Second)
		tk = e.ticket("a@example.com", testIP)
		newCode := e.code(secret)
		token, user, err := e.svc.SignInWithTOTP(e.ctx(), tk, newCode, "", testIP)
		if err != nil || token == "" || user.ID != u.ID {
			t.Fatalf("đăng nhập bằng TOTP: token=%q user=%q err=%v", token, user.ID, err)
		}
		if _, err := e.svc.Authenticate(e.ctx(), token); err != nil {
			t.Fatalf("token TOTP không dùng được: %v", err)
		}

		// Cùng mã đó ở cùng bước (phiếu mới) bị từ chối: chống phát lại.
		tk = e.ticket("a@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, newCode, "", testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Fatalf("phát lại mã đã dùng: lỗi = %v, muốn ErrTOTPInvalidCode", err)
		}

		// Mã dự phòng dùng đúng một lần, không phụ thuộc bước thời gian.
		tk = e.ticket("a@example.com", testIP)
		token2, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "", codes[0], testIP)
		if err != nil || token2 == "" {
			t.Fatalf("đăng nhập bằng mã dự phòng: %v", err)
		}
		tk = e.ticket("a@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "", codes[0], testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Fatalf("dùng lại mã dự phòng: lỗi = %v, muốn ErrTOTPInvalidCode", err)
		}
		st, _ = e.svc.TOTPStatus(e.ctx(), u.ID)
		if st.BackupCodesRemaining != 9 {
			t.Errorf("còn %d mã dự phòng, muốn 9", st.BackupCodesRemaining)
		}

		// Mã dự phòng nhận dạng được dù người dùng gõ chữ thường/không gạch.
		loose := strings.ToLower(strings.ReplaceAll(codes[1], "-", " "))
		tk = e.ticket("a@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "", loose, testIP); err != nil {
			t.Fatalf("mã dự phòng dạng chữ thường/khoảng trắng: %v", err)
		}

		if err := e.svc.DisableTOTP(e.ctx(), u.ID, auth.TOTPDisableRequest{Password: testPassword}, testIP); err != nil {
			t.Fatalf("DisableTOTP bằng mật khẩu: %v", err)
		}
		st, err = e.svc.TOTPStatus(e.ctx(), u.ID)
		if err != nil || st.Enabled || st.Pending {
			t.Fatalf("trạng thái sau tắt = %+v, %v", st, err)
		}
		// Tắt xong: đăng nhập mật khẩu trả token ngay, mã dự phòng cũ vô hiệu.
		res, err := e.svc.SignIn(e.ctx(), "a@example.com", testPassword, testIP)
		if err != nil || res.Token == "" || res.MFA != nil {
			t.Fatalf("SignIn sau khi tắt: token=%q mfa=%v err=%v", res.Token, res.MFA, err)
		}
	})

	t.Run("sai mật khẩu không lộ TOTP; bật cần mật khẩu hiện tại", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		e.enable(u.ID)

		_, err := e.svc.SignIn(e.ctx(), "a@example.com", "sai-mat-khau-dai", testIP)
		if !errors.Is(err, auth.ErrWrongCredentials) {
			t.Fatalf("sai mật khẩu với tài khoản bật TOTP: %v, muốn ErrWrongCredentials chung", err)
		}
		_, errMissing := e.svc.SignIn(e.ctx(), "khong-co@example.com", "sai-mat-khau-dai", testIP)
		if errMissing.Error() != err.Error() {
			t.Errorf("thông báo khác nhau: %v vs %v", err, errMissing)
		}

		pending := e.user("b@example.com")
		if _, err := e.svc.SetupTOTP(e.ctx(), pending.ID, "sai-mat-khau-dai", testIP); !errors.Is(err, auth.ErrWrongPassword) {
			t.Errorf("SetupTOTP sai mật khẩu: %v, muốn ErrWrongPassword", err)
		}
		if _, err := e.svc.SetupTOTP(e.ctx(), u.ID, testPassword, testIP); !errors.Is(err, auth.ErrTOTPEnabled) {
			t.Errorf("SetupTOTP khi đã bật: %v, muốn ErrTOTPEnabled", err)
		}
	})

	t.Run("cửa sổ lệch ±1 bước", func(t *testing.T) {
		e := newEnv(t, factory)
		owner := e.user("a@example.com")
		secret, _ := e.enable(owner.ID)

		// Sau khi xác nhận ở bước S, mã của bước S+1 (đồng hồ điện thoại chạy
		// nhanh 30 giây) phải được chấp nhận.
		ahead, _ := auth.TOTPCode(secret, e.clock.Now().Add(30*time.Second))
		tk := e.ticket("a@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, ahead, "", testIP); err != nil {
			t.Fatalf("mã bước +1: %v", err)
		}
		// Lệch 2 bước bị từ chối.
		tooFar, _ := auth.TOTPCode(secret, e.clock.Now().Add(60*time.Second))
		tk = e.ticket("a@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, tooFar, "", testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Errorf("mã lệch 2 bước: %v, muốn ErrTOTPInvalidCode", err)
		}

		// Tài khoản khác: ở bước S+2, mã của bước S+1 (đồng hồ chậm 30 giây) chưa
		// dùng thì được chấp nhận; lệch 2 bước về trước thì không.
		other := e.user("b@example.com")
		secretB, _ := e.enable(other.ID)
		e.clock.Advance(60 * time.Second)
		behind, _ := auth.TOTPCode(secretB, e.clock.Now().Add(-30*time.Second))
		tk = e.ticket("b@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, behind, "", testIP); err != nil {
			t.Errorf("mã bước -1: %v", err)
		}
		// Bước S (mốc cũ) giờ đã bị mốc S+1 vượt qua — không dùng lại được.
		tk = e.ticket("b@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, behind, "", testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Errorf("mã bước cũ hơn mốc: %v, muốn ErrTOTPInvalidCode", err)
		}
		tooOld, _ := auth.TOTPCode(secretB, e.clock.Now().Add(-60*time.Second))
		tk = e.ticket("b@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, tooOld, "", testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Errorf("mã lệch -2 bước: %v, muốn ErrTOTPInvalidCode", err)
		}
	})

	t.Run("phiếu hết hạn", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		secret, _ := e.enable(u.ID)
		e.clock.Advance(30 * time.Second)
		tk := e.ticket("a@example.com", testIP)
		e.clock.Advance(auth.ChallengeTTL + time.Second)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, e.code(secret), "", testIP); !errors.Is(err, auth.ErrChallengeInvalid) {
			t.Errorf("phiếu hết hạn: %v, muốn ErrChallengeInvalid", err)
		}
	})

	t.Run("phiếu lạ và phiếu hết hạn trả cùng một lỗi", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		secret, _ := e.enable(u.ID)
		e.clock.Advance(30 * time.Second)
		tk := e.ticket("a@example.com", testIP)
		e.clock.Advance(auth.ChallengeTTL + time.Second)
		_, _, expiredErr := e.svc.SignInWithTOTP(e.ctx(), tk, e.code(secret), "", testIP)
		_, _, unknownErr := e.svc.SignInWithTOTP(e.ctx(), "khong-phai-phieu", e.code(secret), "", "192.0.2.11")
		if expiredErr == nil || unknownErr == nil || expiredErr.Error() != unknownErr.Error() {
			t.Errorf("lỗi khác nhau: hết hạn=%v, lạ=%v", expiredErr, unknownErr)
		}
	})

	t.Run("khoá sau 5 lần thử sai", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		secret, _ := e.enable(u.ID)
		e.clock.Advance(30 * time.Second)
		tk := e.ticket("a@example.com", testIP)
		for i := range auth.MaxChallengeAttempts {
			if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "000000", "", testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) && !errors.Is(err, auth.ErrChallengeInvalid) {
				t.Fatalf("lượt sai %d: %v", i+1, err)
			}
		}
		// Lượt thứ 6 dù đúng mã cũng bị chặn.
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, e.code(secret), "", testIP); !errors.Is(err, auth.ErrChallengeInvalid) {
			t.Errorf("lượt thứ 6: %v, muốn ErrChallengeInvalid", err)
		}
	})

	t.Run("phiếu chỉ dùng một lần", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		secret, _ := e.enable(u.ID)
		e.clock.Advance(30 * time.Second)
		tk := e.ticket("a@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, e.code(secret), "", testIP); err != nil {
			t.Fatalf("lần đầu: %v", err)
		}
		e.clock.Advance(30 * time.Second)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, e.code(secret), "", testIP); !errors.Is(err, auth.ErrChallengeInvalid) {
			t.Errorf("dùng lại phiếu: %v, muốn ErrChallengeInvalid", err)
		}
	})

	t.Run("tạo lại mã dự phòng vô hiệu mã cũ", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		secret, old := e.enable(u.ID)
		e.clock.Advance(30 * time.Second)
		fresh, err := e.svc.RegenerateBackupCodes(e.ctx(), u.ID, e.code(secret), testIP)
		if err != nil || len(fresh) != 10 {
			t.Fatalf("RegenerateBackupCodes: %d mã, %v", len(fresh), err)
		}
		tk := e.ticket("a@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "", old[0], testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Errorf("mã dự phòng cũ: %v, muốn ErrTOTPInvalidCode", err)
		}
		tk = e.ticket("a@example.com", "192.0.2.11")
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "", fresh[0], "192.0.2.11"); err != nil {
			t.Errorf("mã dự phòng mới: %v", err)
		}
		// Tạo lại bằng mã sai: không thay mã.
		if _, err := e.svc.RegenerateBackupCodes(e.ctx(), u.ID, "000000", testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Errorf("tạo lại bằng mã sai: %v", err)
		}
	})

	t.Run("mã dự phòng thuộc đúng người", func(t *testing.T) {
		e := newEnv(t, factory)
		a := e.user("a@example.com")
		b := e.user("b@example.com")
		_, codesA := e.enable(a.ID)
		e.enable(b.ID)

		tk := e.ticket("b@example.com", testIP)
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "", codesA[0], testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Errorf("mã dự phòng của người khác: %v, muốn ErrTOTPInvalidCode", err)
		}
		// Và lần thử đó không tiêu mất mã của A.
		tk = e.ticket("a@example.com", "192.0.2.11")
		if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "", codesA[0], "192.0.2.11"); err != nil {
			t.Errorf("mã của A vẫn phải dùng được: %v", err)
		}
	})

	t.Run("các thao tác quản lý chỉ đụng tài khoản của mình", func(t *testing.T) {
		e := newEnv(t, factory)
		a := e.user("a@example.com")
		b := e.user("b@example.com")
		e.enable(a.ID)
		st, err := e.svc.TOTPStatus(e.ctx(), b.ID)
		if err != nil || st.Enabled {
			t.Errorf("B bị ảnh hưởng bởi A: %+v, %v", st, err)
		}
		if _, err := e.svc.RegenerateBackupCodes(e.ctx(), b.ID, "000000", testIP); !errors.Is(err, auth.ErrTOTPNotEnabled) {
			t.Errorf("B tạo lại mã khi chưa bật: %v", err)
		}
		if err := e.svc.DisableTOTP(e.ctx(), b.ID, auth.TOTPDisableRequest{Password: testPassword}, testIP); err != nil {
			t.Errorf("B tắt khi chưa bật phải là no-op: %v", err)
		}
		st, still := e.svc.TOTPStatus(e.ctx(), a.ID)
		if still != nil || !st.Enabled {
			t.Errorf("A bị tắt nhầm bởi thao tác của B: %+v, %v", st, still)
		}
	})

	t.Run("tắt bằng mã TOTP và bằng mã dự phòng", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		secret, codes := e.enable(u.ID)
		e.clock.Advance(30 * time.Second)
		if err := e.svc.DisableTOTP(e.ctx(), u.ID, auth.TOTPDisableRequest{Code: e.code(secret)}, testIP); err != nil {
			t.Fatalf("tắt bằng mã TOTP: %v", err)
		}

		e2 := newEnv(t, factory)
		u2 := e2.user("b@example.com")
		_, codes2 := e2.enable(u2.ID)
		// Cần ít nhất một yếu tố.
		if err := e2.svc.DisableTOTP(e2.ctx(), u2.ID, auth.TOTPDisableRequest{}, testIP); !errors.Is(err, auth.ErrTOTPInput) {
			t.Errorf("tắt không yếu tố: %v, muốn ErrTOTPInput", err)
		}
		if err := e2.svc.DisableTOTP(e2.ctx(), u2.ID, auth.TOTPDisableRequest{BackupCode: "0000-0000-0000-0000"}, testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Errorf("tắt mã dự phòng sai: %v", err)
		}
		if err := e2.svc.DisableTOTP(e2.ctx(), u2.ID, auth.TOTPDisableRequest{BackupCode: codes2[0]}, testIP); err != nil {
			t.Errorf("tắt bằng mã dự phòng: %v", err)
		}
		_ = codes
	})

	t.Run("bí mật chờ bị thay; xác nhận khi chưa có gì", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		if _, err := e.svc.ConfirmTOTP(e.ctx(), u.ID, "123456", testIP); !errors.Is(err, auth.ErrTOTPNotEnabled) {
			t.Errorf("xác nhận khi chưa setup: %v, muốn ErrTOTPNotEnabled", err)
		}
		first, err := e.svc.SetupTOTP(e.ctx(), u.ID, testPassword, testIP)
		if err != nil {
			t.Fatalf("setup lần 1: %v", err)
		}
		second, err := e.svc.SetupTOTP(e.ctx(), u.ID, testPassword, testIP)
		if err != nil {
			t.Fatalf("setup lần 2: %v", err)
		}
		if first.Secret == second.Secret {
			t.Error("hai lần setup phải ra hai bí mật khác nhau")
		}
		st, _ := e.svc.TOTPStatus(e.ctx(), u.ID)
		if st.Enabled || !st.Pending {
			t.Fatalf("trạng thái chờ = %+v", st)
		}
		if _, err := e.svc.ConfirmTOTP(e.ctx(), u.ID, e.code(first.Secret), testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
			t.Errorf("xác nhận bằng bí mật cũ: %v, muốn ErrTOTPInvalidCode", err)
		}
		if _, err := e.svc.ConfirmTOTP(e.ctx(), u.ID, e.code(second.Secret), testIP); err != nil {
			t.Errorf("xác nhận bằng bí mật mới: %v", err)
		}
		if _, err := e.svc.ConfirmTOTP(e.ctx(), u.ID, e.code(second.Secret), testIP); !errors.Is(err, auth.ErrTOTPEnabled) {
			t.Errorf("xác nhận lần hai: %v, muốn ErrTOTPEnabled", err)
		}
	})

	t.Run("tài khoản không có mật khẩu bật được không cần mật khẩu", func(t *testing.T) {
		e := newEnv(t, factory)
		u, err := e.repo.CreateUser(e.ctx(), "ocial@example.com", "O", true)
		if err != nil {
			t.Fatalf("tạo user: %v", err)
		}
		setup, err := e.svc.SetupTOTP(e.ctx(), u.ID, "", testIP)
		if err != nil || setup.Secret == "" {
			t.Fatalf("SetupTOTP không mật khẩu: %v", err)
		}
	})

	t.Run("đăng nhập mật khẩu trả ErrMFARequired không kèm token", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		e.enable(u.ID)
		token, _, err := e.svc.SignInWithPassword(e.ctx(), "a@example.com", testPassword, testIP)
		if !errors.Is(err, auth.ErrMFARequired) || token != "" {
			t.Errorf("SignInWithPassword = %q, %v; muốn rỗng + ErrMFARequired", token, err)
		}
	})

	t.Run("đồng thời: một phiếu hay một mã chỉ một request thắng", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		secret, _ := e.enable(u.ID)
		e.clock.Advance(30 * time.Second)

		tk := e.ticket("a@example.com", testIP)
		code := e.code(secret)
		// Mỗi request một địa chỉ để 12 lượt song song không chạm trần theo cặp
		// (trần theo tài khoản vẫn dùng chung — đúng thứ đang muốn thử).
		wins, errs := race(12, func(i int) error {
			ip := fmt.Sprintf("198.51.100.%d", i+1)
			_, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, code, "", ip)
			return err
		})
		if wins != 1 {
			t.Errorf("cùng mã, cùng phiếu: %d thắng, muốn đúng 1 (lỗi: %v)", wins, errs)
		}

		// Hai phiếu khác nhau, cùng một mã dự phòng: chỉ một thắng.
		e.clock.Advance(30 * time.Second)
		fresh, err := e.svc.RegenerateBackupCodes(e.ctx(), u.ID, e.code(secret), testIP)
		if err != nil {
			t.Fatalf("RegenerateBackupCodes: %v", err)
		}
		tickets := []string{e.ticket("a@example.com", testIP), e.ticket("a@example.com", testIP)}
		var wg sync.WaitGroup
		var mu sync.Mutex
		okCount := 0
		start := make(chan struct{})
		for _, tkt := range tickets {
			wg.Add(1)
			go func(tkt string) {
				defer wg.Done()
				<-start
				if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tkt, "", fresh[0], testIP); err == nil {
					mu.Lock()
					okCount++
					mu.Unlock()
				}
			}(tkt)
		}
		close(start)
		wg.Wait()
		if okCount != 1 {
			t.Errorf("cùng mã dự phòng, hai phiếu: %d thắng, muốn đúng 1", okCount)
		}
	})

	t.Run("lượt thử mã tính chung bộ đếm với mật khẩu", func(t *testing.T) {
		e := newEnv(t, factory)
		u := e.user("a@example.com")
		e.enable(u.ID)

		// 5 mã sai qua phiếu: tốn 5 lượt của cặp địa chỉ–tài khoản.
		tk := e.ticket("a@example.com", testIP)
		for i := range 5 {
			if _, _, err := e.svc.SignInWithTOTP(e.ctx(), tk, "000000", "", testIP); !errors.Is(err, auth.ErrTOTPInvalidCode) {
				// Lượt thứ 5 có thể chạm trần lượt-thử-của-phiếu trước limiter.
				if !errors.Is(err, auth.ErrChallengeInvalid) {
					t.Fatalf("mã sai %d: %v", i+1, err)
				}
			}
		}
		// Còn 5 lượt cho tới trần cặp (10): 5 mật khẩu sai nữa vẫn là 401.
		for i := range 5 {
			if _, err := e.svc.SignIn(e.ctx(), "a@example.com", "sai-mat-khau-dai", testIP); !errors.Is(err, auth.ErrWrongCredentials) {
				t.Fatalf("mật khẩu sai thứ %d: %v, muốn ErrWrongCredentials", i+1, err)
			}
		}
		// Lượt kế tiếp bị giới hạn tốc độ — chung một ngân sách.
		if _, err := e.svc.SignIn(e.ctx(), "a@example.com", testPassword, testIP); !errors.As(err, new(auth.RateLimitError)) {
			t.Errorf("lượt sau khi chạm trần: %v, muốn RateLimitError", err)
		}
	})
}

func race(n int, fn func(i int) error) (wins int, errs []error) {
	var wg sync.WaitGroup
	var mu sync.Mutex
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := fn(i)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				wins++
			} else {
				errs = append(errs, err)
			}
		}()
	}
	close(start)
	wg.Wait()
	return wins, errs
}
