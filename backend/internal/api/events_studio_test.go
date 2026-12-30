package api

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
)

// openFor mở luồng sự kiện của một buổi chụp bất kỳ bằng token của người gọi.
func openFor(t *testing.T, baseURL, sessionID, token string) *stream {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, "GET", baseURL+"/v1/sessions/"+sessionID+"/events", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	st := &stream{t: t, res: res, lines: make(chan string, 1000)}
	go func() {
		defer close(st.lines)
		defer res.Body.Close()
		for sc := bufio.NewScanner(res.Body); sc.Scan(); {
			st.lines <- sc.Text()
		}
	}()
	return st
}

func inviteStudioMember(t *testing.T, s *eventServer, owner, member *testClient, role string) {
	t.Helper()
	rec := owner.do(t, "POST", "/v1/studio/invites", map[string]any{"role": role, "maxUses": 1})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo lời mời: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("đọc token lời mời: %v %s", err, rec.Body.String())
	}
	rec = member.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": out.Token})
	if rec.Code != http.StatusOK {
		t.Fatalf("nhận lời mời: %d %s", rec.Code, rec.Body.String())
	}
}

func userIDOf(t *testing.T, c *testClient) string {
	t.Helper()
	rec := c.do(t, "GET", "/v1/me", nil)
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("đọc id người dùng: %v %s", err, rec.Body.String())
	}
	return out.ID
}

func pushImageAs(t *testing.T, c *testClient, sessionID, clientID string) string {
	t.Helper()
	rec := c.do(t, "POST", "/v1/sessions/"+sessionID+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: clientID, Filename: clientID, Format: "NEF"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("đẩy ảnh: %d %s", rec.Code, rec.Body.String())
	}
	res := decodeInto[protocol.BatchImagesResponse](t, rec)
	return res.IDs[clientID]
}

// quiet khẳng định không có sự kiện nào tới trong khoảng d; nhịp tim là chú thích.
func (s *stream) quiet(d time.Duration) {
	s.t.Helper()
	isEvent := func(line string) bool {
		return strings.HasPrefix(line, "event:") || strings.HasPrefix(line, "data:")
	}
	deadline := time.After(d)
	for {
		select {
		case line, ok := <-s.lines:
			if !ok {
				return
			}
			if isEvent(line) {
				s.t.Fatalf("có sự kiện không mong đợi: %q", line)
			}
		case <-deadline:
			for {
				select {
				case line, ok := <-s.lines:
					if !ok {
						return
					}
					if isEvent(line) {
						s.t.Fatalf("có sự kiện không mong đợi: %q", line)
					}
				default:
					return
				}
			}
		}
	}
}

func TestStudioMembersReceiveSessionEvents(t *testing.T) {
	s := newEventServer(t, func(e *eventTimings) { e.recheck = time.Hour })
	editor := signUpAs(t, s.Config.Handler, "editor@example.com")
	viewer := signUpAs(t, s.Config.Handler, "viewer@example.com")
	outsider := signUpAs(t, s.Config.Handler, "outsider@example.com")
	inviteStudioMember(t, s, s.client, editor, "editor")
	inviteStudioMember(t, s, s.client, viewer, "viewer")

	// Người ngoài thấy như buổi chụp không tồn tại; thiếu đăng nhập là 401.
	if st := openFor(t, s.URL, s.sid, outsider.token); st.res.StatusCode != http.StatusNotFound {
		t.Fatalf("người ngoài: %d, muốn 404", st.res.StatusCode)
	}
	if st := openFor(t, s.URL, s.sid, ""); st.res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("thiếu đăng nhập: %d, muốn 401", st.res.StatusCode)
	}

	streams := map[string]*stream{
		"chủ":    openFor(t, s.URL, s.sid, s.client.token),
		"editor": openFor(t, s.URL, s.sid, editor.token),
		"viewer": openFor(t, s.URL, s.sid, viewer.token),
	}
	for name, st := range streams {
		if st.res.StatusCode != http.StatusOK {
			t.Fatalf("%s mở luồng: %d", name, st.res.StatusCode)
		}
		st.until(`data: {"revision":0}`)
	}

	// Ảnh mới do editor đẩy tới mọi người đang theo dõi, kể cả người tether.
	img := pushImageAs(t, editor, s.sid, "e1")
	for _, st := range streams {
		st.until(`data: {"revision":1}`)
	}

	// Sửa đánh giá/cờ (metadata) rồi xoá ảnh đều phát tín hiệu revision tới tất cả.
	if rec := s.client.do(t, "PUT", "/v1/images/"+img+"/edit",
		protocol.PutEditRequest{Rating: 5, Flagged: true, DeviceID: "ipad"}); rec.Code != http.StatusOK {
		t.Fatalf("sửa metadata: %d %s", rec.Code, rec.Body.String())
	}
	for _, st := range streams {
		st.until(`data: {"revision":2}`)
	}
	if rec := s.client.do(t, "DELETE", "/v1/images/"+img, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá ảnh: %d %s", rec.Code, rec.Body.String())
	}
	for _, st := range streams {
		st.until(`data: {"revision":3}`)
	}

	// Viewer chỉ đọc: đẩy ảnh bị từ chối 403 forbidden, không có sự kiện nào rò ra.
	if rec := viewer.do(t, "POST", "/v1/sessions/"+s.sid+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: "v1", Filename: "v1", Format: "NEF"}},
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer đẩy ảnh: %d, muốn 403", rec.Code)
	}
	for _, st := range streams {
		st.quiet(100 * time.Millisecond)
	}
}

