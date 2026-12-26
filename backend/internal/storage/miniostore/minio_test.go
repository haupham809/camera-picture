package miniostore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/storage"
)

// Bộ test này chạy với MinIO THẬT, không mock.
//
// Lý do: thứ dễ sai nhất ở tầng này là hành vi của presigned URL — chữ ký ràng
// buộc những gì, không ràng buộc những gì. Mock sẽ chỉ khẳng định lại giả định
// của chính mình, và giả định đó chính là chỗ có lỗi.
//
// Chạy MinIO cho test:
//
//	docker compose up -d --wait minio
//
// Không có MinIO thì test tự bỏ qua thay vì làm đỏ CI.

// Mặc định khớp docker-compose.yml, để `docker compose up` rồi `go test` là chạy.
var (
	testEndpoint = envOr("TEST_MINIO_ENDPOINT", "127.0.0.1:9100")
	testAccess   = envOr("TEST_MINIO_ACCESS_KEY", "devkey")
	testSecret   = envOr("TEST_MINIO_SECRET_KEY", "devsecret123")
)

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

type memUsage struct {
	mu sync.Mutex
	m  map[string]int64
}

func newMemUsage() *memUsage { return &memUsage{m: map[string]int64{}} }

func (u *memUsage) Used(_ context.Context, userID string) (int64, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.m[userID], nil
}

func newTestStore(t *testing.T, quotaBytes int64) (*Store, *memUsage) {
	t.Helper()

	if os.Getenv("SKIP_MINIO_TESTS") != "" {
		t.Skip("SKIP_MINIO_TESTS được đặt")
	}
	// Kiểm tra nhanh trước khi dựng client, để thông báo bỏ qua rõ ràng thay vì
	// một lỗi timeout khó hiểu.
	c := &http.Client{Timeout: 2 * time.Second}
	if _, err := c.Get("http://" + testEndpoint + "/minio/health/live"); err != nil {
		t.Skipf("không có MinIO tại %s — bỏ qua test tích hợp (%v)", testEndpoint, err)
	}

	usage := newMemUsage()
	bucket := fmt.Sprintf("test-%d", time.Now().UnixNano())
	s, err := New(Config{
		Endpoint: testEndpoint, AccessKey: testAccess, SecretKey: testSecret,
		Bucket: bucket, UseSSL: false,
	}, func(context.Context, string) (int64, error) { return quotaBytes, nil }, usage)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.EnsureBucket(context.Background()); err != nil {
		t.Fatalf("EnsureBucket: %v", err)
	}
	return s, usage
}

// putTo tải dữ liệu lên bằng chính URL presigned, đúng như client thật làm.
func putTo(t *testing.T, url string, data []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader(data))
	if err != nil {
		t.Fatalf("tạo request: %v", err)
	}
	req.ContentLength = int64(len(data))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	return resp
}

func TestUploadDownloadRoundTrip(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t, 10<<20)

	data := bytes.Repeat([]byte("NEF"), 1000) // 3000 byte
	target, err := s.Upload(ctx, "u1", storage.UploadSpec{Key: "sessions/s1/DSC_0001.NEF", Size: int64(len(data))})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if target.Provider != storage.ProviderManaged {
		t.Errorf("Provider = %q", target.Provider)
	}

	resp := putTo(t, target.URL, data)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT trả %d", resp.StatusCode)
	}

	size, err := s.Confirm(ctx, "u1", "sessions/s1/DSC_0001.NEF", target.Key)
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if size != int64(len(data)) {
		t.Errorf("kích thước = %d, muốn %d", size, len(data))
	}

	// Tải về bằng URL presigned và so sánh từng byte.
	dl, err := s.Download(ctx, "u1", target.Key)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	got, err := http.Get(dl.URL)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer got.Body.Close()
	body, _ := io.ReadAll(got.Body)
	if !bytes.Equal(body, data) {
		t.Errorf("dữ liệu tải về khác dữ liệu đã tải lên (%d vs %d byte)", len(body), len(data))
	}
}

// TestClientCannotLieAboutSize là test quan trọng nhất của package.
//
// Presigned PUT mặc định KHÔNG ràng buộc kích thước: khai 100 byte rồi tải lên 2MB
// thì S3 vẫn nhận, và hạn mức thành vô nghĩa. Test chạy với MinIO thật vì đây chính
// là giả định dễ sai — rằng storage có kiểm Content-Length nằm trong chữ ký.
func TestClientCannotLieAboutSize(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t, 10<<20)

	target, err := s.Upload(ctx, "u1", storage.UploadSpec{Key: "gian-lan.bin", Size: 100})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}

	for _, n := range []int{2 << 20, 99, 101} {
		resp := putTo(t, target.URL, bytes.Repeat([]byte("x"), n))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("khai 100 byte nhưng tải lên được %d byte", n)
		}
	}
	if _, err := s.Confirm(ctx, "u1", "gian-lan.bin", target.Key); !errors.Is(err, storage.ErrObjectNotFound) {
		t.Errorf("Confirm file chưa từng tải lên trả %v, muốn ErrObjectNotFound", err)
	}

	resp := putTo(t, target.URL, bytes.Repeat([]byte("x"), 100))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("đúng kích thước đã khai mà bị từ chối: %d", resp.StatusCode)
	}
}

