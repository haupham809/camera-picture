package gallery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
)

// PGRepo là bản Postgres của Repo.
type PGRepo struct{ pool *pgxpool.Pool }

func NewPGRepo(pool *pgxpool.Pool) *PGRepo { return &PGRepo{pool: pool} }

const shareCols = `s.id, s.session_id, s.owner_id, s.title, s.token_hash, s.password_hash,
	s.min_rating, s.flagged_only, s.show_filenames, s.graded, s.watermark, s.allow_download, s.live, s.receipt_enabled, s.orders_enabled,
	s.expires_at, s.created_at, s.revoked_at, s.selection_enabled, COALESCE(s.selection_limit, 0),
	sw.share_id IS NOT NULL, sw.sha256, COALESCE(sw.position, ''), COALESCE(sw.scale, 0), COALESCE(sw.opacity, 0)`

// shareLeftJoin đi kèm mọi truy vấn dùng shareCols. Logo nằm bảng riêng để PNG
// không bị kéo theo mỗi lần liệt kê link.
const shareLeftJoin = ` LEFT JOIN share_watermarks sw ON sw.share_id = s.id`

func shareDest(s *Share) []any {
	return []any{&s.ID, &s.SessionID, &s.OwnerID, &s.Title, &s.TokenHash, &s.PasswordHash,
		&s.MinRating, &s.FlaggedOnly, &s.ShowFilenames, &s.Graded, &s.Watermark, &s.AllowDownload, &s.Live, &s.Receipt, &s.Orders,
		&s.ExpiresAt, &s.CreatedAt, &s.RevokedAt, &s.Selection, &s.SelectionLimit}
}

// shareRow hứng thêm các cột của logo rồi mới dựng Share.Logo.
type shareRow struct {
	Share
	hasLogo        bool
	sha256         []byte
	position       string
	scale, opacity float64
}

func (v *shareRow) dest() []any {
	return append(shareDest(&v.Share), &v.hasLogo, &v.sha256, &v.position, &v.scale, &v.opacity)
}

func (v *shareRow) done() {
	v.utc()
	if v.hasLogo {
		v.Share.Logo = &ShareLogo{
			Position: watermark.Position(v.position), Scale: v.scale, Opacity: v.opacity, SHA256: v.sha256,
		}
	}
}

func (s *Share) utc() {
	s.ExpiresAt, s.CreatedAt = s.ExpiresAt.UTC(), s.CreatedAt.UTC()
	if s.RevokedAt != nil {
		t := s.RevokedAt.UTC()
		s.RevokedAt = &t
	}
}

// visibleFrom là định nghĩa DUY NHẤT của "ảnh khách được thấy" cho một link `s`.
// Mọi truy vấn công khai đi qua nó, để không có đường nào quên một điều kiện.
//
// Không bao giờ chọn storage_key ra khỏi cơ sở dữ liệu ở package này.
const visibleFrom = `
	FROM images i
	LEFT JOIN image_edits e ON e.image_id = i.id
	CROSS JOIN LATERAL (
		SELECT bool_or(tier = 'thumb') AS thumb, bool_or(tier = 'preview') AS preview,
		       (array_agg(width  ORDER BY tier = 'preview' DESC) FILTER (WHERE width > 0 AND height > 0))[1] AS w,
		       (array_agg(height ORDER BY tier = 'preview' DESC) FILTER (WHERE width > 0 AND height > 0))[1] AS h
		FROM image_assets
		WHERE image_id = i.id AND tier IN ('thumb', 'preview')
		  AND provider IN ('managed', 'google_drive')
	) a
	WHERE i.session_id = s.session_id
	  AND i.deleted_at IS NULL
	  AND NOT COALESCE(e.rejected, false)
	  AND COALESCE(e.rating, 0) >= s.min_rating
	  AND (NOT s.flagged_only OR COALESCE(e.flagged, false))
	  AND (a.thumb OR a.preview)`

