package export

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/imaging/geometry"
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
	return Render(ctx, src, opt, r.Limits)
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
	return p.Watermark != "" || p.WatermarkLogo != nil || !a.IsNeutral() || (p.PresetID != "" && a.Amount > 0) ||
		!geometry.FromOverrides(p.Overrides).IsNeutral()
}
