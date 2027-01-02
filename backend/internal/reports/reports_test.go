package reports

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/migrate"
)

// ---- fixture dùng chung cho hai bản lưu trữ ----

type seedPayment struct {
	ExternalID  string
	Amount      int64
	Content     string
	OccurredAt  time.Time
	MatchStatus string
	OrderID     string
	MatchMethod string
	MatchedAt   *time.Time
}

type fixture interface {
	repo() Repo
	user(t *testing.T) string
	addOrder(t *testing.T, owner string, o MemOrder) string
	addBooking(t *testing.T, owner string, b MemBooking)
	// addPayment chỉ có tác dụng ở bản Postgres: bản bộ nhớ không lưu giao dịch
	// vì doanh thu tính từ chính đơn đã nhận tiền (xem MemOrder).
	addPayment(t *testing.T, owner string, p seedPayment)
}

func eachRepo(t *testing.T, fn func(t *testing.T, f fixture)) {
	t.Helper()
	t.Run("mem", func(t *testing.T) { fn(t, &memFixture{r: NewMemRepo()}) })
	t.Run("pg", func(t *testing.T) { fn(t, newPGFixture(t)) })
}

type memFixture struct {
	r   *MemRepo
	seq atomic.Int64
}

func (f *memFixture) repo() Repo                                          { return f.r }
func (f *memFixture) user(*testing.T) string                              { return ids.New() }
func (f *memFixture) addBooking(_ *testing.T, owner string, b MemBooking) { f.r.AddBooking(owner, b) }
func (f *memFixture) addPayment(*testing.T, string, seedPayment)          {}
func (f *memFixture) addOrder(_ *testing.T, owner string, o MemOrder) string {
	id := ids.New()
	f.r.AddOrder(owner, o)
	return id
}

type queryCounter struct{ n atomic.Int64 }

func (c *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.n.Add(1)
	return ctx
}
func (c *queryCounter) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type pgFixture struct {
	r       *PGRepo
	pool    *pgxpool.Pool
	counter *queryCounter
	seq     atomic.Int64
	shares  map[string]string // owner → share_id
	links   map[string]string // owner → link_id
}

func newPGFixture(t *testing.T) *pgFixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("thiếu TEST_DATABASE_URL — không chạy được conformance Postgres")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("phân tích DSN: %v", err)
	}
	schema := fmt.Sprintf("r%d", time.Now().UnixNano())
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	counter := &queryCounter{}
	cfg.ConnConfig.Tracer = counter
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
		c, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, _ = pool.Exec(c, "DROP SCHEMA "+schema+" CASCADE")
		pool.Close()
	})
	if err := migrate.Run(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	counter.n.Store(0)
	return &pgFixture{r: NewPGRepo(pool), pool: pool, counter: counter, shares: map[string]string{}, links: map[string]string{}}
}

func (f *pgFixture) repo() Repo { return f.r }

func (f *pgFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("gieo dữ liệu (%s): %v", sql, err)
	}
}

func (f *pgFixture) user(t *testing.T) string {
	t.Helper()
	id := ids.New()
	f.exec(t, `INSERT INTO users (id, email) VALUES ($1, $2)`, id, id+"@example.test")
	return id
}

func (f *pgFixture) shareFor(t *testing.T, owner string) string {
	t.Helper()
	if sh, ok := f.shares[owner]; ok {
		return sh
	}
	sess, share := ids.New(), ids.New()
	f.exec(t, `INSERT INTO sessions (id, user_id, name, started_at) VALUES ($1, $2, 'Buổi', $3)`, sess, owner, t0UTC)
	sum := sha256.Sum256([]byte(share))
	f.exec(t, `INSERT INTO gallery_shares (id, session_id, owner_id, token_hash, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $5)`, share, sess, owner, sum[:], t0UTC.AddDate(1, 0, 0))
	f.shares[owner] = share
	return share
}

func (f *pgFixture) linkFor(t *testing.T, owner string) string {
	t.Helper()
	if l, ok := f.links[owner]; ok {
		return l
	}
	link := ids.New()
	sum := sha256.Sum256([]byte(link))
	f.exec(t, `INSERT INTO booking_links (id, user_id, token_hash, enabled, expires_at, created_at, updated_at)
		VALUES ($1, $2, $3, true, $4, $5, $5)`, link, owner, sum[:], t0UTC.AddDate(1, 0, 0), t0UTC)
	f.links[owner] = link
	return link
}

