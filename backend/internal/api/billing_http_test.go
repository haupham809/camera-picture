package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store/memory"
)

// fakeAppStore đóng vai Apple ở cả hai đường: hoá đơn app gửi lên và webhook.
type fakeAppStore map[string]billing.Purchase

func (f fakeAppStore) Verify(_ context.Context, _ billing.Platform, receipt string) (billing.Purchase, error) {
	p, ok := f[receipt]
	if !ok {
		return p, errors.New("hoá đơn lạ")
	}
	return p, nil
}

func (f fakeAppStore) VerifyNotification(payload string) (billing.Purchase, string, error) {
	p, err := f.Verify(context.Background(), billing.PlatformApple, payload)
	return p, "TEST", err
}

// paidStorage lấy hạn mức từ gói đang có thay vì con số cố định.
type paidStorage struct {
	*fakeManaged
	billing *billing.Service
}

func (p paidStorage) Usage(ctx context.Context, userID string) (storage.Usage, error) {
	u, err := p.fakeManaged.Usage(ctx, userID)
	if err != nil {
		return u, err
	}
	u.LimitBytes, err = p.billing.QuotaBytes(ctx, userID)
	return u, err
}

type plansBody struct {
	Plans []struct {
		ProductID    string `json:"productId"`
		StorageBytes int64  `json:"storageBytes"`
	} `json:"plans"`
	Current []struct {
		ProductID string    `json:"productId"`
		ExpiresAt time.Time `json:"expiresAt"`
		InGrace   bool      `json:"inGrace"`
	} `json:"current"`
	FreeBytes int64 `json:"freeBytes"`
}

func newShop(t *testing.T) (http.Handler, fakeAppStore, *fakeManaged) {
	t.Helper()
	shop := fakeAppStore{}
	svc := billing.NewService(billing.NewMemRepo(), shop, nil, time.Now)
	mem := memory.New(ids.New, time.Now)
	fake := &fakeManaged{store: mem, objects: map[string]int64{}}
	h := New(mem, auth.NewService(memrepo.New(time.Now), nil, time.Now), StorageDeps{
		Registry: storage.NewRegistry(paidStorage{fake, svc}), Billing: svc, AppleNotifications: shop,
	}, slog.New(slog.NewTextHandler(io.Discard, nil))).Routes()
	return h, shop, fake
}

func TestPlansFollowPurchases(t *testing.T) {
	h, shop, _ := newShop(t)
	buyer, other := signUpAs(t, h, "mua@example.com"), signUpAs(t, h, "khac@example.com")
	plans := func(c *testClient) plansBody {
		t.Helper()
		rec := c.do(t, "GET", "/v1/billing/plans", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("plans: %d %s", rec.Code, rec.Body)
		}
		return decodeInto[plansBody](t, rec)
	}
	redeem := func(c *testClient, receipt string) (int, bool) {
		t.Helper()
		rec := c.do(t, "POST", "/v1/billing/redeem", map[string]any{"platform": "apple", "receipt": receipt})
		if rec.Code != http.StatusOK {
			return rec.Code, false
		}
		return rec.Code, decodeInto[struct {
			Active bool `json:"active"`
		}](t, rec).Active
	}

	before := plans(buyer)
	if len(before.Plans) != 3 || before.Plans[0].ProductID != "storage_100gb_monthly" ||
		before.Current == nil || len(before.Current) != 0 || before.FreeBytes != billing.FreeQuotaBytes {
		t.Fatalf("chưa mua gì: %+v", before)
	}

	now := time.Now()
	p := billing.Purchase{Platform: billing.PlatformApple, TransactionID: "goc", ProductID: "storage_1tb_monthly",
		PurchasedAt: now.Add(-time.Hour), SignedAt: now.Add(-time.Hour), ExpiresAt: now.Add(-time.Minute)}
	shop["het-han"] = p
	if code, active := redeem(buyer, "het-han"); code != http.StatusOK || active {
		t.Errorf("hoá đơn thật đã hết hạn: %d active=%v, muốn 200 và không có hiệu lực", code, active)
	}

	p.SignedAt, p.GraceExpiresAt = now, now.Add(time.Hour)
	shop["an-han"] = p
	if rec := do(t, h, "POST", "/v1/billing/apple/notifications", map[string]any{"signedPayload": "an-han"}); rec.Code != http.StatusOK {
		t.Fatalf("webhook: %d %s", rec.Code, rec.Body)
	}
	got := plans(buyer).Current
	if len(got) != 1 || !got[0].InGrace || !got[0].ExpiresAt.Equal(p.GraceExpiresAt) {
		t.Errorf("trong ân hạn: %+v", got)
	}

	if code, _ := redeem(other, "an-han"); code != http.StatusConflict {
		t.Errorf("hoá đơn của người khác: %d, muốn 409", code)
	}
	if got := plans(other).Current; len(got) != 0 {
		t.Errorf("thấy gói của người khác: %+v", got)
	}
}

