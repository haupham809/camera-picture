package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/clients"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/store"
)

// PGRepo ghi thẳng các bảng của TN-22 và dùng chung bảng clients/sessions của
// TN-06 khi tạo khách + buổi chụp từ yêu cầu, trong một giao dịch.
type PGRepo struct{ pool *pgxpool.Pool }

func NewPGRepo(pool *pgxpool.Pool) *PGRepo { return &PGRepo{pool: pool} }

var _ Repo = (*PGRepo)(nil)

func pgErr(err error, op string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w", op, err)
}

func (r *PGRepo) Settings(ctx context.Context, ownerID string) (BookingSettings, error) {
	if !validID(ownerID) {
		return BookingSettings{}, ErrNotFound
	}
	var s BookingSettings
	err := r.pool.QueryRow(ctx, `
		SELECT bank_bin, bank_account, bank_account_name, message, updated_at
		FROM booking_settings WHERE user_id = $1`, ownerID).
		Scan(&s.BankBIN, &s.BankAccount, &s.BankAccountName, &s.Message, &s.UpdatedAt)
	if err != nil {
		return BookingSettings{}, pgErr(err, "đọc cấu hình đặt lịch")
	}
	s.UpdatedAt = s.UpdatedAt.UTC()
	return s, nil
}

func (r *PGRepo) PutSettings(ctx context.Context, ownerID string, s BookingSettings) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO booking_settings (user_id, bank_bin, bank_account, bank_account_name, message, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id) DO UPDATE SET
			bank_bin = EXCLUDED.bank_bin, bank_account = EXCLUDED.bank_account,
			bank_account_name = EXCLUDED.bank_account_name, message = EXCLUDED.message,
			updated_at = EXCLUDED.updated_at`,
		ownerID, s.BankBIN, s.BankAccount, s.BankAccountName, s.Message, s.UpdatedAt)
	if err != nil {
		return fmt.Errorf("lưu cấu hình đặt lịch: %w", err)
	}
	return nil
}

func (r *PGRepo) Availability(ctx context.Context, ownerID string) (Availability, error) {
	if !validID(ownerID) {
		return Availability{}, ErrNotFound
	}
	var a Availability
	err := r.pool.QueryRow(ctx, `
		SELECT timezone, step_minutes, capacity, hold_hours, days_ahead, slots_enabled, updated_at
		FROM booking_availability WHERE user_id = $1`, ownerID).
		Scan(&a.Timezone, &a.StepMinutes, &a.Capacity, &a.HoldHours, &a.DaysAhead, &a.SlotsEnabled, &a.UpdatedAt)
	if err != nil {
		return Availability{}, pgErr(err, "đọc cấu hình lịch")
	}
	a.UpdatedAt = a.UpdatedAt.UTC()
	a.WorkingHours = []WorkingHour{}
	rows, err := r.pool.Query(ctx, `
		SELECT id, weekday, start_minute, end_minute FROM booking_working_hours
		WHERE user_id = $1 ORDER BY weekday, start_minute, end_minute`, ownerID)
	if err != nil {
		return Availability{}, fmt.Errorf("đọc khoảng làm việc: %w", err)
	}
	for rows.Next() {
		var wh WorkingHour
		if err := rows.Scan(&wh.ID, &wh.Weekday, &wh.StartMinute, &wh.EndMinute); err != nil {
			rows.Close()
			return Availability{}, fmt.Errorf("đọc khoảng làm việc: %w", err)
		}
		a.WorkingHours = append(a.WorkingHours, wh)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return Availability{}, err
	}
	rows.Close()
	a.Blackouts = []Blackout{}
	brows, err := r.pool.Query(ctx, `
		SELECT id, day, start_minute, end_minute, reason, created_at FROM booking_blackouts
		WHERE user_id = $1 ORDER BY day, start_minute NULLS FIRST, end_minute NULLS FIRST, id`, ownerID)
	if err != nil {
		return Availability{}, fmt.Errorf("đọc ngày nghỉ: %w", err)
	}
	defer brows.Close()
	for brows.Next() {
		var b Blackout
		var sm, em *int
		if err := brows.Scan(&b.ID, &b.Date, &sm, &em, &b.Reason, &b.CreatedAt); err != nil {
			return Availability{}, fmt.Errorf("đọc ngày nghỉ: %w", err)
		}
		b.Date = time.Date(b.Date.UTC().Year(), b.Date.UTC().Month(), b.Date.UTC().Day(), 0, 0, 0, 0, time.UTC)
		b.CreatedAt = b.CreatedAt.UTC()
		if sm == nil || em == nil {
			b.WholeDay = true
		} else {
			b.StartMinute, b.EndMinute = *sm, *em
		}
		a.Blackouts = append(a.Blackouts, b)
	}
	return a, brows.Err()
}

func (r *PGRepo) PutAvailability(ctx context.Context, ownerID string, a Availability) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá studio để cấu hình mới không chen giữa lúc đang giữ chỗ.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, ownerID).Scan(&one); err != nil {
			return pgErr(err, "khoá người dùng")
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO booking_availability (user_id, timezone, step_minutes, capacity, hold_hours, days_ahead, slots_enabled, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (user_id) DO UPDATE SET
				timezone = EXCLUDED.timezone, step_minutes = EXCLUDED.step_minutes,
				capacity = EXCLUDED.capacity, hold_hours = EXCLUDED.hold_hours,
				days_ahead = EXCLUDED.days_ahead, slots_enabled = EXCLUDED.slots_enabled,
				updated_at = EXCLUDED.updated_at`,
			ownerID, a.Timezone, a.StepMinutes, a.Capacity, a.HoldHours, a.DaysAhead, a.SlotsEnabled, a.UpdatedAt); err != nil {
			return fmt.Errorf("lưu cấu hình lịch: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM booking_working_hours WHERE user_id = $1`, ownerID); err != nil {
			return fmt.Errorf("xoá khoảng làm việc cũ: %w", err)
		}
		for _, wh := range a.WorkingHours {
			if _, err := tx.Exec(ctx, `
				INSERT INTO booking_working_hours (id, user_id, weekday, start_minute, end_minute)
				VALUES ($1, $2, $3, $4, $5)`, wh.ID, ownerID, wh.Weekday, wh.StartMinute, wh.EndMinute); err != nil {
				return fmt.Errorf("lưu khoảng làm việc: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM booking_blackouts WHERE user_id = $1`, ownerID); err != nil {
			return fmt.Errorf("xoá ngày nghỉ cũ: %w", err)
		}
		for _, b := range a.Blackouts {
			var sm, em *int
			if !b.WholeDay {
				sm, em = &b.StartMinute, &b.EndMinute
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO booking_blackouts (id, user_id, day, start_minute, end_minute, reason, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7)`, b.ID, ownerID, b.Date.UTC(), sm, em, b.Reason, b.CreatedAt); err != nil {
				return fmt.Errorf("lưu ngày nghỉ: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrSlotUnavailable) {
			return err
		}
		return fmt.Errorf("lưu cấu hình lịch: %w", err)
	}
	return nil
}

func (r *PGRepo) SlotBookings(ctx context.Context, ownerID string, from, to, now time.Time) ([]SlotBooking, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	rows, err := r.pool.Query(ctx, `
		SELECT slot_start, slot_end FROM booking_requests
		WHERE user_id = $1 AND slot_start IS NOT NULL AND slot_start < $3 AND slot_end > $2
		  AND (status = 'confirmed' OR (status = 'pending' AND hold_expires_at IS NOT NULL AND hold_expires_at > $4))
		ORDER BY slot_start, id`, ownerID, from, to, now)
	if err != nil {
		return nil, fmt.Errorf("đọc yêu cầu chiếm khung: %w", err)
	}
	defer rows.Close()
	out := []SlotBooking{}
	for rows.Next() {
		var b SlotBooking
		if err := rows.Scan(&b.Start, &b.End); err != nil {
			return nil, fmt.Errorf("đọc yêu cầu chiếm khung: %w", err)
		}
		b.Start, b.End = b.Start.UTC(), b.End.UTC()
		out = append(out, b)
	}
	return out, rows.Err()
}

const packageCols = `id, user_id, name, description, duration_minutes, price_vnd, deposit_vnd, active, position, created_at, updated_at`

func scanPackage(row interface{ Scan(...any) error }) (ServicePackage, error) {
	var p ServicePackage
	if err := row.Scan(&p.ID, &p.OwnerID, &p.Name, &p.Description, &p.DurationMinutes, &p.Price, &p.Deposit,
		&p.Active, &p.Position, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return ServicePackage{}, err
	}
	p.CreatedAt, p.UpdatedAt = p.CreatedAt.UTC(), p.UpdatedAt.UTC()
	return p, nil
}

func (r *PGRepo) Packages(ctx context.Context, ownerID string) ([]ServicePackage, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	rows, err := r.pool.Query(ctx, `SELECT `+packageCols+` FROM booking_packages WHERE user_id = $1 ORDER BY created_at, id`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("liệt kê gói: %w", err)
	}
	defer rows.Close()
	out := []ServicePackage{}
	for rows.Next() {
		p, err := scanPackage(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc gói: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *PGRepo) Package(ctx context.Context, ownerID, packageID string) (ServicePackage, error) {
	if !validID(ownerID) || !validID(packageID) {
		return ServicePackage{}, ErrNotFound
	}
	p, err := scanPackage(r.pool.QueryRow(ctx, `SELECT `+packageCols+` FROM booking_packages WHERE id = $1 AND user_id = $2`, packageID, ownerID))
	if err != nil {
		return ServicePackage{}, pgErr(err, "đọc gói")
	}
	return p, nil
}

func (r *PGRepo) CreatePackage(ctx context.Context, ownerID string, p *ServicePackage) error {
	if !validID(ownerID) || !validID(p.ID) {
		return ErrNotFound
	}
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM booking_packages WHERE user_id = $1`, ownerID).Scan(&n); err != nil {
			return fmt.Errorf("đếm gói: %w", err)
		}
		if n >= maxPackages {
			return ErrLimit
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO booking_packages (id, user_id, name, description, duration_minutes, price_vnd, deposit_vnd, active, position, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			p.ID, ownerID, p.Name, p.Description, p.DurationMinutes, p.Price, p.Deposit, p.Active, n, p.CreatedAt, p.UpdatedAt)
		return err
	})
	if err != nil {
		return fmt.Errorf("tạo gói: %w", err)
	}
	p.OwnerID, p.Position = ownerID, 0
	return nil
}

func (r *PGRepo) UpdatePackage(ctx context.Context, ownerID string, p *ServicePackage) error {
	if !validID(ownerID) || !validID(p.ID) {
		return ErrNotFound
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE booking_packages SET name = $3, description = $4, duration_minutes = $5,
			price_vnd = $6, deposit_vnd = $7, active = $8, updated_at = $9
		WHERE id = $1 AND user_id = $2`,
		p.ID, ownerID, p.Name, p.Description, p.DurationMinutes, p.Price, p.Deposit, p.Active, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("sửa gói: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	p.OwnerID = ownerID
	return nil
}

func (r *PGRepo) DeletePackage(ctx context.Context, ownerID, packageID string) error {
	if !validID(ownerID) || !validID(packageID) {
		return ErrNotFound
	}
	tag, err := r.pool.Exec(ctx, `DELETE FROM booking_packages WHERE id = $1 AND user_id = $2`, packageID, ownerID)
	if err != nil {
		return fmt.Errorf("xoá gói: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

const linkCols = `id, user_id, title, token_hash, enabled, expires_at, revoked_at, created_at, updated_at`

func scanLink(row interface{ Scan(...any) error }) (BookingLink, error) {
	var l BookingLink
	if err := row.Scan(&l.ID, &l.OwnerID, &l.Title, &l.TokenHash, &l.Enabled, &l.ExpiresAt, &l.RevokedAt, &l.CreatedAt, &l.UpdatedAt); err != nil {
		return BookingLink{}, err
	}
	l.ExpiresAt, l.CreatedAt, l.UpdatedAt = l.ExpiresAt.UTC(), l.CreatedAt.UTC(), l.UpdatedAt.UTC()
	if l.RevokedAt != nil {
		t := l.RevokedAt.UTC()
		l.RevokedAt = &t
	}
	return l, nil
}

func (r *PGRepo) Links(ctx context.Context, ownerID string) ([]BookingLink, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	rows, err := r.pool.Query(ctx, `SELECT `+linkCols+` FROM booking_links WHERE user_id = $1 ORDER BY created_at DESC, id DESC`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("liệt kê link: %w", err)
	}
	defer rows.Close()
	out := []BookingLink{}
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc link: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *PGRepo) Link(ctx context.Context, ownerID, linkID string) (BookingLink, error) {
	if !validID(ownerID) || !validID(linkID) {
		return BookingLink{}, ErrNotFound
	}
	l, err := scanLink(r.pool.QueryRow(ctx, `SELECT `+linkCols+` FROM booking_links WHERE id = $1 AND user_id = $2`, linkID, ownerID))
	if err != nil {
		return BookingLink{}, pgErr(err, "đọc link")
	}
	return l, nil
}

func (r *PGRepo) CreateLink(ctx context.Context, ownerID string, l *BookingLink, maxActive int) error {
	if !validID(ownerID) || !validID(l.ID) {
		return ErrNotFound
	}
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá dòng người dùng để hai lượt tạo link song song không cùng vượt trần.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, ownerID).Scan(&one); err != nil {
			return pgErr(err, "khoá người dùng")
		}
		var n int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM booking_links
			WHERE user_id = $1 AND enabled AND revoked_at IS NULL AND expires_at > $2`, ownerID, l.CreatedAt).Scan(&n); err != nil {
			return fmt.Errorf("đếm link: %w", err)
		}
		if n >= maxActive {
			return ErrLimit
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO booking_links (id, user_id, title, token_hash, enabled, expires_at, revoked_at, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, NULL, $7, $8)`,
			l.ID, ownerID, l.Title, l.TokenHash, l.Enabled, l.ExpiresAt, l.CreatedAt, l.UpdatedAt)
		return err
	})
	if err != nil {
		return fmt.Errorf("tạo link: %w", err)
	}
	l.OwnerID = ownerID
	return nil
}

func (r *PGRepo) UpdateLink(ctx context.Context, ownerID, linkID string, title *string, enabled *bool, at time.Time) (BookingLink, error) {
	if !validID(ownerID) || !validID(linkID) {
		return BookingLink{}, ErrNotFound
	}
	l, err := scanLink(r.pool.QueryRow(ctx, `
		UPDATE booking_links SET
			title = COALESCE($3::text, title),
			enabled = COALESCE($4::boolean, enabled),
			updated_at = CASE WHEN (title IS DISTINCT FROM COALESCE($3::text, title)) OR (enabled IS DISTINCT FROM COALESCE($4::boolean, enabled)) THEN $5::timestamptz ELSE updated_at END
		WHERE id = $1 AND user_id = $2
		RETURNING `+linkCols, linkID, ownerID, title, enabled, at))
	if err != nil {
		return BookingLink{}, pgErr(err, "sửa link")
	}
	return l, nil
}

func (r *PGRepo) RevokeLink(ctx context.Context, ownerID, linkID string, at time.Time) error {
	if !validID(ownerID) || !validID(linkID) {
		return ErrNotFound
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE booking_links SET revoked_at = COALESCE(revoked_at, $3),
			updated_at = CASE WHEN revoked_at IS NULL THEN $3 ELSE updated_at END
		WHERE id = $1 AND user_id = $2`, linkID, ownerID, at)
	if err != nil {
		return fmt.Errorf("thu hồi link: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *PGRepo) ActiveLink(ctx context.Context, tokenHash []byte, now time.Time) (BookingLink, error) {
	if len(tokenHash) != 32 {
		return BookingLink{}, ErrNotFound
	}
	l, err := scanLink(r.pool.QueryRow(ctx, `
		SELECT `+linkCols+` FROM booking_links
		WHERE token_hash = $1 AND enabled AND revoked_at IS NULL AND expires_at > $2`, tokenHash, now))
	if err != nil {
		return BookingLink{}, pgErr(err, "đọc link công khai")
	}
	return l, nil
}

const requestCols = `id, code, link_id, user_id, idempotency_key, package_id, package_name, package_description,
	duration_minutes, price_vnd, deposit_vnd, customer_name, customer_phone, customer_email, customer_note,
	desired_date, desired_time, status, deposit_paid, deposit_paid_at, deposit_reference, history,
	client_id, session_id, created_at, updated_at, slot_start, slot_end, slot_timezone, hold_expires_at`

func scanRequest(row interface{ Scan(...any) error }) (BookingRequest, error) {
	var r BookingRequest
	var pkgID, clientID, sessionID *string
	var hist []byte
	if err := row.Scan(&r.ID, &r.Code, &r.LinkID, &r.OwnerID, &r.IdempotencyKey, &pkgID, &r.PackageName, &r.PackageDescription,
		&r.DurationMinutes, &r.Price, &r.Deposit, &r.CustomerName, &r.CustomerPhone, &r.CustomerEmail, &r.CustomerNote,
		&r.DesiredDate, &r.DesiredTime, &r.Status, &r.DepositPaid, &r.DepositPaidAt, &r.DepositReference, &hist,
		&clientID, &sessionID, &r.CreatedAt, &r.UpdatedAt,
		&r.SlotStart, &r.SlotEnd, &r.SlotTimezone, &r.HoldExpiresAt); err != nil {
		return BookingRequest{}, err
	}
	if pkgID != nil {
		r.PackageID = *pkgID
	}
	if clientID != nil {
		r.ClientID = *clientID
	}
	if sessionID != nil {
		r.SessionID = *sessionID
	}
	r.DesiredDate = time.Date(r.DesiredDate.UTC().Year(), r.DesiredDate.UTC().Month(), r.DesiredDate.UTC().Day(), 0, 0, 0, 0, time.UTC)
	r.CreatedAt, r.UpdatedAt = r.CreatedAt.UTC(), r.UpdatedAt.UTC()
	if r.DepositPaidAt != nil {
		t := r.DepositPaidAt.UTC()
		r.DepositPaidAt = &t
	}
	if r.SlotStart != nil {
		t := r.SlotStart.UTC()
		r.SlotStart = &t
	}
	if r.SlotEnd != nil {
		t := r.SlotEnd.UTC()
		r.SlotEnd = &t
	}
	if r.HoldExpiresAt != nil {
		t := r.HoldExpiresAt.UTC()
		r.HoldExpiresAt = &t
	}
	if len(hist) > 0 {
		if err := json.Unmarshal(hist, &r.History); err != nil {
			return BookingRequest{}, fmt.Errorf("đọc lịch sử yêu cầu: %w", err)
		}
	}
	if r.History == nil {
		r.History = []HistoryEntry{}
	}
	return r, nil
}

func nullUUID(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

func (r *PGRepo) CreateRequest(ctx context.Context, link BookingLink, req *BookingRequest, maxTotal, maxOpenPerDay int) (bool, error) {
	if !validID(link.ID) || !validID(req.ID) {
		return false, ErrNotFound
	}
	replayed := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var ownerID string
		var enabled bool
		var revokedAt *time.Time
		var expiresAt time.Time
		err := tx.QueryRow(ctx, `
			SELECT user_id, enabled, revoked_at, expires_at FROM booking_links WHERE id = $1 FOR NO KEY UPDATE`, link.ID).
			Scan(&ownerID, &enabled, &revokedAt, &expiresAt)
		if err != nil {
			return pgErr(err, "khoá link")
		}
		if !enabled || revokedAt != nil || !req.CreatedAt.Before(expiresAt) {
			return ErrNotFound
		}
		req.LinkID, req.OwnerID = link.ID, ownerID
		if req.IdempotencyKey != "" {
			old, err := scanRequest(tx.QueryRow(ctx, `
				SELECT `+requestCols+` FROM booking_requests WHERE link_id = $1 AND idempotency_key = $2`,
				link.ID, req.IdempotencyKey))
			if err == nil {
				*req = old
				replayed = true
				return nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		if req.SlotStart != nil && req.SlotEnd != nil {
			// Khoá dòng studio (không phải chỉ dòng link) để hai link khác nhau của
			// cùng studio cũng xếp hàng khi tranh khung cuối.
			var one int
			if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, ownerID).Scan(&one); err != nil {
				return pgErr(err, "khoá studio")
			}
			var capacity int
			if err := tx.QueryRow(ctx, `SELECT capacity FROM booking_availability WHERE user_id = $1`, ownerID).Scan(&capacity); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrSlotUnavailable
				}
				return fmt.Errorf("đọc sức chứa khung giờ: %w", err)
			}
			var occupied int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM booking_requests
				WHERE user_id = $1 AND slot_start IS NOT NULL AND slot_start < $3 AND slot_end > $2
				  AND (status = 'confirmed' OR (status = 'pending' AND hold_expires_at IS NOT NULL AND hold_expires_at > $4))`,
				ownerID, *req.SlotStart, *req.SlotEnd, req.CreatedAt).Scan(&occupied); err != nil {
				return fmt.Errorf("đếm yêu cầu chiếm khung: %w", err)
			}
			if occupied >= capacity {
				return ErrSlotFull
			}
		}
		var total, openToday int
		if err := tx.QueryRow(ctx, `
			SELECT count(*),
			       count(*) FILTER (WHERE status IN ('pending','confirmed')
			         AND (created_at AT TIME ZONE 'UTC')::date = ($2::timestamptz AT TIME ZONE 'UTC')::date)
			FROM booking_requests WHERE link_id = $1`, link.ID, req.CreatedAt).Scan(&total, &openToday); err != nil {
			return fmt.Errorf("đếm yêu cầu: %w", err)
		}
		if total >= maxTotal || openToday >= maxOpenPerDay {
			return ErrLimit
		}
		hist, err := json.Marshal(req.History)
		if err != nil {
			return fmt.Errorf("mã hoá lịch sử yêu cầu: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO booking_requests (id, code, link_id, user_id, idempotency_key, package_id, package_name,
				package_description, duration_minutes, price_vnd, deposit_vnd, customer_name, customer_phone,
				customer_email, customer_note, desired_date, desired_time, status, deposit_paid, deposit_paid_at,
				deposit_reference, history, client_id, session_id, created_at, updated_at,
				slot_start, slot_end, slot_timezone, hold_expires_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, false, NULL, '', $19::jsonb, NULL, NULL, $20, $21, $22, $23, $24, $25)`,
			req.ID, req.Code, link.ID, ownerID, req.IdempotencyKey, nullUUID(req.PackageID), req.PackageName,
			req.PackageDescription, req.DurationMinutes, req.Price, req.Deposit, req.CustomerName, req.CustomerPhone,
			req.CustomerEmail, req.CustomerNote, req.DesiredDate, req.DesiredTime, string(req.Status), hist,
			req.CreatedAt, req.UpdatedAt, req.SlotStart, req.SlotEnd, req.SlotTimezone, req.HoldExpiresAt); err != nil {
			var pgErrObj *pgconn.PgError
			if errors.As(err, &pgErrObj) && pgErrObj.Code == "23505" {
				return errCodeClash
			}
			return fmt.Errorf("lưu yêu cầu: %w", err)
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return replayed, nil
}

func (r *PGRepo) RequestByCode(ctx context.Context, linkID, code string) (BookingRequest, error) {
	if !validID(linkID) || !bookingCodeRe.MatchString(code) {
		return BookingRequest{}, ErrNotFound
	}
	req, err := scanRequest(r.pool.QueryRow(ctx, `
		SELECT `+requestCols+` FROM booking_requests WHERE link_id = $1 AND code = $2`, linkID, code))
	if err != nil {
		return BookingRequest{}, pgErr(err, "đọc yêu cầu theo mã")
	}
	return req, nil
}

func (r *PGRepo) RequestByKey(ctx context.Context, linkID, key string) (BookingRequest, error) {
	if !validID(linkID) || key == "" {
		return BookingRequest{}, ErrNotFound
	}
	req, err := scanRequest(r.pool.QueryRow(ctx, `
		SELECT `+requestCols+` FROM booking_requests WHERE link_id = $1 AND idempotency_key = $2`, linkID, key))
	if err != nil {
		return BookingRequest{}, pgErr(err, "đọc yêu cầu theo khoá")
	}
	return req, nil
}

func (r *PGRepo) Requests(ctx context.Context, ownerID, linkID, clientID, sessionID string) ([]BookingRequest, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	if linkID != "" {
		var one int
		if err := r.pool.QueryRow(ctx, `SELECT 1 FROM booking_links WHERE id = $1 AND user_id = $2`, linkID, ownerID).Scan(&one); err != nil {
			return nil, pgErr(err, "đọc link")
		}
	}
	if (clientID != "" && !validID(clientID)) || (sessionID != "" && !validID(sessionID)) {
		return nil, ErrNotFound
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+requestCols+` FROM booking_requests
		WHERE user_id = $1
		  AND ($2::text = '' OR link_id::text = $2::text)
		  AND ($3::text = '' OR client_id::text = $3::text)
		  AND ($4::text = '' OR session_id::text = $4::text)
		ORDER BY created_at DESC, id DESC`, ownerID, linkID, clientID, sessionID)
	if err != nil {
		return nil, fmt.Errorf("liệt kê yêu cầu: %w", err)
	}
	defer rows.Close()
	out := []BookingRequest{}
	for rows.Next() {
		req, err := scanRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc yêu cầu: %w", err)
		}
		out = append(out, req)
	}
	return out, rows.Err()
}

func (r *PGRepo) Request(ctx context.Context, ownerID, requestID string) (BookingRequest, error) {
	if !validID(ownerID) || !validID(requestID) {
		return BookingRequest{}, ErrNotFound
	}
	req, err := scanRequest(r.pool.QueryRow(ctx, `
		SELECT `+requestCols+` FROM booking_requests WHERE id = $1 AND user_id = $2`, requestID, ownerID))
	if err != nil {
		return BookingRequest{}, pgErr(err, "đọc yêu cầu")
	}
	return req, nil
}

func loadRequestTx(ctx context.Context, tx pgx.Tx, ownerID, requestID string) (BookingRequest, error) {
	req, err := scanRequest(tx.QueryRow(ctx, `
		SELECT `+requestCols+` FROM booking_requests WHERE id = $1 AND user_id = $2`, requestID, ownerID))
	if err != nil {
		return BookingRequest{}, pgErr(err, "đọc yêu cầu")
	}
	return req, nil
}

func (r *PGRepo) SetRequestStatus(ctx context.Context, ownerID, requestID string, to RequestStatus, at time.Time) (BookingRequest, error) {
	if !validID(ownerID) || !validID(requestID) {
		return BookingRequest{}, ErrNotFound
	}
	var out BookingRequest
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var cur RequestStatus
		var histRaw []byte
		var slotStart, slotEnd *time.Time
		err := tx.QueryRow(ctx, `
			SELECT status, history, slot_start, slot_end FROM booking_requests WHERE id = $1 AND user_id = $2 FOR UPDATE`, requestID, ownerID).
			Scan(&cur, &histRaw, &slotStart, &slotEnd)
		if err != nil {
			return pgErr(err, "đọc yêu cầu")
		}
		if cur == to {
			out, err = loadRequestTx(ctx, tx, ownerID, requestID)
			return err
		}
		if !canTransition(cur, to) {
			return ErrState
		}
		// Xác nhận yêu cầu chờ đã hết hạn giữ chỗ có thể trùng khung người khác vừa
		// đặt: kiểm lại sức chứa trong cùng giao dịch trước khi giữ chỗ vĩnh viễn.
		if cur == StatusPending && to == StatusConfirmed && slotStart != nil && slotEnd != nil {
			var one int
			if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, ownerID).Scan(&one); err != nil {
				return pgErr(err, "khoá studio")
			}
			var capacity int
			if err := tx.QueryRow(ctx, `SELECT capacity FROM booking_availability WHERE user_id = $1`, ownerID).Scan(&capacity); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrSlotUnavailable
				}
				return fmt.Errorf("đọc sức chứa khung giờ: %w", err)
			}
			var occupied int
			if err := tx.QueryRow(ctx, `
				SELECT count(*) FROM booking_requests
				WHERE user_id = $1 AND id <> $2 AND slot_start IS NOT NULL AND slot_start < $3 AND slot_end > $4
				  AND (status = 'confirmed' OR (status = 'pending' AND hold_expires_at IS NOT NULL AND hold_expires_at > $5))`,
				ownerID, requestID, *slotEnd, *slotStart, at).Scan(&occupied); err != nil {
				return fmt.Errorf("đếm yêu cầu chiếm khung: %w", err)
			}
			if occupied >= capacity {
				return ErrSlotFull
			}
		}
		var hist []HistoryEntry
		if len(histRaw) > 0 {
			if err := json.Unmarshal(histRaw, &hist); err != nil {
				return fmt.Errorf("đọc lịch sử yêu cầu: %w", err)
			}
		}
		hist = append(hist, HistoryEntry{Status: to, At: at})
		raw, err := json.Marshal(hist)
		if err != nil {
			return fmt.Errorf("mã hoá lịch sử yêu cầu: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE booking_requests SET status = $2, history = $3::jsonb, updated_at = $4 WHERE id = $1`,
			requestID, string(to), raw, at); err != nil {
			return fmt.Errorf("cập nhật trạng thái yêu cầu: %w", err)
		}
		out, err = loadRequestTx(ctx, tx, ownerID, requestID)
		return err
	})
	if err != nil {
		return BookingRequest{}, err
	}
	return out, nil
}

