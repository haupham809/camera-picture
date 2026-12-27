package look

import (
	"errors"
	"testing"

	"github.com/hauph/camera/backend/internal/protocol"
)

// Tối góc và hạt phim là một phần look: chọn tuỳ chọn này cho ảnh cũng là "đã
// chọn màu riêng", và màu buổi chụp nhận đúng khoảng giá trị (grainAmount ≥ 0).
func TestVignetteGrainLook(t *testing.T) {
	ok := protocol.Look{Overrides: map[string]any{
		"vignetteAmount": -1.0, "vignetteMidpoint": 1.0, "vignetteRoundness": -1.0, "vignetteFeather": 1.0,
		"grainAmount": 0.0, "grainSize": -1.0, "grainRoughness": 1.0,
	}}
	if err := Check(ok); err != nil {
		t.Errorf("giá trị trong khoảng bị từ chối: %v", err)
	}
	for _, o := range []map[string]any{
		{"grainAmount": -0.01}, {"grainAmount": 1.01}, {"vignetteAmount": 1.01},
		{"vignetteMidpoint": -1.1}, {"grainSize": 2.0}, {"grainRoughness": "0.5"},
	} {
		if err := Check(protocol.Look{Overrides: o}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v, muốn ErrInvalid", o, err)
		}
	}
	e := protocol.EditRecord{Overrides: map[string]any{"vignetteAmount": 0.5}}
	if !HasColor(e) {
		t.Error("chỉ kéo tối góc vẫn là màu riêng của ảnh")
	}
	session := &protocol.Look{PresetID: "phim", Overrides: map[string]any{"amount": 0.6, "exposure": 0.5}}
	got := Effective(protocol.ImageRecord{Look: session}, e)
	if got.PresetID != "" || got.Overrides["vignetteAmount"] != 0.5 {
		t.Errorf("màu riêng có tối góc phải thay màu buổi chụp: %+v", got)
	}
}
