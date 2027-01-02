package gallery

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/hauph/camera/backend/internal/ids"
)

func clonePayment(p PaymentTransaction) PaymentTransaction {
	if p.MatchedAt != nil {
		t := *p.MatchedAt
		p.MatchedAt = &t
	}
	return p
}

// memPaymentLookup đọc trạng thái hiện tại khi đang giữ khoá của MemRepo.
type memPaymentLookup struct {
	m       *MemRepo
	ownerID string
}

func (l memPaymentLookup) externalSources(_ context.Context, externalID string) ([]PaymentSource, error) {
	var out []PaymentSource
	for _, p := range l.m.payments[l.ownerID] {
		if p.ExternalID == externalID {
			out = append(out, p.Source)
		}
	}
	return out, nil
}

func (l memPaymentLookup) fingerprintExists(_ context.Context, amount int64, at time.Time, content string) (bool, error) {
	want := paymentFingerprint(amount, at, content)
	for _, p := range l.m.payments[l.ownerID] {
		if paymentFingerprint(p.Amount, p.OccurredAt, p.Content) == want {
			return true, nil
		}
	}
	return false, nil
}

func (l memPaymentLookup) orderByCode(_ context.Context, code string) (paymentOrderInfo, bool, error) {
	o, _, ok := l.m.orderByCodeLocked(l.ownerID, code)
	if !ok {
		return paymentOrderInfo{}, false, nil
	}
	return orderInfoOf(*o), true, nil
}

func orderInfoOf(o PhotoOrder) paymentOrderInfo {
	return paymentOrderInfo{OrderID: o.ID, Code: o.Code, ShareID: o.ShareID, Total: o.Total, Status: o.Status, Paid: o.Paid}
}

// ownerKnownLocked cho biết studio đã có dấu vết trong bộ nhớ (link, cấu hình bán
// hàng hoặc giao dịch). Bản Postgres dựa vào bảng users thay cho phép thử này.
func (m *MemRepo) ownerKnownLocked(ownerID string) bool {
	if _, ok := m.orderSettings[ownerID]; ok {
		return true
	}
	if len(m.payments[ownerID]) > 0 {
		return true
	}
	for _, s := range m.shares {
		if s.OwnerID == ownerID {
			return true
		}
	}
	return false
}

func (m *MemRepo) orderByCodeLocked(ownerID, code string) (*PhotoOrder, *memShare, bool) {
	for _, s := range m.shares {
		if s.OwnerID != ownerID {
			continue
		}
		for i := range s.orders {
			if s.orders[i].Code == code {
				return &s.orders[i], s, true
			}
		}
	}
	return nil, nil, false
}

// reconcileOrderMem đánh dấu đơn đã nhận tiền từ đối soát: ghi số tiền thực nhận,
// và đơn còn pending thì chuyển confirmed đúng luồng TN-18.
func reconcileOrderMem(o *PhotoOrder, received int64, now time.Time) {
	o.Paid = true
	if o.PaidAt == nil {
		t := now
		o.PaidAt = &t
	}
	amt := received
	o.PaidAmount = &amt
	if o.Status == OrderPending {
		o.Status = OrderConfirmed
		o.History = append(o.History, OrderHistoryEntry{Status: OrderConfirmed, At: now})
	}
	o.UpdatedAt = now
}

