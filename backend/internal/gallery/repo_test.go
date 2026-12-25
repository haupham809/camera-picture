package gallery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/migrate"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

const defaultDSN = "postgres://camera:camera@127.0.0.1:5434/camera_e?sslmode=disable"

// photoSpec mô tả một ảnh cần gieo. Mặc định có thumb và preview trên managed.
type photoSpec struct {
	name     string
	rating   int
	flagged  bool
	rejected bool
	deleted  bool
	tiers    []protocol.AssetTier
	provider string
	at       time.Time
}

// fixture gieo dữ liệu nền (người dùng, buổi chụp, ảnh) theo cách riêng của từng bản
// Repo, để MỌI test bên dưới chạy y hệt trên cả hai.
type fixture interface {
	repo() Repo
	user(t *testing.T) string
	session(t *testing.T, userID string) string
	photo(t *testing.T, sessionID string, p photoSpec) string
	update(t *testing.T, imageID string, p photoSpec)
}

func (p photoSpec) defaults() photoSpec {
	if p.name == "" {
		p.name = "DSC_0001.NEF"
	}
	if p.tiers == nil {
		p.tiers = []protocol.AssetTier{protocol.TierThumb, protocol.TierPreview, protocol.TierOriginal}
	}
	if p.provider == "" {
		p.provider = "managed"
	}
	if p.at.IsZero() {
		p.at = time.Date(2026, 5, 1, 9, 0, 0, 0, time.UTC)
	}
	return p
}

// ---- bộ nhớ ----

type memFixture struct {
	mu       sync.Mutex
	r        *MemRepo
	sessions map[string]store.Session
	images   map[string][]string
	recs     map[string]protocol.ImageRecord
	edits    map[string]protocol.EditRecord
}

func (f *memFixture) GetSession(_ context.Context, id string) (store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[id]
	if !ok {
		return s, store.ErrNotFound
	}
	return s, nil
}

// Changes phân trang từng bản ghi một, và trả CHỈNH SỬA TRƯỚC ẢNH, để ép MemRepo xử
// lý đúng cả HasMore lẫn thứ tự bất lợi.
func (f *memFixture) Changes(_ context.Context, id string, since int64, _ int) (protocol.ChangesResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	list := f.images[id]
	n := int64(len(list))
	resp := protocol.ChangesResponse{Revision: since}
	if since >= 2*n {
		return resp, nil
	}
	if since < n {
		if e, ok := f.edits[list[since]]; ok {
			resp.Edits = append(resp.Edits, e)
		}
	} else {
		resp.Images = append(resp.Images, f.recs[list[since-n]])
	}
	resp.Revision = since + 1
	resp.HasMore = since+1 < 2*n
	return resp, nil
}

func (f *memFixture) repo() Repo             { return f.r }
func (f *memFixture) user(*testing.T) string { return ids.New() }
func (f *memFixture) session(_ *testing.T, uid string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := ids.New()
	f.sessions[id] = store.Session{ID: id, UserID: uid}
	return id
}
func (f *memFixture) photo(t *testing.T, sid string, p photoSpec) string {
	id := ids.New()
	f.mu.Lock()
	f.images[sid] = append(f.images[sid], id)
	f.mu.Unlock()
	f.update(t, id, p)
	return id
}
func (f *memFixture) update(_ *testing.T, id string, p photoSpec) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p = p.defaults()
	assets := map[protocol.AssetTier]protocol.AssetRecord{}
	for _, tier := range p.tiers {
		assets[tier] = protocol.AssetRecord{
			Provider: p.provider, StorageKey: "secret-key/" + id, Width: 1500, Height: 1000,
		}
	}
	f.recs[id] = protocol.ImageRecord{ID: id, Filename: p.name, CapturedAt: p.at, Assets: assets, Deleted: p.deleted}
	f.edits[id] = protocol.EditRecord{ImageID: id, Rating: p.rating, Flagged: p.flagged, Rejected: p.rejected}
}

// ---- Postgres ----

type pgFixture struct {
	r    *PGRepo
	pool *pgxpool.Pool
}