func (f *pgFixture) addOrder(t *testing.T, owner string, o MemOrder) string {
	t.Helper()
	id := ids.New()
	n := f.seq.Add(1)
	share := f.shareFor(t, owner)
	f.exec(t, `INSERT INTO photo_orders (id, code, share_id, customer_name, customer_phone, total, status,
		paid, paid_at, paid_amount, created_at, updated_at)
		VALUES ($1, $2, $3, 'Khách', '0900000000', $4, $5, $6, $7, $8, $9, $9)`,
		id, fmt.Sprintf("DH-%08d", n), share, o.Total, o.Status, o.Paid, o.PaidAt, o.PaidAmount, o.CreatedAt)
	for i, it := range o.Items {
		f.exec(t, `INSERT INTO photo_order_items (id, order_id, position, image_id, filename, kind,
			size_key, size_label, width_mm, height_mm, quantity, unit_price, line_total)
			VALUES ($1, $2, $3, $4, 'DSC.jpg', $5, $6, $7, $8, $9, $10, $11, $12)`,
			ids.New(), id, i, ids.New(), it.Kind, it.SizeKey, it.SizeLabel, it.WidthMM, it.HeightMM,
			it.Quantity, it.LineTotal/int64(it.Quantity), it.LineTotal)
	}
	return id
}

func (f *pgFixture) addBooking(t *testing.T, owner string, b MemBooking) {
	t.Helper()
	link := f.linkFor(t, owner)
	f.exec(t, `INSERT INTO booking_requests (id, code, link_id, user_id, package_name, duration_minutes,
		price_vnd, deposit_vnd, customer_name, customer_phone, desired_date, status,
		deposit_paid, deposit_paid_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 60, $6, $7, 'Khách', '0900000000', '2027-01-15', $8, $9, $10, $11, $11)`,
		ids.New(), fmt.Sprintf("BK-%08d", f.seq.Add(1)), link, owner, b.PackageName, b.Price, b.Deposit,
		b.Status, b.DepositPaid, b.DepositPaidAt, b.CreatedAt)
}

func (f *pgFixture) addPayment(t *testing.T, owner string, p seedPayment) {
	t.Helper()
	var orderID any
	var method string
	var matchedAt *time.Time
	if p.MatchStatus == "matched" {
		orderID, method, matchedAt = p.OrderID, p.MatchMethod, p.MatchedAt
	}
	f.exec(t, `INSERT INTO photo_payments (id, owner_id, source, external_id, amount, content, occurred_at,
		match_status, order_id, match_method, matched_at, created_at)
		VALUES ($1, $2, 'csv', $3, $4, $5, $6, $7, $8, $9, $10, $6)`,
		ids.New(), owner, p.ExternalID, p.Amount, p.Content, p.OccurredAt, p.MatchStatus, orderID, method, matchedAt)
}

var t0UTC = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func at(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 10, 0, 0, 0, time.UTC)
}

func ptr[T any](v T) *T { return &v }

func item(kind, key, label string, w, h, qty int, total int64) MemOrderItem {
	return MemOrderItem{Kind: kind, SizeKey: key, SizeLabel: label, WidthMM: w, HeightMM: h, Quantity: qty, LineTotal: total}
}

