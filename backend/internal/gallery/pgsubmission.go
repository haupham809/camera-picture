package gallery

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// requireUnsubmitted phải là câu lệnh RIÊNG, chạy sau lockShare. Gộp vào chính câu khoá thì
// nó đọc ảnh chụp dữ liệu từ trước lúc chờ khoá, và bỏ sót bản chốt vừa được ghi.
func requireUnsubmitted(ctx context.Context, tx pgx.Tx, shareID string) error {
	var closed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM gallery_submissions WHERE share_id = $1 AND reopened_at IS NULL)`,
		shareID).Scan(&closed); err != nil {
		return fmt.Errorf("đọc bản chốt: %w", err)
	}
	if closed {
		return ErrSelectionLocked
	}
	return nil
}

func (r *PGRepo) Submit(ctx context.Context, s Share, sub Submission, expect int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		sessionID, err := lockShare(ctx, tx, s.ID)
		if err != nil {
			return err
		}
		if err := requireUnsubmitted(ctx, tx, s.ID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT p.* FROM gallery_shares s CROSS JOIN LATERAL (
				SELECT i.id, i.filename, i.captured_at `+visibleFrom+` AND `+isFavourite+`
			) p WHERE s.id = $1 ORDER BY p.captured_at, p.id`, s.ID, sub.Viewer)
		if err != nil {
			return fmt.Errorf("đọc ảnh đã chọn: %w", err)
		}
		var imageIDs, names []string
		var id, name string
		if _, err := pgx.ForEachRow(rows, []any{&id, &name, new(time.Time)}, func() error {
			imageIDs, names = append(imageIDs, id), append(names, name)
			return nil
		}); err != nil {
			return fmt.Errorf("đọc ảnh đã chọn: %w", err)
		}
		if err := checkSelection(s, len(imageIDs), expect); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO gallery_submissions (id, share_id, viewer, name, note, submitted_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			sub.ID, s.ID, sub.Viewer, sub.Name, sub.Note, sub.SubmittedAt); err != nil {
			return fmt.Errorf("lưu bản chốt: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO gallery_submission_photos (submission_id, image_id, position, filename)
			SELECT $1, u.image_id, u.position, u.filename
			FROM unnest($2::uuid[], $3::text[]) WITH ORDINALITY AS u(image_id, filename, position)`,
			sub.ID, imageIDs, names); err != nil {
			return fmt.Errorf("lưu ảnh của bản chốt: %w", err)
		}
		return notifyFeedback(ctx, tx, sessionID, s.ID)
	})
}

const submissionCols = `b.id, b.viewer, b.name, b.note, b.submitted_at, b.reopened_at,
	(SELECT count(*) FROM gallery_submission_photos bp WHERE bp.submission_id = b.id)`

func submissionDest(s *Submission) []any {
	return []any{&s.ID, &s.Viewer, &s.Name, &s.Note, &s.SubmittedAt, &s.ReopenedAt, &s.Count}
}

func (s *Submission) utc() {
	s.SubmittedAt = s.SubmittedAt.UTC()
	if s.ReopenedAt != nil {
		t := s.ReopenedAt.UTC()
		s.ReopenedAt = &t
	}
}

func (r *PGRepo) OpenSubmission(ctx context.Context, s Share) (Submission, int, error) {
	var sub Submission
	var shown int
	err := r.pool.QueryRow(ctx, `
		SELECT `+submissionCols+`, (SELECT count(*) `+visibleFrom+` AND `+isSubmitted+`)
		FROM gallery_shares s JOIN gallery_submissions b ON b.share_id = s.id AND b.reopened_at IS NULL
		WHERE s.id = $1`, s.ID).Scan(append(submissionDest(&sub), &shown)...)
	if err != nil {
		return Submission{}, 0, pgErr(err, "đọc bản chốt")
	}
	sub.utc()
	return sub, shown, nil
}

// attachSubmissions gắn bản chốt còn hiệu lực vào danh sách link của một buổi chụp.
func (r *PGRepo) attachSubmissions(ctx context.Context, sessionID string, list []ShareSummary) error {
	byID := map[string]*ShareSummary{}
	for i := range list {
		if list[i].Selection {
			byID[list[i].ID] = &list[i]
		}
	}
	if len(byID) == 0 {
		return nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT s.id, `+submissionCols+`
		FROM gallery_shares s JOIN gallery_submissions b ON b.share_id = s.id AND b.reopened_at IS NULL
		WHERE s.session_id = $1`, sessionID)
	if err != nil {
		return fmt.Errorf("đọc bản chốt: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var shareID string
		var sub Submission
		if err := rows.Scan(append([]any{&shareID}, submissionDest(&sub)...)...); err != nil {
			return fmt.Errorf("đọc bản chốt: %w", err)
		}
		sub.utc()
		if v := byID[shareID]; v != nil {
			v.Submission = &sub
		}
	}
	return rows.Err()
}

func (r *PGRepo) Submissions(ctx context.Context, ownerID, shareID string) ([]Submission, error) {
	if !validID(ownerID) || !validID(shareID) {
		return nil, ErrNotFound
	}
	var one int
	if err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM gallery_shares WHERE id = $1 AND owner_id = $2`, shareID, ownerID).Scan(&one); err != nil {
		return nil, pgErr(err, "đọc link")
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+submissionCols+`, p.ids, p.names
		FROM gallery_submissions b CROSS JOIN LATERAL (
			SELECT array_agg(image_id::text ORDER BY position) AS ids, array_agg(filename ORDER BY position) AS names
			FROM gallery_submission_photos WHERE submission_id = b.id
		) p
		WHERE b.share_id = $1 ORDER BY b.submitted_at DESC, b.id DESC`, shareID)
	if err != nil {
		return nil, fmt.Errorf("đọc các lần chốt: %w", err)
	}
	return collect(rows, "đọc các lần chốt", func(s *Submission) error {
		var imageIDs, names []string
		if err := rows.Scan(append(submissionDest(s), &imageIDs, &names)...); err != nil {
			return err
		}
		s.utc()
		for i := range imageIDs {
			s.Photos = append(s.Photos, SubmittedPhoto{ImageID: imageIDs[i], Filename: names[i]})
		}
		return nil
	})
}

func (r *PGRepo) ReopenSubmission(ctx context.Context, ownerID, shareID, submissionID string, at time.Time) error {
	if !validID(ownerID) || !validID(shareID) || !validID(submissionID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var sessionID string
		err := tx.QueryRow(ctx, `
			UPDATE gallery_submissions b SET reopened_at = COALESCE(b.reopened_at, $4)
			FROM gallery_shares s
			WHERE b.id = $3 AND b.share_id = $2 AND s.id = b.share_id AND s.owner_id = $1
			RETURNING s.session_id`, ownerID, shareID, submissionID, at).Scan(&sessionID)
		if err != nil {
			return pgErr(err, "mở lại bản chốt")
		}
		// Máy khác của cùng nhiếp ảnh gia cũng đang hiện bản chốt này.
		return notifyFeedback(ctx, tx, sessionID, shareID)
	})
}
