package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/culling"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/export"
	"github.com/hauph/camera/backend/internal/gallery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/provenance"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/storage/gdrive"
	"github.com/hauph/camera/backend/internal/store"
	"github.com/hauph/camera/backend/internal/store/memory"
)

// readableManaged là fakeManaged mà server tự đọc ghi được, như miniostore.
type readableManaged struct {
	*fakeManaged
	puts int
}

func (m *readableManaged) Capabilities() []storage.Capability {
	return []storage.Capability{storage.CapServerSideRender, storage.CapEnforcedQuota}
}
func (m *readableManaged) Open(context.Context, string, string) (io.ReadCloser, error) {
	return nil, storage.ErrObjectNotFound
}
func (m *readableManaged) Put(_ context.Context, userID, key, _ string, data []byte) (string, error) {
	m.puts++
	m.put(storage.UserPrefix(userID)+key, int64(len(data)))
	return storage.UserPrefix(userID) + key, nil
}

const driveToken = "access-token-bi-mat"

// driveWorld là một người dùng có ảnh nằm trên Google giả.
type driveWorld struct {
	t       *testing.T
	st      store.Store
	managed *readableManaged
	files   ServerFiles
	owner   *testClient
	ownerID string
	sess    string
	image   string
	export  *export.Worker

	mu      sync.Mutex
	objects map[string][]byte
	parents []string
	reads   int
	denied  bool
}

