// Package billingtest là bộ test tuân thủ dùng chung cho mọi billing.Repo: bản
// in-memory chạy trong unit test, bản Postgres chạy production.
package billingtest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/ids"
)

// Factory trả repo trống cùng hàm tạo người dùng (Postgres có khoá ngoại tới users).
type Factory func(t *testing.T) (repo billing.Repo, newUser func() string)

var base = time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)

func day(n int) time.Time { return base.AddDate(0, 0, n) }

func entitlement(user string) billing.Entitlement {
	return billing.Entitlement{
		UserID: user, Platform: billing.PlatformApple, TransactionID: "goc-1",
		ProductID: "storage_100gb_monthly", StorageBytes: 100 * billing.GiB,
		PurchasedAt: day(0), SignedAt: day(0), ExpiresAt: day(30), UpdatedAt: day(0),
	}
}

func Run(t *testing.T, f Factory) {
	ctx := context.Background()

	// save ghi rồi khẳng định giá trị trả về đúng bằng thứ đọc lại được.
	save := func(t *testing.T, r billing.Repo, e billing.Entitlement) billing.Entitlement {
		t.Helper()
		got, err := r.Upsert(ctx, e)
		if err != nil {
			t.Fatalf("Upsert: %v", err)
		}
		read, err := r.ByTransaction(ctx, e.Platform, e.TransactionID)
		if err != nil {
			t.Fatalf("ByTransaction: %v", err)
		}
		if read.UserID != got.UserID || read.ProductID != got.ProductID || read.Revoked != got.Revoked ||
			read.StorageBytes != got.StorageBytes || !read.ExpiresAt.Equal(got.ExpiresAt) ||
			!read.GraceExpiresAt.Equal(got.GraceExpiresAt) || !read.PurchasedAt.Equal(got.PurchasedAt) ||
			!read.SignedAt.Equal(got.SignedAt) {
			t.Fatalf("đọc lại %+v\nkhác thứ vừa trả %+v", read, got)
		}
		return got
	}

	t.Run("chưa có là ErrEntitlementNotFound", func(t *testing.T) {
		r, _ := f(t)
		if _, err := r.ByTransaction(ctx, billing.PlatformApple, "khong-co"); !errors.Is(err, billing.ErrEntitlementNotFound) {
			t.Fatalf("lỗi = %v", err)
		}
	})

	t.Run("kỳ mới thay kỳ cũ, kỳ cũ tới trễ bị bỏ qua", func(t *testing.T) {
		r, newUser := f(t)
		old := entitlement(newUser())
		save(t, r, old)

		renewed := old
		renewed.ProductID, renewed.StorageBytes = "storage_1tb_monthly", 1024*billing.GiB
		renewed.PurchasedAt, renewed.SignedAt, renewed.ExpiresAt = day(10), day(10), day(40)
		save(t, r, renewed)

		// Hoàn tiền kỳ đầu, ký SAU lần nâng gói: không được tắt gói đang dùng.
		late := old
		late.SignedAt, late.Revoked = day(11), true
		if got := save(t, r, late); got.Revoked || got.ProductID != "storage_1tb_monthly" {
			t.Errorf("kỳ cũ ghi đè kỳ mới: %+v", got)
		}
	})

	t.Run("cùng kỳ thì bản ký sau thắng", func(t *testing.T) {
		r, newUser := f(t)
		e := entitlement(newUser())
		save(t, r, e)
		refunded := e
		refunded.SignedAt, refunded.Revoked = day(2), true
		save(t, r, refunded)

		if got := save(t, r, e); !got.Revoked {
			t.Error("phát lại hoá đơn lưu từ trước lúc hoàn tiền đã khôi phục quyền lợi")
		}
		reversed := e
		reversed.SignedAt = day(3)
		if got := save(t, r, reversed); got.Revoked {
			t.Error("store huỷ việc hoàn tiền mà quyền lợi vẫn bị thu hồi")
		}
	})

	t.Run("ân hạn giữ nguyên khi app gửi lại hoá đơn, hết khi sang kỳ mới", func(t *testing.T) {
		r, newUser := f(t)
		e := entitlement(newUser())
		save(t, r, e)
		grace := e
		grace.SignedAt, grace.GraceExpiresAt = day(30), day(46)
		save(t, r, grace)

		again := e
		again.SignedAt = day(31)
		if got := save(t, r, again); !got.GraceExpiresAt.Equal(day(46)) {
			t.Errorf("mất ân hạn: %v", got.GraceExpiresAt)
		}
		renewed := e
		renewed.PurchasedAt, renewed.SignedAt, renewed.ExpiresAt = day(35), day(35), day(65)
		if got := save(t, r, renewed); !got.GraceExpiresAt.IsZero() {
			t.Errorf("kỳ mới còn mang ân hạn cũ: %v", got.GraceExpiresAt)
		}
	})

	t.Run("chủ chỉ đổi khi tài khoản kia mua kỳ mới", func(t *testing.T) {
		r, newUser := f(t)
		buyer, other := newUser(), newUser()
		save(t, r, entitlement(buyer))

		steal := entitlement(other)
		steal.BoughtByUser, steal.SignedAt = true, day(1)
		if got := save(t, r, steal); got.UserID != buyer {
			t.Error("cùng một kỳ mà đổi được chủ")
		}
		steal.BoughtByUser, steal.PurchasedAt = false, day(30)
		if got := save(t, r, steal); got.UserID != buyer {
			t.Error("kỳ mới không do tài khoản kia mua mà vẫn đổi chủ")
		}

		steal.BoughtByUser, steal.ExpiresAt = true, day(60)
		if got := save(t, r, steal); got.UserID != other {
			t.Error("người trả tiền cho kỳ mới không nhận được gói")
		}
		if left, err := r.OfUser(ctx, buyer); err != nil || len(left) != 0 {
			t.Errorf("chủ cũ còn giữ %d quyền lợi, err %v", len(left), err)
		}
	})

	t.Run("nhiều tài khoản cùng gửi một hoá đơn thì chỉ một người được", func(t *testing.T) {
		r, newUser := f(t)
		const n = 8
		users := make([]string, n)
		for i := range users {
			users[i] = newUser()
		}
		var wg sync.WaitGroup
		owners := make([]string, n)
		for i, u := range users {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got, err := r.Upsert(ctx, entitlement(u))
				if err != nil {
					t.Errorf("Upsert: %v", err)
				}
				owners[i] = got.UserID
			}()
		}
		wg.Wait()
		for _, o := range owners {
			if o == "" || o != owners[0] {
				t.Fatalf("mỗi người được báo một chủ khác nhau: %v", owners)
			}
		}
	})

	t.Run("chỉ thấy quyền lợi của mình", func(t *testing.T) {
		r, newUser := f(t)
		u := newUser()
		save(t, r, entitlement(u))
		if mine, err := r.OfUser(ctx, u); err != nil || len(mine) != 1 {
			t.Errorf("của mình: %d, %v", len(mine), err)
		}
		if other, err := r.OfUser(ctx, ids.New()); err != nil || len(other) != 0 {
			t.Errorf("của người lạ: %d, %v", len(other), err)
		}
	})
}