func TestPlansHiddenWhenReceiptsCannotBeVerified(t *testing.T) {
	h, _ := newManagedServer(0)
	c := signUpAs(t, h, "a@example.com")
	if rec := c.do(t, "GET", "/v1/billing/plans", nil); rec.Code != http.StatusNotImplemented {
		t.Fatalf("plans = %d, muốn 501: bán khi không cấp được gói là lấy tiền rồi bỏ đó", rec.Code)
	}
}

// Gói hết hạn khi đang dùng quá mức miễn phí: ảnh cũ vẫn tải về được, chỉ ngừng nhận mới.
func TestOverQuotaAfterPlanEndsKeepsPhotos(t *testing.T) {
	h, shop, fake := newShop(t)
	c := signUpAs(t, h, "a@example.com")
	selectManaged(t, c)
	now := time.Now()
	p := billing.Purchase{Platform: billing.PlatformApple, TransactionID: "goc", ProductID: "storage_100gb_monthly",
		PurchasedAt: now, SignedAt: now, ExpiresAt: now.Add(time.Hour)}
	shop["mua"] = p
	if rec := c.do(t, "POST", "/v1/billing/redeem", map[string]any{"platform": "apple", "receipt": "mua"}); rec.Code != http.StatusOK {
		t.Fatalf("redeem: %d", rec.Code)
	}

	rec := c.do(t, "POST", "/v1/sessions", map[string]any{"name": "Tiệc cưới"})
	sid := decodeInto[struct{ ID string }](t, rec).ID
	kept, blocked := mkImage(t, c, sid, "a"), mkImage(t, c, sid, "b")
	const size = 5 * billing.GiB
	up := uploadURL(t, c, kept, protocol.TierOriginal, size)
	fake.put(up.StorageKey, size)
	if code, msg := confirm(t, c, kept, protocol.TierOriginal, up.StorageKey); code != http.StatusNoContent {
		t.Fatalf("confirm khi còn gói: %d %s", code, msg)
	}

	p.SignedAt, p.Revoked = now.Add(time.Minute), true
	shop["hoan-tien"] = p
	if rec := do(t, h, "POST", "/v1/billing/apple/notifications", map[string]any{"signedPayload": "hoan-tien"}); rec.Code != http.StatusOK {
		t.Fatalf("webhook: %d", rec.Code)
	}

	if rec := c.do(t, "GET", "/v1/images/"+kept+"/assets/original/download-url", nil); rec.Code != http.StatusOK {
		t.Errorf("không tải được ảnh cũ sau khi hết gói: %d %s", rec.Code, rec.Body)
	}
	if _, still := fake.objects[up.StorageKey]; !still {
		t.Error("ảnh cũ bị xoá khi hết gói")
	}
	rec = c.do(t, "POST", "/v1/images/"+blocked+"/assets/upload-url", protocol.UploadURLRequest{Tier: protocol.TierPreview, ByteSize: 1})
	if rec.Code != http.StatusInsufficientStorage {
		t.Errorf("vẫn nhận ảnh mới khi vượt hạn mức: %d", rec.Code)
	}
	usage := decodeInto[storage.Usage](t, c.do(t, "GET", "/v1/storage/usage", nil))
	if usage.UsedBytes != size || usage.LimitBytes != billing.FreeQuotaBytes {
		t.Errorf("usage = %+v", usage)
	}
}