func newDriveWorld(t *testing.T, keys ...*provenance.Keyring) *driveWorld {
	t.Helper()
	d := &driveWorld{t: t, objects: map[string][]byte{}}
	var google *httptest.Server
	google = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		defer d.mu.Unlock()
		id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/token" && d.denied:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
		case r.URL.Path == "/token":
			_, _ = fmt.Fprintf(w, `{"access_token":%q,"token_type":"Bearer","expires_in":3600}`, driveToken)
		case r.URL.Path == "/phien":
			b, _ := io.ReadAll(r.Body)
			d.objects["ban-xuat"] = b
			_, _ = io.WriteString(w, `{"id":"ban-xuat"}`)
		case d.denied || r.Header.Get("Authorization") != "Bearer "+driveToken:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == "/upload":
			w.Header().Set("Location", google.URL+"/phien")
		case r.URL.Path == "/drive/files" && r.Method == "GET":
			_, _ = io.WriteString(w, `{"files":[]}`)
		case r.URL.Path == "/drive/files":
			var meta struct{ Name string }
			_ = json.NewDecoder(r.Body).Decode(&meta)
			d.parents = append(d.parents, meta.Name)
			_, _ = fmt.Fprintf(w, `{"id":%q}`, "thu-muc-"+fmt.Sprint(len(d.parents)))
		case d.objects[id] == nil:
			w.WriteHeader(http.StatusNotFound)
		default:
			d.reads++
			_, _ = w.Write(d.objects[id])
		}
	}))
	t.Cleanup(google.Close)

	st := memory.New(ids.New, time.Now)
	d.st = st
	d.managed = &readableManaged{fakeManaged: &fakeManaged{store: st, quota: 1 << 30, objects: map[string]int64{}}}
	tokens := memTokens{}
	drive := gdrive.New(gdrive.Config{TokenURL: google.URL + "/token", APIBase: google.URL + "/drive",
		UploadURL: google.URL + "/upload"}, tokens, google.Client())
	srv := New(st, auth.NewService(memrepo.New(time.Now), nil, time.Now),
		StorageDeps{Registry: storage.NewRegistry(d.managed, drive), Drive: drive},
		slog.New(slog.DiscardHandler))
	d.files = srv.Files(d.managed)
	srv.SetDeliveryProfiles(delivery.NewMemRepo())
	if len(keys) > 0 {
		srv.SetProvenance(keys[0])
	}
	d.export = srv.SetExport(export.NewMemRepo(time.Now), d.managed)
	if err := srv.SetGallery(gallery.Deps{Repo: gallery.NewMemRepo(st), PublicBaseURL: "http://anh.test",
		ImageOrigins: []string{"https://minio.test"}}, d.managed); err != nil {
		t.Fatal(err)
	}
	d.owner = signUpAs(t, srv.Routes(), "chu@example.com")
	d.ownerID = decodeInto[userPayload](t, d.owner.do(t, "GET", "/v1/me", nil)).ID
	tokens[d.ownerID] = "r"

	sess, err := st.CreateSession(context.Background(), d.ownerID, "Cưới", "", time.Date(2026, 8, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	d.sess = sess.ID
	res, err := st.BatchUpsertImages(context.Background(), sess.ID, []protocol.ImageInput{
		{ClientID: "a", Filename: "a.NEF", Format: "NEF", IsRaw: true, CapturedAt: time.Now()}})
	if err != nil {
		t.Fatal(err)
	}
	d.image = res.IDs["a"]
	d.objects["anh-xem-truoc"] = grayJPEG(t, 100)
	d.asset(storage.ProviderGoogleDrive, "anh-xem-truoc")
	return d
}

func grayJPEG(t *testing.T, v uint8) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 300, 200))
	draw.Draw(im, im.Rect, image.NewUniform(color.Gray{v}), image.Point{}, draw.Src)
	var b bytes.Buffer
	if err := jpeg.Encode(&b, im, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (d *driveWorld) asset(p storage.ProviderID, key string) {
	d.t.Helper()
	if err := d.st.ConfirmAsset(context.Background(), d.image, store.AssetCommit{Tier: protocol.TierPreview,
		Provider: p, StorageKey: key, ByteSize: 1, QuotaBytes: -1}); err != nil {
		d.t.Fatal(err)
	}
}

func (d *driveWorld) brighten() {
	d.t.Helper()
	if _, err := d.st.PutEdit(context.Background(), d.image,
		protocol.PutEditRequest{Overrides: map[string]any{"exposure": 1.0}}); err != nil {
		d.t.Fatal(err)
	}
}

// share tạo link và trả hàm tải ảnh như trình duyệt của khách.
func (d *driveWorld) share(body map[string]any) func() *httptest.ResponseRecorder {
	d.t.Helper()
	rec := d.owner.do(d.t, "POST", "/v1/sessions/"+d.sess+"/shares", body)
	link := decodeInto[map[string]any](d.t, rec)
	u, _ := link["url"].(string)
	if rec.Code != http.StatusCreated || u == "" {
		d.t.Fatalf("tạo link: %d %s", rec.Code, rec.Body.String())
	}
	path := strings.TrimPrefix(u, "http://anh.test") + "/photos/" + d.image + "/image/preview"
	return func() *httptest.ResponseRecorder { return do(d.t, d.owner.h, "GET", path, nil) }
}

func (d *driveWorld) revoke(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.denied = on
}

func TestGalleryServesDrivePhotos(t *testing.T) {
	d := newDriveWorld(t)
	plain := d.share(map[string]any{})
	for range 3 {
		rec := plain()
		if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), d.objects["anh-xem-truoc"]) {
			t.Fatalf("ảnh gốc màu: %d %.80s", rec.Code, rec.Body.String())
		}
		if s := fmt.Sprint(rec.Header()); strings.Contains(s, driveToken) || rec.Header().Get("Location") != "" {
			t.Errorf("khách nhận được quyền vào Drive: %s", s)
		}
	}
	if d.reads != 1 {
		t.Errorf("đọc Drive %d lần, lần sau phải lấy từ cache", d.reads)
	}

	d.brighten()
	marked := d.share(map[string]any{"graded": true, "watermark": "© Ảnh Việt"})
	if rec := marked(); rec.Code != 200 || meanGray(t, rec.Body.Bytes()) < 120 {
		t.Errorf("ảnh có màu và đóng dấu: %d", rec.Code)
	}

	// Chủ album gỡ quyền Drive: ảnh vẫn còn, chỉ là chưa mở được. Đổi preview để không
	// trúng cache.
	d.revoke(true)
	d.asset(storage.ProviderGoogleDrive, "anh-xem-truoc")
	for name, get := range map[string]func() *httptest.ResponseRecorder{"thường": plain, "đóng dấu": marked} {
		if rec := get(); rec.Code != 503 || !strings.Contains(rec.Body.String(), "storage_offline") {
			t.Errorf("link %s sau khi gỡ quyền: %d %s, muốn 503", name, rec.Code, rec.Body.String())
		}
	}

	d.asset(storage.ProviderICloud, "x")
	if rec := plain(); rec.Code != 404 {
		t.Errorf("iCloud: %d, server không đọc được nơi đó", rec.Code)
	}
}