func (r *PGRepo) SetRequestDeposit(ctx context.Context, ownerID, requestID string, paid bool, reference string, at time.Time) (BookingRequest, error) {
	if !validID(ownerID) || !validID(requestID) {
		return BookingRequest{}, ErrNotFound
	}
	var out BookingRequest
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var curPaid bool
		var curRef string
		err := tx.QueryRow(ctx, `
			SELECT deposit_paid, deposit_reference FROM booking_requests WHERE id = $1 AND user_id = $2 FOR UPDATE`, requestID, ownerID).
			Scan(&curPaid, &curRef)
		if err != nil {
			return pgErr(err, "đọc yêu cầu")
		}
		switch {
		case curPaid != paid && paid:
			_, err = tx.Exec(ctx, `
				UPDATE booking_requests SET deposit_paid = true, deposit_paid_at = COALESCE(deposit_paid_at, $2),
					deposit_reference = $3, updated_at = $2 WHERE id = $1`, requestID, at, reference)
		case curPaid != paid && !paid:
			_, err = tx.Exec(ctx, `
				UPDATE booking_requests SET deposit_paid = false, deposit_paid_at = NULL,
					deposit_reference = '', updated_at = $2 WHERE id = $1`, requestID, at)
		case paid && reference != "" && reference != curRef:
			_, err = tx.Exec(ctx, `
				UPDATE booking_requests SET deposit_reference = $2, updated_at = $3 WHERE id = $1`, requestID, reference, at)
		}
		if err != nil {
			return fmt.Errorf("cập nhật cọc: %w", err)
		}
		out, err = loadRequestTx(ctx, tx, ownerID, requestID)
		return err
	})
	if err != nil {
		return BookingRequest{}, err
	}
	return out, nil
}

