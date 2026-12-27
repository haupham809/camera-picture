package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/secrets"
)

// AuthRepo là bản Postgres của auth.Repo.
type AuthRepo struct {
	pool   *pgxpool.Pool
	now    func() time.Time
	cipher *secrets.Cipher
}

func NewAuthRepo(pool *pgxpool.Pool, now func() time.Time) *AuthRepo {
	if now == nil {
		now = time.Now
	}
	return &AuthRepo{pool: pool, now: now}
}

// WithCipher gắn khoá mã hoá bí mật TOTP. Không gọi thì các thao tác ghi/đọc bí
// mật TOTP trả auth.ErrTOTPNotConfigured thay vì lưu dạng thô.
func (r *AuthRepo) WithCipher(c *secrets.Cipher) *AuthRepo {
	r.cipher = c
	return r
}

func (r *AuthRepo) UserByIdentity(ctx context.Context, p auth.Provider, subject string) (auth.User, error) {
	return r.scanUser(ctx, `
		SELECT u.id, u.email, u.email_verified, u.name, u.created_at
		FROM users u
		JOIN identities i ON i.user_id = u.id
		WHERE i.provider = $1 AND i.subject = $2`, string(p), subject)
}

func (r *AuthRepo) UserByEmail(ctx context.Context, email string) (auth.User, error) {
	// email rỗng KHÔNG được coi là truy vấn hợp lệ: người dùng Apple ẩn email có
	// email NULL, và "tìm user có email rỗng" sẽ ghép nhầm tất cả họ vào một
	// người. Trả về không tìm thấy ngay.
	if email == "" {
		return auth.User{}, auth.ErrUserNotFound
	}
	return r.scanUser(ctx, `
		SELECT id, email, email_verified, name, created_at
		FROM users WHERE email = $1`, email)
}

func (r *AuthRepo) UserByID(ctx context.Context, id string) (auth.User, error) {
	return r.scanUser(ctx, `
		SELECT id, email, email_verified, name, created_at
		FROM users WHERE id = $1`, id)
}

func (r *AuthRepo) scanUser(ctx context.Context, q string, args ...any) (auth.User, error) {
	var u auth.User
	var email, name *string
	err := r.pool.QueryRow(ctx, q, args...).
		Scan(&u.ID, &email, &u.EmailVerified, &name, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.User{}, auth.ErrUserNotFound
	}
	if err != nil {
		if isInvalidUUID(err) {
			return auth.User{}, auth.ErrUserNotFound
		}
		return auth.User{}, fmt.Errorf("đọc người dùng: %w", err)
	}
	if email != nil {
		u.Email = *email
	}
	if name != nil {
		u.Name = *name
	}
	return u, nil
}

func (r *AuthRepo) CreateUser(ctx context.Context, email, name string, emailVerified bool) (auth.User, error) {
	u := auth.User{
		ID: ids.New(), Email: email, EmailVerified: emailVerified,
		Name: name, CreatedAt: r.now(),
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO users (id, email, email_verified, name, created_at)
		VALUES ($1, $2, $3, $4, $5)`,
		u.ID, nullIfEmpty(email), emailVerified, nullIfEmpty(name), u.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return auth.User{}, auth.ErrEmailTaken
		}
		return auth.User{}, fmt.Errorf("tạo người dùng: %w", err)
	}
	return u, nil
}

func (r *AuthRepo) LinkIdentity(ctx context.Context, rec auth.IdentityRecord) error {
	// Mệnh đề WHERE khiến danh tính của người khác không bị đụng tới, và 0 dòng bị ảnh
	// hưởng là tín hiệu duy nhất cho biết điều đó. Kiểm tra trước rồi mới ghi thì hai
	// tài khoản cùng liên kết một lúc sẽ lọt qua.
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO identities (provider, subject, user_id, email)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (provider, subject) DO UPDATE SET email = EXCLUDED.email
		WHERE identities.user_id = EXCLUDED.user_id`,
		string(rec.Provider), rec.Subject, rec.UserID, nullIfEmpty(rec.Email))
	if err != nil {
		return fmt.Errorf("liên kết danh tính: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrIdentityTaken
	}
	return nil
}

func (r *AuthRepo) IdentitiesOf(ctx context.Context, userID string) ([]auth.IdentityRecord, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT provider, subject, user_id, email, created_at FROM identities WHERE user_id = $1`, userID)
	if err != nil {
		if isInvalidUUID(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("đọc danh tính: %w", err)
	}
	defer rows.Close()

	var out []auth.IdentityRecord
	for rows.Next() {
		var rec auth.IdentityRecord
		var provider string
		var email *string
		if err := rows.Scan(&provider, &rec.Subject, &rec.UserID, &email, &rec.CreatedAt); err != nil {
			return nil, err
		}
		rec.Provider = auth.Provider(provider)
		if email != nil {
			rec.Email = *email
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (r *AuthRepo) SetPasswordHash(ctx context.Context, userID string, hash []byte) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO user_passwords (user_id, password_hash, updated_at)
		VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET
			password_hash = EXCLUDED.password_hash,
			updated_at = EXCLUDED.updated_at`,
		userID, hash, r.now())
	if err != nil {
		return fmt.Errorf("ghi mật khẩu: %w", err)
	}
	return nil
}

