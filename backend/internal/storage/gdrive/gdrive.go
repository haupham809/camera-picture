// Package gdrive là provider lưu ảnh vào Google Drive CỦA CHÍNH NGƯỜI DÙNG.
//
// Vì sao provider này quan trọng về mặt kinh doanh chứ không chỉ kỹ thuật: khi
// người dùng lưu vào Drive của họ, ta không bán dung lượng nào cả — họ mua từ
// Google, ta chỉ bán chức năng. Không có giao dịch số nào để Apple thu 15-30%
// hoa hồng. Xem docs/adr/0002-auth-and-storage.md.
//
// RÀNG BUỘC CỨNG: chỉ dùng scope drive.file. Scope rộng hơn (drive.readonly hay
// drive đầy đủ) là restricted scope, kéo theo kiểm định bảo mật CASA tốn tiền và
// phải làm lại mỗi 12 tháng. drive.file chỉ cho phép app thấy file DO CHÍNH NÓ
// tạo — đủ cho mọi thứ ở đây, và không đủ để đọc thư viện ảnh sẵn có của người
// dùng. Nếu có ai đề xuất "cho người dùng duyệt thư mục Drive có sẵn", đó không
// phải tính năng nhỏ.
package gdrive

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/hauph/camera/backend/internal/storage"
)

// ScopeDriveFile là scope DUY NHẤT được phép dùng. Xem chú thích của package.
const ScopeDriveFile = "https://www.googleapis.com/auth/drive.file"

// Endpoint OAuth của Google.
//
// Khai hằng ở đây thay vì import golang.org/x/oauth2/google: gói đó kéo theo
// cloud.google.com/go/compute/metadata (để dò credential trên hạ tầng GCP) —
// cả một cây phụ thuộc chỉ để lấy hai chuỗi cố định.
const (
	googleTokenURL = "https://oauth2.googleapis.com/token"
	googleAuthURL  = "https://accounts.google.com/o/oauth2/auth"
	googleRevoke   = "https://oauth2.googleapis.com/revoke"
)

var (
	ErrNoRefreshToken = fmt.Errorf("%w: chưa có refresh token — người dùng cần liên kết lại Drive", storage.ErrNotLinked)
	ErrDriveAPI       = errors.New("lỗi từ Google Drive API")
	ErrInvalidCode    = errors.New("mã uỷ quyền không hợp lệ hoặc đã dùng")
)

// TokenStore lưu refresh token đã mã hoá và thư mục gốc của từng người dùng.
//
// Bản triển khai thật phải mã hoá refresh token trước khi ghi — xem
// internal/secrets. Refresh token cho quyền đọc ghi Drive của người dùng gần như
// vô thời hạn; lộ cơ sở dữ liệu mà token ở dạng thô là lộ Drive của tất cả người
// dùng đã liên kết, và không thu hồi được bằng cách đổi mật khẩu.
type TokenStore interface {
	RefreshToken(ctx context.Context, userID string) (string, error)
	SaveRefreshToken(ctx context.Context, userID, token string) error
	RootFolderID(ctx context.Context, userID string) (string, error)
	SaveRootFolderID(ctx context.Context, userID, folderID string) error
}

type Config struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string

	// Các endpoint tách ra để test được bằng httptest thay vì gọi Google thật.
	// Rỗng thì dùng endpoint thật.
	TokenURL  string
	APIBase   string
	UploadURL string
	RevokeURL string

	// FolderName là thư mục app tạo trong Drive của người dùng.
	FolderName string
}

func (c Config) tokenURL() string {
	if c.TokenURL != "" {
		return c.TokenURL
	}
	return googleTokenURL
}

func (c Config) apiBase() string {
	if c.APIBase != "" {
		return c.APIBase
	}
	return "https://www.googleapis.com/drive/v3"
}

func (c Config) uploadURL() string {
	if c.UploadURL != "" {
		return c.UploadURL
	}
	return "https://www.googleapis.com/upload/drive/v3/files"
}

func (c Config) revokeURL() string {
	if c.RevokeURL != "" {
		return c.RevokeURL
	}
	return googleRevoke
}