// seedRich dựng bộ dữ liệu nhiều tháng/nhiều trạng thái cho studio ownerA, kèm
// dữ liệu của studio khác để chắc chắn không lẫn.
func seedRich(t *testing.T, f fixture, ownerA, ownerB string) {
	t.Helper()
	// --- đơn ảnh của ownerA ---
	// Tháng 11: đã giao, xác nhận thủ công (paid_amount nil).
	f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 11, 20), Status: "delivered", Total: 100000,
		Paid: true, PaidAt: ptr(at(2026, 11, 21)),
		Items: []MemOrderItem{
			item("print", "10x15", "10×15 cm", 100, 150, 4, 60000),
			item("print", "13x18", "13×18 cm", 130, 180, 1, 25000),
			item("digital", "", "", 0, 0, 1, 15000),
		},
	})
	// Tháng 11 tạo, tháng 12 mới nhận tiền (chuyển dư 50k so với tổng 40k).
	idO8 := f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 11, 25), Status: "confirmed", Total: 40000,
		Paid: true, PaidAt: ptr(at(2026, 12, 9)), PaidAmount: ptr(int64(50000)),
		Items: []MemOrderItem{
			item("print", "13x18", "13×18 cm", 130, 180, 1, 25000),
			item("digital", "", "", 0, 0, 1, 15000),
		},
	})
	// Tháng 12: còn mở, chưa trả.
	f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 12, 2), Status: "preparing", Total: 80000,
		Items: []MemOrderItem{
			item("print", "10x15", "10×15 cm", 100, 150, 2, 30000),
			item("print", "13x18", "13×18 cm", 130, 180, 1, 25000),
			item("digital", "", "", 0, 0, 1, 25000),
		},
	})
	// Tháng 12: trả thiếu (đối soát ghi 45k cho đơn 60k) → còn nợ 15k.
	idO3 := f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 12, 3), Status: "confirmed", Total: 60000,
		Paid: true, PaidAt: ptr(at(2026, 12, 4)), PaidAmount: ptr(int64(45000)),
		Items: []MemOrderItem{
			item("print", "13x18", "13×18 cm", 130, 180, 1, 25000),
			item("digital", "", "", 0, 0, 1, 35000),
		},
	})
	// Tháng 12: đơn huỷ đã trả tiền — bị loại khỏi mọi số liệu.
	f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 12, 5), Status: "cancelled", Total: 50000,
		Paid: true, PaidAt: ptr(at(2026, 12, 5)), PaidAmount: ptr(int64(50000)),
		Items: []MemOrderItem{item("print", "10x15", "10×15 cm", 100, 150, 5, 50000)},
	})
	// Tháng 12: đã giao, nhận đủ; cỡ in cùng key nhưng nhãn chụp khác (snapshot).
	f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 12, 6), Status: "delivered", Total: 120000,
		Paid: true, PaidAt: ptr(at(2026, 12, 7)), PaidAmount: ptr(int64(120000)),
		Items: []MemOrderItem{
			item("print", "10x15", "10x15 (cũ)", 100, 150, 3, 45000),
			item("print", "13x18", "13×18 cm", 130, 180, 3, 75000),
		},
	})
	// Tháng 12: chưa trả, chưa xác nhận.
	f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 12, 8), Status: "pending", Total: 30000,
		Items: []MemOrderItem{item("print", "10x15", "10×15 cm", 100, 150, 2, 30000)},
	})
	// Tháng 12 tạo, tháng 1 mới nhận tiền.
	f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 12, 10), Status: "confirmed", Total: 70000,
		Paid: true, PaidAt: ptr(at(2027, 1, 2)), PaidAmount: ptr(int64(70000)),
		Items: []MemOrderItem{item("digital", "", "", 0, 0, 1, 70000)},
	})
	// Tháng 12: trả thiếu (20k/50k) → còn nợ 30k.
	idO9 := f.addOrder(t, ownerA, MemOrder{
		CreatedAt: at(2026, 12, 11), Status: "confirmed", Total: 50000,
		Paid: true, PaidAt: ptr(at(2026, 12, 12)), PaidAmount: ptr(int64(20000)),
		Items: []MemOrderItem{item("digital", "", "", 0, 0, 1, 50000)},
	})

	// Giao dịch đối soát: bản Postgres lưu đủ loại để chắc chắn không đếm trùng.
	f.addPayment(t, ownerA, seedPayment{ExternalID: "FT-O3", Amount: 45000, Content: "DH", OccurredAt: at(2026, 12, 4), MatchStatus: "matched", OrderID: idO3, MatchMethod: "auto", MatchedAt: ptr(at(2026, 12, 4))})
	f.addPayment(t, ownerA, seedPayment{ExternalID: "FT-O9", Amount: 20000, Content: "DH", OccurredAt: at(2026, 12, 12), MatchStatus: "matched", OrderID: idO9, MatchMethod: "manual", MatchedAt: ptr(at(2026, 12, 12))})
	f.addPayment(t, ownerA, seedPayment{ExternalID: "FT-O8", Amount: 50000, Content: "DH", OccurredAt: at(2026, 12, 9), MatchStatus: "matched", OrderID: idO8, MatchMethod: "auto", MatchedAt: ptr(at(2026, 12, 9))})
	// Giao dịch trùng (cùng tiền, khác mã) và chưa khớp: không được cộng vào doanh thu.
	f.addPayment(t, ownerA, seedPayment{ExternalID: "FT-DUP-1", Amount: 120000, Content: "DH trung", OccurredAt: at(2026, 12, 7), MatchStatus: "duplicate"})
	f.addPayment(t, ownerA, seedPayment{ExternalID: "FT-UNMATCHED", Amount: 80000, Content: "DH cho don chua tra", OccurredAt: at(2026, 12, 8), MatchStatus: "unmatched"})
	f.addPayment(t, ownerA, seedPayment{ExternalID: "FT-UNDER", Amount: 30000, Content: "DH thieu", OccurredAt: at(2026, 12, 8), MatchStatus: "underpaid"})

	// --- đặt lịch của ownerA ---
	f.addBooking(t, ownerA, MemBooking{CreatedAt: at(2026, 12, 1), Status: "confirmed", Price: 3000000, Deposit: 500000, DepositPaid: true, DepositPaidAt: ptr(at(2026, 12, 2)), PackageName: "Cưới căn bản"})
	f.addBooking(t, ownerA, MemBooking{CreatedAt: at(2026, 12, 3), Status: "pending", Price: 2000000, Deposit: 400000, PackageName: "Cưới căn bản"})
	f.addBooking(t, ownerA, MemBooking{CreatedAt: at(2026, 12, 4), Status: "cancelled", Price: 5000000, Deposit: 1000000, DepositPaid: true, DepositPaidAt: ptr(at(2026, 12, 4)), PackageName: "Gói huỷ"})
	f.addBooking(t, ownerA, MemBooking{CreatedAt: at(2026, 12, 5), Status: "completed", Price: 1500000, Deposit: 300000, DepositPaid: true, DepositPaidAt: ptr(at(2026, 12, 6)), PackageName: "Ngoại cảnh"})
	f.addBooking(t, ownerA, MemBooking{CreatedAt: at(2026, 11, 28), Status: "confirmed", Price: 4000000, Deposit: 800000, DepositPaid: true, DepositPaidAt: ptr(at(2026, 12, 7)), PackageName: "Ngoại cảnh"})
	f.addBooking(t, ownerA, MemBooking{CreatedAt: at(2026, 12, 8), Status: "pending", Price: 1000000, Deposit: 0, PackageName: "Ngoại cảnh"})

	// --- studio khác: không được lọt vào báo cáo của ownerA ---
	f.addOrder(t, ownerB, MemOrder{CreatedAt: at(2026, 12, 3), Status: "confirmed", Total: 999000, Paid: true, PaidAt: ptr(at(2026, 12, 3))})
	f.addBooking(t, ownerB, MemBooking{CreatedAt: at(2026, 12, 3), Status: "confirmed", Price: 777000, Deposit: 111000, DepositPaid: true, DepositPaidAt: ptr(at(2026, 12, 3)), PackageName: "Gói người khác"})
}

