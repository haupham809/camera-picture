package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

// fakeManaged đóng vai MinIO. Hành vi của MinIO thật được kiểm tra ở miniostore; ở đây
// chỉ cần một nơi giữ "kích thước thật" khác với lời client khai.
type fakeManaged struct {
	store store.Store
	quota int64

	mu      sync.Mutex
	objects map[string]int64
}

func (f *fakeManaged) put(key string, size int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = size
}

func (f *fakeManaged) ID() storage.ProviderID { return storage.ProviderManaged }
func (f *fakeManaged) Capabilities() []storage.Capability {
	return []storage.Capability{storage.CapEnforcedQuota}
}

func (f *fakeManaged) target(method, key string) storage.Target {
	return storage.Target{Provider: f.ID(), URL: "https://minio.test/" + key, Method: method,
		Key: key, ExpiresAt: time.Now().Add(time.Hour)}
}

func (f *fakeManaged) Upload(_ context.Context, userID string, spec storage.UploadSpec) (storage.Target, error) {
	return f.target("PUT", storage.UserPrefix(userID)+spec.Key), nil
}

func (f *fakeManaged) Download(_ context.Context, _, key string) (storage.Target, error) {
	return f.target("GET", key), nil
}

func (f *fakeManaged) Confirm(_ context.Context, userID, key, storageKey string) (int64, error) {
	if storageKey != storage.UserPrefix(userID)+key {
		return 0, storage.ErrKeyMismatch
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	size, ok := f.objects[storageKey]
	if !ok {
		return 0, storage.ErrObjectNotFound
	}
	return size, nil
}

func (f *fakeManaged) Delete(_ context.Context, _, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
	return nil
}

func (f *fakeManaged) Usage(ctx context.Context, userID string) (storage.Usage, error) {
	used, err := f.store.Used(ctx, userID)
	return storage.Usage{Provider: f.ID(), UsedBytes: used, LimitBytes: f.quota, Enforced: true}, err
}

func newManagedServer(quota int64) (http.Handler, *fakeManaged) {
	var mu sync.Mutex
	n := 0
	mem := memory.New(func() string {
		mu.Lock()
		defer mu.Unlock()
		n++
		return fmt.Sprintf("id-%03d", n)
	}, time.Now)
	fake := &fakeManaged{store: mem, quota: quota, objects: map[string]int64{}}
	authSvc := auth.NewService(memrepo.New(time.Now), nil, time.Now)
	return New(mem, authSvc, StorageDeps{Registry: storage.NewRegistry(fake)},
		slog.New(slog.NewTextHandler(io.Discard, nil))).Routes(), fake
}

func selectManaged(t *testing.T, c *testClient) {
	t.Helper()
	if rec := c.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "managed"}); rec.Code != http.StatusOK {
		t.Fatalf("chọn managed: %d %s", rec.Code, rec.Body.String())
	}
}

func newManaged(t *testing.T, quota int64) (*testClient, *fakeManaged) {
	t.Helper()
	h, fake := newManagedServer(quota)
	c := signUpAs(t, h, "nguoi-dung@example.com")
	selectManaged(t, c)
	return c, fake
}

func mkImage(t *testing.T, c *testClient, sid, clientID string) string {
	t.Helper()
	rec := c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch", protocol.BatchImagesRequest{
		Images: []protocol.ImageInput{{ClientID: clientID, Filename: "DSC_0001.NEF", Format: protocol.FormatNEF}}})
	if rec.Code != http.StatusOK {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.BatchImagesResponse](t, rec).IDs[clientID]
}

