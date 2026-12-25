package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/hauph/camera/backend/internal/storage"
)

// Test chạy với một Google giả dựng bằng httptest. Mục tiêu không phải là kiểm
// tra Google hoạt động đúng, mà là kiểm tra CÁCH TA GỌI nó: đúng scope, đúng
// tham số để nhận refresh token, và xử lý đúng các dạng dữ liệu lạ mà Google trả
// về (số dưới dạng chuỗi, thiếu refresh token).

type memTokens struct {
	mu      sync.Mutex
	refresh map[string]string
	folders map[string]string
}

func newMemTokens() *memTokens {
	return &memTokens{refresh: map[string]string{}, folders: map[string]string{}}
}

func (m *memTokens) RefreshToken(_ context.Context, userID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.refresh[userID]
	if !ok {
		return "", ErrNoRefreshToken
	}
	return t, nil
}

func (m *memTokens) SaveRefreshToken(_ context.Context, userID, token string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.refresh[userID] = token
	return nil
}

func (m *memTokens) RootFolderID(_ context.Context, userID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.folders[userID], nil
}

func (m *memTokens) SaveRootFolderID(_ context.Context, userID, folderID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.folders[userID] = folderID
	return nil
}

// fakeGoogle ghi lại request để test khẳng định được ta gọi ĐÚNG cách.
type fakeGoogle struct {
	srv *httptest.Server

	mu             sync.Mutex
	tokenParams    url.Values
	withRefresh    bool
	lastUploadMeta map[string]any
	uploadAuth     string

	folderSeq        int
	createdFolders   []map[string]any
	searches         []string
	existingFolderID string
	deletedParent    string // tải vào thư mục này trả 404
}

func newFakeGoogle(t *testing.T, withRefresh bool) *fakeGoogle {
	t.Helper()
	g := &fakeGoogle{withRefresh: withRefresh}

	mux := http.NewServeMux()

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		g.mu.Lock()
		g.tokenParams = r.Form
		g.mu.Unlock()
		if r.Form.Get("code") == "ma-sai" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}

		body := map[string]any{
			"access_token": "access-token-gia",
			"token_type":   "Bearer",
			"expires_in":   3600,
		}
		if g.withRefresh {
			body["refresh_token"] = "refresh-token-gia"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})

	// Tạo thư mục. Ghi lại từng lần để test khẳng định được CÂY thư mục, không
	// chỉ khẳng định "có gọi API".
	mux.HandleFunc("POST /drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		var meta map[string]any
		_ = json.NewDecoder(r.Body).Decode(&meta)

		g.mu.Lock()
		g.folderSeq++
		id := fmt.Sprintf("folder-%d", g.folderSeq)
		g.createdFolders = append(g.createdFolders, meta)
		g.mu.Unlock()

		_ = json.NewEncoder(w).Encode(map[string]string{"id": id})
	})

	// Tìm thư mục con. Trả rỗng để bên gọi phải tạo — trừ khi test đã khai sẵn
	// một thư mục có thật, dùng cho trường hợp "chạy lại lần hai".
	mux.HandleFunc("GET /drive/v3/files", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		g.mu.Lock()
		g.searches = append(g.searches, q)
		existing := g.existingFolderID
		g.mu.Unlock()

		out := map[string]any{"files": []any{}}
		if existing != "" {
			out = map[string]any{"files": []any{map[string]string{"id": existing}}}
		}
		_ = json.NewEncoder(w).Encode(out)
	})

	mux.HandleFunc("DELETE /drive/v3/files/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("GET /drive/v3/files/{id}", func(w http.ResponseWriter, r *http.Request) {
		meta := map[string]any{"size": "4096", "appProperties": map[string]string{"cameraKey": "s1/i1/original.nef"}}
		switch r.PathValue("id") {
		case "file-abc":
		case "trong-thung-rac":
			meta["trashed"] = true
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(meta)
	})

	mux.HandleFunc("GET /drive/v3/about", func(w http.ResponseWriter, _ *http.Request) {
		// Google trả số dưới dạng CHUỖI vì chúng vượt quá số nguyên an toàn của
		// JavaScript. Đây chính là cái bẫy mà parseInt64 tồn tại để xử lý.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"storageQuota": map[string]string{
				"limit": "16106127360",
				"usage": "1073741824",
			},
		})
	})

	mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
		var meta map[string]any
		_ = json.NewDecoder(r.Body).Decode(&meta)
		g.mu.Lock()
		g.lastUploadMeta = meta
		g.uploadAuth = r.Header.Get("Authorization")
		gone := g.deletedParent != "" && meta["parents"].([]any)[0] == g.deletedParent
		g.mu.Unlock()
		if gone {
			w.WriteHeader(http.StatusNotFound)
			return
		}

		w.Header().Set("Location", "https://upload.example/session/abc123")
		w.WriteHeader(http.StatusOK)
	})

	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