func mustQuery(t *testing.T, from, to, group string) Query {
	t.Helper()
	q, err := ParseQuery(from, to, group, time.Now())
	if err != nil {
		t.Fatalf("ParseQuery(%q,%q,%q): %v", from, to, group, err)
	}
	return q
}

func TestReportConformanceDecemberDaily(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		ownerA, ownerB := f.user(t), f.user(t)
		seedRich(t, f, ownerA, ownerB)
		q := mustQuery(t, "2026-12-01", "2026-12-31", "day")
		got, err := f.repo().StudioReport(ctx, ownerA, q)
		if err != nil {
			t.Fatal(err)
		}
		want := Report{
			From: q.From, To: q.To, GroupBy: "day", Timezone: "UTC", Currency: "VND",
			Summary: Summary{
				RevenueReceived: 235000, RevenueOrders: 4,
				NewOrders: 6, NewOrderValue: 410000, AvgOrderValue: 68333,
				UnpaidOrders: 4, UnpaidNotPaid: 2, UnpaidPartial: 2, AmountDue: 155000,
				DepositsCount: 3, DepositsReceived: 1600000,
				BookingExpectedRemaining: 5500000, BookingRequests: 5,
			},
			Series: []Bucket{
				{Bucket: "2026-12-01"}, {Bucket: "2026-12-02", NewOrders: 1, NewOrderValue: 80000, Deposits: 500000, DepositCount: 1},
				{Bucket: "2026-12-03", NewOrders: 1, NewOrderValue: 60000},
				{Bucket: "2026-12-04", Revenue: 45000, RevenueOrders: 1},
				{Bucket: "2026-12-05"}, {Bucket: "2026-12-06", NewOrders: 1, NewOrderValue: 120000, Deposits: 300000, DepositCount: 1},
				{Bucket: "2026-12-07", Revenue: 120000, RevenueOrders: 1, Deposits: 800000, DepositCount: 1},
				{Bucket: "2026-12-08", NewOrders: 1, NewOrderValue: 30000},
				{Bucket: "2026-12-09", Revenue: 50000, RevenueOrders: 1},
				{Bucket: "2026-12-10", NewOrders: 1, NewOrderValue: 70000},
				{Bucket: "2026-12-11", NewOrders: 1, NewOrderValue: 50000},
				{Bucket: "2026-12-12", Revenue: 20000, RevenueOrders: 1},
				{Bucket: "2026-12-13"}, {Bucket: "2026-12-14"}, {Bucket: "2026-12-15"}, {Bucket: "2026-12-16"},
				{Bucket: "2026-12-17"}, {Bucket: "2026-12-18"}, {Bucket: "2026-12-19"}, {Bucket: "2026-12-20"},
				{Bucket: "2026-12-21"}, {Bucket: "2026-12-22"}, {Bucket: "2026-12-23"}, {Bucket: "2026-12-24"},
				{Bucket: "2026-12-25"}, {Bucket: "2026-12-26"}, {Bucket: "2026-12-27"}, {Bucket: "2026-12-28"},
				{Bucket: "2026-12-29"}, {Bucket: "2026-12-30"}, {Bucket: "2026-12-31"},
			},
			Bookings: Bookings{
				ByStatus:          BookingStatusCounts{Pending: 2, Confirmed: 1, Completed: 1, Cancelled: 1, Total: 5},
				Deposits:          DepositStats{Count: 3, Amount: 1600000},
				ExpectedRemaining: 5500000,
			},
			BySize: []SizeRow{
				{Key: "13x18", Label: "13×18 cm", WidthMM: 130, HeightMM: 180, Quantity: 5, Amount: 125000},
				{Key: "10x15", Label: "10×15 cm", WidthMM: 100, HeightMM: 150, Quantity: 4, Amount: 60000},
				{Key: "10x15", Label: "10x15 (cũ)", WidthMM: 100, HeightMM: 150, Quantity: 3, Amount: 45000},
			},
			ByService: []ServiceRow{
				{Kind: "print", Quantity: 12, Amount: 230000},
				{Kind: "digital", Quantity: 4, Amount: 180000},
			},
			ByPackage: []PackageRow{
				{Name: "Cưới căn bản", Requests: 2, Value: 5000000},
				{Name: "Ngoại cảnh", Requests: 2, Value: 2500000},
			},
		}
		if !reflect.DeepEqual(got, want) {
			gj, _ := json.MarshalIndent(got, "", " ")
			wj, _ := json.MarshalIndent(want, "", " ")
			t.Fatalf("báo cáo tháng 12 (ngày) sai:\nnhận: %s\nmong đợi: %s", gj, wj)
		}
		// Studio khác không lẫn dữ liệu của ownerA.
		other, err := f.repo().StudioReport(ctx, ownerB, q)
		if err != nil {
			t.Fatal(err)
		}
		if other.Summary.RevenueReceived != 999000 || other.Summary.NewOrders != 1 || other.Summary.BookingRequests != 1 ||
			other.ByPackage[0].Name != "Gói người khác" || other.Summary.UnpaidOrders != 0 {
			t.Fatalf("báo cáo studio khác sai: %+v", other.Summary)
		}
	})
}