func (r *PGRepo) CreateShare(ctx context.Context, s Share, maxActive int) error {
	if !validID(s.OwnerID) || !validID(s.SessionID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá buổi chụp để đếm-rồi-chèn không bị hai request song song vượt trần.
		var one int
		err := tx.QueryRow(ctx, `
			SELECT 1 FROM sessions WHERE id = $1 AND user_id = $2 FOR NO KEY UPDATE`,
			s.SessionID, s.OwnerID).Scan(&one)
		if err != nil {
			return pgErr(err, "khoá buổi chụp")
		}
		var n int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM gallery_shares
			WHERE session_id = $1 AND revoked_at IS NULL AND expires_at > $2`,
			s.SessionID, s.CreatedAt).Scan(&n); err != nil {
			return fmt.Errorf("đếm link: %w", err)
		}
		if n >= maxActive {
			return ErrLimit
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO gallery_shares (id, session_id, owner_id, title, token_hash, password_hash,
			                            min_rating, flagged_only, show_filenames, graded, watermark, allow_download, live, receipt_enabled, orders_enabled,
			                            expires_at, created_at, selection_enabled, selection_limit)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, NULLIF($19, 0))`,
			s.ID, s.SessionID, s.OwnerID, s.Title, s.TokenHash, s.PasswordHash,
			s.MinRating, s.FlaggedOnly, s.ShowFilenames, s.Graded, s.Watermark, s.AllowDownload, s.Live, s.Receipt, s.Orders,
			s.ExpiresAt, s.CreatedAt, s.Selection, s.SelectionLimit); err != nil {
			return fmt.Errorf("tạo link: %w", err)
		}
		if s.Logo != nil {
			if _, err := tx.Exec(ctx, `
				INSERT INTO share_watermarks (share_id, png, sha256, position, scale, opacity)
				VALUES ($1, $2, $3, $4, $5, $6)`,
				s.ID, s.Logo.PNG, s.Logo.SHA256, string(s.Logo.Position), s.Logo.Scale, s.Logo.Opacity); err != nil {
				return fmt.Errorf("chụp logo vào link: %w", err)
			}
		}
		// Dọn rác tiện thể: tạo link là việc hiếm, và hai bảng này không có lịch dọn
		// riêng nên nếu không dọn ở đâu đó thì chúng chỉ phình ra.
		if _, err := tx.Exec(ctx,
			`DELETE FROM gallery_viewer_sessions WHERE expires_at <= $1`, s.CreatedAt); err != nil {
			return fmt.Errorf("dọn phiên xem: %w", err)
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM gallery_hits WHERE window_start <= $1`, s.CreatedAt.Add(-24*time.Hour)); err != nil {
			return fmt.Errorf("dọn bộ đếm: %w", err)
		}
		return nil
	})
}

func (r *PGRepo) SharesOfSession(ctx context.Context, ownerID, sessionID string) ([]ShareSummary, error) {
	if !validID(ownerID) || !validID(sessionID) {
		return nil, ErrNotFound
	}
	var one int
	if err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM sessions WHERE id = $1 AND user_id = $2`, sessionID, ownerID).Scan(&one); err != nil {
		return nil, pgErr(err, "đọc buổi chụp")
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+shareCols+`,
		       (SELECT count(*) `+visibleFrom+`),
		       (SELECT count(DISTINCT f.image_id) FROM gallery_favourites f
		        JOIN images fi ON fi.id = f.image_id AND fi.deleted_at IS NULL WHERE f.share_id = s.id),
		       (SELECT count(*) FROM gallery_comments c
		        JOIN images ci ON ci.id = c.image_id AND ci.deleted_at IS NULL WHERE c.share_id = s.id)
		FROM gallery_shares s`+shareLeftJoin+`
		WHERE s.session_id = $1 AND s.owner_id = $2
		ORDER BY s.created_at DESC, s.id DESC`, sessionID, ownerID)
	if err != nil {
		return nil, fmt.Errorf("liệt kê link: %w", err)
	}
	list, err := collect(rows, "liệt kê link", func(v *ShareSummary) error {
		var row shareRow
		if err := rows.Scan(append(row.dest(), &v.Photos, &v.Favourites, &v.Comments)...); err != nil {
			return err
		}
		row.done()
		v.Share = row.Share
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := r.attachSubmissions(ctx, sessionID, list); err != nil {
		return nil, err
	}
	return list, r.attachReceipts(ctx, sessionID, list)
}

func (r *PGRepo) SharesOfOwner(ctx context.Context, ownerID string) ([]Share, error) {
	if !validID(ownerID) {
		return nil, ErrNotFound
	}
	rows, err := r.pool.Query(ctx, `
		SELECT `+shareCols+` FROM gallery_shares s`+shareLeftJoin+`
		WHERE s.owner_id = $1
		ORDER BY s.created_at DESC, s.id DESC`, ownerID)
	if err != nil {
		return nil, fmt.Errorf("liệt kê link của chủ album: %w", err)
	}
	list, err := collect(rows, "liệt kê link của chủ album", func(v *Share) error {
		var row shareRow
		if err := rows.Scan(row.dest()...); err != nil {
			return err
		}
		row.done()
		*v = row.Share
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}

func (r *PGRepo) ShareOwner(ctx context.Context, shareID string) (string, error) {
	if !validID(shareID) {
		return "", ErrNotFound
	}
	var owner string
	err := r.pool.QueryRow(ctx, `SELECT owner_id FROM gallery_shares WHERE id = $1`, shareID).Scan(&owner)
	if err != nil {
		return "", pgErr(err, "đọc chủ link")
	}
	return owner, nil
}

func (r *PGRepo) RevokeShare(ctx context.Context, ownerID, shareID string, at time.Time) error {
	if !validID(ownerID) || !validID(shareID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE gallery_shares SET revoked_at = COALESCE(revoked_at, $3)
			WHERE id = $1 AND owner_id = $2`, shareID, ownerID, at)
		if err != nil {
			return fmt.Errorf("thu hồi link: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx,
			`DELETE FROM gallery_viewer_sessions WHERE share_id = $1`, shareID); err != nil {
			return fmt.Errorf("xoá phiên xem: %w", err)
		}
		return nil
	})
}

func (r *PGRepo) Feedback(ctx context.Context, ownerID, shareID string) (Feedback, error) {
	if !validID(ownerID) || !validID(shareID) {
		return Feedback{}, ErrNotFound
	}
	var one int
	if err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM gallery_shares WHERE id = $1 AND owner_id = $2`, shareID, ownerID).Scan(&one); err != nil {
		return Feedback{}, pgErr(err, "đọc link")
	}

	rows, err := r.pool.Query(ctx, `
		SELECT f.image_id, count(*) FROM gallery_favourites f
		JOIN images i ON i.id = f.image_id AND i.deleted_at IS NULL
		WHERE f.share_id = $1
		GROUP BY f.image_id ORDER BY count(*) DESC, f.image_id`, shareID)
	if err != nil {
		return Feedback{}, fmt.Errorf("đọc lượt yêu thích: %w", err)
	}
	var fb Feedback
	if fb.Favourites, err = collect(rows, "đọc lượt yêu thích", func(v *FavouriteCount) error {
		return rows.Scan(&v.ImageID, &v.Count)
	}); err != nil {
		return Feedback{}, err
	}
	fb.Comments, err = r.comments(ctx, `
		SELECT c.id, c.image_id, c.author, c.body, c.created_at FROM gallery_comments c
		JOIN images i ON i.id = c.image_id AND i.deleted_at IS NULL
		WHERE c.share_id = $1 ORDER BY c.created_at, c.id`, shareID)
	return fb, err
}

func (r *PGRepo) AddInsights(ctx context.Context, s Share, events []InsightEvent, caps InsightCaps, at time.Time) error {
	if !validID(s.ID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá link để các lô song song cộng dồn nối tiếp nhau: đọc-sửa-ghi trong
		// ứng dụng sẽ để hai lô cùng thấy một giá trị cũ và mất một lô.
		var one int
		if err := tx.QueryRow(ctx,
			`SELECT 1 FROM gallery_shares WHERE id = $1 FOR NO KEY UPDATE`, s.ID).Scan(&one); err != nil {
			return pgErr(err, "khoá link")
		}
		for _, ev := range events {
			reopen := int64(0)
			if ev.Reopen {
				reopen = 1
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO gallery_insights (share_id, image_id, opens, reopen, dwell_ms, updated_at)
				SELECT s.id, v.id, 1, $3, $4, $5
				FROM gallery_shares s CROSS JOIN LATERAL (
					SELECT i.id `+visibleFrom+` AND i.id = $2
				) v
				WHERE s.id = $1
				ON CONFLICT (share_id, image_id) DO UPDATE SET
					opens      = LEAST(gallery_insights.opens + 1, $6),
					reopen     = LEAST(gallery_insights.reopen + EXCLUDED.reopen, $7),
					dwell_ms   = LEAST(gallery_insights.dwell_ms + EXCLUDED.dwell_ms, $8),
					updated_at = EXCLUDED.updated_at`,
				s.ID, ev.ImageID, reopen, ev.DwellMs, at,
				int64(caps.MaxOpens), int64(caps.MaxReopen), caps.MaxDwellMs); err != nil {
				return fmt.Errorf("cộng dồn thống kê mức xem: %w", err)
			}
		}
		return nil
	})
}

func (r *PGRepo) Insights(ctx context.Context, ownerID, shareID string) (InsightReport, error) {
	if !validID(ownerID) || !validID(shareID) {
		return InsightReport{}, ErrNotFound
	}
	var one int
	if err := r.pool.QueryRow(ctx,
		`SELECT 1 FROM gallery_shares WHERE id = $1 AND owner_id = $2`, shareID, ownerID).Scan(&one); err != nil {
		return InsightReport{}, pgErr(err, "đọc link")
	}
	rows, err := r.pool.Query(ctx, `
		SELECT p.id, p.filename, COALESCE(gi.opens, 0), COALESCE(gi.reopen, 0), COALESCE(gi.dwell_ms, 0),
		       gi.share_id IS NOT NULL
		FROM gallery_shares s CROSS JOIN LATERAL (
			SELECT i.id, i.filename, i.captured_at `+visibleFrom+`
		) p
		LEFT JOIN gallery_insights gi ON gi.share_id = s.id AND gi.image_id = p.id
		WHERE s.id = $1
		ORDER BY p.captured_at, p.id`, shareID)
	if err != nil {
		return InsightReport{}, fmt.Errorf("đọc thống kê mức xem: %w", err)
	}
	rep := InsightReport{Photos: []ImageInsight{}}
	recorded := 0
	for rows.Next() {
		var ii ImageInsight
		var has bool
		if err := rows.Scan(&ii.ImageID, &ii.Filename, &ii.Opens, &ii.Reopen, &ii.DwellMs, &has); err != nil {
			rows.Close()
			return InsightReport{}, fmt.Errorf("đọc thống kê mức xem: %w", err)
		}
		if has {
			recorded++
		}
		rep.Photos = append(rep.Photos, ii)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return InsightReport{}, fmt.Errorf("đọc thống kê mức xem: %w", err)
	}
	var total int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM gallery_insights WHERE share_id = $1`, shareID).Scan(&total); err != nil {
		return InsightReport{}, fmt.Errorf("đếm thống kê ẩn: %w", err)
	}
	rep.Hidden = max(0, total-recorded)
	return rep, nil
}

func (r *PGRepo) ActiveShare(ctx context.Context, tokenHash []byte, now time.Time) (Share, error) {
	var v shareRow
	err := r.pool.QueryRow(ctx, `
		SELECT `+shareCols+` FROM gallery_shares s`+shareLeftJoin+`
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > $2`,
		tokenHash, now).Scan(v.dest()...)
	if err != nil {
		return Share{}, pgErr(err, "tra link")
	}
	v.done()
	return v.Share, nil
}

func (r *PGRepo) WatermarkLogo(ctx context.Context, ownerID string) (WatermarkLogo, error) {
	if !validID(ownerID) {
		return WatermarkLogo{}, ErrNotFound
	}
	var l WatermarkLogo
	err := r.pool.QueryRow(ctx, `
		SELECT png, sha256, width, height, updated_at FROM user_watermark_logos
		WHERE user_id = $1`, ownerID).Scan(&l.PNG, &l.SHA256, &l.Width, &l.Height, &l.UpdatedAt)
	if err != nil {
		return WatermarkLogo{}, pgErr(err, "đọc logo")
	}
	l.UpdatedAt = l.UpdatedAt.UTC()
	return l, nil
}

func (r *PGRepo) PutWatermarkLogo(ctx context.Context, ownerID string, l WatermarkLogo, maxTotal int) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá dòng người dùng: hai lượt tải logo song song không cùng thấy "còn chỗ".
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, ownerID).Scan(&one); err != nil {
			return pgErr(err, "khoá người dùng")
		}
		var used int
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(octet_length(png)), 0) FROM user_watermark_logos WHERE user_id = $1`,
			ownerID).Scan(&used); err != nil {
			return fmt.Errorf("đếm logo: %w", err)
		}
		var old int
		err := tx.QueryRow(ctx,
			`SELECT octet_length(png) FROM user_watermark_logos WHERE user_id = $1`, ownerID).Scan(&old)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("đọc logo cũ: %w", err)
		}
		if used-old+len(l.PNG) > maxTotal {
			return ErrLimit
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_watermark_logos (user_id, png, sha256, width, height, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (user_id) DO UPDATE SET
				png = EXCLUDED.png, sha256 = EXCLUDED.sha256, width = EXCLUDED.width,
				height = EXCLUDED.height, updated_at = EXCLUDED.updated_at`,
			ownerID, l.PNG, l.SHA256, l.Width, l.Height, l.UpdatedAt); err != nil {
			return fmt.Errorf("lưu logo: %w", err)
		}
		return nil
	})
}

