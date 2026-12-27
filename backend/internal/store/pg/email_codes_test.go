package pg_test

import (
	"context"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/recoverytest"
	"github.com/hauph/camera/backend/internal/mail"
	"github.com/hauph/camera/backend/internal/store/pg"
)

func TestRecoveryConformance(t *testing.T) {
	recoverytest.Run(t, func(t *testing.T, now func() time.Time) auth.Repo {
		return pg.NewAuthRepo(newPool(t), now).WithCipher(newCipher(t))
	})
}

type captureMailer struct{ last mail.Message }

func (c *captureMailer) Enqueue(_ string, p mail.Prepare) error {
	if m, err := p(context.Background()); err == nil && m != nil {
		c.last = *m
	}
	return nil
}

// Đọc thẳng dòng trong cơ sở dữ liệu: mã phải nằm dưới dạng bcrypt, vì 10^8 khả năng thì
// băm nhanh đảo được ngay. Và việc dọn chỉ được đụng tới mã đã hết hạn.
func TestEmailCodeAtRestAndPurge(t *testing.T) {
	ctx := context.Background()
	pool := newPool(t)
	repo := pg.NewAuthRepo(pool, time.Now)
	svc := auth.NewService(repo, nil, time.Now)
	box := &captureMailer{}
	svc.SetMailer(box)

	if _, err := repo.CreateUser(ctx, "a@example.com", "", true); err != nil {
		t.Fatal(err)
	}
	if err := svc.RequestPasswordReset(ctx, "a@example.com", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	var hash []byte
	if err := pool.QueryRow(ctx, `SELECT code_hash FROM auth_email_codes`).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if cost, err := bcrypt.Cost(hash); err != nil || cost < 12 {
		t.Errorf("code_hash không phải bcrypt cost >= 12: %d, %v", cost, err)
	}
	if n, err := repo.PurgeEmailCodes(ctx, time.Now()); err != nil || n != 0 {
		t.Errorf("dọn mất mã còn hạn: %d, %v", n, err)
	}
	if n, err := repo.PurgeEmailCodes(ctx, time.Now().Add(auth.EmailCodeTTL+time.Second)); err != nil || n != 1 {
		t.Errorf("không dọn mã hết hạn: %d, %v", n, err)
	}
}
