package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/hauph/camera/backend/internal/events"
)

const orderCols = `o.id, o.code, o.share_id, s.owner_id, s.session_id, o.idempotency_key,
	o.customer_name, o.customer_phone, o.customer_email, o.customer_note, o.total, o.status,
	o.paid, o.paid_at, o.paid_amount, o.history, o.created_at, o.updated_at`

func orderDest(o *PhotoOrder, history *[]byte) []any {
	return []any{&o.ID, &o.Code, &o.ShareID, &o.OwnerID, &o.SessionID, &o.IdempotencyKey,
		&o.CustomerName, &o.CustomerPhone, &o.CustomerEmail, &o.CustomerNote, &o.Total, &o.Status,
		&o.Paid, &o.PaidAt, &o.PaidAmount, history, &o.CreatedAt, &o.UpdatedAt}
}

func scanOrder(row interface{ Scan(...any) error }) (PhotoOrder, error) {
	var o PhotoOrder
	var hist []byte
	if err := row.Scan(orderDest(&o, &hist)...); err != nil {
		return PhotoOrder{}, err
	}
	o.CreatedAt, o.UpdatedAt = o.CreatedAt.UTC(), o.UpdatedAt.UTC()
	if o.PaidAt != nil {
		t := o.PaidAt.UTC()
		o.PaidAt = &t
	}
	if len(hist) > 0 {
		if err := json.Unmarshal(hist, &o.History); err != nil {
			return PhotoOrder{}, fmt.Errorf("đọc lịch sử đơn: %w", err)
		}
	}
	if o.History == nil {
		o.History = []OrderHistoryEntry{}
	}
	return o, nil
}

