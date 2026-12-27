// Package look quyết định màu của một tấm ảnh: màu người dùng chỉnh riêng cho nó, hay
// màu "cho ảnh chụp tiếp" của buổi chụp lúc nó được nhận.
//
// Mọi nơi dựng màu ở server (xuất ảnh, album) phải hỏi Effective thay vì đọc thẳng
// EditRecord. Bản phía app là effectiveLook trong mobile/src/state/look.ts; hai bên phải
// cùng một luật, nếu không file xuất ra khác thứ đang thấy trên màn hình.
package look

import (
	"errors"
	"fmt"
	"maps"
	"math"

	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/protocol"
)

var ErrInvalid = errors.New("màu không hợp lệ")

const amountKey = "amount"

// limits trả khoảng hợp lệ của một khoá màu trong overrides; ok = false nếu không có khoá đó.
func limits(key string) (min, max float64, ok bool) {
	if key == amountKey {
		return 0, 1, true
	}
	l := adjust.Limit(key)
	return -l, l, l > 0
}

// HasColor cho biết người dùng đã chọn màu cho riêng ảnh này chưa.
//
// Có preset, hoặc có BẤT KỲ khoá màu nào, kể cả bằng 0: `{"exposure": 0}` là "tôi muốn
// tấm này màu gốc", còn không có khoá nào là "chưa đụng tới". Chỉ có sao và cờ thì vẫn
// là chưa đụng tới màu.
func HasColor(e protocol.EditRecord) bool {
	if e.PresetID != "" {
		return true
	}
	for k, v := range e.Overrides {
		if isCurveKey(k) {
			if isCurveValue(v) {
				return true
			}
			continue
		}
		if _, _, ok := limits(k); !ok {
			continue
		}
		// Sai kiểu thì coi như không có, như adjust.FromOverrides.
		if _, ok := v.(float64); ok {
			return true
		}
	}
	return false
}

func isCurveKey(k string) bool {
	switch k {
	case "toneCurve", "toneCurveRed", "toneCurveGreen", "toneCurveBlue":
		return true
	}
	return false
}

func isCurveValue(v any) bool {
	switch v.(type) {
	case []any, [][2]float64:
		return true
	}
	return false
}

// Effective trả màu phải áp lên ảnh.
//
// Không trộn hai nguồn: ảnh đã chỉnh riêng thì màu của buổi chụp không còn tham gia, nếu
// không kéo phơi sáng về 0 lại thành phơi sáng của buổi chụp.
func Effective(im protocol.ImageRecord, e protocol.EditRecord) protocol.Look {
	if im.Look == nil || HasColor(e) {
		return protocol.Look{PresetID: e.PresetID, Overrides: e.Overrides}
	}
	// Khoá lạ của bản ghi chỉnh sửa không nói về màu, nên không được mất theo.
	o := maps.Clone(e.Overrides)
	if o == nil {
		o = make(map[string]any, len(im.Look.Overrides))
	}
	maps.Copy(o, im.Look.Overrides)
	return protocol.Look{PresetID: im.Look.PresetID, Overrides: o}
}

// Check kiểm overrides của màu buổi chụp. PresetID do tầng HTTP kiểm vì cần biết chủ.
//
// Chặt hơn chỉnh sửa của một ảnh, vốn nhận JSON tự do rồi kẹp lúc đọc: màu này được chép
// lên mọi ảnh sau đó và đi kèm mỗi lượt đồng bộ, nên khoá lạ hay dữ liệu lớn bị nhân lên
// hàng nghìn lần. Cùng khoá và đơn vị với chỉnh sửa.
func Check(l protocol.Look) error {
	if l.PresetID == "" && len(l.Overrides) == 0 {
		return fmt.Errorf("%w: chưa có preset hay chỉnh màu nào — muốn tắt thì dùng DELETE", ErrInvalid)
	}
	for k, v := range l.Overrides {
		if isCurveKey(k) {
			if _, err := adjust.StrictCurveValue(v); err != nil {
				return fmt.Errorf("%w: %s phải gồm 2..%d điểm (x, y) trong [0,1], x tăng dần",
					ErrInvalid, k, adjust.MaxToneCurvePoints)
			}
			continue
		}
		min, max, ok := limits(k)
		if !ok {
			return fmt.Errorf("%w: không có thanh chỉnh %.40q", ErrInvalid, k)
		}
		n, isNum := v.(float64)
		if !isNum || math.IsNaN(n) || n < min || n > max {
			return fmt.Errorf("%w: %s phải là số trong khoảng %g..%g", ErrInvalid, k, min, max)
		}
	}
	return nil
}