func (r *AuthRepo) PasswordHash(ctx context.Context, userID string) ([]byte, error) {
	var hash []byte
	err := r.pool.QueryRow(ctx, `SELECT password_hash FROM user_passwords WHERE user_id = $1`, userID).
		Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, auth.ErrUserNotFound
	}
	if err != nil {
		if isInvalidUUID(err) {
			return nil, auth.ErrUserNotFound
		}
		return nil, fmt.Errorf("đọc mật khẩu: %w", err)
	}
	return hash, nil
}

func (r *AuthRepo) CreateSession(ctx context.Context, userID string, tokenHash []byte, expiresAt time.Time) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO sessions_auth (token_hash, user_id, expires_at, created_at)
		VALUES ($1, $2, $3, $4)`,
		tokenHash, userID, expiresAt, r.now())
	if err != nil {
		return fmt.Errorf("tạo phiên: %w", err)
	}
	return nil
}

func (r *AuthRepo) SessionByTokenHash(ctx context.Context, tokenHash []byte) (auth.SessionRecord, error) {
	var rec auth.SessionRecord
	err := r.pool.QueryRow(ctx, `
		SELECT user_id, expires_at FROM sessions_auth WHERE token_hash = $1`, tokenHash).
		Scan(&rec.UserID, &rec.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.SessionRecord{}, auth.ErrSessionInvalid
	}
	if err != nil {
		return auth.SessionRecord{}, fmt.Errorf("đọc phiên: %w", err)
	}
	return rec, nil
}

func (r *AuthRepo) DeleteSession(ctx context.Context, tokenHash []byte) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM sessions_auth WHERE token_hash = $1`, tokenHash)
	return err
}

// DeleteSessionsOfUser là thứ khiến "đăng xuất khỏi mọi thiết bị" có tác dụng
// thật — khả năng mà JWT tự ký không cho được.
func (r *AuthRepo) DeleteSessionsOfUser(ctx context.Context, userID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM sessions_auth WHERE user_id = $1`, userID)
	if err != nil && isInvalidUUID(err) {
		return nil
	}
	return err
}

// PurgeExpiredSessions dọn phiên hết hạn.
//
// Cần chạy định kỳ: Authenticate có xoá phiên hết hạn khi gặp, nhưng phiên của
// người dùng không bao giờ quay lại thì không ai gặp, và bảng sẽ phình mãi.
func (r *AuthRepo) PurgeExpiredSessions(ctx context.Context) (int64, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM sessions_auth WHERE expires_at < now()`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (r *AuthRepo) RememberClient(ctx context.Context, key []byte, at time.Time) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO auth_known_clients (key, last_seen) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET last_seen = EXCLUDED.last_seen`, key, at)
	if err != nil {
		return fmt.Errorf("ghi địa chỉ quen: %w", err)
	}
	return nil
}

func (r *AuthRepo) ClientKnown(ctx context.Context, key []byte, since time.Time) (bool, error) {
	var ok bool
	err := r.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM auth_known_clients WHERE key = $1 AND last_seen > $2)`,
		key, since).Scan(&ok)
	if err != nil {
		return false, fmt.Errorf("tra địa chỉ quen: %w", err)
	}
	return ok, nil
}

// PurgeKnownClients dọn dấu vết cũ hơn before.
func (r *AuthRepo) PurgeKnownClients(ctx context.Context, before time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `DELETE FROM auth_known_clients WHERE last_seen < $1`, before)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// --- TOTP ---

func (r *AuthRepo) TOTPConfigured() bool { return r.cipher != nil }

