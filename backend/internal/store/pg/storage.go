package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/secrets"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/storage/gdrive"
)

// StorageRepo cài SelectionStore và gdrive.TokenStore — cả hai cùng thao tác trên
// storage_links. Dung lượng đã dùng nằm ở Store, xem assets.go.
type StorageRepo struct {
	pool   *pgxpool.Pool
	cipher *secrets.Cipher
	now    func() time.Time
}

func NewStorageRepo(pool *pgxpool.Pool, cipher *secrets.Cipher, now func() time.Time) *StorageRepo {
	if now == nil {
		now = time.Now
	}
	return &StorageRepo{pool: pool, cipher: cipher, now: now}
}

// --- SelectionStore ---

func (r *StorageRepo) Selected(userID string) (storage.ProviderID, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var p string
	err := r.pool.QueryRow(ctx, `
		SELECT provider FROM storage_links
		WHERE user_id = $1 AND revoked_at IS NULL
		ORDER BY linked_at DESC LIMIT 1`, userID).Scan(&p)
	if errors.Is(err, pgx.ErrNoRows) {
		// Mặc định là device: ảnh ở lại trên thẻ và điện thoại. Khớp với kiến trúc
		// của ADR 0001 và không tốn gì của ai.
		return storage.ProviderDevice, nil
	}
	if err != nil {
		if isInvalidUUID(err) {
			return storage.ProviderDevice, nil
		}
		return "", fmt.Errorf("đọc lựa chọn lưu trữ: %w", err)
	}
	return storage.ProviderID(p), nil
}

func (r *StorageRepo) Select(userID string, p storage.ProviderID) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := r.pool.Exec(ctx, `
		INSERT INTO storage_links (user_id, provider, linked_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id, provider) DO UPDATE SET
			linked_at = EXCLUDED.linked_at,
			revoked_at = NULL`,
		userID, string(p), r.now())
	if err != nil {
		return fmt.Errorf("lưu lựa chọn: %w", err)
	}
	return nil
}

// --- gdrive.TokenStore ---

func (r *StorageRepo) RefreshToken(ctx context.Context, userID string) (string, error) {
	if r.cipher == nil {
		return "", fmt.Errorf("chưa cấu hình khoá mã hoá — không đọc được refresh token")
	}

	var enc []byte
	err := r.pool.QueryRow(ctx, `
		SELECT refresh_token_enc FROM storage_links
		WHERE user_id = $1 AND provider = 'google_drive' AND revoked_at IS NULL`, userID).
		Scan(&enc)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", gdrive.ErrNoRefreshToken
	}
	if err != nil {
		if isInvalidUUID(err) {
			return "", gdrive.ErrNoRefreshToken
		}
		return "", fmt.Errorf("đọc refresh token: %w", err)
	}
	if len(enc) == 0 {
		return "", gdrive.ErrNoRefreshToken
	}

	// Ngữ cảnh phải khớp chính xác với lúc mã hoá. Nhờ đó bản mã bị chép sang
	// dòng người dùng khác trong cơ sở dữ liệu là vô dụng — xem internal/secrets.
	plain, err := r.cipher.Decrypt(enc, secrets.LinkContext(userID, string(storage.ProviderGoogleDrive)))
	if err != nil {
		// Giải mã thất bại nghĩa là khoá đã đổi, dữ liệu bị sửa, hoặc bản mã
		// thuộc về người khác. Không có cách nào tự khắc phục — buộc liên kết lại.
		return "", fmt.Errorf("%w: giải mã thất bại", gdrive.ErrNoRefreshToken)
	}
	return string(plain), nil
}