func newPGFixture(t *testing.T) fixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = defaultDSN
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("phân tích DSN: %v", err)
	}
	schema := fmt.Sprintf("t%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Skipf("không kết nối được Postgres — bỏ qua (%v)", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("không có Postgres — bỏ qua test tích hợp (%v)", err)
	}
	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		pool.Close()
		t.Fatalf("tạo schema: %v", err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(c, "DROP SCHEMA "+schema+" CASCADE")
		pool.Close()
	})
	if err := migrate.Run(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &pgFixture{r: NewPGRepo(pool), pool: pool}
}

func (f *pgFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("gieo dữ liệu: %v", err)
	}
}
func (f *pgFixture) repo() Repo { return f.r }
func (f *pgFixture) user(t *testing.T) string {
	id := ids.New()
	f.exec(t, `INSERT INTO users (id, email) VALUES ($1, $2)`, id, id+"@example.test")
	return id
}
func (f *pgFixture) session(t *testing.T, uid string) string {
	id := ids.New()
	f.exec(t, `INSERT INTO sessions (id, user_id, name, started_at) VALUES ($1, $2, 'x', now())`, id, uid)
	return id
}
func (f *pgFixture) photo(t *testing.T, sid string, p photoSpec) string {
	id := ids.New()
	f.exec(t, `INSERT INTO images (id, session_id, client_id, filename, format, byte_size, captured_at, is_raw, revision)
		VALUES ($1, $2, $3, 'x', 'NEF', 1, now(), true, 1)`, id, sid, id)
	f.update(t, id, p)
	return id
}
func (f *pgFixture) update(t *testing.T, id string, p photoSpec) {
	p = p.defaults()
	f.exec(t, `UPDATE images SET filename = $2, captured_at = $3,
		deleted_at = CASE WHEN $4 THEN now() END WHERE id = $1`, id, p.name, p.at, p.deleted)
	f.exec(t, `DELETE FROM image_assets WHERE image_id = $1`, id)
	for _, tier := range p.tiers {
		f.exec(t, `INSERT INTO image_assets (image_id, tier, storage_key, byte_size, width, height, provider)
			VALUES ($1, $2, $3, 1, 1500, 1000, $4)`, id, string(tier), "secret-key/"+id, p.provider)
	}
	f.exec(t, `INSERT INTO image_edits (image_id, rating, flagged, rejected, revision) VALUES ($1, $2, $3, $4, 1)
		ON CONFLICT (image_id) DO UPDATE SET rating = $2, flagged = $3, rejected = $4`,
		id, p.rating, p.flagged, p.rejected)
}

func memOnly() fixture {
	f := &memFixture{
		sessions: map[string]store.Session{}, images: map[string][]string{},
		recs: map[string]protocol.ImageRecord{}, edits: map[string]protocol.EditRecord{},
	}
	f.r = NewMemRepo(f)
	return f
}

// eachRepo chạy một test trên cả hai bản.
func eachRepo(t *testing.T, fn func(t *testing.T, f fixture)) {
	t.Run("memory", func(t *testing.T) { fn(t, memOnly()) })
	t.Run("pg", func(t *testing.T) { fn(t, newPGFixture(t)) })
}

var t0 = time.Date(2026, 6, 1, 8, 0, 0, 0, time.UTC)

func newShare(owner, session string) Share {
	tok, _ := newToken()
	return Share{
		ID: ids.New(), OwnerID: owner, SessionID: session, TokenHash: hashToken(tok),
		CreatedAt: t0, ExpiresAt: t0.Add(24 * time.Hour),
	}
}

func mustCreate(t *testing.T, r Repo, s Share) Share {
	t.Helper()
	if err := r.CreateShare(context.Background(), s, 100); err != nil {
		t.Fatalf("CreateShare: %v", err)
	}
	return s
}

func photoIDs(ps []Photo) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.ID)
	}
	return out
}