func uploadURL(t *testing.T, c *testClient, imgID string, tier protocol.AssetTier, size int64) protocol.AssetURLResponse {
	t.Helper()
	rec := c.do(t, "POST", "/v1/images/"+imgID+"/assets/upload-url",
		protocol.UploadURLRequest{Tier: tier, ByteSize: size})
	if rec.Code != http.StatusOK {
		t.Fatalf("upload-url: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[protocol.AssetURLResponse](t, rec)
}

func confirm(t *testing.T, c *testClient, imgID string, tier protocol.AssetTier, key string) (int, string) {
	t.Helper()
	// ByteSize luôn khai láo: server không được dùng con số này.
	rec := c.do(t, "POST", "/v1/images/"+imgID+"/assets/confirm",
		protocol.ConfirmAssetRequest{Tier: tier, StorageKey: key, ByteSize: 1, Width: 100, Height: 50})
	if rec.Code == http.StatusNoContent {
		return rec.Code, ""
	}
	return rec.Code, decodeInto[protocol.ErrorResponse](t, rec).Code
}

// uploadAsset đi đúng luồng của app: xin URL, tải lên, xác nhận.
func uploadAsset(t *testing.T, c *testClient, f *fakeManaged, imgID string, tier protocol.AssetTier, size int64) string {
	t.Helper()
	up := uploadURL(t, c, imgID, tier, size)
	f.put(up.StorageKey, size)
	if code, errCode := confirm(t, c, imgID, tier, up.StorageKey); code != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", code, errCode)
	}
	return up.StorageKey
}

func usedBytes(t *testing.T, c *testClient) int64 {
	t.Helper()
	rec := c.do(t, "GET", "/v1/storage/usage", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage: %d %s", rec.Code, rec.Body.String())
	}
	return decodeInto[storage.Usage](t, rec).UsedBytes
}

func TestAssetUploadFlow(t *testing.T) {
	c, fake := newManaged(t, 1000)
	sid := mkSession(t, c)
	img := mkImage(t, c, sid, "c1")

	up := uploadURL(t, c, img, protocol.TierOriginal, 600)
	if !strings.HasSuffix(up.StorageKey, "/"+sid+"/"+img+"/original.nef") ||
		up.Provider != "managed" || up.Method != "PUT" || up.URL == "" || up.ExpiresAt.IsZero() {
		t.Errorf("upload-url = %+v", up)
	}
	if code, errCode := confirm(t, c, img, protocol.TierOriginal, up.StorageKey); code != 400 || errCode != "invalid_input" {
		t.Errorf("confirm khi chưa tải lên: %d %s", code, errCode)
	}

	fake.put(up.StorageKey, 600)
	for i := 0; i < 3; i++ {
		if code, errCode := confirm(t, c, img, protocol.TierOriginal, up.StorageKey); code != 204 {
			t.Fatalf("confirm lần %d: %d %s", i+1, code, errCode)
		}
	}
	if got := usedBytes(t, c); got != 600 {
		t.Errorf("đã dùng = %d sau 3 lần confirm (client khai 1 byte), muốn 600", got)
	}

	rec := c.do(t, "GET", "/v1/images/"+img+"/assets/original/download-url", nil)
	down := decodeInto[protocol.AssetURLResponse](t, rec)
	if rec.Code != 200 || down.Method != "GET" || down.StorageKey != up.StorageKey {
		t.Errorf("download-url: %d %+v", rec.Code, down)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("URL ký sẵn có thể bị cache")
	}

	// Đổi lựa chọn không được làm mất đường tới ảnh đã tải lên trước đó.
	c.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "device"})
	if rec := c.do(t, "GET", "/v1/images/"+img+"/assets/original/download-url", nil); rec.Code != 200 {
		t.Errorf("sau khi chuyển sang device: %d", rec.Code)
	}
	selectManaged(t, c)

	if rec := c.do(t, "DELETE", "/v1/images/"+img, nil); rec.Code != 204 {
		t.Fatalf("xoá: %d", rec.Code)
	}
	if got := usedBytes(t, c); got != 0 {
		t.Errorf("đã dùng = %d sau khi xoá ảnh, muốn 0", got)
	}
	for _, rec := range []int{
		c.do(t, "GET", "/v1/images/"+img+"/assets/original/download-url", nil).Code,
		c.do(t, "POST", "/v1/images/"+img+"/assets/upload-url", protocol.UploadURLRequest{Tier: "thumb", ByteSize: 1}).Code,
	} {
		if rec != 404 {
			t.Errorf("ảnh đã xoá trả %d, muốn 404", rec)
		}
	}
}