func (r *PGRepo) DeleteWatermarkLogo(ctx context.Context, ownerID string) error {
	if !validID(ownerID) {
		return nil
	}
	if _, err := r.pool.Exec(ctx, `DELETE FROM user_watermark_logos WHERE user_id = $1`, ownerID); err != nil {
		return fmt.Errorf("xoá logo: %w", err)
	}
	return nil
}

func (r *PGRepo) ShareLogo(ctx context.Context, shareID string) (ShareLogo, error) {
	if !validID(shareID) {
		return ShareLogo{}, ErrNotFound
	}
	var l ShareLogo
	var pos string
	err := r.pool.QueryRow(ctx, `
		SELECT png, sha256, position, scale, opacity FROM share_watermarks WHERE share_id = $1`, shareID).
		Scan(&l.PNG, &l.SHA256, &pos, &l.Scale, &l.Opacity)
	if err != nil {
		return ShareLogo{}, pgErr(err, "đọc logo của link")
	}
	l.Position = watermark.Position(pos)
	return l, nil
}

const photoCols = `i.id, i.filename, i.captured_at, COALESCE(a.w, 0), COALESCE(a.h, 0),
	COALESCE(a.thumb, false), COALESCE(a.preview, false)`

func photoDest(p *Photo) []any {
	return []any{&p.ID, &p.Filename, &p.CapturedAt, &p.Width, &p.Height, &p.HasThumb, &p.HasPreview}
}