func TestReportConformanceMultiMonth(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		ownerA, ownerB := f.user(t), f.user(t)
		seedRich(t, f, ownerA, ownerB)
		q := mustQuery(t, "2026-11-01", "2027-01-31", "month")
		got, err := f.repo().StudioReport(ctx, ownerA, q)
		if err != nil {
			t.Fatal(err)
		}
		want := Report{
			From: q.From, To: q.To, GroupBy: "month", Timezone: "UTC", Currency: "VND",
			Summary: Summary{
				RevenueReceived: 405000, RevenueOrders: 6,
				NewOrders: 8, NewOrderValue: 550000, AvgOrderValue: 68750,
				UnpaidOrders: 4, UnpaidNotPaid: 2, UnpaidPartial: 2, AmountDue: 155000,
				DepositsCount: 3, DepositsReceived: 1600000,
				BookingExpectedRemaining: 8700000, BookingRequests: 6,
			},
			Series: []Bucket{
				{Bucket: "2026-11", Revenue: 100000, RevenueOrders: 1, NewOrders: 2, NewOrderValue: 140000},
				{Bucket: "2026-12", Revenue: 235000, RevenueOrders: 4, NewOrders: 6, NewOrderValue: 410000, Deposits: 1600000, DepositCount: 3},
				{Bucket: "2027-01", Revenue: 70000, RevenueOrders: 1},
			},
			Bookings: Bookings{
				ByStatus:          BookingStatusCounts{Pending: 2, Confirmed: 2, Completed: 1, Cancelled: 1, Total: 6},
				Deposits:          DepositStats{Count: 3, Amount: 1600000},
				ExpectedRemaining: 8700000,
			},
			BySize: []SizeRow{
				{Key: "13x18", Label: "13×18 cm", WidthMM: 130, HeightMM: 180, Quantity: 7, Amount: 175000},
				{Key: "10x15", Label: "10×15 cm", WidthMM: 100, HeightMM: 150, Quantity: 8, Amount: 120000},
				{Key: "10x15", Label: "10x15 (cũ)", WidthMM: 100, HeightMM: 150, Quantity: 3, Amount: 45000},
			},
			ByService: []ServiceRow{
				{Kind: "print", Quantity: 18, Amount: 340000},
				{Kind: "digital", Quantity: 6, Amount: 210000},
			},
			ByPackage: []PackageRow{
				{Name: "Ngoại cảnh", Requests: 3, Value: 6500000},
				{Name: "Cưới căn bản", Requests: 2, Value: 5000000},
			},
		}
		if !reflect.DeepEqual(got, want) {
			gj, _ := json.MarshalIndent(got, "", " ")
			wj, _ := json.MarshalIndent(want, "", " ")
			t.Fatalf("báo cáo ba tháng (theo tháng) sai:\nnhận: %s\nmong đợi: %s", gj, wj)
		}
	})
}

