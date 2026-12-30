package api

import (
	"context"
	"errors"
	"math"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/imaging/geometry"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

const (
	// Ảnh in cho lab: 300 DPI theo cỡ in, chặn cạnh dài để 30×45 cm không nổ RAM
	// (4500 px ≈ 254 DPI — vẫn đủ cho lab in offset).
	labPrintDPI     = 300
	labPrintMaxEdge = 4500
	labPrintQuality = 92
)

// galleryPrinter là gallery.Deps.Print: dựng ảnh in từ pipeline kết xuất ảnh
// hiện có (màu/LUT of studio) nhưng KHÔNG đóng dấu watermark, cắt giữa về đúng
// tỉ lệ cỡ in của đơn.
type galleryPrinter struct {
	store    store.Store
	ref      refFunc
	renderer export.Renderer
}

func newGalleryPrinter(st store.Store, ref refFunc, objects export.Objects, luts export.LUTs) *galleryPrinter {
	return &galleryPrinter{
		store: st, ref: ref,
		renderer: export.Renderer{Objects: objects, LUTs: luts, Limits: export.DefaultLimits()},
	}
}

func (g *galleryPrinter) print(ctx context.Context, req gallery.PrintRequest) ([]byte, error) {
	if req.WidthMM <= 0 || req.HeightMM <= 0 {
		return nil, gallery.ErrInvalid
	}
	im, err := g.store.GetImage(ctx, req.ImageID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, gallery.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if im.Deleted {
		return nil, gallery.ErrNotFound
	}
	e, err := g.store.GetEdit(ctx, req.ImageID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	x := exportImage("", im, e, g.ref)

	// Bản nguồn tốt nhất server đọc được, cùng thứ tự với Image.Source.
	src := ""
	tiers := []protocol.AssetTier{protocol.TierPreview, protocol.TierProxy}
	if !im.IsRaw && im.Format == protocol.FormatJPEG {
		tiers = append([]protocol.AssetTier{protocol.TierOriginal}, tiers...)
	}
	for _, t := range tiers {
		if k := x.Assets[t]; k != "" {
			src = k
			break
		}
	}
	if src == "" {
		return nil, gallery.ErrUnavailable
	}

	longMM := max(req.WidthMM, req.HeightMM)
	longPx := int(math.Round(float64(longMM) / 25.4 * labPrintDPI))
	if longPx > labPrintMaxEdge {
		longPx = labPrintMaxEdge
	}
	over := map[string]any{}
	for k, v := range x.Overrides {
		over[k] = v
	}
	// Ảnh in phải theo cỡ trong đơn, không theo khung cắt tự chọn của studio.
	if x.Width > 0 && x.Height > 0 {
		target := float64(req.WidthMM) / float64(req.HeightMM)
		srcAspect := float64(x.Width) / float64(x.Height)
		crop := geometry.Crop{W: 1, H: 1}
		if srcAspect > target {
			crop.W = target / srcAspect
			crop.X = (1 - crop.W) / 2
		} else {
			crop.H = srcAspect / target
			crop.Y = (1 - crop.H) / 2
		}
		over[geometry.Key] = crop.Clean()
	}
	p := export.Payload{PresetID: x.PresetID, Overrides: over, LongEdge: longPx, Quality: labPrintQuality, ImageID: req.ImageID}
	out, err := g.renderer.Render(ctx, req.OwnerID, src, p)
	if errors.Is(err, export.ErrPresetGone) {
		// Như album và bản xuất: preset đã xoá thì in với phần chỉnh còn lại.
		p.PresetID = ""
		out, err = g.renderer.Render(ctx, req.OwnerID, src, p)
	}
	if err != nil {
		if errors.Is(err, export.ErrNotFound) {
			return nil, gallery.ErrUnavailable
		}
		return nil, err
	}
	return out.Data, nil
}
