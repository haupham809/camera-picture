package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/events"
	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/recipe"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

type studioEnv struct {
	h           http.Handler
	srv         *Server
	st          *memory.Store
	exportRepo  export.Repo
	presets     preset.Repo
	galleryRepo *gallery.MemRepo
	managed     *readableManaged
}

func newStudioEnv(t *testing.T) *studioEnv {
	t.Helper()
	tick := 0
	base := time.Date(2026, 8, 24, 10, 0, 0, 0, time.UTC)
	st := memory.New(ids.New, func() time.Time {
		tick++
		return base.Add(time.Duration(tick) * time.Second)
	})
	authSvc := auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{}, time.Now).
		WithHashCost(bcrypt.MinCost)
	managed := &readableManaged{fakeManaged: &fakeManaged{store: st, quota: 1 << 30, objects: map[string]int64{}}}
	srv := New(st, authSvc, StorageDeps{Registry: storage.NewRegistry(managed)}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	pre := preset.NewMemRepo()
	srv.SetPresets(pre)
	srv.SetExportRecipes(recipe.NewMemRepo())
	srv.SetDeliveryProfiles(delivery.NewMemRepo())
	expRepo := export.NewMemRepo(time.Now)
	srv.SetExport(expRepo, managed)
	grepo := gallery.NewMemRepo(st)
	if err := srv.SetGallery(gallery.Deps{
		Repo: grepo, PublicBaseURL: "http://anh.test",
		ImageOrigins: []string{"https://minio.test"},
		TraceKey:     []byte("0123456789abcdef"),
	}, nil); err != nil {
		t.Fatal(err)
	}
	srv.SetEvents(events.NewHub())
	srv.SetPublicBaseURL("https://app.test")
	return &studioEnv{h: srv.Routes(), srv: srv, st: st, exportRepo: expRepo, presets: pre, galleryRepo: grepo, managed: managed}
}

type studioRoles struct {
	owner, editor, viewer, outsider *testClient
}

func (e *studioEnv) withRoles(t *testing.T) studioRoles {
	t.Helper()
	r := studioRoles{
		owner:    signUpAs(t, e.h, "chu@studio.test"),
		editor:   signUpAs(t, e.h, "chinh@studio.test"),
		viewer:   signUpAs(t, e.h, "xem@studio.test"),
		outsider: signUpAs(t, e.h, "ngoai@studio.test"),
	}
	e.inviteAndAccept(t, r.owner, r.editor, "editor")
	e.inviteAndAccept(t, r.owner, r.viewer, "viewer")
	return r
}

func (e *studioEnv) inviteAndAccept(t *testing.T, inviter, invitee *testClient, role string) {
	t.Helper()
	rec := inviter.do(t, "POST", "/v1/studio/invites", map[string]any{"role": role, "maxUses": 1})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo lời mời: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode invite: %v", err)
	}
	if out.Token == "" || !strings.HasSuffix(out.URL, "/studio/invite/"+out.Token) {
		t.Fatalf("lời mời thiếu token/url: %s", rec.Body.String())
	}
	rec = invitee.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": out.Token})
	if rec.Code != http.StatusOK {
		t.Fatalf("nhận lời mời: %d %s", rec.Code, rec.Body.String())
	}
}

func studioSession(t *testing.T, c *testClient, name string) string {
	t.Helper()
	rec := c.do(t, "POST", "/v1/sessions", map[string]any{"name": name})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo session: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[store.Session](t, rec).ID
}