type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func loadOrderItems(ctx context.Context, q rowsQuerier, orderID string) ([]PhotoOrderItem, error) {
	rows, err := q.Query(ctx, `
		SELECT id, image_id, filename, kind, size_key, size_label, width_mm, height_mm,
		       quantity, unit_price, line_total
		FROM photo_order_items WHERE order_id = $1 ORDER BY position`, orderID)
	if err != nil {
		return nil, fmt.Errorf("đọc dòng đơn: %w", err)
	}
	defer rows.Close()
	out := []PhotoOrderItem{}
	for rows.Next() {
		var it PhotoOrderItem
		if err := rows.Scan(&it.ID, &it.ImageID, &it.Filename, &it.Kind, &it.SizeKey, &it.SizeLabel,
			&it.WidthMM, &it.HeightMM, &it.Quantity, &it.UnitPrice, &it.LineTotal); err != nil {
			return nil, fmt.Errorf("đọc dòng đơn: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func attachOrderItemsPG(ctx context.Context, q rowsQuerier, list []PhotoOrder) ([]PhotoOrder, error) {
	for i := range list {
		items, err := loadOrderItems(ctx, q, list[i].ID)
		if err != nil {
			return nil, err
		}
		list[i].Items = items
	}
	return list, nil
}

func (r *PGRepo) OrderSettings(ctx context.Context, ownerID string) (OrderSettings, error) {
	if !validID(ownerID) {
		return OrderSettings{}, ErrNotFound
	}
	var s OrderSettings
	var sizes []byte
	err := r.pool.QueryRow(ctx, `
		SELECT enabled, sizes, digital_price, bank_bin, bank_account, bank_account_name, message, updated_at
		FROM photo_order_settings WHERE user_id = $1`, ownerID).
		Scan(&s.Enabled, &sizes, &s.DigitalPrice, &s.BankBIN, &s.BankAccount, &s.BankAccountName, &s.Message, &s.UpdatedAt)
	if err != nil {
		return OrderSettings{}, pgErr(err, "đọc cấu hình bán hàng")
	}
	s.UpdatedAt = s.UpdatedAt.UTC()
	if len(sizes) > 0 {
		if err := json.Unmarshal(sizes, &s.Sizes); err != nil {
			return OrderSettings{}, fmt.Errorf("đọc bảng giá: %w", err)
		}
	}
	if s.Sizes == nil {
		s.Sizes = []PrintSize{}
	}
	return s, nil
}

func (r *PGRepo) PutOrderSettings(ctx context.Context, ownerID string, s OrderSettings) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	raw, err := json.Marshal(s.Sizes)
	if err != nil {
		return fmt.Errorf("mã hoá bảng giá: %w", err)
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO photo_order_settings (user_id, enabled, sizes, digital_price, bank_bin, bank_account,
		                                  bank_account_name, message, updated_at)
		VALUES ($1, $2, $3::jsonb, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (user_id) DO UPDATE SET
			enabled = EXCLUDED.enabled, sizes = EXCLUDED.sizes, digital_price = EXCLUDED.digital_price,
			bank_bin = EXCLUDED.bank_bin, bank_account = EXCLUDED.bank_account,
			bank_account_name = EXCLUDED.bank_account_name, message = EXCLUDED.message,
			updated_at = EXCLUDED.updated_at`,
		ownerID, s.Enabled, raw, s.DigitalPrice, s.BankBIN, s.BankAccount, s.BankAccountName, s.Message, s.UpdatedAt); err != nil {
		return fmt.Errorf("lưu cấu hình bán hàng: %w", err)
	}
	return nil
}

func insertOrderItemsPG(ctx context.Context, tx pgx.Tx, orderID string, items []PhotoOrderItem) error {
	for i, it := range items {
		if _, err := tx.Exec(ctx, `
			INSERT INTO photo_order_items (id, order_id, position, image_id, filename, kind, size_key, size_label,
			                               width_mm, height_mm, quantity, unit_price, line_total)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			it.ID, orderID, i, it.ImageID, it.Filename, it.Kind, it.SizeKey, it.SizeLabel,
			it.WidthMM, it.HeightMM, it.Quantity, it.UnitPrice, it.LineTotal); err != nil {
			return fmt.Errorf("lưu dòng đơn: %w", err)
		}
	}
	return nil
}

func (r *PGRepo) CreatePhotoOrder(ctx context.Context, s Share, o *PhotoOrder, maxPerShare int) (bool, error) {
	if !validID(s.ID) || !validID(o.ID) {
		return false, ErrNotFound
	}
	replayed := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var sessionID, ownerID string
		var enabled bool
		err := tx.QueryRow(ctx, `
			SELECT session_id, owner_id, orders_enabled FROM gallery_shares WHERE id = $1 FOR NO KEY UPDATE`, s.ID).
			Scan(&sessionID, &ownerID, &enabled)
		if err != nil {
			return pgErr(err, "khoá link")
		}
		if !enabled {
			return ErrNotFound
		}
		o.ShareID, o.OwnerID, o.SessionID = s.ID, ownerID, sessionID
		if o.IdempotencyKey != "" {
			old, err := scanOrder(tx.QueryRow(ctx, `
				SELECT `+orderCols+` FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
				WHERE o.share_id = $1 AND o.idempotency_key = $2`, s.ID, o.IdempotencyKey))
			if err == nil {
				items, err := loadOrderItems(ctx, tx, old.ID)
				if err != nil {
					return err
				}
				old.Items = items
				*o = old
				replayed = true
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM photo_orders WHERE share_id = $1`, s.ID).Scan(&n); err != nil {
			return fmt.Errorf("đếm đơn: %w", err)
		}
		if n >= maxPerShare {
			return ErrLimit
		}
		hist, err := json.Marshal(o.History)
		if err != nil {
			return fmt.Errorf("mã hoá lịch sử đơn: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO photo_orders (id, code, share_id, idempotency_key, customer_name, customer_phone,
			                          customer_email, customer_note, total, status, paid, paid_at, history, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::jsonb, $14, $15)`,
			o.ID, o.Code, s.ID, o.IdempotencyKey, o.CustomerName, o.CustomerPhone, o.CustomerEmail, o.CustomerNote,
			o.Total, string(o.Status), o.Paid, o.PaidAt, hist, o.CreatedAt, o.UpdatedAt); err != nil {
			var pgErrObj *pgconn.PgError
			if errors.As(err, &pgErrObj) && pgErrObj.Code == "23505" {
				// Mã đơn trùng ngẫu nhiên (rất hiếm) — tầng trên thử lại với mã mới.
				return errOrderCodeClash
			}
			return fmt.Errorf("lưu đơn: %w", err)
		}
		if err := insertOrderItemsPG(ctx, tx, o.ID, o.Items); err != nil {
			return err
		}
		return events.Notify(ctx, tx, events.Event{Kind: events.KindOrder, SessionID: sessionID, ShareID: s.ID})
	})
	if err != nil {
		return false, err
	}
	return replayed, nil
}

func (r *PGRepo) PhotoOrderByCode(ctx context.Context, share Share, code string) (PhotoOrder, error) {
	if !validID(share.ID) || !orderCodeRe.MatchString(code) {
		return PhotoOrder{}, ErrNotFound
	}
	o, err := scanOrder(r.pool.QueryRow(ctx, `
		SELECT `+orderCols+` FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
		WHERE o.share_id = $1 AND o.code = $2`, share.ID, code))
	if err != nil {
		return PhotoOrder{}, pgErr(err, "đọc đơn theo mã")
	}
	items, err := loadOrderItems(ctx, r.pool, o.ID)
	if err != nil {
		return PhotoOrder{}, err
	}
	o.Items = items
	return o, nil
}

func (r *PGRepo) PhotoOrder(ctx context.Context, ownerID, shareID, orderID string) (PhotoOrder, error) {
	if !validID(ownerID) || !validID(shareID) || !validID(orderID) {
		return PhotoOrder{}, ErrNotFound
	}
	o, err := scanOrder(r.pool.QueryRow(ctx, `
		SELECT `+orderCols+` FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
		WHERE o.id = $1 AND o.share_id = $2 AND s.owner_id = $3`, orderID, shareID, ownerID))
	if err != nil {
		return PhotoOrder{}, pgErr(err, "đọc đơn")
	}
	items, err := loadOrderItems(ctx, r.pool, o.ID)
	if err != nil {
		return PhotoOrder{}, err
	}
	o.Items = items
	return o, nil
}

func (r *PGRepo) PhotoOrdersOfShare(ctx context.Context, ownerID, shareID string) ([]PhotoOrder, error) {
	if !validID(ownerID) || !validID(shareID) {
		return nil, ErrNotFound
	}
	var one int
	if err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM gallery_shares WHERE id = $1 AND owner_id = $2`, shareID, ownerID).Scan(&one); err != nil {
		return nil, pgErr(err, "đọc link")
	}
	return r.ordersQuery(ctx, `
		SELECT `+orderCols+` FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
		WHERE o.share_id = $1 ORDER BY o.created_at DESC, o.id DESC`, shareID)
}

func (r *PGRepo) PhotoOrdersOfSession(ctx context.Context, ownerID, sessionID string) ([]PhotoOrder, error) {
	if !validID(ownerID) || !validID(sessionID) {
		return nil, ErrNotFound
	}
	var one int
	if err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM sessions WHERE id = $1 AND user_id = $2`, sessionID, ownerID).Scan(&one); err != nil {
		return nil, pgErr(err, "đọc buổi chụp")
	}
	return r.ordersQuery(ctx, `
		SELECT `+orderCols+` FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
		WHERE s.session_id = $1 AND s.owner_id = $2 ORDER BY o.created_at DESC, o.id DESC`, sessionID, ownerID)
}

