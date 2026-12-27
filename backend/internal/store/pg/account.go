package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

// AccountRepo là bản Postgres của account.Repo và account.Exporter.
type AccountRepo struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

func NewAccountRepo(pool *pgxpool.Pool, now func() time.Time) *AccountRepo {
	if now == nil {
		now = time.Now
	}
	return &AccountRepo{pool: pool, now: now}
}

const deleteAttempts = 5

// Delete làm mọi thứ trong MỘT giao dịch: server chết ở bất kỳ đâu thì hoặc tài khoản còn
// nguyên, hoặc đã mất hẳn và file của nó nằm trong storage_gc chờ worker dọn tiếp.
func (r *AccountRepo) Delete(ctx context.Context, userID string) error {
	for i := 1; ; i++ {
		err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error { return r.delete(ctx, tx, userID) })
		// Khoá users trước rồi mới tới sessions là NGƯỢC thứ tự của ConfirmAsset (xem
		// assets.go), nên app đang tải ảnh lên có thể khoá chéo với ta. Không đảo lại
		// được: phải chặn việc tạo buổi chụp mới trước khi đếm các buổi đang có.
		if i < deleteAttempts && isDeadlock(err) {
			continue
		}
		return err
	}
}

func (r *AccountRepo) delete(ctx context.Context, tx pgx.Tx, userID string) error {
	// Khoá này chặn mọi dòng mới trỏ tới người dùng (khoá ngoại cần khoá chia sẻ trên
	// đúng dòng này) cho tới khi giao dịch xong.
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return account.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("khoá người dùng: %w", err)
	}

	soon := r.now().Add(store.ObjectGCDelay)
	managed := string(storage.ProviderManaged)
	for _, step := range []struct {
		what string
		sql  string
		args []any
	}{
		// Đợi các ConfirmAsset đang dở: file chúng vừa ghi nhận cũng phải vào hàng đợi.
		{"khoá buổi chụp", `SELECT 1 FROM sessions WHERE user_id = $1 ORDER BY id FOR UPDATE`, []any{userID}},
		// Lên lịch TRƯỚC khi xoá: sau đó không còn dòng nào biết file nằm ở đâu.
		{"lên lịch xoá file", `
			INSERT INTO storage_gc (provider, storage_key, user_id, not_before)
			SELECT DISTINCT a.provider, a.storage_key, s.user_id, $3::timestamptz
			FROM image_assets a JOIN images i ON i.id = a.image_id JOIN sessions s ON s.id = i.session_id
			WHERE s.user_id = $1 AND a.provider = $2
			ORDER BY a.storage_key
			ON CONFLICT (provider, storage_key) DO UPDATE SET
				not_before = EXCLUDED.not_before, attempts = 0`, []any{userID, managed, soon}},
		// Upload còn dở được chờ tới một ngày; nay không còn ai xác nhận nó nữa.
		{"rút ngắn lịch xoá", `
			UPDATE storage_gc SET not_before = LEAST(not_before, $3::timestamptz)
			WHERE user_id = $1 AND provider = $2`, []any{userID, managed, soon}},
		// File trên Drive là của người dùng, kể cả bản mà ta từng định dọn.
		{"bỏ lịch xoá file trên Drive", `DELETE FROM storage_gc WHERE user_id = $1 AND provider <> $2`,
			[]any{userID, managed}},
		{"giữ dấu giao dịch mua", `
			INSERT INTO retired_purchases (platform, transaction_hash)
			SELECT platform, sha256(convert_to(transaction_id, 'UTF8')) FROM entitlements WHERE user_id = $1
			ON CONFLICT DO NOTHING`, []any{userID}},
		{"xoá người dùng", `DELETE FROM users WHERE id = $1`, []any{userID}},
	} {
		if _, err := tx.Exec(ctx, step.sql, step.args...); err != nil {
			return fmt.Errorf("%s: %w", step.what, err)
		}
	}
	// Tiến trình khác có thể đang giữ kết nối nhận lời nhắc của người này.
	return events.Notify(ctx, tx, events.Event{Kind: events.KindAccountDeleted, UserID: userID})
}

func isDeadlock(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40P01"
}

var _ account.Repo = (*AccountRepo)(nil)
