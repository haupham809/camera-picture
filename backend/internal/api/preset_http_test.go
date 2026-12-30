package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/store/memory"
)

const tinyCube = "LUT_3D_SIZE 2\n0 0 0\n1 0 0\n0 1 0\n1 1 0\n0 0 1\n1 0 1\n0 1 1\n0.9 1 1\n"

// countingRepo đếm số lần PNG thật sự được đọc.
type countingRepo struct {
	preset.Repo
	lutReads int
	fail     error
}

func (c *countingRepo) LUT(ctx context.Context, u, id string) (preset.LUT, error) {
	c.lutReads++
	return c.Repo.LUT(ctx, u, id)
}

func (c *countingRepo) Owns(ctx context.Context, u, id string) (bool, error) {
	if c.fail != nil {
		return false, c.fail
	}
	return c.Repo.Owns(ctx, u, id)
}

func newPresetServer(repo preset.Repo) http.Handler {
	s := New(memory.New(ids.New, time.Now),
		auth.NewService(memrepo.New(time.Now), map[auth.Provider]*auth.Verifier{}, time.Now),
		StorageDeps{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if repo != nil {
		s.SetPresets(repo)
	}
	return s.Routes()
}

func mkPreset(t *testing.T, c *testClient, name string) presetPayload {
	t.Helper()
	rec := c.do(t, "POST", "/v1/presets", map[string]any{"name": name, "cube": tinyCube})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo preset: %d %s", rec.Code, rec.Body)
	}
	return decodeInto[presetPayload](t, rec)
}

func userID(t *testing.T, c *testClient) string {
	t.Helper()
	id := decodeInto[struct{ ID string }](t, c.do(t, "GET", "/v1/me", nil)).ID
	if id == "" {
		t.Fatal("/v1/me không có id")
	}
	return id
}

// seedPreset chèn thẳng vào repo: chuyển đổi LUT dưới -race mất vài giây mỗi lần,
// không đáng trả ở những test không kiểm tra việc chuyển đổi.
func seedPreset(t *testing.T, repo preset.Repo, c *testClient) string {
	t.Helper()
	id := ids.New()
	if err := repo.Create(context.Background(),
		preset.Preset{ID: id, UserID: userID(t, c), Name: "x", Version: 1},
		preset.LUT{PNG: []byte("png"), SHA256: "abc"}, preset.MaxPerUser); err != nil {
		t.Fatal(err)
	}
	return id
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if got := decodeInto[protocol.ErrorResponse](t, rec); rec.Code != status || got.Code != code || got.Message == "" {
		t.Errorf("= %d %+v, muốn %d %s", rec.Code, got, status, code)
	}
}

func (c *testClient) getLUT(id, inm string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/v1/presets/"+id+"/lut", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	if inm != "" {
		req.Header.Set("If-None-Match", inm)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

func TestBasicPreset(t *testing.T) {
	repo := preset.NewMemRepo()
	c := signUpAs(t, newPresetServer(repo), "a@example.com")

	rec := c.do(t, "POST", "/v1/presets", map[string]any{"name": "Cưới ấm", "basic": map[string]float64{"exposure": -2.5, "tint": 0.1}})
	if rec.Code != http.StatusCreated {
		t.Fatalf("tạo: %d %s", rec.Code, rec.Body)
	}
	p := decodeInto[presetPayload](t, rec)
	list := decodeInto[struct{ Presets []presetPayload }](t, c.do(t, "GET", "/v1/presets", nil)).Presets
	if len(list) != 1 || list[0].Basic["exposure"] != -2.5 || list[0].Basic["tint"] != 0.1 {
		t.Errorf("danh sách = %+v", list)
	}
	wantError(t, c.getLUT(p.ID, ""), http.StatusNotFound, protocol.ErrCodeNotFound)
	if hald, err := (exportLUTs{repo}).HaldPNG(context.Background(), userID(t, c), p.ID); hald != nil || err != nil {
		t.Errorf("bộ kết xuất phải coi là không có LUT, nhận %v, %v", hald, err)
	}

	for name, body := range map[string]map[string]any{
		"rỗng":      {"name": "x", "basic": map[string]float64{}},
		"khoá lạ":   {"name": "x", "basic": map[string]float64{"clarity": 0.1}},
		"cường độ":  {"name": "x", "basic": map[string]float64{"amount": 0.5}},
		"quá biên":  {"name": "x", "basic": map[string]float64{"contrast": 1.1}},
		"cả hai":    {"name": "x", "cube": tinyCube, "basic": map[string]float64{"tint": 0.1}},
		"thiếu tên": {"name": " ", "basic": map[string]float64{"tint": 0.1}},
	} {
		if rec := c.do(t, "POST", "/v1/presets", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestPresetLifecycle(t *testing.T) {
	repo := &countingRepo{Repo: preset.NewMemRepo()}
	c := signUpAs(t, newPresetServer(repo), "a@example.com")

	if got := strings.TrimSpace(c.do(t, "GET", "/v1/presets", nil).Body.String()); got != `{"presets":[]}` {
		t.Errorf("danh sách rỗng = %s", got)
	}
	p := mkPreset(t, c, " Da ấm ")
	if p.Name != "Da ấm" || p.Version != protocol.PresetVersion || !preset.ValidID(p.ID) || p.CreatedAt.IsZero() {
		t.Errorf("preset = %+v", p)
	}

	// PNG phục vụ phải đúng byte mà đường chuyển đổi tạo ra. Việc đường đó khớp
	// lutconv được chứng minh ở package preset.
	want, err := preset.Convert(tinyCube)
	if err != nil {
		t.Fatal(err)
	}
	rec := c.getLUT(p.ID, "")
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !bytes.Equal(rec.Body.Bytes(), want.PNG) {
		t.Fatalf("lut: %d %s, %d byte", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len())
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "private") {
		t.Errorf("Cache-Control = %q", cc)
	}

	etag := rec.Header().Get("ETag")
	reads := repo.lutReads
	for _, inm := range []string{etag, "W/" + etag, `"khac", ` + etag, "*"} {
		rec := c.getLUT(p.ID, inm)
		if rec.Code != 304 || rec.Body.Len() != 0 || rec.Header().Get("ETag") != etag {
			t.Errorf("If-None-Match %s: %d, %d byte", inm, rec.Code, rec.Body.Len())
		}
	}
	list := c.do(t, "GET", "/v1/presets", nil)
	if repo.lutReads != reads {
		t.Error("304 hoặc danh sách vẫn đọc PNG")
	}
	if rec := c.getLUT(p.ID, `"khac"`); rec.Code != 200 {
		t.Errorf("ETag cũ: %d, muốn 200", rec.Code)
	}
	if got := decodeInto[struct{ Presets []presetPayload }](t, list); len(got.Presets) != 1 || !reflect.DeepEqual(got.Presets[0], p) {
		t.Errorf("danh sách = %+v", got)
	}

	rec = c.do(t, "PUT", "/v1/presets/"+p.ID, map[string]any{"name": "Mới"})
	if got := decodeInto[presetPayload](t, rec); rec.Code != 200 || got.Name != "Mới" || got.ID != p.ID {
		t.Errorf("đổi tên: %d %+v", rec.Code, got)
	}
	if rec := c.do(t, "DELETE", "/v1/presets/"+p.ID, nil); rec.Code != 204 {
		t.Errorf("xoá: %d", rec.Code)
	}
	wantError(t, c.getLUT(p.ID, etag), 404, protocol.ErrCodeNotFound)
	wantError(t, c.do(t, "DELETE", "/v1/presets/"+p.ID, nil), 404, protocol.ErrCodeNotFound)
}

func TestPresetInputErrors(t *testing.T) {
	repo := preset.NewMemRepo()
	c := signUpAs(t, newPresetServer(repo), "a@example.com")
	for _, body := range []map[string]any{
		{"name": "x", "cube": "rác"},
		{"name": "x"},
		{"name": "", "cube": tinyCube},
		{"name": "x", "cube": tinyCube, "la": 1},
		{"name": "x", "cube": strings.Repeat("#", maxBodyBytes)},
	} {
		wantError(t, c.do(t, "POST", "/v1/presets", body), 400, protocol.ErrCodeInvalidInput)
	}
	wantError(t, c.do(t, "PUT", "/v1/presets/"+seedPreset(t, repo, c), map[string]any{"name": ""}), 400, protocol.ErrCodeInvalidInput)
}

// TestLargestRealCubeFits: 65³ là lưới lớn nhất được quảng cáo là hỗ trợ, nên phải
// lọt trần 8MB kể cả khi xuất từ Windows (CRLF, mỗi dòng thêm 4 byte khi vào JSON).
func TestLargestRealCubeFits(t *testing.T) {
	c := signUpAs(t, newPresetServer(preset.NewMemRepo()), "a@example.com")
	cube := "LUT_3D_SIZE 65\r\n" + strings.Repeat("0.123456 0.654321 0.500000\r\n", 65*65*65)
	rec := c.do(t, "POST", "/v1/presets", map[string]any{"name": "65", "cube": cube})
	if rec.Code != http.StatusCreated {
		t.Errorf("= %d %s", rec.Code, rec.Body)
	}
}

func TestPresetLimitPerUser(t *testing.T) {
	repo := preset.NewMemRepo()
	h := newPresetServer(repo)
	c := signUpAs(t, h, "a@example.com")
	uid := userID(t, c)
	for range preset.MaxPerUser {
		if err := repo.Create(context.Background(), preset.Preset{ID: ids.New(), UserID: uid}, preset.LUT{}, preset.MaxPerUser); err != nil {
			t.Fatal(err)
		}
	}
	wantError(t, c.do(t, "POST", "/v1/presets", map[string]any{"name": "x", "cube": tinyCube}), 409, protocol.ErrCodeConflict)
}

func TestPresetForeignIs404(t *testing.T) {
	repo := preset.NewMemRepo()
	h := newPresetServer(repo)
	owner, other := signUpAs(t, h, "a@example.com"), signUpAs(t, h, "b@example.com")
	p := seedPreset(t, repo, owner)
	etag := owner.getLUT(p, "").Header().Get("ETag")

	for _, id := range []string{p, ids.New(), "warm"} {
		// Kèm ETag đúng: trả 304 ở đây là xác nhận preset có tồn tại.
		wantError(t, other.getLUT(id, etag), 404, protocol.ErrCodeNotFound)
		wantError(t, other.do(t, "PUT", "/v1/presets/"+id, map[string]any{"name": "x"}), 404, protocol.ErrCodeNotFound)
		wantError(t, other.do(t, "DELETE", "/v1/presets/"+id, nil), 404, protocol.ErrCodeNotFound)
	}
	if rec := owner.getLUT(p, ""); rec.Code != 200 {
		t.Errorf("chủ mất preset: %d", rec.Code)
	}
}

func TestPresetRoutesRequireAuthAndConfig(t *testing.T) {
	h := newPresetServer(nil)
	c := signUpAs(t, h, "a@example.com")
	for _, rt := range [][2]string{
		{"GET", "/v1/presets"}, {"POST", "/v1/presets"}, {"PUT", "/v1/presets/x"},
		{"DELETE", "/v1/presets/x"}, {"GET", "/v1/presets/x/lut"},
		{"POST", "/v1/presets/reference-look"},
		{"GET", "/v1/studio/presets"}, {"POST", "/v1/studio/presets"},
		{"PUT", "/v1/studio/presets/x"}, {"DELETE", "/v1/studio/presets/x"},
		{"POST", "/v1/studio/presets/x/publish"}, {"POST", "/v1/studio/presets/x/unpublish"},
		{"GET", "/v1/studio/presets/x/lut"},
	} {
		wantError(t, do(t, h, rt[0], rt[1], nil), 401, protocol.ErrCodeUnauthorized)
		wantError(t, c.do(t, rt[0], rt[1], nil), 501, protocol.ErrCodeNotConfigured)
	}
}

func TestEditPresetOwnership(t *testing.T) {
	repo := &countingRepo{Repo: preset.NewMemRepo()}
	h := newPresetServer(repo)
	c, other := signUpAs(t, h, "a@example.com"), signUpAs(t, h, "b@example.com")
	mine, foreign := seedPreset(t, repo, c), seedPreset(t, repo, other)

	sid := mkSession(t, c)
	rec := c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: "c1", Filename: "a.NEF", Format: protocol.FormatNEF,
			ByteSize: 1, CapturedAt: time.Now(), IsRaw: true}}})
	img := decodeInto[protocol.BatchImagesResponse](t, rec).IDs["c1"]
	if img == "" {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body)
	}
	put := func(id string) *httptest.ResponseRecorder {
		return c.do(t, "PUT", "/v1/images/"+img+"/edit", protocol.PutEditRequest{PresetID: id, Rating: 3})
	}

	for _, id := range []string{"warm", ids.New(), foreign, strings.ToUpper(mine)} {
		wantError(t, put(id), 400, protocol.ErrCodeInvalidInput)
	}
	// Các lần bị từ chối không được ghi gì.
	if ch := decodeInto[protocol.ChangesResponse](t, c.do(t, "GET", "/v1/sessions/"+sid+"/changes", nil)); len(ch.Edits) != 0 {
		t.Errorf("chỉnh sửa bị từ chối vẫn được lưu: %+v", ch.Edits)
	}
	for _, id := range []string{"", mine} {
		if rec := put(id); rec.Code != 200 || decodeInto[protocol.EditRecord](t, rec).PresetID != id {
			t.Errorf("presetId %q: %d %s", id, rec.Code, rec.Body)
		}
	}
	// Preset đã xoá: ảnh từng dùng nó vẫn phải chấm sao được.
	c.do(t, "DELETE", "/v1/presets/"+mine, nil)
	if rec := put(mine); rec.Code != 200 {
		t.Errorf("preset đã xoá: %d %s", rec.Code, rec.Body)
	}
	// Lỗi hạ tầng là 500 và không lộ chi tiết, không được biến thành 400.
	repo.fail = errors.New("bí mật hạ tầng")
	rec = put(mine)
	wantError(t, rec, 500, protocol.ErrCodeInternal)
	if strings.Contains(rec.Body.String(), "bí mật") {
		t.Error("lộ lỗi nội bộ")
	}
}
