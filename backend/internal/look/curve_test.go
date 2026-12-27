package look

import (
	"errors"
	"testing"

	"github.com/hauph/camera/backend/internal/protocol"
)

func TestHasColorToneCurve(t *testing.T) {
	for name, overrides := range map[string]map[string]any{
		"đường tổng":   {"toneCurve": []any{[]any{0.0, 0.0}, []any{0.5, 0.6}, []any{1.0, 1.0}}},
		"kênh đỏ":      {"toneCurveRed": []any{[]any{0.0, 0.0}, []any{1.0, 1.0}}},
		"kênh lục":     {"toneCurveGreen": [][2]float64{{0, 0}, {1, 1}}},
		"kênh lam":     {"toneCurveBlue": []any{}},
		"đường thẳng":  {"toneCurve": []any{[]any{0.0, 0.0}, []any{1.0, 1.0}}},
		"kèm thanh cũ": {"toneCurve": []any{[]any{0.0, 0.0}, []any{1.0, 1.0}}, "exposure": 0.0},
	} {
		if !HasColor(protocol.EditRecord{Overrides: overrides}) {
			t.Errorf("%s: phải tính là màu riêng", name)
		}
	}
	for name, overrides := range map[string]map[string]any{
		"sai kiểu": {"toneCurve": "x"},
		"số":       {"toneCurve": 1.0},
		"nil":      {"toneCurve": nil},
		"khoá lạ":  {"toneCurveGold": []any{}},
	} {
		if HasColor(protocol.EditRecord{Overrides: overrides}) {
			t.Errorf("%s: không phải màu riêng", name)
		}
	}
}

func TestCheckToneCurve(t *testing.T) {
	ok := protocol.Look{Overrides: map[string]any{
		"toneCurve":      []any{[]any{0.0, 0.0}, []any{0.5, 0.65}, []any{1.0, 1.0}},
		"toneCurveRed":   []any{},
		"toneCurveGreen": [][2]float64{{0, 0.05}, {1, 0.95}},
	}}
	if err := Check(ok); err != nil {
		t.Errorf("đường cong hợp lệ bị từ chối: %v", err)
	}
	// Effective giữ nguyên đường cong khi ảnh không có màu riêng.
	im := protocol.ImageRecord{Look: &ok}
	if got := Effective(im, protocol.EditRecord{}); len(got.Overrides["toneCurve"].([]any)) != 3 {
		t.Errorf("mất đường cong của màu buổi: %+v", got)
	}
	for name, o := range map[string]map[string]any{
		"một điểm":          {"toneCurve": []any{[]any{0.0, 0.0}}},
		"quá 8 điểm":        {"toneCurve": [][2]float64{{0, 0}, {.1, .1}, {.2, .2}, {.3, .3}, {.4, .4}, {.5, .5}, {.6, .6}, {.7, .7}, {1, 1}}},
		"x ngoài":           {"toneCurve": [][2]float64{{-0.1, 0}, {1, 1}}},
		"y ngoài":           {"toneCurve": [][2]float64{{0, 0}, {1, 1.1}}},
		"x không tăng":      {"toneCurve": [][2]float64{{0, 0}, {0.5, 0.5}, {0.5, 0.6}, {1, 1}}},
		"x giảm":            {"toneCurve": [][2]float64{{0, 0}, {0.6, 0.5}, {0.4, 0.6}, {1, 1}}},
		"sai kiểu điểm":     {"toneCurve": []any{[]any{"0", 0.0}, []any{1.0, 1.0}}},
		"sai kiểu mảng":     {"toneCurve": "x"},
		"khoá kênh sai":     {"toneCurveRed": 1.0},
		"điểm thiếu toạ độ": {"toneCurve": []any{[]any{0.0}, []any{1.0, 1.0}}},
	} {
		if err := Check(protocol.Look{Overrides: o}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, muốn ErrInvalid", name, err)
		}
	}
}
