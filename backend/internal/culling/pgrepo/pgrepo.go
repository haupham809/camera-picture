// Package pgrepo là bản Postgres của culling.Repo và culling.Source.
package pgrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/culling"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
)

// kind phân biệt với các loại kết quả khác trong ai_results.
const kind = "culling"

type Repo struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Repo { return &Repo{pool} }

func (r *Repo) Enqueue(ctx context.Context, tasks []culling.Task, now time.Time) (int, error) {
	n := len(tasks)
	rowIDs, imageIDs := make([]string, n), make([]string, n)
	users, keys, prints := make([]string, n), make([]string, n), make([]string, n)
	for i, t := range tasks {
		rowIDs[i], imageIDs[i] = ids.New(), t.ImageID
		users[i], keys[i], prints[i] = t.UserID, t.StorageKey, t.Fingerprint
	}
	// JOIN images: ảnh có thể vừa bị xoá, và một khoá ngoại hỏng sẽ kéo đổ cả lô.
	// ORDER BY image_id: hai lần gọi đồng thời khoá dòng theo cùng thứ tự nên không
	// deadlock.
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO ai_results (id, image_id, kind, status, source_fingerprint, source,
		                        not_before, created_at, updated_at)
		SELECT t.id, t.image_id, $6, 'queued', t.print,
		       jsonb_build_object('userId', t.user_id, 'key', t.key), $7, $7, $7
		FROM unnest($1::uuid[], $2::uuid[], $3::text[], $4::text[], $5::text[])
		     AS t(id, image_id, user_id, key, print)
		JOIN images i ON i.id = t.image_id AND i.deleted_at IS NULL
		ORDER BY t.image_id
		ON CONFLICT (image_id, kind) DO UPDATE SET
			status = 'queued', source_fingerprint = EXCLUDED.source_fingerprint,
			source = EXCLUDED.source, params = '{}', attempts = 0, error = NULL,
			not_before = EXCLUDED.not_before, updated_at = EXCLUDED.updated_at,
			lease_token = NULL, lease_until = NULL
		WHERE ai_results.source_fingerprint IS DISTINCT FROM EXCLUDED.source_fingerprint
		   OR ai_results.status = 'failed'`,
		rowIDs, imageIDs, users, keys, prints, kind, now)
	if err != nil {
		return 0, fmt.Errorf("xếp hàng phân tích: %w", err)
	}
	return int(tag.RowsAffected()), nil
}

func (r *Repo) Claim(ctx context.Context, now time.Time, lease time.Duration, maxAttempts int) (culling.Job, bool, error) {
	if _, err := r.pool.Exec(ctx, `
		UPDATE ai_results SET status = 'failed', error = $4, updated_at = $2,
		       lease_token = NULL, lease_until = NULL
		WHERE kind = $1 AND status = 'running' AND lease_until <= $2 AND attempts >= $3`,
		kind, now, maxAttempts, culling.AbandonedError); err != nil {
		return culling.Job{}, false, fmt.Errorf("dọn việc bị bỏ dở: %w", err)
	}

	job := culling.Job{LeaseToken: ids.New()}
	// SKIP LOCKED: nhiều worker trên nhiều bản sao server cùng lấy việc mà không xếp
	// hàng chờ nhau, và không bao giờ nhận trùng.
	err := r.pool.QueryRow(ctx, `
		UPDATE ai_results SET status = 'running', attempts = attempts + 1,
		       lease_token = $3, lease_until = $4, updated_at = $2
		WHERE id = (
			SELECT id FROM ai_results
			WHERE kind = $1 AND status IN ('queued', 'running')
			  AND ((status = 'queued' AND not_before <= $2)
			    OR (status = 'running' AND lease_until <= $2))
			ORDER BY not_before, id
			LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING image_id, source->>'userId', source->>'key', source_fingerprint, attempts`,
		kind, now, job.LeaseToken, now.Add(lease)).
		Scan(&job.ImageID, &job.UserID, &job.StorageKey, &job.Fingerprint, &job.Attempt)
	if errors.Is(err, pgx.ErrNoRows) {
		return culling.Job{}, false, nil
	}
	if err != nil {
		return culling.Job{}, false, fmt.Errorf("nhận việc: %w", err)
	}
	return job, true, nil
}

func (r *Repo) Finish(ctx context.Context, job culling.Job, out culling.Outcome, now time.Time) error {
	params := []byte("{}")
	if out.Status == culling.StatusDone {
		var err error
		if params, err = json.Marshal(out.Metrics); err != nil {
			return fmt.Errorf("mã hoá số đo: %w", err)
		}
	}
	refund := 0
	if out.Refund {
		refund = 1
	}
	var retryAt *time.Time
	if out.Status == culling.StatusQueued {
		retryAt = &out.RetryAt
	}
	tag, err := r.pool.Exec(ctx, `
		UPDATE ai_results SET status = $4, params = $5, error = NULLIF($6, ''),
		       attempts = attempts - $7, not_before = COALESCE($8, not_before),
		       updated_at = $9, lease_token = NULL, lease_until = NULL
		WHERE image_id = $1 AND kind = $2 AND status = 'running' AND lease_token = $3`,
		job.ImageID, kind, job.LeaseToken, string(out.Status), params, out.Error,
		refund, retryAt, now)
	if err != nil {
		return fmt.Errorf("ghi kết quả: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return culling.ErrLeaseLost
	}
	return nil
}

func (r *Repo) Records(ctx context.Context, imageIDs []string) ([]culling.Record, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT image_id, COALESCE(source_fingerprint, ''), status, COALESCE(error, ''), params
		FROM ai_results WHERE kind = $1 AND image_id = ANY($2::uuid[])`, kind, imageIDs)
	if err != nil {
		return nil, fmt.Errorf("đọc kết quả: %w", err)
	}
	defer rows.Close()
	out := []culling.Record{}
	for rows.Next() {
		var rec culling.Record
		var params []byte
		if err := rows.Scan(&rec.ImageID, &rec.Fingerprint, &rec.Status, &rec.Error, &params); err != nil {
			return nil, fmt.Errorf("đọc kết quả: %w", err)
		}
		if rec.Status == culling.StatusDone {
			if err := json.Unmarshal(params, &rec.Metrics); err != nil {
				return nil, fmt.Errorf("giải mã số đo: %w", err)
			}
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

// Source đọc buổi chụp trực tiếp từ các bảng chính. Chỉ có SELECT.
type Source struct{ pool *pgxpool.Pool }

func NewSource(pool *pgxpool.Pool) *Source { return &Source{pool} }

func (s *Source) SessionOwner(ctx context.Context, sessionID string) (string, error) {
	var userID string
	err := s.pool.QueryRow(ctx, `SELECT user_id FROM sessions WHERE id = $1`, sessionID).Scan(&userID)
	var pgErr *pgconn.PgError
	// 22P02: id không phải UUID. Với người gọi thì đó cũng là "không tìm thấy".
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pgErr) && pgErr.Code == "22P02") {
		return "", culling.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("đọc chủ buổi chụp: %w", err)
	}
	return userID, nil
}

func (s *Source) SessionImages(ctx context.Context, sessionID string) ([]culling.Image, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, COALESCE(i.camera_ref, ''), i.format, i.is_raw, i.captured_at,
		       a.tier, a.provider, a.storage_key, a.byte_size, a.version
		FROM images i LEFT JOIN image_assets a ON a.image_id = i.id
		WHERE i.session_id = $1 AND i.deleted_at IS NULL
		ORDER BY i.id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("đọc ảnh của buổi chụp: %w", err)
	}
	defer rows.Close()
	out := []culling.Image{}
	for rows.Next() {
		var img culling.Image
		var tier, provider, key *string
		var size, version *int64
		if err := rows.Scan(&img.ID, &img.CameraID, &img.Format, &img.IsRaw, &img.CapturedAt,
			&tier, &provider, &key, &size, &version); err != nil {
			return nil, fmt.Errorf("đọc ảnh của buổi chụp: %w", err)
		}
		if len(out) == 0 || out[len(out)-1].ID != img.ID {
			img.Assets = map[protocol.AssetTier]culling.Asset{}
			out = append(out, img)
		}
		if tier != nil {
			out[len(out)-1].Assets[protocol.AssetTier(*tier)] = culling.Asset{
				Provider: *provider, StorageKey: *key, ByteSize: *size, Version: *version,
			}
		}
	}
	return out, rows.Err()
}

var (
	_ culling.Repo   = (*Repo)(nil)
	_ culling.Source = (*Source)(nil)
)
