package preset_test

import (
	"context"
	"errors"
	"testing"

	"github.com/hauph/camera/backend/internal/preset"
)

// Preset Basic nhận bảy khoá tối góc/hạt phim, và grainAmount không nhận số âm
// dù các thanh còn lại đối xứng.
func TestCreateBasicVignetteGrain(t *testing.T) {
	ctx := context.Background()
	svc := preset.NewService(preset.NewMemRepo(), nil)
	p, err := svc.CreateBasic(ctx, "u", "Phim", map[string]float64{
		"vignetteAmount": 0.5, "vignetteMidpoint": -0.4, "vignetteRoundness": 0.2, "vignetteFeather": 0.8,
		"grainAmount": 0.3, "grainSize": -0.6, "grainRoughness": 0.1,
	})
	if err != nil || p.Basic["vignetteAmount"] != 0.5 || p.Basic["grainAmount"] != 0.3 {
		t.Fatalf("CreateBasic tối góc/hạt: %+v, %v", p, err)
	}
	for _, tc := range []struct {
		key string
		bad float64
	}{
		{"grainAmount", -0.01}, {"grainAmount", 1.01}, {"vignetteAmount", 1.01},
		{"vignetteMidpoint", -1.01}, {"grainSize", 1.01}, {"grainRoughness", -1.01},
	} {
		if _, err := svc.CreateBasic(ctx, "u", "x", map[string]float64{tc.key: tc.bad}); !errors.Is(err, preset.ErrInvalid) {
			t.Errorf("%s = %v: %v, muốn ErrInvalid", tc.key, tc.bad, err)
		}
	}
}