func (m *MemRepo) ReconcilePayments(ctx context.Context, ownerID string, source PaymentSource, rows []PaymentRowInput, apply bool, now time.Time) (PaymentReconcileResult, error) {
	if !validID(ownerID) {
		return PaymentReconcileResult{}, ErrNotFound
	}
	if source != PaymentSourceCSV && source != PaymentSourceWebhook {
		return PaymentReconcileResult{}, ErrInvalid
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Bản Postgres có bảng users để xác nhận studio tồn tại; bản bộ nhớ coi studio
	// đã biết khi đã có link, cấu hình bán hàng hoặc giao dịch — studio lạ là 404.
	if !m.ownerKnownLocked(ownerID) {
		return PaymentReconcileResult{}, ErrNotFound
	}
	look := memPaymentLookup{m: m, ownerID: ownerID}
	seenExternal := map[string]bool{}
	seenFP := map[string]bool{}
	claimed := map[string]bool{}
	res := PaymentReconcileResult{Rows: make([]PaymentResultRow, 0, len(rows))}
	for _, row := range rows {
		plan, err := planPaymentRow(ctx, look, source, row, seenExternal, seenFP, claimed)
		if err != nil {
			return PaymentReconcileResult{}, err
		}
		seenExternal[row.ExternalID] = true
		seenFP[paymentFingerprint(row.Amount, row.OccurredAt, row.Content)] = true
		out := paymentResultFromPlan(row, plan)
		if apply && plan.Insert {
			p := PaymentTransaction{
				ID: ids.New(), OwnerID: ownerID, Source: source, ExternalID: row.ExternalID,
				Amount: row.Amount, Content: row.Content, OccurredAt: row.OccurredAt.UTC().Truncate(time.Microsecond),
				MatchStatus: plan.StoreStatus, CreatedAt: now,
			}
			if plan.StoreStatus == PaymentMatched {
				t := now
				p.OrderID, p.OrderCode, p.MatchMethod, p.MatchedAt = plan.OrderID, plan.OrderCode, "auto", &t
			}
			m.payments[ownerID] = append(m.payments[ownerID], p)
			out.PaymentID, out.Inserted, out.WouldImport = p.ID, true, true
			if plan.StoreStatus == PaymentMatched {
				if o, _, ok := m.orderByIDLocked(ownerID, plan.OrderID); ok {
					reconcileOrderMem(o, row.Amount, now)
				}
			}
			res.Imported++
		}
		res.Rows = append(res.Rows, out)
	}
	return res, nil
}

func (m *MemRepo) orderByIDLocked(ownerID, orderID string) (*PhotoOrder, *memShare, bool) {
	for _, s := range m.shares {
		if s.OwnerID != ownerID {
			continue
		}
		for i := range s.orders {
			if s.orders[i].ID == orderID {
				return &s.orders[i], s, true
			}
		}
	}
	return nil, nil, false
}

func (m *MemRepo) PaymentTransactions(_ context.Context, ownerID string, filter PaymentFilter, limit int) ([]PaymentTransaction, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	if limit <= 0 {
		limit = defaultPaymentList
	}
	if limit > maxPaymentListLimit {
		limit = maxPaymentListLimit
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []PaymentTransaction{}
	for _, p := range m.payments[ownerID] {
		switch filter {
		case PaymentFilterAll:
		case PaymentFilterUnmatched:
			if p.MatchStatus == PaymentMatched || p.MatchStatus == PaymentDuplicate {
				continue
			}
		case PaymentFilterMatched:
			if p.MatchStatus != PaymentMatched {
				continue
			}
		case PaymentFilterDuplicate:
			if p.MatchStatus != PaymentDuplicate {
				continue
			}
		default:
			return nil, ErrInvalid
		}
		out = append(out, clonePayment(p))
	}
	slices.SortFunc(out, func(a, b PaymentTransaction) int {
		return cmp.Or(b.OccurredAt.Compare(a.OccurredAt), cmp.Compare(b.ID, a.ID))
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemRepo) MatchPaymentManual(_ context.Context, ownerID, paymentID, orderID string, now time.Time) (PaymentTransaction, PhotoOrder, error) {
	if !validID(ownerID) || !validID(paymentID) || !validID(orderID) {
		return PaymentTransaction{}, PhotoOrder{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.payments[ownerID]
	pi := -1
	for i := range list {
		if list[i].ID == paymentID {
			pi = i
			break
		}
	}
	if pi < 0 {
		return PaymentTransaction{}, PhotoOrder{}, ErrNotFound
	}
	o, _, ok := m.orderByIDLocked(ownerID, orderID)
	if !ok {
		return PaymentTransaction{}, PhotoOrder{}, ErrNotFound
	}
	p := list[pi]
	if p.MatchStatus == PaymentMatched || p.MatchStatus == PaymentDuplicate {
		return PaymentTransaction{}, PhotoOrder{}, ErrPaymentState
	}
	if !orderAwaitingPayment(*o) {
		return PaymentTransaction{}, PhotoOrder{}, ErrPaymentState
	}
	for i := range list {
		if i != pi && list[i].OrderID == orderID {
			return PaymentTransaction{}, PhotoOrder{}, ErrPaymentState
		}
	}
	reconcileOrderMem(o, p.Amount, now)
	t := now
	p.MatchStatus, p.OrderID, p.OrderCode, p.MatchMethod, p.MatchedAt = PaymentMatched, o.ID, o.Code, "manual", &t
	m.payments[ownerID][pi] = p
	return clonePayment(p), cloneOrder(*o), nil
}

func (m *MemRepo) PhotoOrdersAwaitingPayment(_ context.Context, ownerID string, limit int) ([]PhotoOrder, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	if limit <= 0 || limit > maxAwaitingPaymentList {
		limit = maxAwaitingPaymentList
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []PhotoOrder{}
	for _, s := range m.shares {
		if s.OwnerID != ownerID {
			continue
		}
		for _, o := range s.orders {
			if orderAwaitingPayment(o) {
				out = append(out, cloneOrder(o))
			}
		}
	}
	slices.SortFunc(out, func(a, b PhotoOrder) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