type Store struct {
	cfg    Config
	tokens TokenStore
	http   *http.Client

	// folders nhớ id thư mục đã tạo, khoá theo (thư mục cha, tên).
	//
	// Một buổi chụp đẩy lên hàng trăm file vào CÙNG hai thư mục. Không nhớ lại
	// thì mỗi file tốn thêm bốn lượt gọi Drive chỉ để hỏi đi hỏi lại hai cái tên
	// giống hệt nhau — chậm, và ăn vào hạn mức API.
	folderMu sync.Mutex
	folders  map[string]string
	pathMu   sync.Map // userID -> *sync.Mutex, xem ensurePath

	tokenMu sync.Mutex
	cached  map[string]cachedToken // theo userID, xem token.go
}

func New(cfg Config, tokens TokenStore, httpClient *http.Client) *Store {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.FolderName == "" {
		cfg.FolderName = "hfoto"
	}
	return &Store{cfg: cfg, tokens: tokens, http: httpClient,
		folders: map[string]string{}, cached: map[string]cachedToken{}}
}

func (s *Store) ID() storage.ProviderID { return storage.ProviderGoogleDrive }

// Capabilities: có serverSideRender vì ta giữ refresh token nên đọc được file để
// kết xuất RAW. KHÔNG có enforcedQuota (hạn mức là chuyện giữa người dùng và
// Google) và KHÔNG có durable (người dùng thu hồi quyền hoặc xoá file là mất).
func (s *Store) Capabilities() []storage.Capability {
	return []storage.Capability{storage.CapServerSideRender}
}

func (s *Store) oauthConfig() *oauth2.Config {
	return &oauth2.Config{
		ClientID:     s.cfg.ClientID,
		ClientSecret: s.cfg.ClientSecret,
		RedirectURL:  s.cfg.RedirectURI,
		Scopes:       []string{ScopeDriveFile},
		Endpoint: oauth2.Endpoint{
			AuthURL:   googleAuthURL,
			TokenURL:  s.cfg.tokenURL(),
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}
}

// AuthURL dựng URL để người dùng cấp quyền.
//
// access_type=offline và prompt=consent là BẮT BUỘC để nhận refresh token.
// Không có chúng, Google chỉ trả access token sống một giờ, và sau đó server mất
// khả năng đọc file — nghĩa là mất luôn kết xuất RAW phía máy chủ. Đây là lỗi rất
// hay gặp và chỉ lộ ra sau một giờ, khi mọi thứ đã trông như chạy được.
func (s *Store) AuthURL(state string) string {
	return s.oauthConfig().AuthCodeURL(state,
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "consent"),
	)
}

// Link đổi mã uỷ quyền lấy refresh token và lưu lại.
func (s *Store) Link(ctx context.Context, userID, code string) error {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, s.http)

	tok, err := s.oauthConfig().Exchange(ctx, code)
	if err != nil {
		// invalid_grant là mã sai, hết hạn hoặc dùng lại — lỗi phía người gọi, không
		// phải máy chủ hỏng.
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.ErrorCode == "invalid_grant" {
			return ErrInvalidCode
		}
		return fmt.Errorf("đổi mã uỷ quyền: %w", err)
	}
	if tok.RefreshToken == "" {
		// Google chỉ trả refresh token khi có access_type=offline và người dùng
		// thực sự thấy màn hình đồng ý. Nếu họ đã cấp quyền trước đó và ta không
		// gửi prompt=consent, trường này rỗng — và mọi thứ sẽ chạy đúng đúng một
		// giờ rồi hỏng.
		return fmt.Errorf("%w: Google không trả refresh token, kiểm tra access_type=offline và prompt=consent",
			ErrNoRefreshToken)
	}
	if err := s.tokens.SaveRefreshToken(ctx, userID, tok.RefreshToken); err != nil {
		return err
	}

	folderID, err := s.ensureFolder(ctx, userID, tok.AccessToken)
	if err != nil {
		return err
	}
	return s.tokens.SaveRootFolderID(ctx, userID, folderID)
}

// ensureFolder tạo thư mục của app nếu chưa có.
//
// Với scope drive.file, app chỉ thấy được thứ do chính nó tạo — kể cả thư mục.
// Nên không thể "tìm thư mục có sẵn tên X"; phải tạo và nhớ id.
func (s *Store) ensureFolder(ctx context.Context, userID, accessToken string) (string, error) {
	if id, err := s.tokens.RootFolderID(ctx, userID); err == nil && id != "" {
		return id, nil
	}

	body, _ := json.Marshal(map[string]any{
		"name":     s.cfg.FolderName,
		"mimeType": "application/vnd.google-apps.folder",
	})
	var out struct {
		ID string `json:"id"`
	}
	if err := s.call(ctx, accessToken, http.MethodPost, s.cfg.apiBase()+"/files", body, &out); err != nil {
		return "", err
	}
	return out.ID, nil
}

