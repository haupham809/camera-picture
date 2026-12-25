package api

import (
	"net/url"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/store"
)

func TestManageSessions(t *testing.T) {
	c := newAuthed(t)
	sid := mkSession(t, c)
	path := "/v1/sessions/" + sid
	for _, bad := range []map[string]any{{"name": "  "}, {"name": "a\x00"}, {"ten": "x"}} {
		if rec := c.do(t, "PATCH", path, bad); rec.Code != 400 {
			t.Errorf("%v: %d", bad, rec.Code)
		}
	}
	rec := c.do(t, "PATCH", path, map[string]any{"name": " Tiệc cưới ", "clientName": "Chị Đào"})
	if got := decodeInto[store.Session](t, rec); rec.Code != 200 || got.Name != "Tiệc cưới" || got.ClientName != "Chị Đào" {
		t.Errorf("đổi tên: %d %+v", rec.Code, got)
	}

	count := func(q string) int {
		t.Helper()
		rec := c.do(t, "GET", "/v1/sessions?q="+url.QueryEscape(q), nil)
		if rec.Code != 200 {
			t.Fatalf("tìm %q: %d %s", q, rec.Code, rec.Body.String())
		}
		return len(decodeInto[listSessionsResponse](t, rec).Sessions)
	}
	if count("cuoi") != 1 || count("dao") != 1 || count("sinh nhật") != 0 {
		t.Error("tìm kiếm sai")
	}
	for _, q := range []string{strings.Repeat("a", maxSearchBytes+1), "\xff", "\x00"} {
		if rec := c.do(t, "GET", "/v1/sessions?q="+url.QueryEscape(q), nil); rec.Code != 400 {
			t.Errorf("từ khoá hỏng %.5q: %d", q, rec.Code)
		}
	}

	if rec := c.do(t, "DELETE", path, nil); rec.Code != 204 {
		t.Fatalf("xoá: %d %s", rec.Code, rec.Body.String())
	}
	for _, m := range [][2]string{{"DELETE", path}, {"GET", path + "/changes"}} {
		if rec := c.do(t, m[0], m[1], nil); rec.Code != 404 {
			t.Errorf("%s sau khi xoá: %d", m[0], rec.Code)
		}
	}
	if count("") != 0 {
		t.Error("buổi đã xoá vẫn trong danh sách")
	}
}