// TestConfirmRejectsKeysNotIssuedForImage là lỗi nghiêm trọng nhất từng có ở đây:
// confirm ghi nguyên văn khoá client gửi, nên ai cũng gắn được file của người khác vào
// ảnh của mình rồi xin URL tải về.
func TestConfirmRejectsKeysNotIssuedForImage(t *testing.T) {
	h, fake := newManagedServer(1000)
	victim := signUpAs(t, h, "nan-nhan@example.com")
	attacker := signUpAs(t, h, "ke-tan-cong@example.com")
	selectManaged(t, victim)
	selectManaged(t, attacker)

	stolen := uploadAsset(t, victim, fake, mkImage(t, victim, mkSession(t, victim), "v"), protocol.TierOriginal, 10)

	sid := mkSession(t, attacker)
	a, b := mkImage(t, attacker, sid, "a"), mkImage(t, attacker, sid, "b")
	own := uploadAsset(t, attacker, fake, a, protocol.TierOriginal, 10)

	for name, key := range map[string]string{
		"của người khác":             stolen,
		"của ảnh khác":               own,
		"chuỗi tự chế":               "s3://bucket/x",
		"không có dấu gạch chéo":     "k",
		"thoát thư mục qua đường ..": own + "/../../" + b + "/original.nef",
	} {
		if code, errCode := confirm(t, attacker, b, protocol.TierOriginal, key); code != 400 || errCode != "invalid_input" {
			t.Errorf("khoá %s: %d %s, muốn 400 invalid_input", name, code, errCode)
		}
	}
	if got := usedBytes(t, attacker); got != 10 {
		t.Errorf("đã dùng = %d, muốn 10", got)
	}
}

func TestQuotaIsEnforced(t *testing.T) {
	c, fake := newManaged(t, 1000)
	sid := mkSession(t, c)
	a, b := mkImage(t, c, sid, "a"), mkImage(t, c, sid, "b")
	uploadAsset(t, c, fake, a, protocol.TierOriginal, 700)

	rec := c.do(t, "POST", "/v1/images/"+b+"/assets/upload-url",
		protocol.UploadURLRequest{Tier: protocol.TierOriginal, ByteSize: 400})
	if rec.Code != 507 || decodeInto[protocol.ErrorResponse](t, rec).Code != "quota_exceeded" {
		t.Errorf("xin URL quá hạn mức: %d %s", rec.Code, rec.Body.String())
	}
	// Số lớn không được làm tràn phép cộng rồi lọt qua.
	rec = c.do(t, "POST", "/v1/images/"+b+"/assets/upload-url",
		protocol.UploadURLRequest{Tier: protocol.TierOriginal, ByteSize: 1<<63 - 1})
	if rec.Code != 507 {
		t.Errorf("byteSize cực đại: %d", rec.Code)
	}

	// Khai 100 rồi tải lên 400: kích thước THẬT quyết định.
	up := uploadURL(t, c, b, protocol.TierOriginal, 100)
	fake.put(up.StorageKey, 400)
	if code, errCode := confirm(t, c, b, protocol.TierOriginal, up.StorageKey); code != 507 || errCode != "quota_exceeded" {
		t.Errorf("confirm quá hạn mức: %d %s", code, errCode)
	}

	// Thay bản cũ chỉ tính phần chênh lệch.
	uploadAsset(t, c, fake, a, protocol.TierOriginal, 950)
	if got := usedBytes(t, c); got != 950 {
		t.Errorf("đã dùng = %d, muốn 950", got)
	}
}

// TestOverwriteAfterConfirmIsCaught: URL upload sống 30 phút nên client ghi đè được file
// SAU khi đã confirm. Không đối chiếu lại thì chỉ cần confirm 1 byte là có chỗ chứa
// miễn phí không giới hạn.
func TestOverwriteAfterConfirmIsCaught(t *testing.T) {
	c, fake := newManaged(t, 1000)
	img := mkImage(t, c, mkSession(t, c), "a")
	key := uploadAsset(t, c, fake, img, protocol.TierOriginal, 1)
	path := "/v1/images/" + img + "/assets/original/download-url"

	fake.put(key, 800)
	if rec := c.do(t, "GET", path, nil); rec.Code != 200 {
		t.Fatalf("trong hạn mức: %d %s", rec.Code, rec.Body.String())
	}
	if got := usedBytes(t, c); got != 800 {
		t.Errorf("đã dùng = %d, muốn 800", got)
	}
	fake.put(key, 5000)
	if rec := c.do(t, "GET", path, nil); rec.Code != 507 {
		t.Errorf("vượt hạn mức vẫn tải về được: %d", rec.Code)
	}
}