func TestRepoVisibilityFilter(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		sess, other := f.session(t, u), f.session(t, u)
		at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }

		plain := f.photo(t, sess, photoSpec{at: at(1)})
		three := f.photo(t, sess, photoSpec{rating: 3, at: at(2)})
		flagged := f.photo(t, sess, photoSpec{rating: 5, flagged: true, at: at(3)})
		thumbOnly := f.photo(t, sess, photoSpec{at: at(4), tiers: []protocol.AssetTier{protocol.TierThumb}})
		hidden := map[string]string{
			"bị loại":            f.photo(t, sess, photoSpec{rating: 5, flagged: true, rejected: true}),
			"đã xoá":             f.photo(t, sess, photoSpec{rating: 5, flagged: true, deleted: true}),
			"chưa có file":       f.photo(t, sess, photoSpec{rating: 5, flagged: true, tiers: []protocol.AssetTier{}}),
			"chỉ có bản gốc":     f.photo(t, sess, photoSpec{rating: 5, flagged: true, tiers: []protocol.AssetTier{protocol.TierOriginal}}),
			"nằm trên icloud":    f.photo(t, sess, photoSpec{rating: 5, flagged: true, provider: "icloud"}),
			"của buổi chụp khác": f.photo(t, other, photoSpec{rating: 5, flagged: true}),
		}

		for _, tc := range []struct {
			name string
			min  int
			flag bool
			want []string
		}{
			{"không lọc", 0, false, []string{plain, three, flagged, thumbOnly}},
			{"từ 3 sao", 3, false, []string{three, flagged}},
			{"chỉ gắn cờ", 0, true, []string{flagged}},
		} {
			s := newShare(u, sess)
			s.MinRating, s.FlaggedOnly = tc.min, tc.flag
			mustCreate(t, r, s)
			got, err := r.Photos(ctx, s, nil, PhotoQuery{Limit: 100})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(photoIDs(got), tc.want) {
				t.Errorf("%s: được %v, muốn %v", tc.name, photoIDs(got), tc.want)
			}
			if n, _, err := r.CountPhotos(ctx, s, nil); err != nil || n != len(tc.want) {
				t.Errorf("%s: đếm %d (%v), muốn %d", tc.name, n, err, len(tc.want))
			}
			for why, id := range hidden {
				if _, err := r.Photo(ctx, s, id); !errors.Is(err, ErrNotFound) {
					t.Errorf("%s: ảnh %s vẫn mở được (%v)", tc.name, why, err)
				}
			}
		}

		s := mustCreate(t, r, newShare(u, sess))
		p, err := r.Photo(ctx, s, thumbOnly)
		if err != nil || !p.HasThumb || p.HasPreview || p.Width != 1500 || p.Height != 1000 {
			t.Errorf("ảnh chỉ có thumb: %+v, %v", p, err)
		}
		// Bộ lọc được đánh giá lại mỗi lần xem: loại ảnh SAU khi gửi link.
		f.update(t, plain, photoSpec{rejected: true})
		if _, err := r.Photo(ctx, s, plain); !errors.Is(err, ErrNotFound) {
			t.Errorf("ảnh vừa bị loại vẫn mở được: %v", err)
		}
	})
}

func TestRepoPaging(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		sess := f.session(t, u)
		var want []string
		for i := range 7 {
			// Từng cặp trùng giờ chụp (chụp liên tiếp): thứ tự phải phân định bằng id.
			want = append(want, f.photo(t, sess, photoSpec{at: t0.Add(time.Duration(i/2) * time.Second)}))
		}
		for i := 0; i+1 < len(want); i += 2 {
			slices.Sort(want[i : i+2])
		}
		s := mustCreate(t, r, newShare(u, sess))
		viewer := []byte("người xem")
		for _, id := range []string{want[1], want[5]} {
			if err := r.SetFavourite(ctx, s.ID, id, viewer, true, t0, 10); err != nil {
				t.Fatal(err)
			}
		}
		walk := func(limit int, fav bool) []string {
			var got []string
			var after *Cursor
			for range 20 {
				page, err := r.Photos(ctx, s, viewer, PhotoQuery{After: after, Limit: limit, FavouritesOnly: fav})
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, photoIDs(page)...)
				if len(page) < limit {
					return got
				}
				if after, err = decodeCursor(encodeCursor(page[len(page)-1])); err != nil {
					t.Fatal(err)
				}
			}
			t.Fatal("phân trang không dừng")
			return nil
		}
		if got := walk(3, false); !slices.Equal(got, want) {
			t.Errorf("được %v, muốn %v", got, want)
		}
		if got := walk(1, true); !slices.Equal(got, []string{want[1], want[5]}) {
			t.Errorf("chỉ yêu thích: %v", got)
		}
	})
}