func (r *PGRepo) ConvertRequest(ctx context.Context, ownerID, requestID, sessionName string, at time.Time) (BookingRequest, store.Client, store.Session, bool, error) {
	if !validID(ownerID) || !validID(requestID) {
		return BookingRequest{}, store.Client{}, store.Session{}, false, ErrNotFound
	}
	var req BookingRequest
	var cl store.Client
	var se store.Session
	created := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		cur, err := loadRequestTxForUpdate(ctx, tx, ownerID, requestID)
		if err != nil {
			return err
		}
		req = cur
		if cur.ClientID != "" {
			if err := tx.QueryRow(ctx, `
				SELECT id, user_id, name, phone, email, note, created_at, updated_at
				FROM clients WHERE id = $1 AND user_id = $2`, cur.ClientID, ownerID).
				Scan(&cl.ID, &cl.UserID, &cl.Name, &cl.Phone, &cl.Email, &cl.Note, &cl.CreatedAt, &cl.UpdatedAt); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("đọc khách: %w", err)
			}
		}
		if cur.SessionID != "" {
			var clientName, clientID *string
			if err := tx.QueryRow(ctx, `
				SELECT id, user_id, name, client_name, client_id, started_at, revision
				FROM sessions WHERE id = $1 AND user_id = $2`, cur.SessionID, ownerID).
				Scan(&se.ID, &se.UserID, &se.Name, &clientName, &clientID, &se.StartedAt, &se.Revision); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("đọc buổi chụp: %w", err)
			}
			if clientName != nil {
				se.ClientName = *clientName
			}
			if clientID != nil {
				se.ClientID = *clientID
			}
		}
		if cur.ClientID != "" || cur.SessionID != "" {
			return nil
		}
		if cur.Status == StatusCancelled {
			return ErrState
		}
		in, err := clients.Normalize(cur.CustomerName, cur.CustomerPhone, cur.CustomerEmail, cur.CustomerNote)
		if err != nil {
			return ErrInvalid
		}
		cl = store.Client{
			ID: ids.New(), UserID: ownerID, Name: in.Name, Phone: in.Phone, Email: in.Email, Note: in.Note,
			CreatedAt: at, UpdatedAt: at,
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO clients (id, user_id, name, phone, email, note, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			cl.ID, ownerID, cl.Name, cl.Phone, cl.Email, cl.Note, at, at); err != nil {
			return fmt.Errorf("tạo khách: %w", err)
		}
		se = store.Session{
			ID: ids.New(), UserID: ownerID, Name: sessionName, ClientName: cl.Name, ClientID: cl.ID,
			StartedAt: cur.DesiredStart(), Revision: 0,
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO sessions (id, user_id, name, client_name, client_id, started_at, revision)
			VALUES ($1, $2, $3, $4, $5, $6, 0)`,
			se.ID, ownerID, se.Name, se.ClientName, se.ClientID, se.StartedAt); err != nil {
			return fmt.Errorf("tạo buổi chụp: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE booking_requests SET client_id = $2, session_id = $3, updated_at = $4
			WHERE id = $1 AND user_id = $5`, requestID, cl.ID, se.ID, at, ownerID); err != nil {
			return fmt.Errorf("nối yêu cầu với khách và buổi chụp: %w", err)
		}
		req, err = loadRequestTx(ctx, tx, ownerID, requestID)
		if err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return BookingRequest{}, store.Client{}, store.Session{}, false, err
	}
	return req, cl, se, created, nil
}

func loadRequestTxForUpdate(ctx context.Context, tx pgx.Tx, ownerID, requestID string) (BookingRequest, error) {
	req, err := scanRequest(tx.QueryRow(ctx, `
		SELECT `+requestCols+` FROM booking_requests WHERE id = $1 AND user_id = $2 FOR UPDATE`, requestID, ownerID))
	if err != nil {
		return BookingRequest{}, pgErr(err, "khoá yêu cầu")
	}
	return req, nil
}
