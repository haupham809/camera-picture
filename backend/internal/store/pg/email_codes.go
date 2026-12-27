package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/auth"
)

// --- mã gửi qua email ---

func (r *AuthRepo) SaveEmailCode(ctx context.Context, code auth.EmailCode) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO auth_email_codes (user_id, purpose, email, code_hash, attempts, expires_at, created_at)
		VALUES ($1, $2, $3, $4, 0, $5, $6)
		ON CONFLICT (user_id, purpose) DO UPDATE SET
			email = EXCLUDED.email, code_hash = EXCLUDED.code_hash, attempts = 0,
			expires_at = EXCLUDED.expires_at, created_at = EXCLUDED.created_at`,
		code.UserID, string(code.Purpose), code.Email, code.Hash, code.ExpiresAt, r.now())
	if err != nil {
		return fmt.Errorf("lưu mã email: %w", err)
	}
	return nil
}

func (r *AuthRepo) ClaimEmailCode(ctx context.Context, purpose auth.CodePurpose, email string, now time.Time) (auth.EmailCode, error) {
	code := auth.EmailCode{Purpose: purpose, Email: email}
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		// Chỉ nhánh "có mã" mới ghi, và chờ đĩa ở COMMIT là phần đo được từ ngoài. Mất
		// vài lượt đếm khi Postgres sập là cái giá chấp nhận được để hai nhánh như nhau.
		if _, err := tx.Exec(ctx, `SET LOCAL synchronous_commit = off`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			UPDATE auth_email_codes c SET attempts = attempts + 1
			FROM users u
			WHERE u.id = c.user_id AND u.email = $2 AND c.email = $2
			  AND c.purpose = $1 AND c.expires_at > $3 AND c.attempts < $4
			RETURNING c.user_id, c.code_hash, c.expires_at`,
			string(purpose), email, now, auth.MaxEmailCodeAttempts).
			Scan(&code.UserID, &code.Hash, &code.ExpiresAt)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.EmailCode{}, auth.ErrEmailCodeInvalid
	}
	if err != nil {
		return auth.EmailCode{}, fmt.Errorf("giữ lượt thử mã email: %w", err)
	}
	return code, nil
}

// lockUser khoá dòng người dùng TRƯỚC mọi thay đổi về đăng nhập.
//
// Khoá ngoại khiến mỗi lần thêm phiên hay phiếu đăng nhập phải chờ khoá này. Nhờ vậy một
// lượt đăng nhập bằng mật khẩu cũ hoặc xong trước (và bị xoá cùng các phiên khác), hoặc
// chờ tới sau COMMIT rồi đọc thấy mật khẩu đã đổi. Xem auth.issuePasswordSession.
func lockUser(ctx context.Context, tx pgx.Tx, userID string) (email string, verified bool, err error) {
	var e *string
	err = tx.QueryRow(ctx, `SELECT email, email_verified FROM users WHERE id = $1 FOR UPDATE`, userID).
		Scan(&e, &verified)
	if e != nil {
		email = *e
	}
	return email, verified, err
}

// takeEmailCode xoá mã nếu nó vẫn là mã đang chờ và email chưa đổi.
func takeEmailCode(ctx context.Context, tx pgx.Tx, code auth.EmailCode, at time.Time) (verified, ok bool, err error) {
	email, verified, err := lockUser(ctx, tx, code.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	tag, err := tx.Exec(ctx, `
		DELETE FROM auth_email_codes
		WHERE user_id = $1 AND purpose = $2 AND code_hash = $3 AND email = $4 AND expires_at > $5`,
		code.UserID, string(code.Purpose), code.Hash, email, at)
	return verified, tag.RowsAffected() == 1, err
}

func revokeSignIns(ctx context.Context, tx pgx.Tx, userID string, keepSession []byte) error {
	if _, err := tx.Exec(ctx, `
		DELETE FROM sessions_auth WHERE user_id = $1 AND token_hash IS DISTINCT FROM $2`, userID, keepSession); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM auth_totp_challenges WHERE user_id = $1`, userID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM auth_email_codes WHERE user_id = $1 AND purpose = 'reset'`, userID)
	return err
}

func (r *AuthRepo) ResetPassword(ctx context.Context, code auth.EmailCode, newHash []byte, at time.Time) (bool, error) {
	var ok bool
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		verified, taken, err := takeEmailCode(ctx, tx, code, at)
		if err != nil || !taken {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO user_passwords (user_id, password_hash, updated_at) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET
				password_hash = EXCLUDED.password_hash, updated_at = EXCLUDED.updated_at`,
			code.UserID, newHash, at); err != nil {
			return err
		}
		// Tài khoản Apple/Google lần đầu có mật khẩu.
		if _, err := tx.Exec(ctx, `
			INSERT INTO identities (provider, subject, user_id, email) VALUES ('password', $2, $1, $2)
			ON CONFLICT (provider, subject) DO NOTHING`, code.UserID, code.Email); err != nil {
			return err
		}
		if !verified {
			tag, err := tx.Exec(ctx, `
				UPDATE users SET email_verified = true
				WHERE id = $1 AND NOT EXISTS (
					SELECT 1 FROM auth_totp WHERE user_id = $1 AND confirmed_at IS NOT NULL)`, code.UserID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 {
				if _, err := tx.Exec(ctx, `
					DELETE FROM identities WHERE user_id = $1 AND provider <> 'password'`, code.UserID); err != nil {
					return err
				}
			}
		}
		if err := revokeSignIns(ctx, tx, code.UserID, nil); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM auth_email_codes WHERE user_id = $1`, code.UserID); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("đặt lại mật khẩu: %w", err)
	}
	return ok, nil
}

func (r *AuthRepo) ChangePassword(ctx context.Context, userID string, oldHash, newHash, keepSession []byte, at time.Time) (bool, error) {
	var ok bool
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, _, err := lockUser(ctx, tx, userID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE user_passwords SET password_hash = $3, updated_at = $4
			WHERE user_id = $1 AND password_hash = $2`, userID, oldHash, newHash, at)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		ok = true
		return revokeSignIns(ctx, tx, userID, keepSession)
	})
	if err != nil {
		return false, fmt.Errorf("đổi mật khẩu: %w", err)
	}
	return ok, nil
}

func (r *AuthRepo) ConfirmEmail(ctx context.Context, code auth.EmailCode, at time.Time) (bool, error) {
	var ok bool
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		_, taken, err := takeEmailCode(ctx, tx, code, at)
		if err != nil || !taken {
			return err
		}
		ok = true
		_, err = tx.Exec(ctx, `UPDATE users SET email_verified = true WHERE id = $1`, code.UserID)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("xác minh email: %w", err)
	}
	return ok, nil
}

// PurgeEmailCodes dọn mã hết hạn.
func (r *AuthRepo) PurgeEmailCodes(ctx context.Context, before time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM auth_email_codes WHERE expires_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
