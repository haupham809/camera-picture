package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func invertCube() string {
	var b strings.Builder
	b.WriteString("LUT_3D_SIZE 2\n")
	for bl := range 2 {
		for g := range 2 {
			for r := range 2 {
				fmt.Fprintf(&b, "%d %d %d\n", 1-r, 1-g, 1-bl)
			}
		}
	}
	return b.String()
}

func inviteStudioRole(t *testing.T, inviter, invitee *testClient, role string) {
	t.Helper()
	rec := inviter.do(t, "POST", "/v1/studio/invites", map[string]any{"role": role, "maxUses": 1})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo lời mời: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("decode lời mời: %v %s", err, rec.Body)
	}
	rec = invitee.do(t, "POST", "/v1/studio/invites/accept", map[string]any{"token": out.Token})
	if rec.Code != http.StatusOK {
		t.Fatalf("nhận lời mời: %d %s", rec.Code, rec.Body)
	}
}

func studioPresetHTTP(t *testing.T, c *testClient, path, name string, cube bool) presetPayload {
	t.Helper()
	body := map[string]any{"name": name, "basic": map[string]float64{"exposure": 0.1}}
	if cube {
		body = map[string]any{"name": name, "cube": tinyCube}
	}
	rec := c.do(t, "POST", path, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo preset %s: %d %s", path, rec.Code, rec.Body)
	}
	return decodeInto[presetPayload](t, rec)
}

