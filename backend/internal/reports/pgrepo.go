package reports

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PGRepo tổng hợp báo cáo ngay trong Postgres bằng vài truy vấn aggregate cố
// định (không kéo từng dòng về Go, không N+1 dù studio có bao nhiêu đơn).
// Dùng các chỉ mục sẵn có: gallery_shares(owner_id), photo_order_items(order_id),
// photo_payments(owner_id), booking_requests(user_id).
type PGRepo struct {
	pool *pgxpool.Pool
}

func NewPGRepo(pool *pgxpool.Pool) *PGRepo { return &PGRepo{pool: pool} }

func (r *PGRepo) StudioReport(ctx context.Context, ownerID string, q Query) (Report, error) {
	if !validUUID(ownerID) {
		return Report{}, ErrNotFound
	}
	from, to := q.From.UTC(), q.To.UTC()
	rep := Report{From: from, To: to, GroupBy: q.GroupBy}

	if err := r.ordersSummary(ctx, ownerID, from, to, &rep); err != nil {
		return Report{}, err
	}
	if err := r.series(ctx, ownerID, from, to, q.GroupBy, &rep); err != nil {
		return Report{}, err
	}
	if err := r.items(ctx, ownerID, from, to, &rep); err != nil {
		return Report{}, err
	}
	if err := r.bookings(ctx, ownerID, from, to, &rep); err != nil {
		return Report{}, err
	}
	if err := r.packages(ctx, ownerID, from, to, &rep); err != nil {
		return Report{}, err
	}
	finishReport(&rep)
	return rep, nil
}