func TestStudioMemberRemovedClosesOpenStream(t *testing.T) {
	// Lượt kiểm quyền định kỳ đặt xa để chứng minh kênh đóng do sự kiện gỡ thành viên.
	s := newEventServer(t, func(e *eventTimings) { e.recheck = time.Hour })
	editor := signUpAs(t, s.Config.Handler, "editor@example.com")
	inviteStudioMember(t, s, s.client, editor, "editor")
	editorID := userIDOf(t, editor)

	ownerStream := openFor(t, s.URL, s.sid, s.client.token)
	ownerStream.until(`data: {"revision":0}`)
	editorStream := openFor(t, s.URL, s.sid, editor.token)
	editorStream.until(`data: {"revision":0}`)

	if rec := s.client.do(t, "DELETE", "/v1/studio/members/"+editorID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("gỡ thành viên: %d %s", rec.Code, rec.Body.String())
	}
	// Luồng đang mở phải kết thúc ngay, không đợi recheck.
	editorStream.until("")
	// Mở lại thì 404 như buổi chụp không tồn tại.
	if st := openFor(t, s.URL, s.sid, editor.token); st.res.StatusCode != http.StatusNotFound {
		t.Fatalf("người bị gỡ mở lại: %d, muốn 404", st.res.StatusCode)
	}

	// Chủ vẫn nhận sự kiện tiếp; người bị gỡ không còn nhận gì.
	s.push(t, "b")
	ownerStream.until("event: revision")
	ownerStream.until(`data: {"revision":1}`)
}

func TestStudioRoleChangeTakesEffectOnOpenStream(t *testing.T) {
	s := newEventServer(t, func(e *eventTimings) { e.recheck = time.Hour })
	member := signUpAs(t, s.Config.Handler, "member@example.com")
	inviteStudioMember(t, s, s.client, member, "viewer")
	memberID := userIDOf(t, member)

	st := openFor(t, s.URL, s.sid, member.token)
	st.until(`data: {"revision":0}`)

	// Nâng lên editor: kênh đang mở vẫn đọc được và bắt đầu có quyền ghi ngay,
	// không phải mở lại kết nối.
	if rec := s.client.do(t, "PATCH", "/v1/studio/members/"+memberID, map[string]any{"role": "editor"}); rec.Code != http.StatusOK {
		t.Fatalf("đổi vai trò: %d %s", rec.Code, rec.Body.String())
	}
	img := pushImageAs(t, member, s.sid, "m1")
	st.until(`data: {"revision":1}`)

	// Hạ về viewer: vẫn đọc được sự kiện (ma trận cho mọi vai trò xem), nhưng ghi bị chặn.
	if rec := s.client.do(t, "PATCH", "/v1/studio/members/"+memberID, map[string]any{"role": "viewer"}); rec.Code != http.StatusOK {
		t.Fatalf("hạ vai trò: %d %s", rec.Code, rec.Body.String())
	}
	if rec := member.do(t, "PUT", "/v1/images/"+img+"/edit", protocol.PutEditRequest{Rating: 2}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer sửa ảnh: %d, muốn 403", rec.Code)
	}
	s.push(t, "c")
	st.until(`data: {"revision":2}`)
}

func TestStudioStreamsDoNotLeakAcrossStudios(t *testing.T) {
	s := newEventServer(t, func(e *eventTimings) { e.recheck = time.Hour })
	editor := signUpAs(t, s.Config.Handler, "editor@example.com")
	inviteStudioMember(t, s, s.client, editor, "editor")

	other := signUpAs(t, s.Config.Handler, "studio2@example.com")
	otherSess := decodeInto[struct {
		ID string `json:"ID"`
	}](t, other.do(t, "POST", "/v1/sessions", map[string]any{"name": "Studio khác"})).ID
	otherStream := openFor(t, s.URL, otherSess, other.token)
	otherStream.until(`data: {"revision":0}`)
	editorStream := openFor(t, s.URL, s.sid, editor.token)
	editorStream.until(`data: {"revision":0}`)

	// Thành viên studio này không mở được buổi chụp của studio khác.
	if st := openFor(t, s.URL, otherSess, editor.token); st.res.StatusCode != http.StatusNotFound {
		t.Fatalf("thành viên sang studio khác: %d, muốn 404", st.res.StatusCode)
	}

	s.push(t, "a")
	s.push(t, "b")
	editorStream.until(`data: {"revision":2}`)
	otherStream.quiet(150 * time.Millisecond)

	pushImageAs(t, other, otherSess, "x")
	otherStream.until(`data: {"revision":1}`)
	editorStream.quiet(150 * time.Millisecond)
}

func TestStudioOwnerDeletionClosesMemberStream(t *testing.T) {
	// Xoá tài khoản chủ studio cũng là xoá studio: thành viên đang xem phải bị cắt.
	s := newEventServer(t, func(e *eventTimings) { e.recheck = time.Hour })
	viewer := signUpAs(t, s.Config.Handler, "viewer@example.com")
	inviteStudioMember(t, s, s.client, viewer, "viewer")
	st := openFor(t, s.URL, s.sid, viewer.token)
	st.until(`data: {"revision":0}`)

	if rec := s.client.do(t, "POST", "/v1/me/delete", map[string]any{"password": "mat-khau-du-dai-12"}); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá tài khoản chủ: %d %s", rec.Code, rec.Body.String())
	}
	st.until("")
	if again := openFor(t, s.URL, s.sid, viewer.token); again.res.StatusCode != http.StatusNotFound {
		t.Fatalf("mở lại sau khi studio bị xoá: %d, muốn 404", again.res.StatusCode)
	}
}
