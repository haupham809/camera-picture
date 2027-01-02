package gallery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/ids"
)

type pgPaymentLookup struct {
	tx      pgx.Tx
	ownerID string
	lock    bool
}

func (l *pgPaymentLookup) externalSources(ctx context.Context, externalID string) ([]PaymentSource, error) {
	rows, err := l.tx.Query(ctx, `SELECT source FROM photo_payments WHERE owner_id = $1 AND external_id = $2`, l.ownerID, externalID)
	if err != nil {
		return nil, fmt.Errorf("đọc giao dịch trùng: %w", err)
	}
	defer rows.Close()
	var out []PaymentSource
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, fmt.Errorf("đọc giao dịch trùng: %w", err)
		}
		out = append(out, PaymentSource(s))
	}
	return out, rows.Err()
}

func (l *pgPaymentLookup) fingerprintExists(ctx context.Context, amount int64, at time.Time, content string) (bool, error) {
	var exists bool
	err := l.tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM photo_payments
		WHERE owner_id = $1 AND amount = $2 AND occurred_at = $3 AND content = $4)`,
		l.ownerID, amount, at.UTC().Truncate(time.Microsecond), content).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("kiểm giao dịch trùng: %w", err)
	}
	return exists, nil
}

func (l *pgPaymentLookup) orderByCode(ctx context.Context, code string) (paymentOrderInfo, bool, error) {
	q := `SELECT o.id, o.code, o.share_id, o.total, o.status, o.paid
		FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
		WHERE o.code = $1 AND s.owner_id = $2`
	if l.lock {
		// Khoá đơn để hai lượt đối soát đồng thời không cùng đánh dấu một đơn.
		q += ` FOR UPDATE OF o`
	}
	var o paymentOrderInfo
	if err := l.tx.QueryRow(ctx, q, code, l.ownerID).Scan(&o.OrderID, &o.Code, &o.ShareID, &o.Total, &o.Status, &o.Paid); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return paymentOrderInfo{}, false, nil
		}
		return paymentOrderInfo{}, false, fmt.Errorf("đọc đơn theo mã: %w", err)
	}
	return o, true, nil
}

func (r *PGRepo) ReconcilePayments(ctx context.Context, ownerID string, source PaymentSource, rows []PaymentRowInput, apply bool, now time.Time) (PaymentReconcileResult, error) {
	if !validID(ownerID) {
		return PaymentReconcileResult{}, ErrNotFound
	}
	if source != PaymentSourceCSV && source != PaymentSourceWebhook {
		return PaymentReconcileResult{}, ErrInvalid
	}
	res := PaymentReconcileResult{Rows: make([]PaymentResultRow, 0, len(rows))}
	opts := pgx.TxOptions{}
	if !apply {
		opts.AccessMode = pgx.ReadOnly
	}
	err := pgx.BeginTxFunc(ctx, r.pool, opts, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1`, ownerID).Scan(&one); err != nil {
			return pgErr(err, "đọc người dùng")
		}
		look := &pgPaymentLookup{tx: tx, ownerID: ownerID, lock: apply}
		seenExternal := map[string]bool{}
		seenFP := map[string]bool{}
		claimed := map[string]bool{}
		for _, row := range rows {
			plan, err := planPaymentRow(ctx, look, source, row, seenExternal, seenFP, claimed)
			if err != nil {
				return err
			}
			seenExternal[row.ExternalID] = true
			seenFP[paymentFingerprint(row.Amount, row.OccurredAt, row.Content)] = true
			out := paymentResultFromPlan(row, plan)
			if apply && plan.Insert {
				id := ids.New()
				var orderID any
				var method string
				var matchedAt *time.Time
				if plan.StoreStatus == PaymentMatched {
					orderID = plan.OrderID
					method = "auto"
					t := now
					matchedAt = &t
				}
				tag, err := tx.Exec(ctx, `
					INSERT INTO photo_payments (id, owner_id, source, external_id, amount, content, occurred_at,
					                            match_status, order_id, match_method, matched_at, created_at)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
					ON CONFLICT (owner_id, source, external_id) DO NOTHING`,
					id, ownerID, string(source), row.ExternalID, row.Amount, row.Content,
					row.OccurredAt.UTC().Truncate(time.Microsecond), string(plan.StoreStatus),
					orderID, method, matchedAt, now)
				if err != nil {
					return fmt.Errorf("lưu giao dịch: %w", err)
				}
				if tag.RowsAffected() == 0 {
					// Một tiến trình khác vừa nhập cùng mã giao dịch: coi như đã nhập.
					out.Status, out.Reason = PaymentOutcomeDuplicate, reasonAlreadyImported
					out.OrderID, out.OrderCode, out.ShareID, out.OrderTotal, out.Message = "", "", "", 0, ""
					out.WouldImport = false
					if plan.StoreStatus == PaymentMatched {
						delete(claimed, plan.OrderID)
					}
					res.Rows = append(res.Rows, out)
					continue
				}
				out.PaymentID, out.Inserted, out.WouldImport = id, true, true
				res.Imported++
				if plan.StoreStatus == PaymentMatched {
					if err := markOrderPaidPG(ctx, tx, plan.OrderID, row.Amount, now); err != nil {
						return err
					}
				}
			}
			res.Rows = append(res.Rows, out)
		}
		return nil
	})
	if err != nil {
		return PaymentReconcileResult{}, err
	}
	return res, nil
}

