package look

import (
	"errors"
	"reflect"
	"testing"

	"github.com/hauph/camera/backend/internal/protocol"
)

// Cùng các ca với lookTests trong preview/app-test.ts: hai bên phải cùng một luật.
func TestEffective(t *testing.T) {
	session := &protocol.Look{PresetID: "phim", Overrides: map[string]any{"amount": 0.6, "exposure": 0.5}}
	for name, tc := range map[string]struct {
		look *protocol.Look
		edit protocol.EditRecord
		want protocol.Look
	}{
		"chưa đụng tới":     {session, protocol.EditRecord{}, *session},
		"chỉ có sao và cờ":  {session, protocol.EditRecord{Rating: 5, Flagged: true, Overrides: map[string]any{}}, *session},
		"chủ ý để màu gốc":  {session, protocol.EditRecord{Overrides: map[string]any{"amount": 1.0}}, protocol.Look{Overrides: map[string]any{"amount": 1.0}}},
		"thanh chỉnh về 0":  {session, protocol.EditRecord{Overrides: map[string]any{"exposure": 0.0}}, protocol.Look{Overrides: map[string]any{"exposure": 0.0}}},
		"thanh HSL về 0":    {session, protocol.EditRecord{Overrides: map[string]any{"hslRedHue": 0.0}}, protocol.Look{Overrides: map[string]any{"hslRedHue": 0.0}}},
		"có preset riêng":   {session, protocol.EditRecord{PresetID: "am"}, protocol.Look{PresetID: "am"}},
		"giá trị sai kiểu":  {session, protocol.EditRecord{Overrides: map[string]any{"exposure": nil}}, *session},
		"khoá lạ được giữ":  {session, protocol.EditRecord{Overrides: map[string]any{"la": 1.0}}, protocol.Look{PresetID: "phim", Overrides: map[string]any{"amount": 0.6, "exposure": 0.5, "la": 1.0}}},
		"buổi không có màu": {nil, protocol.EditRecord{Overrides: map[string]any{"la": 1.0}}, protocol.Look{Overrides: map[string]any{"la": 1.0}}},
	} {
		if got := Effective(protocol.ImageRecord{Look: tc.look}, tc.edit); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, muốn %+v", name, got, tc.want)
		}
	}
	if len(session.Overrides) != 2 {
		t.Errorf("Effective sửa vào màu của ảnh: %v", session.Overrides)
	}
}

// Crop không phải màu: ảnh chỉ cắt vẫn nhận màu của buổi chụp, và giữ crop của mình.
func TestEffectiveKeepsCrop(t *testing.T) {
	crop := map[string]any{"x": 0.1, "y": 0.2, "w": 0.6, "h": 0.7, "angle": 3.0}
	session := &protocol.Look{PresetID: "phim", Overrides: map[string]any{"amount": 0.6, "exposure": 0.5}}
	e := protocol.EditRecord{Overrides: map[string]any{"crop": crop}}
	got := Effective(protocol.ImageRecord{Look: session}, e)
	want := protocol.Look{PresetID: "phim", Overrides: map[string]any{"amount": 0.6, "exposure": 0.5, "crop": crop}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("chỉ crop: %#v, muốn %#v", got, want)
	}
	if HasColor(e) {
		t.Error("chỉ có crop không được tính là đã chọn màu riêng")
	}
	if canon := Effective(protocol.ImageRecord{}, e); !reflect.DeepEqual(canon.Overrides["crop"], crop) {
		t.Errorf("không có màu buổi vẫn giữ crop: %#v", canon)
	}
	// Màu buổi chụp không được mang crop: khoá lạ bị từ chối.
	if err := Check(protocol.Look{Overrides: map[string]any{"crop": crop}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("màu buổi chụp mang crop phải bị từ chối, nhận %v", err)
	}
}

func TestCheck(t *testing.T) {
	ok := func(l protocol.Look) {
		t.Helper()
		if err := Check(l); err != nil {
			t.Errorf("%+v: %v", l, err)
		}
	}
	ok(protocol.Look{PresetID: "p"})
	ok(protocol.Look{Overrides: map[string]any{"amount": 1.0, "exposure": -3.0, "tint": 1.0}})
	// Mọi khoá HSL dùng cùng biên ±1 như các thanh còn lại.
	ok(protocol.Look{Overrides: map[string]any{"hslRedHue": 1.0, "hslBlueSat": -1.0, "hslMagentaLum": 0.25}})
	for _, o := range []map[string]any{
		nil, {}, {"la": 1.0}, {"exposure": "1"}, {"exposure": nil}, {"exposure": 3.1}, {"tint": -1.1}, {"amount": -0.1},
		{"hslRedHue": 1.1}, {"hslBlueLum": -1.01}, {"hslRoseHue": 1.0}, {"hslRedHue": "1"},
	} {
		if err := Check(protocol.Look{Overrides: o}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v, muốn ErrInvalid", o, err)
		}
	}
}