// isSubmitted hỏi selection_enabled trước để link không bật chốt khỏi tra thêm bảng nào.
const isSubmitted = `(s.selection_enabled AND EXISTS (
	SELECT 1 FROM gallery_submissions b JOIN gallery_submission_photos bp ON bp.submission_id = b.id
	WHERE b.share_id = s.id AND b.reopened_at IS NULL AND bp.image_id = i.id))`

const isFavourite = `EXISTS (SELECT 1 FROM gallery_favourites f
	WHERE f.share_id = s.id AND f.image_id = i.id AND f.viewer = $2)`

func (r *PGRepo) Photos(ctx context.Context, s Share, viewer []byte, q PhotoQuery) ([]Photo, error) {
	var afterAt *time.Time
	var afterID *string
	if q.After != nil {
		afterAt, afterID = &q.After.CapturedAt, &q.After.ID
	}
	rows, err := r.pool.Query(ctx, `
		SELECT p.* FROM gallery_shares s CROSS JOIN LATERAL (
			SELECT `+photoCols+`, `+isFavourite+` AS fav,
			       (SELECT count(*) FROM gallery_comments c WHERE c.share_id = s.id AND c.image_id = i.id),
			       `+isSubmitted+` AS submitted
			`+visibleFrom+`
			  AND ($3::timestamptz IS NULL OR (i.captured_at, i.id) > ($3::timestamptz, $4::uuid))
			  AND (NOT $5::boolean OR `+isFavourite+`)
			  AND (NOT $7::boolean OR `+isSubmitted+`)
			ORDER BY i.captured_at, i.id
			LIMIT $6
		) p
		WHERE s.id = $1
		ORDER BY 3, 1`,
		s.ID, viewer, afterAt, afterID, q.FavouritesOnly, q.Limit, q.SubmittedOnly)
	if err != nil {
		return nil, fmt.Errorf("liệt kê ảnh: %w", err)
	}
	return collect(rows, "liệt kê ảnh", func(p *Photo) error {
		err := rows.Scan(append(photoDest(p), &p.Favourite, &p.Comments, &p.Submitted)...)
		p.CapturedAt = p.CapturedAt.UTC()
		return err
	})
}

