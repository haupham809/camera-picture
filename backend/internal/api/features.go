package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/hauph/camera/backend/internal/culling"
	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/look"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
)

// Nối các tính năng nằm ở package riêng (xuất ảnh, gợi ý chọn ảnh, album cho khách)
// với store và nơi lưu trữ. Các package đó chỉ biết interface hẹp của chính chúng, nên
// mọi phép kiểm quyền sở hữu nằm ở đây hoặc trong repo của chúng.

// ObjectStore là nơi lưu trữ mà server tự đọc ghi được. miniostore.Store thoả mãn.
type ObjectStore interface {
	storage.Provider
	Open(ctx context.Context, userID, storageKey string) (io.ReadCloser, error)
	Put(ctx context.Context, userID, storageKey, contentType string, data []byte) (string, error)
}

func currentUserID(ctx context.Context) (string, bool) {
	u, ok := userFrom(ctx)
	return u.ID, ok
}

// featureRoutes đăng ký tính năng đã bật, và trả 501 cho tính năng chưa bật để giao
// diện ẩn nút thay vì tưởng nhầm 404 là "buổi chụp không tồn tại".
func (s *Server) featureRoutes(mux *http.ServeMux) {
	if s.export == nil {
		s.export = export.NewHandler(export.Deps{
			RequireAuth: s.requireAuth, UserID: currentUserID, Log: s.log,
		})
	}
	s.export.Register(mux)

	off := func(what string, patterns ...string) {
		for _, p := range patterns {
			mux.HandleFunc(p, s.requireAuth(func(w http.ResponseWriter, _ *http.Request) {
				s.notConfigured(w, what)
			}))
		}
	}
	if s.culling != nil {
		s.culling.Register(mux)
	} else {
		off("gợi ý chọn ảnh",
			"POST /v1/sessions/{sessionID}/culling/analyze", "GET /v1/sessions/{sessionID}/culling")
	}
	if s.gallery != nil {
		s.gallery.Register(mux)
	} else {
		off("chia sẻ album",
			"POST /v1/sessions/{sessionID}/shares", "GET /v1/sessions/{sessionID}/shares",
			"DELETE /v1/shares/{shareID}", "GET /v1/shares/{shareID}/feedback")
	}
}

// SetCulling bật gợi ý chọn ảnh. Người gọi tự chạy svc.Run.
func (s *Server) SetCulling(svc *culling.Service) {
	s.culling = culling.NewHandler(culling.Deps{
		Service: svc, RequireAuth: s.requireAuth, UserID: currentUserID, Log: s.log,
	})
}

// SetExport bật xuất ảnh và trả worker cho người gọi chạy.
func (s *Server) SetExport(repo export.Repo, objects ObjectStore) *export.Worker {
	lookup := exportLookup{s.store}
	w := export.NewWorker(export.Config{
		Repo: repo, Lookup: lookup, Log: s.log,
		Objects: exportObjects{objects, s.store},
		LUTs:    exportLUTs{s.presets},
		Store: func(ctx context.Context, a export.Stored) error {
			u, err := objects.Usage(ctx, a.UserID)
			if err != nil {
				return err
			}
			err = s.store.ConfirmAsset(ctx, a.ImageID, store.AssetCommit{
				Tier: a.Tier, Provider: objects.ID(), StorageKey: a.StorageKey, ByteSize: a.ByteSize,
				Width: a.Width, Height: a.Height, QuotaBytes: u.LimitBytes,
			})
			switch {
			case errors.Is(err, storage.ErrQuotaExceeded):
				return export.Permanent("Hết dung lượng lưu trữ, không lưu được bản xuất.", err)
			case errors.Is(err, store.ErrNotFound):
				return export.Permanent("Ảnh đã bị xoá trong lúc xuất.", err)
			}
			return err
		},
	})
	s.export = export.NewHandler(export.Deps{
		Repo: repo, Lookup: lookup, Wake: w.Wake,
		RequireAuth: s.requireAuth, UserID: currentUserID, Log: s.log,
	})
	return w
}

// SetGallery bật album cho khách. d chỉ cần các trường thuộc về cấu hình và repo.
//
// objects là nil thì album chỉ hiện màu gốc, không đóng dấu.
func (s *Server) SetGallery(d gallery.Deps, objects ObjectStore) error {
	d.RequireAuth, d.UserID, d.Log = s.requireAuth, currentUserID, s.log
	d.DownloadURL = s.galleryURL
	if objects != nil {
		d.Render = newGalleryRenderer(s.store, exportObjects{objects, s.store}, exportLUTs{s.presets}).render
	}
	h, err := gallery.New(d)
	if err != nil {
		return err
	}
	s.gallery = h
	return nil
}