func newTestStore(t *testing.T, withRefresh bool) (*Store, *memTokens, *fakeGoogle) {
	t.Helper()
	g := newFakeGoogle(t, withRefresh)
	tokens := newMemTokens()
	s := New(Config{
		ClientID: "client-id", ClientSecret: "secret", RedirectURI: "app://cb",
		TokenURL:  g.srv.URL + "/token",
		APIBase:   g.srv.URL + "/drive/v3",
		UploadURL: g.srv.URL + "/upload",
	}, tokens, g.srv.Client())
	return s, tokens, g
}

// TestOnlyDriveFileScope: scope là ràng buộc kiến trúc cứng. drive.readonly hay
// drive đầy đủ là restricted scope, kéo theo kiểm định CASA tốn tiền và phải làm
// lại mỗi 12 tháng. Test này canh chừng việc ai đó "mở rộng một chút cho tiện".
func TestOnlyDriveFileScope(t *testing.T) {
	s, _, _ := newTestStore(t, true)

	authURL := s.AuthURL("state-123")
	u, err := url.Parse(authURL)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	scopes := strings.Fields(u.Query().Get("scope"))

	if len(scopes) != 1 || scopes[0] != ScopeDriveFile {
		t.Fatalf("scope = %v, chỉ được phép [%s] — scope rộng hơn kéo theo kiểm định CASA",
			scopes, ScopeDriveFile)
	}
}

