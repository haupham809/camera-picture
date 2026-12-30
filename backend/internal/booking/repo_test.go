package booking

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/migrate"
	"github.com/hauph/camera/backend/internal/store"
)

type fixture interface {
	repo() Repo
	user(t *testing.T) string
	clientExists(t *testing.T, id string) bool
	sessionOf(t *testing.T, id string) (store.Session, bool)
}

func eachRepo(t *testing.T, fn func(t *testing.T, f fixture)) {
	t.Run("mem", func(t *testing.T) { fn(t, &memFixture{r: NewMemRepo()}) })
	t.Run("pg", func(t *testing.T) { fn(t, newPGFixture(t)) })
}

type memFixture struct{ r *MemRepo }

func (f *memFixture) repo() Repo { return f.r }
func (f *memFixture) user(*testing.T) string {
	return ids.New()
}
func (f *memFixture) clientExists(t *testing.T, id string) bool {
	t.Helper()
	f.r.lock()
	defer f.r.unlock()
	_, ok := f.r.clients[id]
	return ok
}
func (f *memFixture) sessionOf(t *testing.T, id string) (store.Session, bool) {
	t.Helper()
	f.r.lock()
	defer f.r.unlock()
	se, ok := f.r.sessions[id]
	return se, ok
}

type pgFixture struct {
	r    *PGRepo
	pool *pgxpool.Pool
}