func TestReportEmptyRangeAndOwner(t *testing.T) {
	eachRepo(t, func(t *testing.T, f fixture) {
		ctx := context.Background()
		owner := f.user(t)
		// Khoảng rỗng from == to: không lỗi, không bucket.
		q := mustQuery(t, "2026-12-01T00:00:00Z", "2026-12-01T00:00:00Z", "day")
		rep, err := f.repo().StudioReport(ctx, owner, q)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Series == nil || len(rep.Series) != 0 || rep.BySize == nil || rep.ByService == nil || rep.ByPackage == nil {
			t.Fatalf("khoảng rỗng phải trả mảng rỗng không nil: %+v", rep)
		}
		if rep.Summary != (Summary{}) || rep.Timezone != "UTC" || rep.Currency != "VND" {
			t.Fatalf("khoảng rỗng phải toàn số 0: %+v", rep.Summary)
		}
		// Studio không có dữ liệu: mọi bucket vẫn được điền 0.
		q2 := mustQuery(t, "2026-12-01", "2026-12-03", "day")
		rep2, err := f.repo().StudioReport(ctx, owner, q2)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep2.Series) != 3 || rep2.Series[0].Bucket != "2026-12-01" || rep2.Series[2].Bucket != "2026-12-03" {
			t.Fatalf("phải điền đủ bucket ngày: %+v", rep2.Series)
		}
		if _, err := f.repo().StudioReport(ctx, "khong-phai-uuid", q2); !errors.Is(err, ErrNotFound) {
			t.Fatalf("owner id sai phải ErrNotFound: %v", err)
		}
	})
}

func TestParseQuery(t *testing.T) {
	now := time.Date(2027, 1, 2, 10, 30, 0, 0, time.UTC)
	cases := []struct {
		name        string
		from, to    string
		group       string
		fromWanted  time.Time
		toWanted    time.Time
		groupWanted string
	}{
		{"ngày đủ tháng 1", "2026-01-01", "2026-01-31", "", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC), "day"},
		{"RFC3339 đổi múi giờ về UTC", "2026-01-01T07:00:00+07:00", "2026-01-02T00:00:00Z", "month", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), "month"},
		{"mặc định 30 ngày", "", "", "", now.AddDate(0, 0, -30), now, "day"},
		{"chỉ có to", "", "2026-12-31", "", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), "day"},
		{"from bằng to là khoảng rỗng", "2026-12-01", "2026-11-30", "", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "day"},
		{"đúng 366 ngày", "2026-01-01", "2027-01-01", "", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC), "day"},
	}
	for _, c := range cases {
		q, err := ParseQuery(c.from, c.to, c.group, now)
		if err != nil {
			t.Errorf("%s: lỗi %v", c.name, err)
			continue
		}
		if !q.From.Equal(c.fromWanted) || !q.To.Equal(c.toWanted) || q.GroupBy != c.groupWanted {
			t.Errorf("%s: nhận %v..%v/%s, mong đợi %v..%v/%s", c.name, q.From, q.To, q.GroupBy, c.fromWanted, c.toWanted, c.groupWanted)
		}
	}
	bad := []struct{ from, to, group string }{
		{"2026-12-03", "2026-12-01", ""},          // from > to
		{"2026-01-01", "2027-01-02", ""},          // 367 ngày (to thành 2027-01-03)
		{"2020-01-01", "2026-01-01", "month"},     // quá 366 ngày
		{"2026-13-01", "2026-12-31", ""},          // ngày không tồn tại
		{"2026-12-01T00:00:00", "2026-12-02", ""}, // thiếu múi giờ
		{"2026-12-01", "2026-12-02", "week"},      // groupBy lạ
		{"2026-12-01", "2026-12-02", "DAY"},       // phân biệt hoa-thường
	}
	for _, b := range bad {
		if _, err := ParseQuery(b.from, b.to, b.group, now); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseQuery(%q,%q,%q) phải ErrInvalid, nhận %v", b.from, b.to, b.group, err)
		}
	}
}

