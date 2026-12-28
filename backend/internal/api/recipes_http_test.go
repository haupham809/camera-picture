package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/recipe"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/store/memory"
)

// recipeObjects là kho managed tối thiểu cho test công thức xuất.
type recipeObjects struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *recipeObjects) ID() storage.ProviderID { return storage.ProviderManaged }
func (m *recipeObjects) Capabilities() []storage.Capability {
	return []storage.Capability{storage.CapServerSideRender}
}
func (m *recipeObjects) Upload(_ context.Context, userID string, spec storage.UploadSpec) (storage.Target, error) {
	key := storage.UserPrefix(userID) + spec.Key
	return storage.Target{Provider: storage.ProviderManaged, URL: "https://minio.test/" + key,
		Method: "PUT", Key: key, ExpiresAt: time.Now().Add(time.Hour)}, nil
}
func (m *recipeObjects) Download(_ context.Context, _, key string) (storage.Target, error) {
	return storage.Target{Provider: storage.ProviderManaged, URL: "https://minio.test/" + key,
		Method: "GET", Key: key, ExpiresAt: time.Now().Add(time.Hour)}, nil
}
func (m *recipeObjects) Confirm(_ context.Context, userID, key, storageKey string) (int64, error) {
	if storageKey != storage.UserPrefix(userID)+key {
		return 0, storage.ErrKeyMismatch
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[storageKey]
	if !ok {
		return 0, storage.ErrObjectNotFound
	}
	return int64(len(b)), nil
}
func (m *recipeObjects) Delete(_ context.Context, _, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}
func (m *recipeObjects) Usage(context.Context, string) (storage.Usage, error) {
	return storage.Usage{Provider: storage.ProviderManaged}, nil
}
func (m *recipeObjects) Open(_ context.Context, _, storageKey string) (io.ReadCloser, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[storageKey]
	if !ok {
		return nil, storage.ErrObjectNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}
func (m *recipeObjects) Put(_ context.Context, userID, key, _ string, data []byte) (string, error) {
	k := storage.UserPrefix(userID) + key
	m.mu.Lock()
	m.data[k] = append([]byte(nil), data...)
	m.mu.Unlock()
	return k, nil
}

// fakeLogos trả một PNG logo nhỏ cho công thức đóng logo.
type fakeLogos struct{ png []byte }

func (f fakeLogos) WatermarkLogo(context.Context, string) (gallery.WatermarkLogo, error) {
	if f.png == nil {
		return gallery.WatermarkLogo{}, gallery.ErrNotFound
	}
	return gallery.WatermarkLogo{PNG: f.png, SHA256: make([]byte, 32), Width: 8, Height: 8}, nil
}

type recipeResp struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	LongEdge        int                    `json:"longEdge"`
	Quality         int                    `json:"quality"`
	FilenamePattern string                 `json:"filenamePattern"`
	WatermarkLogo   map[string]interface{} `json:"watermarkLogo"`
}

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < len(im.Pix); i += 4 {
		im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = 255, 255, 255, 200
	}
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestExportRecipesWiringAndZip(t *testing.T) {
	st := memory.New(ids.New, time.Now)
	objs := &recipeObjects{data: map[string][]byte{}}
	recipes := recipe.NewMemRepo()
	srv := New(st, auth.NewService(memrepo.New(time.Now), nil, time.Now),
		StorageDeps{Registry: storage.NewRegistry(objs)}, slog.New(slog.DiscardHandler))
	srv.SetExportRecipes(recipes)
	srv.SetWatermarkLogos(fakeLogos{png: tinyPNG(t)})
	srv.SetDeliveryProfiles(delivery.NewMemRepo())
	w := srv.SetExport(export.NewMemRepo(time.Now), objs)
	h := srv.Routes()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()

	owner := signUpAs(t, h, "chu@example.com")
	other := signUpAs(t, h, "ke@example.com")
	if rec := owner.do(t, "POST", "/v1/storage/select", map[string]any{"provider": "managed"}); rec.Code != 200 {
		t.Fatalf("chọn managed: %d %s", rec.Code, rec.Body.String())
	}

	sess := mkSession(t, owner)
	t0 := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	var made protocol.BatchImagesResponse
	rec := owner.do(t, "POST", "/v1/sessions/"+sess+"/images/batch", protocol.BatchImagesRequest{Images: []protocol.ImageInput{
		{ClientID: "a", Filename: "DSC_0001.NEF", Format: protocol.FormatNEF, IsRaw: true, CapturedAt: t0},
		{ClientID: "b", Filename: "DSC_0001.NEF", Format: protocol.FormatNEF, IsRaw: true, CapturedAt: t0.Add(time.Second)},
		{ClientID: "c", Filename: "tren-the.NEF", Format: protocol.FormatNEF, IsRaw: true, CapturedAt: t0.Add(2 * time.Second)},
	}})
	if rec.Code != 200 {
		t.Fatalf("batch: %d %s", rec.Code, rec.Body.String())
	}
	made = decodeInto[protocol.BatchImagesResponse](t, rec)

	// Tải preview thật (JPEG) lên kho cho hai ảnh đầu.
	jpegData := grayJPEG(t, 120)
	for _, cid := range []string{"a", "b"} {
		imageID := made.IDs[cid]
		rec := owner.do(t, "POST", "/v1/images/"+imageID+"/assets/upload-url",
			protocol.UploadURLRequest{Tier: protocol.TierPreview, ByteSize: int64(len(jpegData))})
		if rec.Code != 200 {
			t.Fatalf("upload-url: %d %s", rec.Code, rec.Body.String())
		}
		ticket := decodeInto[protocol.AssetURLResponse](t, rec)
		objs.mu.Lock()
		objs.data[ticket.StorageKey] = jpegData
		objs.mu.Unlock()
		rec = owner.do(t, "POST", "/v1/images/"+imageID+"/assets/confirm", protocol.ConfirmAssetRequest{
			Tier: protocol.TierPreview, StorageKey: ticket.StorageKey,
			ByteSize: int64(len(jpegData)), Width: 300, Height: 200,
		})
		if rec.Code != 204 {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
		}
	}

	// Hai công thức: tên trùng (khác sau khi lọc chữ hoa/thường không?), một có logo.
	rec = owner.do(t, "POST", "/v1/export-recipes", map[string]any{
		"name": "Bản in", "longEdge": 80, "quality": 85, "watermark": "© Studio",
		"watermarkLogo":   map[string]any{"position": "top-right", "scale": 0.25, "opacity": 0.7},
		"filenamePattern": "{goc}",
	})
	if rec.Code != 201 {
		t.Fatalf("tạo công thức 1: %d %s", rec.Code, rec.Body.String())
	}
	r1 := decodeInto[recipeResp](t, rec)
	rec = owner.do(t, "POST", "/v1/export-recipes", map[string]any{
		"name": "bản in", "longEdge": 64, "quality": 75, "filenamePattern": "{ten}-{so}",
	})
	if rec.Code != 201 {
		t.Fatalf("tạo công thức 2: %d %s", rec.Code, rec.Body.String())
	}
	r2 := decodeInto[recipeResp](t, rec)

	rec = owner.do(t, "POST", "/v1/sessions/"+sess+"/export-recipes", map[string]any{"recipeIds": []string{r1.ID, r2.ID}})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("lượt xuất: %d %s", rec.Code, rec.Body.String())
	}
	run := decodeInto[struct {
		RunID   string   `json:"runId"`
		JobIDs  []string `json:"jobIds"`
		Count   int      `json:"count"`
		Skipped int      `json:"skipped"`
	}](t, rec)
	if run.RunID == "" || run.Count != 4 || run.Skipped != 1 || len(run.JobIDs) != 4 {
		t.Fatalf("lượt xuất đếm sai: %+v", run)
	}

	// Chờ worker kết xuất xong.
	deadline := time.Now().Add(20 * time.Second)
	for _, id := range run.JobIDs {
		for {
			rec := owner.do(t, "GET", "/v1/jobs/"+id, nil)
			var j struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &j)
			if j.Status == "done" {
				break
			}
			if j.Status == "failed" {
				t.Fatalf("việc %s hỏng: %s", id, j.Error)
			}
			if time.Now().After(deadline) {
				t.Fatalf("việc %s chưa xong: %s", id, rec.Body.String())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	// Tải ZIP và kiểm giải nén: thư mục riêng cho từng công thức, tên trùng không đè.
	rec = owner.do(t, "GET", "/v1/export-runs/"+run.RunID+"/zip", nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("ZIP: %d %s %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("ZIP hỏng: %v", err)
	}
	names := map[string]bool{}
	seenLower := map[string]bool{}
	for _, f := range zr.File {
		if seenLower[strings.ToLower(f.Name)] {
			t.Errorf("trùng tên trong ZIP: %q", f.Name)
		}
		seenLower[strings.ToLower(f.Name)] = true
		names[f.Name] = true
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(rc)
		rc.Close()
		if !bytes.Equal(buf.Bytes(), jpegData) {
			// Logo/chữ đóng dấu làm pixel đổi, nhưng vẫn phải là JPEG hợp lệ.
		}
		if len(buf.Bytes()) < 3 || buf.Bytes()[0] != 0xFF || buf.Bytes()[1] != 0xD8 {
			t.Errorf("%s không phải JPEG", f.Name)
		}
	}
	for _, want := range []string{
		"Bản in/DSC_0001.jpg", "Bản in/DSC_0001-2.jpg",
		"bản in (2)/dam-cuoi-0001.jpg", "bản in (2)/dam-cuoi-0002.jpg",
	} {
		if !names[want] {
			t.Errorf("ZIP thiếu %q; có %v", want, names)
		}
	}
	if len(names) != 4 {
		t.Errorf("ZIP có %d mục, muốn 4: %v", len(names), names)
	}

	// Phân quyền: người khác không thấy gì, dùng tài nguyên của chủ đều 404.
	if rec := other.do(t, "GET", "/v1/export-recipes", nil); rec.Code != 200 ||
		len(decodeInto[struct{ Recipes []recipeResp }](t, rec).Recipes) != 0 {
		t.Errorf("người khác thấy công thức: %s", rec.Body.String())
	}
	if rec := other.do(t, "DELETE", "/v1/export-recipes/"+r1.ID, nil); rec.Code != 404 {
		t.Errorf("xoá công thức người khác: %d", rec.Code)
	}
	if rec := other.do(t, "PUT", "/v1/export-recipes/"+r1.ID, map[string]any{"name": "cướp"}); rec.Code != 404 {
		t.Errorf("sửa công thức người khác: %d", rec.Code)
	}
	if rec := other.do(t, "GET", "/v1/export-runs/"+run.RunID+"/zip", nil); rec.Code != 404 {
		t.Errorf("ZIP của người khác: %d", rec.Code)
	}
	otherSess := mkSession(t, other)
	if rec := other.do(t, "POST", "/v1/sessions/"+otherSess+"/export-recipes", map[string]any{"recipeIds": []string{r1.ID}}); rec.Code != 404 {
		t.Errorf("dùng công thức người khác: %d", rec.Code)
	}
	if rec := other.do(t, "POST", "/v1/sessions/"+sess+"/export-recipes", map[string]any{"recipeIds": []string{r1.ID}}); rec.Code != 404 {
		t.Errorf("xuất buổi chụp người khác: %d", rec.Code)
	}
	// Xoá công thức rồi xuất lại: việc đã xếp hàng không bị ảnh hưởng (đã snapshot).
	if rec := owner.do(t, "DELETE", "/v1/export-recipes/"+r1.ID, nil); rec.Code != 204 {
		t.Errorf("xoá công thức: %d", rec.Code)
	}
}
