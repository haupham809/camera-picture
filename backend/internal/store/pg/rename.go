package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/rename"
	"github.com/hauph/camera/backend/internal/store"
)

// RenameImages đổi tên một tập ảnh của buổi chụp trong MỘT giao dịch.
//
// Khoá dòng buổi chụp FOR UPDATE trước mọi thao tác đọc, giống BatchUpsertImages:
// nhờ vậy hai lệnh đổi tên chạy song song được tuần tự hoá, việc kiểm trùng tên
// không đọc phải trạng thái cũ, và dải revision cấp ra không chồng lấn.
func (s *Store) RenameImages(ctx context.Context, sessionID string, req protocol.RenameImagesRequest) ([]protocol.RenamedImage, error) {
	start, err := rename.NormalizeStart(req.Start)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	out := []protocol.RenamedImage{}
	err = s.inTx(ctx, func(tx pgx.Tx) error {
		var sessionName string
		err := tx.QueryRow(ctx, `SELECT name FROM sessions WHERE id = $1 FOR UPDATE`, sessionID).Scan(&sessionName)
		if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
			return store.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("khoá buổi chụp: %w", err)
		}

		rows, err := tx.Query(ctx, `
			SELECT id::text, filename, captured_at
			FROM images
			WHERE session_id = $1 AND deleted_at IS NULL`, sessionID)
		if err != nil {
			return fmt.Errorf("đọc ảnh của buổi chụp: %w", err)
		}
		type liveImage struct {
			id         string
			filename   string
			capturedAt time.Time
		}
		live, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (liveImage, error) {
			var x liveImage
			err := row.Scan(&x.id, &x.filename, &x.capturedAt)
			return x, err
		})
		if err != nil {
			return fmt.Errorf("đọc ảnh của buổi chụp: %w", err)
		}

		wanted := make(map[string]bool, len(req.ImageIDs))
		for _, id := range req.ImageIDs {
			wanted[id] = true
		}
		if len(wanted) > 0 {
			present := make(map[string]bool, len(live))
			for _, x := range live {
				present[x.id] = true
			}
			for id := range wanted {
				if !present[id] {
					return fmt.Errorf("%w: imageId không thuộc buổi chụp hoặc đã xoá", store.ErrInvalidInput)
				}
			}
		}

		selected := make(map[string]bool, len(live))
		images := make([]rename.Image, 0, len(live))
		for _, x := range live {
			if len(wanted) > 0 && !wanted[x.id] {
				continue
			}
			selected[x.id] = true
			images = append(images, rename.Image{ID: x.id, Filename: x.filename, CapturedAt: x.capturedAt})
		}
		rename.Sort(images)

		changes, err := rename.Eval(req.Pattern, sessionName, start, images)
		if err != nil {
			return fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
		}

		outside := make(map[string]bool, len(live))
		for _, x := range live {
			if !selected[x.id] {
				outside[x.filename] = true
			}
		}

		type pendingImage struct {
			id   string
			name string
		}
		var todo []pendingImage
		for _, ch := range changes {
			if outside[ch.NewFilename] {
				return fmt.Errorf("%w: tên %q đã được một ảnh khác trong buổi chụp dùng", store.ErrConflict, ch.NewFilename)
			}
			if ch.OldFilename == ch.NewFilename {
				continue
			}
			todo = append(todo, pendingImage{id: ch.ID, name: ch.NewFilename})
			out = append(out, protocol.RenamedImage{
				ID: ch.ID, OldFilename: ch.OldFilename, NewFilename: ch.NewFilename,
			})
		}
		if len(todo) == 0 {
			return nil
		}

		// Cấp cả dải revision trong một lần cập nhật dòng buổi chụp; mỗi ảnh nhận
		// một revision riêng theo đúng thứ tự kết quả trả về.
		last, err := allocRevisions(ctx, tx, sessionID, len(todo))
		if err != nil {
			return err
		}
		rev := last - int64(len(todo))
		now := s.now()

		batch := &pgx.Batch{}
		for _, p := range todo {
			rev++
			batch.Queue(`
				UPDATE images SET filename = $2, revision = $3, updated_at = $4
				WHERE id = $1 AND session_id = $5 AND deleted_at IS NULL`,
				p.id, p.name, rev, now, sessionID)
		}
		br := tx.SendBatch(ctx, batch)
		for i := range todo {
			tag, err := br.Exec()
			if err != nil {
				_ = br.Close()
				return fmt.Errorf("đổi tên ảnh: %w", err)
			}
			if tag.RowsAffected() != 1 {
				_ = br.Close()
				return fmt.Errorf("đổi tên ảnh: ảnh %s đã thay đổi trong lúc ghi", todo[i].id)
			}
		}
		if err := br.Close(); err != nil {
			return fmt.Errorf("đổi tên ảnh: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