func (c *testClient) getStudioLUT(id, inm string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/v1/studio/presets/"+id+"/lut", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	if inm != "" {
		req.Header.Set("If-None-Match", inm)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

// TestStudioPresetRolesAndIsolation: owner/editor quản lý, viewer chỉ đọc, người
// ngoài và studio khác không thấy; gỡ thành viên mất quyền ngay.
func TestStudioPresetRolesAndIsolation(t *testing.T) {
	env := newStudioEnv(t)
	roles := env.withRoles(t)
	ownerID := userID(t, roles.owner)

	lut := studioPresetHTTP(t, roles.owner, "/v1/studio/presets", "Chuẩn cưới", true)
	if lut.Scope != string(preset.ScopeStudio) {
		t.Errorf("scope = %q, muốn studio", lut.Scope)
	}
	basic := studioPresetHTTP(t, roles.owner, "/v1/studio/presets", "Ấm nhẹ", false)
	_ = ownerID

	// Danh sách và LUT cho từng vai trò; người ngoài chỉ thấy studio của mình.
	for name, rc := range map[string]*testClient{
		"owner": roles.owner, "editor": roles.editor, "viewer": roles.viewer,
	} {
		list := decodeInto[struct{ Presets []presetPayload }](t, rc.do(t, "GET", "/v1/studio/presets", nil)).Presets
		ids := map[string]bool{}
		for _, p := range list {
			ids[p.ID] = true
			if p.Scope != string(preset.ScopeStudio) {
				t.Errorf("%s: preset %s thiếu scope studio", name, p.ID)
			}
		}
		if !ids[lut.ID] || !ids[basic.ID] {
			t.Errorf("%s không thấy đủ thư viện studio: %+v", name, list)
		}
		if rec := rc.getStudioLUT(lut.ID, ""); rec.Code != http.StatusOK ||
			rec.Header().Get("Content-Type") != "image/png" {
			t.Errorf("%s LUT studio: %d", name, rec.Code)
		} else {
			want, _ := preset.Convert(tinyCube)
			if !bytes.Equal(rec.Body.Bytes(), want.PNG) {
				t.Errorf("%s nhận LUT khác bản chuyển đổi", name)
			}
		}
		if rec := rc.getStudioLUT(basic.ID, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s LUT của preset Basic: %d, muốn 404", name, rec.Code)
		}
	}
	if list := decodeInto[struct{ Presets []presetPayload }](t, roles.outsider.do(t, "GET", "/v1/studio/presets", nil)).Presets; len(list) != 0 {
		t.Errorf("người ngoài thấy thư viện studio A: %+v", list)
	}
	wantNotFound(t, roles.outsider.getStudioLUT(lut.ID, ""))

	// ETag 304 trên route studio vẫn phân biệt người ngoài (404, không 304).
	rec := roles.owner.getStudioLUT(lut.ID, "")
	etag := rec.Header().Get("ETag")
	if rec := roles.owner.getStudioLUT(lut.ID, etag); rec.Code != http.StatusNotModified {
		t.Errorf("ETag studio: %d, muốn 304", rec.Code)
	}
	wantNotFound(t, roles.outsider.getStudioLUT(lut.ID, etag))

	// Ma trận vai trò cho các route ghi.
	for name, rc := range map[string]*testClient{
		"owner": roles.owner, "editor": roles.editor, "viewer": roles.viewer,
	} {
		canWrite := name == "owner" || name == "editor"
		rec := rc.do(t, "POST", "/v1/studio/presets", map[string]any{
			"name": "Tạo bởi " + name, "basic": map[string]float64{"tint": 0.2},
		})
		var created presetPayload
		if canWrite {
			if rec.Code != http.StatusCreated {
				t.Errorf("%s tạo studio preset: %d %s", name, rec.Code, rec.Body)
			} else {
				created = decodeInto[presetPayload](t, rec)
				if created.Scope != string(preset.ScopeStudio) {
					t.Errorf("%s tạo preset thiếu scope studio: %+v", name, created)
				}
			}
		} else {
			wantForbidden(t, rec)
		}

		fresh := studioPresetHTTP(t, roles.owner, "/v1/studio/presets", "Sửa "+name, false)
		rec = rc.do(t, "PUT", "/v1/studio/presets/"+fresh.ID, map[string]any{"name": "Đổi tên " + name})
		if canWrite {
			if rec.Code != http.StatusOK || decodeInto[presetPayload](t, rec).Name != "Đổi tên "+name {
				t.Errorf("%s đổi tên studio preset: %d %s", name, rec.Code, rec.Body)
			}
		} else {
			wantForbidden(t, rec)
		}

		// Đổi cả nội dung (Basic → LUT) qua cùng route PUT.
		rec = rc.do(t, "PUT", "/v1/studio/presets/"+fresh.ID, map[string]any{"name": "LUT " + name, "cube": tinyCube})
		if canWrite {
			got := decodeInto[presetPayload](t, rec)
			if rec.Code != http.StatusOK || got.Basic != nil || len(got.ToneCurve) != 0 {
				t.Errorf("%s thay nội dung studio preset: %d %+v", name, rec.Code, got)
			}
			if rec := rc.getStudioLUT(fresh.ID, ""); rec.Code != http.StatusOK {
				t.Errorf("%s LUT sau khi thay bằng LUT: %d", name, rec.Code)
			}
		} else {
			wantForbidden(t, rec)
		}

		del := studioPresetHTTP(t, roles.owner, "/v1/studio/presets", "Xoá "+name, false)
		rec = rc.do(t, "DELETE", "/v1/studio/presets/"+del.ID, nil)
		if canWrite {
			if rec.Code != http.StatusNoContent {
				t.Errorf("%s xoá studio preset: %d %s", name, rec.Code, rec.Body)
			}
		} else {
			wantForbidden(t, rec)
		}

		// Publish/unpublish: preset cá nhân của studio đăng lên/ngừng chia sẻ.
		personal := studioPresetHTTP(t, roles.owner, "/v1/presets", "Riêng "+name, true)
		for _, action := range []string{"publish", "unpublish"} {
			rec := rc.do(t, "POST", "/v1/studio/presets/"+personal.ID+"/"+action, nil)
			if canWrite {
				if rec.Code != http.StatusOK || decodeInto[presetPayload](t, rec).ID != personal.ID {
					t.Errorf("%s %s: %d %s", name, action, rec.Code, rec.Body)
				}
			} else {
				wantForbidden(t, rec)
			}
		}
		_ = created
	}

	// Người ngoài: id của studio A trả 404 trên mọi route, không phải 403.
	personalA := studioPresetHTTP(t, roles.owner, "/v1/presets", "Riêng A", false)
	for _, ck := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/v1/studio/presets/" + basic.ID, map[string]any{"name": "x"}},
		{"DELETE", "/v1/studio/presets/" + basic.ID, nil},
		{"POST", "/v1/studio/presets/" + basic.ID + "/publish", nil},
		{"POST", "/v1/studio/presets/" + basic.ID + "/unpublish", nil},
		{"PUT", "/v1/studio/presets/" + personalA.ID, map[string]any{"name": "x"}},
	} {
		wantNotFound(t, roles.outsider.do(t, ck.method, ck.path, ck.body))
	}
	wantNotFound(t, roles.outsider.getStudioLUT(basic.ID, ""))

	// Hai studio không thấy nhau.
	otherOwner := signUpAs(t, env.h, "chu2@studio.test")
	other := studioPresetHTTP(t, otherOwner, "/v1/studio/presets", "Studio B", true)
	if list := decodeInto[struct{ Presets []presetPayload }](t, roles.owner.do(t, "GET", "/v1/studio/presets", nil)).Presets; len(list) > 0 {
		for _, p := range list {
			if p.ID == other.ID {
				t.Errorf("studio A thấy preset studio B")
			}
		}
	}
	wantNotFound(t, roles.owner.getStudioLUT(other.ID, ""))
	if list := decodeInto[struct{ Presets []presetPayload }](t, otherOwner.do(t, "GET", "/v1/studio/presets", nil)).Presets; len(list) != 1 || list[0].ID != other.ID {
		t.Errorf("studio B thấy lẫn: %+v", list)
	}

	// Gỡ editor khỏi studio: mất quyền ngay trên mọi route studio.
	editorID := userID(t, roles.editor)
	if rec := roles.owner.do(t, "DELETE", "/v1/studio/members/"+editorID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("gỡ editor: %d %s", rec.Code, rec.Body)
	}
	if list := decodeInto[struct{ Presets []presetPayload }](t, roles.editor.do(t, "GET", "/v1/studio/presets", nil)).Presets; len(list) != 0 {
		t.Errorf("editor bị gỡ vẫn thấy thư viện studio A: %+v", list)
	}
	wantNotFound(t, roles.editor.getStudioLUT(lut.ID, ""))
	wantNotFound(t, roles.editor.do(t, "PUT", "/v1/studio/presets/"+lut.ID, map[string]any{"name": "x"}))
}

