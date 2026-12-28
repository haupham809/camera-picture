package gallery

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func utcPtr(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

func (r *PGRepo) AlbumBranding(ctx context.Context, ownerID string) (AlbumBranding, error) {
	if !validID(ownerID) {
		return AlbumBranding{}, ErrNotFound
	}
	var b AlbumBranding
	var logoHash, coverHash []byte
	var logoW, logoH, coverW, coverH *int
	var logoAt, coverAt *time.Time
	err := r.pool.QueryRow(ctx, `
		SELECT studio_name, accent, greeting,
		       logo_sha256, logo_width, logo_height, logo_updated_at,
		       cover_sha256, cover_width, cover_height, cover_updated_at,
		       updated_at
		FROM album_branding WHERE user_id = $1`, ownerID).Scan(
		&b.StudioName, &b.Accent, &b.Greeting,
		&logoHash, &logoW, &logoH, &logoAt,
		&coverHash, &coverW, &coverH, &coverAt,
		&b.UpdatedAt)
	if err != nil {
		return AlbumBranding{}, pgErr(err, "đọc thương hiệu album")
	}
	b.UpdatedAt = b.UpdatedAt.UTC()
	if logoHash != nil {
		b.Logo = &BrandingImage{
			SHA256: logoHash, Width: derefInt(logoW), Height: derefInt(logoH), UpdatedAt: utcPtr(logoAt),
		}
	}
	if coverHash != nil {
		b.Cover = &BrandingImage{
			SHA256: coverHash, Width: derefInt(coverW), Height: derefInt(coverH), UpdatedAt: utcPtr(coverAt),
		}
	}
	return b, nil
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func (r *PGRepo) AlbumBrandingImage(ctx context.Context, ownerID string, kind BrandingImageKind) (BrandingImage, error) {
	if !validID(ownerID) || !kind.valid() {
		return BrandingImage{}, ErrNotFound
	}
	q := `SELECT logo_png, logo_sha256, logo_width, logo_height, logo_updated_at
		FROM album_branding WHERE user_id = $1 AND logo_png IS NOT NULL`
	if kind == BrandingCoverKind {
		q = `SELECT cover_png, cover_sha256, cover_width, cover_height, cover_updated_at
			FROM album_branding WHERE user_id = $1 AND cover_png IS NOT NULL`
	}
	var img BrandingImage
	if err := r.pool.QueryRow(ctx, q, ownerID).Scan(&img.PNG, &img.SHA256, &img.Width, &img.Height, &img.UpdatedAt); err != nil {
		return BrandingImage{}, pgErr(err, "đọc ảnh thương hiệu")
	}
	img.UpdatedAt = img.UpdatedAt.UTC()
	return img, nil
}

func (r *PGRepo) PutAlbumBranding(ctx context.Context, ownerID string, b AlbumBranding) error {
	if !validID(ownerID) {
		return ErrNotFound
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, ownerID).Scan(&one); err != nil {
			return pgErr(err, "khoá người dùng")
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO album_branding (user_id, studio_name, accent, greeting, updated_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (user_id) DO UPDATE SET
				studio_name = EXCLUDED.studio_name, accent = EXCLUDED.accent,
				greeting = EXCLUDED.greeting, updated_at = EXCLUDED.updated_at`,
			ownerID, b.StudioName, b.Accent, b.Greeting, b.UpdatedAt); err != nil {
			return fmt.Errorf("lưu thương hiệu album: %w", err)
		}
		return nil
	})
}

func (r *PGRepo) DeleteAlbumBranding(ctx context.Context, ownerID string) error {
	if !validID(ownerID) {
		return nil
	}
	if _, err := r.pool.Exec(ctx, `DELETE FROM album_branding WHERE user_id = $1`, ownerID); err != nil {
		return fmt.Errorf("xoá thương hiệu album: %w", err)
	}
	return nil
}

func (r *PGRepo) PutAlbumBrandingImage(ctx context.Context, ownerID string, kind BrandingImageKind, img BrandingImage, maxTotal int) error {
	if !validID(ownerID) || !kind.valid() {
		return ErrNotFound
	}
	oldCol := "logo_png"
	var update string
	if kind == BrandingLogoKind {
		update = `UPDATE album_branding SET logo_png = $2, logo_sha256 = $3, logo_width = $4,
			logo_height = $5, logo_updated_at = $6, updated_at = $6 WHERE user_id = $1`
	} else {
		oldCol = "cover_png"
		update = `UPDATE album_branding SET cover_png = $2, cover_sha256 = $3, cover_width = $4,
			cover_height = $5, cover_updated_at = $6, updated_at = $6 WHERE user_id = $1`
	}
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Khoá dòng người dùng để hai lượt tải ảnh song song không cùng thấy
		// "còn chỗ" và vượt trần tổng byte.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, ownerID).Scan(&one); err != nil {
			return pgErr(err, "khoá người dùng")
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO album_branding (user_id, updated_at) VALUES ($1, $2)
			ON CONFLICT (user_id) DO NOTHING`, ownerID, img.UpdatedAt); err != nil {
			return fmt.Errorf("tạo thương hiệu album: %w", err)
		}
		var used, old int
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(octet_length(logo_png), 0) + COALESCE(octet_length(cover_png), 0),
			       COALESCE(octet_length(`+oldCol+`), 0)
			FROM album_branding WHERE user_id = $1`, ownerID).Scan(&used, &old); err != nil {
			return fmt.Errorf("đếm ảnh thương hiệu: %w", err)
		}
		if used-old+len(img.PNG) > maxTotal {
			return ErrLimit
		}
		if _, err := tx.Exec(ctx, update,
			ownerID, img.PNG, img.SHA256, img.Width, img.Height, img.UpdatedAt); err != nil {
			return fmt.Errorf("lưu ảnh thương hiệu: %w", err)
		}
		return nil
	})
}

func (r *PGRepo) DeleteAlbumBrandingImage(ctx context.Context, ownerID string, kind BrandingImageKind) error {
	if !validID(ownerID) || !kind.valid() {
		return nil
	}
	q := `UPDATE album_branding SET logo_png = NULL, logo_sha256 = NULL, logo_width = NULL,
		logo_height = NULL, logo_updated_at = NULL WHERE user_id = $1`
	if kind == BrandingCoverKind {
		q = `UPDATE album_branding SET cover_png = NULL, cover_sha256 = NULL, cover_width = NULL,
			cover_height = NULL, cover_updated_at = NULL WHERE user_id = $1`
	}
	if _, err := r.pool.Exec(ctx, q, ownerID); err != nil {
		return fmt.Errorf("xoá ảnh thương hiệu: %w", err)
	}
	return nil
}

var _ Repo = (*PGRepo)(nil)
