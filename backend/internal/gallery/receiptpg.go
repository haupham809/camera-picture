package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const receiptCols = `r.id, r.share_id, s.owner_id, s.session_id, r.name, r.note, r.photos,
	r.photo_count, r.signature_png, r.signature_mac, r.key_id, r.code_hash, r.confirmed_at, r.reopened_at`

func (r *Receipt) loadPhotos(raw []byte) error {
	r.Photos = []ReceiptPhoto{}
	if len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, &r.Photos); err != nil {
		return fmt.Errorf("đọc danh sách ảnh biên nhận: %w", err)
	}
	if r.Photos == nil {
		r.Photos = []ReceiptPhoto{}
	}
	return nil
}

// receiptJSON thay cột jsonb bằng []byte khi quét để tự giải mã sau khi Scan.
// pgx quét jsonb thẳng vào []ReceiptPhoto được, nhưng đi qua []byte giữ cùng một
// đường với bản lưu vào.
func scanReceipt(row interface{ Scan(...any) error }) (Receipt, error) {
	var out Receipt
	var photos []byte
	dest := []any{&out.ID, &out.ShareID, &out.OwnerID, &out.SessionID, &out.Name, &out.Note, &photos,
		&out.Count, &out.SignaturePNG, &out.Signature, &out.KeyID, &out.CodeHash, &out.ConfirmedAt, &out.ReopenedAt}
	if err := row.Scan(dest...); err != nil {
		return Receipt{}, err
	}
	if err := out.loadPhotos(photos); err != nil {
		return Receipt{}, err
	}
	out.ConfirmedAt = out.ConfirmedAt.UTC()
	if out.ReopenedAt != nil {
		t := out.ReopenedAt.UTC()
		out.ReopenedAt = &t
	}
	return out, nil
}

func (r *PGRepo) ConfirmReceipt(ctx context.Context, s Share, rc *Receipt, maxPhotos int, sign func(*Receipt) error) error {
	if !validID(s.ID) || !validID(rc.ID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		sessionID, err := lockShare(ctx, tx, s.ID)
		if err != nil {
			return err
		}
		var enabled bool
		var ownerID string
		if err := tx.QueryRow(ctx,
			`SELECT receipt_enabled, owner_id FROM gallery_shares WHERE id = $1`, s.ID).Scan(&enabled, &ownerID); err != nil {
			return pgErr(err, "đọc link")
		}
		if !enabled {
			return ErrNotFound
		}
		// Câu riêng sau lockShare: đọc trước khi khoá sẽ bỏ sót biên nhận vừa ghi.
		var exists bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM gallery_receipts WHERE share_id = $1 AND reopened_at IS NULL)`,
			s.ID).Scan(&exists); err != nil {
			return fmt.Errorf("đọc biên nhận hiện hành: %w", err)
		}
		if exists {
			return ErrReceiptExists
		}
		rows, err := tx.Query(ctx, `
			SELECT p.id, p.filename FROM gallery_shares s CROSS JOIN LATERAL (
				SELECT i.id, i.filename, i.captured_at `+visibleFrom+`
			) p WHERE s.id = $1 ORDER BY p.captured_at, p.id`, s.ID)
		if err != nil {
			return fmt.Errorf("đọc ảnh cho biên nhận: %w", err)
		}
		var photos []ReceiptPhoto
		var imageID, filename string
		if _, err := pgx.ForEachRow(rows, []any{&imageID, &filename}, func() error {
			photos = append(photos, ReceiptPhoto{ImageID: imageID, Filename: filename})
			return nil
		}); err != nil {
			return fmt.Errorf("đọc ảnh cho biên nhận: %w", err)
		}
		if len(photos) > maxPhotos {
			return ErrLimit
		}
		if photos == nil {
			photos = []ReceiptPhoto{}
		}
		rc.ShareID, rc.OwnerID, rc.SessionID = s.ID, ownerID, sessionID
		rc.Photos, rc.Count = photos, len(photos)
		if sign != nil {
			if err := sign(rc); err != nil {
				return err
			}
		}
		rawPhotos, err := json.Marshal(rc.Photos)
		if err != nil {
			return fmt.Errorf("mã hoá danh sách ảnh biên nhận: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO gallery_receipts (id, share_id, name, note, photos, photo_count,
			                              signature_png, signature_mac, key_id, code_hash, confirmed_at)
			VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8, $9, $10, $11)`,
			rc.ID, s.ID, rc.Name, rc.Note, rawPhotos, rc.Count,
			rc.SignaturePNG, rc.Signature, rc.KeyID, rc.CodeHash, rc.ConfirmedAt); err != nil {
			var pgErrObj *pgconn.PgError
			if errors.As(err, &pgErrObj) && pgErrObj.Code == "23505" {
				return ErrReceiptExists
			}
			return fmt.Errorf("lưu biên nhận: %w", err)
		}
		return nil
	})
}