func TestRepoOwnership(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u, stranger := f.repo(), f.user(t), f.user(t)
		sess := f.session(t, u)
		s := mustCreate(t, r, newShare(u, sess))

		for _, id := range []string{sess, ids.New(), "khong-phai-uuid", ""} {
			if err := r.CreateShare(ctx, newShare(stranger, id), 100); !errors.Is(err, ErrNotFound) {
				t.Errorf("người lạ tạo link cho %q: %v", id, err)
			}
			if _, err := r.SharesOfSession(ctx, stranger, id); !errors.Is(err, ErrNotFound) {
				t.Errorf("người lạ liệt kê %q: %v", id, err)
			}
		}
		for _, id := range []string{s.ID, ids.New(), "khong-phai-uuid", ""} {
			if err := r.RevokeShare(ctx, stranger, id, t0); !errors.Is(err, ErrNotFound) {
				t.Errorf("người lạ thu hồi %q: %v", id, err)
			}
			if _, err := r.Feedback(ctx, stranger, id); !errors.Is(err, ErrNotFound) {
				t.Errorf("người lạ đọc phản hồi %q: %v", id, err)
			}
		}
		if _, err := r.ActiveShare(ctx, s.TokenHash, t0); err != nil {
			t.Errorf("người lạ đã thu hồi được link: %v", err)
		}
	})
}

func TestRepoActiveAndRevoke(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		s := newShare(u, f.session(t, u))
		s.Title, s.PasswordHash, s.MinRating, s.FlaggedOnly, s.ShowFilenames = "Cưới", []byte("h"), 2, true, true
		mustCreate(t, r, s)

		got, err := r.ActiveShare(ctx, s.TokenHash, t0)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != s.ID || got.OwnerID != u || got.SessionID != s.SessionID || got.Title != "Cưới" ||
			string(got.PasswordHash) != "h" || got.MinRating != 2 || !got.FlaggedOnly || !got.ShowFilenames ||
			!got.ExpiresAt.Equal(s.ExpiresAt) {
			t.Errorf("đọc lại sai: %+v", got)
		}
		if _, err := r.ActiveShare(ctx, s.TokenHash, s.ExpiresAt); !errors.Is(err, ErrNotFound) {
			t.Errorf("đúng thời điểm hết hạn phải đóng: %v", err)
		}

		vt := hashToken("v")
		if err := r.CreateViewerSession(ctx, s.ID, vt, t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		other := mustCreate(t, r, newShare(u, s.SessionID))
		check := func(share string, at time.Time, want bool) {
			t.Helper()
			if ok, err := r.ViewerSessionValid(ctx, share, vt, at); err != nil || ok != want {
				t.Errorf("phiên xem = %v (%v), muốn %v", ok, err, want)
			}
		}
		check(s.ID, t0, true)
		check(other.ID, t0, false) // phiên của album này không mở được album kia
		check(s.ID, t0.Add(time.Hour), false)

		for _, at := range []time.Time{t0.Add(time.Minute), t0.Add(time.Hour)} {
			if err := r.RevokeShare(ctx, u, s.ID, at); err != nil {
				t.Fatalf("thu hồi phải idempotent: %v", err)
			}
		}
		if _, err := r.ActiveShare(ctx, s.TokenHash, t0); !errors.Is(err, ErrNotFound) {
			t.Errorf("link đã thu hồi vẫn mở: %v", err)
		}
		check(s.ID, t0, false)
		list, err := r.SharesOfSession(ctx, u, s.SessionID)
		if err != nil || len(list) != 2 {
			t.Fatalf("danh sách: %d, %v", len(list), err)
		}
		for _, v := range list {
			if v.ID == s.ID && (v.RevokedAt == nil || !v.RevokedAt.Equal(t0.Add(time.Minute))) {
				t.Errorf("thu hồi lần hai ghi đè thời điểm đầu: %v", v.RevokedAt)
			}
		}
	})
}

