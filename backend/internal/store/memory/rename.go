package memory

import (
	"context"
	"fmt"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/rename"
	"github.com/hauph/camera/backend/internal/store"
)

// RenameImages đổi tên một tập ảnh của buổi chụp trong một lần giữ khoá: mọi
// kiểm tra chạy xong TRƯỚC khi ghi, nên không có chuyện đổi nửa lô.
func (s *Store) RenameImages(_ context.Context, sessionID string, req protocol.RenameImagesRequest) ([]protocol.RenamedImage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[sessionID]
	if !ok {
		return nil, store.ErrNotFound
	}
	start, err := rename.NormalizeStart(req.Start)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	wanted := make(map[string]bool, len(req.ImageIDs))
	for _, id := range req.ImageIDs {
		wanted[id] = true
	}

	var live []*imageRow
	found := map[string]bool{}
	for id, row := range s.images {
		if row.sessionID != sessionID || row.rec.Deleted {
			continue
		}
		live = append(live, row)
		if wanted[id] {
			found[id] = true
		}
	}
	// Id không thuộc buổi này, không tồn tại, hoặc đã xoá mềm đều nhận cùng một lỗi:
	// phân biệt chúng là cho phép dò id của ảnh người khác.
	for id := range wanted {
		if !found[id] {
			return nil, fmt.Errorf("%w: imageId không thuộc buổi chụp hoặc đã xoá", store.ErrInvalidInput)
		}
	}

	selected := map[string]bool{}
	var images []rename.Image
	for _, row := range live {
		if len(wanted) > 0 && !wanted[row.rec.ID] {
			continue
		}
		selected[row.rec.ID] = true
		images = append(images, rename.Image{
			ID: row.rec.ID, Filename: row.rec.Filename, CapturedAt: row.rec.CapturedAt,
		})
	}
	rename.Sort(images)

	changes, err := rename.Eval(req.Pattern, sess.Name, start, images)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", store.ErrInvalidInput, err)
	}

	// Tên của ảnh KHÔNG nằm trong lô vẫn đang chiếm chỗ. Tên cũ của chính các ảnh
	// trong lô thì được giải phóng trong cùng thao tác nguyên tử này.
	outside := map[string]bool{}
	for _, row := range live {
		if !selected[row.rec.ID] {
			outside[row.rec.Filename] = true
		}
	}

	type pending struct {
		id   string
		name string
	}
	var todo []pending
	out := make([]protocol.RenamedImage, 0, len(changes))
	for _, ch := range changes {
		if outside[ch.NewFilename] {
			return nil, fmt.Errorf("%w: tên %q đã được một ảnh khác trong buổi chụp dùng", store.ErrConflict, ch.NewFilename)
		}
		if ch.OldFilename == ch.NewFilename {
			continue
		}
		todo = append(todo, pending{id: ch.ID, name: ch.NewFilename})
		out = append(out, protocol.RenamedImage{
			ID: ch.ID, OldFilename: ch.OldFilename, NewFilename: ch.NewFilename,
		})
	}
	if len(todo) == 0 {
		return out, nil
	}

	// Đã qua mọi kiểm tra: giờ mới ghi. Thứ tự cấp revision trùng thứ tự trả về.
	now := s.now()
	for _, p := range todo {
		row := s.images[p.id]
		row.rec.Filename = p.name
		row.rec.Revision = s.nextRevision(sess)
		row.rec.UpdatedAt = now
	}
	return out, nil
}
