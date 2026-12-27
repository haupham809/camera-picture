package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

// Asset và hạch toán dung lượng.
//
// Bất biến: storage_usage.used_bytes = tổng byte_size các asset managed của người
// dùng. Nó giữ được vì mọi thay đổi ở hai bên nằm trong CÙNG một giao dịch. Cộng
// trừ từ bên ngoài (gọi storage xong rồi gọi Add) không giữ được: client retry sau
// khi mất phản hồi sẽ cộng lần hai, và con số trôi dần theo một chiều.
//
// Thứ tự khoá, giống nhau ở mọi giao dịch để không deadlock:
// sessions -> storage_usage -> storage_gc.

// lockLiveImage khoá buổi chụp của ảnh rồi trả về chủ sở hữu.
//
// Đọc deleted_at bằng câu lệnh RIÊNG sau khi đã giữ khoá: gộp vào câu FOR UPDATE thì
// Postgres có thể trả giá trị từ TRƯỚC lúc phải chờ khoá, và một ảnh vừa bị xoá vẫn
// nhận được asset mới — dung lượng đó không bao giờ được trả lại.
func lockLiveImage(ctx context.Context, tx pgx.Tx, imageID string) (sessionID, userID string, live bool, err error) {
	sessionID, err = sessionOfImageTx(ctx, tx, imageID)
	if err != nil {
		return "", "", false, err
	}
	if err = tx.QueryRow(ctx, `SELECT user_id FROM sessions WHERE id = $1 FOR UPDATE`, sessionID).
		Scan(&userID); errors.Is(err, pgx.ErrNoRows) {
		// Cả buổi chụp vừa bị xoá giữa hai câu lệnh.
		return "", "", false, store.ErrNotFound
	} else if err != nil {
		return "", "", false, fmt.Errorf("khoá buổi chụp: %w", err)
	}
	if err = tx.QueryRow(ctx, `SELECT deleted_at IS NULL FROM images WHERE id = $1`, imageID).
		Scan(&live); err != nil {
		return "", "", false, fmt.Errorf("đọc trạng thái ảnh: %w", err)
	}
	return sessionID, userID, live, nil
}

func (s *Store) ConfirmAsset(ctx context.Context, imageID string, in store.AssetCommit) error {
	// Vượt hạn mức vẫn phải COMMIT (lên lịch xoá object, gỡ asset đã bị ghi đè), nên
	// nó không thể đi ra bằng đường lỗi của giao dịch.
	exceeded := false

	err := s.inTx(ctx, func(tx pgx.Tx) error {
		sessionID, userID, live, err := lockLiveImage(ctx, tx, imageID)
		if err != nil {
			return err
		}
		if !live {
			return store.ErrNotFound
		}

		var oldProvider, oldKey string
		var oldSize int64
		err = tx.QueryRow(ctx, `
			SELECT provider, storage_key, byte_size FROM image_assets
			WHERE image_id = $1 AND tier = $2`, imageID, string(in.Tier)).
			Scan(&oldProvider, &oldKey, &oldSize)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("đọc asset cũ: %w", err)
		}

		oldManaged := oldProvider == string(storage.ProviderManaged)
		var delta int64
		if oldManaged {
			delta -= oldSize
		}
		if in.Provider == storage.ProviderManaged {
			delta += in.ByteSize
		}

		used, err := lockUsage(ctx, tx, userID)
		if err != nil {
			return err
		}

		// Chỉ chặn khi dung lượng TĂNG: gói hết hạn khiến người dùng nằm trên hạn mức,
		// và họ vẫn phải xác nhận lại hoặc thay bằng file nhỏ hơn được.
		if in.QuotaBytes >= 0 && delta > 0 && delta > in.QuotaBytes-used {
			exceeded = true
			if err := s.deferDelete(ctx, tx, in.Provider, userID, in.StorageKey,
				s.now().Add(store.ObjectGCDelay)); err != nil {
				return err
			}
			if oldProvider != string(in.Provider) || oldKey != in.StorageKey {
				return nil
			}
			if _, err := tx.Exec(ctx, `DELETE FROM image_assets WHERE image_id = $1 AND tier = $2`,
				imageID, string(in.Tier)); err != nil {
				return fmt.Errorf("gỡ asset đã bị ghi đè: %w", err)
			}
			if err := addUsage(ctx, tx, userID, -oldSize); err != nil {
				return err
			}
			return s.touchImage(ctx, tx, sessionID, imageID)
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO image_assets (image_id, tier, provider, storage_key, byte_size, width, height)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (image_id, tier) DO UPDATE SET
				provider = EXCLUDED.provider,
				storage_key = EXCLUDED.storage_key,
				byte_size = EXCLUDED.byte_size,
				width = EXCLUDED.width,
				height = EXCLUDED.height`,
			imageID, string(in.Tier), string(in.Provider), in.StorageKey, in.ByteSize,
			nullIfZero(in.Width), nullIfZero(in.Height)); err != nil {
			return fmt.Errorf("ghi asset: %w", err)
		}
		if err := addUsage(ctx, tx, userID, delta); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM storage_gc WHERE provider = $1 AND storage_key = $2`,
			string(in.Provider), in.StorageKey); err != nil {
			return fmt.Errorf("gỡ lịch xoá: %w", err)
		}
		if oldManaged && oldKey != in.StorageKey {
			if err := s.deferDelete(ctx, tx, storage.ProviderManaged, userID, oldKey,
				s.now().Add(store.ObjectGCDelay)); err != nil {
				return err
			}
		}
		// Asset mới là thay đổi các client khác cần biết (ảnh đã có bản gốc trên
		// server), nên phải cấp revision mới cho ảnh.
		return s.touchImage(ctx, tx, sessionID, imageID)
	})
	if err != nil {
		return err
	}
	if exceeded {
		return storage.ErrQuotaExceeded
	}
	return nil
}