// TestAuthURLRequestsOfflineAccess: thiếu access_type=offline hoặc prompt=consent
// thì Google chỉ trả access token sống một giờ. Mọi thứ trông như chạy được, rồi
// một giờ sau server mất khả năng đọc file và kết xuất RAW phía máy chủ chết.
func TestAuthURLRequestsOfflineAccess(t *testing.T) {
	s, _, _ := newTestStore(t, true)

	u, err := url.Parse(s.AuthURL("state-123"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	q := u.Query()
	if q.Get("access_type") != "offline" {
		t.Errorf("access_type = %q, muốn offline", q.Get("access_type"))
	}
	if q.Get("prompt") != "consent" {
		t.Errorf("prompt = %q, muốn consent", q.Get("prompt"))
	}
	if q.Get("state") != "state-123" {
		t.Errorf("state = %q — thiếu state là mở đường cho CSRF ở luồng OAuth", q.Get("state"))
	}
}

func TestLinkStoresRefreshTokenAndFolder(t *testing.T) {
	ctx := context.Background()
	s, tokens, _ := newTestStore(t, true)

	if err := s.Link(ctx, "u1", "ma-uy-quyen"); err != nil {
		t.Fatalf("Link: %v", err)
	}
	if got, _ := tokens.RefreshToken(ctx, "u1"); got != "refresh-token-gia" {
		t.Errorf("refresh token = %q", got)
	}
	// Chỉ cần CÓ thư mục gốc; id cụ thể là chuyện của Google, và ghim nó vào test
	// nghĩa là mỗi lần đổi bản giả lại phải sửa test mà không được gì.
	if got, _ := tokens.RootFolderID(ctx, "u1"); got == "" {
		t.Error("Link không lưu lại thư mục gốc")
	}
}

// TestLinkFailsLoudlyWithoutRefreshToken: Google im lặng bỏ qua refresh_token khi
// người dùng đã cấp quyền trước đó và ta không gửi prompt=consent. Nếu ta cũng im
// lặng chấp nhận, liên kết trông như thành công và hỏng sau đúng một giờ — kiểu
// lỗi tốn nhiều giờ để truy vết vì triệu chứng cách xa nguyên nhân.
func TestLinkFailsLoudlyWithoutRefreshToken(t *testing.T) {
	ctx := context.Background()
	s, tokens, _ := newTestStore(t, false)

	err := s.Link(ctx, "u1", "ma-uy-quyen")
	if !errors.Is(err, ErrNoRefreshToken) {
		t.Fatalf("lỗi = %v, muốn ErrNoRefreshToken", err)
	}
	if got, _ := tokens.RefreshToken(ctx, "u1"); got != "" {
		t.Error("đã lưu liên kết dù không có refresh token")
	}
}

func TestUploadReturnsResumableSession(t *testing.T) {
	ctx := context.Background()
	s, tokens, g := newTestStore(t, true)

	if err := s.Link(ctx, "u1", "ma"); err != nil {
		t.Fatalf("Link: %v", err)
	}

	target, err := s.Upload(ctx, "u1", storage.UploadSpec{Key: "sessions/s1/DSC_0001.NEF", Size: 60 << 20})
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if target.URL != "https://upload.example/session/abc123" {
		t.Errorf("URL = %q, muốn URI phiên resumable", target.URL)
	}
	if target.Provider != storage.ProviderGoogleDrive {
		t.Errorf("Provider = %q", target.Provider)
	}

	// URI phiên đã mang sẵn quyền, nên KHÔNG được kèm access token cho client.
	if _, ok := target.Headers["Authorization"]; ok {
		t.Error("Target upload kèm Authorization — thừa và làm lộ token không cần thiết")
	}

	g.mu.Lock()
	meta, auth := g.lastUploadMeta, g.uploadAuth
	g.mu.Unlock()

	if !strings.HasPrefix(auth, "Bearer ") {
		t.Errorf("request tạo phiên thiếu Authorization: %q", auth)
	}
	// Drive dùng id chứ không dùng đường dẫn, nên tên file chỉ còn đoạn cuối của khoá.
	if meta["name"] != "DSC_0001.NEF" {
		t.Errorf("tên file = %v, muốn DSC_0001.NEF", meta["name"])
	}
	rootID, _ := tokens.RootFolderID(ctx, "u1")
	parents, _ := meta["parents"].([]any)
	if len(parents) != 1 {
		t.Fatalf("parents = %v, muốn đúng một thư mục cha", parents)
	}
	// Không khai Folder thì file nằm ngay trong thư mục gốc của app.
	if parents[0] != rootID {
		t.Errorf("thư mục cha = %v, muốn thư mục gốc %q", parents[0], rootID)
	}
}

// TestConfirmChecksFileBelongsToImage: fileId do client gửi, nên phải chứng minh nó
// đúng là file đã cấp cho ảnh này chứ không phải một file bất kỳ app từng tạo.
func TestConfirmChecksFileBelongsToImage(t *testing.T) {
	ctx := context.Background()
	s, _, g := newTestStore(t, true)
	if err := s.Link(ctx, "u1", "ma"); err != nil {
		t.Fatalf("Link: %v", err)
	}

	if _, err := s.Upload(ctx, "u1", storage.UploadSpec{
		Key: "s1/i1/original.nef", Size: 4096, Name: "DSC_0001.NEF",
	}); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	g.mu.Lock()
	meta := g.lastUploadMeta
	g.mu.Unlock()
	if props, _ := meta["appProperties"].(map[string]any); props["cameraKey"] != "s1/i1/original.nef" {
		t.Errorf("file không mang khoá của ảnh: %v", meta)
	}
	if meta["name"] != "DSC_0001.NEF" {
		t.Errorf("tên = %v — trong Drive người dùng phải nhận ra được file", meta["name"])
	}

	size, err := s.Confirm(ctx, "u1", "s1/i1/original.nef", "file-abc")
	if err != nil || size != 4096 {
		t.Errorf("Confirm = %d, %v; muốn 4096", size, err)
	}
	for _, tc := range []struct {
		key, id string
		want    error
	}{
		{"s1/i2/original.nef", "file-abc", storage.ErrKeyMismatch},
		{"s1/i1/original.nef", "trong-thung-rac", storage.ErrObjectNotFound},
		{"s1/i1/original.nef", "khong-co", storage.ErrObjectNotFound},
	} {
		if _, err := s.Confirm(ctx, "u1", tc.key, tc.id); !errors.Is(err, tc.want) {
			t.Errorf("Confirm(%s, %s) = %v, muốn %v", tc.key, tc.id, err, tc.want)
		}
	}
}

func TestLinkWithBadCode(t *testing.T) {
	s, _, _ := newTestStore(t, true)
	if err := s.Link(context.Background(), "u1", "ma-sai"); !errors.Is(err, ErrInvalidCode) {
		t.Errorf("lỗi = %v, muốn ErrInvalidCode", err)
	}
}

func TestUploadWithoutLinkFails(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t, true)

	if _, err := s.Upload(ctx, "chua-lien-ket", storage.UploadSpec{Key: "a.NEF", Size: 100}); err == nil {
		t.Fatal("cho phép upload khi chưa liên kết Drive")
	}
}

func TestDownloadCarriesAuthorization(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t, true)
	if err := s.Link(ctx, "u1", "ma"); err != nil {
		t.Fatalf("Link: %v", err)
	}

	target, err := s.Download(ctx, "u1", "file-abc")
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	// Drive không có URL ký sẵn như S3 — không có header thì client không tải
	// được gì. Đây là lý do Provider.Download trả Target chứ không trả string.
	if !strings.HasPrefix(target.Headers["Authorization"], "Bearer ") {
		t.Errorf("thiếu header Authorization: %v", target.Headers)
	}
	if !strings.Contains(target.URL, "alt=media") {
		t.Errorf("URL thiếu alt=media nên sẽ trả metadata thay vì nội dung: %q", target.URL)
	}
	// Token KHÔNG được nằm trong URL: URL bị ghi vào log truy cập, lịch sử trình
	// duyệt và header Referer.
	if strings.Contains(target.URL, "access-token-gia") {
		t.Error("access token nằm trong URL")
	}
}