func (r *PGRepo) ordersQuery(ctx context.Context, sql string, args ...any) ([]PhotoOrder, error) {
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("liệt kê đơn: %w", err)
	}
	list, err := collect(rows, "liệt kê đơn", func(v *PhotoOrder) error {
		o, err := scanOrder(rows)
		if err != nil {
			return err
		}
		*v = o
		return nil
	})
	if err != nil {
		return nil, err
	}
	return attachOrderItemsPG(ctx, r.pool, list)
}

func (r *PGRepo) SetPhotoOrderStatus(ctx context.Context, ownerID, shareID, orderID string, to OrderStatus, at time.Time) (PhotoOrder, error) {
	if !validID(ownerID) || !validID(shareID) || !validID(orderID) {
		return PhotoOrder{}, ErrNotFound
	}
	var out PhotoOrder
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var cur OrderStatus
		var histRaw []byte
		err := tx.QueryRow(ctx, `
			SELECT o.status, o.history FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
			WHERE o.id = $1 AND o.share_id = $2 AND s.owner_id = $3 FOR UPDATE OF o`, orderID, shareID, ownerID).
			Scan(&cur, &histRaw)
		if err != nil {
			return pgErr(err, "đọc đơn")
		}
		if cur == to {
			out, err = loadFullOrderPG(ctx, tx, ownerID, shareID, orderID)
			return err
		}
		if !canTransition(cur, to) {
			return ErrOrderState
		}
		var hist []OrderHistoryEntry
		if len(histRaw) > 0 {
			if err := json.Unmarshal(histRaw, &hist); err != nil {
				return fmt.Errorf("đọc lịch sử đơn: %w", err)
			}
		}
		hist = append(hist, OrderHistoryEntry{Status: to, At: at})
		raw, err := json.Marshal(hist)
		if err != nil {
			return fmt.Errorf("mã hoá lịch sử đơn: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE photo_orders SET status = $2, history = $3::jsonb, updated_at = $4 WHERE id = $1`,
			orderID, string(to), raw, at); err != nil {
			return fmt.Errorf("cập nhật trạng thái đơn: %w", err)
		}
		out, err = loadFullOrderPG(ctx, tx, ownerID, shareID, orderID)
		return err
	})
	if err != nil {
		return PhotoOrder{}, err
	}
	return out, nil
}