// TestStudioPresetPublishLifecycle: publish/unpublish chuyển scope idempotent, LUT
// theo đúng route, giới hạn số lượng trả 409 conflict.
func TestStudioPresetPublishLifecycle(t *testing.T) {
	env := newStudioEnv(t)
	roles := env.withRoles(t)

	personal := studioPresetHTTP(t, roles.owner, "/v1/presets", "Riêng", true)
	if list := decodeInto[struct{ Presets []presetPayload }](t, roles.owner.do(t, "GET", "/v1/studio/presets", nil)).Presets; len(list) != 0 {
		t.Fatalf("preset cá nhân lọt vào thư viện studio: %+v", list)
	}
	rec := roles.owner.do(t, "POST", "/v1/studio/presets/"+personal.ID+"/publish", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish: %d %s", rec.Code, rec.Body)
	}
	pub := decodeInto[presetPayload](t, rec)
	if pub.ID != personal.ID || pub.Scope != string(preset.ScopeStudio) || pub.Name != "Riêng" {
		t.Errorf("publish trả %+v", pub)
	}
	studioList := decodeInto[struct{ Presets []presetPayload }](t, roles.viewer.do(t, "GET", "/v1/studio/presets", nil)).Presets
	if len(studioList) != 1 || studioList[0].ID != personal.ID {
		t.Errorf("viewer không thấy preset vừa đăng: %+v", studioList)
	}
	if list := decodeInto[struct{ Presets []presetPayload }](t, roles.owner.do(t, "GET", "/v1/presets", nil)).Presets; len(list) != 0 {
		t.Errorf("preset đã đăng còn trong danh sách cá nhân: %+v", list)
	}
	want, _ := preset.Convert(tinyCube)
	if got := roles.viewer.getStudioLUT(personal.ID, ""); got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), want.PNG) {
		t.Errorf("viewer tải LUT studio: %d", got.Code)
	}
	// Publish lần hai idempotent, kể cả khi editor gọi.
	if rec := roles.editor.do(t, "POST", "/v1/studio/presets/"+personal.ID+"/publish", nil); rec.Code != http.StatusOK {
		t.Errorf("publish lần 2: %d %s", rec.Code, rec.Body)
	}
	// Ngừng chia sẻ rồi bật lại vẫn giữ id và LUT.
	if rec := roles.editor.do(t, "POST", "/v1/studio/presets/"+personal.ID+"/unpublish", nil); rec.Code != http.StatusOK {
		t.Fatalf("unpublish: %d %s", rec.Code, rec.Body)
	}
	if list := decodeInto[struct{ Presets []presetPayload }](t, roles.owner.do(t, "GET", "/v1/studio/presets", nil)).Presets; len(list) != 0 {
		t.Errorf("preset đã ngừng chia sẻ còn trong thư viện: %+v", list)
	}
	if list := decodeInto[struct{ Presets []presetPayload }](t, roles.owner.do(t, "GET", "/v1/presets", nil)).Presets; len(list) != 1 || list[0].ID != personal.ID {
		t.Errorf("preset ngừng chia sẻ không về danh sách cá nhân: %+v", list)
	}
	wantNotFound(t, roles.viewer.getStudioLUT(personal.ID, ""))
	if rec := roles.owner.do(t, "POST", "/v1/studio/presets/"+personal.ID+"/unpublish", nil); rec.Code != http.StatusOK {
		t.Errorf("unpublish lần 2: %d %s", rec.Code, rec.Body)
	}

	// Sửa nội dung qua PUT: Basic thay LUT, rồi LUT trở lại; tên rỗng/cả hai bị 400.
	if rec := roles.owner.do(t, "POST", "/v1/studio/presets/"+personal.ID+"/publish", nil); rec.Code != http.StatusOK {
		t.Fatalf("publish lại: %d", rec.Code)
	}
	rec = roles.owner.do(t, "PUT", "/v1/studio/presets/"+personal.ID, map[string]any{
		"name": "Thành basic", "basic": map[string]float64{"exposure": -0.5},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT basic: %d %s", rec.Code, rec.Body)
	}
	changed := decodeInto[presetPayload](t, rec)
	if changed.Name != "Thành basic" || changed.Basic["exposure"] != -0.5 {
		t.Errorf("PUT basic = %+v", changed)
	}
	wantNotFound(t, roles.viewer.getStudioLUT(personal.ID, ""))
	rec = roles.owner.do(t, "PUT", "/v1/studio/presets/"+personal.ID, map[string]any{"name": "Lại LUT", "cube": tinyCube})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT cube: %d %s", rec.Code, rec.Body)
	}
	if got := roles.viewer.getStudioLUT(personal.ID, ""); got.Code != http.StatusOK {
		t.Errorf("LUT sau PUT cube: %d", got.Code)
	}
	for name, body := range map[string]map[string]any{
		"tên rỗng":   {"name": " "},
		"cả hai":     {"name": "x", "cube": tinyCube, "basic": map[string]float64{"tint": 0.1}},
		"khoá lạ":    {"name": "x", "la": 1},
		"basic rỗng": {"name": "x", "basic": map[string]float64{}},
	} {
		if rec := roles.owner.do(t, "PUT", "/v1/studio/presets/"+personal.ID, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, muốn 400", name, rec.Code, rec.Body)
		}
	}
	// PUT preset cá nhân qua route studio là 404 (không thuộc thư viện studio).
	otherPersonal := studioPresetHTTP(t, roles.owner, "/v1/presets", "Không phải studio", false)
	wantNotFound(t, roles.owner.do(t, "PUT", "/v1/studio/presets/"+otherPersonal.ID, map[string]any{"name": "x"}))
	wantNotFound(t, roles.owner.do(t, "DELETE", "/v1/studio/presets/"+otherPersonal.ID, nil))

	// Giới hạn số preset studio: trả 409 conflict, xoá bớt thì thêm lại được.
	ctx := context.Background()
	ownerID := userID(t, roles.owner)
	for range preset.MaxStudioPresets - 1 {
		if err := env.presets.CreateStudio(ctx, preset.Preset{
			ID: ids.New(), UserID: ownerID, Name: "Đầy", Version: 1,
		}, preset.LUT{}, preset.MaxStudioPresets, preset.MaxStudioLUTBytes); err != nil {
			t.Fatal(err)
		}
	}
	rec = roles.owner.do(t, "POST", "/v1/studio/presets", map[string]any{
		"name": "Tràn", "basic": map[string]float64{"tint": 0.1},
	})
	wantError(t, rec, http.StatusConflict, protocol.ErrCodeConflict)
	if !strings.Contains(rec.Body.String(), "thư viện studio") {
		t.Errorf("thông báo giới hạn studio = %s", rec.Body)
	}
	// Publish cũng bị chặn bởi cùng trần.
	wantError(t, roles.owner.do(t, "POST", "/v1/studio/presets/"+otherPersonal.ID+"/publish", nil),
		http.StatusConflict, protocol.ErrCodeConflict)
	// Xoá một preset studio thì có lại chỗ.
	list := decodeInto[struct{ Presets []presetPayload }](t, roles.owner.do(t, "GET", "/v1/studio/presets", nil)).Presets
	if rec := roles.owner.do(t, "DELETE", "/v1/studio/presets/"+list[0].ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá bớt: %d %s", rec.Code, rec.Body)
	}
	if rec := roles.owner.do(t, "POST", "/v1/studio/presets", map[string]any{
		"name": "Vừa chỗ", "basic": map[string]float64{"tint": 0.1},
	}); rec.Code != http.StatusCreated {
		t.Errorf("sau khi xoá bớt: %d %s", rec.Code, rec.Body)
	}
}

