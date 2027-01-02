package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/albumlayout"
	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/authz"
	"github.com/hauph/camera/backend/internal/culling"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/imaging/jpegmeta"
	"github.com/hauph/camera/backend/internal/look"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/recipe"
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
			Recipes: s.recipes, RequireAuth: s.requireAuth, UserID: currentUserID, Log: s.log,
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
			"DELETE /v1/shares/{shareID}", "GET /v1/shares/{shareID}/feedback",
			"GET /v1/me/watermark-logo", "PUT /v1/me/watermark-logo", "DELETE /v1/me/watermark-logo",
			"GET /v1/me/album-branding", "PUT /v1/me/album-branding", "DELETE /v1/me/album-branding",
			"PUT /v1/me/album-branding/logo", "DELETE /v1/me/album-branding/logo",
			"PUT /v1/me/album-branding/cover", "DELETE /v1/me/album-branding/cover",
			"GET /v1/shares/{shareID}/receipts", "POST /v1/shares/{shareID}/receipts/{receiptID}/reopen",
			"GET /v1/shares/{shareID}/receipt/pdf",
			"GET /v1/me/photo-orders", "PUT /v1/me/photo-orders",
			"GET /v1/sessions/{sessionID}/photo-orders",
			"GET /v1/shares/{shareID}/photo-orders", "GET /v1/shares/{shareID}/photo-orders/{orderID}",
			"POST /v1/shares/{shareID}/photo-orders/{orderID}/status",
			"PUT /v1/shares/{shareID}/photo-orders/{orderID}/paid",
			"GET /v1/shares/{shareID}/photo-orders/{orderID}/lab.zip",
			"GET /v1/shares/{shareID}/photo-orders/{orderID}/sheet.csv",
			"GET /v1/shares/{shareID}/photo-orders/{orderID}/sheet.pdf",
			"GET /v1/me/photo-payments", "GET /v1/me/photo-payments/orders",
			"POST /v1/me/photo-payments/import", "POST /v1/me/photo-payments/{paymentID}/match",
			"POST /v1/leak-trace")
		mux.HandleFunc("POST /v1/payment-webhook", func(w http.ResponseWriter, _ *http.Request) {
			s.notConfigured(w, "webhook thanh toán")
		})
	}
	if s.albumLayout != nil {
		s.albumLayout.Register(mux)
	} else {
		off("dàn trang album",
			"POST /v1/sessions/{id}/album-layout", "POST /v1/sessions/{id}/album-layout/preview",
			"GET /v1/album-layouts/{id}", "GET /v1/album-layouts/{id}/pdf")
	}
	if s.booking != nil {
		s.booking.Register(mux)
	} else {
		off("đặt lịch chụp",
			"GET /v1/me/booking/settings", "PUT /v1/me/booking/settings",
			"GET /v1/booking/packages", "POST /v1/booking/packages",
			"PUT /v1/booking/packages/{packageID}", "DELETE /v1/booking/packages/{packageID}",
			"GET /v1/booking/links", "POST /v1/booking/links",
			"PATCH /v1/booking/links/{linkID}", "DELETE /v1/booking/links/{linkID}",
			"GET /v1/booking/requests", "GET /v1/booking/requests/{requestID}",
			"POST /v1/booking/requests/{requestID}/status", "PUT /v1/booking/requests/{requestID}/deposit",
			"POST /v1/booking/requests/{requestID}/convert")
	}
	if s.reports != nil {
		s.reports.Register(mux)
	} else {
		off("báo cáo doanh thu",
			"GET /v1/studios/{studioID}/reports", "GET /v1/studios/{studioID}/reports.csv")
	}
}

// SetCulling bật gợi ý chọn ảnh. Người gọi tự chạy svc.Run.
func (s *Server) SetCulling(svc *culling.Service) {
	s.culling = culling.NewHandler(culling.Deps{
		Service: svc, RequireAuth: s.requireAuth, UserID: currentUserID, Log: s.log,
		Resolve: func(ctx context.Context, r *http.Request, actorID string, write bool) (string, error) {
			action := authz.ActionRead
			if write {
				action = authz.ActionWrite
			}
			sess, _, err := s.authz.AuthorizeSession(ctx, actorID, r.PathValue("sessionID"), action)
			if err != nil {
				return "", cullingAuthzErr(err)
			}
			return sess.UserID, nil
		},
	})
}

func cullingAuthzErr(err error) error {
	switch {
	case errors.Is(err, authz.ErrNotFound):
		return culling.ErrNotFound
	case errors.Is(err, authz.ErrForbidden):
		return culling.ErrForbidden
	}
	return err
}