func (r *StorageRepo) SaveRefreshToken(ctx context.Context, userID, token string) error {
	if r.cipher == nil {
		return fmt.Errorf("chưa cấu hình khoá mã hoá — từ chối lưu refresh token dạng thô")
	}
	enc, err := r.cipher.Encrypt([]byte(token), secrets.LinkContext(userID, string(storage.ProviderGoogleDrive)))
	if err != nil {
		return fmt.Errorf("mã hoá refresh token: %w", err)
	}

	_, err = r.pool.Exec(ctx, `
		INSERT INTO storage_links (user_id, provider, refresh_token_enc, linked_at)
		VALUES ($1, 'google_drive', $2, $3)
		ON CONFLICT (user_id, provider) DO UPDATE SET
			refresh_token_enc = EXCLUDED.refresh_token_enc,
			linked_at = EXCLUDED.linked_at,
			revoked_at = NULL`,
		userID, enc, r.now())
	if err != nil {
		return fmt.Errorf("lưu refresh token: %w", err)
	}
	return nil
}

func (r *StorageRepo) RootFolderID(ctx context.Context, userID string) (string, error) {
	var id *string
	err := r.pool.QueryRow(ctx, `
		SELECT root_folder_id FROM storage_links
		WHERE user_id = $1 AND provider = 'google_drive' AND revoked_at IS NULL`, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		if isInvalidUUID(err) {
			return "", nil
		}
		return "", err
	}
	if id == nil {
		return "", nil
	}
	return *id, nil
}

func (r *StorageRepo) SaveRootFolderID(ctx context.Context, userID, folderID string) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE storage_links SET root_folder_id = $2
		WHERE user_id = $1 AND provider = 'google_drive'`, userID, folderID)
	return err
}

// RevokeLink đánh dấu liên kết đã bị thu hồi.
//
// Giữ bản ghi thay vì xoá: khi người dùng hỏi "vì sao ảnh của tôi không mở được",
// bản ghi có revoked_at là câu trả lời. Xoá hẳn thì không còn gì để giải thích.
func (r *StorageRepo) RevokeLink(ctx context.Context, userID string, p storage.ProviderID) error {
	_, err := r.pool.Exec(ctx, `
		UPDATE storage_links SET revoked_at = $3, refresh_token_enc = NULL
		WHERE user_id = $1 AND provider = $2 AND revoked_at IS NULL`,
		userID, string(p), r.now())
	return err
}

// --- billing.Repo ---

type BillingRepo struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

func NewBillingRepo(pool *pgxpool.Pool, now func() time.Time) *BillingRepo {
	if now == nil {
		now = time.Now
	}
	return &BillingRepo{pool: pool, now: now}
}

const entitlementColumns = `platform, transaction_id, user_id, product_id, storage_bytes,
	expires_at, grace_expires_at, purchased_at, signed_at, revoked, updated_at`

func scanEntitlement(row pgx.Row) (billing.Entitlement, error) {
	var e billing.Entitlement
	var platform string
	var grace *time.Time
	err := row.Scan(&platform, &e.TransactionID, &e.UserID, &e.ProductID, &e.StorageBytes,
		&e.ExpiresAt, &grace, &e.PurchasedAt, &e.SignedAt, &e.Revoked, &e.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return billing.Entitlement{}, billing.ErrEntitlementNotFound
	}
	if err != nil {
		return billing.Entitlement{}, fmt.Errorf("đọc quyền lợi: %w", err)
	}
	e.Platform = billing.Platform(platform)
	if grace != nil {
		e.GraceExpiresAt = *grace
	}
	return e, nil
}

func (r *BillingRepo) ByTransaction(ctx context.Context, p billing.Platform, txID string) (billing.Entitlement, error) {
	e, err := scanEntitlement(r.pool.QueryRow(ctx, `
		SELECT `+entitlementColumns+`
		FROM entitlements WHERE platform = $1 AND transaction_id = $2`, string(p), txID))
	if !errors.Is(err, billing.ErrEntitlementNotFound) {
		return e, err
	}
	// Giao dịch của tài khoản đã xoá không được trông như "chưa ai dùng": xoá rồi
	// tạo lại tài khoản sẽ chuyền được một lần mua cho người khác.
	var retired bool
	if err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM retired_purchases
		               WHERE platform = $1 AND transaction_hash = sha256(convert_to($2, 'UTF8')))`,
		string(p), txID).Scan(&retired); err != nil {
		return billing.Entitlement{}, fmt.Errorf("tra giao dịch của tài khoản đã xoá: %w", err)
	}
	if retired {
		return billing.Entitlement{}, billing.ErrAlreadyClaimed
	}
	return billing.Entitlement{}, billing.ErrEntitlementNotFound
}