// TestUsageParsesStringNumbers: Google trả hạn mức dưới dạng CHUỖI vì chúng vượt
// quá số nguyên an toàn của JavaScript. Giải mã thẳng vào int64 sẽ lỗi và toàn bộ
// màn hình dung lượng hỏng.
func TestUsageParsesStringNumbers(t *testing.T) {
	ctx := context.Background()
	s, _, _ := newTestStore(t, true)
	if err := s.Link(ctx, "u1", "ma"); err != nil {
		t.Fatalf("Link: %v", err)
	}

	u, err := s.Usage(ctx, "u1")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if u.LimitBytes != 16106127360 {
		t.Errorf("LimitBytes = %d, muốn 16106127360", u.LimitBytes)
	}
	if u.UsedBytes != 1073741824 {
		t.Errorf("UsedBytes = %d, muốn 1073741824", u.UsedBytes)
	}
	// Enforced = false vì đây là hạn mức của GOOGLE, ta chỉ đọc để hiển thị.
	if u.Enforced {
		t.Error("Enforced = true — ta không cưỡng chế được hạn mức Drive")
	}
}

// TestCapabilitiesReflectReality: Drive kết xuất phía máy chủ được (ta giữ refresh
// token), nhưng KHÔNG bền và KHÔNG cưỡng chế hạn mức được. Khai sai ở đây khiến
// giao diện hứa với người dùng những thứ không có.
func TestCapabilitiesReflectReality(t *testing.T) {
	s, _, _ := newTestStore(t, true)

	if !storage.Has(s, storage.CapServerSideRender) {
		t.Error("thiếu CapServerSideRender")
	}
	if storage.Has(s, storage.CapEnforcedQuota) {
		t.Error("khai CapEnforcedQuota — hạn mức Drive là của Google, không phải của ta")
	}
	if storage.Has(s, storage.CapDurable) {
		t.Error("khai CapDurable — người dùng thu hồi quyền hoặc xoá file là mất dữ liệu")
	}
}