// ensurePath tạo (hoặc tìm lại) chuỗi thư mục "a/b" dưới thư mục gốc, trả id thư mục
// cuối cùng.
//
// Drive không có khái niệm đường dẫn và CHO PHÉP hai thư mục trùng tên trong cùng thư
// mục cha, nên phải hỏi trước khi tạo. Tuần tự hoá theo người dùng vì cùng lý do: app
// tải nhiều file song song, và hai lượt cùng hỏi rồi cùng tạo sẽ ra hai thư mục.
func (s *Store) ensurePath(ctx context.Context, userID, token, rootID, dir string) (string, error) {
	mu, _ := s.pathMu.LoadOrStore(userID, &sync.Mutex{})
	mu.(*sync.Mutex).Lock()
	defer mu.(*sync.Mutex).Unlock()

	parentID := rootID
	for _, name := range strings.Split(dir, "/") {
		if name == "" {
			continue
		}
		id, err := s.ensureChildFolder(ctx, userID, token, parentID, name)
		if err != nil {
			return "", err
		}
		parentID = id
	}
	return parentID, nil
}

func (s *Store) forgetFolders(userID string) {
	s.folderMu.Lock()
	defer s.folderMu.Unlock()
	for k := range s.folders {
		if strings.HasPrefix(k, userID+"\x00") {
			delete(s.folders, k)
		}
	}
}

func (s *Store) ensureChildFolder(ctx context.Context, userID, token, parentID, name string) (string, error) {
	cacheKey := userID + "\x00" + parentID + "\x00" + name

	s.folderMu.Lock()
	if id, ok := s.folders[cacheKey]; ok {
		s.folderMu.Unlock()
		return id, nil
	}
	s.folderMu.Unlock()

	// Tìm trước. Dấu nháy đơn và gạch chéo ngược trong tên phải escape, nếu không một
	// buổi chụp tên "Mai's wedding" sẽ làm hỏng cú pháp truy vấn của Drive.
	q := fmt.Sprintf(
		"name = '%s' and '%s' in parents and mimeType = 'application/vnd.google-apps.folder' and trashed = false",
		strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(name), parentID)
	u := s.cfg.apiBase() + "/files?fields=files(id)&pageSize=1&q=" + url.QueryEscape(q)

	var found struct {
		Files []struct {
			ID string `json:"id"`
		} `json:"files"`
	}
	if err := s.call(ctx, token, http.MethodGet, u, nil, &found); err != nil {
		return "", err
	}

	id := ""
	if len(found.Files) > 0 {
		id = found.Files[0].ID
	} else {
		body, _ := json.Marshal(map[string]any{
			"name":     name,
			"mimeType": "application/vnd.google-apps.folder",
			"parents":  []string{parentID},
		})
		var out struct {
			ID string `json:"id"`
		}
		if err := s.call(ctx, token, http.MethodPost, s.cfg.apiBase()+"/files", body, &out); err != nil {
			return "", err
		}
		id = out.ID
	}

	s.folderMu.Lock()
	s.folders[cacheKey] = id
	s.folderMu.Unlock()
	return id, nil
}