func TestRepoFeedbackAndLimits(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		sess := f.session(t, u)
		a, b := f.photo(t, sess, photoSpec{}), f.photo(t, sess, photoSpec{at: t0})
		gone := f.photo(t, sess, photoSpec{})
		s := mustCreate(t, r, newShare(u, sess))
		v1, v2 := []byte("v1"), []byte("v2")

		fav := func(img string, v []byte, on bool, max int) error {
			return r.SetFavourite(ctx, s.ID, img, v, on, t0, max)
		}
		for _, err := range []error{
			fav(a, v1, true, 4), fav(b, v1, true, 4), fav(b, v2, true, 4), fav(gone, v1, true, 4),
			fav(b, v2, true, 4), // chọn lại khi đã chạm trần vẫn là no-op hợp lệ
		} {
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := fav(a, v2, true, 4); !errors.Is(err, ErrLimit) {
			t.Errorf("vượt trần yêu thích: %v", err)
		}
		c := func(img string, i int) Comment {
			return Comment{ID: ids.New(), ImageID: img, Author: "Lan", Text: fmt.Sprint("<b>", i), CreatedAt: t0.Add(time.Duration(i) * time.Second)}
		}
		c1, c2 := c(b, 1), c(a, 2)
		for _, v := range []Comment{c1, c2, c(gone, 3)} {
			if err := r.AddComment(ctx, s.ID, v, 3); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.AddComment(ctx, s.ID, c(a, 4), 3); !errors.Is(err, ErrLimit) {
			t.Errorf("vượt trần nhận xét: %v", err)
		}
		f.update(t, gone, photoSpec{deleted: true})

		fb, err := r.Feedback(ctx, u, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		if want := []FavouriteCount{{b, 2}, {a, 1}}; !slices.Equal(fb.Favourites, want) {
			t.Errorf("yêu thích %v, muốn %v", fb.Favourites, want)
		}
		if want := []Comment{c1, c2}; !slices.Equal(fb.Comments, want) {
			t.Errorf("nhận xét %v, muốn %v", fb.Comments, want)
		}
		list, _ := r.SharesOfSession(ctx, u, sess)
		if len(list) != 1 || list[0].Photos != 2 || list[0].Favourites != 2 || list[0].Comments != 2 {
			t.Errorf("tổng hợp sai: %+v", list)
		}
		photos, _ := r.Photos(ctx, s, v2, PhotoQuery{Limit: 10})
		for _, p := range photos {
			if p.Favourite != (p.ID == b) || p.Comments != 1 {
				t.Errorf("trạng thái theo người xem sai: %+v", p)
			}
		}
		if err := fav(b, v2, false, 4); err != nil {
			t.Fatal(err)
		}
		if _, n, _ := r.CountPhotos(ctx, s, v2); n != 0 {
			t.Errorf("bỏ yêu thích không có tác dụng: %d", n)
		}
		if one, err := r.Comments(ctx, s.ID, a); err != nil || !slices.Equal(one, []Comment{c2}) {
			t.Errorf("nhận xét của một ảnh: %v, %v", one, err)
		}

		// Trần link chỉ tính link còn hiệu lực.
		if err := r.CreateShare(ctx, newShare(u, sess), 1); !errors.Is(err, ErrLimit) {
			t.Errorf("vượt trần link: %v", err)
		}
		if err := r.RevokeShare(ctx, u, s.ID, t0); err != nil {
			t.Fatal(err)
		}
		if err := r.CreateShare(ctx, newShare(u, sess), 1); err != nil {
			t.Errorf("link đã thu hồi vẫn bị tính vào trần: %v", err)
		}
	})
}

func TestRepoHitIsAtomicAndWindowed(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		r, u := f.repo(), f.user(t)
		s := mustCreate(t, r, newShare(u, f.session(t, u)))

		const n = 20
		var wg sync.WaitGroup
		seen := make([]int, n)
		for i := range n {
			wg.Go(func() { seen[i], _, _ = r.Hit(ctx, s.ID, "k", t0, time.Minute) })
		}
		wg.Wait()
		slices.Sort(seen)
		for i, v := range seen {
			if v != i+1 {
				t.Fatalf("hai lần thử song song dùng chung một lượt: %v", seen)
			}
		}
		if c, reset, _ := r.Hit(ctx, s.ID, "k", t0.Add(59*time.Second), time.Minute); c != n+1 || !reset.Equal(t0.Add(time.Minute)) {
			t.Errorf("trong cửa sổ: %d, %v", c, reset)
		}
		if c, _, _ := r.Hit(ctx, s.ID, "k", t0.Add(time.Minute), time.Minute); c != 1 {
			t.Errorf("hết cửa sổ phải đếm lại: %d", c)
		}
		if err := r.ResetHits(ctx, s.ID, "k"); err != nil {
			t.Fatal(err)
		}
		if c, _, _ := r.Hit(ctx, s.ID, "k", t0.Add(time.Minute), time.Minute); c != 1 {
			t.Errorf("ResetHits không có tác dụng: %d", c)
		}
	})
}
