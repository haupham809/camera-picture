package export

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/imaging/geometry"
	"github.com/hauph/camera/backend/internal/imaging/jpegmeta"
	"github.com/hauph/camera/backend/internal/provenance"
)

// ErrPresetGone: preset của ảnh đã bị xoá. Nằm trong một lỗi Permanent.
var ErrPresetGone = errors.New("preset không còn")

// Renderer đọc file nguồn, áp chỉnh sửa và trả JPEG. Tách khỏi Worker để album cho
// khách hiện đúng những màu mà bản xuất sẽ có — cùng một đường tính, không phải hai.
type Renderer struct {
	Objects Objects
	// LUTs là nil thì ảnh có preset sẽ HỎNG chứ không lặng lẽ bỏ LUT.
	LUTs   LUTs
	Limits Limits
	// Delivery là nil thì bản dựng không mang thông tin giao ảnh — dùng cho ảnh
	// xem trước trong album cho khách, nơi không được lộ email của nhiếp ảnh gia.
	Delivery DeliveryProfiles
	// Provenance là nil thì bản xuất không mang chữ ký nguồn gốc (chưa cấu hình
	// khoá, hoặc đường dựng ảnh album không đi qua đây).
	Provenance *provenance.Keyring
	// Now lấy thời điểm xuất ghi vào manifest; nil dùng time.Now.
	Now func() time.Time
}

// Render dựng ảnh từ file tại key với các chỉnh sửa trong p.
func (r Renderer) Render(ctx context.Context, userID, key string, p Payload) (Rendered, error) {
	return r.render(ctx, userID, p, func() ([]byte, int, error) {
		src, err := r.read(ctx, userID, key)
		return src, 0, err
	})
}

// render tách riêng cách lấy file nguồn: read trả JPEG và hướng ảnh dự phòng.
func (r Renderer) render(ctx context.Context, userID string, p Payload, read func() ([]byte, int, error)) (Rendered, error) {
	opt := RenderOptions{
		Adjust:        adjust.FromOverrides(p.Overrides),
		Crop:          geometry.FromOverrides(p.Overrides),
		LongEdge:      p.LongEdge,
		Quality:       p.Quality,
		Watermark:     p.Watermark,
		WatermarkLogo: p.WatermarkLogo,
		Trace:         p.Trace,
		ImageID:       p.ImageID,
	}
	if p.PresetID != "" && opt.Adjust.Amount > 0 {
		if r.LUTs == nil {
			return Rendered{}, Permanent("máy chủ chưa bật preset nên không kết xuất được ảnh này", nil)
		}
		hald, err := r.LUTs.HaldPNG(ctx, userID, p.PresetID)
		if errors.Is(err, ErrNotFound) {
			return Rendered{}, Permanent("preset của ảnh này đã bị xoá — hãy chọn preset khác rồi xuất lại", ErrPresetGone)
		}
		if err != nil {
			return Rendered{}, fmt.Errorf("đọc preset: %w", err)
		}
		if hald != nil {
			if opt.LUT, err = cubeFromHald(hald); err != nil {
				return Rendered{}, Permanent("preset của ảnh này bị hỏng", err)
			}
		}
	}

	src, orientation, err := read()
	if err != nil {
		return Rendered{}, err
	}
	opt.Orientation = orientation
	out, err := Render(ctx, src, opt, r.Limits)
	if err != nil || r.Delivery == nil {
		return out, err
	}
	d, err := r.Delivery.DeliveryProfile(ctx, userID)
	if err != nil {
		return Rendered{}, fmt.Errorf("đọc hồ sơ giao ảnh: %w", err)
	}
	if d == nil {
		return out, nil
	}
	if d.Meta != nil && !d.Meta.IsEmpty() {
		data, err := jpegmeta.Insert(out.Data, *d.Meta)
		if err != nil {
			if errors.Is(err, jpegmeta.ErrTooLarge) {
				return Rendered{}, Permanent("hồ sơ giao ảnh quá dài để nhúng vào ảnh xuất — hãy rút ngắn trong Cài đặt rồi xuất lại", err)
			}
			return Rendered{}, Permanent("không nhúng được thông tin giao ảnh vào ảnh xuất", err)
		}
		out.Data = data
	}
	if d.Provenance && r.Provenance != nil && r.Provenance.Active() {
		if err := r.embedProvenance(&out, p, d.Meta); err != nil {
			return Rendered{}, err
		}
	}
	return out, nil
}

// embedProvenance ký ảnh SAU khi đã chèn metadata giao ảnh, để digest tính trên
// đúng pixel khách nhận và manifest nằm ngoài phần metadata có thể bị thay thế.
func (r Renderer) embedProvenance(out *Rendered, p Payload, meta *jpegmeta.Metadata) error {
	digest, err := provenance.DigestJPEG(out.Data)
	if err != nil {
		return Permanent("không tính được digest cho chữ ký nguồn gốc ảnh xuất", err)
	}
	now := time.Now
	if r.Now != nil {
		now = r.Now
	}
	studio := ""
	if meta != nil {
		studio = meta.Creator
	}
	m, err := r.Provenance.Build(studio, p.SessionID, p.ImageID, now().UTC(), digest)
	if err != nil {
		return Permanent("không ký được nguồn gốc ảnh xuất", err)
	}
	data, err := provenance.Embed(out.Data, m)
	if err != nil {
		return Permanent("không nhúng được chữ ký nguồn gốc vào ảnh xuất", err)
	}
	out.Data = data
	return nil
}

func (r Renderer) read(ctx context.Context, userID, key string) ([]byte, error) {
	rc, err := r.open(ctx, userID, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return r.readAll(rc)
}

func (r Renderer) open(ctx context.Context, userID, key string) (io.ReadCloser, error) {
	rc, err := r.Objects.Open(ctx, userID, key)
	if errors.Is(err, ErrNotFound) {
		return nil, Permanent("không tìm thấy file nguồn trên máy chủ", err)
	}
	if err != nil {
		return nil, fmt.Errorf("mở file nguồn: %w", err)
	}
	return rc, nil
}

func (r Renderer) readAll(rc io.Reader) ([]byte, error) {
	// Đọc dư một byte để nhận ra file vượt giới hạn thay vì xử lý bản bị cắt.
	data, err := io.ReadAll(io.LimitReader(rc, r.Limits.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("đọc file nguồn: %w", err)
	}
	return data, nil
}

// Changes báo payload có làm ảnh khác bản gốc không. Không thì khỏi kết xuất.
func (p Payload) Changes() bool {
	a := adjust.FromOverrides(p.Overrides)
	return p.Watermark != "" || p.WatermarkLogo != nil || len(p.Trace) > 0 || !a.IsNeutral() || (p.PresetID != "" && a.Amount > 0) ||
		!geometry.FromOverrides(p.Overrides).IsNeutral()
}
