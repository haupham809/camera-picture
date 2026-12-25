package api

import (
	"net/http"
	"testing"

	"github.com/hauph/camera/backend/internal/protocol"
)

func TestRegisterCamera(t *testing.T) {
	c := newAuthed(t)
	z8 := protocol.RegisterCameraRequest{Manufacturer: "Nikon", Model: "Z 8", Transport: "usb"}

	id := func(req protocol.RegisterCameraRequest) string {
		t.Helper()
		rec := c.do(t, "POST", "/v1/cameras", req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return decodeInto[struct{ ID string }](t, rec).ID
	}
	first := id(z8)
	z8.Transport = "wifi"
	if again := id(z8); first == "" || again != first {
		t.Errorf("cắm lại cùng thân máy: %q rồi %q", first, again)
	}

	for name, req := range map[string]protocol.RegisterCameraRequest{
		"thiếu hãng":     {Model: "Z 8", Transport: "usb"},
		"model toàn NUL": {Manufacturer: "Nikon", Model: "\x00", Transport: "usb"},
		"transport lạ":   {Manufacturer: "Nikon", Model: "Z 8", Transport: "bluetooth"},
	} {
		if rec := c.do(t, "POST", "/v1/cameras", req); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}

	sid := mkSession(t, c)
	if rec := c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: "c1", Filename: "a.NEF", CameraID: "id-phien-ket-noi"}},
	}); rec.Code != http.StatusBadRequest {
		t.Errorf("cameraId lạ: %d, muốn 400", rec.Code)
	}
}