func (r *AuthRepo) TOTP(ctx context.Context, userID string) (auth.TOTPRecord, error) {
	var enc []byte
	var confirmedAt *time.Time
	var lastStep int64
	err := r.pool.QueryRow(ctx, `
		SELECT secret_enc, confirmed_at, last_used_step FROM auth_totp WHERE user_id = $1`, userID).
		Scan(&enc, &confirmedAt, &lastStep)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.TOTPRecord{}, auth.ErrTOTPNotFound
	}
	if err != nil {
		if isInvalidUUID(err) {
			return auth.TOTPRecord{}, auth.ErrTOTPNotFound
		}
		return auth.TOTPRecord{}, fmt.Errorf("đọc TOTP: %w", err)
	}
	// Có bản ghi mà không có khoá: từ chối chứ không bỏ qua lớp thứ hai.
	if r.cipher == nil {
		return auth.TOTPRecord{}, auth.ErrTOTPNotConfigured
	}
	plain, err := r.cipher.Decrypt(enc, secrets.TOTPContext(userID))
	if err != nil {
		return auth.TOTPRecord{}, fmt.Errorf("giải mã bí mật TOTP: %w", err)
	}
	rec := auth.TOTPRecord{Secret: string(plain), Confirmed: confirmedAt != nil, LastUsedStep: lastStep}
	if rec.Confirmed {
		if err := r.pool.QueryRow(ctx, `
			SELECT count(*) FROM auth_totp_backup_codes WHERE user_id = $1 AND used_at IS NULL`, userID).
			Scan(&rec.BackupCodesRemaining); err != nil {
			return auth.TOTPRecord{}, fmt.Errorf("đếm mã dự phòng: %w", err)
		}
	}
	return rec, nil
}

