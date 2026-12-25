package pg_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/totptest"
	"github.com/hauph/camera/backend/internal/secrets"
	"github.com/hauph/camera/backend/internal/store/pg"
)

func TestTOTPConformance(t *testing.T) {
	totptest.Run(t, func(t *testing.T, now func() time.Time) auth.Repo {
		return pg.NewAuthRepo(newPool(t), now).WithCipher(newCipher(t))
	})
}

// TestTOTPSecretEncryptedAtRest đọc THẲNG dòng trong cơ sở dữ liệu và khẳng định
// không có bí mật dạng thô, kể cả base32 hay base64. Mất TOTP secret nghĩa là
// vượt được cả hai lớp mãi mãi, nên không có test này thì một lỗi "quên mã hoá"
// sẽ chạy im lặng trong production.
func TestTOTPSecretEncryptedAtRest(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	cipher := newCipher(t)
	repo := pg.NewAuthRepo(pool, time.Now).WithCipher(cipher)
	svc := auth.NewService(repo, nil, time.Now)

	u, err := repo.CreateUser(ctx, "a@example.com", "A", false)
	if err != nil {
		t.Fatalf("tạo user: %v", err)
	}
	setup, err := svc.SetupTOTP(ctx, u.ID, "", "192.0.2.1")
	if err != nil {
		t.Fatalf("SetupTOTP: %v", err)
	}

	var raw []byte
	if err := pool.QueryRow(ctx, `SELECT secret_enc FROM auth_totp WHERE user_id = $1`, u.ID).Scan(&raw); err != nil {
		t.Fatalf("đọc secret_enc: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("secret_enc rỗng")
	}
	for _, form := range [][]byte{[]byte(setup.Secret), []byte(strings.ToLower(setup.Secret))} {
		if bytes.Contains(raw, form) {
			t.Fatal("cột secret_enc chứa bí mật dạng thô")
		}
	}
	if bytes.Contains(raw, []byte(strings.TrimRight(setup.Secret, "="))) {
		t.Fatal("cột secret_enc chứa bí mật base32")
	}
	// Giải mã được với đúng ngữ cảnh user + "totp".
	plain, err := cipher.Decrypt(raw, secrets.TOTPContext(u.ID))
	if err != nil || string(plain) != setup.Secret {
		t.Fatalf("giải mã với TOTPContext: %q, %v", plain, err)
	}
	// Ngữ cảnh của liên kết lưu trữ không giải được, và người khác cũng vậy.
	if _, err := cipher.Decrypt(raw, secrets.LinkContext(u.ID, "google_drive")); err == nil {
		t.Error("bản mã giải được bằng ngữ cảnh storage_link")
	}
	if _, err := cipher.Decrypt(raw, secrets.TOTPContext("00000000-0000-0000-0000-000000000000")); err == nil {
		t.Error("bản mã giải được bằng userID khác")
	}

	// Chép bản mã sang dòng của người khác thì vô dụng: ngữ cảnh gắn userID.
	other, err := repo.CreateUser(ctx, "b@example.com", "B", false)
	if err != nil {
		t.Fatalf("tạo user B: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth_totp (user_id, secret_enc, created_at, updated_at)
		VALUES ($1, $2, now(), now())`, other.ID, raw); err != nil {
		t.Fatalf("chép bản mã: %v", err)
	}
	if _, err := repo.TOTP(ctx, other.ID); err == nil {
		t.Fatal("bản mã chép sang người khác vẫn giải được")
	}
}

// TestTOTPWithoutCipherRefusesToStore: thiếu STORAGE_SECRET_KEY thì không được
// ghi bí mật dạng thô, và endpoint sẽ trả 501 not_configured.
func TestTOTPWithoutCipherRefusesToStore(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	repo := pg.NewAuthRepo(pool, time.Now) // không WithCipher
	svc := auth.NewService(repo, nil, time.Now)

	if repo.TOTPConfigured() {
		t.Fatal("repo không có khoá mà báo đã cấu hình")
	}
	u, err := repo.CreateUser(ctx, "a@example.com", "A", false)
	if err != nil {
		t.Fatalf("tạo user: %v", err)
	}
	if _, err := svc.SetupTOTP(ctx, u.ID, "", "192.0.2.1"); !errors.Is(err, auth.ErrTOTPNotConfigured) {
		t.Fatalf("SetupTOTP không khoá: %v, muốn ErrTOTPNotConfigured", err)
	}
	if _, err := svc.TOTPStatus(ctx, u.ID); !errors.Is(err, auth.ErrTOTPNotConfigured) {
		t.Fatalf("TOTPStatus không khoá: %v, muốn ErrTOTPNotConfigured", err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM auth_totp`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("có %d dòng TOTP sau khi bị từ chối (%v)", n, err)
	}
	// Đăng nhập mật khẩu của tài khoản chưa bật TOTP vẫn chạy bình thường.
	if err := repo.SavePendingTOTP(ctx, u.ID, "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", time.Now()); !errors.Is(err, auth.ErrTOTPNotConfigured) {
		t.Errorf("SavePendingTOTP: %v", err)
	}
	res, err := svc.SignIn(ctx, "a@example.com", "bat-ky", "192.0.2.1")
	if !errors.Is(err, auth.ErrWrongCredentials) || res.Token != "" {
		t.Errorf("SignIn khi thiếu khoá: %+v, %v", res, err)
	}
}

// TestTOTPReplaySurvivesRestart: mốc bước đã dùng nằm trong Postgres, nên khởi
// động lại tiến trình hay chạy thêm bản sao đều không dùng lại được mã cũ.
func TestTOTPReplaySurvivesRestart(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	cipher := newCipher(t)
	repo := pg.NewAuthRepo(pool, time.Now).WithCipher(cipher)

	now := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	svc1 := auth.NewService(repo, nil, clock)

	u, err := repo.CreateUser(ctx, "a@example.com", "A", false)
	if err != nil {
		t.Fatalf("tạo user: %v", err)
	}
	setup, err := svc1.SetupTOTP(ctx, u.ID, "", "192.0.2.1")
	if err != nil {
		t.Fatalf("SetupTOTP: %v", err)
	}
	now = now.Add(30 * time.Second)
	code, err := auth.TOTPCode(setup.Secret, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc1.ConfirmTOTP(ctx, u.ID, code, "192.0.2.1"); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	// Xác nhận đã tiêu bước này.
	res, err := svc1.SignIn(ctx, "a@example.com", "x", "192.0.2.1")
	if !errors.Is(err, auth.ErrWrongCredentials) || res.Token != "" {
		t.Fatalf("SignIn sai mật khẩu: %+v, %v", res, err)
	}

	// "Khởi động lại": repo và service mới trên cùng cơ sở dữ liệu, cùng đồng hồ.
	repo2 := pg.NewAuthRepo(pool, time.Now).WithCipher(cipher)
	svc2 := auth.NewService(repo2, nil, clock)

	var lastStep int64
	if err := pool.QueryRow(ctx, `SELECT last_used_step FROM auth_totp WHERE user_id = $1`, u.ID).Scan(&lastStep); err != nil {
		t.Fatalf("đọc last_used_step: %v", err)
	}
	if lastStep != now.Unix()/30 {
		t.Errorf("last_used_step = %d, muốn %d", lastStep, now.Unix()/30)
	}

	// Cùng mã đó, ở một phiếu mới (không thể lấy phiếu thật vì mật khẩu băm thật
	// không có ở đây), phải bị từ chối bởi mốc trong cơ sở dữ liệu.
	rec, err := repo2.TOTP(ctx, u.ID)
	if err != nil || rec.LastUsedStep != lastStep {
		t.Fatalf("TOTP sau restart = %+v, %v", rec, err)
	}
	ok, err := repo2.AdvanceTOTPStep(ctx, u.ID, lastStep, now)
	if err != nil || ok {
		t.Errorf("AdvanceTOTPStep cùng bước sau restart = %v, %v; muốn false", ok, err)
	}
	if ok, err := repo2.AdvanceTOTPStep(ctx, u.ID, lastStep+1, now); err != nil || !ok {
		t.Errorf("AdvanceTOTPStep bước mới = %v, %v; muốn true", ok, err)
	}
	_ = svc2
}

// TestTOTPConcurrentAcrossInstances: hai bản sao server (hai service, hai repo)
// cùng xác minh một mã/phiếu thì chỉ một bản sao được cấp phiên.
func TestTOTPConcurrentAcrossInstances(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	cipher := newCipher(t)
	repo := pg.NewAuthRepo(pool, time.Now).WithCipher(cipher)

	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }
	svcA := auth.NewService(repo, nil, clock)
	svcB := auth.NewService(pg.NewAuthRepo(pool, time.Now).WithCipher(cipher), nil, clock)

	u, err := repo.CreateUser(ctx, "a@example.com", "A", false)
	if err != nil {
		t.Fatalf("tạo user: %v", err)
	}
	setup, err := svcA.SetupTOTP(ctx, u.ID, "", "192.0.2.1")
	if err != nil {
		t.Fatalf("SetupTOTP: %v", err)
	}
	now = now.Add(30 * time.Second)
	confirmCode, _ := auth.TOTPCode(setup.Secret, now)
	if _, err := svcA.ConfirmTOTP(ctx, u.ID, confirmCode, "192.0.2.1"); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	now = now.Add(30 * time.Second)

	// Tạo phiếu bằng cách gọi thẳng repo (không cần mật khẩu băm thật).
	ticket := "phieu-thi-nghiem-song-song"
	if err := repo.CreateSignInChallenge(ctx, u.ID, hashOf(ticket), now.Add(auth.ChallengeTTL), now); err != nil {
		t.Fatalf("CreateSignInChallenge: %v", err)
	}
	code, _ := auth.TOTPCode(setup.Secret, now)

	svcs := []*auth.Service{svcA, svcB}
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	start := make(chan struct{})
	for i := range 10 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			ip := fmt.Sprintf("198.51.100.%d", i+1)
			if _, _, err := svcs[i%2].SignInWithTOTP(ctx, ticket, code, "", ip); err == nil {
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if wins != 1 {
		t.Fatalf("%d request thắng trên hai bản sao, muốn đúng 1", wins)
	}

	// Hàng đợi phiếu: chỉ còn đúng 1 dòng, đã bị đánh dấu dùng.
	var consumed *time.Time
	if err := pool.QueryRow(ctx, `SELECT consumed_at FROM auth_totp_challenges WHERE ticket_hash = $1`, hashOf(ticket)).Scan(&consumed); err != nil {
		t.Fatalf("đọc phiếu: %v", err)
	}
	if consumed == nil {
		t.Error("phiếu thắng chưa bị đánh dấu đã dùng")
	}
}

func TestPurgeTOTPChallenges(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	repo := pg.NewAuthRepo(pool, time.Now)
	u, err := repo.CreateUser(ctx, "a@example.com", "A", false)
	if err != nil {
		t.Fatalf("tạo user: %v", err)
	}
	now := time.Now()
	live := []byte("phieu-moi-1")
	if err := repo.CreateSignInChallenge(ctx, u.ID, live, now.Add(time.Hour), now); err != nil {
		t.Fatalf("tạo phiếu mới: %v", err)
	}
	// Phiếu hết hạn của người khác (CreateSignInChallenge chỉ dọn của chính mình).
	other, err := repo.CreateUser(ctx, "b@example.com", "B", false)
	if err != nil {
		t.Fatalf("tạo user B: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth_totp_challenges (ticket_hash, user_id, expires_at, created_at)
		VALUES ($1, $2, $3, $4)`, []byte("phieu-cu-1"), other.ID, now.Add(-time.Hour), now.Add(-2*time.Hour)); err != nil {
		t.Fatalf("tạo phiếu cũ: %v", err)
	}
	n, err := repo.PurgeTOTPChallenges(ctx, now)
	if err != nil || n != 1 {
		t.Fatalf("dọn %d phiếu (%v), muốn 1", n, err)
	}
	if _, err := repo.SignInChallenge(ctx, live); err != nil {
		t.Errorf("phiếu còn hạn bị dọn nhầm: %v", err)
	}
}

func hashOf(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}
