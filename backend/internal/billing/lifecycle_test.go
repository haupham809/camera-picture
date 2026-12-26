package billing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/billing/billingtest"
	"github.com/hauph/camera/backend/internal/ids"
)

func TestMemRepoConformance(t *testing.T) {
	billingtest.Run(t, func(*testing.T) (billing.Repo, func() string) {
		return billing.NewMemRepo(), ids.New
	})
}

type receipts map[string]billing.Purchase

func (r receipts) Verify(_ context.Context, _ billing.Platform, receipt string) (billing.Purchase, error) {
	p, ok := r[receipt]
	if !ok {
		return billing.Purchase{}, errors.New("hoá đơn lạ")
	}
	return p, nil
}

type world struct {
	t     *testing.T
	svc   *billing.Service
	shop  receipts
	clock time.Time
	users map[string]bool
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, shop: receipts{}, clock: time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC),
		users: map[string]bool{"minh": true, "lan": true}}
	w.svc = billing.NewService(billing.NewMemRepo(), w.shop, nil, func() time.Time { return w.clock })
	w.svc.SetAccountLookup(func(_ context.Context, id string) (bool, error) { return w.users[id], nil })
	return w
}

func (w *world) period(product, token string) billing.Purchase {
	return billing.Purchase{
		Platform: billing.PlatformApple, TransactionID: "goc-1", ProductID: product, AccountToken: token,
		PurchasedAt: w.clock, SignedAt: w.clock, ExpiresAt: w.clock.AddDate(0, 0, 30),
	}
}

func (w *world) redeem(user string, p billing.Purchase) error {
	w.shop["r"] = p
	_, err := w.svc.Redeem(context.Background(), user, billing.PlatformApple, "r")
	return err
}

func (w *world) notify(p billing.Purchase) {
	w.t.Helper()
	if err := w.svc.HandleStoreNotification(context.Background(), p); err != nil {
		w.t.Fatalf("thông báo: %v", err)
	}
}

// plan khẳng định dung lượng MUA THÊM, tính bằng GiB.
func (w *world) plan(user string, want int64, why string) {
	w.t.Helper()
	q, err := w.svc.QuotaBytes(context.Background(), user)
	if err != nil {
		w.t.Fatal(err)
	}
	if got := (q - billing.FreeQuotaBytes) / billing.GiB; got != want {
		w.t.Errorf("%s: gói của %s = %d GiB, muốn %d GiB", why, user, got, want)
	}
}

const (
	gb100 = "storage_100gb_monthly"
	tb1   = "storage_1tb_monthly"
)

func TestReceiptOfAnotherAccountIsRejected(t *testing.T) {
	w := newWorld(t)
	p := w.period(tb1, "MINH")
	if err := w.redeem("lan", p); !errors.Is(err, billing.ErrAlreadyClaimed) {
		t.Fatalf("lỗi = %v, muốn ErrAlreadyClaimed dù người mua chưa nhận gói", err)
	}
	w.plan("lan", 0, "hoá đơn của người khác")
	if err := w.redeem("minh", p); err != nil {
		t.Fatalf("người mua: %v", err)
	}
	w.plan("minh", 1024, "người mua")
}

func TestPurchaseWithoutAccountGoesToFirstClaimant(t *testing.T) {
	w := newWorld(t)
	p := w.period(gb100, "")
	w.notify(p)
	if err := w.redeem("lan", p); err != nil {
		t.Fatal(err)
	}
	if err := w.redeem("minh", p); !errors.Is(err, billing.ErrAlreadyClaimed) {
		t.Fatalf("lỗi = %v", err)
	}
	w.plan("lan", 100, "mua trước khi đăng nhập")
}

func TestDeletedAccountDoesNotLockSubscription(t *testing.T) {
	w := newWorld(t)
	p := w.period(tb1, "da-xoa")
	if err := w.redeem("minh", p); err != nil {
		t.Fatalf("thuê bao còn hạn bị khoá vào tài khoản đã xoá: %v", err)
	}
	w.plan("minh", 1024, "tài khoản cũ đã xoá")

	p.SignedAt, p.Revoked = w.clock.Add(time.Hour), true
	w.notify(p)
	w.plan("minh", 0, "hoàn tiền vẫn tới đúng chủ hiện tại")
}

