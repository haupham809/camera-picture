package xmp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// Photo là phần của một tấm ảnh cần cho sidecar.
//
// Không giữ EXIF và asset: một buổi chụp có hàng nghìn ảnh, và ảnh với chỉnh sửa của
// nó có thể nằm ở hai trang bất kỳ nên phải ghép trong bộ nhớ.
type Photo struct {
	ID         string
	Filename   string
	IsRaw      bool
	CapturedAt time.Time
	// Camera là tên model, rỗng khi không biết.
	Camera string

	// Edited là false khi ảnh chưa từng được chỉnh. Ảnh đó không có sidecar nhưng vẫn
	// phải có mặt ở đây, vì tên của nó có thể trùng với một ảnh đã chỉnh.
	Edited      bool
	EditedAt    time.Time
	Rating      int
	Flagged     bool
	Rejected    bool
	HasPreset   bool
	Adjustments adjust.Adjustments

	cameraID string
}

// Source là phần của store.Store mà package này đọc.
type Source interface {
	Changes(ctx context.Context, sessionID string, since int64, limit int) (protocol.ChangesResponse, error)
	GetCamera(ctx context.Context, cameraID string) (store.Camera, error)
}

const pageSize = 500

// Collect đọc mọi ảnh chưa xoá của buổi chụp, xếp theo giờ chụp. Người gọi phải kiểm
// quyền sở hữu buổi chụp TRƯỚC; ownerID là chủ buổi chụp, để tên máy ảnh chỉ lấy từ
// máy của chính họ.
func Collect(ctx context.Context, src Source, sessionID, ownerID string) ([]Photo, error) {
	photos := map[string]Photo{}
	edits := map[string]Photo{}
	for since := int64(0); ; {
		page, err := src.Changes(ctx, sessionID, since, pageSize)
		if err != nil {
			return nil, err
		}
		// Ảnh bị đổi giữa hai trang sẽ xuất hiện lần nữa; bản sau là bản đúng.
		for _, im := range page.Images {
			if im.Deleted {
				delete(photos, im.ID)
				continue
			}
			photos[im.ID] = Photo{
				ID: im.ID, Filename: im.Filename, IsRaw: im.IsRaw,
				CapturedAt: im.CapturedAt, cameraID: im.CameraID,
			}
		}
		for _, e := range page.Edits {
			edits[e.ImageID] = Photo{
				Edited: true, EditedAt: e.UpdatedAt,
				Rating: e.Rating, Flagged: e.Flagged, Rejected: e.Rejected,
				HasPreset: e.PresetID != "", Adjustments: adjust.FromOverrides(e.Overrides),
			}
		}
		if !page.HasMore {
			break
		}
		if page.Revision <= since {
			return nil, fmt.Errorf("con trỏ không tiến ở revision %d", since)
		}
		since = page.Revision
	}

	cameras := map[string]string{}
	out := make([]Photo, 0, len(photos))
	for id, p := range photos {
		if e, ok := edits[id]; ok {
			e.ID, e.Filename, e.IsRaw = p.ID, p.Filename, p.IsRaw
			e.CapturedAt, e.cameraID = p.CapturedAt, p.cameraID
			p = e
		}
		if p.cameraID != "" {
			name, known := cameras[p.cameraID]
			if !known {
				cam, err := src.GetCamera(ctx, p.cameraID)
				if err != nil && !errors.Is(err, store.ErrNotFound) {
					return nil, err
				}
				// Lúc ghi đã kiểm máy thuộc chủ buổi chụp, nhưng đọc vẫn phải kiểm
				// lại: một id lạ không được làm lộ model máy của người khác.
				if err == nil && cam.UserID == ownerID {
					name = cam.Model
				}
				cameras[p.cameraID] = name
			}
			p.Camera = name
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Photo) int {
		if c := a.CapturedAt.Compare(b.CapturedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}
