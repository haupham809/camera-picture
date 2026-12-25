package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func TestSessionLookHTTP(t *testing.T) {
	h := newPresetServer(preset.NewMemRepo())
	c, stranger := signUpAs(t, h, "chu@example.com"), signUpAs(t, h, "la@example.com")
	sid := mkSession(t, c)
	path := "/v1/sessions/" + sid + "/look"
	mine, theirs := mkPreset(t, c, "Phim"), mkPreset(t, stranger, "Của người khác")

	for name, body := range map[string]any{
		"id dựng sẵn của app":     map[string]any{"presetId": "warm"},
		"preset của người khác":   map[string]any{"presetId": theirs.ID},
		"rỗng":                    map[string]any{},
		"khoá lạ":                 map[string]any{"overrides": map[string]any{"la": 1}},
		"ngoài khoảng":            map[string]any{"overrides": map[string]any{"exposure": 9}},
		"trường không thuộc look": map[string]any{"presetId": mine.ID, "rating": 5},
	} {
		if rec := c.do(t, "PUT", path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, muốn 400", name, rec.Code, rec.Body)
		}
	}
	for _, m := range []string{"PUT", "DELETE"} {
		if rec := stranger.do(t, m, path, map[string]any{"overrides": map[string]any{"exposure": 1}}); rec.Code != http.StatusNotFound {
			t.Errorf("%s của người lạ: %d, muốn 404", m, rec.Code)
		}
	}
	if rec := c.do(t, "GET", "/v1/sessions/"+sid+"/changes", nil); !strings.Contains(rec.Body.String(), `"sessionLook":null`) {
		t.Errorf("chưa đặt màu: %s", rec.Body)
	}

	rec := c.do(t, "PUT", path, map[string]any{"presetId": mine.ID, "overrides": map[string]any{"exposure": 1, "amount": 0.5}})
	if got := decodeInto[store.Session](t, rec); rec.Code != 200 || got.Look == nil || got.Look.PresetID != mine.ID || got.Look.Overrides["exposure"] != 1.0 {
		t.Fatalf("đặt màu: %d %s", rec.Code, rec.Body)
	}
	page := decodeInto[protocol.ChangesResponse](t, c.do(t, "GET", "/v1/sessions/"+sid+"/changes", nil))
	if page.SessionLook == nil || page.SessionLook.PresetID != mine.ID {
		t.Errorf("máy khác không biết màu mới: %+v", page.SessionLook)
	}
	for range 2 { // tắt lại lần nữa phải vô hại
		if rec := c.do(t, "DELETE", path, nil); rec.Code != http.StatusNoContent {
			t.Errorf("tắt: %d %s", rec.Code, rec.Body)
		}
	}
	if page := decodeInto[protocol.ChangesResponse](t, c.do(t, "GET", "/v1/sessions/"+sid+"/changes", nil)); page.SessionLook != nil {
		t.Errorf("tắt rồi vẫn còn: %+v", page.SessionLook)
	}
}

// Cả hai đường đọc của việc xuất ảnh, vì chúng lấy ảnh và chỉnh sửa theo hai cách khác nhau.
func TestExportUsesSessionLook(t *testing.T) {
	ctx := context.Background()
	st := memory.New(ids.New, time.Now)
	sess, err := st.CreateSession(ctx, "chu", "Cưới", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetSessionLook(ctx, sess.ID, &protocol.Look{PresetID: "phim", Overrides: map[string]any{"exposure": 1.0}}); err != nil {
		t.Fatal(err)
	}
	res, err := st.BatchUpsertImages(ctx, sess.ID, []protocol.ImageInput{{ClientID: "moi"}, {ClientID: "sao"}, {ClientID: "goc"}})
	if err != nil {
		t.Fatal(err)
	}
	for id, e := range map[string]protocol.PutEditRequest{
		"sao": {Rating: 5}, "goc": {Overrides: map[string]any{"amount": 1.0}},
	} {
		if _, err := st.PutEdit(ctx, res.IDs[id], e); err != nil {
			t.Fatal(err)
		}
	}

	l := exportLookup{st, nil}
	all, err := l.SessionImages(ctx, "chu", sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]export.Image{}
	for _, im := range all {
		byID[im.ID] = im
	}
	for client, want := range map[string]string{"moi": "phim", "sao": "phim", "goc": ""} {
		one, err := l.Image(ctx, "chu", res.IDs[client])
		if err != nil {
			t.Fatal(err)
		}
		for via, im := range map[string]export.Image{"một ảnh": one, "cả buổi": byID[res.IDs[client]]} {
			if im.PresetID != want || (want != "") != (im.Overrides["exposure"] == 1.0) {
				t.Errorf("%s, xuất %s: preset %q, overrides %v", client, via, im.PresetID, im.Overrides)
			}
		}
	}
}
