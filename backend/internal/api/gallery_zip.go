package api

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

// galleryOpener là gallery.Deps.Open: đọc file mà galleryURL sẽ cấp URL cho khách,
// kể cả ảnh trên Drive mà server đọc hộ được.
func (s *Server) galleryOpener(files ServerFiles) func(context.Context, string, string, protocol.AssetTier) (io.ReadCloser, error) {
	return func(ctx context.Context, ownerID, imageID string, tier protocol.AssetTier) (io.ReadCloser, error) {
		im, err := s.store.GetImage(ctx, imageID)
		if errors.Is(err, store.ErrNotFound) {
			return nil, gallery.ErrUnavailable
		}
		if err != nil {
			return nil, err
		}
		ref, ok := exportImage("", im, protocol.EditRecord{}, files.Ref).Assets[tier]
		if !ok || ref == "" || im.Deleted {
			return nil, gallery.ErrUnavailable
		}
		rc, err := files.Open(ctx, ownerID, ref)
		if err != nil {
			return nil, galleryErr(err)
		}
		return rc, nil
	}
}

// onceBulk dựng ảnh cho ZIP. Dùng cache sẵn có nhưng không ghi thêm và không đổi thứ
// tự: một album vài trăm ảnh sẽ đẩy sạch những ảnh khách khác đang xem.
//
// Mọi ZIP chung nhau một suất trong galleryRenderers, nên người đang xem luôn còn suất.
func (g *galleryRenderer) onceBulk(ctx context.Context, key string, fn func(context.Context) ([]byte, error)) (data []byte, err error) {
	g.mu.Lock()
	if e, ok := g.entries[key]; ok {
		g.mu.Unlock()
		return e.Value.(*cached).data, nil
	}
	g.mu.Unlock()

	for _, slot := range []chan struct{}{g.bulk, g.slots} {
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	defer func() {
		// Một file hỏng chỉ được làm thiếu ảnh đó, không làm hỏng cả ZIP.
		if p := recover(); p != nil {
			data, err = nil, fmt.Errorf("panic khi dựng ảnh album: %v", p)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, galleryTimeout)
	defer cancel()
	return fn(ctx)
}
