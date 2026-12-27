package preset_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/hauph/camera/backend/internal/preset"
)

func TestCreateLookToneCurve(t *testing.T) {
	ctx := context.Background()
	svc := preset.NewService(preset.NewMemRepo(), nil)
	curves := preset.ToneCurves{
		Master: [][2]float64{{0, 0}, {0.25, 0.18}, {0.75, 0.82}, {1, 1}},
		Red:    [][2]float64{{0, 0.05}, {1, 0.95}},
	}
	p, err := svc.CreateLook(ctx, "u", "Cong", map[string]float64{"exposure": 0.2}, curves)
	if err != nil {
		t.Fatalf("CreateLook: %v", err)
	}
	if !reflect.DeepEqual(p.ToneCurve, curves.Master) || !reflect.DeepEqual(p.ToneCurveRed, curves.Red) ||
		p.ToneCurveGreen != nil || p.ToneCurveBlue != nil || p.Basic["exposure"] != 0.2 || !p.IsLook() {
		t.Errorf("preset = %+v", p)
	}
	// Đổi mảng gốc sau khi lưu không được đụng vào preset.
	curves.Master[1][1] = 0.99
	if p.ToneCurve[1][1] != 0.18 {
		t.Error("preset giữ tham chiếu tới mảng của bên gọi")
	}
	// Chỉ có đường cong, không có thanh.
	only, err := svc.CreateLook(ctx, "u", "Chi cong", nil, preset.ToneCurves{Blue: [][2]float64{{0, 0}, {0.5, 0.6}, {1, 1}}})
	if err != nil || !only.IsLook() || len(only.ToneCurveBlue) != 3 || only.Basic != nil {
		t.Fatalf("preset chỉ đường cong: %+v, %v", only, err)
	}
	// Không có gì để lưu.
	if _, err := svc.CreateLook(ctx, "u", "Rong", map[string]float64{}, preset.ToneCurves{}); !errors.Is(err, preset.ErrInvalid) {
		t.Errorf("rỗng: %v, muốn ErrInvalid", err)
	}
	// Đường cong sai bị từ chối: số điểm, khoảng, thứ tự.
	bad := []preset.ToneCurves{
		{Master: [][2]float64{{0, 0}}},
		{Master: [][2]float64{{0, 0}, {.1, .1}, {.2, .2}, {.3, .3}, {.4, .4}, {.5, .5}, {.6, .6}, {.7, .7}, {1, 1}}},
		{Red: [][2]float64{{0, 0}, {1, 1.2}}},
		{Green: [][2]float64{{0, -0.1}, {1, 1}}},
		{Blue: [][2]float64{{0, 0}, {0.5, 0.5}, {0.4, 0.6}, {1, 1}}},
		{Master: [][2]float64{{0, 0}, {0.5, 0.6}, {0.5, 0.7}, {1, 1}}},
	}
	for i, c := range bad {
		if _, err := svc.CreateLook(ctx, "u", "x", map[string]float64{"exposure": 0.1}, c); !errors.Is(err, preset.ErrInvalid) {
			t.Errorf("sai #%d: %v, muốn ErrInvalid", i, err)
		}
	}
}
