package booking

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/hauph/camera/backend/internal/clients"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/store"
)

// MemRepo là bản bộ nhớ của Repo cho unit test và conformance. Bản production
// dùng PGRepo (ghi thẳng bảng clients/sessions của TN-06).
type MemRepo struct {
	mu           chan struct{} // khoá đơn giản thay sync.Mutex cho gọn khi clone
	settings     map[string]BookingSettings
	availability map[string]Availability
	packages     map[string]map[string]ServicePackage
	links        map[string]map[string]BookingLink
	requests     map[string]map[string]BookingRequest
	clients      map[string]store.Client
	sessions     map[string]store.Session
}

func NewMemRepo() *MemRepo {
	return &MemRepo{
		mu:       make(chan struct{}, 1),
		settings: map[string]BookingSettings{}, availability: map[string]Availability{},
		packages: map[string]map[string]ServicePackage{},
		links:    map[string]map[string]BookingLink{}, requests: map[string]map[string]BookingRequest{},
		clients: map[string]store.Client{}, sessions: map[string]store.Session{},
	}
}

func (m *MemRepo) lock()   { m.mu <- struct{}{} }
func (m *MemRepo) unlock() { <-m.mu }

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func cloneRequest(r BookingRequest) BookingRequest {
	c := r
	c.History = slices.Clone(r.History)
	c.DepositPaidAt = cloneTimePtr(r.DepositPaidAt)
	c.SlotStart = cloneTimePtr(r.SlotStart)
	c.SlotEnd = cloneTimePtr(r.SlotEnd)
	c.HoldExpiresAt = cloneTimePtr(r.HoldExpiresAt)
	return c
}

func cloneAvailability(a Availability) Availability {
	c := a
	c.WorkingHours = slices.Clone(a.WorkingHours)
	c.Blackouts = slices.Clone(a.Blackouts)
	return c
}

func cloneLink(l BookingLink) BookingLink {
	c := l
	c.TokenHash = append([]byte(nil), l.TokenHash...)
	if l.RevokedAt != nil {
		t := *l.RevokedAt
		c.RevokedAt = &t
	}
	return c
}