func TestReportCSV(t *testing.T) {
	ctx := context.Background()
	m := NewMemRepo()
	owner := ids.New()
	m.AddOrder(owner, MemOrder{CreatedAt: at(2026, 12, 2), Status: "confirmed", Total: 105000, Paid: true, PaidAt: ptr(at(2026, 12, 2))})
	m.AddBooking(owner, MemBooking{CreatedAt: at(2026, 12, 2), Status: "pending", Price: 3000000, Deposit: 500000, PackageName: `Gói "đặc biệt", có phẩy`})
	rep, err := m.StudioReport(ctx, owner, mustQuery(t, "2026-12-01", "2026-12-31", "month"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := ReportCSV(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "\xEF\xBB\xBF") {
		t.Fatal("CSV phải có BOM UTF-8 để Excel đọc đúng tiếng Việt")
	}
	body := strings.TrimPrefix(string(data), "\xEF\xBB\xBF")
	if strings.Contains(body, "105.000") {
		t.Fatal("số tiền phải là số nguyên không dấu phân cách")
	}
	records, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("CSV không đọc lại được: %v", err)
	}
	if len(records) == 0 || strings.Join(records[0], "|") != "Nhóm|Mục|Kỳ|Số lượng|Số tiền (VND)" {
		t.Fatalf("tiêu đề CSV sai: %v", records)
	}
	joined := body
	for _, want := range []string{
		"Tổng quan,Doanh thu đã thu,,1,105000",
		"Tổng quan,Đơn tạo mới,,1,105000",
		"Tổng quan,Giá trị trung bình mỗi đơn,,,105000",
		"Tổng quan,Cọc đặt lịch đã nhận,,0,0",
		"Tổng quan,Giá trị đặt lịch dự kiến còn lại,,,3000000",
		"Theo tháng,Doanh thu đã thu,2026-12,1,105000",
		"Theo tháng,Đơn tạo mới,2026-12,1,105000",
		"Theo gói,\"Gói \"\"đặc biệt\"\", có phẩy\",,1,3000000",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("CSV thiếu dòng %q", want)
		}
	}
	if strings.Contains(body, "0900000000") || strings.Contains(body, "@example") {
		t.Fatal("CSV không được chứa liên hệ khách")
	}
}

// ---- dữ liệu lớn: 5.000 đơn, truy vấn cố định, chạy nhanh ----

const bigOrders = 5000

func bigDataset() (memOrders []MemOrder, memBookings []MemBooking) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	statuses := []string{"pending", "confirmed", "preparing", "delivered", "cancelled"}
	// Rải đều trong 300 ngày đầu năm 2026 để không chạm mốc năm mới.
	step := 300 * 24 * time.Hour / bigOrders
	for i := 0; i < bigOrders; i++ {
		created := base.Add(time.Duration(i) * step)
		total := int64((i%9)+1) * 10000
		o := MemOrder{
			CreatedAt: created, Status: statuses[i%len(statuses)], Total: total,
			Items: []MemOrderItem{
				item("print", "10x15", "10×15 cm", 100, 150, 1, total/2),
				item("digital", "", "", 0, 0, 1, total-total/2),
			},
		}
		if o.Status != "cancelled" && i%3 == 0 {
			o.Paid = true
			paidAt := created.Add(2 * time.Hour)
			o.PaidAt = &paidAt
			switch {
			case i%7 == 0:
				v := total + 5000
				o.PaidAmount = &v
			case i%11 == 0:
				v := total / 2
				o.PaidAmount = &v
			}
		}
		memOrders = append(memOrders, o)
	}
	bstep := 300 * 24 * time.Hour / 500
	for i := 0; i < 500; i++ {
		created := base.Add(time.Duration(i) * bstep)
		b := MemBooking{
			CreatedAt: created, Status: []string{"pending", "confirmed", "completed", "cancelled"}[i%4],
			Price: int64((i%5)+1) * 500000, Deposit: int64((i%3)+1) * 100000,
			PackageName: fmt.Sprintf("Gói %d", i%4),
		}
		if b.Status != "cancelled" && i%2 == 0 {
			b.DepositPaid = true
			t := created.Add(time.Hour)
			b.DepositPaidAt = &t
		}
		memBookings = append(memBookings, b)
	}
	return memOrders, memBookings
}

