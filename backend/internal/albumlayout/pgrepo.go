package albumlayout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/ids"
)

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// PGRepo đặt việc dàn trang vào bảng jobs (kind album_layout, image_id NULL).
// Không có migration vì bảng đã cho phép session_id có, image_id trống.
type PGRepo struct{ pool *pgxpool.Pool }

func NewPGRepo(pool *pgxpool.Pool) *PGRepo { return &PGRepo{pool: pool} }

const jobColumns = `j.id::text, j.kind, j.status, s.user_id::text, s.name,
	j.session_id::text, j.payload, j.result, COALESCE(j.error, ''), j.attempts, j.created_at`

func scanJob(row pgx.Row) (Job, error) {
	var (
		j               Job
		payload, result []byte
	)
	if err := row.Scan(&j.ID, &j.Kind, &j.Status, &j.UserID, &j.SessionName,
		&j.SessionID, &payload, &result, &j.Error, &j.Attempts, &j.CreatedAt); err != nil {
		return Job{}, err
	}
	j.Result = result
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &j.Payload); err != nil {
			return Job{}, fmt.Errorf("giải mã payload của %s: %w", j.ID, err)
		}
	}
	return j, nil
}

func (p *PGRepo) Enqueue(ctx context.Context, j Job) (string, error) {
	raw, err := json.Marshal(j.Payload)
	if err != nil {
		return "", fmt.Errorf("mã hoá payload: %w", err)
	}
	id := ids.New()
	_, err = p.pool.Exec(ctx, `
		INSERT INTO jobs (id, kind, status, session_id, payload)
		VALUES ($1, $2, 'queued', $3, $4::jsonb)`, id, Kind, j.SessionID, string(raw))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("xếp hàng dàn trang: %w", err)
	}
	return id, nil
}

func (p *PGRepo) Get(ctx context.Context, userID, id string) (Job, error) {
	if !uuidRe.MatchString(id) {
		return Job{}, ErrNotFound
	}
	j, err := scanJob(p.pool.QueryRow(ctx, `
		SELECT `+jobColumns+`
		FROM jobs j JOIN sessions s ON s.id = j.session_id
		WHERE j.id = $1 AND j.kind = $2 AND s.user_id::text = $3`, id, Kind, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("đọc việc dàn trang: %w", err)
	}
	return j, nil
}

func (p *PGRepo) Claim(ctx context.Context) (Job, bool, error) {
	j, err := scanJob(p.pool.QueryRow(ctx, `
		WITH next AS (
			SELECT j.id
			FROM jobs j JOIN sessions s ON s.id = j.session_id
			WHERE j.kind = $1 AND j.status = 'queued' AND j.run_after <= now()
			ORDER BY j.created_at, j.id
			LIMIT 1
			FOR UPDATE OF j SKIP LOCKED
		)
		UPDATE jobs j
		SET status = 'running', attempts = j.attempts + 1, updated_at = now()
		FROM next, sessions s
		WHERE j.id = next.id AND s.id = j.session_id
		RETURNING `+jobColumns, Kind))
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, fmt.Errorf("lấy việc dàn trang: %w", err)
	}
	return j, true, nil
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func heldOn(ctx context.Context, db execer, j Job, set string, args ...any) error {
	tag, err := db.Exec(ctx, `UPDATE jobs SET updated_at = now()`+set+`
		WHERE id = $1 AND attempts = $2 AND status = 'running'`,
		append([]any{j.ID, j.Attempts}, args...)...)
	if err != nil {
		return fmt.Errorf("cập nhật việc dàn trang: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLostClaim
	}
	return nil
}

func (p *PGRepo) Heartbeat(ctx context.Context, j Job) error {
	return heldOn(ctx, p.pool, j, "")
}

func (p *PGRepo) finish(ctx context.Context, j Job, set string, args ...any) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := heldOn(ctx, tx, j, set, args...); err != nil {
			return err
		}
		return events.Notify(ctx, tx, events.Event{Kind: events.KindJob, SessionID: j.SessionID})
	})
}

func (p *PGRepo) Complete(ctx context.Context, j Job, result json.RawMessage) error {
	return p.finish(ctx, j, `, status = 'done', result = $3::jsonb, error = NULL`, string(result))
}

func (p *PGRepo) Fail(ctx context.Context, j Job, message string) error {
	return p.finish(ctx, j, `, status = 'failed', error = $3`, message)
}

func (p *PGRepo) Retry(ctx context.Context, j Job, delay time.Duration) error {
	return heldOn(ctx, p.pool, j, `, status = 'queued', run_after = now() + $3::float8 * interval '1 second'`,
		delay.Seconds())
}

func (p *PGRepo) Release(ctx context.Context, j Job) error {
	return heldOn(ctx, p.pool, j, `, status = 'queued', run_after = now(), attempts = attempts - 1`)
}

func (p *PGRepo) RecoverStale(ctx context.Context, olderThan time.Duration, maxAttempts int) (int, error) {
	tag, err := p.pool.Exec(ctx, `
		UPDATE jobs SET
			status = CASE WHEN attempts >= $3 THEN 'failed' ELSE 'queued' END,
			error = CASE WHEN attempts >= $3 THEN $4 ELSE error END,
			run_after = now(), updated_at = now()
		WHERE kind = $1 AND status = 'running'
		  AND updated_at <= now() - $2::float8 * interval '1 second'`,
		Kind, olderThan.Seconds(), maxAttempts, staleMessage)
	if err != nil {
		return 0, fmt.Errorf("thu hồi việc dàn trang bị bỏ rơi: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