func (r *PGRepo) Live(ctx context.Context, s Share, viewer []byte, q LiveQuery) (LivePage, error) {
	var out LivePage
	var newestAt pgtype.Timestamptz
	var newestID *string
	// count(*) đi cùng ảnh mới nhất trong một lượt để mỗi lần khách hỏi chỉ quét
	// đúng vùng ảnh lọt bộ lọc một lần.
	if err := r.pool.QueryRow(ctx, `
		SELECT count(*),
		       (array_agg(p.captured_at ORDER BY p.captured_at DESC, p.id DESC))[1],
		       (array_agg(p.id ORDER BY p.captured_at DESC, p.id DESC))[1]
		FROM gallery_shares s CROSS JOIN LATERAL (
			SELECT i.id, i.captured_at `+visibleFrom+`
		) p
		WHERE s.id = $1`, s.ID).Scan(&out.Total, &newestAt, &newestID); err != nil {
		return LivePage{}, pgErr(err, "đếm ảnh trực tiếp")
	}
	if newestAt.Valid && newestID != nil {
		out.Cursor = encodeCursor(Photo{ID: *newestID, CapturedAt: newestAt.Time.UTC().Truncate(time.Microsecond)})
	}
	if q.Snapshot {
		return out, nil
	}
	limit := max(1, q.Limit)
	photos, err := r.Photos(ctx, s, viewer, PhotoQuery{After: q.After, Limit: limit})
	if err != nil {
		return LivePage{}, err
	}
	out.Photos = photos
	return out, nil
}