// Upload tạo phiên tải lên có thể tiếp tục (resumable) và trả URI cho client.
//
// Client PUT bytes THẲNG lên Google. Server không bao giờ chạm vào dữ liệu ảnh —
// cho một NEF 60MB chảy qua handler sẽ giữ goroutine và băng thông suốt thời gian
// tải, và với hàng chục client đang tether cùng lúc thì đó là cách làm sập service.
//
// Chọn resumable thay vì tải một lần: buổi chụp thật hay mất mạng giữa chừng, và
// bắt tải lại từ đầu một file 60MB qua mạng di động là không chấp nhận được.
func (s *Store) Upload(ctx context.Context, userID string, spec storage.UploadSpec) (storage.Target, error) {
	token, err := s.accessToken(ctx, userID)
	if err != nil {
		return storage.Target{}, err
	}
	rootID, err := s.tokens.RootFolderID(ctx, userID)
	if err != nil || rootID == "" {
		return storage.Target{}, fmt.Errorf("%w: chưa có thư mục gốc", storage.ErrNotLinked)
	}

	resp, err := s.openSession(ctx, userID, token, rootID, spec)
	if errors.Is(err, storage.ErrObjectNotFound) {
		// Người dùng xoá thư mục trong Drive nhưng ta vẫn nhớ id cũ. Quên đi rồi tạo
		// lại, nếu không mọi ảnh của buổi chụp đó hỏng cho tới khi server khởi động lại.
		s.forgetFolders(userID)
		resp, err = s.openSession(ctx, userID, token, rootID, spec)
	}
	if errors.Is(err, storage.ErrObjectNotFound) {
		// %v chứ không %w: 404 ở đây là thư mục gốc đã bị xoá khỏi Drive, không phải
		// "không tìm thấy ảnh".
		return storage.Target{}, fmt.Errorf("%w: tạo phiên tải lên: %v", ErrDriveAPI, err)
	}
	if err != nil {
		return storage.Target{}, fmt.Errorf("tạo phiên tải lên: %w", err)
	}
	defer resp.Body.Close()

	sessionURI := resp.Header.Get("Location")
	if sessionURI == "" {
		return storage.Target{}, fmt.Errorf("%w: thiếu header Location cho phiên resumable", ErrDriveAPI)
	}

	return storage.Target{
		Provider: storage.ProviderGoogleDrive,
		URL:      sessionURI,
		Method:   "PUT",
		// Phiên resumable đã mang sẵn quyền trong URI, nên client KHÔNG cần
		// Authorization — và không nên nhận access token nếu không bắt buộc.
		Key:       spec.Key,
		ExpiresAt: time.Now().Add(7 * 24 * time.Hour), // Google giữ phiên một tuần
	}, nil
}