// studioPresetExportEnv dựng server đủ preset + kho file đọc được + worker kết xuất.
type studioPresetExportEnv struct {
	h        http.Handler
	presets  *preset.MemRepo
	objs     *recipeObjects
	owner    *testClient
	editor   *testClient
	viewer   *testClient
	outsider *testClient
}

func newStudioPresetExportEnv(t *testing.T) *studioPresetExportEnv {
	t.Helper()
	st := memory.New(ids.New, time.Now)
	objs := &recipeObjects{data: map[string][]byte{}}
	srv := New(st, auth.NewService(memrepo.New(time.Now), nil, time.Now).WithHashCost(bcrypt.MinCost),
		StorageDeps{Registry: storage.NewRegistry(objs)}, slog.New(slog.DiscardHandler))
	pre := preset.NewMemRepo()
	srv.SetPresets(pre)
	w := srv.SetExport(export.NewMemRepo(time.Now), objs)
	h := srv.Routes()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	e := &studioPresetExportEnv{
		h: h, presets: pre, objs: objs,
		owner:    signUpAs(t, h, "chu@phan.test"),
		editor:   signUpAs(t, h, "sua@phan.test"),
		viewer:   signUpAs(t, h, "xem@phan.test"),
		outsider: signUpAs(t, h, "ngoai@phan.test"),
	}
	inviteStudioRole(t, e.owner, e.editor, "editor")
	inviteStudioRole(t, e.owner, e.viewer, "viewer")
	if rec := e.owner.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "managed"}); rec.Code != http.StatusOK {
		t.Fatalf("chọn managed: %d %s", rec.Code, rec.Body)
	}
	return e
}