func (r *PGRepo) CurrentReceipt(ctx context.Context, ownerID, shareID string) (Receipt, error) {
	if !validID(ownerID) || !validID(shareID) {
		return Receipt{}, ErrNotFound
	}
	out, err := scanReceipt(r.pool.QueryRow(ctx, `
		SELECT `+receiptCols+`
		FROM gallery_receipts r JOIN gallery_shares s ON s.id = r.share_id
		WHERE r.share_id = $1 AND s.owner_id = $2 AND r.reopened_at IS NULL`, shareID, ownerID))
	if err != nil {
		return Receipt{}, pgErr(err, "đọc biên nhận hiện hành")
	}
	return out, nil
}

func (r *PGRepo) Receipts(ctx context.Context, ownerID, shareID string) ([]Receipt, error) {
	if !validID(ownerID) || !validID(shareID) {
		return nil, ErrNotFound
	}
	var one int
	if err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM gallery_shares WHERE id = $1 AND owner_id = $2`, shareID, ownerID).Scan(&one); err != nil {
		return nil, pgErr(err, "đọc link")
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+receiptCols+`
		FROM gallery_receipts r JOIN gallery_shares s ON s.id = r.share_id
		WHERE r.share_id = $1 ORDER BY r.confirmed_at DESC, r.id DESC`, shareID)
	if err != nil {
		return nil, fmt.Errorf("đọc các lần biên nhận: %w", err)
	}
	defer rows.Close()
	out := []Receipt{}
	for rows.Next() {
		rc, err := scanReceipt(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc các lần biên nhận: %w", err)
		}
		out = append(out, rc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("đọc các lần biên nhận: %w", err)
	}
	return out, nil
}

func (r *PGRepo) ReopenReceipt(ctx context.Context, ownerID, shareID, receiptID string, at time.Time) error {
	if !validID(ownerID) || !validID(shareID) || !validID(receiptID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var one int
		err := tx.QueryRow(ctx, `
			UPDATE gallery_receipts r SET reopened_at = COALESCE(r.reopened_at, $4)
			FROM gallery_shares s
			WHERE r.id = $3 AND r.share_id = $2 AND s.id = r.share_id AND s.owner_id = $1
			RETURNING 1`, ownerID, shareID, receiptID, at).Scan(&one)
		if err != nil {
			return pgErr(err, "mở lại biên nhận")
		}
		return nil
	})
}

// attachReceipts gắn biên nhận hiện hành vào danh sách link của một buổi chụp.
func (r *PGRepo) attachReceipts(ctx context.Context, sessionID string, list []ShareSummary) error {
	byID := map[string]*ShareSummary{}
	for i := range list {
		if list[i].Receipt {
			byID[list[i].ID] = &list[i]
		}
	}
	if len(byID) == 0 {
		return nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT r.id, r.share_id, r.name, r.confirmed_at, r.photo_count
		FROM gallery_receipts r JOIN gallery_shares s ON s.id = r.share_id
		WHERE s.session_id = $1 AND r.reopened_at IS NULL`, sessionID)
	if err != nil {
		return fmt.Errorf("đọc biên nhận trong danh sách link: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var shareID string
		var sum ReceiptSummary
		if err := rows.Scan(&sum.ID, &shareID, &sum.Name, &sum.ConfirmedAt, &sum.Count); err != nil {
			return fmt.Errorf("đọc biên nhận trong danh sách link: %w", err)
		}
		sum.ConfirmedAt = sum.ConfirmedAt.UTC()
		if v := byID[shareID]; v != nil {
			v.ReceiptSummary = &sum
		}
	}
	return rows.Err()
}