// openSession tạo (nếu cần) thư mục rồi mở một phiên resumable trong đó. Lỗi nil thì
// người gọi phải đóng Body.
func (s *Store) openSession(ctx context.Context, userID, token, rootID string, spec storage.UploadSpec) (*http.Response, error) {
	parentID, err := s.ensurePath(ctx, userID, token, rootID, spec.Folder)
	if err != nil {
		return nil, err
	}
	name := spec.Name
	if name == "" {
		name = safeName(spec.Key)
	}
	meta, _ := json.Marshal(map[string]any{
		"name":    name,
		"parents": []string{parentID},
		// Khoá của ta đi theo file để Confirm chứng minh được fileId client gửi lên
		// đúng là file đã cấp cho ảnh này. Tên file không dùng được: người dùng đổi
		// tên trong Drive lúc nào cũng được.
		"appProperties": map[string]string{keyProperty: spec.Key},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		s.cfg.uploadURL()+"?uploadType=resumable", bytes.NewReader(meta))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	if spec.Size > 0 {
		req.Header.Set("X-Upload-Content-Length", fmt.Sprint(spec.Size))
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDriveAPI, err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		return nil, s.apiError(resp, token)
	}
	return resp, nil
}

// keyProperty là tên appProperty giữ khoá của ta. Drive giới hạn tên + giá trị ở
// 124 byte; "<uuid>/<uuid>/<tier><ext>" vừa đủ, đừng đặt tên dài hơn.
const keyProperty = "cameraKey"

// Confirm xác minh storageKey — ở đây là fileId của Drive — bằng metadata.
//
// Gọi bằng token của chính người dùng, nên fileId của người khác trả 404.
func (s *Store) Confirm(ctx context.Context, userID, key, storageKey string) (int64, error) {
	token, err := s.accessToken(ctx, userID)
	if err != nil {
		return 0, err
	}
	var out struct {
		Size          string            `json:"size"`
		Trashed       bool              `json:"trashed"`
		AppProperties map[string]string `json:"appProperties"`
	}
	u := s.cfg.apiBase() + "/files/" + url.PathEscape(storageKey) + "?fields=size,trashed,appProperties"
	if err := s.call(ctx, token, http.MethodGet, u, nil, &out); err != nil {
		return 0, err
	}
	if out.AppProperties[keyProperty] != key {
		return 0, storage.ErrKeyMismatch
	}
	if out.Trashed {
		// Thường là cả thư mục bị bỏ vào thùng rác; quên id để lần tải lại tạo thư mục mới.
		s.forgetFolders(userID)
		return 0, storage.ErrObjectNotFound
	}
	return parseInt64(out.Size), nil
}

// Download trả URL tải về kèm header Authorization.
//
// Drive KHÔNG có URL ký sẵn như S3, nên client buộc phải gửi access token. Đánh
// đổi được chấp nhận: token sống một giờ, và scope drive.file chỉ mở được đúng
// những file do app này tạo — chính app mobile cũng có thể tự xin quyền tương
// đương qua Google Sign-In. Nhưng đừng ghi Target này ra log.
func (s *Store) Download(ctx context.Context, userID, key string) (storage.Target, error) {
	token, err := s.token(ctx, userID)
	if err != nil {
		return storage.Target{}, err
	}
	// key với Drive là fileId do Google cấp, ghi lại lúc Confirm.
	return storage.Target{
		Provider: storage.ProviderGoogleDrive,
		URL:      s.mediaURL(key),
		Method:   "GET",
		Headers:  map[string]string{"Authorization": "Bearer " + token.access},
		Key:      key,
		// Đã trừ hao để client không bắt đầu một lượt tải bằng token sắp hết hạn.
		ExpiresAt: token.until,
	}, nil
}

func (s *Store) Delete(ctx context.Context, userID, key string) error {
	token, err := s.accessToken(ctx, userID)
	if err != nil {
		return err
	}
	err = s.call(ctx, token, http.MethodDelete,
		s.cfg.apiBase()+"/files/"+url.PathEscape(key), nil, nil)
	if errors.Is(err, storage.ErrObjectNotFound) {
		return nil // người dùng đã tự xoá trong Drive
	}
	return err
}

// Usage đọc hạn mức Drive của người dùng.
//
// Enforced = false: đây là hạn mức của GOOGLE, không phải của ta. Ta chỉ đọc để
// hiển thị. Người dùng hết dung lượng Drive thì upload sẽ hỏng ở phía Google, và
// giao diện cần nói rõ điều đó thay vì báo lỗi chung.
func (s *Store) Usage(ctx context.Context, userID string) (storage.Usage, error) {
	token, err := s.accessToken(ctx, userID)
	if err != nil {
		return storage.Usage{}, err
	}

	var out struct {
		StorageQuota struct {
			Limit string `json:"limit"`
			Usage string `json:"usage"`
		} `json:"storageQuota"`
	}
	u := s.cfg.apiBase() + "/about?fields=storageQuota"
	if err := s.call(ctx, token, http.MethodGet, u, nil, &out); err != nil {
		return storage.Usage{}, err
	}

	return storage.Usage{
		Provider: storage.ProviderGoogleDrive,
		// Google trả số dưới dạng CHUỖI vì chúng vượt quá số nguyên an toàn của
		// JavaScript. Giải mã thẳng vào int64 sẽ lỗi.
		UsedBytes:  parseInt64(out.StorageQuota.Usage),
		LimitBytes: parseInt64(out.StorageQuota.Limit),
		Enforced:   false,
	}, nil
}

func (s *Store) call(ctx context.Context, token, method, u string, body []byte, out any) error {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	}

	resp, err := s.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrDriveAPI, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode/100 != 2 {
		return s.apiError(resp, token)
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (s *Store) apiError(resp *http.Response, token string) error {
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%w: %w", ErrDriveAPI, storage.ErrObjectNotFound)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		// Người dùng gỡ quyền thì Google huỷ luôn access token đang nhớ.
		s.forgetAccess(token)
		return fmt.Errorf("%w: Google từ chối access token", ErrNoRefreshToken)
	case resp.StatusCode == http.StatusForbidden && bytes.Contains(b, []byte("storageQuotaExceeded")):
		return fmt.Errorf("%w: %w", ErrDriveAPI, storage.ErrQuotaExceeded)
	}
	return fmt.Errorf("%w: %d %s", ErrDriveAPI, resp.StatusCode, strings.TrimSpace(string(b)))
}

// safeName lấy phần tên file từ khoá.
//
// Drive dùng id chứ không dùng đường dẫn, nên "thư mục" trong khoá không có ý
// nghĩa gì ở đây — chỉ giữ tên để người dùng nhận ra file khi mở Drive.
func safeName(key string) string {
	if i := strings.LastIndex(key, "/"); i >= 0 && i < len(key)-1 {
		return key[i+1:]
	}
	if key == "" {
		return "untitled"
	}
	return key
}

func parseInt64(s string) int64 {
	var v int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		v = v*10 + int64(c-'0')
	}
	return v
}

var _ storage.Provider = (*Store)(nil)