func TestReportLargeStudio(t *testing.T) {
	orders, bookings := bigDataset()
	q := mustQuery(t, "2026-01-01", "2026-12-31", "month")

	// Bản bộ nhớ.
	mem := NewMemRepo()
	memOwner := ids.New()
	for _, o := range orders {
		mem.AddOrder(memOwner, o)
	}
	for _, b := range bookings {
		mem.AddBooking(memOwner, b)
	}
	start := time.Now()
	memRep, err := mem.StudioReport(context.Background(), memOwner, q)
	if err != nil {
		t.Fatal(err)
	}
	memElapsed := time.Since(start)

	// Bản Postgres.
	pgf := newPGFixture(t)
	ctx := context.Background()
	owner := pgf.user(t)
	share := pgf.shareFor(t, owner)
	link := pgf.linkFor(t, owner)

	idsOrder := make([]string, len(orders))
	orderRows := make([][]any, 0, len(orders))
	for i := range idsOrder {
		idsOrder[i] = ids.New()
	}
	// Chèn đơn + dòng đơn bằng CopyFrom (nhanh, chỉ để gieo dữ liệu test).
	for i, o := range orders {
		orderRows = append(orderRows, []any{idsOrder[i], fmt.Sprintf("DH-L%07d", i), share, "Khách", "0900000000",
			o.Total, o.Status, o.Paid, o.PaidAt, o.PaidAmount, o.CreatedAt, o.CreatedAt})
	}
	if _, err := pgf.pool.CopyFrom(ctx, pgx.Identifier{"photo_orders"},
		[]string{"id", "code", "share_id", "customer_name", "customer_phone", "total", "status",
			"paid", "paid_at", "paid_amount", "created_at", "updated_at"},
		pgx.CopyFromRows(orderRows)); err != nil {
		t.Fatalf("gieo đơn lớn: %v", err)
	}
	itemRows := make([][]any, 0, len(orders)*2)
	for i, o := range orders {
		for pos, it := range o.Items {
			itemRows = append(itemRows, []any{ids.New(), idsOrder[i], pos, ids.New(), "DSC.jpg", it.Kind,
				it.SizeKey, it.SizeLabel, it.WidthMM, it.HeightMM, it.Quantity, it.LineTotal / int64(it.Quantity), it.LineTotal})
		}
	}
	if _, err := pgf.pool.CopyFrom(ctx, pgx.Identifier{"photo_order_items"},
		[]string{"id", "order_id", "position", "image_id", "filename", "kind", "size_key", "size_label",
			"width_mm", "height_mm", "quantity", "unit_price", "line_total"},
		pgx.CopyFromRows(itemRows)); err != nil {
		t.Fatalf("gieo dòng đơn lớn: %v", err)
	}
	bookingRows := make([][]any, 0, len(bookings))
	for i, b := range bookings {
		bookingRows = append(bookingRows, []any{ids.New(), fmt.Sprintf("BK-L%07d", i), link, owner, b.PackageName, 60,
			b.Price, b.Deposit, "Khách", "0900000000", time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC), b.Status,
			b.DepositPaid, b.DepositPaidAt, b.CreatedAt, b.CreatedAt})
	}
	if _, err := pgf.pool.CopyFrom(ctx, pgx.Identifier{"booking_requests"},
		[]string{"id", "code", "link_id", "user_id", "package_name", "duration_minutes", "price_vnd", "deposit_vnd",
			"customer_name", "customer_phone", "desired_date", "status", "deposit_paid", "deposit_paid_at",
			"created_at", "updated_at"},
		pgx.CopyFromRows(bookingRows)); err != nil {
		t.Fatalf("gieo yêu cầu lớn: %v", err)
	}
	// Giao dịch trùng cho mọi đơn đã trả — không được nhân đôi doanh thu.
	payRows := make([][]any, 0, len(orders))
	for i, o := range orders {
		if !o.Paid {
			continue
		}
		payRows = append(payRows, []any{ids.New(), owner, "csv", fmt.Sprintf("FT-L%07d", i), o.Total, "DH",
			o.CreatedAt, "duplicate", nil, "", nil, o.CreatedAt})
	}
	if _, err := pgf.pool.CopyFrom(ctx, pgx.Identifier{"photo_payments"},
		[]string{"id", "owner_id", "source", "external_id", "amount", "content", "occurred_at",
			"match_status", "order_id", "match_method", "matched_at", "created_at"},
		pgx.CopyFromRows(payRows)); err != nil {
		t.Fatalf("gieo giao dịch lớn: %v", err)
	}

	pgf.counter.n.Store(0)
	start = time.Now()
	pgRep, err := pgf.r.StudioReport(ctx, owner, q)
	if err != nil {
		t.Fatal(err)
	}
	pgElapsed := time.Since(start)
	queries := pgf.counter.n.Load()

	if !reflect.DeepEqual(memRep, pgRep) {
		t.Fatalf("bộ nhớ và Postgres lệch nhau ở bộ dữ liệu lớn")
	}
	if queries != 5 {
		t.Fatalf("Postgres phải dùng đúng 5 truy vấn aggregate cố định, nhận %d", queries)
	}
	if pgElapsed > 3*time.Second || memElapsed > 2*time.Second {
		t.Fatalf("báo cáo %d đơn quá chậm: pg %v, mem %v", bigOrders, pgElapsed, memElapsed)
	}
	if pgRep.Summary.NewOrders == 0 || pgRep.Summary.RevenueReceived == 0 || pgRep.Summary.BookingRequests != 500 {
		t.Fatalf("số liệu lớn bất thường: %+v", pgRep.Summary)
	}
	t.Logf("%d đơn: Postgres %v (%d truy vấn), bộ nhớ %v", bigOrders, pgElapsed, queries, memElapsed)
}
