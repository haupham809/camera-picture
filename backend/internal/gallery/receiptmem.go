package gallery

import (
	"context"
	"slices"
	"time"
)

func (m *MemRepo) ConfirmReceipt(ctx context.Context, sh Share, rc *Receipt, maxPhotos int, sign func(*Receipt) error) error {
	recs, err := m.records(ctx, sh.SessionID)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[sh.ID]
	if s == nil || !s.Share.Receipt {
		return ErrNotFound
	}
	if s.currentReceipt() != nil {
		return ErrReceiptExists
	}
	photos := s.visible(recs, s.Share, nil)
	if len(photos) > maxPhotos {
		return ErrLimit
	}
	list := make([]ReceiptPhoto, 0, len(photos))
	for _, p := range photos {
		list = append(list, ReceiptPhoto{ImageID: p.ID, Filename: p.Filename})
	}
	rc.ShareID, rc.OwnerID, rc.SessionID = s.ID, s.OwnerID, s.SessionID
	rc.Photos, rc.Count = list, len(list)
	if sign != nil {
		if err := sign(rc); err != nil {
			return err
		}
	}
	saved := cloneReceipt(*rc)
	s.receipts = append(s.receipts, saved)
	*rc = cloneReceipt(saved)
	return nil
}

func (m *MemRepo) CurrentReceipt(_ context.Context, ownerID, shareID string) (Receipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return Receipt{}, ErrNotFound
	}
	rc := s.currentReceipt()
	if rc == nil {
		return Receipt{}, ErrNotFound
	}
	return cloneReceipt(*rc), nil
}

func (m *MemRepo) Receipts(_ context.Context, ownerID, shareID string) ([]Receipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return nil, ErrNotFound
	}
	out := make([]Receipt, 0, len(s.receipts))
	for _, rc := range s.receipts {
		out = append(out, cloneReceipt(rc))
	}
	slices.Reverse(out)
	return out, nil
}

func (m *MemRepo) ReopenReceipt(_ context.Context, ownerID, shareID, receiptID string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.shares[shareID]
	if s == nil || s.OwnerID != ownerID {
		return ErrNotFound
	}
	for i := range s.receipts {
		if s.receipts[i].ID == receiptID {
			if s.receipts[i].ReopenedAt == nil {
				s.receipts[i].ReopenedAt = &at
			}
			return nil
		}
	}
	return ErrNotFound
}