func (s *Store) touchImage(ctx context.Context, tx pgx.Tx, sessionID, imageID string) error {
	last, err := allocRevisions(ctx, tx, sessionID, 1)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE images SET revision = $2, updated_at = $3 WHERE id = $1`,
		imageID, last, s.now())
	return err
}

// lockUsage giữ dòng dung lượng của người dùng tới hết giao dịch.
//
// Không khoá thì hai confirm song song cùng thấy "còn chỗ" rồi cùng ghi, và hạn mức
// bị vượt đúng bằng số upload chạy đồng thời.
func lockUsage(ctx context.Context, tx pgx.Tx, userID string) (int64, error) {
	if _, err := tx.Exec(ctx, `
		INSERT INTO storage_usage (user_id) VALUES ($1) ON CONFLICT DO NOTHING`, userID); err != nil {
		return 0, fmt.Errorf("khởi tạo dung lượng: %w", err)
	}
	var used int64
	if err := tx.QueryRow(ctx, `SELECT used_bytes FROM storage_usage WHERE user_id = $1 FOR UPDATE`, userID).
		Scan(&used); err != nil {
		return 0, fmt.Errorf("khoá dung lượng: %w", err)
	}
	return used, nil
}

func addUsage(ctx context.Context, tx pgx.Tx, userID string, delta int64) error {
	if delta == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE storage_usage SET used_bytes = GREATEST(used_bytes + $2, 0), updated_at = now()
		WHERE user_id = $1`, userID, delta); err != nil {
		return fmt.Errorf("cập nhật dung lượng đã dùng: %w", err)
	}
	return nil
}

func (s *Store) Used(ctx context.Context, userID string) (int64, error) {
	var used int64
	err := s.pool.QueryRow(ctx, `SELECT used_bytes FROM storage_usage WHERE user_id = $1`, userID).
		Scan(&used)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("đọc dung lượng đã dùng: %w", err)
	}
	return used, nil
}

func (s *Store) DeferObjectDelete(ctx context.Context, p storage.ProviderID, userID, key string, notBefore time.Time) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		return s.deferDelete(ctx, tx, p, userID, key, notBefore)
	})
}

