package gallery

import (
	"cmp"
	"context"
	"slices"
	"time"
)

func cloneOrder(o PhotoOrder) PhotoOrder {
	c := o
	c.Items = slices.Clone(o.Items)
	c.History = slices.Clone(o.History)
	if o.PaidAt != nil {
		t := *o.PaidAt
		c.PaidAt = &t
	}
	if o.PaidAmount != nil {
		v := *o.PaidAmount
		c.PaidAmount = &v
	}
	return c
}

func cloneSettings(s OrderSettings) OrderSettings {
	c := s
	c.Sizes = slices.Clone(s.Sizes)
	if c.Sizes == nil {
		c.Sizes = []PrintSize{}
	}
	return c
}

func (m *MemRepo) OrderSettings(_ context.Context, ownerID string) (OrderSettings, error) {
	if !validID(ownerID) {
		return OrderSettings{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.orderSettings[ownerID]
	if !ok {
		return OrderSettings{}, ErrNotFound
	}
	return cloneSettings(s), nil
}

func (m *MemRepo) PutOrderSettings(_ context.Context, ownerID string, s OrderSettings) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.orderSettings[ownerID] = cloneSettings(s)
	return nil
}

func (m *MemRepo) CreatePhotoOrder(_ context.Context, sh Share, o *PhotoOrder, maxPerShare int) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[sh.ID]
	if s == nil || !s.Orders {
		return false, ErrNotFound
	}
	o.ShareID, o.OwnerID, o.SessionID = s.ID, s.OwnerID, s.SessionID
	if o.IdempotencyKey != "" {
		for _, old := range s.orders {
			if old.IdempotencyKey == o.IdempotencyKey {
				*o = cloneOrder(old)
				return true, nil
			}
		}
	}
	if len(s.orders) >= maxPerShare {
		return false, ErrLimit
	}
	saved := cloneOrder(*o)
	s.orders = append(s.orders, saved)
	*o = cloneOrder(saved)
	return false, nil
}

func (m *MemRepo) PhotoOrderByCode(_ context.Context, sh Share, code string) (PhotoOrder, error) {
	if !orderCodeRe.MatchString(code) {
		return PhotoOrder{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[sh.ID]
	if s == nil {
		return PhotoOrder{}, ErrNotFound
	}
	for _, o := range s.orders {
		if o.Code == code {
			return cloneOrder(o), nil
		}
	}
	return PhotoOrder{}, ErrNotFound
}

// collectOrders gom đơn thoả điều kiện, mới nhất trước.
func (m *MemRepo) collectOrders(ownerID, shareID, sessionID string) []PhotoOrder {
	out := []PhotoOrder{}
	for _, s := range m.shares {
		if s.OwnerID != ownerID {
			continue
		}
		if shareID != "" && s.ID != shareID {
			continue
		}
		if sessionID != "" && s.SessionID != sessionID {
			continue
		}
		for _, o := range s.orders {
			out = append(out, cloneOrder(o))
		}
	}
	slices.SortFunc(out, func(a, b PhotoOrder) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return out
}

func (m *MemRepo) PhotoOrdersOfShare(_ context.Context, ownerID, shareID string) ([]PhotoOrder, error) {
	if !validID(ownerID) || !validID(shareID) {
		return nil, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return nil, ErrNotFound
	}
	return m.collectOrders(ownerID, shareID, ""), nil
}

func (m *MemRepo) PhotoOrdersOfSession(ctx context.Context, ownerID, sessionID string) ([]PhotoOrder, error) {
	if !validID(ownerID) || !validID(sessionID) {
		return nil, ErrNotFound
	}
	// Buổi chụp của người khác coi như không tồn tại, giống bản Postgres.
	if err := m.ownsSession(ctx, ownerID, sessionID); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.collectOrders(ownerID, "", sessionID), nil
}

func (m *MemRepo) PhotoOrder(_ context.Context, ownerID, shareID, orderID string) (PhotoOrder, error) {
	if !validID(ownerID) || !validID(shareID) || !validID(orderID) {
		return PhotoOrder{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return PhotoOrder{}, ErrNotFound
	}
	for _, o := range s.orders {
		if o.ID == orderID {
			return cloneOrder(o), nil
		}
	}
	return PhotoOrder{}, ErrNotFound
}

func (m *MemRepo) SetPhotoOrderStatus(_ context.Context, ownerID, shareID, orderID string, to OrderStatus, at time.Time) (PhotoOrder, error) {
	if !validID(ownerID) || !validID(shareID) || !validID(orderID) {
		return PhotoOrder{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return PhotoOrder{}, ErrNotFound
	}
	for i := range s.orders {
		o := &s.orders[i]
		if o.ID != orderID {
			continue
		}
		if o.Status == to {
			return cloneOrder(*o), nil
		}
		if !canTransition(o.Status, to) {
			return PhotoOrder{}, ErrOrderState
		}
		o.Status = to
		o.History = append(o.History, OrderHistoryEntry{Status: to, At: at})
		o.UpdatedAt = at
		return cloneOrder(*o), nil
	}
	return PhotoOrder{}, ErrNotFound
}

func (m *MemRepo) SetPhotoOrderPaid(_ context.Context, ownerID, shareID, orderID string, paid bool, at time.Time) (PhotoOrder, error) {
	if !validID(ownerID) || !validID(shareID) || !validID(orderID) {
		return PhotoOrder{}, ErrNotFound
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return PhotoOrder{}, ErrNotFound
	}
	for i := range s.orders {
		o := &s.orders[i]
		if o.ID != orderID {
			continue
		}
		if o.Paid != paid {
			o.Paid = paid
			if paid {
				if o.PaidAt == nil {
					t := at
					o.PaidAt = &t
				}
			} else {
				o.PaidAt = nil
				o.PaidAmount = nil
				// Gỡ luôn giao dịch đối soát đã gắn để hai phía không lệch nhau.
				for i := range m.payments[ownerID] {
					p := &m.payments[ownerID][i]
					if p.OrderID == orderID {
						p.MatchStatus = PaymentUnmatched
						p.OrderID, p.OrderCode, p.MatchMethod = "", "", ""
						p.MatchedAt = nil
					}
				}
			}
			o.UpdatedAt = at
		}
		return cloneOrder(*o), nil
	}
	return PhotoOrder{}, ErrNotFound
}
