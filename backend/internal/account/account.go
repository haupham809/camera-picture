// Package account xoá tài khoản và trả lại dữ liệu cho chủ của nó.
//
// Tách khỏi auth vì việc này chạm vào mọi bảng của người dùng, còn auth chỉ trả lời "đây
// có đúng là họ không". Việc xác nhận lại danh tính nằm ở auth.Service.ConfirmIdentity và
// PHẢI chạy trước Delete.
package account

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound: tài khoản không có, hoặc vừa bị xoá bởi một request khác.
var ErrNotFound = errors.New("không tìm thấy tài khoản")

// Repo xoá tài khoản.
type Repo interface {
	// Delete xoá người dùng cùng mọi thứ thuộc về họ, TRỌN VẸN hoặc không gì cả.
	//
	// Sau khi trả về nil: mọi phiên và link chia sẻ mất hiệu lực; file managed đã nằm
	// trong hàng đợi dọn; file trên Drive không bị đụng tới; mã giao dịch mua vẫn không
	// dùng được cho tài khoản khác.
	Delete(ctx context.Context, userID string) error
}

// Exporter ghi dữ liệu của người dùng ra JSON, dòng tới đâu ghi tới đó.
//
// Lỗi giữa chừng để lại JSON cụt; người gọi phải cắt kết nối chứ không kết thúc bình
// thường, nếu không người dùng cầm một file thiếu mà tưởng là đủ.
type Exporter interface {
	Export(ctx context.Context, userID string, w io.Writer) error
}

// Eraser xoá phần dữ liệu của một người dùng trong một kho.
type Eraser func(ctx context.Context, userID string) error

// MemRepo ghép các kho trong bộ nhớ, cho test và chế độ chạy không có Postgres. Không
// nguyên tử như bản Postgres, nhưng các kho đó không có đường nào hỏng.
type MemRepo struct {
	users Eraser
	rest  []Eraser
}

// NewMemRepo: users chạy trước và trả ErrNotFound khi không có người dùng này.
func NewMemRepo(users Eraser, rest ...Eraser) *MemRepo { return &MemRepo{users, rest} }

func (m *MemRepo) Delete(ctx context.Context, userID string) error {
	if err := m.users(ctx, userID); err != nil {
		return err
	}
	for _, erase := range m.rest {
		if err := erase(ctx, userID); err != nil {
			return err
		}
	}
	return nil
}

var _ Repo = (*MemRepo)(nil)
