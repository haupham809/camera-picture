package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/ids"
)

// PGRepo là hàng đợi trên bảng jobs.
//
// Mọi mốc thời gian lấy từ now() của Postgres chứ không phải đồng hồ của server:
// nhiều server lệch giờ nhau sẽ tưởng việc của nhau đã bị bỏ rơi và giành lại.
type PGRepo struct{ pool *pgxpool.Pool }

func NewPGRepo(pool *pgxpool.Pool) *PGRepo { return &PGRepo{pool: pool} }

func (p *PGRepo) Enqueue(ctx context.Context, jobs []Job) ([]string, error) {
	if len(jobs) == 0 {
		return []string{}, nil
	}
	var newIDs, sessions, images, payloads []string
	for _, j := range jobs {
		raw, err := json.Marshal(j.Payload)
		if err != nil {
			return nil, fmt.Errorf("mã hoá payload: %w", err)
		}
		newIDs = append(newIDs, ids.New())
		sessions = append(sessions, j.SessionID)
		images = append(images, j.ImageID)
		payloads = append(payloads, string(raw))
	}
	// Một câu lệnh cho cả lô: hàng nghìn ảnh mà mỗi ảnh một lượt đi về thì request
	// kéo dài hàng chục giây, và hỏng giữa chừng sẽ để lại nửa lô.
	rows, err := p.pool.Query(ctx, `
		WITH input AS (
			SELECT * FROM unnest($1::uuid[], $2::uuid[], $3::uuid[], $4::text[])
				WITH ORDINALITY AS t(id, session_id, image_id, payload, ord)
		), latest AS (
			SELECT DISTINCT ON (j.image_id) j.image_id, j.id, j.status, j.payload
			FROM jobs j
			WHERE j.kind = $5 AND j.status IN ('queued', 'running')
			  AND j.image_id = ANY($3::uuid[])
			ORDER BY j.image_id, j.created_at DESC, j.id DESC
		), same AS (
			SELECT i.id AS new_id, l.id
			FROM input i JOIN latest l ON l.image_id = i.image_id
			WHERE l.status = 'queued' AND l.payload = i.payload::jsonb
		), ins AS (
			INSERT INTO jobs (id, kind, status, session_id, image_id, payload)
			SELECT i.id, $5, 'queued', i.session_id, i.image_id, i.payload::jsonb
			FROM input i
			WHERE NOT EXISTS (SELECT 1 FROM same WHERE same.new_id = i.id)
		)
		SELECT COALESCE(same.id, i.id)::text
		FROM input i LEFT JOIN same ON same.new_id = i.id
		ORDER BY i.ord`,
		newIDs, sessions, images, payloads, Kind)
	if err != nil {
		return nil, fmt.Errorf("xếp hàng: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("xếp hàng: %w", err)
	}
	return out, nil
}

const jobColumns = `j.id::text, j.kind, j.status, s.user_id::text, j.session_id::text,
	COALESCE(j.image_id::text, ''), j.payload, j.result, COALESCE(j.error, ''), j.attempts, j.created_at`

func scanJob(row pgx.Row) (Job, error) {
	var (
		j               Job
		payload, result []byte
	)
	err := row.Scan(&j.ID, &j.Kind, &j.Status, &j.UserID, &j.SessionID,
		&j.ImageID, &payload, &result, &j.Error, &j.Attempts, &j.CreatedAt)
	if err != nil {
		return Job{}, err
	}
	j.Result = result
	// Bảng jobs dùng chung nhiều loại việc; payload của loại khác không phải của ta.
	if j.Kind == Kind {
		if err := json.Unmarshal(payload, &j.Payload); err != nil {
			return Job{}, fmt.Errorf("giải mã payload của %s: %w", j.ID, err)
		}
	}
	return j, nil
}

func (p *PGRepo) Get(ctx context.Context, userID, id string) (Job, error) {
	if !validID(id) {
		return Job{}, ErrNotFound
	}
	j, err := scanJob(p.pool.QueryRow(ctx, `
		SELECT `+jobColumns+`
		FROM jobs j JOIN sessions s ON s.id = j.session_id
		WHERE j.id = $1 AND s.user_id::text = $2`, id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("đọc việc: %w", err)
	}
	return j, nil
}

func (p *PGRepo) RunJobs(ctx context.Context, userID, runID string) ([]Job, error) {
	out := []Job{}
	if !validID(runID) {
		return out, nil
	}
	rows, err := p.pool.Query(ctx, `
		SELECT `+jobColumns+`
		FROM jobs j JOIN sessions s ON s.id = j.session_id
		WHERE j.kind = $1 AND j.payload->>'runId' = $2 AND s.user_id::text = $3
		ORDER BY j.created_at, j.id`, Kind, runID, userID)
	if err != nil {
		return nil, fmt.Errorf("đọc việc của lượt xuất: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("đọc việc của lượt xuất: %w", err)
		}
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("đọc việc của lượt xuất: %w", err)
	}
	return out, nil
}

func (p *PGRepo) Claim(ctx context.Context) (Job, bool, error) {
	// SKIP LOCKED để nhiều worker, nhiều server cùng lấy việc mà không chờ nhau và
	// không lấy trùng. NOT EXISTS giữ thứ tự trong cùng một ảnh.
	j, err := scanJob(p.pool.QueryRow(ctx, `
		WITH next AS (
			SELECT j.id
			FROM jobs j JOIN sessions s ON s.id = j.session_id
			WHERE j.kind = $1 AND j.status = 'queued' AND j.run_after <= now()
			  AND NOT EXISTS (
				SELECT 1 FROM jobs o
				WHERE o.image_id = j.image_id AND o.kind = j.kind
				  AND o.status IN ('queued', 'running')
				  AND (o.created_at, o.id) < (j.created_at, j.id))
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
		return Job{}, false, fmt.Errorf("lấy việc: %w", err)
	}
	return j, true, nil
}

// held cập nhật việc nếu vé của người gọi còn khớp.
func (p *PGRepo) held(ctx context.Context, j Job, set string, args ...any) error {
	return heldOn(ctx, p.pool, j, set, args...)
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func heldOn(ctx context.Context, db execer, j Job, set string, args ...any) error {
	tag, err := db.Exec(ctx, `UPDATE jobs SET updated_at = now()`+set+`
		WHERE id = $1 AND attempts = $2 AND status = 'running'`,
		append([]any{j.ID, j.Attempts}, args...)...)
	if err != nil {
		return fmt.Errorf("cập nhật việc: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrLostClaim
	}
	return nil
}

// finish là held cho hai kết cục cuối cùng, kèm lời nhắc cho app đang mở buổi chụp.
func (p *PGRepo) finish(ctx context.Context, j Job, set string, args ...any) error {
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if err := heldOn(ctx, tx, j, set, args...); err != nil {
			return err
		}
		return events.Notify(ctx, tx, events.Event{Kind: events.KindJob, SessionID: j.SessionID})
	})
}

func (p *PGRepo) Heartbeat(ctx context.Context, j Job) error { return p.held(ctx, j, "") }

func (p *PGRepo) Complete(ctx context.Context, j Job, result json.RawMessage) error {
	return p.finish(ctx, j, `, status = 'done', result = $3::jsonb, error = NULL`, string(result))
}

func (p *PGRepo) Fail(ctx context.Context, j Job, message string) error {
	return p.finish(ctx, j, `, status = 'failed', error = $3`, message)
}

func (p *PGRepo) Retry(ctx context.Context, j Job, delay time.Duration) error {
	return p.held(ctx, j, `, status = 'queued', run_after = now() + $3::float8 * interval '1 second'`,
		delay.Seconds())
}

func (p *PGRepo) Release(ctx context.Context, j Job) error {
	return p.held(ctx, j, `, status = 'queued', run_after = now(), attempts = attempts - 1`)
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
		return 0, fmt.Errorf("thu hồi việc bị bỏ rơi: %w", err)
	}
	return int(tag.RowsAffected()), nil
}