func (r *PGRepo) CountPhotos(ctx context.Context, s Share, viewer []byte) (total, favs int, err error) {
	err = r.pool.QueryRow(ctx, `
		SELECT p.* FROM gallery_shares s CROSS JOIN LATERAL (
			SELECT count(*), count(*) FILTER (WHERE `+isFavourite+`) `+visibleFrom+`
		) p WHERE s.id = $1`, s.ID, viewer).Scan(&total, &favs)
	if err != nil {
		return 0, 0, pgErr(err, "đếm ảnh")
	}
	return total, favs, nil
}

func (r *PGRepo) Photo(ctx context.Context, s Share, imageID string) (Photo, error) {
	if !validID(imageID) {
		return Photo{}, ErrNotFound
	}
	var p Photo
	err := r.pool.QueryRow(ctx, `
		SELECT p.* FROM gallery_shares s CROSS JOIN LATERAL (
			SELECT `+photoCols+visibleFrom+` AND i.id = $2
		) p WHERE s.id = $1`, s.ID, imageID).Scan(photoDest(&p)...)
	if err != nil {
		return Photo{}, pgErr(err, "đọc ảnh")
	}
	p.CapturedAt = p.CapturedAt.UTC()
	return p, nil
}

// lockShare tuần tự hoá đếm-rồi-chèn trong một link, và trả buổi chụp của link đó.
func lockShare(ctx context.Context, tx pgx.Tx, shareID string) (sessionID string, err error) {
	err = tx.QueryRow(ctx,
		`SELECT session_id FROM gallery_shares WHERE id = $1 FOR NO KEY UPDATE`, shareID).Scan(&sessionID)
	return sessionID, pgErr(err, "khoá link")
}