// galleryURL cấp URL mở được bằng một GET trần từ trình duyệt của khách.
//
// Quyền xem đã do gallery kiểm: ảnh lọt qua bộ lọc của link và ownerID là chủ của link.
func (s *Server) galleryURL(ctx context.Context, ownerID, imageID string, tier protocol.AssetTier) (string, error) {
	img, err := s.store.GetImage(ctx, imageID)
	if err != nil {
		return "", err
	}
	asset, ok := img.Assets[tier]
	if !ok || img.Deleted {
		return "", gallery.ErrUnavailable
	}
	t, err := s.downloadTarget(ctx, ownerID, img, tier, asset)
	if errors.Is(err, storage.ErrProviderNotFound) || errors.Is(err, storage.ErrObjectNotFound) {
		return "", gallery.ErrUnavailable
	}
	if err != nil {
		return "", err
	}
	// Drive đòi header Authorization. Trình duyệt của khách không gửi được, và token đó
	// cũng không được phép tới tay khách.
	if len(t.Headers) > 0 {
		return "", gallery.ErrUnavailable
	}
	return t.URL, nil
}

type exportLookup struct{ store store.Store }

func (l exportLookup) Image(ctx context.Context, userID, imageID string) (export.Image, error) {
	sessionID, err := l.store.SessionOfImage(ctx, imageID)
	if err != nil {
		return export.Image{}, exportErr(err)
	}
	sess, err := l.store.GetSession(ctx, sessionID)
	if err != nil {
		return export.Image{}, exportErr(err)
	}
	if sess.UserID != userID {
		return export.Image{}, export.ErrNotFound
	}
	im, err := l.store.GetImage(ctx, imageID)
	if err != nil {
		return export.Image{}, exportErr(err)
	}
	if im.Deleted {
		return export.Image{}, export.ErrNotFound
	}
	e, err := l.store.GetEdit(ctx, imageID)
	if err != nil {
		return export.Image{}, exportErr(err)
	}
	return exportImage(sessionID, im, e), nil
}

func exportImage(sessionID string, im protocol.ImageRecord, e protocol.EditRecord) export.Image {
	color := look.Effective(im, e)
	x := export.Image{
		ID: im.ID, SessionID: sessionID, Format: im.Format, IsRaw: im.IsRaw,
		Assets:   map[protocol.AssetTier]string{},
		PresetID: color.PresetID, Overrides: color.Overrides,
		Rating: e.Rating, Flagged: e.Flagged, Rejected: e.Rejected,
	}
	for tier, a := range im.Assets {
		// Chỉ file trên hạ tầng của ta là server mở được.
		if a.Provider == string(storage.ProviderManaged) {
			x.Assets[tier] = a.StorageKey
		}
	}
	return x
}

func (l exportLookup) SessionImages(ctx context.Context, userID, sessionID string) ([]export.Image, error) {
	sess, err := l.store.GetSession(ctx, sessionID)
	if err != nil {
		return nil, exportErr(err)
	}
	if sess.UserID != userID {
		return nil, export.ErrNotFound
	}

	// Ghép theo id thay vì theo thứ tự nhận: ảnh và chỉnh sửa của nó nằm ở hai revision
	// khác nhau nên có thể rơi vào hai trang khác nhau. Một ảnh bị đổi giữa hai trang
	// cũng có thể xuất hiện hai lần, và bản sau mới là bản đúng.
	images := map[string]protocol.ImageRecord{}
	edits := map[string]protocol.EditRecord{}
	var order []string
	for since := int64(0); ; {
		page, err := l.store.Changes(ctx, sessionID, since, 500)
		if err != nil {
			return nil, exportErr(err)
		}
		for _, im := range page.Images {
			if _, seen := images[im.ID]; !seen {
				order = append(order, im.ID)
			}
			images[im.ID] = im
		}
		for _, e := range page.Edits {
			edits[e.ImageID] = e
		}
		if !page.HasMore || page.Revision <= since {
			break
		}
		since = page.Revision
	}

	out := make([]export.Image, 0, len(order))
	for _, id := range order {
		im := images[id]
		if im.Deleted {
			continue
		}
		out = append(out, exportImage(sessionID, im, edits[id]))
	}
	return out, nil
}

func exportErr(err error) error {
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, storage.ErrObjectNotFound) ||
		errors.Is(err, preset.ErrNotFound) {
		return export.ErrNotFound
	}
	return err
}

type exportObjects struct {
	ObjectStore
	store store.Store
}

func (o exportObjects) Open(ctx context.Context, userID, key string) (io.ReadCloser, error) {
	r, err := o.ObjectStore.Open(ctx, userID, key)
	return r, exportErr(err)
}

func (o exportObjects) Put(ctx context.Context, userID, key, contentType string, data []byte) (string, error) {
	// Lên lịch xoá trước khi ghi, như mọi upload khác: server chết giữa lúc ghi file và
	// lúc ghi nhận asset thì file vẫn có người dọn. ConfirmAsset gỡ lịch này.
	if err := o.store.DeferObjectDelete(ctx, o.ID(), userID, storage.UserPrefix(userID)+key,
		time.Now().Add(store.UploadGrace)); err != nil {
		return "", err
	}
	return o.ObjectStore.Put(ctx, userID, key, contentType, data)
}

type exportLUTs struct{ presets preset.Repo }

func (l exportLUTs) HaldPNG(ctx context.Context, userID, presetID string) ([]byte, error) {
	if l.presets == nil {
		return nil, export.ErrNotFound
	}
	lut, err := l.presets.LUT(ctx, userID, presetID)
	if errors.Is(err, preset.ErrNoLUT) {
		return nil, nil
	}
	return lut.PNG, exportErr(err)
}
