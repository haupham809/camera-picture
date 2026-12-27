package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
)

func TestPresetToneCurveHTTP(t *testing.T) {
	c := signUpAs(t, newPresetServer(preset.NewMemRepo()), "curve@example.com")
	curves := map[string]any{
		"toneCurve":    [][2]float64{{0, 0}, {0.25, 0.18}, {0.75, 0.82}, {1, 1}},
		"toneCurveRed": [][2]float64{{0, 0.05}, {1, 0.95}},
	}
	body := map[string]any{"name": "Cong", "basic": map[string]float64{"exposure": 0.2}}
	for k, v := range curves {
		body[k] = v
	}
	rec := c.do(t, "POST", "/v1/presets", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo: %d %s", rec.Code, rec.Body)
	}
	p := decodeInto[presetPayload](t, rec)
	if len(p.ToneCurve) != 4 || len(p.ToneCurveRed) != 2 || p.Basic["exposure"] != 0.2 {
		t.Fatalf("preset = %+v", p)
	}
	list := decodeInto[struct{ Presets []presetPayload }](t, c.do(t, "GET", "/v1/presets", nil)).Presets
	if len(list) != 1 || len(list[0].ToneCurve) != 4 || list[0].ToneCurve[1][1] != 0.18 || len(list[0].ToneCurveRed) != 2 {
		t.Errorf("danh sách = %+v", list)
	}
	// LUT của preset chỉnh màu là 404.
	wantError(t, c.getLUT(p.ID, ""), http.StatusNotFound, protocol.ErrCodeNotFound)
	// Chỉ có đường cong, không có basic.
	only := c.do(t, "POST", "/v1/presets", map[string]any{
		"name": "Chi cong", "toneCurveBlue": [][2]float64{{0, 0}, {0.5, 0.6}, {1, 1}},
	})
	if only.Code != http.StatusCreated {
		t.Fatalf("preset chỉ đường cong: %d %s", only.Code, only.Body)
	}
	po := decodeInto[presetPayload](t, only)
	if len(po.ToneCurveBlue) != 3 || po.Basic != nil {
		t.Errorf("preset chỉ đường cong = %+v", po)
	}
	// Đổi tên không làm mất đường cong.
	rec = c.do(t, "PUT", "/v1/presets/"+p.ID, map[string]any{"name": "Mới"})
	renamed := decodeInto[presetPayload](t, rec)
	if rec.Code != 200 || renamed.Name != "Mới" || len(renamed.ToneCurve) != 4 || len(renamed.ToneCurveRed) != 2 {
		t.Errorf("đổi tên: %d %+v", rec.Code, renamed)
	}
	// Đường cong sai bị từ chối 400.
	for name, extra := range map[string]map[string]any{
		"một điểm":     {"toneCurve": [][2]float64{{0, 0}}},
		"ngoài khoảng": {"toneCurveRed": [][2]float64{{0, 0}, {1, 1.2}}},
		"x không tăng": {"toneCurveGreen": [][2]float64{{0, 0}, {0.6, 0.5}, {0.5, 0.6}, {1, 1}}},
		"quá 8 điểm":   {"toneCurve": [][2]float64{{0, 0}, {.1, .1}, {.2, .2}, {.3, .3}, {.4, .4}, {.5, .5}, {.6, .6}, {.7, .7}, {1, 1}}},
		"kèm cube":     {"cube": tinyCube, "toneCurve": [][2]float64{{0, 0}, {1, 1}}},
	} {
		req := map[string]any{"name": "x", "basic": map[string]float64{"exposure": 0.1}}
		for k, v := range extra {
			req[k] = v
		}
		wantError(t, c.do(t, "POST", "/v1/presets", req), 400, protocol.ErrCodeInvalidInput)
		_ = name
	}
}

func TestEditAndLookToneCurveHTTP(t *testing.T) {
	c := signUpAs(t, newPresetServer(preset.NewMemRepo()), "curve2@example.com")
	sid := mkSession(t, c)
	rec := c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: "c1", Filename: "a.NEF", Format: protocol.FormatNEF,
			ByteSize: 1, CapturedAt: time.Now(), IsRaw: true}}})
	img := decodeInto[protocol.BatchImagesResponse](t, rec).IDs["c1"]
	curve := [][2]float64{{0, 0}, {0.5, 0.65}, {1, 1}}
	put := c.do(t, "PUT", "/v1/images/"+img+"/edit", protocol.PutEditRequest{
		Rating: 1, Overrides: map[string]any{"toneCurve": curve, "toneCurveRed": [][2]float64{{0, 0.05}, {1, 0.95}}},
	})
	if put.Code != 200 {
		t.Fatalf("put edit: %d %s", put.Code, put.Body)
	}
	e := decodeInto[protocol.EditRecord](t, put)
	raw, ok := e.Overrides["toneCurve"].([]any)
	if !ok || len(raw) != 3 {
		t.Fatalf("overrides không giữ đường cong: %#v", e.Overrides)
	}
	// Đồng bộ trả lại nguyên đường cong.
	page := decodeInto[protocol.ChangesResponse](t, c.do(t, "GET", "/v1/sessions/"+sid+"/changes", nil))
	if len(page.Edits) != 1 || len(page.Edits[0].Overrides["toneCurve"].([]any)) != 3 {
		t.Errorf("changes = %+v", page.Edits)
	}
	// Màu cho ảnh chụp tiếp: đường cong hợp lệ được nhận, sai bị 400.
	path := "/v1/sessions/" + sid + "/look"
	if rec := c.do(t, "PUT", path, map[string]any{"overrides": map[string]any{
		"toneCurve": curve, "toneCurveGreen": [][2]float64{{0, 0.05}, {1, 0.95}},
	}}); rec.Code != 200 {
		t.Errorf("màu buổi có đường cong: %d %s", rec.Code, rec.Body)
	}
	for name, o := range map[string]map[string]any{
		"một điểm":     {"toneCurve": [][2]float64{{0, 0}}},
		"ngoài khoảng": {"toneCurve": [][2]float64{{0, 0}, {1, 1.2}}},
		"sai thứ tự":   {"toneCurve": [][2]float64{{0, 0}, {0.6, 0.5}, {0.4, 0.6}, {1, 1}}},
		"sai kiểu":     {"toneCurve": "x"},
	} {
		if rec := c.do(t, "PUT", path, map[string]any{"overrides": o}); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, muốn 400", name, rec.Code, rec.Body)
		}
	}
	// Tắt màu rồi đặt lại để không ảnh hưởng phần còn lại.
	c.do(t, "DELETE", path, nil)
}