// notifyFeedback nhắc chủ album rằng khách vừa chọn ảnh hoặc góp ý.
func notifyFeedback(ctx context.Context, tx pgx.Tx, sessionID, shareID string) error {
	return events.Notify(ctx, tx, events.Event{
		Kind: events.KindFeedback, SessionID: sessionID, ShareID: shareID,
	})
}

func (r *PGRepo) SetFavourite(ctx context.Context, shareID, imageID string, viewer []byte, on bool, at time.Time, max int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		sessionID, err := lockShare(ctx, tx, shareID)
		if err != nil {
			return err
		}
		if err := requireUnsubmitted(ctx, tx, shareID); err != nil {
			return err
		}
		if !on {
			tag, err := tx.Exec(ctx, `
				DELETE FROM gallery_favourites WHERE share_id = $1 AND image_id = $2 AND viewer = $3`,
				shareID, imageID, viewer)
			if err != nil {
				return fmt.Errorf("bỏ yêu thích: %w", err)
			}
			if tag.RowsAffected() == 0 {
				return nil
			}
			return notifyFeedback(ctx, tx, sessionID, shareID)
		}
		var n int
		var exists bool
		if err := tx.QueryRow(ctx, `
			SELECT count(*), COALESCE(bool_or(image_id = $2 AND viewer = $3), false)
			FROM gallery_favourites WHERE share_id = $1`, shareID, imageID, viewer).Scan(&n, &exists); err != nil {
			return fmt.Errorf("đếm yêu thích: %w", err)
		}
		if exists {
			return nil
		}
		if n >= max {
			return ErrLimit
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO gallery_favourites (share_id, image_id, viewer, created_at)
			VALUES ($1, $2, $3, $4)`, shareID, imageID, viewer, at); err != nil {
			return fmt.Errorf("lưu yêu thích: %w", err)
		}
		return notifyFeedback(ctx, tx, sessionID, shareID)
	})
}

func (r *PGRepo) AddComment(ctx context.Context, shareID string, c Comment, max int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		sessionID, err := lockShare(ctx, tx, shareID)
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx,
			`SELECT count(*) FROM gallery_comments WHERE share_id = $1`, shareID).Scan(&n); err != nil {
			return fmt.Errorf("đếm nhận xét: %w", err)
		}
		if n >= max {
			return ErrLimit
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO gallery_comments (id, share_id, image_id, author, body, created_at)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			c.ID, shareID, c.ImageID, c.Author, c.Text, c.CreatedAt); err != nil {
			return fmt.Errorf("lưu nhận xét: %w", err)
		}
		return notifyFeedback(ctx, tx, sessionID, shareID)
	})
}

func (r *PGRepo) Comments(ctx context.Context, shareID, imageID string) ([]Comment, error) {
	return r.comments(ctx, `
		SELECT id, image_id, author, body, created_at FROM gallery_comments
		WHERE share_id = $1 AND image_id = $2 ORDER BY created_at, id`, shareID, imageID)
}

func (r *PGRepo) comments(ctx context.Context, sql string, args ...any) ([]Comment, error) {
	rows, err := r.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("đọc nhận xét: %w", err)
	}
	return collect(rows, "đọc nhận xét", func(c *Comment) error {
		err := rows.Scan(&c.ID, &c.ImageID, &c.Author, &c.Text, &c.CreatedAt)
		c.CreatedAt = c.CreatedAt.UTC()
		return err
	})
}

func (r *PGRepo) CreateViewerSession(ctx context.Context, shareID string, tokenHash []byte, exp time.Time) error {
	if _, err := r.pool.Exec(ctx, `
		INSERT INTO gallery_viewer_sessions (token_hash, share_id, expires_at)
		VALUES ($1, $2, $3)`, tokenHash, shareID, exp); err != nil {
		return fmt.Errorf("tạo phiên xem: %w", err)
	}
	return nil
}

func (r *PGRepo) ViewerSessionValid(ctx context.Context, shareID string, tokenHash []byte, now time.Time) (bool, error) {
	var ok bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM gallery_viewer_sessions
		               WHERE token_hash = $1 AND share_id = $2 AND expires_at > $3)`,
		tokenHash, shareID, now).Scan(&ok); err != nil {
		return false, fmt.Errorf("đọc phiên xem: %w", err)
	}
	return ok, nil
}

