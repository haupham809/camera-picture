// Package preset quản lý preset màu của người dùng.
//
// Người dùng gửi file .cube; server chuyển sang hald PNG bằng CÙNG đường code với
// cmd/lutconv. Không để client tự chuyển: hai bản chuyển đổi khác nhau là hai màu
// khác nhau, và không có thông báo lỗi nào — xem docs/hald-lut-format.md.
package preset

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrNotFound dùng chung cho không tồn tại, đã xoá, và của người khác: ba
	// trường hợp phải trông giống hệt nhau với người gọi.
	ErrNotFound = errors.New("không tìm thấy preset")
	// ErrInvalid bọc mọi lỗi do dữ liệu người dùng gửi. Nội dung hiển thị được.
	ErrInvalid = errors.New("preset không hợp lệ")
	// ErrLimit: người dùng đã có đủ số preset tối đa.
	ErrLimit = errors.New("đã đạt số preset tối đa")
	// ErrNoLUT: preset có thật nhưng chỉ gồm các thanh chỉnh (Basic). Bọc ErrNotFound
	// vì với hầu hết người gọi thì "không có LUT" là một; riêng bộ kết xuất phải phân
	// biệt, nếu không ảnh dùng preset này sẽ bị báo nhầm là preset đã xoá.
	ErrNoLUT = fmt.Errorf("%w: preset không có LUT", ErrNotFound)
)

// Preset là phần mô tả. Cố ý KHÔNG chứa PNG: danh sách 100 preset mà kéo theo ảnh
// là hàng chục MB cho một màn hình chỉ hiện tên.
type Preset struct {
	ID     string
	UserID string
	Name   string
	// Version là phiên bản CẤU TRÚC (protocol.PresetVersion), không phải số lần sửa.
	Version int
	// Basic là bộ thanh chỉnh màu người dùng lưu lại, cùng khoá và đơn vị với
	// Edit.overrides (docs/adjustments.md). nil nghĩa là preset LUT (trừ khi có
	// đường cong — xem IsLook).
	Basic map[string]float64
	// Đường cong tông màu, cùng khoá và đơn vị với Edit.overrides. Vắng là y = x.
	ToneCurve      [][2]float64
	ToneCurveRed   [][2]float64
	ToneCurveGreen [][2]float64
	ToneCurveBlue  [][2]float64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// HasToneCurve cho biết preset có ít nhất một đường cong không rỗng.
func (p Preset) HasToneCurve() bool {
	return len(p.ToneCurve) > 0 || len(p.ToneCurveRed) > 0 ||
		len(p.ToneCurveGreen) > 0 || len(p.ToneCurveBlue) > 0
}

// IsLook: preset mang màu chỉnh (thanh và/hoặc đường cong), không có LUT.
func (p Preset) IsLook() bool { return p.Basic != nil || p.HasToneCurve() }

// LUT là ảnh hald đã mã hoá PNG kèm dấu vân tay nội dung.
type LUT struct {
	PNG    []byte
	SHA256 string
}

// Repo lưu preset. Mọi hàm đều nhận userID để không có đường nào đọc preset theo
// id mà quên lọc chủ sở hữu.
//
// Id sai định dạng cho ErrNotFound (Owns: false), không phải lỗi hệ thống.
type Repo interface {
	// List trả preset chưa xoá, cũ trước mới sau.
	List(ctx context.Context, userID string) ([]Preset, error)
	// Create trả ErrLimit nếu người dùng đã có maxPerUser preset chưa xoá. Đếm và
	// chèn phải nguyên tử: hai request song song không được cùng lọt qua.
	Create(ctx context.Context, p Preset, l LUT, maxPerUser int) error
	Rename(ctx context.Context, userID, id, name string, at time.Time) (Preset, error)
	// Delete là xoá mềm.
	Delete(ctx context.Context, userID, id string, at time.Time) error
	// LUTTag trả dấu vân tay mà không đọc PNG. Cả hai trả ErrNoLUT cho preset Basic.
	LUTTag(ctx context.Context, userID, id string) (string, error)
	LUT(ctx context.Context, userID, id string) (LUT, error)
	// Owns cho biết preset thuộc về người dùng, KỂ CẢ khi đã xoá mềm.
	//
	// Ảnh đã chỉnh vẫn giữ presetId cũ, và client gửi lại nguyên id đó mỗi lần đổi
	// sao hay cờ. Từ chối preset đã xoá là khiến mọi ảnh từng dùng nó không chấm
	// sao được nữa, và chặn các chỉnh sửa offline xếp hàng từ trước lúc xoá.
	Owns(ctx context.Context, userID, id string) (bool, error)
}

// ValidID chỉ nhận UUID dạng chuẩn, chữ thường.
//
// Postgres còn nhận chữ hoa, ngoặc nhọn, và dạng không gạch nối. Để lọt các dạng
// đó thì cùng một preset có nhiều cách viết, và client so chuỗi sẽ thấy khác nhau.
func ValidID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}
