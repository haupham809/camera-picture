package api

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

func mkRenameSession(t *testing.T, c *testClient, name string) string {
	t.Helper()
	rec := c.do(t, "POST", "/v1/sessions", map[string]any{"name": name})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo session: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[store.Session](t, rec).ID
}

func pushRenameImages(t *testing.T, c *testClient, sid string, files []string, base time.Time) map[string]string {
	t.Helper()
	images := make([]protocol.ImageInput, len(files))
	for i, f := range files {
		images[i] = protocol.ImageInput{
			ClientID:   "c" + string(rune('a'+i)),
			Filename:   f,
			Format:     protocol.FormatNEF,
			ByteSize:   1,
			CapturedAt: base.Add(time.Duration(i) * time.Second),
			IsRaw:      true,
		}
	}
	rec := c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch", protocol.BatchImagesRequest{Images: images})
	if rec.Code != http.StatusOK {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.BatchImagesResponse](t, rec).IDs
}

func changesSince(t *testing.T, c *testClient, sid string, since int64) protocol.ChangesResponse {
	t.Helper()
	rec := c.do(t, "GET", "/v1/sessions/"+sid+"/changes?since="+strconv.FormatInt(since, 10), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("changes: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.ChangesResponse](t, rec)
}

func TestRenameImagesAPI(t *testing.T) {
	c := newAuthed(t)
	sid := mkRenameSession(t, c, "Đám cưới Minh & Lan")
	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	ids := pushRenameImages(t, c, sid, []string{"DSC_0003.NEF", "DSC_0001.NEF", "DSC_0002.NEF"}, base)

	before := changesSince(t, c, sid, 0)
	if len(before.Images) != 3 {
		t.Fatalf("ban đầu có %d ảnh, muốn 3", len(before.Images))
	}

	rec := c.do(t, "POST", "/v1/sessions/"+sid+"/rename-images", map[string]any{
		"pattern": "{ten}-{ngay}-{so}", "start": 98,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("đổi tên: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeInto[protocol.RenameImagesResponse](t, rec)
	want := []protocol.RenamedImage{
		{ID: ids["ca"], OldFilename: "DSC_0003.NEF", NewFilename: "dam-cuoi-minh-lan-20261225-0098.NEF"},
		{ID: ids["cb"], OldFilename: "DSC_0001.NEF", NewFilename: "dam-cuoi-minh-lan-20261225-0099.NEF"},
		{ID: ids["cc"], OldFilename: "DSC_0002.NEF", NewFilename: "dam-cuoi-minh-lan-20261225-0100.NEF"},
	}
	// CapturedAt quyết định thứ tự: ca (chụp sớm nhất) nhận 0098, dù tên gốc là DSC_0003.
	if got.Count != 3 || len(got.Renamed) != 3 {
		t.Fatalf("count=%d renamed=%d, muốn 3", got.Count, len(got.Renamed))
	}
	for i := range want {
		if got.Renamed[i] != want[i] {
			t.Errorf("renamed[%d] = %+v, muốn %+v", i, got.Renamed[i], want[i])
		}
	}

	// /changes phải giao tên mới, mỗi bản ghi một revision riêng tăng dần.
	after := changesSince(t, c, sid, before.Revision)
	if len(after.Images) != 3 {
		t.Fatalf("/changes trả %d ảnh, muốn 3", len(after.Images))
	}
	var prev int64
	for i, img := range after.Images {
		if img.Filename != want[i].NewFilename {
			t.Errorf("/changes[%d] = %q, muốn %q", i, img.Filename, want[i].NewFilename)
		}
		if img.Revision <= prev || img.Revision <= before.Revision {
			t.Errorf("revision không tăng: %d sau %d (gốc %d)", img.Revision, prev, before.Revision)
		}
		prev = img.Revision
	}

	// Chạy lại y hệt là no-op: không tên nào đổi, không revision mới.
	rec = c.do(t, "POST", "/v1/sessions/"+sid+"/rename-images", map[string]any{
		"pattern": "{ten}-{ngay}-{so}", "start": 98,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("chạy lại: %d %s", rec.Code, rec.Body.String())
	}
	again := decodeInto[protocol.RenameImagesResponse](t, rec)
	if again.Count != 0 || len(again.Renamed) != 0 {
		t.Errorf("chạy lại phải no-op: %+v", again)
	}
	if strings.Contains(rec.Body.String(), `"renamed":null`) {
		t.Errorf("renamed rỗng phải là mảng [], nhận %s", rec.Body.String())
	}
	if next := changesSince(t, c, sid, after.Revision); len(next.Images) != 0 {
		t.Errorf("no-op tạo thêm %d thay đổi", len(next.Images))
	}

	// {so} lấy theo thứ tự xác định của ảnh, không phụ thuộc tên hiện tại.
	rec = c.do(t, "POST", "/v1/sessions/"+sid+"/rename-images", map[string]any{"pattern": "{so}"})
	if rec.Code != http.StatusOK {
		t.Fatalf("{so}: %d %s", rec.Code, rec.Body.String())
	}
	so := decodeInto[protocol.RenameImagesResponse](t, rec)
	if so.Count != 3 || so.Renamed[0].NewFilename != "0001.NEF" || so.Renamed[2].NewFilename != "0003.NEF" {
		t.Errorf("{so} sai thứ tự: %+v", so)
	}
}

func TestRenameImagesAPIValidation(t *testing.T) {
	c := newAuthed(t)
	sid := mkRenameSession(t, c, "Buổi chụp")
	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	ids := pushRenameImages(t, c, sid, []string{"A.NEF", "B.NEF", "C.NEF"}, base)
	before := changesSince(t, c, sid, 0)

	bad := []map[string]any{
		{"pattern": "{tacgia}"},
		{"pattern": "{ten"},
		{"pattern": "ten}"},
		{"pattern": ""},
		{"pattern": "   "},
		{"pattern": "a/b"},
		{`pattern`: `a\b`},
		{"pattern": "a\u0000b"},
		{"pattern": "cung-ten"},
		{"pattern": strings.Repeat("a", 201)},
		{"pattern": "{so}", "start": 0},
		{"pattern": "{so}", "start": -1},
		{"pattern": "{so}", "imageIds": []string{ids["ca"], "khong-co"}},
		{"pattern": "{so}", "khongHopLe": true},
		{"pattern": "{so}", "start": 1.5},
	}
	for _, body := range bad {
		rec := c.do(t, "POST", "/v1/sessions/"+sid+"/rename-images", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%v: code %d, muốn 400 (%s)", body, rec.Code, rec.Body.String())
			continue
		}
		if e := decodeInto[protocol.ErrorResponse](t, rec); e.Code != protocol.ErrCodeInvalidInput {
			t.Errorf("%v: mã %q, muốn %q", body, e.Code, protocol.ErrCodeInvalidInput)
		}
	}

	// Trùng tên với ảnh khác trong buổi không nằm trong lô -> 409 conflict.
	rec := c.do(t, "POST", "/v1/sessions/"+sid+"/rename-images", map[string]any{
		"pattern": "B", "imageIds": []string{ids["ca"]},
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("trùng tên: code %d, muốn 409 (%s)", rec.Code, rec.Body.String())
	}
	if e := decodeInto[protocol.ErrorResponse](t, rec); e.Code != protocol.ErrCodeConflict {
		t.Errorf("mã lỗi %q, muốn conflict", e.Code)
	}

	// Không có lỗi nào được để lại nửa lô đã đổi tên.
	if after := changesSince(t, c, sid, before.Revision); len(after.Images) != 0 {
		t.Errorf("yêu cầu hỏng để lại %d thay đổi", len(after.Images))
	}

	// Buổi chụp không tồn tại -> 404.
	rec = c.do(t, "POST", "/v1/sessions/khong-co/rename-images", map[string]any{"pattern": "{so}"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("buổi chụp lạ: code %d, muốn 404", rec.Code)
	}
}

func TestRenameImagesAPISubsetAndOwnership(t *testing.T) {
	h := newTestServer()
	victim := signUpAs(t, h, "nan-nhan@example.com")
	attacker := signUpAs(t, h, "ke-tan-cong@example.com")
	sid := mkRenameSession(t, victim, "Buổi của nạn nhân")
	base := time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	ids := pushRenameImages(t, victim, sid, []string{"DSC_0001.NEF", "DSC_0002.NEF", "DSC_0003.NEF"}, base)

	// Người khác không đổi tên được, kể cả khi body hợp lệ hay không.
	for _, body := range []map[string]any{
		{"pattern": "{so}"},
		{"pattern": "{tacgia}"},
		{},
	} {
		rec := attacker.do(t, "POST", "/v1/sessions/"+sid+"/rename-images", body)
		if rec.Code != http.StatusNotFound {
			t.Errorf("người khác %v: code %d, muốn 404", body, rec.Code)
		}
	}
	before := changesSince(t, victim, sid, 0)
	if len(before.Images) != 3 || before.Images[0].Filename != "DSC_0001.NEF" {
		t.Fatalf("ảnh của nạn nhân đã bị đổi: %+v", before.Images)
	}

	// Chỉ đổi ảnh được chỉ định; thứ tự số vẫn theo thứ tự xác định.
	rec := victim.do(t, "POST", "/v1/sessions/"+sid+"/rename-images", map[string]any{
		"pattern": "{ten}-{so}", "start": 10,
		"imageIds": []string{ids["cc"], ids["ca"]},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("tập con: %d %s", rec.Code, rec.Body.String())
	}
	got := decodeInto[protocol.RenameImagesResponse](t, rec)
	if got.Count != 2 || got.Renamed[0].ID != ids["ca"] || got.Renamed[1].ID != ids["cc"] ||
		got.Renamed[0].NewFilename != "buoi-cua-nan-nhan-0010.NEF" ||
		got.Renamed[1].NewFilename != "buoi-cua-nan-nhan-0011.NEF" {
		t.Errorf("tập con sai: %+v", got)
	}
	after := changesSince(t, victim, sid, before.Revision)
	if len(after.Images) != 2 {
		t.Errorf("/changes trả %d ảnh, muốn đúng 2 ảnh được đổi", len(after.Images))
	}
	all := changesSince(t, victim, sid, 0)
	byID := map[string]string{}
	for _, img := range all.Images {
		byID[img.ID] = img.Filename
	}
	if byID[ids["cb"]] != "DSC_0002.NEF" {
		t.Errorf("ảnh ngoài tập con bị đổi: %q", byID[ids["cb"]])
	}
}
