package pg

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/audit"
)

// AuditRepo là bản Postgres của audit.Repo.
type AuditRepo struct {
	pool *pgxpool.Pool
}

func NewAuditRepo(pool *pgxpool.Pool) *AuditRepo {
	return &AuditRepo{pool: pool}
}

func (r *AuditRepo) Add(ctx context.Context, ev audit.Event) error {
	if ev.ID == "" {
		return fmt.Errorf("ghi nhật ký hoạt động: thiếu id")
	}
	meta := ev.Metadata
	if len(meta) == 0 {
		meta = map[string]string{}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("mã hoá metadata nhật ký: %w", err)
	}
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO audit_events (id, user_id, action, target_kind, target_id, metadata, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		ev.ID, ev.UserID, string(ev.Action), ev.TargetKind, ev.TargetID,
		raw, ev.CreatedAt.UTC()); err != nil {
		return fmt.Errorf("ghi nhật ký hoạt động: %w", err)
	}
	return nil
}

// List phân trang theo khoá (created_at, id): so sánh cả bộ hai cột một lần để
// Postgres dùng được chỉ mục và hai hoạt động trùng giờ không bị lặp hay bỏ sót.
func (r *AuditRepo) List(ctx context.Context, userID string, limit int, before *audit.Cursor) ([]audit.Event, error) {
	var at *time.Time
	var id *string
	if before != nil {
		t := before.CreatedAt.UTC()
		at, id = &t, &before.ID
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, action, target_kind, target_id, metadata, created_at
		FROM audit_events
		WHERE user_id = $1
		  AND ($2::timestamptz IS NULL OR (created_at, id) < ($2::timestamptz, $3::uuid))
		ORDER BY created_at DESC, id DESC
		LIMIT $4`,
		userID, at, id, audit.ClampLimit(limit))
	if err != nil {
		if isInvalidUUID(err) {
			return nil, audit.ErrInvalidCursor
		}
		return nil, fmt.Errorf("liệt kê nhật ký hoạt động: %w", err)
	}
	defer rows.Close()

	out := []audit.Event{}
	for rows.Next() {
		var ev audit.Event
		var action string
		var raw []byte
		if err := rows.Scan(&ev.ID, &ev.UserID, &action, &ev.TargetKind, &ev.TargetID, &raw, &ev.CreatedAt); err != nil {
			return nil, fmt.Errorf("đọc dòng nhật ký: %w", err)
		}
		ev.Action = audit.Action(action)
		ev.CreatedAt = ev.CreatedAt.UTC()
		if len(raw) > 0 {
			var meta map[string]string
			if err := json.Unmarshal(raw, &meta); err != nil {
				return nil, fmt.Errorf("giải mã metadata nhật ký: %w", err)
			}
			if len(meta) > 0 {
				ev.Metadata = meta
			}
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		if isInvalidUUID(err) {
			return nil, audit.ErrInvalidCursor
		}
		return nil, fmt.Errorf("liệt kê nhật ký hoạt động: %w", err)
	}
	return out, nil
}

var _ audit.Repo = (*AuditRepo)(nil)
