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

func TestCheck(t *testing.T) {
	ok := func(l protocol.Look) {
		t.Helper()
		if err := Check(l); err != nil {
			t.Errorf("%+v: %v", l, err)
		}
	}
	ok(protocol.Look{PresetID: "p"})
	ok(protocol.Look{Overrides: map[string]any{"amount": 1.0, "exposure": -3.0, "tint": 1.0}})
	for _, o := range []map[string]any{
		nil, {}, {"la": 1.0}, {"exposure": "1"}, {"exposure": nil}, {"exposure": 3.1}, {"tint": -1.1}, {"amount": -0.1},
	} {
		if err := Check(protocol.Look{Overrides: o}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v: %v, muốn ErrInvalid", o, err)
		}
	}
}