func studioImage(t *testing.T, c *testClient, sessionID, clientID string) string {
	t.Helper()
	rec := c.do(t, "POST", "/v1/sessions/"+sessionID+"/images/batch",
		protocol.BatchImagesRequest{Images: []protocol.ImageInput{{
			ClientID: clientID, Filename: clientID + ".NEF", Format: protocol.FormatNEF,
			ByteSize: 1024, CapturedAt: time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC), IsRaw: true,
		}}})
	if rec.Code != http.StatusOK {
		t.Fatalf("batch ảnh: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.BatchImagesResponse](t, rec).IDs[clientID]
}

func studioPreset(t *testing.T, c *testClient, name string, cube bool) presetPayload {
	t.Helper()
	body := map[string]any{"name": name, "basic": map[string]float64{"exposure": 0.1}}
	if cube {
		body = map[string]any{"name": name, "cube": tinyCube}
	}
	rec := c.do(t, "POST", "/v1/presets", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo preset: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[presetPayload](t, rec)
}

func studioShare(t *testing.T, c *testClient, sessionID string) (id, token string) {
	t.Helper()
	rec := c.do(t, "POST", "/v1/sessions/"+sessionID+"/shares", map[string]any{})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo share: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.ID, out.Token
}

func studioRecipe(t *testing.T, c *testClient, name string) string {
	t.Helper()
	rec := c.do(t, "POST", "/v1/export-recipes", map[string]any{"name": name})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo công thức xuất: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("decode công thức xuất: %v %s", err, rec.Body.String())
	}
	return out.ID
}

func studioLogoPNG(t *testing.T, size int) string {
	t.Helper()
	im := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i := range im.Pix {
		im.Pix[i] = 200
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func wantForbidden(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	wantError(t, rec, http.StatusForbidden, protocol.ErrCodeForbidden)
}

func wantNotFound(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	wantError(t, rec, http.StatusNotFound, protocol.ErrCodeNotFound)
}

func TestStudioInviteTokensHashesAndManagement(t *testing.T) {
	env := newStudioEnv(t)
	owner := signUpAs(t, env.h, "chu@studio.test")
	ownerID := userID(t, owner)
	rec := owner.do(t, "POST", "/v1/studio/invites", map[string]any{"role": "editor", "maxUses": 3, "expiresInDays": 10})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo lời mời: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	var created struct {
		ID        string    `json:"id"`
		URL       string    `json:"url"`
		Token     string    `json:"token"`
		Role      string    `json:"role"`
		MaxUses   int       `json:"maxUses"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil {
		t.Fatal(err)
	}
	if !validStudioInviteToken(created.Token) || created.MaxUses != 3 || created.Role != "editor" ||
		!strings.HasPrefix(created.URL, "https://app.test/studio/invite/") {
		t.Fatalf("lời mời tạo ra = %+v", created)
	}
	if d := time.Until(created.ExpiresAt); d < 9*24*time.Hour || d > 11*24*time.Hour {
		t.Fatalf("hạn lời mời = %v", d)
	}
	// Chỉ lưu hash của token; danh sách không trả token thô.
	invites, err := env.st.ListStudioInvites(context.Background(), ownerID)
	if err != nil || len(invites) != 1 {
		t.Fatalf("ListStudioInvites = %+v, %v", invites, err)
	}
	sum := sha256.Sum256([]byte(created.Token))
	if !bytes.Equal(invites[0].TokenHash, sum[:]) || bytes.Contains(invites[0].TokenHash, []byte(created.Token)) {
		t.Fatalf("token không được lưu dạng hash: %x", invites[0].TokenHash)
	}
	list := owner.do(t, "GET", "/v1/studio/invites", nil)
	if list.Code != 200 || strings.Contains(list.Body.String(), created.Token) ||
		!strings.Contains(list.Body.String(), created.ID) {
		t.Fatalf("danh sách lời mời: %d %s", list.Code, list.Body.String())
	}
	if info := owner.do(t, "GET", "/v1/studio", nil); info.Code != 200 ||
		!strings.Contains(info.Body.String(), created.ID) ||
		strings.Contains(info.Body.String(), created.Token) {
		t.Fatalf("thông tin studio: %d %s", info.Code, info.Body.String())
	}

	// Thu hồi: idempotent; người khác không thu hồi được.
	rec = owner.do(t, "DELETE", "/v1/studio/invites/"+created.ID, nil)
	if rec.Code != 204 {
		t.Fatalf("thu hồi: %d %s", rec.Code, rec.Body.String())
	}
	if rec := owner.do(t, "DELETE", "/v1/studio/invites/"+created.ID, nil); rec.Code != 204 {
		t.Fatalf("thu hồi lần hai: %d", rec.Code)
	}
	join := signUpAs(t, env.h, "vao@studio.test")
	wantNotFound(t, join.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": created.Token}))

	// Lời mời hết hạn.
	rawExpired := strings.Repeat("A", 43)
	expired, err := env.st.ListStudioInvites(context.Background(), ownerID)
	if err != nil {
		t.Fatal(err)
	}
	_ = expired
	now := time.Now().UTC()
	if err := env.st.CreateStudioInvite(context.Background(), store.StudioInvite{
		ID: ids.New(), StudioOwnerID: ownerID, Role: store.StudioRoleViewer,
		TokenHash: hashStudioInviteToken(rawExpired), CreatedBy: ownerID,
		MaxUses: 1, CreatedAt: now.Add(-48 * time.Hour), ExpiresAt: now.Add(-time.Hour),
	}, 20); err != nil {
		t.Fatal(err)
	}
	wantNotFound(t, join.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": rawExpired}))

	// Nhập liệu sai.
	for name, body := range map[string]map[string]any{
		"role owner":  {"role": "owner"},
		"hạn 0 ngày":  {"role": "editor", "expiresInDays": 0},
		"hạn 31 ngày": {"role": "editor", "expiresInDays": 31},
		"maxUses 0":   {"role": "editor", "maxUses": 0},
		"maxUses 101": {"role": "editor", "maxUses": 101},
	} {
		if rec := owner.do(t, "POST", "/v1/studio/invites", body); rec.Code != 400 {
			t.Errorf("%s: %d %s, muốn 400", name, rec.Code, rec.Body.String())
		}
	}
}

func TestStudioInviteRateLimit(t *testing.T) {
	env := newStudioEnv(t)
	env.srv.SetClientIP(func(r *http.Request) string { return r.Header.Get("X-Test-IP") })
	env.srv.studioLimit.reset()
	u := signUpAs(t, env.h, "a@studio.test")
	doIP := func(ip string) *httptest.ResponseRecorder {
		body := bytes.NewReader([]byte(`{"token":"` + strings.Repeat("B", 43) + `"}`))
		req := httptest.NewRequest("POST", "/v1/studio/invites/accept", body)
		req.Header.Set("Authorization", "Bearer "+u.token)
		req.Header.Set("X-Test-IP", ip)
		rec := httptest.NewRecorder()
		env.h.ServeHTTP(rec, req)
		return rec
	}
	for i := 0; i < studioAcceptMaxPerClient; i++ {
		if rec := doIP("203.0.113.9"); rec.Code != 404 {
			t.Fatalf("lượt %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	rec := doIP("203.0.113.9")
	wantError(t, rec, http.StatusTooManyRequests, protocol.ErrCodeRateLimited)
	if rec.Header().Get("Retry-After") == "" {
		t.Error("thiếu Retry-After")
	}
}

func TestStudioManagementInvariants(t *testing.T) {
	env := newStudioEnv(t)
	roles := env.withRoles(t)
	ownerID, editorID, viewerID := userID(t, roles.owner), userID(t, roles.editor), userID(t, roles.viewer)
	outsiderID := userID(t, roles.outsider)

	// Thông tin vai trò từng người.
	for name, tc := range map[string]struct {
		c    *testClient
		role string
	}{
		"owner": {roles.owner, "owner"}, "editor": {roles.editor, "editor"}, "viewer": {roles.viewer, "viewer"},
	} {
		rec := tc.c.do(t, "GET", "/v1/studio", nil)
		if rec.Code != 200 {
			t.Fatalf("%s GET /v1/studio: %d %s", name, rec.Code, rec.Body)
		}
		var info studioInfoPayload
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		if info.Role != tc.role || len(info.Members) != 3 {
			t.Errorf("%s studio info = %+v", name, info)
		}
		if tc.role != "owner" && len(info.Invites) != 0 {
			t.Errorf("%s thấy danh sách lời mời: %+v", name, info.Invites)
		}
	}
	// Outsider có studio riêng (chỉ mình), không thấy studio của owner.
	outInfo := decodeInto[studioInfoPayload](t, roles.outsider.do(t, "GET", "/v1/studio", nil))
	if outInfo.StudioOwnerID != outsiderID || len(outInfo.Members) != 1 || outInfo.Members[0].Role != "owner" {
		t.Fatalf("studio riêng của outsider = %+v", outInfo)
	}

	// Chỉ chủ quản lý thành viên.
	for name, tc := range map[string]*testClient{"editor": roles.editor, "viewer": roles.viewer} {
		wantForbidden(t, tc.do(t, "POST", "/v1/studio/invites", map[string]any{"role": "viewer"}))
		wantForbidden(t, tc.do(t, "PATCH", "/v1/studio/members/"+viewerID, map[string]any{"role": "editor"}))
		wantForbidden(t, tc.do(t, "DELETE", "/v1/studio/members/"+viewerID, nil))
		wantForbidden(t, tc.do(t, "POST", "/v1/studio/transfer-owner", map[string]any{"userId": editorID}))
		if rec := tc.do(t, "GET", "/v1/studio/invites", nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s GET invites: %d", name, rec.Code)
		}
	}
	wantError(t, roles.owner.do(t, "PATCH", "/v1/studio/members/"+ownerID, map[string]any{"role": "editor"}),
		http.StatusBadRequest, protocol.ErrCodeInvalidInput)
	wantNotFound(t, roles.owner.do(t, "PATCH", "/v1/studio/members/"+outsiderID, map[string]any{"role": "editor"}))
	wantNotFound(t, roles.owner.do(t, "DELETE", "/v1/studio/members/"+outsiderID, nil))

	// Đổi vai trò rồi xoá thành viên.
	if rec := roles.owner.do(t, "PATCH", "/v1/studio/members/"+viewerID, map[string]any{"role": "editor"}); rec.Code != 200 {
		t.Fatalf("đổi vai trò: %d %s", rec.Code, rec.Body)
	}
	if m, err := env.st.GetStudioMember(context.Background(), ownerID, viewerID); err != nil || m.Role != store.StudioRoleEditor {
		t.Fatalf("vai trò mới = %+v, %v", m, err)
	}
	if rec := roles.owner.do(t, "DELETE", "/v1/studio/members/"+viewerID, nil); rec.Code != 204 {
		t.Fatalf("xoá thành viên: %d %s", rec.Code, rec.Body)
	}
	// Đã xoá thì không còn thấy dữ liệu studio.
	if rec := roles.viewer.do(t, "GET", "/v1/studio", nil); rec.Code != 200 {
		t.Fatalf("viewer sau khi bị xoá: %d", rec.Code)
	}
	if info := decodeInto[studioInfoPayload](t, roles.viewer.do(t, "GET", "/v1/studio", nil)); info.StudioOwnerID == ownerID {
		t.Fatalf("thành viên đã xoá vẫn ở studio cũ: %+v", info)
	}
	// Không xoá được tài khoản gốc và không tự xoá chủ cuối.
	wantError(t, roles.owner.do(t, "DELETE", "/v1/studio/members/"+ownerID, nil), http.StatusConflict, protocol.ErrCodeConflict)

	// Chuyển quyền chủ: người cũ thành editor, người mới thành owner.
	if rec := roles.owner.do(t, "POST", "/v1/studio/transfer-owner", map[string]any{"userId": editorID}); rec.Code != 204 {
		t.Fatalf("chuyển quyền chủ: %d %s", rec.Code, rec.Body)
	}
	oldInfo := decodeInto[studioInfoPayload](t, roles.owner.do(t, "GET", "/v1/studio", nil))
	if oldInfo.Role != "editor" || oldInfo.StudioOwnerID != ownerID {
		t.Fatalf("cựu chủ sau chuyển = %+v", oldInfo)
	}
	newInfo := decodeInto[studioInfoPayload](t, roles.editor.do(t, "GET", "/v1/studio", nil))
	if newInfo.Role != "owner" {
		t.Fatalf("chủ mới = %+v", newInfo)
	}
	wantForbidden(t, roles.owner.do(t, "POST", "/v1/studio/invites", map[string]any{"role": "viewer"}))
	if rec := roles.editor.do(t, "POST", "/v1/studio/invites", map[string]any{"role": "viewer"}); rec.Code != http.StatusCreated {
		t.Fatalf("chủ mới tạo lời mời: %d %s", rec.Code, rec.Body)
	}
	// Chủ mới không xoá được tài khoản gốc (neo dữ liệu).
	wantError(t, roles.editor.do(t, "DELETE", "/v1/studio/members/"+ownerID, nil), http.StatusConflict, protocol.ErrCodeConflict)
	// Chủ duy nhất không tự xoá được.
	wantError(t, roles.editor.do(t, "DELETE", "/v1/studio/members/"+editorID, nil), http.StatusConflict, protocol.ErrCodeConflict)
}

func TestStudioInviteLimitsThroughAPI(t *testing.T) {
	env := newStudioEnv(t)
	owner := signUpAs(t, env.h, "chu@studio.test")
	other := signUpAs(t, env.h, "khac@studio.test")
	ownerID := userID(t, owner)

	// Lời mời maxUses=1: người thứ hai nhận được 409.
	rec := owner.do(t, "POST", "/v1/studio/invites",
		map[string]any{"role": "viewer", "maxUses": 1, "expiresInDays": 1})
	if rec.Code != 201 {
		t.Fatalf("tạo lời mời: %d %s", rec.Code, rec.Body)
	}
	token := decodeInto[createStudioInviteResponse](t, rec).Token
	first := signUpAs(t, env.h, "mot@studio.test")
	if rec := first.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": token}); rec.Code != 200 {
		t.Fatalf("nhận lần 1: %d %s", rec.Code, rec.Body)
	}
	// Nhận lại cùng người là idempotent.
	if rec := first.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": token}); rec.Code != 200 {
		t.Fatalf("nhận lại: %d %s", rec.Code, rec.Body)
	}
	wantError(t, other.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": token}),
		http.StatusConflict, protocol.ErrCodeConflict)

	// Cùng studio thì nhận lại là idempotent.
	rec = owner.do(t, "POST", "/v1/studio/invites", map[string]any{"role": "editor"})
	secondToken := decodeInto[createStudioInviteResponse](t, rec).Token
	if rec := first.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": secondToken}); rec.Code != 200 {
		t.Fatalf("nhận lời mời cùng studio: %d %s", rec.Code, rec.Body)
	}

	// Mã lời mời rác -> 404.
	wantNotFound(t, other.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": "khong-phai-token"}))
	// Chủ studio có thành viên không rời sang studio khác được (409).
	otherInvite := other.do(t, "POST", "/v1/studio/invites", map[string]any{"role": "viewer"})
	if otherInvite.Code != 201 {
		t.Fatalf("tạo lời mời studio khác: %d", otherInvite.Code)
	}
	otherToken := decodeInto[createStudioInviteResponse](t, otherInvite).Token
	wantError(t, owner.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": otherToken}),
		http.StatusConflict, protocol.ErrCodeConflict)
	// Studio của owner vẫn nguyên.
	info := decodeInto[studioInfoPayload](t, owner.do(t, "GET", "/v1/studio", nil))
	if info.StudioOwnerID != ownerID || len(info.Members) != 2 {
		t.Fatalf("studio owner sau các lời mời hỏng = %+v", info)
	}
}

func TestStudioInviteConcurrentAccept(t *testing.T) {
	env := newStudioEnv(t)
	owner := signUpAs(t, env.h, "chu@studio.test")
	rec := owner.do(t, "POST", "/v1/studio/invites", map[string]any{"role": "viewer", "maxUses": 2})
	if rec.Code != 201 {
		t.Fatalf("tạo lời mời: %d %s", rec.Code, rec.Body)
	}
	token := decodeInto[createStudioInviteResponse](t, rec).Token
	const n = 6
	clients := make([]*testClient, n)
	for i := range clients {
		clients[i] = signUpAs(t, env.h, fmt.Sprintf("u%d@studio.test", i))
	}
	statuses := make([]int, n)
	var wg sync.WaitGroup
	for i := range clients {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := doAuth(t, env.h, clients[i].token, "POST", "/v1/studio/invites/accept",
				map[string]any{"token": token})
			statuses[i] = r.Code
		}(i)
	}
	wg.Wait()
	ok, conflict := 0, 0
	for _, code := range statuses {
		switch code {
		case http.StatusOK:
			ok++
		case http.StatusConflict:
			conflict++
		default:
			t.Errorf("mã lạ: %d", code)
		}
	}
	if ok != 2 || conflict != n-2 {
		t.Fatalf("ok=%d conflict=%d, muốn 2/%d", ok, conflict, n-2)
	}
	invites, _ := env.st.ListStudioInvites(context.Background(), userID(t, owner))
	if len(invites) != 1 || invites[0].Uses != 2 {
		t.Fatalf("lượt dùng = %+v", invites)
	}
}

// TestStudioRouteRoles kiểm từng nhóm route chính với owner/editor/viewer/người ngoài.
func TestStudioRouteRoles(t *testing.T) {
	env := newStudioEnv(t)
	roles := env.withRoles(t)
	ownerID := userID(t, roles.owner)
	editorID := userID(t, roles.editor)
	if rec := roles.owner.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "managed"}); rec.Code != 200 {
		t.Fatalf("chọn nơi lưu managed: %d %s", rec.Code, rec.Body)
	}
	ownerPreset := studioPreset(t, roles.owner, "Cưới ấm", true)
	ownerRecipe := studioRecipe(t, roles.owner, "Công thức studio")
	ownerLogo := studioLogoPNG(t, 8)

	type roleCtx struct {
		name string
		c    *testClient
		role string
	}
	all := []roleCtx{
		{"owner", roles.owner, "owner"},
		{"editor", roles.editor, "editor"},
		{"viewer", roles.viewer, "viewer"},
		{"outsider", roles.outsider, "outsider"},
	}
	allowedWrite := func(role string) bool { return role == "owner" || role == "editor" }
	allowedRead := func(role string) bool { return role != "outsider" }

	// --- buổi chụp ---
	for _, rc := range all {
		t.Run("sessions/"+rc.name, func(t *testing.T) {
			sid := studioSession(t, roles.owner, "Buổi của chủ")
			img := studioImage(t, roles.owner, sid, "a")
			_ = img
			if rec := rc.c.do(t, "GET", "/v1/sessions", nil); rec.Code != 200 {
				t.Errorf("list: %d", rec.Code)
			} else if !allowedRead(rc.role) && strings.Contains(rec.Body.String(), sid) {
				t.Errorf("người ngoài thấy buổi chụp: %s", rec.Body.String())
			} else if allowedRead(rc.role) && !strings.Contains(rec.Body.String(), sid) {
				t.Errorf("thành viên không thấy buổi chụp: %s", rec.Body.String())
			}
			rec := rc.c.do(t, "GET", "/v1/sessions/"+sid+"/changes?since=0", nil)
			if allowedRead(rc.role) {
				if rec.Code != 200 {
					t.Errorf("changes: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "GET", "/v1/sessions/"+sid+"/xmp", nil)
			if allowedRead(rc.role) {
				if rec.Code != 200 {
					t.Errorf("xmp: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "GET", "/v1/sessions/"+sid+"/contact-sheet", nil)
			if allowedRead(rc.role) {
				if rec.Code != http.StatusNotImplemented {
					t.Errorf("contact-sheet chưa bật: %d, muốn 501", rec.Code)
				}
			} else {
				wantNotFound(t, rec)
			}

			// Tạo buổi chụp: editor tạo được, và buổi đó thuộc studio của owner.
			rec = rc.c.do(t, "POST", "/v1/sessions", map[string]any{"name": "Mới"})
			if allowedWrite(rc.role) || rc.role == "outsider" {
				if rec.Code != http.StatusCreated {
					t.Errorf("tạo session: %d %s", rec.Code, rec.Body)
				} else if rc.role == "editor" {
					created := decodeInto[store.Session](t, rec)
					if created.UserID != ownerID {
						t.Errorf("buổi chụp editor tạo thuộc %q, muốn %q", created.UserID, ownerID)
					}
				}
			} else {
				wantForbidden(t, rec)
			}

			for name, call := range map[string]func() *httptest.ResponseRecorder{
				"rename": func() *httptest.ResponseRecorder {
					return rc.c.do(t, "PATCH", "/v1/sessions/"+sid, map[string]any{"name": "Đổi", "clientName": ""})
				},
				"look": func() *httptest.ResponseRecorder {
					return rc.c.do(t, "PUT", "/v1/sessions/"+sid+"/look",
						map[string]any{"overrides": map[string]any{"exposure": 0.1}})
				},
				"clearLook": func() *httptest.ResponseRecorder {
					return rc.c.do(t, "DELETE", "/v1/sessions/"+sid+"/look", nil)
				},
				"batch": func() *httptest.ResponseRecorder {
					return rc.c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch", protocol.BatchImagesRequest{})
				},
				"renameImages": func() *httptest.ResponseRecorder {
					return rc.c.do(t, "POST", "/v1/sessions/"+sid+"/rename-images", map[string]any{"pattern": "{so}"})
				},
				"delete": func() *httptest.ResponseRecorder {
					delSid := studioSession(t, roles.owner, "Xoá tôi")
					return rc.c.do(t, "DELETE", "/v1/sessions/"+delSid, nil)
				},
				"camera": func() *httptest.ResponseRecorder {
					return rc.c.do(t, "POST", "/v1/cameras", map[string]any{
						"manufacturer": "Nikon", "model": "Z 8", "transport": "wifi", "capabilities": []string{"remoteShutter"},
					})
				},
			} {
				rec := call()
				want := 0
				if allowedWrite(rc.role) {
					want = 200
					if name == "delete" || name == "clearLook" {
						want = 204
					}
				} else if rc.role == "viewer" {
					want = http.StatusForbidden
				} else {
					want = http.StatusNotFound
				}
				if rc.role == "outsider" && name == "camera" {
					// Người ngoài vẫn thao tác được studio riêng của mình.
					want = 200
				}
				if rec.Code != want {
					t.Errorf("%s: %d %s, muốn %d", name, rec.Code, rec.Body, want)
				}
				if rec.Code == http.StatusForbidden {
					wantForbidden(t, rec)
				}
			}
		})
	}

	// --- ảnh và chỉnh sửa ---
	for _, rc := range all {
		t.Run("images/"+rc.name, func(t *testing.T) {
			sid := studioSession(t, roles.owner, "Ảnh")
			img := studioImage(t, roles.owner, sid, "edit-"+rc.name)
			assetKey := storage.UserPrefix(ownerID) + "k"
			env.managed.put(assetKey, 1)
			if err := env.st.ConfirmAsset(context.Background(), img, store.AssetCommit{
				Tier: protocol.TierPreview, Provider: "managed", StorageKey: assetKey, ByteSize: 1, QuotaBytes: -1,
			}); err != nil {
				t.Fatalf("ConfirmAsset: %v", err)
			}
			if rec := roles.owner.do(t, "PUT", "/v1/images/"+img+"/edit",
				protocol.PutEditRequest{Rating: 2}); rec.Code != 200 {
				t.Fatalf("tạo lịch sử: %d %s", rec.Code, rec.Body)
			}
			entries, err := env.st.EditHistory(context.Background(), img, 10)
			if err != nil || len(entries) == 0 {
				t.Fatalf("EditHistory: %v %v", entries, err)
			}
			entryID := entries[0].ID

			// Đọc.
			rec := rc.c.do(t, "GET", "/v1/images/"+img+"/edits", nil)
			if allowedRead(rc.role) {
				if rec.Code != 200 {
					t.Errorf("edits: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "GET", "/v1/images/"+img+"/assets/preview/download-url", nil)
			if allowedRead(rc.role) {
				if rec.Code != 200 {
					t.Errorf("download-url: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}
			// Ghi.
			rec = rc.c.do(t, "PUT", "/v1/images/"+img+"/edit", protocol.PutEditRequest{Rating: 4})
			if allowedWrite(rc.role) {
				if rec.Code != 200 {
					t.Errorf("putEdit: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "POST", "/v1/images/"+img+"/edits/"+entryID+"/restore", nil)
			if allowedWrite(rc.role) {
				if rec.Code != 200 {
					t.Errorf("restore: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "POST", "/v1/images/"+img+"/assets/upload-url",
				protocol.UploadURLRequest{Tier: protocol.TierThumb, ByteSize: 10})
			if allowedWrite(rc.role) {
				if rec.Code != 200 {
					t.Errorf("upload-url: %d %s", rec.Code, rec.Body)
				} else {
					var ticket protocol.AssetURLResponse
					if err := json.Unmarshal(rec.Body.Bytes(), &ticket); err != nil {
						t.Fatal(err)
					}
					if !strings.HasPrefix(ticket.StorageKey, storage.UserPrefix(ownerID)) ||
						strings.Contains(ticket.StorageKey, editorID) {
						t.Errorf("khoá upload phải nằm dưới tiền tố chủ studio: %q", ticket.StorageKey)
					}
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "POST", "/v1/images/"+img+"/assets/confirm",
				protocol.ConfirmAssetRequest{Tier: "linh-tinh", StorageKey: "x"})
			if allowedWrite(rc.role) {
				if rec.Code != http.StatusBadRequest {
					t.Errorf("confirm: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			delImg := studioImage(t, roles.owner, sid, "del-"+rc.name)
			rec = rc.c.do(t, "DELETE", "/v1/images/"+delImg, nil)
			if allowedWrite(rc.role) {
				if rec.Code != 204 {
					t.Errorf("delete image: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
		})
	}

	// --- preset ---
	for _, rc := range all {
		t.Run("presets/"+rc.name, func(t *testing.T) {
			rec := rc.c.do(t, "GET", "/v1/presets", nil)
			if rec.Code != 200 {
				t.Fatalf("list presets: %d", rec.Code)
			}
			if allowedRead(rc.role) {
				if !strings.Contains(rec.Body.String(), ownerPreset.ID) {
					t.Errorf("không thấy preset studio: %s", rec.Body.String())
				}
			} else if strings.Contains(rec.Body.String(), ownerPreset.ID) {
				t.Errorf("người ngoài thấy preset studio: %s", rec.Body.String())
			}
			rec = rc.c.do(t, "GET", "/v1/presets/"+ownerPreset.ID+"/lut", nil)
			if allowedRead(rc.role) {
				if rec.Code != 200 {
					t.Errorf("lut: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "POST", "/v1/presets", map[string]any{
				"name": "Tạo bởi " + rc.name, "basic": map[string]float64{"exposure": 0.2},
			})
			if allowedWrite(rc.role) || rc.role == "outsider" {
				if rec.Code != http.StatusCreated {
					t.Errorf("create preset: %d %s", rec.Code, rec.Body)
				} else if rc.role == "editor" {
					id := decodeInto[presetPayload](t, rec).ID
					list := roles.owner.do(t, "GET", "/v1/presets", nil).Body.String()
					if !strings.Contains(list, id) {
						t.Errorf("preset editor tạo không thuộc studio: %s", list)
					}
				}
			} else {
				wantForbidden(t, rec)
			}
			fresh := studioPreset(t, roles.owner, "Sửa "+rc.name, false)
			rec = rc.c.do(t, "PUT", "/v1/presets/"+fresh.ID, map[string]any{"name": "Đổi tên"})
			if allowedWrite(rc.role) {
				if rec.Code != 200 {
					t.Errorf("rename preset: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			del := studioPreset(t, roles.owner, "Xoá "+rc.name, false)
			rec = rc.c.do(t, "DELETE", "/v1/presets/"+del.ID, nil)
			if allowedWrite(rc.role) {
				if rec.Code != 204 {
					t.Errorf("delete preset: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
		})
	}

	// --- album / link chia sẻ ---
	for _, rc := range all {
		t.Run("shares/"+rc.name, func(t *testing.T) {
			sid := studioSession(t, roles.owner, "Album")
			shareID, token := studioShare(t, roles.owner, sid)
			if rec := roles.owner.do(t, "PUT", "/v1/me/watermark-logo",
				map[string]any{"pngBase64": ownerLogo}); rec.Code != 200 {
				t.Fatalf("đặt logo: %d %s", rec.Code, rec.Body)
			}

			rec := rc.c.do(t, "GET", "/v1/sessions/"+sid+"/shares", nil)
			if allowedRead(rc.role) {
				if rec.Code != 200 || !strings.Contains(rec.Body.String(), shareID) {
					t.Errorf("list shares: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "POST", "/v1/sessions/"+sid+"/shares", map[string]any{})
			if allowedWrite(rc.role) {
				if rec.Code != http.StatusCreated {
					t.Errorf("create share: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			revokeID, _ := studioShare(t, roles.owner, sid)
			rec = rc.c.do(t, "DELETE", "/v1/shares/"+revokeID, nil)
			if allowedWrite(rc.role) {
				if rec.Code != 204 {
					t.Errorf("revoke: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			for route, path := range map[string]string{
				"feedback":    "/v1/shares/" + shareID + "/feedback",
				"submissions": "/v1/shares/" + shareID + "/submissions",
			} {
				rec := rc.c.do(t, "GET", path, nil)
				if allowedRead(rc.role) {
					if rec.Code != 200 {
						t.Errorf("%s: %d %s", route, rec.Code, rec.Body)
					}
				} else {
					wantNotFound(t, rec)
				}
			}
			rec = rc.c.do(t, "POST", "/v1/shares/"+shareID+"/submissions/"+ids.New()+"/reopen", nil)
			if allowedWrite(rc.role) {
				wantNotFound(t, rec)
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}

			rec = rc.c.do(t, "GET", "/v1/me/watermark-logo", nil)
			if allowedRead(rc.role) {
				if rec.Code != 200 {
					t.Errorf("get logo: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}
			logo := studioLogoPNG(t, 8)
			rec = rc.c.do(t, "PUT", "/v1/me/watermark-logo", map[string]any{"pngBase64": logo})
			if allowedWrite(rc.role) || rc.role == "outsider" {
				if rec.Code != 200 {
					t.Errorf("put logo: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantForbidden(t, rec)
			}
			// Thương hiệu album: đọc được theo vai trò xem; ghi cần quyền quản lý
			// link như logo; người ngoài ghi vào studio riêng của mình.
			rec = rc.c.do(t, "GET", "/v1/me/album-branding", nil)
			if rec.Code != 200 {
				t.Errorf("get branding: %d %s", rec.Code, rec.Body)
			}
			rec = rc.c.do(t, "PUT", "/v1/me/album-branding",
				map[string]any{"studioName": "Tên " + rc.name, "accent": "#4c8dff", "greeting": "Chào"})
			if allowedWrite(rc.role) || rc.role == "outsider" {
				if rec.Code != 200 {
					t.Errorf("put branding: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantForbidden(t, rec)
			}
			rec = rc.c.do(t, "PUT", "/v1/me/album-branding/logo", map[string]any{"pngBase64": logo})
			if allowedWrite(rc.role) || rc.role == "outsider" {
				if rec.Code != 200 {
					t.Errorf("put branding logo: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantForbidden(t, rec)
			}
			rec = rc.c.do(t, "PUT", "/v1/me/album-branding/cover", map[string]any{"pngBase64": logo})
			if allowedWrite(rc.role) || rc.role == "outsider" {
				if rec.Code != 200 {
					t.Errorf("put branding cover: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantForbidden(t, rec)
			}
			for _, route := range []string{"/v1/me/album-branding/logo", "/v1/me/album-branding/cover"} {
				rec = rc.c.do(t, "DELETE", route, nil)
				if rc.role == "viewer" {
					wantForbidden(t, rec)
				} else if rec.Code != 204 {
					t.Errorf("delete %s: %d %s", route, rec.Code, rec.Body)
				}
			}
			rec = rc.c.do(t, "DELETE", "/v1/me/album-branding", nil)
			if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else if rec.Code != 204 {
				t.Errorf("delete branding: %d %s", rec.Code, rec.Body)
			}
			rec = rc.c.do(t, "POST", "/v1/leak-trace", map[string]any{"imageBase64": "x"})
			if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else if rec.Code != http.StatusBadRequest {
				t.Errorf("leak-trace: %d %s, muốn 400 sau khi qua quyền", rec.Code, rec.Body)
			}
			rec = rc.c.do(t, "DELETE", "/v1/me/watermark-logo", nil)
			if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else if rec.Code != 204 {
				t.Errorf("delete logo: %d %s", rec.Code, rec.Body)
			}
			// Link công khai vẫn xem được không cần tài khoản.
			if rec := do(t, env.h, "GET", "/g/"+token+"/info", nil); rec.Code != 200 {
				t.Errorf("album công khai: %d %s", rec.Code, rec.Body)
			}
		})
	}

	// --- xuất ảnh ---
	for _, rc := range all {
		t.Run("export/"+rc.name, func(t *testing.T) {
			sid := studioSession(t, roles.owner, "Xuất")
			img := studioImage(t, roles.owner, sid, "exp-"+rc.name)
			rec := rc.c.do(t, "POST", "/v1/images/"+img+"/export", map[string]any{})
			if allowedWrite(rc.role) {
				if rec.Code != http.StatusConflict {
					t.Errorf("export image (không có file): %d %s, muốn 409", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "POST", "/v1/sessions/"+sid+"/export", map[string]any{})
			if allowedWrite(rc.role) {
				if rec.Code != http.StatusAccepted {
					t.Errorf("export session: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				// Viewer không xếp được việc xuất.
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			idsOut, err := env.exportRepo.Enqueue(context.Background(), []export.Job{{
				UserID: ownerID, SessionID: sid, ImageID: img, Payload: export.Payload{Quality: 90},
			}})
			if err != nil {
				t.Fatal(err)
			}
			rec = rc.c.do(t, "GET", "/v1/jobs/"+idsOut[0], nil)
			if allowedRead(rc.role) {
				if rec.Code != 200 {
					t.Errorf("get job: %d %s", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}

			// --- công thức xuất (TN-04) cũng theo vai trò studio ---
			rec = rc.c.do(t, "GET", "/v1/export-recipes", nil)
			if rec.Code != 200 {
				t.Errorf("list recipes: %d %s", rec.Code, rec.Body)
			} else if allowedRead(rc.role) {
				if !strings.Contains(rec.Body.String(), ownerRecipe) {
					t.Errorf("không thấy công thức studio: %s", rec.Body.String())
				}
			} else if strings.Contains(rec.Body.String(), ownerRecipe) {
				t.Errorf("người ngoài thấy công thức studio: %s", rec.Body.String())
			}
			rec = rc.c.do(t, "POST", "/v1/export-recipes", map[string]any{"name": "Tạo bởi " + rc.role})
			if allowedWrite(rc.role) || rc.role == "outsider" {
				if rec.Code != http.StatusCreated {
					t.Errorf("create recipe: %d %s", rec.Code, rec.Body)
				} else if rc.role == "editor" {
					id := decodeInto[struct{ ID string }](t, rec).ID
					list := roles.owner.do(t, "GET", "/v1/export-recipes", nil).Body.String()
					if !strings.Contains(list, id) {
						t.Errorf("công thức editor tạo không thuộc studio: %s", list)
					}
				}
			} else {
				wantForbidden(t, rec)
			}
			freshRecipe := studioRecipe(t, roles.owner, "Sửa "+rc.role)
			rec = rc.c.do(t, "PUT", "/v1/export-recipes/"+freshRecipe, map[string]any{"name": "Đổi tên"})
			if allowedWrite(rc.role) {
				if rec.Code != 200 {
					t.Errorf("update recipe: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			delRecipe := studioRecipe(t, roles.owner, "Xoá "+rc.role)
			rec = rc.c.do(t, "DELETE", "/v1/export-recipes/"+delRecipe, nil)
			if allowedWrite(rc.role) {
				if rec.Code != 204 {
					t.Errorf("delete recipe: %d %s", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "POST", "/v1/images/"+img+"/export-recipes", map[string]any{"recipeIds": []string{ownerRecipe}})
			if allowedWrite(rc.role) {
				if rec.Code != http.StatusConflict { // ảnh không có file
					t.Errorf("export image recipes: %d %s, muốn 409", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			rec = rc.c.do(t, "POST", "/v1/sessions/"+sid+"/export-recipes", map[string]any{"recipeIds": []string{}})
			if allowedWrite(rc.role) {
				if rec.Code != http.StatusBadRequest {
					t.Errorf("export session recipes: %d %s, muốn 400", rec.Code, rec.Body)
				}
			} else if rc.role == "viewer" {
				wantForbidden(t, rec)
			} else {
				wantNotFound(t, rec)
			}
			runID := ids.New()
			if _, err := env.exportRepo.Enqueue(context.Background(), []export.Job{{
				UserID: ownerID, SessionID: sid, ImageID: img,
				Payload: export.Payload{Quality: 90, RunID: runID, RecipeID: ownerRecipe, OutputName: "a.jpg"},
			}}); err != nil {
				t.Fatal(err)
			}
			rec = rc.c.do(t, "GET", "/v1/export-runs/"+runID+"/zip", nil)
			if allowedRead(rc.role) {
				if rec.Code != http.StatusConflict { // việc đang chờ chưa xong
					t.Errorf("run zip: %d %s, muốn 409", rec.Code, rec.Body)
				}
			} else {
				wantNotFound(t, rec)
			}
		})
	}
}

func TestStudioIsolationBetweenStudios(t *testing.T) {
	env := newStudioEnv(t)
	roles := env.withRoles(t)
	otherOwner := signUpAs(t, env.h, "chu2@studio.test")
	otherMember := signUpAs(t, env.h, "thanhvien2@studio.test")
	env.inviteAndAccept(t, otherOwner, otherMember, "editor")

	// Tài nguyên studio A.
	sidA := studioSession(t, roles.owner, "A")
	imgA := studioImage(t, roles.owner, sidA, "a1")
	shareA, _ := studioShare(t, roles.owner, sidA)
	presetA := studioPreset(t, roles.owner, "A", true)
	jobA, err := env.exportRepo.Enqueue(context.Background(), []export.Job{{
		UserID: userID(t, roles.owner), SessionID: sidA, ImageID: imgA, Payload: export.Payload{Quality: 90},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// Tài nguyên studio B.
	sidB := studioSession(t, otherOwner, "B")
	imgB := studioImage(t, otherOwner, sidB, "b1")
	shareB, _ := studioShare(t, otherOwner, sidB)
	presetB := studioPreset(t, otherOwner, "B", true)

	checks := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"session", "GET", "/v1/sessions/" + sidA + "/changes?since=0", nil},
		{"image", "PUT", "/v1/images/" + imgA + "/edit", protocol.PutEditRequest{Rating: 1}},
		{"share", "GET", "/v1/shares/" + shareA + "/feedback", nil},
		{"preset", "GET", "/v1/presets/" + presetA.ID + "/lut", nil},
		{"image export", "POST", "/v1/images/" + imgA + "/export", map[string]any{}},
		{"session export", "POST", "/v1/sessions/" + sidA + "/export", map[string]any{}},
		{"job", "GET", "/v1/jobs/" + jobA[0], nil},
	}
	for _, who := range []struct {
		name string
		c    *testClient
	}{{"member studio B", otherMember}, {"owner studio B", otherOwner}, {"outsider", roles.outsider}} {
		for _, ck := range checks {
			rec := who.c.do(t, ck.method, ck.path, ck.body)
			wantNotFound(t, rec)
		}
		// Studio B không thấy preset/session của studio A và ngược lại.
		if rec := who.c.do(t, "GET", "/v1/sessions", nil); strings.Contains(rec.Body.String(), sidA) {
			t.Errorf("%s thấy buổi chụp studio A", who.name)
		}
		if rec := who.c.do(t, "GET", "/v1/presets", nil); strings.Contains(rec.Body.String(), presetA.ID) {
			t.Errorf("%s thấy preset studio A", who.name)
		}
	}
	// Viewer cùng studio được đọc nhưng không ghi được tài nguyên của studio A.
	for _, ck := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/v1/images/" + imgA + "/edit", protocol.PutEditRequest{Rating: 1}},
		{"POST", "/v1/images/" + imgA + "/export", map[string]any{}},
		{"POST", "/v1/sessions/" + sidA + "/export", map[string]any{}},
	} {
		wantForbidden(t, roles.viewer.do(t, ck.method, ck.path, ck.body))
	}
	for _, path := range []string{"/v1/sessions/" + sidA + "/changes?since=0", "/v1/shares/" + shareA + "/feedback"} {
		if rec := roles.viewer.do(t, "GET", path, nil); rec.Code != 200 {
			t.Errorf("viewer A đọc %s: %d %s", path, rec.Code, rec.Body)
		}
	}
	// Studio A cũng không thấy tài nguyên B.
	for _, c := range []*testClient{roles.owner, roles.editor} {
		rec := c.do(t, "GET", "/v1/sessions/"+sidB+"/changes?since=0", nil)
		wantNotFound(t, rec)
		rec = c.do(t, "GET", "/v1/shares/"+shareB+"/feedback", nil)
		wantNotFound(t, rec)
		rec = c.do(t, "GET", "/v1/presets/"+presetB.ID+"/lut", nil)
		wantNotFound(t, rec)
		rec = c.do(t, "PUT", "/v1/images/"+imgB+"/edit", protocol.PutEditRequest{Rating: 1})
		wantNotFound(t, rec)
	}
}

func TestStudioProtectedRoutesRequireAuth(t *testing.T) {
	env := newStudioEnv(t)
	routes := []struct {
		method, path string
		body         any
	}{
		{"GET", "/v1/studio", nil},
		{"GET", "/v1/studio/members", nil},
		{"PATCH", "/v1/studio/members/x", map[string]any{"role": "editor"}},
		{"DELETE", "/v1/studio/members/x", nil},
		{"POST", "/v1/studio/transfer-owner", map[string]any{"userId": "x"}},
		{"GET", "/v1/studio/invites", nil},
		{"POST", "/v1/studio/invites", map[string]any{"role": "editor"}},
		{"DELETE", "/v1/studio/invites/x", nil},
		{"POST", "/v1/studio/invites/accept", map[string]any{"token": "x"}},
	}
	for _, rt := range routes {
		rec := do(t, env.h, rt.method, rt.path, rt.body)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: %d, muốn 401", rt.method, rt.path, rec.Code)
		}
	}
}

// Thương hiệu album thuộc studio: biên tập viên đổi thì chủ studio và link khách
// thấy; người ngoài chỉ đổi được studio riêng của họ.
func TestStudioBrandingScope(t *testing.T) {
	env := newStudioEnv(t)
	roles := env.withRoles(t)

	rec := roles.editor.do(t, "PUT", "/v1/me/album-branding",
		map[string]any{"studioName": "Studio Nhóm", "accent": "#ffff00", "greeting": "Chào cả nhóm"})
	if rec.Code != 200 {
		t.Fatalf("editor đặt thương hiệu: %d %s", rec.Code, rec.Body)
	}
	rec = roles.owner.do(t, "GET", "/v1/me/album-branding", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Studio Nhóm") ||
		!strings.Contains(rec.Body.String(), `"resolvedAccent":"#ffff00"`) ||
		!strings.Contains(rec.Body.String(), `"accentInk":"#000000"`) {
		t.Errorf("chủ studio không thấy thương hiệu do editor đặt: %d %s", rec.Code, rec.Body)
	}
	rec = roles.viewer.do(t, "GET", "/v1/me/album-branding", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Studio Nhóm") {
		t.Errorf("viewer không đọc được thương hiệu studio: %d %s", rec.Code, rec.Body)
	}
	if rec = roles.viewer.do(t, "PUT", "/v1/me/album-branding",
		map[string]any{"studioName": "Không được"}); rec.Code != http.StatusForbidden {
		wantForbidden(t, rec)
	}

	// Người ngoài đổi thương hiệu của chính họ: studio của chủ không đổi.
	rec = roles.outsider.do(t, "PUT", "/v1/me/album-branding",
		map[string]any{"studioName": "Studio Riêng", "accent": "#000000"})
	if rec.Code != 200 {
		t.Fatalf("người ngoài đặt thương hiệu riêng: %d %s", rec.Code, rec.Body)
	}
	rec = roles.owner.do(t, "GET", "/v1/me/album-branding", nil)
	if strings.Contains(rec.Body.String(), "Studio Riêng") || !strings.Contains(rec.Body.String(), "Studio Nhóm") {
		t.Errorf("thương hiệu người ngoài lọt vào studio: %s", rec.Body)
	}

	// Link khách của buổi chụp studio mang thương hiệu của studio.
	sid := studioSession(t, roles.owner, "Album thương hiệu")
	_, token := studioShare(t, roles.owner, sid)
	info := do(t, env.h, "GET", "/g/"+token+"/info", nil)
	if info.Code != 200 || !strings.Contains(info.Body.String(), "Studio Nhóm") ||
		!strings.Contains(info.Body.String(), "Chào cả nhóm") {
		t.Errorf("link khách thiếu thương hiệu studio: %d %s", info.Code, info.Body)
	}
}

// TestPhotoPaymentRouteRoles: đối soát chuyển khoản đi qua lớp authz studio —
// owner/editor thao tác, viewer chỉ đọc (ghi 403), người ngoài 404 trên tài nguyên
// có id và chỉ thấy studio của chính họ ở route /v1/me.
func TestPhotoPaymentRouteRoles(t *testing.T) {
	env := newStudioEnv(t)
	roles := env.withRoles(t)
	ownerID := userID(t, roles.owner)
	sid := studioSession(t, roles.owner, "Đối soát")
	now := time.Now().UTC()
	sh := gallery.Share{
		ID: ids.New(), OwnerID: ownerID, SessionID: sid, Title: "Đặt ảnh",
		TokenHash: []byte("token-bat-ky"), Orders: true,
		CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour),
	}
	if err := env.galleryRepo.CreateShare(context.Background(), sh, 10); err != nil {
		t.Fatal(err)
	}
	order := gallery.PhotoOrder{
		ID: ids.New(), Code: "DH-PAY12345", IdempotencyKey: "idem-pay-1",
		CustomerName: "Khách", CustomerPhone: "0900000001", Total: 50000, Status: gallery.OrderPending,
		Items: []gallery.PhotoOrderItem{{
			ID: ids.New(), ImageID: ids.New(), Filename: "A.NEF", Kind: gallery.OrderKindDigital,
			Quantity: 1, UnitPrice: 50000, LineTotal: 50000,
		}},
		History:   []gallery.OrderHistoryEntry{{Status: gallery.OrderPending, At: now}},
		CreatedAt: now, UpdatedAt: now,
	}
	if _, err := env.galleryRepo.CreatePhotoOrder(context.Background(), sh, &order, 10); err != nil {
		t.Fatal(err)
	}
	csv := "Ngày,Số tiền,Nội dung,Mã giao dịch\n02/01/2026,50000,DH-PAY12345,FT-ROLE-1\n"
	importBody := map[string]any{"csv": csv, "apply": false}
	applyBody := map[string]any{"csv": csv, "apply": true}

	// Đọc danh sách: mọi vai trò trong studio, kể cả viewer; người ngoài chỉ thấy
	// studio rỗng của họ, không lộ dữ liệu studio khác.
	for name, tc := range map[string]*testClient{"owner": roles.owner, "editor": roles.editor, "viewer": roles.viewer} {
		if rec := tc.do(t, "GET", "/v1/me/photo-payments", nil); rec.Code != 200 {
			t.Errorf("%s đọc danh sách: %d %s", name, rec.Code, rec.Body)
		}
		if rec := tc.do(t, "GET", "/v1/me/photo-payments/orders", nil); rec.Code != 200 ||
			!strings.Contains(rec.Body.String(), order.ID) {
			t.Errorf("%s đọc đơn chờ thanh toán: %d %s", name, rec.Code, rec.Body)
		}
	}
	// Xem trước là thao tác nhập (ghi): viewer 403; editor chạy được vào studio chủ.
	if rec := roles.viewer.do(t, "POST", "/v1/me/photo-payments/import", importBody); rec.Code != http.StatusForbidden {
		wantForbidden(t, rec)
	}
	if rec := roles.editor.do(t, "POST", "/v1/me/photo-payments/import", importBody); rec.Code != 200 ||
		!strings.Contains(rec.Body.String(), `"status":"matched"`) {
		t.Errorf("editor xem trước: %d %s", rec.Code, rec.Body)
	}
	// Editor áp dụng: giao dịch vào studio chủ, đơn của chủ được đánh dấu đã trả.
	if rec := roles.editor.do(t, "POST", "/v1/me/photo-payments/import", applyBody); rec.Code != 200 {
		t.Fatalf("editor áp dụng: %d %s", rec.Code, rec.Body)
	}
	rec := roles.owner.do(t, "GET", "/v1/me/photo-payments?status=matched", nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "FT-ROLE-1") {
		t.Fatalf("chủ không thấy giao dịch editor nhập: %d %s", rec.Code, rec.Body)
	}
	var listed struct {
		Payments []struct {
			ID string `json:"id"`
		} `json:"payments"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed.Payments) != 1 {
		t.Fatalf("decode danh sách: %v %s", err, rec.Body)
	}
	paymentID := listed.Payments[0].ID
	// Người ngoài không thấy giao dịch của studio khác.
	if rec := roles.outsider.do(t, "GET", "/v1/me/photo-payments", nil); strings.Contains(rec.Body.String(), "FT-ROLE-1") {
		t.Errorf("người ngoài thấy giao dịch studio khác: %s", rec.Body)
	}
	// Gắn thủ công: viewer 403; người ngoài 404 (không lộ giao dịch có tồn tại).
	otherOrderID := ids.New()
	if rec := roles.viewer.do(t, "POST", "/v1/me/photo-payments/"+paymentID+"/match", map[string]any{"orderId": otherOrderID}); rec.Code != http.StatusForbidden {
		wantForbidden(t, rec)
	}
	if rec := roles.outsider.do(t, "POST", "/v1/me/photo-payments/"+paymentID+"/match", map[string]any{"orderId": otherOrderID}); rec.Code != 404 {
		wantNotFound(t, rec)
	}
	if rec := roles.outsider.do(t, "POST", "/v1/me/photo-payments/"+ids.New()+"/match", map[string]any{"orderId": order.ID}); rec.Code != 404 {
		wantNotFound(t, rec)
	}
	// Khách của link tạo đơn (nếu bật bán) vẫn không gọi được route chủ.
	if rec := do(t, env.h, "GET", "/v1/me/photo-payments", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("chưa đăng nhập: %d", rec.Code)
	}
}
