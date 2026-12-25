package pg_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/pg"
	"github.com/hauph/camera/backend/migrations"
)

// TestObjectGCSchedule chạy với đồng hồ giả để thấy được cả vòng đời: file bị thay và
// file của ảnh đã xoá chỉ biến mất SAU khi mọi URL upload cũ đã hết hạn.
func TestObjectGCSchedule(t *testing.T) {
	ctx := context.Background()
	base, ok := newStore(t).(*pgStore)
	if !ok {
		t.Fatal("không lấy được pgStore")
	}
	now := time.Now()
	s := pg.NewStore(base.pool, func() time.Time { return now })

	sess, err := s.CreateSession(ctx, base.TestUserID(t), "x", "", now)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{{ClientID: "c", Filename: "a.NEF", CapturedAt: now}})
	if err != nil {
		t.Fatal(err)
	}
	img := res.IDs["c"]

	for _, key := range []string{"cu", "moi"} {
		if err := s.ConfirmAsset(ctx, img, store.AssetCommit{Tier: protocol.TierOriginal,
			Provider: storage.ProviderManaged, StorageKey: key, ByteSize: 1, QuotaBytes: 100}); err != nil {
			t.Fatal(err)
		}
	}

	fail := false
	purge := func() (keys []string, err error) {
		_, err = s.PurgeObjects(ctx, 10, func(_ context.Context, _ storage.ProviderID, uid, key string) error {
			if uid != sess.UserID {
				t.Errorf("userID = %q", uid)
			}
			if fail {
				return errors.New("storage đang hỏng")
			}
			keys = append(keys, key)
			return nil
		})
		return keys, err
	}

	if got, err := purge(); err != nil || len(got) != 0 {
		t.Errorf("dọn quá sớm: %v %v", got, err)
	}
	now = now.Add(store.ObjectGCDelay + time.Minute)
	if got, err := purge(); err != nil || !slices.Equal(got, []string{"cu"}) {
		t.Errorf("dọn %v (%v), muốn [cu]", got, err)
	}

	if err := s.SoftDeleteImage(ctx, img); err != nil {
		t.Fatal(err)
	}
	now = now.Add(store.ObjectGCDelay + time.Minute)
	fail = true
	if _, err := purge(); err == nil {
		t.Error("nuốt mất lỗi xoá object")
	}
	// Lỗi tạm thời không được làm object thành rác vĩnh viễn.
	fail = false
	now = now.Add(2 * time.Hour)
	if got, err := purge(); err != nil || !slices.Equal(got, []string{"moi"}) {
		t.Errorf("thử lại dọn %v (%v), muốn [moi]", got, err)
	}
}

// TestLinkIdentityNeverChangesOwner: ràng buộc phải nằm trong câu SQL, vì hai tài
// khoản có thể liên kết cùng một danh tính đúng cùng lúc.
func TestLinkIdentityNeverChangesOwner(t *testing.T) {
	ctx := context.Background()
	repo := pg.NewAuthRepo(newPool(t), time.Now)
	a, _ := repo.CreateUser(ctx, "a@example.com", "", true)
	b, _ := repo.CreateUser(ctx, "b@example.com", "", true)
	rec := auth.IdentityRecord{UserID: a.ID, Provider: auth.ProviderGoogle, Subject: "sub"}

	for i := 0; i < 2; i++ {
		if err := repo.LinkIdentity(ctx, rec); err != nil {
			t.Fatalf("liên kết lần %d: %v", i+1, err)
		}
	}
	rec.UserID = b.ID
	if err := repo.LinkIdentity(ctx, rec); !errors.Is(err, auth.ErrIdentityTaken) {
		t.Errorf("lỗi = %v, muốn ErrIdentityTaken", err)
	}
	if u, err := repo.UserByIdentity(ctx, auth.ProviderGoogle, "sub"); err != nil || u.ID != a.ID {
		t.Errorf("chủ = %q (%v), muốn %q", u.ID, err, a.ID)
	}
}

func TestListSessionsBadCursor(t *testing.T) {
	s := newStore(t)
	user := s.(*pgStore).TestUserID(t)
	_, err := s.ListSessions(context.Background(), user, "", 10, &store.SessionCursor{StartedAt: time.Now(), ID: "khong-phai-uuid"})
	if !errors.Is(err, store.ErrInvalidCursor) {
		t.Errorf("lỗi = %v, muốn ErrInvalidCursor", err)
	}
}

// TestMigration0004RebuildsUsage: trước 0004 confirm không cộng dung lượng. Nếu không
// dựng lại số đếm, lần xoá ảnh cũ đầu tiên sẽ trừ một khoản chưa từng được cộng.
func TestMigration0004RebuildsUsage(t *testing.T) {
	ctx := context.Background()
	conn, err := newPool(t).Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%v", err)
		}
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Dựng lại lược đồ cũ trong một schema tạm, rồi hoàn tác tất cả.
	defer func() { _ = tx.Rollback(ctx) }()
	exec("CREATE SCHEMA truoc_0004; SET LOCAL search_path = truoc_0004")
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		body, err := migrations.FS.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(e.Name(), "0004") {
			exec(`
				INSERT INTO users (id) VALUES ('00000000-0000-7000-8000-000000000001');
				INSERT INTO sessions (id, user_id, name, started_at)
					VALUES ('00000000-0000-7000-8000-000000000002', '00000000-0000-7000-8000-000000000001', 'x', now());
				INSERT INTO images (id, session_id, client_id, filename, format, byte_size, captured_at, is_raw, revision)
					VALUES ('00000000-0000-7000-8000-000000000003', '00000000-0000-7000-8000-000000000002', 'c', 'a', 'NEF', 1, now(), true, 1);
				INSERT INTO image_assets (image_id, tier, storage_key, byte_size, provider) VALUES
					('00000000-0000-7000-8000-000000000003', 'original', 'k1', 100, 'managed'),
					('00000000-0000-7000-8000-000000000003', 'thumb', 'k2', -5, 'managed'),
					('00000000-0000-7000-8000-000000000003', 'export', 'k3', 900, 'google_drive')`)
		}
		exec(string(body))
	}
	var used int64
	if err := conn.QueryRow(ctx, "SELECT used_bytes FROM storage_usage").Scan(&used); err != nil {
		t.Fatal(err)
	}
	if used != 100 {
		t.Errorf("used_bytes = %d, muốn 100", used)
	}
}