func TestRevokedAccessSurfacesClearly(t *testing.T) {
	ctx := context.Background()
	s, tokens, _ := newTestStore(t, true)

	// Chưa từng liên kết.
	if _, err := s.Download(ctx, "u1", "file-abc"); !errors.Is(err, ErrNoRefreshToken) {
		t.Errorf("lỗi = %v, muốn ErrNoRefreshToken", err)
	}

	// Đã liên kết rồi bị thu hồi (token rỗng).
	_ = tokens.SaveRefreshToken(ctx, "u2", "")
	if _, err := s.Download(ctx, "u2", "file-abc"); !errors.Is(err, ErrNoRefreshToken) {
		t.Errorf("lỗi = %v, muốn ErrNoRefreshToken", err)
	}
}

// TestUploadCreatesDatedFolderTree: Drive phải có thư mục thật cho từng cấp của Folder.
//
// Với S3 dấu gạch chéo chỉ là quy ước hiển thị nên không ai để ý; với Drive,
// bỏ qua bước này khiến cả buổi chụp đổ dồn vào một thư mục phẳng — và người
// dùng mở Drive lên không tìm nổi ảnh của mình giữa hàng nghìn file.
func TestUploadCreatesDatedFolderTree(t *testing.T) {
	s, tokens, g := newTestStore(t, true)
	if err := s.Link(context.Background(), "u1", "code"); err != nil {
		t.Fatalf("Link: %v", err)
	}
	rootID, _ := tokens.RootFolderID(context.Background(), "u1")

	spec := storage.UploadSpec{Key: "s1/i1/original.nef", Name: "DSC_4001.NEF", Folder: "2026-08-30 Minh & Lan/goc", Size: 1024}
	if _, err := s.Upload(context.Background(), "u1", spec); err != nil {
		t.Fatalf("Upload: %v", err)
	}

	g.mu.Lock()
	created := append([]map[string]any(nil), g.createdFolders...)
	meta := g.lastUploadMeta
	g.mu.Unlock()

	// Thư mục đầu tiên là thư mục gốc do Link tạo; hai cái tiếp theo là của khoá.
	if len(created) != 3 {
		t.Fatalf("tạo %d thư mục, mong đợi 3 (gốc + ngày + goc): %v", len(created), created)
	}
	if created[1]["name"] != "2026-08-30 Minh & Lan" {
		t.Errorf("thư mục cha: %v", created[1]["name"])
	}
	if created[2]["name"] != "goc" {
		t.Errorf("thư mục con: %v", created[2]["name"])
	}

	// Cây phải NỐI vào nhau, không phải ba thư mục rời nằm cạnh gốc.
	if parents := created[1]["parents"].([]any); parents[0] != rootID {
		t.Errorf("thư mục ngày không nằm trong thư mục gốc: %v", parents)
	}
	if parents := created[2]["parents"].([]any); parents[0] != "folder-2" {
		t.Errorf("thư mục con không nằm trong thư mục ngày: %v", parents)
	}

	// File nằm trong thư mục cuối, và tên file KHÔNG còn phần đường dẫn.
	if meta["name"] != "DSC_4001.NEF" {
		t.Errorf("tên file: %v", meta["name"])
	}
	if parents := meta["parents"].([]any); parents[0] != "folder-3" {
		t.Errorf("file không nằm trong thư mục con: %v", parents)
	}
}