func (r *PGRepo) Hit(ctx context.Context, shareID, key string, now time.Time, window time.Duration) (int, time.Time, error) {
	var n int
	var start time.Time
	// Một câu lệnh duy nhất: khoá dòng của ON CONFLICT chính là thứ khiến các lần
	// thử song song phải xếp hàng.
	err := r.pool.QueryRow(ctx, `
		INSERT INTO gallery_hits AS h (share_id, key, window_start, count)
		VALUES ($1, $2, $3, 1)
		ON CONFLICT (share_id, key) DO UPDATE SET
			count        = CASE WHEN h.window_start <= $4 THEN 1 ELSE h.count + 1 END,
			window_start = CASE WHEN h.window_start <= $4 THEN $3 ELSE h.window_start END
		RETURNING count, window_start`,
		shareID, key, now, now.Add(-window)).Scan(&n, &start)
	if err != nil {
		return 0, time.Time{}, fmt.Errorf("tăng bộ đếm: %w", err)
	}
	return n, start.UTC().Add(window), nil
}

func (r *PGRepo) ResetHits(ctx context.Context, shareID, key string) error {
	if _, err := r.pool.Exec(ctx,
		`DELETE FROM gallery_hits WHERE share_id = $1 AND key = $2`, shareID, key); err != nil {
		return fmt.Errorf("xoá bộ đếm: %w", err)
	}
	return nil
}

func collect[T any](rows pgx.Rows, op string, scan func(*T) error) ([]T, error) {
	defer rows.Close()
	out := []T{} // [] chứ không null khi ra JSON
	for rows.Next() {
		var v T
		if err := scan(&v); err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	return out, nil
}

func pgErr(err error, op string) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	}
	return fmt.Errorf("%s: %w", op, err)
}

var _ Repo = (*PGRepo)(nil)