// Upsert ghi quyền lợi theo luật của billing.Merge.
//
// Khoá chính (platform, transaction_id) là thứ chặn hai lạm dụng cùng lúc: phát
// lại cùng một hoá đơn để cộng dồn dung lượng, và chia một lần mua cho nhiều tài
// khoản. Khi nào chủ được đổi do Merge quyết định.
func (r *BillingRepo) Upsert(ctx context.Context, e billing.Entitlement) (billing.Entitlement, error) {
	var out billing.Entitlement
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Giao dịch của tài khoản đã xoá đã bị gỡ khỏi entitlements; không có chặn này
		// thì chèn lại cùng mã là chuyền được một lần mua sang tài khoản khác.
		var retired bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM retired_purchases
			               WHERE platform = $1 AND transaction_hash = sha256(convert_to($2, 'UTF8')))`,
			string(e.Platform), e.TransactionID).Scan(&retired); err != nil {
			return err
		}
		if retired {
			return billing.ErrAlreadyClaimed
		}
		// Chèn trước rồi mới khoá để đọc: SELECT FOR UPDATE không giữ được chỗ cho
		// dòng chưa tồn tại, nên hai người gửi cùng một hoá đơn mới sẽ cùng lọt.
		tag, err := tx.Exec(ctx, `
			INSERT INTO entitlements (platform, transaction_id, user_id, product_id,
				storage_bytes, expires_at, grace_expires_at, purchased_at, signed_at,
				revoked, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$11)
			ON CONFLICT (platform, transaction_id) DO NOTHING`,
			string(e.Platform), e.TransactionID, e.UserID, e.ProductID, e.StorageBytes,
			e.ExpiresAt, nullTime(e.GraceExpiresAt), e.PurchasedAt, e.SignedAt, e.Revoked, r.now())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			out = e
			return nil
		}

		cur, err := scanEntitlement(tx.QueryRow(ctx, `
			SELECT `+entitlementColumns+`
			FROM entitlements WHERE platform = $1 AND transaction_id = $2 FOR UPDATE`,
			string(e.Platform), e.TransactionID))
		if err != nil {
			return err
		}
		out = billing.Merge(cur, e)
		_, err = tx.Exec(ctx, `
			UPDATE entitlements SET product_id = $3, storage_bytes = $4, expires_at = $5,
				grace_expires_at = $6, purchased_at = $7, signed_at = $8, revoked = $9,
				updated_at = $10, user_id = $11
			WHERE platform = $1 AND transaction_id = $2`,
			string(out.Platform), out.TransactionID, out.ProductID, out.StorageBytes,
			out.ExpiresAt, nullTime(out.GraceExpiresAt), out.PurchasedAt, out.SignedAt,
			out.Revoked, out.UpdatedAt, out.UserID)
		return err
	})
	if err != nil {
		return billing.Entitlement{}, fmt.Errorf("ghi quyền lợi: %w", err)
	}
	return out, nil
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (r *BillingRepo) OfUser(ctx context.Context, userID string) ([]billing.Entitlement, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+entitlementColumns+`
		FROM entitlements WHERE user_id = $1`, userID)
	if err != nil {
		if isInvalidUUID(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("đọc quyền lợi: %w", err)
	}
	defer rows.Close()

	var out []billing.Entitlement
	for rows.Next() {
		e, err := scanEntitlement(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

var (
	_ billing.Repo      = (*BillingRepo)(nil)
	_ gdrive.TokenStore = (*StorageRepo)(nil)
)