func TestUpgradeReplacesPlan(t *testing.T) {
	w := newWorld(t)
	first := w.period(gb100, "minh")
	if err := w.redeem("minh", first); err != nil {
		t.Fatal(err)
	}
	w.clock = w.clock.AddDate(0, 0, 5)
	upgrade := w.period(tb1, "minh")
	w.notify(upgrade)
	w.plan("minh", 1024, "nâng gói")
	if err := w.redeem("minh", first); err != nil {
		t.Fatalf("hoá đơn cũ tới trễ phải được nhận để app đóng giao dịch: %v", err)
	}
	w.plan("minh", 1024, "hoá đơn gói cũ tới sau")

	// Kể cả khi store cấp một mã thuê bao khác, cùng nhóm vẫn chỉ tính một gói.
	other := w.period(gb100, "minh")
	other.TransactionID = "goc-2"
	if err := w.redeem("minh", other); err != nil {
		t.Fatal(err)
	}
	w.plan("minh", 1024, "hai gói chồng nhau trong một nhóm")
}

func TestFamilyShareIsItsOwnGrant(t *testing.T) {
	w := newWorld(t)
	if err := w.redeem("minh", w.period(tb1, "minh")); err != nil {
		t.Fatal(err)
	}
	shared := w.period(tb1, "minh")
	shared.TransactionID, shared.FamilyShared = "goc-lan", true
	w.notify(shared)
	w.plan("lan", 0, "thông báo gia đình không nói ai được nhận")
	if err := w.redeem("lan", shared); err != nil {
		t.Fatalf("thành viên gia đình: %v", err)
	}
	w.plan("lan", 1024, "thành viên gia đình")

	shared.Revoked, shared.SignedAt = true, w.clock.Add(time.Hour)
	w.notify(shared)
	w.plan("lan", 0, "rời gia đình")
	w.plan("minh", 1024, "người trả tiền không bị ảnh hưởng")
}

func TestGraceRetryAndExpiry(t *testing.T) {
	w := newWorld(t)
	p := w.period(tb1, "minh")
	// Thông báo tới trước khi app kịp gửi hoá đơn, và lặp lại.
	w.notify(p)
	w.notify(p)
	w.plan("minh", 1024, "cấp từ thông báo")

	w.clock = p.ExpiresAt.Add(time.Hour)
	w.plan("minh", 0, "thử trừ tiền lại mà không có ân hạn")

	failed := p
	failed.SignedAt, failed.GraceExpiresAt = w.clock, p.ExpiresAt.AddDate(0, 0, 16)
	w.notify(failed)
	w.plan("minh", 1024, "trong ân hạn")

	w.clock = failed.GraceExpiresAt.Add(time.Minute)
	w.plan("minh", 0, "hết ân hạn")

	w.notify(w.period(tb1, "minh"))
	w.plan("minh", 1024, "trừ được tiền sau khi đã hết")
}

func TestResubscribeFromAnotherAccount(t *testing.T) {
	w := newWorld(t)
	old := w.period(gb100, "minh")
	if err := w.redeem("minh", old); err != nil {
		t.Fatal(err)
	}
	w.clock = w.clock.AddDate(0, 3, 0)
	// Cùng Apple ID nên Apple giữ nguyên mã thuê bao, dù lần này mua cho Lan.
	w.notify(w.period(tb1, "lan"))
	w.plan("lan", 1024, "người trả tiền cho kỳ mới")
	w.plan("minh", 0, "chủ cũ")
	if err := w.redeem("minh", old); !errors.Is(err, billing.ErrAlreadyClaimed) {
		t.Errorf("chủ cũ gửi lại hoá đơn cũ: %v", err)
	}
}

func TestUnknownProductOnKnownSubscriptionIsRetried(t *testing.T) {
	w := newWorld(t)
	if err := w.redeem("minh", w.period(tb1, "minh")); err != nil {
		t.Fatal(err)
	}
	w.clock = w.clock.AddDate(0, 0, 1)
	// Gói mới có trên store trước khi server biết: phải báo lỗi để store gửi lại.
	if err := w.svc.HandleStoreNotification(context.Background(), w.period("goi_moi", "minh")); !errors.Is(err, billing.ErrUnknownProduct) {
		t.Errorf("lỗi = %v, muốn ErrUnknownProduct", err)
	}
	stranger := w.period("goi_moi", "minh")
	stranger.TransactionID = "goc-la"
	w.notify(stranger)
	w.notify(billing.Purchase{}) // thông báo TEST
}