func TestListSessions(t *testing.T) {
	h := newTestServer()
	c := signUpAs(t, h, "a@example.com")
	other := signUpAs(t, h, "b@example.com")

	if body := c.do(t, "GET", "/v1/sessions", nil).Body.String(); !strings.Contains(body, `"sessions":[]`) {
		t.Errorf("danh sách rỗng phải là []: %s", body)
	}
	mkSession(t, other)
	want := map[string]bool{}
	for i := 0; i < 5; i++ {
		rec := c.do(t, "POST", "/v1/sessions", map[string]any{
			"name": "x", "startedAt": time.Date(2026, 1, 1+i/2, 0, 0, 0, 0, time.UTC)})
		want[decodeInto[store.Session](t, rec).ID] = true
	}
	first := c.do(t, "GET", "/v1/sessions?limit=1", nil)
	for _, field := range []string{`"ID"`, `"UserID"`, `"StartedAt"`, `"Revision"`, `"ShotCount":0`} {
		if !strings.Contains(first.Body.String(), field) {
			t.Errorf("thiếu %s: %s", field, first.Body.String())
		}
	}

	cursor := ""
	for round := 0; round < 10; round++ {
		rec := c.do(t, "GET", "/v1/sessions?limit=2&before="+cursor, nil)
		if rec.Code != 200 {
			t.Fatalf("trang %d: %d %s", round, rec.Code, rec.Body.String())
		}
		page := decodeInto[listSessionsResponse](t, rec)
		for _, sess := range page.Sessions {
			if !want[sess.ID] {
				t.Errorf("buổi %s lặp lại hoặc của người khác", sess.ID)
			}
			delete(want, sess.ID)
		}
		if cursor = page.NextBefore; cursor == "" {
			break
		}
	}
	if len(want) != 0 || cursor != "" {
		t.Errorf("bỏ sót %v, con trỏ cuối %q", want, cursor)
	}
}

// TestNULInEXIFIsStripped: chuỗi EXIF hay được độn NUL, và Postgres không lưu được NUL.
func TestNULInEXIFIsStripped(t *testing.T) {
	c := newAuthed(t)
	sid := mkSession(t, c)
	var cam struct{ ID string }
	if rec := c.do(t, "POST", "/v1/cameras", protocol.RegisterCameraRequest{
		Manufacturer: "Nikon", Model: "Z 9\x00\x00", Transport: "usb"}); rec.Code != 200 {
		t.Fatalf("cameras: %d %s", rec.Code, rec.Body.String())
	} else if err := json.Unmarshal(rec.Body.Bytes(), &cam); err != nil {
		t.Fatal(err)
	}
	img := protocol.ImageInput{ClientID: "c1", Filename: "a.NEF", CameraID: cam.ID,
		EXIF: map[string]any{"iso": 800, "lens": "85mm\x00\x00", "list": []any{"x\x00"}}}

	if rec := c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch",
		protocol.BatchImagesRequest{Images: []protocol.ImageInput{img}}); rec.Code != 200 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	body := c.do(t, "GET", "/v1/sessions/"+sid+"/changes", nil).Body.String()
	if strings.Contains(body, `\u0000`) || !strings.Contains(body, `"cameraId":"`+cam.ID+`"`) || !strings.Contains(body, `"lens":"85mm"`) {
		t.Errorf("changes = %s", body)
	}
	img.ClientID = "c\x00"
	if rec := c.do(t, "POST", "/v1/sessions/"+sid+"/images/batch",
		protocol.BatchImagesRequest{Images: []protocol.ImageInput{img}}); rec.Code != 400 {
		t.Errorf("clientId chứa NUL: %d, muốn 400", rec.Code)
	}
}

func TestStorageWithoutAnyProvider(t *testing.T) {
	c := newAuthed(t)

	var opts struct {
		Options  []map[string]json.RawMessage `json:"options"`
		Selected string                       `json:"selected"`
	}
	rec := c.do(t, "GET", "/v1/storage/options", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &opts); err != nil || rec.Code != 200 {
		t.Fatalf("options: %d %s", rec.Code, rec.Body.String())
	}
	if opts.Selected != "device" || len(opts.Options) != 1 ||
		string(opts.Options[0]["provider"]) != `"device"` || string(opts.Options[0]["capabilities"]) != "[]" {
		t.Errorf("options = %s", rec.Body.String())
	}
	if rec := c.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "device"}); rec.Code != 200 {
		t.Errorf("chọn device: %d", rec.Code)
	}
	if rec := c.do(t, "GET", "/v1/storage/usage", nil); rec.Code != 200 {
		t.Errorf("usage: %d", rec.Code)
	}
	if rec := c.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "managed"}); rec.Code != 400 {
		t.Errorf("chọn provider chưa cấu hình: %d, muốn 400", rec.Code)
	}
}
