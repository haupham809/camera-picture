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
	// ErrLimit: thư viện (cá nhân hoặc studio) đã đạt giới hạn số preset/dung lượng.
	ErrLimit = errors.New("đã đạt giới hạn preset")
	// ErrNoLUT: preset có thật nhưng chỉ gồm các thanh chỉnh (Basic). Bọc ErrNotFound
	// vì với hầu hết người gọi thì "không có LUT" là một; riêng bộ kết xuất phải phân
	// biệt, nếu không ảnh dùng preset này sẽ bị báo nhầm là preset đã xoá.
	ErrNoLUT = fmt.Errorf("%w: preset không có LUT", ErrNotFound)
)

// Scope phân biệt preset cá nhân (API /v1/presets) với preset trong thư viện dùng
// chung của studio (API /v1/studio/presets). Với studio, UserID là tài khoản gốc
// của studio (studio_owner_id).
type Scope string

const (
	ScopePersonal Scope = "personal"
	ScopeStudio   Scope = "studio"
)

// Valid kiểm giá trị scope đến từ bên ngoài.
func (s Scope) Valid() bool { return s == ScopePersonal || s == ScopeStudio }

const (
	// MaxStudioPresets chặn thư viện studio phình vô hạn như MaxPerUser của cá nhân.
	MaxStudioPresets = 100
	// MaxStudioLUTBytes chặn tổng dung lượng PNG hald của thư viện studio: mỗi LUT
	// 65³ gần 1MB, không chặn thì một studio có thể nhồi hàng trăm MB vào cơ sở dữ liệu.
	MaxStudioLUTBytes = 64 << 20
)

// Preset là phần mô tả. Cố ý KHÔNG chứa PNG: danh sách 100 preset mà kéo theo ảnh
// là hàng chục MB cho một màn hình chỉ hiện tên.
type Preset struct {
	ID     string
	UserID string
	// Scope rỗng được coi là ScopePersonal khi ghi; khi đọc luôn rõ 'personal'/'studio'.
	Scope Scope
	Name  string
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
	// List trả preset cá nhân chưa xoá, cũ trước mới sau.
	List(ctx context.Context, userID string) ([]Preset, error)
	// ListStudio trả preset chưa xoá trong thư viện studio, cũ trước mới sau.
	ListStudio(ctx context.Context, ownerID string) ([]Preset, error)
	// Create thêm preset cá nhân, trả ErrLimit nếu người dùng đã có maxPerUser
	// preset cá nhân chưa xoá. Đếm và chèn phải nguyên tử: hai request song song
	// không được cùng lọt qua.
	Create(ctx context.Context, p Preset, l LUT, maxPerUser int) error
	// CreateStudio thêm preset vào thư viện studio, chặn cả maxCount lẫn tổng
	// maxBytes dung lượng PNG LUT trong cùng một bước nguyên tử.
	CreateStudio(ctx context.Context, p Preset, l LUT, maxCount int, maxBytes int64) error
	// Rename chỉ đổi tên preset cá nhân đang sống.
	Rename(ctx context.Context, userID, id, name string, at time.Time) (Preset, error)
	// UpdateStudio đổi tên, và khi replace thì thay cả body/LUT, preset trong thư
	// viện studio. replace=false giữ nguyên nội dung màu. Thay LUT vẫn phải giữ
	// tổng dung lượng thư viện không vượt maxBytes.
	UpdateStudio(ctx context.Context, ownerID, id, name string, p Preset, l LUT, replace bool, maxBytes int64, at time.Time) (Preset, error)
	// Delete là xoá mềm preset cá nhân.
	Delete(ctx context.Context, userID, id string, at time.Time) error
	// DeleteStudio là xoá mềm preset trong thư viện studio.
	DeleteStudio(ctx context.Context, ownerID, id string, at time.Time) error
	// Publish chuyển preset cá nhân đang sống thành preset studio, kiểm giới hạn
	// thư viện studio. Đã là preset studio thì trả nguyên (idempotent). Không có,
	// đã xoá hoặc của người khác trả ErrNotFound.
	Publish(ctx context.Context, ownerID, id string, at time.Time, maxCount int, maxBytes int64) (Preset, error)
	// Unpublish chuyển preset studio đang sống trở lại cá nhân. Đã là preset cá
	// nhân thì trả nguyên (idempotent). Không có/đã xoá/của người khác là ErrNotFound.
	Unpublish(ctx context.Context, ownerID, id string, at time.Time) (Preset, error)
	// LUTTag trả dấu vân tay mà không đọc PNG. Cả hai trả ErrNoLUT cho preset Basic.
	// LUT/LUTTag tra được cả hai scope: bộ kết xuất và ảnh cũ cần LUT của preset
	// studio y như preset cá nhân.
	LUTTag(ctx context.Context, userID, id string) (string, error)
	LUT(ctx context.Context, userID, id string) (LUT, error)
	// LUTStudioTag/LUTStudio chỉ tra preset đang sống trong thư viện studio.
	LUTStudioTag(ctx context.Context, ownerID, id string) (string, error)
	LUTStudio(ctx context.Context, ownerID, id string) (LUT, error)
	// Owns cho biết preset thuộc về người dùng (bất kể scope), KỂ CẢ khi đã xoá mềm.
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