func (r *PGRepo) SetPhotoOrderPaid(ctx context.Context, ownerID, shareID, orderID string, paid bool, at time.Time) (PhotoOrder, error) {
	if !validID(ownerID) || !validID(shareID) || !validID(orderID) {
		return PhotoOrder{}, ErrNotFound
	}
	var out PhotoOrder
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var cur bool
		err := tx.QueryRow(ctx, `
			SELECT o.paid FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
			WHERE o.id = $1 AND o.share_id = $2 AND s.owner_id = $3 FOR UPDATE OF o`, orderID, shareID, ownerID).
			Scan(&cur)
		if err != nil {
			return pgErr(err, "đọc đơn")
		}
		if cur != paid {
			var err error
			if paid {
				_, err = tx.Exec(ctx, `
					UPDATE photo_orders SET paid = true, paid_at = COALESCE(paid_at, $2), updated_at = $2 WHERE id = $1`,
					orderID, at)
			} else {
				// Bỏ xác nhận thủ công thì gỡ luôn giao dịch đối soát đã gắn, nếu không
				// giao dịch vẫn báo "đã khớp" trong khi đơn chưa nhận tiền.
				_, err = tx.Exec(ctx, `
					UPDATE photo_orders SET paid = false, paid_at = NULL, paid_amount = NULL, updated_at = $2 WHERE id = $1`, orderID, at)
				if err == nil {
					_, err = tx.Exec(ctx, `
						UPDATE photo_payments SET match_status = 'unmatched', order_id = NULL, match_method = '', matched_at = NULL
						WHERE order_id = $1 AND owner_id = $2`, orderID, ownerID)
				}
			}
			if err != nil {
				return fmt.Errorf("cập nhật thanh toán đơn: %w", err)
			}
		}
		out, err = loadFullOrderPG(ctx, tx, ownerID, shareID, orderID)
		return err
	})
	if err != nil {
		return PhotoOrder{}, err
	}
	return out, nil
}

func loadFullOrderPG(ctx context.Context, q rowsQuerier, ownerID, shareID, orderID string) (PhotoOrder, error) {
	o, err := scanOrder(q.QueryRow(ctx, `
		SELECT `+orderCols+` FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
		WHERE o.id = $1 AND o.share_id = $2 AND s.owner_id = $3`, orderID, shareID, ownerID))
	if err != nil {
		return PhotoOrder{}, pgErr(err, "đọc đơn")
	}
	items, err := loadOrderItems(ctx, q, o.ID)
	if err != nil {
		return PhotoOrder{}, err
	}
	o.Items = items
	return o, nil
}
