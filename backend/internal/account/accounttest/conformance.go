// Package accounttest là bộ test tuân thủ của account.Repo, chạy cho cả bản trong bộ nhớ
// lẫn bản Postgres.
package accounttest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

// Env là một bộ kho cùng nhìn vào một nguồn dữ liệu.
type Env struct {
	Accounts account.Repo
	Auth     auth.Repo
	Store    store.Store
	Billing  billing.Repo
	Presets  preset.Repo
	Delivery delivery.Repo
	// NewID sinh id hợp lệ với kho.
	NewID func() string
	// Advance đẩy đồng hồ của Store.
	Advance func(time.Duration)
}

type person struct {
	id, email, presetID, sessionID, imageID, key, drive, pending string
	token                                                        []byte
}

func Run(t *testing.T, newEnv func(t *testing.T) Env) {
	t.Run("xoá hết của mình, không đụng tới người khác", func(t *testing.T) { testDelete(t, newEnv(t)) })
	t.Run("file còn lại được dọn sau khi tài khoản đã mất", func(t *testing.T) { testFiles(t, newEnv(t)) })
	t.Run("giao dịch cũ không dùng lại được", func(t *testing.T) { testPurchases(t, newEnv(t)) })
	t.Run("đăng ký lại bằng email cũ là tài khoản mới tinh", func(t *testing.T) { testSignUpAgain(t, newEnv(t)) })
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func add(t *testing.T, e Env, name string) person {
	t.Helper()
	ctx, now := context.Background(), time.Now()
	p := person{email: name + "@example.test", token: []byte("token-" + name)}
	u, err := e.Auth.CreateUser(ctx, p.email, name, true)
	must(t, err)
	p.id = u.ID
	must(t, e.Auth.SetPasswordHash(ctx, p.id, []byte("hash")))
	must(t, e.Auth.LinkIdentity(ctx, auth.IdentityRecord{
		UserID: p.id, Provider: auth.ProviderGoogle, Subject: "sub-" + name, Email: p.email}))
	must(t, e.Auth.CreateSession(ctx, p.id, p.token, now.Add(time.Hour)))
	must(t, e.Auth.SaveEmailCode(ctx, auth.EmailCode{
		UserID: p.id, Purpose: auth.PurposeReset, Email: p.email,
		Hash: []byte("hash-ma-" + name), ExpiresAt: now.Add(auth.EmailCodeTTL)}))

	p.presetID = e.NewID()
	must(t, e.Presets.Create(ctx, preset.Preset{ID: p.presetID, UserID: p.id, Name: "Ấm", Version: 1,
		Basic: map[string]float64{"exposure": 0.5}, CreatedAt: now, UpdatedAt: now}, preset.LUT{}, 10))
	must(t, e.Delivery.Put(ctx, p.id, delivery.Profile{Creator: name}))
	_, err = e.Billing.Upsert(ctx, billing.Entitlement{UserID: p.id, Platform: billing.PlatformApple,
		TransactionID: "tx-" + name, ProductID: "goi", StorageBytes: 1, ExpiresAt: now.Add(time.Hour)})
	must(t, err)

	sess, err := e.Store.CreateSession(ctx, p.id, "Buổi của "+name, "", now)
	must(t, err)
	p.sessionID = sess.ID
	res, err := e.Store.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{
		{ClientID: "a", Filename: "a.NEF", Format: protocol.FormatNEF, CapturedAt: now}})
	must(t, err)
	p.imageID = res.IDs["a"]
	p.key, p.pending, p.drive = "k/"+name, "k/do-dang-"+name, "drive-"+name
	must(t, e.Store.ConfirmAsset(ctx, p.imageID, store.AssetCommit{Tier: protocol.TierPreview,
		Provider: storage.ProviderManaged, StorageKey: p.key, ByteSize: 10, QuotaBytes: -1}))
	must(t, e.Store.ConfirmAsset(ctx, p.imageID, store.AssetCommit{Tier: protocol.TierExport,
		Provider: storage.ProviderGoogleDrive, StorageKey: p.drive, ByteSize: 10, QuotaBytes: -1}))
	return p
}

// exists kiểm người này còn nguyên hay đã mất hẳn; trả tên những thứ trái với mong đợi.
func (p person) mismatches(e Env, want bool) []string {
	ctx := context.Background()
	var bad []string
	check := func(what string, got bool) {
		if got != want {
			bad = append(bad, what)
		}
	}
	_, err := e.Auth.UserByID(ctx, p.id)
	check("người dùng", err == nil)
	_, err = e.Auth.UserByEmail(ctx, p.email)
	check("tra theo email", err == nil)
	_, err = e.Auth.SessionByTokenHash(ctx, p.token)
	check("phiên đăng nhập", err == nil)
	_, err = e.Auth.ClaimEmailCode(ctx, auth.PurposeReset, p.email, time.Now())
	check("mã email đang chờ", err == nil)
	_, err = e.Auth.PasswordHash(ctx, p.id)
	check("mật khẩu", err == nil)
	ids, _ := e.Auth.IdentitiesOf(ctx, p.id)
	check("danh tính", len(ids) > 0)
	_, err = e.Store.GetSession(ctx, p.sessionID)
	check("buổi chụp", err == nil)
	_, err = e.Store.GetImage(ctx, p.imageID)
	check("ảnh", err == nil)
	used, _ := e.Store.Used(ctx, p.id)
	check("dung lượng đã dùng", used > 0)
	presets, _ := e.Presets.List(ctx, p.id)
	check("preset", len(presets) > 0)
	_, err = e.Delivery.Get(ctx, p.id)
	check("hồ sơ giao ảnh", err == nil)
	bought, _ := e.Billing.OfUser(ctx, p.id)
	check("quyền lợi", len(bought) > 0)
	return bad
}

