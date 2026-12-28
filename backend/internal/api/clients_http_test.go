package api

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store"
)

func TestClientsCRUDAndValidation(t *testing.T) {
	c := newAuthed(t)
	rec := c.do(t, "POST", "/v1/clients", map[string]any{
		"name": "  Chị   Lan ", "phone": "+84 912 345 678", "email": " Lan@Example.COM ",
		"note": "Gọi trước 1 giờ\r\nMang 2 váy",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo khách: %d %s", rec.Code, rec.Body.String())
	}
	lan := decodeInto[store.Client](t, rec)
	if lan.ID == "" || lan.Name != "Chị Lan" || lan.Phone != "+84912345678" ||
		lan.Email != "lan@example.com" || lan.Note != "Gọi trước 1 giờ\nMang 2 váy" {
		t.Errorf("chuẩn hoá sai: %+v", lan)
	}

	// Văn bản thuần: không cắt HTML, API trả JSON chứ không phải HTML.
	plain := c.do(t, "POST", "/v1/clients", map[string]any{"name": "<b>Minh</b>", "phone": "0912.345.678", "note": ""})
	if plain.Code != http.StatusCreated || decodeInto[store.Client](t, plain).Name != "<b>Minh</b>" {
		t.Errorf("tên có dấu <>: %d %s", plain.Code, plain.Body.String())
	}

	for name, body := range map[string]map[string]any{
		"thiếu tên":            {"name": "   "},
		"tên quá dài":          {"name": strings.Repeat("a", 121)},
		"điện thoại sai":       {"name": "A", "phone": "abc"},
		"số quá ngắn":          {"name": "A", "phone": "123"},
		"email sai":            {"name": "A", "email": "khong-phai-email"},
		"email không tên miền": {"name": "A", "email": "a@b"},
		"ghi chú quá dài":      {"name": "A", "note": strings.Repeat("n", 2001)},
		"ký tự NUL":            {"name": "A\x00"},
		"trường lạ":            {"name": "A", "clientId": "x"},
	} {
		if rec := c.do(t, "POST", "/v1/clients", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: code = %d, muốn 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}

	path := "/v1/clients/" + lan.ID
	if got := decodeInto[store.Client](t, c.do(t, "GET", path, nil)); got.ID != lan.ID {
		t.Errorf("đọc lại: %+v", got)
	}
	upd := c.do(t, "PATCH", path, map[string]any{
		"name": "Chị Lan Nguyễn", "phone": "(028) 3822 1234", "email": "lan2@example.com", "note": "",
	})
	if upd.Code != http.StatusOK {
		t.Fatalf("sửa khách: %d %s", upd.Code, upd.Body.String())
	}
	got := decodeInto[store.Client](t, upd)
	if got.Name != "Chị Lan Nguyễn" || got.Phone != "02838221234" || got.Email != "lan2@example.com" || got.Note != "" {
		t.Errorf("sau khi sửa: %+v", got)
	}
	// PATCH vắng trường thì giữ nguyên trường đó.
	if part := decodeInto[store.Client](t, c.do(t, "PATCH", path, map[string]any{"name": "Lan"})); part.Name != "Lan" || part.Phone != "02838221234" || part.Email != "lan2@example.com" {
		t.Errorf("sửa một phần làm mất trường khác: %+v", part)
	}
	if rec := c.do(t, "PATCH", path, map[string]any{"name": "Chị Lan Nguyễn"}); rec.Code != http.StatusOK {
		t.Errorf("đổi tên lại: %d", rec.Code)
	}
	if rec := c.do(t, "PATCH", path, map[string]any{"name": ""}); rec.Code != http.StatusBadRequest {
		t.Errorf("sửa tên rỗng: %d", rec.Code)
	}

	// Tìm và phân trang.
	c.do(t, "POST", "/v1/clients", map[string]any{"name": "Anh Đào", "phone": "0987654321", "note": "Album ngoại cảnh"})
	c.do(t, "POST", "/v1/clients", map[string]any{"name": "Lớp 12A", "email": "lop12a@example.com"})
	listQ := func(q string) []store.Client {
		t.Helper()
		rec := c.do(t, "GET", "/v1/clients?q="+url.QueryEscape(q), nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("liệt kê %q: %d %s", q, rec.Code, rec.Body.String())
		}
		return decodeInto[listClientsResponse](t, rec).Clients
	}
	if got := listQ(""); len(got) != 4 {
		t.Errorf("có %d khách, muốn 4", len(got))
	}
	if got := listQ("lan nguyen"); len(got) != 1 || got[0].ID != lan.ID {
		t.Errorf("tìm theo tên: %+v", got)
	}
	if got := listQ("ngoai canh"); len(got) != 1 || got[0].Name != "Anh Đào" {
		t.Errorf("tìm theo ghi chú: %+v", got)
	}
	if got := listQ("0987"); len(got) != 1 || got[0].Name != "Anh Đào" {
		t.Errorf("tìm theo số điện thoại: %+v", got)
	}
	if got := listQ("lop12a@example"); len(got) != 1 || got[0].Name != "Lớp 12A" {
		t.Errorf("tìm theo email: %+v", got)
	}

	page1rec := c.do(t, "GET", "/v1/clients?limit=1", nil)
	page1 := decodeInto[listClientsResponse](t, page1rec)
	if len(page1.Clients) != 1 || page1.NextBefore == "" {
		t.Fatalf("trang 1: %+v", page1)
	}
	page2 := decodeInto[listClientsResponse](t, c.do(t, "GET", "/v1/clients?limit=10&before="+url.QueryEscape(page1.NextBefore), nil))
	if len(page2.Clients) != 3 || page2.NextBefore != "" {
		t.Errorf("trang 2: %+v", page2)
	}
	for _, cl := range page2.Clients {
		if cl.ID == page1.Clients[0].ID {
			t.Error("trang sau lặp bản ghi trang trước")
		}
	}
	for _, q := range []string{"limit=-1", "limit=x", "before=rac", "q=" + url.QueryEscape(strings.Repeat("a", maxSearchBytes+1)),
		"q=" + url.QueryEscape("\x00")} {
		if rec := c.do(t, "GET", "/v1/clients?"+q, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, muốn 400", q, rec.Code)
		}
	}

	if rec := c.do(t, "DELETE", path, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá khách: %d %s", rec.Code, rec.Body.String())
	}
	for _, m := range [][2]string{{"GET", path}, {"PATCH", path}, {"DELETE", path}, {"GET", path + "/sessions"}} {
		body := any(nil)
		if m[0] == "PATCH" {
			body = map[string]any{"name": "x"}
		}
		if rec := c.do(t, m[0], m[1], body); rec.Code != http.StatusNotFound {
			t.Errorf("%s sau khi xoá: %d", m[0], rec.Code)
		}
	}
}

func TestClientOwnershipIs404(t *testing.T) {
	h := newTestServer()
	victim := signUpAs(t, h, "victim@example.com")
	attacker := signUpAs(t, h, "attacker@example.com")

	rec := victim.do(t, "POST", "/v1/clients", map[string]any{"name": "Khách riêng", "phone": "0912345678"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo khách: %d", rec.Code)
	}
	cl := decodeInto[store.Client](t, rec)
	sessID := mkSession(t, victim)
	if rec := victim.do(t, "PUT", "/v1/clients/"+cl.ID+"/sessions/"+sessID, nil); rec.Code != http.StatusOK {
		t.Fatalf("gắn buổi: %d %s", rec.Code, rec.Body.String())
	}
	ownSess := mkSession(t, attacker)
	ownClRec := attacker.do(t, "POST", "/v1/clients", map[string]any{"name": "Khách của kẻ tấn công"})
	if ownClRec.Code != http.StatusCreated {
		t.Fatalf("tạo khách attacker: %d", ownClRec.Code)
	}
	ownCl := decodeInto[store.Client](t, ownClRec)

	attempts := []struct {
		name, method, path string
		body               any
	}{
		{"đọc khách người khác", "GET", "/v1/clients/" + cl.ID, nil},
		{"sửa khách người khác", "PATCH", "/v1/clients/" + cl.ID, map[string]any{"name": "x"}},
		{"xoá khách người khác", "DELETE", "/v1/clients/" + cl.ID, nil},
		{"liệt kê buổi của khách người khác", "GET", "/v1/clients/" + cl.ID + "/sessions", nil},
		{"gắn buổi của mình vào khách người khác (theo đường khách)", "PUT", "/v1/clients/" + cl.ID + "/sessions/" + ownSess, nil},
		{"gỡ buổi khách người khác", "DELETE", "/v1/clients/" + cl.ID + "/sessions/" + sessID, nil},
		{"gắn buổi người khác vào khách mình", "PUT", "/v1/clients/" + ownCl.ID + "/sessions/" + sessID, nil},
		{"tạo buổi với clientId người khác", "POST", "/v1/sessions", map[string]any{"name": "x", "clientId": cl.ID}},
		{"sửa buổi của mình gắn clientId người khác", "PATCH", "/v1/sessions/" + ownSess, map[string]any{"name": "x", "clientId": cl.ID}},
	}
	for _, a := range attempts {
		t.Run(a.name, func(t *testing.T) {
			rec := attacker.do(t, a.method, a.path, a.body)
			if rec.Code != http.StatusNotFound {
				t.Errorf("code = %d, muốn 404 (%s)", rec.Code, rec.Body.String())
			}
		})
	}
	// Không dò được id có thật hay không: phản hồi giống hệt id không tồn tại.
	foreign := attacker.do(t, "GET", "/v1/clients/"+cl.ID, nil)
	missing := attacker.do(t, "GET", "/v1/clients/khong-ton-tai", nil)
	if foreign.Code != missing.Code || foreign.Body.String() != missing.Body.String() {
		t.Errorf("phân biệt được id có thật với id lạ: %d %s vs %d %s",
			foreign.Code, foreign.Body.String(), missing.Code, missing.Body.String())
	}
	if list := decodeInto[listClientsResponse](t, attacker.do(t, "GET", "/v1/clients?q="+url.QueryEscape("Khách riêng"), nil)); len(list.Clients) != 0 {
		t.Errorf("người khác thấy khách của nạn nhân: %+v", list.Clients)
	}
	// Nạn nhân còn nguyên liên kết.
	if got := decodeInto[listSessionsResponse](t, victim.do(t, "GET", "/v1/clients/"+cl.ID+"/sessions", nil)); len(got.Sessions) != 1 || got.Sessions[0].ID != sessID {
		t.Errorf("liên kết của nạn nhân bị đổi: %+v", got.Sessions)
	}
}

func TestAttachDetachAndDeleteClientKeepsSession(t *testing.T) {
	c := newAuthed(t)
	clRec := c.do(t, "POST", "/v1/clients", map[string]any{"name": "Cô dâu", "phone": "0912345678"})
	cl := decodeInto[store.Client](t, clRec)

	// Tạo buổi chụp gắn khách ngay.
	rec := c.do(t, "POST", "/v1/sessions", map[string]any{"name": "Cưới", "clientId": cl.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo buổi gắn khách: %d %s", rec.Code, rec.Body.String())
	}
	sess := decodeInto[store.Session](t, rec)
	if sess.ClientID != cl.ID || sess.ClientName != "Cô dâu" {
		t.Errorf("buổi tạo với clientId: %+v", sess)
	}

	// Buổi tự do rồi gắn bằng PUT, gỡ bằng DELETE.
	free := mkSession(t, c)
	rec = c.do(t, "PUT", "/v1/clients/"+cl.ID+"/sessions/"+free, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("gắn buổi: %d %s", rec.Code, rec.Body.String())
	}
	attached := decodeInto[store.Session](t, rec)
	if attached.ClientID != cl.ID || attached.ClientName != "Cô dâu" {
		t.Errorf("sau khi gắn: %+v", attached)
	}
	listed := decodeInto[listSessionsResponse](t, c.do(t, "GET", "/v1/clients/"+cl.ID+"/sessions", nil))
	if len(listed.Sessions) != 2 {
		t.Errorf("khách có %d buổi, muốn 2", len(listed.Sessions))
	}
	if rec := c.do(t, "DELETE", "/v1/clients/"+cl.ID+"/sessions/"+free, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("gỡ buổi: %d %s", rec.Code, rec.Body.String())
	}
	// Gỡ lần hai vẫn 204 (đã gỡ rồi).
	if rec := c.do(t, "DELETE", "/v1/clients/"+cl.ID+"/sessions/"+free, nil); rec.Code != http.StatusNoContent {
		t.Errorf("gỡ lần hai: %d", rec.Code)
	}
	if got := decodeInto[store.Session](t, c.do(t, "PATCH", "/v1/sessions/"+free, map[string]any{"name": "Tự do", "clientName": "Tên tự do"})); got.ClientID != "" || got.ClientName != "Tên tự do" {
		t.Errorf("sau khi gỡ: %+v", got)
	}

	// PATCH buổi: clientId vắng thì giữ liên kết; "" thì gỡ.
	if got := decodeInto[store.Session](t, c.do(t, "PATCH", "/v1/sessions/"+sess.ID, map[string]any{"name": "Cưới mới", "clientName": "Cô dâu"})); got.ClientID != cl.ID {
		t.Errorf("PATCH không gửi clientId làm mất liên kết: %+v", got)
	}
	if got := decodeInto[store.Session](t, c.do(t, "PATCH", "/v1/sessions/"+sess.ID, map[string]any{"name": "Cưới mới", "clientName": "", "clientId": cl.ID})); got.ClientID != cl.ID {
		t.Errorf("PATCH clientId giữ liên kết: %+v", got)
	}

	// Xoá khách: buổi chụp vẫn còn, chỉ gỡ liên kết và giữ tên chữ.
	if rec := c.do(t, "DELETE", "/v1/clients/"+cl.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá khách: %d %s", rec.Code, rec.Body.String())
	}
	if rec := c.do(t, "GET", "/v1/sessions/"+sess.ID+"/changes?since=0", nil); rec.Code != http.StatusOK {
		t.Errorf("xoá khách làm mất buổi chụp: %d %s", rec.Code, rec.Body.String())
	}
	var kept store.Session
	found := false
	for _, s := range decodeInto[listSessionsResponse](t, c.do(t, "GET", "/v1/sessions", nil)).Sessions {
		if s.ID == sess.ID {
			kept, found = s.Session, true
		}
	}
	if !found {
		t.Fatal("buổi chụp biến mất sau khi xoá khách")
	}
	if kept.ClientID != "" || kept.ClientName == "" {
		t.Errorf("sau khi xoá khách: %+v", kept)
	}
	if got := decodeInto[store.Session](t, c.do(t, "PATCH", "/v1/sessions/"+sess.ID, map[string]any{"name": "Cưới mới", "clientName": "", "clientId": ""})); got.ClientID != "" {
		t.Errorf("gỡ liên kết bằng PATCH: %+v", got)
	}
}

// TestClientStudioRoles: sổ khách hàng đi qua đúng lớp phân quyền studio như mọi
// tài nguyên khác — owner/editor đọc+ghi, viewer chỉ đọc, người ngoài 404; khách
// tạo ra thuộc studio đang thao tác (chủ studio), không thuộc tài khoản cá nhân
// của thành viên.
func TestClientStudioRoles(t *testing.T) {
	env := newStudioEnv(t)
	r := env.withRoles(t)

	newClient := func(c *testClient, name string) store.Client {
		t.Helper()
		rec := c.do(t, "POST", "/v1/clients", map[string]any{"name": name, "phone": "0912345678"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("tạo khách %q: %d %s", name, rec.Code, rec.Body.String())
		}
		return decodeInto[store.Client](t, rec)
	}
	ownerCl := newClient(r.owner, "Khách chủ studio")
	editorCl := newClient(r.editor, "Khách biên tập")
	if editorCl.UserID != ownerCl.UserID {
		t.Errorf("khách do editor tạo thuộc %s, phải thuộc studio %s", editorCl.UserID, ownerCl.UserID)
	}

	// Cả ba thành viên đều thấy sổ của studio; người ngoài không thấy.
	for _, tc := range []struct {
		name string
		c    *testClient
	}{{"owner", r.owner}, {"editor", r.editor}, {"viewer", r.viewer}} {
		rec := tc.c.do(t, "GET", "/v1/clients", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s xem sổ: %d %s", tc.name, rec.Code, rec.Body.String())
		}
		got := decodeInto[listClientsResponse](t, rec).Clients
		seen := map[string]bool{}
		for _, cl := range got {
			seen[cl.ID] = true
		}
		if !seen[ownerCl.ID] || !seen[editorCl.ID] {
			t.Errorf("%s không thấy đủ khách của studio: %+v", tc.name, got)
		}
	}
	if rec := r.viewer.do(t, "GET", "/v1/clients/"+ownerCl.ID, nil); rec.Code != http.StatusOK {
		t.Errorf("viewer phải xem được chi tiết khách: %d", rec.Code)
	}
	if rec := r.viewer.do(t, "GET", "/v1/clients/"+ownerCl.ID+"/sessions", nil); rec.Code != http.StatusOK {
		t.Errorf("viewer phải xem được buổi chụp của khách: %d", rec.Code)
	}

	// Editor tạo/sửa được khách trong studio; owner tạo buổi chụp gắn khách do editor tạo.
	if rec := r.editor.do(t, "PATCH", "/v1/clients/"+ownerCl.ID, map[string]any{"note": "editor sửa"}); rec.Code != http.StatusOK {
		t.Errorf("editor sửa khách: %d %s", rec.Code, rec.Body.String())
	}
	rec := r.owner.do(t, "POST", "/v1/sessions", map[string]any{"name": "Cưới studio", "clientId": editorCl.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("owner tạo buổi gắn khách: %d %s", rec.Code, rec.Body.String())
	}
	studioSess := decodeInto[store.Session](t, rec)
	if studioSess.ClientID != editorCl.ID || studioSess.ClientName != editorCl.Name {
		t.Errorf("buổi chụp gắn khách sai: %+v", studioSess)
	}
	rec = r.editor.do(t, "POST", "/v1/sessions", map[string]any{"name": "Buổi editor", "clientId": ownerCl.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("editor tạo buổi gắn khách: %d %s", rec.Code, rec.Body.String())
	}
	editorSess := decodeInto[store.Session](t, rec)
	if editorSess.ClientID != ownerCl.ID || editorSess.UserID != ownerCl.UserID {
		t.Errorf("buổi do editor tạo phải thuộc studio: %+v", editorSess)
	}
	if rec := r.editor.do(t, "PUT", "/v1/clients/"+ownerCl.ID+"/sessions/"+editorSess.ID, nil); rec.Code != http.StatusOK {
		t.Errorf("editor gắn lại buổi vào khách: %d %s", rec.Code, rec.Body.String())
	}
	if rec := r.editor.do(t, "DELETE", "/v1/clients/"+ownerCl.ID+"/sessions/"+editorSess.ID, nil); rec.Code != http.StatusNoContent {
		t.Errorf("editor gỡ buổi khỏi khách: %d %s", rec.Code, rec.Body.String())
	}

	// Viewer chỉ đọc: mọi thao tác ghi đều 403 forbidden, không phải 404.
	for _, a := range []struct {
		name, method, path string
		body               any
	}{
		{"viewer tạo khách", "POST", "/v1/clients", map[string]any{"name": "Không được"}},
		{"viewer sửa khách", "PATCH", "/v1/clients/" + ownerCl.ID, map[string]any{"name": "x"}},
		{"viewer thay khách (PUT)", "PUT", "/v1/clients/" + ownerCl.ID, map[string]any{"name": "x"}},
		{"viewer xoá khách", "DELETE", "/v1/clients/" + ownerCl.ID, nil},
		{"viewer gắn buổi", "PUT", "/v1/clients/" + ownerCl.ID + "/sessions/" + studioSess.ID, nil},
		{"viewer gỡ buổi", "DELETE", "/v1/clients/" + ownerCl.ID + "/sessions/" + studioSess.ID, nil},
		{"viewer tạo buổi gắn khách", "POST", "/v1/sessions", map[string]any{"name": "x", "clientId": ownerCl.ID}},
		{"viewer sửa buổi gắn khách", "PATCH", "/v1/sessions/" + studioSess.ID, map[string]any{"name": "x", "clientId": ownerCl.ID}},
	} {
		t.Run(a.name, func(t *testing.T) {
			rec := r.viewer.do(t, a.method, a.path, a.body)
			if rec.Code != http.StatusForbidden {
				t.Errorf("code = %d, muốn 403 (%s)", rec.Code, rec.Body.String())
			}
			if got := decodeInto[protocol.ErrorResponse](t, rec); got.Code != protocol.ErrCodeForbidden {
				t.Errorf("mã lỗi = %q, muốn %q", got.Code, protocol.ErrCodeForbidden)
			}
		})
	}

	// Người ngoài studio nhận 404 ở mọi đường, kể cả khi trỏ khách của studio vào buổi của mình.
	outsiderSess := mkSession(t, r.outsider)
	outsiderOwn := newClient(r.outsider, "Khách riêng outsider")
	for _, a := range []struct {
		name, method, path string
		body               any
	}{
		{"ngoài đọc khách", "GET", "/v1/clients/" + ownerCl.ID, nil},
		{"ngoài sửa khách", "PATCH", "/v1/clients/" + ownerCl.ID, map[string]any{"name": "x"}},
		{"ngoài xoá khách", "DELETE", "/v1/clients/" + ownerCl.ID, nil},
		{"ngoài xem buổi của khách", "GET", "/v1/clients/" + ownerCl.ID + "/sessions", nil},
		{"ngoài gắn buổi mình vào khách studio", "PUT", "/v1/clients/" + ownerCl.ID + "/sessions/" + outsiderSess, nil},
		{"ngoài gỡ buổi studio", "DELETE", "/v1/clients/" + ownerCl.ID + "/sessions/" + studioSess.ID, nil},
		{"ngoài tạo buổi gắn khách studio", "POST", "/v1/sessions", map[string]any{"name": "x", "clientId": ownerCl.ID}},
		{"ngoài sửa buổi mình gắn khách studio", "PATCH", "/v1/sessions/" + outsiderSess, map[string]any{"name": "x", "clientId": ownerCl.ID}},
		{"ngoài gắn khách mình vào buổi studio", "PUT", "/v1/clients/" + outsiderOwn.ID + "/sessions/" + studioSess.ID, nil},
	} {
		t.Run(a.name, func(t *testing.T) {
			rec := r.outsider.do(t, a.method, a.path, a.body)
			if rec.Code != http.StatusNotFound {
				t.Errorf("code = %d, muốn 404 (%s)", rec.Code, rec.Body.String())
			}
		})
	}
	if list := decodeInto[listClientsResponse](t, r.outsider.do(t, "GET", "/v1/clients", nil)).Clients; len(list) != 1 || list[0].ID != outsiderOwn.ID {
		t.Errorf("outsider chỉ được thấy sổ của mình, nhận: %+v", list)
	}

	// Editor xoá được khách của studio, buổi chụp vẫn còn.
	if rec := r.editor.do(t, "DELETE", "/v1/clients/"+ownerCl.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("editor xoá khách: %d %s", rec.Code, rec.Body.String())
	}
	if rec := r.owner.do(t, "PATCH", "/v1/sessions/"+editorSess.ID, map[string]any{"name": "Buổi editor còn"}); rec.Code != http.StatusOK {
		t.Errorf("xoá khách làm mất buổi chụp: %d %s", rec.Code, rec.Body.String())
	}
}
