package api

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/protocol"
)

func TestSessionXMP(t *testing.T) {
	h := newTestServer()
	owner := signUpAs(t, h, "chu@example.com")
	other := signUpAs(t, h, "khac@example.com")
	sid := mkSession(t, owner)
	res := owner.do(t, "POST", "/v1/sessions/"+sid+"/images/batch",
		protocol.BatchImagesRequest{Images: []protocol.ImageInput{
			{ClientID: "c1", Filename: "DSC_4001.NEF", Format: protocol.FormatNEF, IsRaw: true},
			{ClientID: "c2", Filename: "DSC_4002.NEF", Format: protocol.FormatNEF, IsRaw: true},
		}})
	id := decodeInto[protocol.BatchImagesResponse](t, res).IDs["c1"]
	if rec := owner.do(t, "PUT", "/v1/images/"+id+"/edit", protocol.PutEditRequest{
		Rating: 4, Flagged: true, Overrides: map[string]any{"exposure": 0.5},
	}); rec.Code != http.StatusOK {
		t.Fatalf("lưu chỉnh sửa: %d", rec.Code)
	}
	path := "/v1/sessions/" + sid + "/xmp"

	sidecar := func(query string) string {
		t.Helper()
		rec := owner.do(t, "GET", path+query, nil)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
			t.Fatalf("%d %s", rec.Code, rec.Header().Get("Content-Type"))
		}
		zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
		if err != nil {
			t.Fatal(err)
		}
		if len(zr.File) != 2 {
			t.Fatalf("có %d file, muốn CSV và một sidecar", len(zr.File))
		}
		f, err := zr.Open("DSC_4001.xmp")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(f)
		return string(b)
	}
	if got := sidecar(""); !strings.Contains(got, `xmp:Rating="4"`) || strings.Contains(got, "Exposure2012") {
		t.Errorf("mặc định phải có sao và không có chỉnh màu:\n%s", got)
	}
	if got := sidecar("?adjustments=true"); !strings.Contains(got, `crs:Exposure2012="+0.50"`) {
		t.Errorf("thiếu chỉnh màu:\n%s", got)
	}
	if rec := owner.do(t, "GET", path+"?adjustments=co", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("tham số lạ: %d, muốn 400", rec.Code)
	}

	foreign := other.do(t, "GET", path, nil)
	missing := other.do(t, "GET", "/v1/sessions/khong-co/xmp", nil)
	if foreign.Code != http.StatusNotFound || foreign.Body.String() != missing.Body.String() {
		t.Errorf("buổi của người khác phải giống hệt buổi không tồn tại: %d %s", foreign.Code, foreign.Body)
	}
}

type brokenPipe struct{ *httptest.ResponseRecorder }

func (brokenPipe) Write([]byte) (int, error) { return 0, errors.New("đứt mạng") }

// Kết thúc bình thường sau khi ghi hỏng thì client nhận một file ZIP cụt kèm mã 200.
func TestSessionXMPAbortsOnWriteError(t *testing.T) {
	c := newAuthed(t)
	req := httptest.NewRequest("GET", "/v1/sessions/"+mkSession(t, c)+"/xmp", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Error("phải cắt kết nối")
		}
	}()
	c.h.ServeHTTP(brokenPipe{httptest.NewRecorder()}, req)
}