// TestPathTraversalRejected: presigned URL không kiểm tra gì ngoài chữ ký, nên
// nếu khoá do client gửi được dùng nguyên văn, "../nguoi-khac/anh.NEF" sẽ đọc
// được file của người khác.
func TestPathTraversalRejected(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t, 10<<20)

	bad := []string{
		"../nguoi-khac/anh.NEF",
		"a/../../nguoi-khac/anh.NEF",
		"..",
		"",
		"   ",
	}
	for _, k := range bad {
		t.Run(k, func(t *testing.T) {
			if _, err := s.Upload(ctx, "u1", storage.UploadSpec{Key: k, Size: 100}); !errors.Is(err, ErrUnsafeKey) {
				t.Errorf("khoá %q được chấp nhận — lỗi = %v", k, err)
			}
		})
	}
}

// TestKeysAreNamespacedPerUser: khoá của hai người dùng khác nhau không bao giờ
// trỏ tới cùng một đối tượng, kể cả khi họ gửi lên cùng một tên file.
func TestKeysAreNamespacedPerUser(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t, 10<<20)

	a, err := s.Upload(ctx, "nguoi-a", storage.UploadSpec{Key: "DSC_0001.NEF", Size: 100})
	if err != nil {
		t.Fatalf("Upload a: %v", err)
	}
	b, err := s.Upload(ctx, "nguoi-b", storage.UploadSpec{Key: "DSC_0001.NEF", Size: 100})
	if err != nil {
		t.Fatalf("Upload b: %v", err)
	}

	if a.Key == b.Key {
		t.Fatalf("hai người dùng cùng khoá đối tượng: %q", a.Key)
	}
	if !strings.HasPrefix(a.Key, "users/nguoi-a/") || !strings.HasPrefix(b.Key, "users/nguoi-b/") {
		t.Errorf("khoá không nằm dưới tiền tố người dùng: %q, %q", a.Key, b.Key)
	}
}

// TestConfirmRejectsForeignKey: khoá do client gửi phải khớp chính xác khoá server đã
// cấp cho đúng ảnh đó — cả của người khác lẫn của ảnh khác của chính mình.
func TestConfirmRejectsForeignKey(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t, 10<<20)

	data := []byte("du lieu rieng tu")
	target, err := s.Upload(ctx, "nan-nhan", storage.UploadSpec{Key: "rieng-tu.NEF", Size: int64(len(data))})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	putTo(t, target.URL, data).Body.Close()

	if _, err := s.Confirm(ctx, "ke-tan-cong", "rieng-tu.NEF", target.Key); !errors.Is(err, storage.ErrKeyMismatch) {
		t.Errorf("chấp nhận khoá của người khác — lỗi = %v", err)
	}
	if _, err := s.Confirm(ctx, "nan-nhan", "anh-khac.NEF", target.Key); !errors.Is(err, storage.ErrKeyMismatch) {
		t.Errorf("chấp nhận khoá của ảnh khác — lỗi = %v", err)
	}
}

// TestDeleteIsRepeatable: lịch dọn có thể đứt ngay sau khi xoá xong, và lần chạy lại
// phải thành công chứ không kẹt mãi ở một object đã biến mất.
func TestDeleteIsRepeatable(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t, 10<<20)

	data := bytes.Repeat([]byte("A"), 4096)
	target, err := s.Upload(ctx, "u1", storage.UploadSpec{Key: "tam.NEF", Size: int64(len(data))})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	putTo(t, target.URL, data).Body.Close()

	for i := 0; i < 2; i++ {
		if err := s.Delete(ctx, "u1", target.Key); err != nil {
			t.Fatalf("Delete lần %d: %v", i+1, err)
		}
	}
	if _, err := s.Confirm(ctx, "u1", "tam.NEF", target.Key); !errors.Is(err, storage.ErrObjectNotFound) {
		t.Errorf("object vẫn còn sau khi xoá — lỗi = %v", err)
	}
}

func TestCapabilities(t *testing.T) {
	s, _ := newTestStore(t, 1<<20)

	for _, c := range []storage.Capability{
		storage.CapServerSideRender, storage.CapEnforcedQuota, storage.CapDurable,
	} {
		if !storage.Has(s, c) {
			t.Errorf("thiếu khả năng %q", c)
		}
	}
}

