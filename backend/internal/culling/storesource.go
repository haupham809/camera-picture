package culling

import (
	"context"
	"errors"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// SessionStore là phần của store.Store mà StoreSource cần.
type SessionStore interface {
	GetSession(ctx context.Context, sessionID string) (store.Session, error)
	Changes(ctx context.Context, sessionID string, since int64, limit int) (protocol.ChangesResponse, error)
}

// StoreSource đọc buổi chụp qua store.Store, dành cho chế độ không có Postgres.
//
// Nó dùng revision của ảnh làm Version, nên tải thêm BẤT KỲ tier nào cũng khiến kết
// quả lỗi thời. Có Postgres thì dùng pgrepo.Source, chính xác theo từng asset.
type StoreSource struct{ Store SessionStore }

func (s StoreSource) SessionOwner(ctx context.Context, sessionID string) (string, error) {
	sess, err := s.Store.GetSession(ctx, sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNotFound
	}
	return sess.UserID, err
}

func (s StoreSource) SessionImages(ctx context.Context, sessionID string) ([]Image, error) {
	out := []Image{}
	for since := int64(0); ; {
		page, err := s.Store.Changes(ctx, sessionID, since, 500)
		if err != nil {
			return nil, err
		}
		for _, rec := range page.Images {
			if rec.Deleted {
				continue
			}
			img := Image{
				ID: rec.ID, CameraID: rec.CameraID, Format: rec.Format, IsRaw: rec.IsRaw,
				CapturedAt: rec.CapturedAt, Assets: map[protocol.AssetTier]Asset{},
			}
			for tier, a := range rec.Assets {
				img.Assets[tier] = Asset{
					Provider: a.Provider, StorageKey: a.StorageKey,
					ByteSize: a.ByteSize, Version: rec.Revision,
				}
			}
			out = append(out, img)
		}
		if !page.HasMore || page.Revision <= since {
			return out, nil
		}
		since = page.Revision
	}
}

var _ Source = StoreSource{}