func exportAuthzErr(err error) error {
	switch {
	case errors.Is(err, authz.ErrNotFound):
		return export.ErrNotFound
	case errors.Is(err, authz.ErrForbidden):
		return export.ErrForbidden
	}
	return err
}

func galleryAuthzErr(err error) error {
	switch {
	case errors.Is(err, authz.ErrNotFound):
		return gallery.ErrNotFound
	case errors.Is(err, authz.ErrForbidden):
		return gallery.ErrForbidden
	}
	return err
}

// SetExportRecipes bật các route công thức xuất. Gọi trước hoặc sau SetExport đều được.
func (s *Server) SetExportRecipes(repo recipe.Repo) {
	s.recipes = repo
	if s.export != nil {
		s.export.SetRecipes(repo)
	}
}

// SetWatermarkLogos đặt nguồn logo studio cho công thức xuất. Gọi trước SetExport.
func (s *Server) SetWatermarkLogos(repo logoRepo) { s.logos = exportLogos{repo} }

// SetExport bật xuất ảnh và trả worker cho người gọi chạy.
func (s *Server) SetExport(repo export.Repo, objects ObjectStore) *export.Worker {
	files := s.Files(objects)
	lookup := exportLookup{s.store, files.Ref}
	w := export.NewWorker(export.Config{
		Repo: repo, Lookup: lookup, Log: s.log,
		Objects:    files,
		LUTs:       exportLUTs{s.presets},
		Delivery:   exportDelivery{s},
		Logos:      s.logos,
		Provenance: s.provenance,
		// Bản của công thức xuất luôn nằm ở kho của ta, không đổ sang Drive của
		// người dùng, và được dọn sau 24 giờ kể từ lúc ghi.
		PutVariant: func(ctx context.Context, userID, key string, data []byte) (string, error) {
			if err := s.store.DeferObjectDelete(ctx, objects.ID(), userID,
				storage.UserPrefix(userID)+key, time.Now().Add(export.ArtifactTTL)); err != nil {
				return "", err
			}
			return objects.Put(ctx, userID, key, "image/jpeg", data)
		},
		Store: func(ctx context.Context, a export.Stored) error {
			p, key, err := files.resolve(a.StorageKey)
			if err != nil {
				return err
			}
			quota := int64(-1)
			if storage.Has(p, storage.CapEnforcedQuota) {
				u, err := p.Usage(ctx, a.UserID)
				if err != nil {
					return err
				}
				quota = u.LimitBytes
			}
			err = s.store.ConfirmAsset(ctx, a.ImageID, store.AssetCommit{
				Tier: a.Tier, Provider: p.ID(), StorageKey: key, ByteSize: a.ByteSize,
				Width: a.Width, Height: a.Height, QuotaBytes: quota,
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
		Repo: repo, Lookup: lookup, Objects: files, Recipes: s.recipes, Wake: w.Wake,
		RequireAuth: s.requireAuth, UserID: currentUserID, Log: s.log,
		Resolve: func(ctx context.Context, r *http.Request, actorID string) (string, error) {
			id := r.PathValue("id")
			switch {
			case strings.HasPrefix(r.URL.Path, "/v1/export-recipes"):
				action := authz.ActionRead
				if r.Method != http.MethodGet {
					action = authz.ActionExport
				}
				ownerID, _, err := s.authz.AuthorizeActive(ctx, actorID, action)
				if err != nil {
					return "", exportAuthzErr(err)
				}
				return ownerID, nil
			case strings.HasPrefix(r.URL.Path, "/v1/export-runs/"):
				owners, err := s.authz.OwnersWithAction(ctx, actorID, authz.ActionRead)
				if err != nil {
					return "", exportAuthzErr(err)
				}
				for _, ownerID := range owners {
					jobs, err := repo.RunJobs(ctx, ownerID, id)
					if err != nil {
						return "", err
					}
					if len(jobs) > 0 {
						return ownerID, nil
					}
				}
				return "", export.ErrNotFound
			case strings.HasPrefix(r.URL.Path, "/v1/jobs/"):
				// Việc xuất đã gắn chủ studio; tìm trong các studio actor được xem.
				owners, err := s.authz.OwnersWithAction(ctx, actorID, authz.ActionRead)
				if err != nil {
					return "", exportAuthzErr(err)
				}
				for _, ownerID := range owners {
					if _, err := repo.Get(ctx, ownerID, id); err == nil {
						return ownerID, nil
					} else if !errors.Is(err, export.ErrNotFound) {
						return "", err
					}
				}
				return "", export.ErrNotFound
			case strings.HasPrefix(r.URL.Path, "/v1/sessions/"):
				sess, _, err := s.authz.AuthorizeSession(ctx, actorID, id, authz.ActionExport)
				if err != nil {
					return "", exportAuthzErr(err)
				}
				return sess.UserID, nil
			default:
				_, ownerID, _, err := s.authz.AuthorizeImage(ctx, actorID, id, authz.ActionExport)
				if err != nil {
					return "", exportAuthzErr(err)
				}
				return ownerID, nil
			}
		},
	})
	return w
}

// SetAlbumLayout bật dàn trang album in và trả worker cho người gọi chạy.
//
// Cùng nguồn ảnh với xuất ảnh (bản JPEG đã chỉnh màu của buổi chụp, không đóng
// dấu watermark), cùng hàng đợi jobs và cùng lớp authz studio.
func (s *Server) SetAlbumLayout(repo albumlayout.Repo, objects ObjectStore) *albumlayout.Worker {
	files := s.Files(objects)
	lookup := exportLookup{s.store, files.Ref}
	renderer := export.Renderer{Objects: files, LUTs: exportLUTs{s.presets}, Limits: export.DefaultLimits()}
	w := albumlayout.NewWorker(albumlayout.WorkerConfig{
		Repo: repo, Lookup: lookup, Log: s.log,
		Render: renderer.Render,
		// PDF là file tạm: khoá riêng theo việc, hết hạn sau 24 giờ như file của
		// công thức xuất; không ghi đè asset nào của ảnh.
		Put: func(ctx context.Context, userID, key string, data []byte) (string, error) {
			if err := s.store.DeferObjectDelete(ctx, objects.ID(), userID,
				storage.UserPrefix(userID)+key, time.Now().Add(export.ArtifactTTL)); err != nil {
				return "", err
			}
			return objects.Put(ctx, userID, key, "application/pdf", data)
		},
	})
	s.albumLayout = albumlayout.NewHandler(albumlayout.Deps{
		Repo: repo, Lookup: lookup, Objects: files, Wake: w.Wake,
		RequireAuth: s.requireAuth, UserID: currentUserID, Log: s.log,
		Resolve: func(ctx context.Context, r *http.Request, actorID string) (string, error) {
			id := r.PathValue("id")
			switch {
			case strings.HasPrefix(r.URL.Path, "/v1/album-layouts/"):
				owners, err := s.authz.OwnersWithAction(ctx, actorID, authz.ActionRead)
				if err != nil {
					return "", albumAuthzErr(err)
				}
				for _, ownerID := range owners {
					if _, err := repo.Get(ctx, ownerID, id); err == nil {
						return ownerID, nil
					} else if !errors.Is(err, albumlayout.ErrNotFound) {
						return "", err
					}
				}
				return "", albumlayout.ErrNotFound
			case strings.HasPrefix(r.URL.Path, "/v1/sessions/"):
				action := authz.ActionRead
				if r.Method == http.MethodPost && !strings.HasSuffix(r.URL.Path, "/preview") {
					action = authz.ActionExport
				}
				sess, _, err := s.authz.AuthorizeSession(ctx, actorID, id, action)
				if err != nil {
					return "", albumAuthzErr(err)
				}
				return sess.UserID, nil
			default:
				return "", albumlayout.ErrNotFound
			}
		},
	})
	return w
}

func albumAuthzErr(err error) error {
	switch {
	case errors.Is(err, authz.ErrNotFound):
		return albumlayout.ErrNotFound
	case errors.Is(err, authz.ErrForbidden):
		return albumlayout.ErrForbidden
	}
	return err
}

// logoRepo là phần đọc logo studio mà công thức xuất cần; gallery.Repo thoả mãn.
type logoRepo interface {
	WatermarkLogo(ctx context.Context, ownerID string) (gallery.WatermarkLogo, error)
}

type exportLogos struct{ repo logoRepo }

func (l exportLogos) WatermarkLogo(ctx context.Context, userID string) ([]byte, error) {
	if l.repo == nil {
		return nil, export.ErrNotFound
	}
	logo, err := l.repo.WatermarkLogo(ctx, userID)
	if errors.Is(err, gallery.ErrNotFound) {
		return nil, export.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return logo.PNG, nil
}

// SetGallery bật album cho khách. d chỉ cần các trường thuộc về cấu hình và repo.
//
// objects là nil thì album chỉ hiện màu gốc, không đóng dấu, và không có ảnh trên Drive.
func (s *Server) SetGallery(d gallery.Deps, objects ObjectStore) error {
	d.RequireAuth, d.UserID, d.Log = s.requireAuth, currentUserID, s.log
	if d.Notify == nil {
		d.Notify = s.notifier
	}
	if d.OwnerEmail == nil {
		d.OwnerEmail = s.ownerEmail
	}
	d.DownloadURL = s.galleryURL
	d.RecordAudit = func(ctx context.Context, actorID, action, targetKind, targetID string) {
		s.record(ctx, actorID, audit.Action(action), targetKind, targetID, nil)
	}
	d.Resolve = func(ctx context.Context, actorID, sessionID, shareID, action string) (string, error) {
		act := authz.ActionRead
		if action == gallery.AccessManage {
			act = authz.ActionShareManage
		}
		switch {
		case sessionID != "":
			sess, _, err := s.authz.AuthorizeSession(ctx, actorID, sessionID, act)
			if err != nil {
				return "", galleryAuthzErr(err)
			}
			return sess.UserID, nil
		case shareID != "":
			ownerID, err := d.Repo.ShareOwner(ctx, shareID)
			if err != nil {
				return "", galleryAuthzErr(err)
			}
			if _, err := s.authz.Authorize(ctx, actorID, ownerID, act); err != nil {
				return "", galleryAuthzErr(err)
			}
			return ownerID, nil
		default:
			// Route cấp tài khoản (logo, truy vết): dùng studio đang thao tác.
			ownerID, _, err := s.authz.AuthorizeActive(ctx, actorID, act)
			if err != nil {
				return "", galleryAuthzErr(err)
			}
			return ownerID, nil
		}
	}
	if objects != nil {
		files := s.Files(objects)
		g := newGalleryRenderer(s.store, files.Ref, files, exportLUTs{s.presets})
		g.traceKey = d.TraceKey
		g.logo = func(ctx context.Context, shareID string) (gallery.ShareLogo, error) {
			return d.Repo.ShareLogo(ctx, shareID)
		}
		d.Render, d.Fetch = g.render, g.fetch
		d.Open = s.galleryOpener(files)
		d.Print = newGalleryPrinter(s.store, files.Ref, files, exportLUTs{s.presets}).print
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
	if err != nil {
		return "", galleryErr(err)
	}
	// Drive đòi header Authorization. Trình duyệt của khách không gửi được, và token đó
	// cũng không được phép tới tay khách.
	if len(t.Headers) > 0 {
		return "", gallery.ErrNoDirectURL
	}
	return t.URL, nil
}

type exportLookup struct {
	store store.Store
	ref   refFunc
}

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
	out := exportImage(sessionID, im, e, l.ref)
	out.SessionName = sess.Name
	return out, nil
}

func exportImage(sessionID string, im protocol.ImageRecord, e protocol.EditRecord, ref refFunc) export.Image {
	color := look.Effective(im, e)
	x := export.Image{
		ID: im.ID, SessionID: sessionID, Format: im.Format, IsRaw: im.IsRaw,
		Assets:   map[protocol.AssetTier]string{},
		Filename: im.Filename, CapturedAt: im.CapturedAt,
		PresetID: color.PresetID, Overrides: color.Overrides,
		Rating: e.Rating, Flagged: e.Flagged, Rejected: e.Rejected,
	}
	for tier, a := range im.Assets {
		if r, ok := ref(a.Provider, a.StorageKey); ok {
			x.Assets[tier] = r
		}
	}
	// Kích thước của nguồn tốt nhất server đọc được, cùng thứ tự với Image.Source.
	tiers := []protocol.AssetTier{protocol.TierProxy, protocol.TierPreview}
	if !im.IsRaw && im.Format == protocol.FormatJPEG {
		tiers = append([]protocol.AssetTier{protocol.TierOriginal}, tiers...)
	}
	for _, t := range tiers {
		if a, ok := im.Assets[t]; ok && a.Width > 0 && a.Height > 0 {
			x.Width, x.Height = a.Width, a.Height
			break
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
		out = append(out, func() export.Image {
			x := exportImage(sessionID, im, edits[id], l.ref)
			x.SessionName = sess.Name
			return x
		}())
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

// exportDelivery đọc hồ sơ giao ảnh lúc worker kết xuất. Chỉ bản xuất (worker và
// ảnh xuất trên máy) mới nhúng hồ sơ; ảnh xem trước trong album cho khách dựng
// bằng Renderer không có Delivery nên không mang email liên hệ của nhiếp ảnh gia.
type exportDelivery struct{ s *Server }

func (d exportDelivery) DeliveryProfile(ctx context.Context, userID string) (*export.Delivery, error) {
	if d.s.profiles == nil {
		return nil, nil
	}
	p, err := d.s.profiles.Get(ctx, userID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	m := jpegmeta.Metadata{
		Creator: p.Creator, Copyright: p.Copyright, Credit: p.Credit,
		Email: p.Email, Website: p.Website, UsageTerms: p.UsageTerms,
		LicenseURL: p.LicenseURL, Caption: p.Caption,
	}
	if m.IsEmpty() && !p.Provenance {
		return nil, nil
	}
	out := &export.Delivery{Provenance: p.Provenance}
	if !m.IsEmpty() {
		out.Meta = &m
	}
	return out, nil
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