func TestServerSideOpenPut(t *testing.T) {
	s, _ := newTestStore(t, 1<<20)
	ctx := context.Background()

	key, err := s.Put(ctx, "u1", "s/i/export.jpg", "image/jpeg", []byte("noi dung"))
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if key != "users/u1/s/i/export.jpg" {
		t.Errorf("khoá = %q", key)
	}
	r, err := s.Open(ctx, "u1", key)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	if got, _ := io.ReadAll(r); string(got) != "noi dung" {
		t.Errorf("nội dung = %q", got)
	}

	// Kết xuất dựa vào việc đọc được từng khoảng để không kéo cả file RAW về.
	ranged, ok := r.(interface {
		io.ReaderAt
		io.Seeker
	})
	if !ok {
		t.Fatal("file mở ra phải đọc được từng khoảng")
	}
	if n, err := ranged.Seek(0, io.SeekEnd); n != 8 || err != nil {
		t.Errorf("kích thước = %d, %v", n, err)
	}
	mid := make([]byte, 3)
	if _, err := ranged.ReadAt(mid, 4); err != nil || string(mid) != "dun" {
		t.Errorf("đọc giữa file = %q, %v", mid, err)
	}

	if _, err := s.Open(ctx, "u1", "users/u1/khong-co.jpg"); !errors.Is(err, storage.ErrObjectNotFound) {
		t.Errorf("file không tồn tại: %v, muốn ErrObjectNotFound", err)
	}
	// Khoá của người khác bị ghép vào không gian của người gọi nên không bao giờ mở được.
	if _, err := s.Open(ctx, "u2", key); !errors.Is(err, storage.ErrObjectNotFound) {
		t.Errorf("mở file của người khác: %v, muốn ErrObjectNotFound", err)
	}
}

// Chữ ký ràng buộc host. Server nói chuyện với MinIO qua địa chỉ nội bộ, nhưng URL cấp cho
// điện thoại phải ký đúng tên miền công khai, kể cả khi proxy đứng giữa.
func TestPublicURLSignsPublicHost(t *testing.T) {
	ctx := context.Background()
	internal, usage := newTestStore(t, 10<<20)

	// Đóng vai reverse proxy: giữ nguyên Host như Caddy.
	target, err := url.Parse("http://" + testEndpoint)
	if err != nil {
		t.Fatal(err)
	}
	var hosts []string
	proxy := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = r.In.Host
		hosts = append(hosts, r.In.Host)
	}})
	defer proxy.Close()
	public := strings.Replace(proxy.URL, "127.0.0.1", "localhost", 1)

	s, err := New(Config{
		Endpoint: testEndpoint, AccessKey: testAccess, SecretKey: testSecret,
		Bucket: internal.bucket, PublicURL: public + "/",
	}, func(context.Context, string) (int64, error) { return 10 << 20, nil }, usage)
	if err != nil {
		t.Fatal(err)
	}
	if s.PublicOrigin() != public {
		t.Errorf("PublicOrigin = %q, muốn %q", s.PublicOrigin(), public)
	}
	if len(hosts) != 0 {
		t.Error("server tự gọi địa chỉ công khai lúc khởi tạo")
	}

	data := []byte("anh cua khach")
	up, err := s.Upload(ctx, "u1", storage.UploadSpec{Key: "s/i/preview", Size: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(up.URL, public+"/") {
		t.Fatalf("URL tải lên không trỏ địa chỉ công khai: %s", strings.SplitN(up.URL, "?", 2)[0])
	}
	resp := putTo(t, up.URL, data)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT qua proxy trả %d", resp.StatusCode)
	}
	if size, err := s.Confirm(ctx, "u1", "s/i/preview", up.Key); err != nil || size != int64(len(data)) {
		t.Fatalf("Confirm: %d, %v", size, err)
	}

	down, err := s.Download(ctx, "u1", up.Key)
	if err != nil {
		t.Fatal(err)
	}
	got, err := http.Get(down.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Body.Close()
	if body, _ := io.ReadAll(got.Body); got.StatusCode != http.StatusOK || !bytes.Equal(body, data) {
		t.Errorf("GET qua proxy: %d %q", got.StatusCode, body)
	}
	for _, h := range hosts {
		if "http://"+h != public {
			t.Errorf("proxy nhận Host %q", h)
		}
	}
}

func TestPublicURLRejectsNonOrigins(t *testing.T) {
	for _, u := range []string{"files.example.com", "ftp://files.example.com", "https://", "https://a.example.com/kho", "https://u:p@a.example.com", "https://a.example.com?x=1"} {
		if _, err := New(Config{Endpoint: "127.0.0.1:1", AccessKey: "a", SecretKey: "b", Bucket: "c", PublicURL: u}, nil, nil); err == nil {
			t.Errorf("%q được chấp nhận", u)
		}
	}
}