func newPGFixture(t *testing.T) *pgFixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("thiếu TEST_DATABASE_URL — không chạy được conformance Postgres")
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
		t.Fatalf("kết nối Postgres: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("không kết nối được Postgres: %v", err)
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

func (f *pgFixture) repo() Repo { return f.r }
func (f *pgFixture) user(t *testing.T) string {
	t.Helper()
	id := ids.New()
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO users (id, email) VALUES ($1, $2)`, id, id+"@example.test"); err != nil {
		t.Fatalf("gieo user: %v", err)
	}
	return id
}
func (f *pgFixture) clientExists(t *testing.T, id string) bool {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM clients WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}
func (f *pgFixture) sessionOf(t *testing.T, id string) (store.Session, bool) {
	t.Helper()
	var s store.Session
	var clientName, clientID *string
	err := f.pool.QueryRow(context.Background(), `
		SELECT id, user_id, name, client_name, client_id, started_at, revision FROM sessions WHERE id = $1`, id).
		Scan(&s.ID, &s.UserID, &s.Name, &clientName, &clientID, &s.StartedAt, &s.Revision)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return store.Session{}, false
		}
		t.Fatal(err)
	}
	if clientName != nil {
		s.ClientName = *clientName
	}
	if clientID != nil {
		s.ClientID = *clientID
	}
	return s, true
}

func samplePackage(id string) ServicePackage {
	return ServicePackage{
		ID: id, Name: "Cưới căn bản", Description: "2 giờ", DurationMinutes: 120,
		Price: 3_000_000, Deposit: 500_000, Active: true, CreatedAt: t0, UpdatedAt: t0,
	}
}

func sampleLink(owner string) BookingLink {
	return BookingLink{
		ID: ids.New(), OwnerID: owner, Title: "Đặt lịch cưới",
		TokenHash: hashToken("token-" + ids.New()), Enabled: true,
		CreatedAt: t0, UpdatedAt: t0, ExpiresAt: t0.Add(30 * 24 * time.Hour),
	}
}

func sampleRequest(link BookingLink, key string) BookingRequest {
	return BookingRequest{
		ID: ids.New(), Code: "BK-" + fmt.Sprintf("%08X", time.Now().UnixNano())[:8], LinkID: link.ID, OwnerID: link.OwnerID,
		IdempotencyKey: key, PackageID: "", PackageName: "Cưới căn bản", DurationMinutes: 120,
		Price: 3_000_000, Deposit: 500_000, CustomerName: "Cô dâu Lan", CustomerPhone: "0900000001",
		CustomerEmail: "lan@example.test", CustomerNote: "Chụp ngoài trời",
		DesiredDate: time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), DesiredTime: "09:30",
		Status: StatusPending, History: []HistoryEntry{{Status: StatusPending, At: t0}},
		CreatedAt: t0, UpdatedAt: t0,
	}
}

func TestRepoSettingsPackages(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		owner, other := f.user(t), f.user(t)
		if _, err := f.repo().Settings(ctx, owner); !errors.Is(err, ErrNotFound) {
			t.Fatalf("chưa đặt settings phải ErrNotFound: %v", err)
		}
		st := BookingSettings{BankBIN: "970436", BankAccount: "0123456789", BankAccountName: "Nguyễn Văn Anh", Message: "Ghi mã", UpdatedAt: t0}
		if err := f.repo().PutSettings(ctx, owner, st); err != nil {
			t.Fatal(err)
		}
		got, err := f.repo().Settings(ctx, owner)
		if err != nil || got != st {
			t.Errorf("settings lưu/đọc sai: %+v %v", got, err)
		}
		if _, err := f.repo().Settings(ctx, other); !errors.Is(err, ErrNotFound) {
			t.Errorf("settings người khác phải ErrNotFound: %v", err)
		}

		p1, p2 := samplePackage(ids.New()), samplePackage(ids.New())
		p2.Name, p2.CreatedAt = "Ngoại cảnh", t0.Add(time.Minute)
		if err := f.repo().CreatePackage(ctx, owner, &p1); err != nil {
			t.Fatal(err)
		}
		if err := f.repo().CreatePackage(ctx, owner, &p2); err != nil {
			t.Fatal(err)
		}
		list, err := f.repo().Packages(ctx, owner)
		if err != nil || len(list) != 2 || list[0].ID != p1.ID || list[1].ID != p2.ID {
			t.Errorf("danh sách gói sai: %+v %v", list, err)
		}
		if _, err := f.repo().Package(ctx, other, p1.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("gói người khác phải ErrNotFound: %v", err)
		}
		p1.Price, p1.Deposit, p1.Active, p1.UpdatedAt = 4_000_000, 800_000, false, t0.Add(2*time.Hour)
		if err := f.repo().UpdatePackage(ctx, owner, &p1); err != nil {
			t.Fatal(err)
		}
		gotP, err := f.repo().Package(ctx, owner, p1.ID)
		if err != nil || gotP.Price != 4_000_000 || gotP.Deposit != 800_000 || gotP.Active {
			t.Errorf("sửa gói sai: %+v %v", gotP, err)
		}
		pOther := samplePackage(ids.New())
		if err := f.repo().UpdatePackage(ctx, other, &pOther); !errors.Is(err, ErrNotFound) {
			t.Errorf("sửa gói người khác (id lạ) phải ErrNotFound: %v", err)
		}
		if err := f.repo().DeletePackage(ctx, other, p1.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("xoá gói người khác phải ErrNotFound: %v", err)
		}
		if err := f.repo().DeletePackage(ctx, owner, p1.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.repo().Package(ctx, owner, p1.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("gói đã xoá phải ErrNotFound: %v", err)
		}
		if err := f.repo().DeletePackage(ctx, owner, p1.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("xoá lần hai phải ErrNotFound: %v", err)
		}
	})
}

func TestRepoLinks(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		owner, other := f.user(t), f.user(t)
		l := sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &l, 2); err != nil {
			t.Fatal(err)
		}
		// ActiveLink chỉ khớp hash, đúng thời điểm, đang bật.
		got, err := f.repo().ActiveLink(ctx, l.TokenHash, t0)
		if err != nil || got.ID != l.ID || got.OwnerID != owner || got.Title != l.Title {
			t.Fatalf("ActiveLink sai: %+v %v", got, err)
		}
		if _, err := f.repo().ActiveLink(ctx, hashToken("sai-token"), t0); !errors.Is(err, ErrNotFound) {
			t.Errorf("token sai phải ErrNotFound: %v", err)
		}
		if _, err := f.repo().ActiveLink(ctx, l.TokenHash, l.ExpiresAt.Add(time.Second)); !errors.Is(err, ErrNotFound) {
			t.Errorf("hết hạn phải ErrNotFound: %v", err)
		}
		// Tắt/bật.
		off := false
		if _, err := f.repo().UpdateLink(ctx, owner, l.ID, nil, &off, t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := f.repo().ActiveLink(ctx, l.TokenHash, t0.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
			t.Errorf("link tắt phải ErrNotFound: %v", err)
		}
		on := true
		newTitle := "Đổi tên"
		upd, err := f.repo().UpdateLink(ctx, owner, l.ID, &newTitle, &on, t0.Add(2*time.Hour))
		if err != nil || !upd.Enabled || upd.Title != newTitle {
			t.Errorf("bật lại/đổi tên sai: %+v %v", upd, err)
		}
		if _, err := f.repo().UpdateLink(ctx, other, l.ID, &newTitle, &on, t0); !errors.Is(err, ErrNotFound) {
			t.Errorf("sửa link người khác phải ErrNotFound: %v", err)
		}
		// Trần số link còn hiệu lực.
		l2 := sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &l2, 2); err != nil {
			t.Fatal(err)
		}
		l3 := sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &l3, 2); !errors.Is(err, ErrLimit) {
			t.Errorf("vượt trần link phải ErrLimit: %v", err)
		}
		// Danh sách của owner thấy cả hai, của người khác rỗng.
		links, err := f.repo().Links(ctx, owner)
		if err != nil || len(links) != 2 {
			t.Errorf("Links sai: %+v %v", links, err)
		}
		if links, err := f.repo().Links(ctx, other); err != nil || len(links) != 0 {
			t.Errorf("Links người khác phải rỗng: %+v %v", links, err)
		}
		if _, err := f.repo().Link(ctx, other, l.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("Link người khác phải ErrNotFound: %v", err)
		}
		// Thu hồi idempotent, giữ thời điểm đầu.
		t1 := t0.Add(3 * time.Hour)
		if err := f.repo().RevokeLink(ctx, other, l.ID, t1); !errors.Is(err, ErrNotFound) {
			t.Errorf("thu hồi link người khác phải ErrNotFound: %v", err)
		}
		if err := f.repo().RevokeLink(ctx, owner, l.ID, t1); err != nil {
			t.Fatal(err)
		}
		if err := f.repo().RevokeLink(ctx, owner, l.ID, t1.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		after, err := f.repo().Link(ctx, owner, l.ID)
		if err != nil || after.RevokedAt == nil || !after.RevokedAt.Equal(t1) || after.Active(t1) {
			t.Errorf("thu hồi sai: %+v %v", after, err)
		}
		if _, err := f.repo().ActiveLink(ctx, l.TokenHash, t0); !errors.Is(err, ErrNotFound) {
			t.Errorf("link thu hồi phải ErrNotFound: %v", err)
		}
	})
}

func TestRepoRequestsAndConvert(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		owner, other := f.user(t), f.user(t)
		link := sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &link, 10); err != nil {
			t.Fatal(err)
		}
		pkg := samplePackage(ids.New())
		if err := f.repo().CreatePackage(ctx, owner, &pkg); err != nil {
			t.Fatal(err)
		}

		r1 := sampleRequest(link, "idem-key-0001")
		r1.PackageID = pkg.ID
		replayed, err := f.repo().CreateRequest(ctx, link, &r1, 100, 30)
		if err != nil || replayed {
			t.Fatalf("tạo yêu cầu: %v replayed=%v", err, replayed)
		}
		// Gửi lại cùng khoá trả yêu cầu cũ, không nhân bản.
		dup := sampleRequest(link, "idem-key-0001")
		dup.ID = ids.New()
		dup.Code = "BK-22222222"
		replayed, err = f.repo().CreateRequest(ctx, link, &dup, 100, 30)
		if err != nil || !replayed || dup.ID != r1.ID || dup.Code != r1.Code {
			t.Errorf("idempotency sai: %+v replayed=%v err=%v", dup, replayed, err)
		}
		// Khách tra theo mã trong đúng link.
		got, err := f.repo().RequestByCode(ctx, link.ID, r1.Code)
		if err != nil || got.ID != r1.ID || got.CustomerPhone != "0900000001" || got.DesiredDate.Format(dateLayout) != "2027-01-15" || got.DesiredTime != "09:30" {
			t.Errorf("RequestByCode sai: %+v %v", got, err)
		}
		otherLink := sampleLink(owner)
		if _, err := f.repo().RequestByCode(ctx, otherLink.ID, r1.Code); !errors.Is(err, ErrNotFound) {
			t.Errorf("mã ở link khác phải ErrNotFound: %v", err)
		}
		// Người khác không thấy/sửa.
		if _, err := f.repo().Request(ctx, other, r1.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("Request người khác phải ErrNotFound: %v", err)
		}
		if list, err := f.repo().Requests(ctx, other, "", "", ""); err != nil || len(list) != 0 {
			t.Errorf("Requests người khác phải rỗng: %+v %v", list, err)
		}
		if list, err := f.repo().Requests(ctx, owner, link.ID, "", ""); err != nil || len(list) != 1 || list[0].ID != r1.ID {
			t.Errorf("Requests theo link sai: %+v %v", list, err)
		}
		if _, err := f.repo().SetRequestStatus(ctx, other, r1.ID, StatusConfirmed, t0); !errors.Is(err, ErrNotFound) {
			t.Errorf("đổi trạng thái người khác phải ErrNotFound: %v", err)
		}
		if _, err := f.repo().SetRequestDeposit(ctx, other, r1.ID, true, "", t0); !errors.Is(err, ErrNotFound) {
			t.Errorf("xác nhận cọc người khác phải ErrNotFound: %v", err)
		}

		// Chuyển trạng thái: không nhảy cóc, cùng trạng thái idempotent.
		if _, err := f.repo().SetRequestStatus(ctx, owner, r1.ID, StatusCompleted, t0); !errors.Is(err, ErrState) {
			t.Errorf("pending→completed phải ErrState: %v", err)
		}
		conf, err := f.repo().SetRequestStatus(ctx, owner, r1.ID, StatusConfirmed, t0.Add(time.Minute))
		if err != nil || conf.Status != StatusConfirmed || len(conf.History) != 2 {
			t.Fatalf("xác nhận sai: %+v %v", conf, err)
		}
		again, err := f.repo().SetRequestStatus(ctx, owner, r1.ID, StatusConfirmed, t0.Add(2*time.Minute))
		if err != nil || len(again.History) != len(conf.History) || !again.UpdatedAt.Equal(conf.UpdatedAt) {
			t.Errorf("cùng trạng thái phải idempotent: %+v %v", again, err)
		}

		// Cọc thủ công: giữ thời điểm lần đầu, đổi mã giao dịch được, bỏ cọc xoá.
		paidAt := t0.Add(5 * time.Minute)
		paid, err := f.repo().SetRequestDeposit(ctx, owner, r1.ID, true, "FT-001", paidAt)
		if err != nil || !paid.DepositPaid || paid.DepositPaidAt == nil || !paid.DepositPaidAt.Equal(paidAt) || paid.DepositReference != "FT-001" {
			t.Fatalf("xác nhận cọc sai: %+v %v", paid, err)
		}
		paidAgain, err := f.repo().SetRequestDeposit(ctx, owner, r1.ID, true, "FT-001", paidAt.Add(time.Hour))
		if err != nil || !paidAgain.DepositPaidAt.Equal(paidAt) {
			t.Errorf("bấm lại phải giữ thời điểm đầu: %+v %v", paidAgain, err)
		}
		refChange, err := f.repo().SetRequestDeposit(ctx, owner, r1.ID, true, "FT-002", paidAt.Add(2*time.Hour))
		if err != nil || refChange.DepositReference != "FT-002" || !refChange.DepositPaidAt.Equal(paidAt) {
			t.Errorf("đổi mã giao dịch sai: %+v %v", refChange, err)
		}
		unpaid, err := f.repo().SetRequestDeposit(ctx, owner, r1.ID, false, "", paidAt.Add(3*time.Hour))
		if err != nil || unpaid.DepositPaid || unpaid.DepositPaidAt != nil || unpaid.DepositReference != "" {
			t.Errorf("bỏ xác nhận cọc sai: %+v %v", unpaid, err)
		}

		// Chuyển yêu cầu thành khách + buổi chụp, idempotent.
		conv, cl, se, created, err := f.repo().ConvertRequest(ctx, owner, r1.ID, "Cưới căn bản · Cô dâu Lan", t0.Add(10*time.Minute))
		if err != nil || !created {
			t.Fatalf("convert lần đầu: %v created=%v", err, created)
		}
		if conv.ClientID != cl.ID || conv.SessionID != se.ID || cl.Name != "Cô dâu Lan" || cl.Phone != "0900000001" ||
			cl.Email != "lan@example.test" || cl.Note != "Chụp ngoài trời" || cl.UserID != owner {
			t.Errorf("liên kết yêu cầu→khách sai: req=%+v client=%+v", conv, cl)
		}
		if se.ClientID != cl.ID || se.ClientName != "Cô dâu Lan" || se.UserID != owner || se.Name != "Cưới căn bản · Cô dâu Lan" ||
			se.StartedAt.Format("2006-01-02 15:04") != "2027-01-15 09:30" {
			t.Errorf("buổi chụp tạo từ yêu cầu sai: %+v", se)
		}
		if !f.clientExists(t, cl.ID) {
			t.Error("khách không nằm trong sổ khách của studio")
		}
		if stored, ok := f.sessionOf(t, se.ID); !ok || stored.ClientID != cl.ID {
			t.Errorf("buổi chụp không nằm trong bảng sessions gắn khách: %+v ok=%v", stored, ok)
		}
		// Bấm lần hai (kể cả đã huỷ sau đó) không nhân bản.
		if _, err := f.repo().SetRequestStatus(ctx, owner, r1.ID, StatusCancelled, t0.Add(20*time.Minute)); err != nil {
			t.Fatal(err)
		}
		conv2, cl2, se2, created2, err := f.repo().ConvertRequest(ctx, owner, r1.ID, "khác", t0.Add(30*time.Minute))
		if err != nil || created2 || cl2.ID != cl.ID || se2.ID != se.ID || conv2.ClientID != cl.ID || conv2.SessionID != se.ID {
			t.Errorf("convert lần hai phải trả cũ: created=%v cl=%s/%s se=%s/%s err=%v", created2, cl2.ID, cl.ID, se2.ID, se.ID, err)
		}
		if conv2.Status != StatusCancelled {
			t.Errorf("huỷ yêu cầu không xoá khách/buổi và giữ liên kết: %+v", conv2)
		}
		if listByClient, err := f.repo().Requests(ctx, owner, "", cl.ID, ""); err != nil || len(listByClient) != 1 || listByClient[0].ID != r1.ID {
			t.Errorf("lọc theo khách sai: %+v %v", listByClient, err)
		}
		if listBySession, err := f.repo().Requests(ctx, owner, "", "", se.ID); err != nil || len(listBySession) != 1 || listBySession[0].ID != r1.ID {
			t.Errorf("lọc theo buổi chụp sai: %+v %v", listBySession, err)
		}

		// Yêu cầu đã huỷ mà chưa chuyển: không tạo khách/buổi được.
		r2 := sampleRequest(link, "idem-key-0002")
		r2.Code = "BK-33333333"
		if _, err := f.repo().CreateRequest(ctx, link, &r2, 100, 30); err != nil {
			t.Fatal(err)
		}
		if _, err := f.repo().SetRequestStatus(ctx, owner, r2.ID, StatusCancelled, t0); err != nil {
			t.Fatal(err)
		}
		if _, _, _, _, err := f.repo().ConvertRequest(ctx, owner, r2.ID, "x", t0); !errors.Is(err, ErrState) {
			t.Errorf("convert yêu cầu đã huỷ phải ErrState: %v", err)
		}

		// Giới hạn: tổng số yêu cầu mỗi link và số yêu cầu mở trong ngày.
		link3 := sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &link3, 10); err != nil {
			t.Fatal(err)
		}
		first := sampleRequest(link3, "")
		first.Code = "BK-44444444"
		if _, err := f.repo().CreateRequest(ctx, link3, &first, 1, 30); err != nil {
			t.Fatal(err)
		}
		second := sampleRequest(link3, "")
		second.Code = "BK-55555555"
		if _, err := f.repo().CreateRequest(ctx, link3, &second, 1, 30); !errors.Is(err, ErrLimit) {
			t.Errorf("vượt tổng yêu cầu/link phải ErrLimit: %v", err)
		}
		link4 := sampleLink(owner)
		if err := f.repo().CreateLink(ctx, owner, &link4, 10); err != nil {
			t.Fatal(err)
		}
		daily := sampleRequest(link4, "")
		daily.Code = "BK-66666666"
		if _, err := f.repo().CreateRequest(ctx, link4, &daily, 100, 1); err != nil {
			t.Fatal(err)
		}
		daily2 := sampleRequest(link4, "")
		daily2.Code = "BK-77777777"
		if _, err := f.repo().CreateRequest(ctx, link4, &daily2, 100, 1); !errors.Is(err, ErrLimit) {
			t.Errorf("vượt số yêu cầu mở trong ngày phải ErrLimit: %v", err)
		}
		// Link tắt/thu hồi/hết hạn không nhận yêu cầu mới.
		off := false
		if _, err := f.repo().UpdateLink(ctx, owner, link.ID, nil, &off, t0); err != nil {
			t.Fatal(err)
		}
		r3 := sampleRequest(link, "idem-key-0003")
		r3.Code = "BK-88888888"
		if _, err := f.repo().CreateRequest(ctx, link, &r3, 100, 30); !errors.Is(err, ErrNotFound) {
			t.Errorf("link tắt không nhận yêu cầu: %v", err)
		}
	})
}
