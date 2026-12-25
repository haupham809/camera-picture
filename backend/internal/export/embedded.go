package export

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"io"

	"github.com/hauph/camera/backend/internal/imaging/rawpreview"
	"github.com/hauph/camera/backend/internal/protocol"
)

// errNotLarger: file RAW có JPEG nhúng, nhưng nó không hơn bản JPEG server đã có.
var errNotLarger = errors.New("JPEG nhúng không lớn hơn")

// renderEmbedded dựng ảnh từ JPEG máy ảnh nhúng trong file RAW tại key, hoặc trả
// errNotLarger nếu nó không có nhiều hơn beat pixel.
func (r Renderer) renderEmbedded(ctx context.Context, userID, key string, format protocol.ImageFormat, beat int64, p Payload) (Rendered, error) {
	return r.render(ctx, userID, p, func() ([]byte, int, error) {
		return r.readEmbedded(ctx, userID, key, format, beat)
	})
}

func (r Renderer) readEmbedded(ctx context.Context, userID, key string, format protocol.ImageFormat, beat int64) ([]byte, int, error) {
	rc, err := r.open(ctx, userID, key)
	if err != nil {
		return nil, 0, err
	}
	defer rc.Close()
	raw, size, err := r.randomAccess(rc)
	if err != nil {
		return nil, 0, err
	}

	name := "RAW"
	if format != protocol.FormatUnknown {
		name = string(format)
	}
	found, err := rawpreview.Find(raw, size, rawpreview.Limits{MaxBytes: r.Limits.MaxBytes, MaxPixels: r.Limits.MaxPixels})
	switch {
	case errors.Is(err, rawpreview.ErrUnsupported):
		return nil, 0, Permanent("máy chủ không đọc được file "+name+
			" này — cần tải lên bản xem trước JPEG của ảnh", err)
	case errors.Is(err, rawpreview.ErrNoPreview):
		return nil, 0, Permanent("file "+name+" này không có ảnh JPEG nhúng dùng được, và máy chủ không giải mã RAW"+
			" — cần tải lên bản xem trước JPEG của ảnh", err)
	case err != nil:
		return nil, 0, err
	}
	if found.Pixels() <= beat {
		return nil, 0, errNotLarger
	}

	data := make([]byte, found.Length)
	if n, err := raw.ReadAt(data, found.Offset); n < len(data) {
		return nil, 0, fmt.Errorf("đọc JPEG nhúng: %w", err)
	}
	return data, found.Orientation, nil
}

// randomAccess cho phép đọc từng khoảng của file.
//
// Object của MinIO tự làm được, mỗi ReadAt là một GET có Range: từ một file RAW 60MB
// chỉ có phần cấu trúc và tấm JPEG vào bộ nhớ. Nguồn khác thì đọc hết, trong giới hạn
// của mọi file nguồn.
func (r Renderer) randomAccess(rc io.Reader) (io.ReaderAt, int64, error) {
	if ra, ok := rc.(interface {
		io.ReaderAt
		io.Seeker
	}); ok {
		size, err := ra.Seek(0, io.SeekEnd)
		if err != nil {
			return nil, 0, fmt.Errorf("đọc kích thước file nguồn: %w", err)
		}
		return ra, size, nil
	}
	data, err := r.readAll(rc)
	if err != nil {
		return nil, 0, err
	}
	if int64(len(data)) > r.Limits.MaxBytes {
		return nil, 0, Permanent("file nguồn quá lớn để kết xuất", nil)
	}
	return bytes.NewReader(data), int64(len(data)), nil
}

// pixels đo file JPEG tại key từ chính phần đầu của nó: kích thước ghi trong asset do
// app khai, có thể thiếu hoặc sai. File mất hay hỏng thì là 0, tức nguồn nào cũng hơn.
func (r Renderer) pixels(ctx context.Context, userID, key string) (int64, error) {
	rc, err := r.open(ctx, userID, key)
	var perm *permanentError
	if errors.As(err, &perm) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer rc.Close()
	cfg, err := jpeg.DecodeConfig(io.LimitReader(rc, r.Limits.MaxBytes))
	var (
		format      jpeg.FormatError
		unsupported jpeg.UnsupportedError
	)
	switch {
	case errors.As(err, &format), errors.As(err, &unsupported),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("đọc file nguồn: %w", err)
	}
	return int64(cfg.Width) * int64(cfg.Height), nil
}
