package reports

import (
	"context"
	"sync"
	"time"
)

// Repo là tầng đọc số liệu của báo cáo. Hai bản (bộ nhớ và Postgres) chạy chung
// bộ kiểm conformance để ngữ nghĩa không lệch nhau.
type Repo interface {
	StudioReport(ctx context.Context, ownerID string, q Query) (Report, error)
}

// MemOrderItem là dòng đơn đã chụp (snapshot) trong bản bộ nhớ.
type MemOrderItem struct {
	Kind      string
	SizeKey   string
	SizeLabel string
	WidthMM   int
	HeightMM  int
	Quantity  int
	LineTotal int64
}

// MemOrder là một đơn ảnh đã lưu ở trạng thái cuối: PaidAmount là số tiền thực
// nhận do đối soát ghi vào đơn (nil khi xác nhận thủ công). Giao dịch trùng/
// chưa khớp không bao giờ được gắn vào đơn nên không cần mô hình riêng ở đây.
type MemOrder struct {
	CreatedAt  time.Time
	Status     string
	Total      int64
	Paid       bool
	PaidAt     *time.Time
	PaidAmount *int64
	Items      []MemOrderItem
}

// MemBooking là một yêu cầu đặt lịch đã chụp gói lúc khách gửi.
type MemBooking struct {
	CreatedAt     time.Time
	Status        string
	Price         int64
	Deposit       int64
	DepositPaid   bool
	DepositPaidAt *time.Time
	PackageName   string
}

// MemRepo là bản bộ nhớ của Repo: cùng ngữ nghĩa với truy vấn SQL, dùng cho
// conformance và test HTTP không cần Postgres.
type MemRepo struct {
	mu       sync.Mutex
	orders   map[string][]MemOrder
	bookings map[string][]MemBooking
}

func NewMemRepo() *MemRepo {
	return &MemRepo{orders: map[string][]MemOrder{}, bookings: map[string][]MemBooking{}}
}

// AddOrder thêm một đơn vào studio ownerID (chụp lại dữ liệu để test sửa sau không lọt vào).
func (m *MemRepo) AddOrder(ownerID string, o MemOrder) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := o
	c.Items = append([]MemOrderItem(nil), o.Items...)
	if o.PaidAt != nil {
		t := *o.PaidAt
		c.PaidAt = &t
	}
	if o.PaidAmount != nil {
		v := *o.PaidAmount
		c.PaidAmount = &v
	}
	m.orders[ownerID] = append(m.orders[ownerID], c)
}

// AddBooking thêm một yêu cầu đặt lịch vào studio ownerID.
func (m *MemRepo) AddBooking(ownerID string, b MemBooking) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := b
	if b.DepositPaidAt != nil {
		t := *b.DepositPaidAt
		c.DepositPaidAt = &t
	}
	m.bookings[ownerID] = append(m.bookings[ownerID], c)
}

func (m *MemRepo) StudioReport(_ context.Context, ownerID string, q Query) (Report, error) {
	if !validUUID(ownerID) {
		return Report{}, ErrNotFound
	}
	m.mu.Lock()
	orders := append([]MemOrder(nil), m.orders[ownerID]...)
	bookings := append([]MemBooking(nil), m.bookings[ownerID]...)
	m.mu.Unlock()

	rep := Report{From: q.From.UTC(), To: q.To.UTC(), GroupBy: q.GroupBy}
	buckets := map[string]*Bucket{}
	at := func(t time.Time) *Bucket {
		k := bucketKey(t, q.GroupBy)
		b := buckets[k]
		if b == nil {
			b = &Bucket{Bucket: k}
			buckets[k] = b
		}
		return b
	}

	sizes := map[[5]any]*SizeRow{}
	services := map[string]*ServiceRow{}
	packages := map[string]*PackageRow{}

	for _, o := range orders {
		if o.Status == "cancelled" {
			continue
		}
		received := o.Total
		if o.Paid && o.PaidAmount != nil {
			received = *o.PaidAmount
		}
		if o.Paid && o.PaidAt != nil && inRange(*o.PaidAt, q.From, q.To) {
			rep.Summary.RevenueReceived += received
			rep.Summary.RevenueOrders++
			b := at(*o.PaidAt)
			b.Revenue += received
			b.RevenueOrders++
		}
		if !inRange(o.CreatedAt, q.From, q.To) {
			continue
		}
		rep.Summary.NewOrders++
		rep.Summary.NewOrderValue += o.Total
		b := at(o.CreatedAt)
		b.NewOrders++
		b.NewOrderValue += o.Total

		if openOrderStatus(o.Status) {
			remaining := o.Total - received
			if !o.Paid {
				remaining = o.Total
			}
			if remaining > 0 {
				rep.Summary.UnpaidOrders++
				if o.Paid {
					rep.Summary.UnpaidPartial++
				} else {
					rep.Summary.UnpaidNotPaid++
				}
				rep.Summary.AmountDue += remaining
			}
		}
		for _, it := range o.Items {
			svc := services[it.Kind]
			if svc == nil {
				svc = &ServiceRow{Kind: it.Kind}
				services[it.Kind] = svc
			}
			svc.Quantity += it.Quantity
			svc.Amount += it.LineTotal
			if it.Kind != "print" {
				continue
			}
			k := [5]any{it.SizeKey, it.SizeLabel, it.WidthMM, it.HeightMM, it.Kind}
			sz := sizes[k]
			if sz == nil {
				sz = &SizeRow{Key: it.SizeKey, Label: it.SizeLabel, WidthMM: it.WidthMM, HeightMM: it.HeightMM}
				sizes[k] = sz
			}
			sz.Quantity += it.Quantity
			sz.Amount += it.LineTotal
		}
	}

	for _, r := range bookings {
		if r.DepositPaid && r.DepositPaidAt != nil && r.Status != "cancelled" && inRange(*r.DepositPaidAt, q.From, q.To) {
			rep.Bookings.Deposits.Count++
			rep.Bookings.Deposits.Amount += r.Deposit
			b := at(*r.DepositPaidAt)
			b.Deposits += r.Deposit
			b.DepositCount++
		}
		if !inRange(r.CreatedAt, q.From, q.To) {
			continue
		}
		switch r.Status {
		case "pending":
			rep.Bookings.ByStatus.Pending++
		case "confirmed":
			rep.Bookings.ByStatus.Confirmed++
		case "completed":
			rep.Bookings.ByStatus.Completed++
		case "cancelled":
			rep.Bookings.ByStatus.Cancelled++
		}
		rep.Bookings.ByStatus.Total++
		if r.Status == "pending" || r.Status == "confirmed" {
			remaining := r.Price
			if r.DepositPaid {
				remaining = r.Price - r.Deposit
			}
			if remaining > 0 {
				rep.Bookings.ExpectedRemaining += remaining
			}
		}
		if r.Status == "cancelled" {
			continue
		}
		p := packages[r.PackageName]
		if p == nil {
			p = &PackageRow{Name: r.PackageName}
			packages[r.PackageName] = p
		}
		p.Requests++
		p.Value += r.Price
	}

	for _, b := range buckets {
		rep.Series = append(rep.Series, *b)
	}
	for _, v := range sizes {
		rep.BySize = append(rep.BySize, *v)
	}
	for _, v := range services {
		rep.ByService = append(rep.ByService, *v)
	}
	for _, v := range packages {
		rep.ByPackage = append(rep.ByPackage, *v)
	}
	finishReport(&rep)
	return rep, nil
}