func TestGalleryFetchLimits(t *testing.T) {
	d := newDriveWorld(t)
	get := d.share(map[string]any{})
	for name, tc := range map[string]struct {
		data []byte
		code int
	}{
		"không phải JPEG": {[]byte("<html><script>"), 404},
		"quá lớn":         {append([]byte{0xff, 0xd8, 0xff}, make([]byte, galleryMaxFile)...), 500},
	} {
		d.mu.Lock()
		d.objects["la"] = tc.data
		d.mu.Unlock()
		d.asset(storage.ProviderGoogleDrive, "la")
		if rec := get(); rec.Code != tc.code {
			t.Errorf("%s: %d, muốn %d", name, rec.Code, tc.code)
		}
	}
}

func (d *driveWorld) runExport() (status, message string) {
	d.t.Helper()
	rec := d.owner.do(d.t, "POST", "/v1/images/"+d.image+"/export", map[string]any{})
	id, _ := decodeInto[map[string]any](d.t, rec)["jobId"].(string)
	if rec.Code != http.StatusAccepted {
		d.t.Fatalf("xuất: %d %s", rec.Code, rec.Body.String())
	}
	for range 500 {
		j := decodeInto[map[string]any](d.t, d.owner.do(d.t, "GET", "/v1/jobs/"+id, nil))
		if s := j["status"].(string); s == "done" || s == "failed" {
			msg, _ := j["error"].(string)
			return s, msg
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.t.Fatal("việc xuất không kết thúc")
	return "", ""
}

func TestExportDrivePhotoStaysOnDrive(t *testing.T) {
	d := newDriveWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.export.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	d.brighten()
	if status, msg := d.runExport(); status != "done" {
		t.Fatalf("xuất hỏng: %s", msg)
	}
	im, err := d.st.GetImage(context.Background(), d.image)
	if err != nil {
		t.Fatal(err)
	}
	a := im.Assets[protocol.TierExport]
	if a.Provider != "google_drive" || a.StorageKey != "ban-xuat" || d.managed.puts != 0 {
		t.Errorf("bản xuất nằm ở %+v, muốn cùng nơi với ảnh nguồn", a)
	}
	if used, _ := d.st.Used(context.Background(), d.ownerID); used != 0 {
		t.Errorf("ăn %d byte vào hạn mức của kho không được chọn", used)
	}
	if m := meanGray(t, d.objects["ban-xuat"]); m < 120 {
		t.Errorf("bản xuất chưa áp màu: %v", m)
	}
	if got := strings.Join(d.parents, "/"); got != "2026-08-30 Cưới/da-chinh" {
		t.Errorf("thư mục %q", got)
	}
	n, err := d.st.PurgeObjects(context.Background(), 10, func(context.Context, storage.ProviderID, string, string) error {
		return errors.New("không được xoá")
	})
	if n != 0 || err != nil {
		t.Errorf("bản xuất đã ghi nhận vẫn nằm trong lịch xoá: %d %v", n, err)
	}

	d.revoke(true)
	status, msg := d.runExport()
	if status != "failed" || !strings.Contains(msg, "liên kết lại") || strings.Contains(msg, "xoá") {
		t.Errorf("gỡ quyền: %s %q, muốn hỏng ngay kèm việc cần làm", status, msg)
	}
}

func TestCullingReadsDrivePhotos(t *testing.T) {
	d := newDriveWorld(t)
	svc := culling.NewService(culling.NewMemRepo(), culling.StoreSource{Store: d.st}, d.files,
		slog.New(slog.DiscardHandler), culling.Config{Ref: d.files.Ref})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { svc.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	if n, err := svc.Analyze(ctx, d.ownerID, d.sess); n != 1 || err != nil {
		t.Fatalf("Analyze: %d %v", n, err)
	}
	for range 500 {
		rep, err := svc.Report(ctx, d.ownerID, d.sess)
		if err != nil {
			t.Fatal(err)
		}
		if rep.Status.Done == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("ảnh trên Drive không được phân tích")
}