func (m *MemRepo) Settings(_ context.Context, ownerID string) (BookingSettings, error) {
	if !validID(ownerID) {
		return BookingSettings{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	s, ok := m.settings[ownerID]
	if !ok {
		return BookingSettings{}, ErrNotFound
	}
	return s, nil
}

func (m *MemRepo) PutSettings(_ context.Context, ownerID string, s BookingSettings) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	m.lock()
	defer m.unlock()
	m.settings[ownerID] = s
	return nil
}

func (m *MemRepo) Availability(_ context.Context, ownerID string) (Availability, error) {
	if !validID(ownerID) {
		return Availability{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	a, ok := m.availability[ownerID]
	if !ok {
		return Availability{}, ErrNotFound
	}
	return cloneAvailability(a), nil
}

func (m *MemRepo) PutAvailability(_ context.Context, ownerID string, a Availability) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	m.lock()
	defer m.unlock()
	m.availability[ownerID] = cloneAvailability(a)
	return nil
}

func (m *MemRepo) SlotBookings(_ context.Context, ownerID string, from, to, now time.Time) ([]SlotBooking, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	out := []SlotBooking{}
	for _, r := range m.requests[ownerID] {
		if r.SlotStart == nil || r.SlotEnd == nil || !r.HoldsSlot(now) {
			continue
		}
		if r.SlotStart.Before(to) && r.SlotEnd.After(from) {
			out = append(out, SlotBooking{Start: *r.SlotStart, End: *r.SlotEnd})
		}
	}
	slices.SortFunc(out, func(a, b SlotBooking) int { return a.Start.Compare(b.Start) })
	return out, nil
}

func (m *MemRepo) Packages(_ context.Context, ownerID string) ([]ServicePackage, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	out := []ServicePackage{}
	for _, p := range m.packages[ownerID] {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b ServicePackage) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (m *MemRepo) Package(_ context.Context, ownerID, packageID string) (ServicePackage, error) {
	if !validID(ownerID) || !validID(packageID) {
		return ServicePackage{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	p, ok := m.packages[ownerID][packageID]
	if !ok {
		return ServicePackage{}, ErrNotFound
	}
	return p, nil
}

func (m *MemRepo) CreatePackage(_ context.Context, ownerID string, p *ServicePackage) error {
	if !validID(ownerID) || !validID(p.ID) {
		return ErrNotFound
	}
	m.lock()
	defer m.unlock()
	if m.packages[ownerID] == nil {
		m.packages[ownerID] = map[string]ServicePackage{}
	}
	if len(m.packages[ownerID]) >= maxPackages {
		return ErrLimit
	}
	p.OwnerID = ownerID
	m.packages[ownerID][p.ID] = *p
	return nil
}

func (m *MemRepo) UpdatePackage(_ context.Context, ownerID string, p *ServicePackage) error {
	if !validID(ownerID) || !validID(p.ID) {
		return ErrNotFound
	}
	m.lock()
	defer m.unlock()
	if _, ok := m.packages[ownerID][p.ID]; !ok {
		return ErrNotFound
	}
	p.OwnerID = ownerID
	m.packages[ownerID][p.ID] = *p
	return nil
}

func (m *MemRepo) DeletePackage(_ context.Context, ownerID, packageID string) error {
	if !validID(ownerID) || !validID(packageID) {
		return ErrNotFound
	}
	m.lock()
	defer m.unlock()
	if _, ok := m.packages[ownerID][packageID]; !ok {
		return ErrNotFound
	}
	delete(m.packages[ownerID], packageID)
	return nil
}

func (m *MemRepo) Links(_ context.Context, ownerID string) ([]BookingLink, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	out := []BookingLink{}
	for _, l := range m.links[ownerID] {
		out = append(out, cloneLink(l))
	}
	slices.SortFunc(out, func(a, b BookingLink) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return out, nil
}

func (m *MemRepo) Link(_ context.Context, ownerID, linkID string) (BookingLink, error) {
	if !validID(ownerID) || !validID(linkID) {
		return BookingLink{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	l, ok := m.links[ownerID][linkID]
	if !ok {
		return BookingLink{}, ErrNotFound
	}
	return cloneLink(l), nil
}

func (m *MemRepo) CreateLink(_ context.Context, ownerID string, l *BookingLink, maxActive int) error {
	if !validID(ownerID) || !validID(l.ID) {
		return ErrNotFound
	}
	m.lock()
	defer m.unlock()
	for _, other := range m.links[ownerID] {
		if other.TokenHash != nil && string(other.TokenHash) == string(l.TokenHash) {
			return errCodeClash
		}
	}
	n := 0
	for _, other := range m.links[ownerID] {
		if other.Active(l.CreatedAt) {
			n++
		}
	}
	if n >= maxActive {
		return ErrLimit
	}
	if m.links[ownerID] == nil {
		m.links[ownerID] = map[string]BookingLink{}
	}
	l.OwnerID = ownerID
	m.links[ownerID][l.ID] = cloneLink(*l)
	return nil
}

func (m *MemRepo) UpdateLink(_ context.Context, ownerID, linkID string, title *string, enabled *bool, at time.Time) (BookingLink, error) {
	if !validID(ownerID) || !validID(linkID) {
		return BookingLink{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	l, ok := m.links[ownerID][linkID]
	if !ok {
		return BookingLink{}, ErrNotFound
	}
	changed := false
	if title != nil && *title != l.Title {
		l.Title, changed = *title, true
	}
	if enabled != nil && *enabled != l.Enabled {
		l.Enabled, changed = *enabled, true
	}
	if changed {
		l.UpdatedAt = at
		m.links[ownerID][linkID] = l
	}
	return cloneLink(l), nil
}

func (m *MemRepo) RevokeLink(_ context.Context, ownerID, linkID string, at time.Time) error {
	if !validID(ownerID) || !validID(linkID) {
		return ErrNotFound
	}
	m.lock()
	defer m.unlock()
	l, ok := m.links[ownerID][linkID]
	if !ok {
		return ErrNotFound
	}
	if l.RevokedAt == nil {
		t := at
		l.RevokedAt = &t
		l.UpdatedAt = at
		m.links[ownerID][linkID] = l
	}
	return nil
}

func (m *MemRepo) ActiveLink(_ context.Context, tokenHash []byte, now time.Time) (BookingLink, error) {
	if len(tokenHash) != 32 {
		return BookingLink{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	for _, byID := range m.links {
		for _, l := range byID {
			if string(l.TokenHash) == string(tokenHash) && l.Active(now) {
				return cloneLink(l), nil
			}
		}
	}
	return BookingLink{}, ErrNotFound
}

func (m *MemRepo) CreateRequest(_ context.Context, link BookingLink, r *BookingRequest, maxTotal, maxOpenPerDay int) (bool, error) {
	m.lock()
	defer m.unlock()
	l, ok := m.links[link.OwnerID][link.ID]
	if !ok || !l.Active(r.CreatedAt) {
		return false, ErrNotFound
	}
	sameLink := func(x BookingRequest) bool { return x.LinkID == l.ID }
	// Trả lại yêu cầu cũ trước mọi kiểm tra trần/sức chứa: gửi lại cùng khoá là idempotent.
	for _, byID := range m.requests {
		for _, old := range byID {
			if sameLink(old) && r.IdempotencyKey != "" && old.IdempotencyKey == r.IdempotencyKey {
				*r = cloneRequest(old)
				return true, nil
			}
		}
	}
	if r.SlotStart != nil && r.SlotEnd != nil {
		avail, ok := m.availability[l.OwnerID]
		if !ok {
			return false, ErrSlotUnavailable
		}
		avail = effectiveAvailability(avail)
		n := 0
		for _, old := range m.requests[l.OwnerID] {
			if old.SlotStart == nil || old.SlotEnd == nil || !old.HoldsSlot(r.CreatedAt) {
				continue
			}
			if old.SlotStart.Before(*r.SlotEnd) && old.SlotEnd.After(*r.SlotStart) {
				n++
			}
		}
		if n >= avail.Capacity {
			return false, ErrSlotFull
		}
	}
	var total, openToday int
	day := r.CreatedAt.UTC().Format(dateLayout)
	for _, byID := range m.requests {
		for _, old := range byID {
			if !sameLink(old) {
				continue
			}
			total++
			if old.CreatedAt.UTC().Format(dateLayout) == day && (old.Status == StatusPending || old.Status == StatusConfirmed) {
				openToday++
			}
		}
	}
	for _, byID := range m.requests {
		for _, old := range byID {
			if old.Code == r.Code {
				return false, errCodeClash
			}
		}
	}
	if total >= maxTotal || openToday >= maxOpenPerDay {
		return false, ErrLimit
	}
	r.LinkID, r.OwnerID = l.ID, l.OwnerID
	if m.requests[r.OwnerID] == nil {
		m.requests[r.OwnerID] = map[string]BookingRequest{}
	}
	m.requests[r.OwnerID][r.ID] = cloneRequest(*r)
	return false, nil
}

func (m *MemRepo) RequestByKey(_ context.Context, linkID, key string) (BookingRequest, error) {
	if !validID(linkID) || key == "" {
		return BookingRequest{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	for _, byID := range m.requests {
		for _, r := range byID {
			if r.LinkID == linkID && r.IdempotencyKey == key {
				return cloneRequest(r), nil
			}
		}
	}
	return BookingRequest{}, ErrNotFound
}

func (m *MemRepo) RequestByCode(_ context.Context, linkID, code string) (BookingRequest, error) {
	if !validID(linkID) || !bookingCodeRe.MatchString(code) {
		return BookingRequest{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	for _, byID := range m.requests {
		for _, r := range byID {
			if r.LinkID == linkID && r.Code == code {
				return cloneRequest(r), nil
			}
		}
	}
	return BookingRequest{}, ErrNotFound
}

func (m *MemRepo) Requests(_ context.Context, ownerID, linkID, clientID, sessionID string) ([]BookingRequest, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	if linkID != "" && !validID(linkID) {
		return nil, ErrNotFound
	}
	if linkID != "" {
		if _, ok := m.links[ownerID][linkID]; !ok {
			return nil, ErrNotFound
		}
	}
	m.lock()
	defer m.unlock()
	out := []BookingRequest{}
	for _, r := range m.requests[ownerID] {
		if linkID != "" && r.LinkID != linkID {
			continue
		}
		if clientID != "" && r.ClientID != clientID {
			continue
		}
		if sessionID != "" && r.SessionID != sessionID {
			continue
		}
		out = append(out, cloneRequest(r))
	}
	slices.SortFunc(out, func(a, b BookingRequest) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return out, nil
}

func (m *MemRepo) Request(_ context.Context, ownerID, requestID string) (BookingRequest, error) {
	if !validID(ownerID) || !validID(requestID) {
		return BookingRequest{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	r, ok := m.requests[ownerID][requestID]
	if !ok {
		return BookingRequest{}, ErrNotFound
	}
	return cloneRequest(r), nil
}

func (m *MemRepo) SetRequestStatus(_ context.Context, ownerID, requestID string, to RequestStatus, at time.Time) (BookingRequest, error) {
	if !validID(ownerID) || !validID(requestID) {
		return BookingRequest{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	r, ok := m.requests[ownerID][requestID]
	if !ok {
		return BookingRequest{}, ErrNotFound
	}
	if r.Status == to {
		return cloneRequest(r), nil
	}
	if !canTransition(r.Status, to) {
		return BookingRequest{}, ErrState
	}
	if r.Status == StatusPending && to == StatusConfirmed && r.SlotStart != nil && r.SlotEnd != nil {
		avail, ok := m.availability[ownerID]
		if !ok {
			return BookingRequest{}, ErrSlotUnavailable
		}
		avail = effectiveAvailability(avail)
		n := 0
		for _, other := range m.requests[ownerID] {
			if other.ID == r.ID || other.SlotStart == nil || other.SlotEnd == nil || !other.HoldsSlot(at) {
				continue
			}
			if other.SlotStart.Before(*r.SlotEnd) && other.SlotEnd.After(*r.SlotStart) {
				n++
			}
		}
		if n >= avail.Capacity {
			return BookingRequest{}, ErrSlotFull
		}
	}
	r.Status = to
	r.History = append(r.History, HistoryEntry{Status: to, At: at})
	r.UpdatedAt = at
	m.requests[ownerID][requestID] = r
	return cloneRequest(r), nil
}

func (m *MemRepo) SetRequestDeposit(_ context.Context, ownerID, requestID string, paid bool, reference string, at time.Time) (BookingRequest, error) {
	if !validID(ownerID) || !validID(requestID) {
		return BookingRequest{}, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	r, ok := m.requests[ownerID][requestID]
	if !ok {
		return BookingRequest{}, ErrNotFound
	}
	if r.DepositPaid != paid {
		r.DepositPaid = paid
		if paid {
			if r.DepositPaidAt == nil {
				t := at
				r.DepositPaidAt = &t
			}
			r.DepositReference = reference
		} else {
			r.DepositPaidAt = nil
			r.DepositReference = ""
		}
		r.UpdatedAt = at
	} else if paid && reference != "" && reference != r.DepositReference {
		r.DepositReference = reference
		r.UpdatedAt = at
	}
	m.requests[ownerID][requestID] = r
	return cloneRequest(r), nil
}

func (m *MemRepo) ConvertRequest(_ context.Context, ownerID, requestID, sessionName string, at time.Time) (BookingRequest, store.Client, store.Session, bool, error) {
	if !validID(ownerID) || !validID(requestID) {
		return BookingRequest{}, store.Client{}, store.Session{}, false, ErrNotFound
	}
	m.lock()
	defer m.unlock()
	r, ok := m.requests[ownerID][requestID]
	if !ok {
		return BookingRequest{}, store.Client{}, store.Session{}, false, ErrNotFound
	}
	if r.ClientID != "" || r.SessionID != "" {
		cl, haveCl := m.clients[r.ClientID]
		se, haveSe := m.sessions[r.SessionID]
		if !haveCl {
			cl = store.Client{}
		}
		if !haveSe {
			se = store.Session{}
		}
		return cloneRequest(r), cl, se, false, nil
	}
	if r.Status == StatusCancelled {
		return BookingRequest{}, store.Client{}, store.Session{}, false, ErrState
	}
	in, err := clients.Normalize(r.CustomerName, r.CustomerPhone, r.CustomerEmail, r.CustomerNote)
	if err != nil {
		return BookingRequest{}, store.Client{}, store.Session{}, false, ErrInvalid
	}
	cl := store.Client{
		ID: ids.New(), UserID: ownerID, Name: in.Name, Phone: in.Phone, Email: in.Email, Note: in.Note,
		CreatedAt: at, UpdatedAt: at,
	}
	se := store.Session{
		ID: ids.New(), UserID: ownerID, Name: sessionName, ClientName: cl.Name, ClientID: cl.ID,
		StartedAt: r.DesiredStart(), Revision: 0,
	}
	m.clients[cl.ID] = cl
	m.sessions[se.ID] = se
	r.ClientID, r.SessionID, r.UpdatedAt = cl.ID, se.ID, at
	m.requests[ownerID][requestID] = r
	return cloneRequest(r), cl, se, true, nil
}