func (s *Store) deferDelete(ctx context.Context, tx pgx.Tx, p storage.ProviderID, userID, key string, notBefore time.Time) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO storage_gc (provider, storage_key, user_id, not_before)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (provider, storage_key) DO UPDATE SET
			not_before = EXCLUDED.not_before, attempts = 0`,
		string(p), key, userID, notBefore)
	if err != nil {
		return fmt.Errorf("lên lịch xoá object: %w", err)
	}
	return nil
}

// PurgeObjects xử lý từng object trong một giao dịch riêng.
//
// Giữ khoá dòng TRONG LÚC xoá object là cố ý: handler confirm dời lịch của khoá
// trước khi hỏi kích thước, nên nó sẽ đợi ở đây và chỉ hỏi sau khi object đã biến
// mất hẳn — thay vì thấy file còn đó rồi ghi nhận một thứ sắp bị xoá.
func (s *Store) PurgeObjects(ctx context.Context, limit int, del store.DeleteObjectFunc) (int, error) {
	var purged int
	var errs []error

	for i := 0; i < limit; i++ {
		found := false
		err := s.inTx(ctx, func(tx pgx.Tx) error {
			var provider, key, userID string
			var attempts int
			err := tx.QueryRow(ctx, `
				SELECT provider, storage_key, user_id, attempts FROM storage_gc
				WHERE not_before <= $1
				ORDER BY not_before LIMIT 1
				FOR UPDATE SKIP LOCKED`, s.now()).
				Scan(&provider, &key, &userID, &attempts)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			found = true

			var live bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM image_assets a
					JOIN images i ON i.id = a.image_id
					JOIN sessions s ON s.id = i.session_id
					WHERE s.user_id = $1 AND a.provider = $2 AND a.storage_key = $3)`,
				userID, provider, key).Scan(&live); err != nil {
				return err
			}

			// Tài khoản đã xoá thì ta không còn quyền vào Drive của họ, và file ở đó là của
			// họ. Một bản xuất ghi xong đúng lúc tài khoản biến mất vẫn để lại lịch xoá này.
			orphan := false
			if provider != string(storage.ProviderManaged) {
				if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM users WHERE id = $1)`, userID).
					Scan(&orphan); err != nil {
					return err
				}
			}

			if !live && !orphan {
				if err := del(ctx, storage.ProviderID(provider), userID, key); err != nil {
					errs = append(errs, err)
					// Lùi dần, để một object hỏng không chiếm chỗ của cả hàng đợi.
					wait := time.Duration(min(attempts+1, 24)) * time.Hour
					_, err := tx.Exec(ctx, `
						UPDATE storage_gc SET not_before = $3, attempts = attempts + 1
						WHERE provider = $1 AND storage_key = $2`, provider, key, s.now().Add(wait))
					return err
				}
				purged++
			}
			_, err = tx.Exec(ctx, `DELETE FROM storage_gc WHERE provider = $1 AND storage_key = $2`,
				provider, key)
			return err
		})
		if err != nil {
			return purged, errors.Join(append(errs, fmt.Errorf("dọn object: %w", err))...)
		}
		if !found {
			break
		}
	}
	return purged, errors.Join(errs...)
}

// SoftDeleteImage đánh dấu xoá thay vì xoá hẳn.
//
// Bản ghi phải ở lại để lần đồng bộ sau còn báo được cho các client khác mà gỡ
// khỏi danh sách. Xoá hẳn thì client offline sẽ không bao giờ biết.
//
// Nhưng FILE thì không ở lại: không có đường nào khôi phục ảnh đã xoá, nên giữ object
// chỉ khiến người dùng xoá hết ảnh mà vẫn báo đầy. Chỉ áp dụng cho managed — file
// trong Drive là tài sản của người dùng, và dòng asset giữ lại để còn tra ra nó.
func (s *Store) SoftDeleteImage(ctx context.Context, imageID string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		sessionID, userID, live, err := lockLiveImage(ctx, tx, imageID)
		if err != nil {
			return err
		}
		if !live {
			return nil // đã xoá rồi, không cấp revision mới
		}

		if _, err := lockUsage(ctx, tx, userID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			DELETE FROM image_assets WHERE image_id = $1 AND provider = $2
			RETURNING storage_key, byte_size`, imageID, string(storage.ProviderManaged))
		if err != nil {
			return fmt.Errorf("gỡ asset: %w", err)
		}
		freed, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (protocol.AssetRecord, error) {
			var a protocol.AssetRecord
			err := row.Scan(&a.StorageKey, &a.ByteSize)
			return a, err
		})
		if err != nil {
			return fmt.Errorf("gỡ asset: %w", err)
		}
		var total int64
		for _, a := range freed {
			total += a.ByteSize
			if err := s.deferDelete(ctx, tx, storage.ProviderManaged, userID, a.StorageKey,
				s.now().Add(store.ObjectGCDelay)); err != nil {
				return err
			}
		}
		if err := addUsage(ctx, tx, userID, -total); err != nil {
			return err
		}

		last, err := allocRevisions(ctx, tx, sessionID, 1)
		if err != nil {
			return err
		}
		now := s.now()
		_, err = tx.Exec(ctx,
			`UPDATE images SET deleted_at = $2, revision = $3, updated_at = $2 WHERE id = $1`,
			imageID, now, last)
		return err
	})
}

// DeleteSession dựa vào ON DELETE CASCADE cho mọi bảng con. Phần phải tự làm là file và
// dung lượng, và phải làm TRƯỚC khi xoá: sau đó không còn dòng nào biết file nằm ở đâu.
func (s *Store) DeleteSession(ctx context.Context, sessionID string) error {
	return s.inTx(ctx, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(ctx, `SELECT user_id FROM sessions WHERE id = $1 FOR UPDATE`, sessionID).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("khoá buổi chụp: %w", err)
		}
		if _, err := lockUsage(ctx, tx, userID); err != nil {
			return err
		}

		// Một câu lệnh cho cả buổi: vài nghìn ảnh mà xoá từng cái thì giữ khoá hàng chục
		// giây. ORDER BY để hai giao dịch cùng ghi storage_gc không khoá chéo nhau.
		var freed int64
		if err := tx.QueryRow(ctx, `
			WITH gone AS (
				SELECT a.storage_key, a.byte_size
				FROM image_assets a JOIN images i ON i.id = a.image_id
				WHERE i.session_id = $1 AND a.provider = $2
			), queued AS (
				INSERT INTO storage_gc (provider, storage_key, user_id, not_before)
				SELECT DISTINCT $2, storage_key, $3::uuid, $4::timestamptz FROM gone ORDER BY storage_key
				ON CONFLICT (provider, storage_key) DO UPDATE SET
					not_before = EXCLUDED.not_before, attempts = 0
			)
			SELECT COALESCE(sum(byte_size), 0)::bigint FROM gone`,
			sessionID, string(storage.ProviderManaged), userID, s.now().Add(store.ObjectGCDelay)).
			Scan(&freed); err != nil {
			return fmt.Errorf("lên lịch xoá file của buổi chụp: %w", err)
		}
		if err := addUsage(ctx, tx, userID, -freed); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sessionID); err != nil {
			return fmt.Errorf("xoá buổi chụp: %w", err)
		}
		return nil
	})
}