// markOrderPaidPG đánh dấu đơn nhận tiền từ đối soát và chuyển pending → confirmed
// đúng luồng trạng thái TN-18, ghi số tiền thực nhận.
func markOrderPaidPG(ctx context.Context, tx pgx.Tx, orderID string, received int64, now time.Time) error {
	var status OrderStatus
	var rawHist []byte
	if err := tx.QueryRow(ctx, `SELECT status, history FROM photo_orders WHERE id = $1 FOR UPDATE`, orderID).
		Scan(&status, &rawHist); err != nil {
		return fmt.Errorf("đọc đơn cần khớp: %w", err)
	}
	hist := []OrderHistoryEntry{}
	if len(rawHist) > 0 {
		if err := json.Unmarshal(rawHist, &hist); err != nil {
			return fmt.Errorf("đọc lịch sử đơn: %w", err)
		}
	}
	if hist == nil {
		hist = []OrderHistoryEntry{}
	}
	if status == OrderPending {
		status = OrderConfirmed
		hist = append(hist, OrderHistoryEntry{Status: OrderConfirmed, At: now})
	}
	raw, err := json.Marshal(hist)
	if err != nil {
		return fmt.Errorf("mã hoá lịch sử đơn: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE photo_orders SET paid = true, paid_at = COALESCE(paid_at, $2), paid_amount = $3,
			status = $4, history = $5::jsonb, updated_at = $2
		WHERE id = $1`, orderID, now, received, string(status), raw); err != nil {
		return fmt.Errorf("cập nhật đơn đã nhận tiền: %w", err)
	}
	return nil
}

const paymentCols = `p.id, p.owner_id, p.source, p.external_id, p.amount, p.content, p.occurred_at,
	p.match_status, COALESCE(p.order_id::text, ''), COALESCE(o.code, ''), p.match_method, p.matched_at, p.created_at`

func scanPayment(row interface{ Scan(...any) error }) (PaymentTransaction, error) {
	var p PaymentTransaction
	if err := row.Scan(&p.ID, &p.OwnerID, &p.Source, &p.ExternalID, &p.Amount, &p.Content, &p.OccurredAt,
		&p.MatchStatus, &p.OrderID, &p.OrderCode, &p.MatchMethod, &p.MatchedAt, &p.CreatedAt); err != nil {
		return PaymentTransaction{}, err
	}
	p.OccurredAt, p.CreatedAt = p.OccurredAt.UTC(), p.CreatedAt.UTC()
	if p.MatchedAt != nil {
		t := p.MatchedAt.UTC()
		p.MatchedAt = &t
	}
	return p, nil
}

func (r *PGRepo) PaymentTransactions(ctx context.Context, ownerID string, filter PaymentFilter, limit int) ([]PaymentTransaction, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	if limit <= 0 {
		limit = defaultPaymentList
	}
	if limit > maxPaymentListLimit {
		limit = maxPaymentListLimit
	}
	where := `p.owner_id = $1`
	switch filter {
	case PaymentFilterAll:
	case PaymentFilterUnmatched:
		where += ` AND p.match_status IN ('unmatched', 'ambiguous', 'underpaid')`
	case PaymentFilterMatched:
		where += ` AND p.match_status = 'matched'`
	case PaymentFilterDuplicate:
		where += ` AND p.match_status = 'duplicate'`
	default:
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+paymentCols+` FROM photo_payments p LEFT JOIN photo_orders o ON o.id = p.order_id
		WHERE `+where+` ORDER BY p.occurred_at DESC, p.id DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, fmt.Errorf("liệt kê giao dịch: %w", err)
	}
	defer rows.Close()
	out := []PaymentTransaction{}
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc giao dịch: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *PGRepo) MatchPaymentManual(ctx context.Context, ownerID, paymentID, orderID string, now time.Time) (PaymentTransaction, PhotoOrder, error) {
	if !validID(ownerID) || !validID(paymentID) || !validID(orderID) {
		return PaymentTransaction{}, PhotoOrder{}, ErrNotFound
	}
	var pay PaymentTransaction
	var order PhotoOrder
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		err = tx.QueryRow(ctx, `
			SELECT p.id, p.owner_id, p.source, p.external_id, p.amount, p.content, p.occurred_at,
			       p.match_status, COALESCE(p.order_id::text, ''), p.match_method, p.matched_at, p.created_at
			FROM photo_payments p WHERE p.id = $1 AND p.owner_id = $2 FOR UPDATE`, paymentID, ownerID).
			Scan(&pay.ID, &pay.OwnerID, &pay.Source, &pay.ExternalID, &pay.Amount, &pay.Content, &pay.OccurredAt,
				&pay.MatchStatus, &pay.OrderID, &pay.MatchMethod, &pay.MatchedAt, &pay.CreatedAt)
		if err != nil {
			return pgErr(err, "đọc giao dịch")
		}
		var shareID string
		var status OrderStatus
		var paid bool
		var histRaw []byte
		err = tx.QueryRow(ctx, `
			SELECT o.id, o.code, o.share_id, s.owner_id, s.session_id, o.idempotency_key,
			       o.customer_name, o.customer_phone, o.customer_email, o.customer_note, o.total,
			       o.status, o.paid, o.paid_at, o.paid_amount, o.history, o.created_at, o.updated_at
			FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
			WHERE o.id = $1 AND s.owner_id = $2 FOR UPDATE OF o`, orderID, ownerID).Scan(
			&order.ID, &order.Code, &shareID, &order.OwnerID, &order.SessionID, &order.IdempotencyKey,
			&order.CustomerName, &order.CustomerPhone, &order.CustomerEmail, &order.CustomerNote, &order.Total,
			&status, &paid, &order.PaidAt, &order.PaidAmount, &histRaw, &order.CreatedAt, &order.UpdatedAt)
		if err != nil {
			return pgErr(err, "đọc đơn")
		}
		order.ShareID, order.Status, order.Paid = shareID, status, paid
		if pay.MatchStatus == PaymentMatched || pay.MatchStatus == PaymentDuplicate {
			return ErrPaymentState
		}
		if !orderAwaitingPayment(order) {
			return ErrPaymentState
		}
		var linked bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM photo_payments WHERE order_id = $1)`, orderID).Scan(&linked); err != nil {
			return fmt.Errorf("kiểm giao dịch của đơn: %w", err)
		}
		if linked {
			return ErrPaymentState
		}
		if _, err := tx.Exec(ctx, `
			UPDATE photo_payments SET match_status = 'matched', order_id = $2, match_method = 'manual', matched_at = $3
			WHERE id = $1 AND owner_id = $4`, paymentID, orderID, now, ownerID); err != nil {
			if isUniqueViolation(err) {
				return ErrPaymentState
			}
			return fmt.Errorf("gắn giao dịch: %w", err)
		}
		if err := markOrderPaidPG(ctx, tx, orderID, pay.Amount, now); err != nil {
			return err
		}
		pay.MatchStatus, pay.OrderID, pay.OrderCode, pay.MatchMethod = PaymentMatched, order.ID, order.Code, "manual"
		t := now
		pay.MatchedAt = &t
		order, err = loadFullOrderPG(ctx, tx, ownerID, shareID, order.ID)
		return err
	})
	if err != nil {
		return PaymentTransaction{}, PhotoOrder{}, err
	}
	pay.CreatedAt = pay.CreatedAt.UTC()
	pay.OccurredAt = pay.OccurredAt.UTC()
	return pay, order, nil
}

func (r *PGRepo) PhotoOrdersAwaitingPayment(ctx context.Context, ownerID string, limit int) ([]PhotoOrder, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	if limit <= 0 || limit > maxAwaitingPaymentList {
		limit = maxAwaitingPaymentList
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+orderCols+` FROM photo_orders o JOIN gallery_shares s ON s.id = o.share_id
		WHERE s.owner_id = $1 AND o.paid = false AND o.status IN ('pending', 'confirmed', 'preparing')
		ORDER BY o.created_at DESC, o.id DESC LIMIT $2`, ownerID, limit)
	if err != nil {
		return nil, fmt.Errorf("liệt kê đơn chờ thanh toán: %w", err)
	}
	defer rows.Close()
	out := []PhotoOrder{}
	for rows.Next() {
		var o PhotoOrder
		var hist []byte
		if err := rows.Scan(orderDest(&o, &hist)...); err != nil {
			return nil, fmt.Errorf("đọc đơn chờ thanh toán: %w", err)
		}
		o.CreatedAt, o.UpdatedAt = o.CreatedAt.UTC(), o.UpdatedAt.UTC()
		if o.PaidAt != nil {
			t := o.PaidAt.UTC()
			o.PaidAt = &t
		}
		if len(hist) > 0 {
			if err := json.Unmarshal(hist, &o.History); err != nil {
				return nil, fmt.Errorf("đọc lịch sử đơn: %w", err)
			}
		}
		if o.History == nil {
			o.History = []OrderHistoryEntry{}
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func isUniqueViolation(err error) bool {
	// pgconn.PgError mã 23505; không import riêng vì pgconn đã có ở tệp đơn hàng.
	var pgErrObj interface{ SQLState() string }
	if errors.As(err, &pgErrObj) {
		return pgErrObj.SQLState() == "23505"
	}
	return false
}