func (r *AuthRepo) SavePendingTOTP(ctx context.Context, userID, secret string, at time.Time) error {
	if r.cipher == nil {
		return auth.ErrTOTPNotConfigured
	}
	enc, err := r.cipher.Encrypt([]byte(secret), secrets.TOTPContext(userID))
	if err != nil {
		return fmt.Errorf("mã hoá bí mật TOTP: %w", err)
	}
	// Mệnh đề WHERE khiến bản ghi đang bảo vệ không bị đè: 0 dòng là tín hiệu
	// duy nhất cho biết TOTP đã bật (hai request setup song song cũng vậy).
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO auth_totp (user_id, secret_enc, confirmed_at, last_used_step, created_at, updated_at)
		VALUES ($1, $2, NULL, 0, $3, $3)
		ON CONFLICT (user_id) DO UPDATE SET
			secret_enc = EXCLUDED.secret_enc,
			last_used_step = 0,
			updated_at = EXCLUDED.updated_at
		WHERE auth_totp.confirmed_at IS NULL`,
		userID, enc, at)
	if err != nil {
		return fmt.Errorf("lưu bí mật TOTP: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return auth.ErrTOTPEnabled
	}
	return nil
}

func (r *AuthRepo) ConfirmTOTP(ctx context.Context, userID string, step int64, at time.Time, codes []auth.BackupCodeHash) error {
	if r.cipher == nil {
		return auth.ErrTOTPNotConfigured
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("bắt đầu giao dịch xác nhận TOTP: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx, `
		UPDATE auth_totp SET confirmed_at = $2, last_used_step = $3, updated_at = $2
		WHERE user_id = $1 AND confirmed_at IS NULL AND last_used_step < $3`,
		userID, at, step)
	if err != nil {
		return fmt.Errorf("xác nhận TOTP: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth_totp WHERE user_id = $1)`, userID).
			Scan(&exists); err != nil {
			return fmt.Errorf("kiểm tra TOTP: %w", err)
		}
		if !exists {
			return auth.ErrTOTPNotFound
		}
		return auth.ErrTOTPReplay
	}
	for _, c := range codes {
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth_totp_backup_codes (user_id, salt, hash, created_at)
			VALUES ($1, $2, $3, $4)`, userID, c.Salt, c.Hash, at); err != nil {
			return fmt.Errorf("lưu mã dự phòng: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("lưu xác nhận TOTP: %w", err)
	}
	return nil
}

func (r *AuthRepo) AdvanceTOTPStep(ctx context.Context, userID string, step int64, at time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE auth_totp SET last_used_step = $2, updated_at = $3
		WHERE user_id = $1 AND confirmed_at IS NOT NULL AND last_used_step < $2`,
		userID, step, at)
	if err != nil {
		return false, fmt.Errorf("cập nhật bước TOTP: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *AuthRepo) ReplaceBackupCodes(ctx context.Context, userID string, codes []auth.BackupCodeHash, at time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("bắt đầu giao dịch mã dự phòng: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `DELETE FROM auth_totp_backup_codes WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("xoá mã dự phòng cũ: %w", err)
	}
	for _, c := range codes {
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth_totp_backup_codes (user_id, salt, hash, created_at)
			VALUES ($1, $2, $3, $4)`, userID, c.Salt, c.Hash, at); err != nil {
			return fmt.Errorf("lưu mã dự phòng: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("lưu mã dự phòng: %w", err)
	}
	return nil
}

func (r *AuthRepo) BackupCodes(ctx context.Context, userID string) ([]auth.BackupCode, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, salt, hash FROM auth_totp_backup_codes
		WHERE user_id = $1 AND used_at IS NULL ORDER BY id`, userID)
	if err != nil {
		if isInvalidUUID(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("đọc mã dự phòng: %w", err)
	}
	defer rows.Close()

	var out []auth.BackupCode
	for rows.Next() {
		var c auth.BackupCode
		if err := rows.Scan(&c.ID, &c.Salt, &c.Hash); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *AuthRepo) ConsumeBackupCode(ctx context.Context, userID string, id int64, at time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE auth_totp_backup_codes SET used_at = $3
		WHERE id = $1 AND user_id = $2 AND used_at IS NULL`, id, userID, at)
	if err != nil {
		return false, fmt.Errorf("dùng mã dự phòng: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

func (r *AuthRepo) DeleteTOTP(ctx context.Context, userID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("bắt đầu giao dịch xoá TOTP: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Phiếu đang chờ cũng mất hiệu lực: tắt TOTP xong thì một phiếu bị chặn trước
	// đó không được sống thêm.
	if _, err := tx.Exec(ctx, `DELETE FROM auth_totp_challenges WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("xoá phiếu xác thực: %w", err)
	}
	// Mã dự phòng đi theo khoá ngoại ON DELETE CASCADE.
	if _, err := tx.Exec(ctx, `DELETE FROM auth_totp WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("xoá TOTP: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("xoá TOTP: %w", err)
	}
	return nil
}

func (r *AuthRepo) CreateSignInChallenge(ctx context.Context, userID string, ticketHash []byte, expiresAt, createdAt time.Time) error {
	// Dọn phiếu cũ/hết hạn của chính người này để bảng không phình.
	_, _ = r.pool.Exec(ctx, `
		DELETE FROM auth_totp_challenges
		WHERE user_id = $1 AND (expires_at <= $2 OR consumed_at IS NOT NULL)`, userID, createdAt)
	_, err := r.pool.Exec(ctx, `
		INSERT INTO auth_totp_challenges (ticket_hash, user_id, expires_at, attempts, created_at)
		VALUES ($1, $2, $3, 0, $4)`, ticketHash, userID, expiresAt, createdAt)
	if err != nil {
		return fmt.Errorf("tạo phiếu xác thực: %w", err)
	}
	return nil
}

func (r *AuthRepo) SignInChallenge(ctx context.Context, ticketHash []byte) (auth.SignInChallenge, error) {
	var ch auth.SignInChallenge
	err := r.pool.QueryRow(ctx, `
		SELECT user_id, expires_at, attempts, created_at
		FROM auth_totp_challenges WHERE ticket_hash = $1`, ticketHash).
		Scan(&ch.UserID, &ch.ExpiresAt, &ch.Attempts, &ch.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.SignInChallenge{}, auth.ErrChallengeInvalid
	}
	if err != nil {
		return auth.SignInChallenge{}, fmt.Errorf("đọc phiếu xác thực: %w", err)
	}
	return ch, nil
}

func (r *AuthRepo) ClaimSignInChallenge(ctx context.Context, ticketHash []byte, now time.Time) (auth.SignInChallenge, error) {
	var ch auth.SignInChallenge
	err := r.pool.QueryRow(ctx, `
		UPDATE auth_totp_challenges SET attempts = attempts + 1
		WHERE ticket_hash = $1 AND consumed_at IS NULL AND expires_at > $2 AND attempts < $3
		RETURNING user_id, expires_at, attempts, created_at`,
		ticketHash, now, auth.MaxChallengeAttempts).
		Scan(&ch.UserID, &ch.ExpiresAt, &ch.Attempts, &ch.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return auth.SignInChallenge{}, auth.ErrChallengeInvalid
	}
	if err != nil {
		return auth.SignInChallenge{}, fmt.Errorf("giữ lượt thử phiếu xác thực: %w", err)
	}
	return ch, nil
}

func (r *AuthRepo) ConsumeSignInChallenge(ctx context.Context, ticketHash []byte, at time.Time) (bool, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE auth_totp_challenges SET consumed_at = $2
		WHERE ticket_hash = $1 AND consumed_at IS NULL`, ticketHash, at)
	if err != nil {
		return false, fmt.Errorf("dùng phiếu xác thực: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// PurgeTOTPChallenges dọn phiếu xác thực hết hạn hoặc đã dùng.
func (r *AuthRepo) PurgeTOTPChallenges(ctx context.Context, before time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
		DELETE FROM auth_totp_challenges WHERE expires_at < $1 OR consumed_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func isUniqueViolation(err error) bool {
	var pgErr interface{ SQLState() string }
	if errors.As(err, &pgErr) {
		return pgErr.SQLState() == "23505"
	}
	return false
}

var _ auth.Repo = (*AuthRepo)(nil)