// TestUploadReusesFolders: một buổi chụp đẩy lên hàng trăm file vào cùng hai
// thư mục. Hỏi lại Drive cho từng file là bốn lượt gọi thừa mỗi ảnh.
func TestUploadReusesFolders(t *testing.T) {
	s, _, g := newTestStore(t, true)
	if err := s.Link(context.Background(), "u1", "code"); err != nil {
		t.Fatalf("Link: %v", err)
	}

	for _, name := range []string{"DSC_4001.NEF", "DSC_4002.NEF", "DSC_4003.NEF"} {
		if _, err := s.Upload(context.Background(), "u1", storage.UploadSpec{Key: "k", Name: name, Folder: "2026-08-30/goc", Size: 10}); err != nil {
			t.Fatalf("Upload %s: %v", name, err)
		}
	}

	g.mu.Lock()
	created := len(g.createdFolders)
	searches := len(g.searches)
	g.mu.Unlock()

	if created != 3 {
		t.Errorf("tạo %d thư mục cho 3 file, mong đợi 3 (gốc + hai cấp)", created)
	}
	if searches != 2 {
		t.Errorf("hỏi Drive %d lần, mong đợi 2 — lần sau phải lấy từ bộ nhớ", searches)
	}
}

// TestUploadFindsExistingFolder: Drive CHO PHÉP hai thư mục trùng tên trong cùng
// thư mục cha. Không hỏi trước khi tạo thì mỗi lần chạy lại đẻ thêm một bản sao,
// và ảnh của cùng một buổi chụp nằm rải ở nhiều thư mục cùng tên.
func TestUploadFindsExistingFolder(t *testing.T) {
	s, _, g := newTestStore(t, true)
	if err := s.Link(context.Background(), "u1", "code"); err != nil {
		t.Fatalf("Link: %v", err)
	}

	g.mu.Lock()
	g.existingFolderID = "thu-muc-co-san"
	before := len(g.createdFolders)
	g.mu.Unlock()

	if _, err := s.Upload(context.Background(), "u1", storage.UploadSpec{Key: "k", Name: "DSC_4001.NEF", Folder: "2026-08-30/goc", Size: 10}); err != nil {
		t.Fatalf("Upload: %v", err)
	}

	g.mu.Lock()
	created := len(g.createdFolders) - before
	meta := g.lastUploadMeta
	g.mu.Unlock()

	if created != 0 {
		t.Errorf("tạo thêm %d thư mục dù đã có sẵn", created)
	}
	if parents := meta["parents"].([]any); parents[0] != "thu-muc-co-san" {
		t.Errorf("file không vào thư mục có sẵn: %v", parents)
	}
}

// TestUploadRecreatesDeletedFolder: người dùng xoá thư mục buổi chụp trong Drive lúc
// server còn nhớ id cũ. Lần tải tiếp theo phải tạo lại chứ không hỏng mãi.
func TestUploadRecreatesDeletedFolder(t *testing.T) {
	ctx := context.Background()
	s, _, g := newTestStore(t, true)
	if err := s.Link(ctx, "u1", "code"); err != nil {
		t.Fatal(err)
	}
	spec := storage.UploadSpec{Key: "k", Name: "a.NEF", Folder: "2026-08-30/goc", Size: 10}
	if _, err := s.Upload(ctx, "u1", spec); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	g.deletedParent = "folder-3"
	g.mu.Unlock()
	if _, err := s.Upload(ctx, "u1", spec); err != nil {
		t.Fatalf("thư mục bị xoá thì không tải được nữa: %v", err)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if p := g.lastUploadMeta["parents"].([]any)[0]; p != "folder-5" {
		t.Errorf("file vào thư mục %v, muốn thư mục vừa tạo lại", p)
	}
}

// TestConcurrentUploadsShareFolder: app tải nhiều file cùng lúc ngay từ đầu buổi chụp.
func TestConcurrentUploadsShareFolder(t *testing.T) {
	ctx := context.Background()
	s, _, g := newTestStore(t, true)
	if err := s.Link(ctx, "u1", "code"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.Upload(ctx, "u1", storage.UploadSpec{Key: "k", Folder: "2026-08-30 Mai's/goc"}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.createdFolders) != 3 {
		t.Errorf("tạo %d thư mục, muốn 3 (gốc + hai cấp)", len(g.createdFolders))
	}
	if !strings.Contains(g.searches[0], `Mai\'s`) {
		t.Errorf("dấu nháy chưa được escape: %s", g.searches[0])
	}
}