func testDelete(t *testing.T, e Env) {
	ctx := context.Background()
	gone, stays := add(t, e, "an"), add(t, e, "binh")
	if bad := gone.mismatches(e, true); len(bad) > 0 {
		t.Fatalf("dữ liệu mẫu thiếu %v", bad)
	}
	must(t, e.Accounts.Delete(ctx, gone.id))
	if bad := gone.mismatches(e, false); len(bad) > 0 {
		t.Errorf("còn sót: %v", bad)
	}
	if bad := stays.mismatches(e, true); len(bad) > 0 {
		t.Errorf("xoá lây sang người khác: %v", bad)
	}
	for _, id := range []string{gone.id, e.NewID(), "khong-phai-uuid"} {
		if err := e.Accounts.Delete(ctx, id); !errors.Is(err, account.ErrNotFound) {
			t.Errorf("xoá %q: %v, muốn ErrNotFound", id, err)
		}
	}
}

func testFiles(t *testing.T, e Env) {
	ctx := context.Background()
	gone, stays := add(t, e, "an"), add(t, e, "binh")
	// Upload còn dở, và một file Drive đang chờ dọn vì bản xuất không được xác nhận.
	must(t, e.Store.DeferObjectDelete(ctx, storage.ProviderManaged, gone.id, gone.pending, time.Now().Add(store.UploadGrace)))
	must(t, e.Store.DeferObjectDelete(ctx, storage.ProviderGoogleDrive, gone.id, "drive-thua", time.Now()))
	must(t, e.Accounts.Delete(ctx, gone.id))

	broken := true
	var removed []string
	sweep := func() error {
		_, err := e.Store.PurgeObjects(ctx, 100, func(_ context.Context, p storage.ProviderID, user, key string) error {
			if p != storage.ProviderManaged {
				t.Errorf("đụng tới file trên %s của người dùng: %s", p, key)
			}
			if user != gone.id {
				t.Errorf("dọn file %s của %s", key, user)
			}
			if broken && key == gone.key {
				return errors.New("kho lưu trữ sập giữa chừng")
			}
			removed = append(removed, key)
			return nil
		})
		return err
	}
	// URL tải lên còn hạn thì chưa được dọn, nếu không file ghi lại sau đó thành rác.
	must(t, sweep())
	if len(removed) != 0 {
		t.Fatalf("dọn quá sớm: %v", removed)
	}
	e.Advance(store.ObjectGCDelay + time.Minute)
	if err := sweep(); err == nil {
		t.Error("lỗi của nơi lưu trữ bị nuốt mất")
	}
	broken = false
	e.Advance(25 * time.Hour)
	must(t, sweep())
	slices.Sort(removed)
	want := []string{gone.pending, gone.key}
	slices.Sort(want)
	if !slices.Equal(removed, want) {
		t.Errorf("đã dọn %v, muốn %v", removed, want)
	}
	if bad := stays.mismatches(e, true); len(bad) > 0 {
		t.Errorf("mất dữ liệu của người khác: %v", bad)
	}
}

type anyReceipt struct{ tx string }

func (r anyReceipt) Verify(context.Context, billing.Platform, string) (billing.Purchase, error) {
	return billing.Purchase{Platform: billing.PlatformApple, TransactionID: r.tx,
		ProductID: "storage_1tb_monthly", ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func testPurchases(t *testing.T, e Env) {
	ctx := context.Background()
	gone, stays := add(t, e, "an"), add(t, e, "binh")
	must(t, e.Accounts.Delete(ctx, gone.id))

	svc := billing.NewService(e.Billing, anyReceipt{"tx-an"}, nil, nil)
	if _, err := svc.Redeem(ctx, stays.id, billing.PlatformApple, "x"); !errors.Is(err, billing.ErrAlreadyClaimed) {
		t.Errorf("dùng lại giao dịch của tài khoản đã xoá: %v, muốn ErrAlreadyClaimed", err)
	}
	// Apple vẫn báo gia hạn cho gói người dùng chưa huỷ; trả lỗi là bị gửi lại mãi.
	p, _ := anyReceipt{"tx-an"}.Verify(ctx, billing.PlatformApple, "")
	if err := svc.HandleStoreNotification(ctx, p); err != nil {
		t.Errorf("thông báo cho tài khoản đã xoá: %v", err)
	}
	if list, err := e.Billing.OfUser(ctx, stays.id); err != nil || len(list) != 1 {
		t.Errorf("quyền lợi của người khác bị đổi: %v %v", list, err)
	}
	if _, err := billing.NewService(e.Billing, anyReceipt{"tx-moi"}, nil, nil).
		Redeem(ctx, stays.id, billing.PlatformApple, "x"); err != nil {
		t.Errorf("giao dịch mới bị từ chối oan: %v", err)
	}
}

func testSignUpAgain(t *testing.T, e Env) {
	ctx := context.Background()
	gone := add(t, e, "an")
	must(t, e.Accounts.Delete(ctx, gone.id))
	u, err := e.Auth.CreateUser(ctx, gone.email, "An", false)
	must(t, err)
	if u.ID == gone.id {
		t.Error("dùng lại id cũ")
	}
	must(t, e.Auth.LinkIdentity(ctx, auth.IdentityRecord{UserID: u.ID, Provider: auth.ProviderGoogle, Subject: "sub-an"}))
	if list, err := e.Store.ListSessions(ctx, u.ID, "", 0, nil); err != nil || len(list) != 0 {
		t.Errorf("thấy lại buổi chụp cũ: %v %v", list, err)
	}
}