func (e *studioPresetExportEnv) stored(t *testing.T, key string) []byte {
	t.Helper()
	e.objs.mu.Lock()
	defer e.objs.mu.Unlock()
	b, ok := e.objs.data[key]
	if !ok {
		t.Fatalf("không có file %q trong kho", key)
	}
	return append([]byte(nil), b...)
}

// TestStudioPresetAppliedAndExported: editor áp preset studio (LUT/Basic) cho ảnh của
// studio, lịch sử/đồng bộ ghi đúng, worker xuất ảnh dùng đúng preset; xoá preset
// vẫn giữ hành vi preset bị xoá như cũ.
func TestStudioPresetAppliedAndExported(t *testing.T) {
	env := newStudioPresetExportEnv(t)
	ctx := context.Background()
	ownerID := userID(t, env.owner)

	sid := studioSession(t, env.owner, "Buổi studio")
	imgID := studioImage(t, env.owner, sid, "a")

	// Tải preview JPEG thật lên kho managed.
	jpegData := grayJPEG(t, 120)
	rec := env.owner.do(t, "POST", "/v1/images/"+imgID+"/assets/upload-url",
		protocol.UploadURLRequest{Tier: protocol.TierPreview, ByteSize: int64(len(jpegData))})
	if rec.Code != http.StatusOK {
		t.Fatalf("upload-url: %d %s", rec.Code, rec.Body)
	}
	ticket := decodeInto[protocol.AssetURLResponse](t, rec)
	env.objs.mu.Lock()
	env.objs.data[ticket.StorageKey] = jpegData
	env.objs.mu.Unlock()
	rec = env.owner.do(t, "POST", "/v1/images/"+imgID+"/assets/confirm", protocol.ConfirmAssetRequest{
		Tier: protocol.TierPreview, StorageKey: ticket.StorageKey,
		ByteSize: int64(len(jpegData)), Width: 300, Height: 200,
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}

	// Xuất ảnh và trả pixel xám ở giữa ảnh để so màu trước/sau.
	exportImage := func(c *testClient, img string) (status, msg string, center int) {
		t.Helper()
		rec := c.do(t, "POST", "/v1/images/"+img+"/export", map[string]any{"longEdge": 200, "quality": 95})
		if rec.Code != http.StatusAccepted {
			t.Fatalf("xếp việc xuất: %d %s", rec.Code, rec.Body)
		}
		jobID := decodeInto[struct {
			JobID string `json:"jobId"`
		}](t, rec).JobID
		deadline := time.Now().Add(20 * time.Second)
		var j struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		for {
			body := c.do(t, "GET", "/v1/jobs/"+jobID, nil).Body.Bytes()
			_ = json.Unmarshal(body, &j)
			if j.Status == "done" || j.Status == "failed" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("việc xuất chưa xong: %s", body)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if j.Status != "done" {
			return j.Status, j.Error, 0
		}
		rec = c.do(t, "GET", "/v1/images/"+img+"/assets/export/download-url", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("download-url: %d %s", rec.Code, rec.Body)
		}
		target := decodeInto[protocol.AssetURLResponse](t, rec)
		data := env.stored(t, target.StorageKey)
		im, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("bản xuất không giải mã được: %v", err)
		}
		r, g, b, _ := im.At(im.Bounds().Dx()/2, im.Bounds().Dy()/2).RGBA()
		return j.Status, "", int((r>>8 + g>>8 + b>>8) / 3)
	}

	status, msg, plain := exportImage(env.owner, imgID)
	if status != "done" {
		t.Fatalf("xuất ảnh gốc hỏng: %s", msg)
	}
	if plain < 105 || plain > 135 {
		t.Errorf("ấm xám gốc = %d, mong đợi ~120", plain)
	}

	// Chủ studio đăng preset LUT + preset Basic; editor áp cả hai cho ảnh trong studio.
	cube := invertCube()
	lut := studioPresetHTTP(t, env.owner, "/v1/studio/presets", "Đảo màu studio", true)
	// preset LUT đúng là cube đảo màu: thay nội dung sau khi tạo bằng cube thật để
	// dùng LUT đảo (tinyCube không phải đảo màu).
	rec = env.owner.do(t, "PUT", "/v1/studio/presets/"+lut.ID, map[string]any{"name": "Đảo màu studio", "cube": cube})
	if rec.Code != http.StatusOK {
		t.Fatalf("đặt cube đảo màu: %d %s", rec.Code, rec.Body)
	}
	wantLUT, err := preset.Convert(cube)
	if err != nil {
		t.Fatal(err)
	}
	if hald, err := (exportLUTs{env.presets}).HaldPNG(ctx, ownerID, lut.ID); err != nil || !bytes.Equal(hald, wantLUT.PNG) {
		t.Errorf("bộ kết xuất đọc LUT studio: %d byte, %v", len(hald), err)
	}
	basic := studioPresetHTTP(t, env.owner, "/v1/studio/presets", "Sáng studio", false)
	if hald, err := (exportLUTs{env.presets}).HaldPNG(ctx, ownerID, basic.ID); hald != nil || err != nil {
		t.Errorf("preset Basic studio phải không có LUT: %v, %v", hald, err)
	}

	// Viewer không sửa được ảnh; người ngoài không thấy ảnh hay preset.
	wantForbidden(t, env.viewer.do(t, "PUT", "/v1/images/"+imgID+"/edit",
		protocol.PutEditRequest{PresetID: lut.ID, Overrides: map[string]any{"amount": 1}}))
	wantNotFound(t, env.outsider.do(t, "PUT", "/v1/images/"+imgID+"/edit",
		protocol.PutEditRequest{PresetID: lut.ID, Overrides: map[string]any{"amount": 1}}))

	// Editor áp preset LUT của chủ studio.
	edit := mkEdit(t, env.editor, imgID, protocol.PutEditRequest{
		PresetID: lut.ID, Overrides: map[string]any{"amount": 1}, DeviceID: "iphone",
	})
	if edit.PresetID != lut.ID {
		t.Errorf("edit = %+v", edit)
	}
	history := listHistory(t, env.editor, imgID, "")
	if len(history) == 0 || history[0].PresetID != lut.ID {
		t.Errorf("lịch sử thiếu preset studio: %+v", history)
	}
	ch := decodeInto[protocol.ChangesResponse](t, env.owner.do(t, "GET", "/v1/sessions/"+sid+"/changes?since=0", nil))
	found := false
	for _, e := range ch.Edits {
		if e.ImageID == imgID && e.PresetID == lut.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("đồng bộ không mang preset studio: %+v", ch.Edits)
	}

	status, msg, inverted := exportImage(env.editor, imgID)
	if status != "done" {
		t.Fatalf("xuất ảnh dùng LUT studio hỏng: %s", msg)
	}
	if inverted < 126 || inverted <= plain+8 {
		t.Errorf("bản xuất phải đảo màu (xám ~135), nhận %d so với gốc %d", inverted, plain)
	}

	// Preset Basic studio: app chép giá trị vào overrides, presetId vẫn tra được
	// (Owns) nhưng kết xuất coi như không có LUT.
	edit = mkEdit(t, env.editor, imgID, protocol.PutEditRequest{
		PresetID: basic.ID, Overrides: map[string]any{"amount": 1, "exposure": -1.5},
	})
	if edit.PresetID != basic.ID {
		t.Errorf("edit basic = %+v", edit)
	}
	status, msg, dark := exportImage(env.editor, imgID)
	if status != "done" {
		t.Fatalf("xuất ảnh dùng preset Basic studio hỏng: %s", msg)
	}
	if dark >= plain-8 {
		t.Errorf("bản xuất Basic studio phải tối hơn (%d so với gốc %d)", dark, plain)
	}

	// Áp lại LUT rồi xoá mềm preset: ảnh cũ vẫn chấm sao/lưu sửa/lịch sử được, bản
	// xuất báo preset đã xoá đúng như hành vi preset cá nhân hiện có.
	mkEdit(t, env.editor, imgID, protocol.PutEditRequest{PresetID: lut.ID, Overrides: map[string]any{"amount": 1}})
	if rec := env.owner.do(t, "DELETE", "/v1/studio/presets/"+lut.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("xoá studio preset: %d %s", rec.Code, rec.Body)
	}
	rated := mkEdit(t, env.editor, imgID, protocol.PutEditRequest{
		PresetID: lut.ID, Overrides: map[string]any{"amount": 1}, Rating: 5,
	})
	if rated.Rating != 5 || rated.PresetID != lut.ID {
		t.Errorf("chấm sao ảnh dùng preset đã xoá: %+v", rated)
	}
	if history := listHistory(t, env.editor, imgID, "?limit=1"); len(history) != 1 || history[0].Rating != 5 || history[0].PresetID != lut.ID {
		t.Errorf("lịch sử sau xoá preset studio: %+v", history)
	}
	status, msg, _ = exportImage(env.editor, imgID)
	if status != "failed" || !strings.Contains(strings.ToLower(msg), "preset") {
		t.Errorf("xuất ảnh có preset studio đã xoá: %s %q, muốn failed với lỗi preset", status, msg)
	}
	wantNotFound(t, env.viewer.getStudioLUT(lut.ID, ""))
	if rec := env.editor.do(t, "DELETE", "/v1/images/"+imgID, nil); rec.Code != http.StatusNoContent {
		t.Errorf("dọn ảnh: %d %s", rec.Code, rec.Body)
	}
}
