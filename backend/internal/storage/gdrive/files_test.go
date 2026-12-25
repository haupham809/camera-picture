package gdrive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/storage"
)

// fileGoogle là Google giả giữ nội dung file thật, cho đường server tự đọc ghi.
type fileGoogle struct {
	srv       *httptest.Server
	refreshes int
	tokenCode int    // khác 0: máy chủ OAuth trả mã này
	tokenErr  string // kèm mã lỗi OAuth này
	revoked   bool   // access token cũ bị từ chối
	full      bool
	files     map[string]string
	keys      map[string]string
	trashed   map[string]bool
	pending   string
}

func newFileGoogle(t *testing.T) (*Store, *memTokens, *fileGoogle) {
	t.Helper()
	g := &fileGoogle{files: map[string]string{}, keys: map[string]string{}, trashed: map[string]bool{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		g.refreshes++
		if g.tokenCode != 0 {
			w.WriteHeader(g.tokenCode)
			_, _ = fmt.Fprintf(w, `{"error":%q}`, g.tokenErr)
			return
		}
		_, _ = fmt.Fprintf(w, `{"access_token":"at-%d","token_type":"Bearer","expires_in":3600}`, g.refreshes)
	})
	authed := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if g.revoked || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer at-") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("GET /drive/files/{id}", authed(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		data, ok := g.files[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("alt") == "media" {
			_, _ = io.WriteString(w, data)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"size": fmt.Sprint(len(data)), "trashed": g.trashed[id],
			"appProperties": map[string]string{keyProperty: g.keys[id]}})
	}))
	mux.HandleFunc("DELETE /drive/files/{id}", authed(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	mux.HandleFunc("POST /upload", authed(func(w http.ResponseWriter, r *http.Request) {
		if g.full {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"errors":[{"reason":"storageQuotaExceeded"}]}}`)
			return
		}
		var meta struct {
			AppProperties map[string]string `json:"appProperties"`
		}
		_ = json.NewDecoder(r.Body).Decode(&meta)
		g.pending = meta.AppProperties[keyProperty]
		w.Header().Set("Location", g.srv.URL+"/phien")
	}))
	mux.HandleFunc("PUT /phien", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		id := fmt.Sprintf("moi-%d", len(g.files))
		g.files[id], g.keys[id] = string(b), g.pending
		_, _ = fmt.Fprintf(w, `{"id":%q}`, id)
	})
	mux.HandleFunc("PATCH /upload/{id}", authed(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		g.files[r.PathValue("id")] = string(b)
		_, _ = fmt.Fprintf(w, `{"id":%q}`, r.PathValue("id"))
	}))
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	tokens := newMemTokens()
	tokens.refresh["u"], tokens.folders["u"] = "r1", "goc"
	return New(Config{TokenURL: g.srv.URL + "/token", APIBase: g.srv.URL + "/drive", UploadURL: g.srv.URL + "/upload"},
		tokens, g.srv.Client()), tokens, g
}

func TestOpenReusesToken(t *testing.T) {
	ctx := context.Background()
	s, tokens, g := newFileGoogle(t)
	g.files["f"] = "anh"
	for range 3 {
		rc, err := s.Open(ctx, "u", "f")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		_ = rc.Close()
		if string(b) != "anh" {
			t.Fatalf("đọc được %q", b)
		}
	}
	if g.refreshes != 1 {
		t.Errorf("làm mới token %d lần, muốn 1", g.refreshes)
	}
	target, err := s.Download(ctx, "u", "f")
	if err != nil || target.Headers["Authorization"] != "Bearer at-1" || time.Until(target.ExpiresAt) > 55*time.Minute ||
		time.Until(target.ExpiresAt) < 40*time.Minute {
		t.Errorf("Download: %v, hạn %v — phải theo hạn thật của token đang nhớ", err, target.ExpiresAt)
	}
	if _, err := s.Open(ctx, "u", "khong-co"); !errors.Is(err, storage.ErrObjectNotFound) || errors.Is(err, storage.ErrNotLinked) {
		t.Errorf("file đã xoá: %v", err)
	}
	if err := s.Delete(ctx, "u", "khong-co"); err != nil {
		t.Errorf("xoá file không còn phải là thành công: %v", err)
	}

	// Liên kết lại sinh refresh token mới: không được dùng tiếp token của lần cũ.
	tokens.refresh["u"] = "r2"
	if _, err := s.Open(ctx, "u", "f"); err != nil || g.refreshes != 2 {
		t.Errorf("sau khi liên kết lại: %v, %d lần làm mới", err, g.refreshes)
	}
}

func TestLinkLossIsNotAnOutage(t *testing.T) {
	ctx := context.Background()
	s, tokens, g := newFileGoogle(t)
	g.files["f"] = "anh"

	// Google trục trặc: không được bảo người dùng liên kết lại.
	g.tokenCode, g.tokenErr = 503, "temporarily_unavailable"
	if _, err := s.Open(ctx, "u", "f"); err == nil || errors.Is(err, storage.ErrNotLinked) {
		t.Errorf("Google lỗi 503: %v", err)
	}

	g.tokenCode, g.tokenErr = 0, ""
	if _, err := s.Open(ctx, "u", "f"); err != nil {
		t.Fatal(err)
	}
	// Quyền bị gỡ khi access token đang được nhớ.
	g.revoked, g.tokenCode, g.tokenErr = true, 400, "invalid_grant"
	before := g.refreshes
	for i := range 5 {
		if _, err := s.Open(ctx, "u", "f"); !errors.Is(err, storage.ErrNotLinked) || !errors.Is(err, ErrNoRefreshToken) ||
			errors.Is(err, storage.ErrObjectNotFound) {
			t.Errorf("lần %d: %v, muốn ErrNotLinked", i, err)
		}
	}
	if n := g.refreshes - before; n != 1 {
		t.Errorf("hỏi Google %d lần về một quyền đã mất, muốn 1", n)
	}

	g.revoked, g.tokenCode, tokens.refresh["u"] = false, 0, "r2"
	if _, err := s.Open(ctx, "u", "f"); err != nil {
		t.Errorf("liên kết lại phải dùng được ngay: %v", err)
	}
}

func TestPutFileReplacesOwnCopy(t *testing.T) {
	ctx := context.Background()
	s, _, g := newFileGoogle(t)
	spec := storage.UploadSpec{Key: "s/i/export.jpg", Name: "a (export).jpg"}
	put := func(replace, data string) string {
		t.Helper()
		id, err := s.PutFile(ctx, "u", spec, replace, "image/jpeg", []byte(data))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := put("", "v1")
	if again := put(first, "v2"); again != first || g.files[first] != "v2" || len(g.files) != 1 {
		t.Errorf("xuất lại: %q %v, muốn ghi đè đúng file cũ", again, g.files)
	}
	// File của ảnh khác, đã vào thùng rác, hoặc đã xoá hẳn: tạo mới, không đụng vào nó.
	g.files["khac"], g.keys["khac"] = "nguyen", "s/khac/export.jpg"
	if id := put("khac", "v3"); id == "khac" || g.files["khac"] != "nguyen" {
		t.Error("đã ghi đè file không phải của ảnh này")
	}
	g.trashed[first] = true
	if id := put(first, "v4"); id == first {
		t.Error("ghi vào file trong thùng rác")
	}
	if id := put("mat-roi", "v5"); g.files[id] != "v5" {
		t.Error("bản cũ đã xoá thì phải tạo file mới")
	}

	g.full = true
	if _, err := s.PutFile(ctx, "u", spec, "", "image/jpeg", []byte("x")); !errors.Is(err, storage.ErrQuotaExceeded) {
		t.Errorf("Drive đầy: %v", err)
	}
	// URI của phiên tải lên là quyền ghi, không được lọt vào lỗi (và vào log).
	if _, err := s.sendFile(ctx, "", "PUT", "http://127.0.0.1:1/phien-bi-mat", "", []byte("x")); err == nil ||
		strings.Contains(err.Error(), "phien-bi-mat") {
		t.Errorf("lỗi lộ URI: %v", err)
	}
}