// ordersSummary: doanh thu đã thu (paid_at trong kỳ), đơn tạo mới (created_at
// trong kỳ) và công nợ của đơn còn mở. Đơn huỷ bị loại khỏi mọi số liệu. Tiền
// đã thu lấy từ chính đơn (PAID_AMOUNT khi đối soát đã ghi, ngược lại là TOTAL)
// nên mỗi đơn chỉ được đếm đúng một lần; giao dịch trùng/chưa khớp không vào.
func (r *PGRepo) ordersSummary(ctx context.Context, ownerID string, from, to any, rep *Report) error {
	var revenue, newValue, due int64
	var revenueOrders, newOrders, unpaid, notPaid, partial int64
	err := r.pool.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN o.paid AND o.paid_at >= $2 AND o.paid_at < $3
				THEN COALESCE(o.paid_amount, o.total) END), 0)::bigint,
			COUNT(*) FILTER (WHERE o.paid AND o.paid_at >= $2 AND o.paid_at < $3)::bigint,
			COUNT(*) FILTER (WHERE o.created_at >= $2 AND o.created_at < $3)::bigint,
			COALESCE(SUM(CASE WHEN o.created_at >= $2 AND o.created_at < $3 THEN o.total END), 0)::bigint,
			COUNT(*) FILTER (WHERE o.created_at >= $2 AND o.created_at < $3
				AND o.status IN ('pending', 'confirmed', 'preparing')
				AND (NOT o.paid OR COALESCE(o.paid_amount, o.total) < o.total))::bigint,
			COUNT(*) FILTER (WHERE o.created_at >= $2 AND o.created_at < $3
				AND o.status IN ('pending', 'confirmed', 'preparing') AND NOT o.paid)::bigint,
			COUNT(*) FILTER (WHERE o.created_at >= $2 AND o.created_at < $3
				AND o.status IN ('pending', 'confirmed', 'preparing') AND o.paid
				AND COALESCE(o.paid_amount, o.total) < o.total)::bigint,
			COALESCE(SUM(CASE WHEN o.created_at >= $2 AND o.created_at < $3
				AND o.status IN ('pending', 'confirmed', 'preparing')
				THEN GREATEST(o.total - CASE WHEN o.paid THEN COALESCE(o.paid_amount, o.total) ELSE 0 END, 0)
				END), 0)::bigint
		FROM photo_orders o
		JOIN gallery_shares s ON s.id = o.share_id
		WHERE s.owner_id = $1 AND o.status <> 'cancelled'
			AND ((o.created_at >= $2 AND o.created_at < $3) OR (o.paid_at >= $2 AND o.paid_at < $3))`,
		ownerID, from, to).Scan(&revenue, &revenueOrders, &newOrders, &newValue, &unpaid, &notPaid, &partial, &due)
	if err != nil {
		return fmt.Errorf("tổng hợp đơn cho báo cáo: %w", err)
	}
	rep.Summary.RevenueReceived, rep.Summary.RevenueOrders = revenue, int(revenueOrders)
	rep.Summary.NewOrders, rep.Summary.NewOrderValue = int(newOrders), newValue
	rep.Summary.UnpaidOrders, rep.Summary.UnpaidNotPaid, rep.Summary.UnpaidPartial = int(unpaid), int(notPaid), int(partial)
	rep.Summary.AmountDue = due
	return nil
}

// series gom doanh thu, đơn tạo mới và cọc đã nhận theo ngày/tháng UTC trong
// một truy vấn UNION ALL; bucket rỗng được finishReport điền sau.
func (r *PGRepo) series(ctx context.Context, ownerID string, from, to any, group string, rep *Report) error {
	// to_char dùng mẫu của Postgres, không phải layout thời gian của Go.
	layout := "YYYY-MM-DD"
	if group == GroupMonth {
		layout = "YYYY-MM"
	}
	rows, err := r.pool.Query(ctx, `
		WITH ev AS (
			SELECT date_trunc($4, o.paid_at AT TIME ZONE 'UTC') AS b,
			       COALESCE(o.paid_amount, o.total)::bigint AS revenue, 1::bigint AS revenue_orders,
			       0::bigint AS new_orders, 0::bigint AS new_value, 0::bigint AS deposits, 0::bigint AS deposit_count
			FROM photo_orders o
			JOIN gallery_shares s ON s.id = o.share_id
			WHERE s.owner_id = $1 AND o.status <> 'cancelled' AND o.paid
				AND o.paid_at >= $2 AND o.paid_at < $3
			UNION ALL
			SELECT date_trunc($4, o.created_at AT TIME ZONE 'UTC') AS b,
			       0, 0, 1, o.total::bigint, 0, 0
			FROM photo_orders o
			JOIN gallery_shares s ON s.id = o.share_id
			WHERE s.owner_id = $1 AND o.status <> 'cancelled'
				AND o.created_at >= $2 AND o.created_at < $3
			UNION ALL
			SELECT date_trunc($4, r.deposit_paid_at AT TIME ZONE 'UTC') AS b,
			       0, 0, 0, 0, r.deposit_vnd::bigint, 1
			FROM booking_requests r
			WHERE r.user_id = $1 AND r.status <> 'cancelled' AND r.deposit_paid
				AND r.deposit_paid_at >= $2 AND r.deposit_paid_at < $3
		)
		SELECT to_char(b, $5) AS bucket,
		       COALESCE(SUM(revenue), 0)::bigint, COALESCE(SUM(revenue_orders), 0)::bigint,
		       COALESCE(SUM(new_orders), 0)::bigint, COALESCE(SUM(new_value), 0)::bigint,
		       COALESCE(SUM(deposits), 0)::bigint, COALESCE(SUM(deposit_count), 0)::bigint
		FROM ev GROUP BY b ORDER BY b`,
		ownerID, from, to, group, layout)
	if err != nil {
		return fmt.Errorf("tổng hợp theo kỳ cho báo cáo: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var b Bucket
		var revenueOrders, newOrders, depositCount int64
		if err := rows.Scan(&b.Bucket, &b.Revenue, &revenueOrders, &newOrders, &b.NewOrderValue, &b.Deposits, &depositCount); err != nil {
			return fmt.Errorf("đọc kỳ báo cáo: %w", err)
		}
		b.RevenueOrders, b.NewOrders, b.DepositCount = int(revenueOrders), int(newOrders), int(depositCount)
		rep.Series = append(rep.Series, b)
	}
	return rows.Err()
}

// items gom dòng đơn của các đơn tạo trong kỳ (không huỷ) theo loại và cỡ in
// đã chụp lúc đặt; phần theo dịch vụ cộng dồn từ cùng kết quả trong Go để
// không phải chạy thêm truy vấn.
func (r *PGRepo) items(ctx context.Context, ownerID string, from, to any, rep *Report) error {
	rows, err := r.pool.Query(ctx, `
		SELECT i.kind, i.size_key, i.size_label, i.width_mm, i.height_mm,
		       COALESCE(SUM(i.quantity), 0)::bigint, COALESCE(SUM(i.line_total), 0)::bigint
		FROM photo_order_items i
		JOIN photo_orders o ON o.id = i.order_id
		JOIN gallery_shares s ON s.id = o.share_id
		WHERE s.owner_id = $1 AND o.status <> 'cancelled'
			AND o.created_at >= $2 AND o.created_at < $3
		GROUP BY i.kind, i.size_key, i.size_label, i.width_mm, i.height_mm`,
		ownerID, from, to)
	if err != nil {
		return fmt.Errorf("tổng hợp dòng đơn cho báo cáo: %w", err)
	}
	defer rows.Close()
	services := map[string]*ServiceRow{}
	for rows.Next() {
		var kind, sizeKey, sizeLabel string
		var widthMM, heightMM int
		var qty, amount int64
		if err := rows.Scan(&kind, &sizeKey, &sizeLabel, &widthMM, &heightMM, &qty, &amount); err != nil {
			return fmt.Errorf("đọc dòng đơn tổng hợp: %w", err)
		}
		svc := services[kind]
		if svc == nil {
			svc = &ServiceRow{Kind: kind}
			services[kind] = svc
		}
		svc.Quantity += int(qty)
		svc.Amount += amount
		if kind == "print" {
			rep.BySize = append(rep.BySize, SizeRow{
				Key: sizeKey, Label: sizeLabel, WidthMM: widthMM, HeightMM: heightMM,
				Quantity: int(qty), Amount: amount,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, v := range services {
		rep.ByService = append(rep.ByService, *v)
	}
	return nil
}

// bookings đếm yêu cầu theo trạng thái (tạo trong kỳ), cọc đã nhận
// (deposit_paid_at trong kỳ, không huỷ) và giá trị dự kiến còn lại của yêu cầu
// còn mở tạo trong kỳ.
func (r *PGRepo) bookings(ctx context.Context, ownerID string, from, to any, rep *Report) error {
	var total, pending, confirmed, completed, cancelled, depCount int64
	var depAmount, expected int64
	err := r.pool.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE r.created_at >= $2 AND r.created_at < $3)::bigint,
			COUNT(*) FILTER (WHERE r.created_at >= $2 AND r.created_at < $3 AND r.status = 'pending')::bigint,
			COUNT(*) FILTER (WHERE r.created_at >= $2 AND r.created_at < $3 AND r.status = 'confirmed')::bigint,
			COUNT(*) FILTER (WHERE r.created_at >= $2 AND r.created_at < $3 AND r.status = 'completed')::bigint,
			COUNT(*) FILTER (WHERE r.created_at >= $2 AND r.created_at < $3 AND r.status = 'cancelled')::bigint,
			COUNT(*) FILTER (WHERE r.status <> 'cancelled' AND r.deposit_paid
				AND r.deposit_paid_at >= $2 AND r.deposit_paid_at < $3)::bigint,
			COALESCE(SUM(CASE WHEN r.status <> 'cancelled' AND r.deposit_paid
				AND r.deposit_paid_at >= $2 AND r.deposit_paid_at < $3 THEN r.deposit_vnd END), 0)::bigint,
			COALESCE(SUM(CASE WHEN r.created_at >= $2 AND r.created_at < $3
				AND r.status IN ('pending', 'confirmed')
				THEN GREATEST(r.price_vnd - CASE WHEN r.deposit_paid THEN r.deposit_vnd ELSE 0 END, 0)
				END), 0)::bigint
		FROM booking_requests r
		WHERE r.user_id = $1
			AND ((r.created_at >= $2 AND r.created_at < $3)
				OR (r.deposit_paid AND r.deposit_paid_at >= $2 AND r.deposit_paid_at < $3))`,
		ownerID, from, to).Scan(&total, &pending, &confirmed, &completed, &cancelled, &depCount, &depAmount, &expected)
	if err != nil {
		return fmt.Errorf("tổng hợp đặt lịch cho báo cáo: %w", err)
	}
	rep.Bookings.ByStatus = BookingStatusCounts{
		Pending: int(pending), Confirmed: int(confirmed), Completed: int(completed),
		Cancelled: int(cancelled), Total: int(total),
	}
	rep.Bookings.Deposits = DepositStats{Count: int(depCount), Amount: depAmount}
	rep.Bookings.ExpectedRemaining = expected
	return nil
}

// packages gom yêu cầu đặt lịch theo tên gói đã chụp trong yêu cầu (snapshot),
// bỏ yêu cầu đã huỷ.
func (r *PGRepo) packages(ctx context.Context, ownerID string, from, to any, rep *Report) error {
	rows, err := r.pool.Query(ctx, `
		SELECT r.package_name, COUNT(*)::bigint, COALESCE(SUM(r.price_vnd), 0)::bigint
		FROM booking_requests r
		WHERE r.user_id = $1 AND r.status <> 'cancelled'
			AND r.created_at >= $2 AND r.created_at < $3
		GROUP BY r.package_name`, ownerID, from, to)
	if err != nil {
		return fmt.Errorf("tổng hợp gói cho báo cáo: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var p PackageRow
		var n int64
		if err := rows.Scan(&p.Name, &n, &p.Value); err != nil {
			return fmt.Errorf("đọc gói tổng hợp: %w", err)
		}
		p.Requests = int(n)
		rep.ByPackage = append(rep.ByPackage, p)
	}
	return rows.Err()
}
