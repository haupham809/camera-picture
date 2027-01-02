package gallery

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/hauph/camera/backend/internal/clientip"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
	"github.com/hauph/camera/backend/internal/notify"
	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	defaultExpiryDays = 30
	maxExpiryDays     = 365

	maxTitleRunes   = 120
	maxAuthorRunes  = 60
	maxCommentRunes = 1000

	// Mật khẩu album do người đọc cho nhau nghe nên ngắn hơn mật khẩu tài khoản
	// (12), nhưng 8 là sàn: với trần maxPasswordTriesShare, dò hết 8 chữ số mất hàng
	// chục năm, còn 4 chữ số thì chỉ mất vài ngày.
	minPasswordRunes = 8
	// bcrypt bỏ qua (hoặc từ chối) phần sau byte 72.
	maxPasswordBytes = 72

	// Cùng mức với internal/auth.
	bcryptCost = 12

	// viewerSessionTTL đủ cho một buổi ngồi chọn ảnh, không đủ để quên trên máy lạ.
	viewerSessionTTL = 4 * time.Hour

	maxActiveShares       = 50
	maxCommentsPerShare   = 2000
	maxFavouritesPerShare = 50000

	hitWindow = 15 * time.Minute
	// Hai trần cho mật khẩu: theo địa chỉ để một người không khoá cả nhà, và theo
	// link để đổi địa chỉ IP liên tục cũng không dò tiếp được.
	maxPasswordTriesClient = 10
	maxPasswordTriesShare  = 50
	maxCommentsClient      = 30
	maxFavouritesClient    = 1200

	defaultPageSize = 60
	maxPageSize     = 200

	// Trần tổng byte logo lưu cho một tài khoản. Cùng mức với PNG chuẩn hoá lớn
	// nhất vì mỗi người chỉ giữ một logo.
	maxLogoStoredBytes = watermark.MaxLogoPNG
)

// rateError mang thời điểm được thử lại để trả Retry-After.
type rateError struct{ retryAfter time.Duration }

func (rateError) Error() string { return "thử quá nhiều lần" }

type service struct {
	repo Repo
	now  func() time.Time
	cost int
	// canRender: có Deps.Render.
	canRender bool
	// canDownload: có Deps.Open.
	canDownload bool
	// receiptKey rỗng là tắt biên nhận giao ảnh: không bịa chữ ký.
	receiptKey     []byte
	receiptOldKeys [][]byte
	// notify là thông báo đơn ảnh qua email; nil là tắt im lặng.
	notify *notify.Notifier
}

type createInput struct {
	Title         string
	ExpiresInDays *int
	Password      string
	MinRating     int
	FlaggedOnly   bool
	ShowFilenames bool
	Graded        bool
	Watermark     string
	AllowDownload bool
	WatermarkLogo *watermarkLogoRequest
	Selection     *selectionRequest
	Live          bool
	Receipt       bool
	Orders        bool
}

// watermarkLogoRequest là tuỳ chọn đóng logo khi tạo link. Trường con để con trỏ
// để phân biệt bỏ trống (dùng mặc định) với gửi số 0 (sai khoảng, bị từ chối).
type watermarkLogoRequest struct {
	Position string   `json:"position"`
	Scale    *float64 `json:"scale"`
	Opacity  *float64 `json:"opacity"`
}

// createShare trả kèm token thô. Đây là lần DUY NHẤT nó tồn tại phía server.
func (s *service) createShare(ctx context.Context, ownerID, sessionID string, in createInput) (Share, string, error) {
	if !validID(sessionID) {
		return Share{}, "", ErrNotFound
	}
	title, err := cleanText("tiêu đề", in.Title, maxTitleRunes, false)
	if err != nil {
		return Share{}, "", err
	}
	days := defaultExpiryDays
	if in.ExpiresInDays != nil {
		days = *in.ExpiresInDays
	}
	if days < 1 || days > maxExpiryDays {
		return Share{}, "", fmt.Errorf("%w: expiresInDays phải trong khoảng 1..%d", ErrInvalid, maxExpiryDays)
	}
	if in.MinRating < 0 || in.MinRating > 5 {
		return Share{}, "", fmt.Errorf("%w: minRating phải trong khoảng 0..5", ErrInvalid)
	}

	mark, err := watermark.Clean(in.Watermark)
	if err != nil {
		return Share{}, "", fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	// Từ chối thay vì lờ đi: chủ album tưởng ảnh đã đóng dấu là hậu quả nặng nhất.
	if (in.Graded || mark != "") && !s.canRender {
		return Share{}, "", fmt.Errorf("%w: máy chủ này không áp màu và đóng dấu cho album được", ErrInvalid)
	}
	var logo *ShareLogo
	if in.WatermarkLogo != nil {
		if !s.canRender {
			return Share{}, "", fmt.Errorf("%w: máy chủ này không áp màu và đóng dấu cho album được", ErrInvalid)
		}
		cfg, err := watermark.CleanLogoConfig(in.WatermarkLogo.Position, in.WatermarkLogo.Scale, in.WatermarkLogo.Opacity)
		if err != nil {
			return Share{}, "", fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		cur, err := s.repo.WatermarkLogo(ctx, ownerID)
		if errors.Is(err, ErrNotFound) {
			return Share{}, "", fmt.Errorf("%w: bạn chưa tải logo studio lên — hãy tải logo trước khi đóng lên ảnh", ErrInvalid)
		}
		if err != nil {
			return Share{}, "", err
		}
		// Chụp logo hiện tại vào link: đổi hay xoá logo sau này không đổi ảnh khách
		// đang xem ở link cũ.
		logo = &ShareLogo{
			Position: cfg.Position, Scale: cfg.Scale, Opacity: cfg.Opacity,
			SHA256: cur.SHA256, PNG: cur.PNG,
		}
	}

	if in.AllowDownload && !s.canDownload {
		return Share{}, "", fmt.Errorf("%w: máy chủ này không cho khách tải ảnh được", ErrInvalid)
	}

	selection, selectionLimit, err := in.Selection.clean()
	if err != nil {
		return Share{}, "", err
	}
	if in.Receipt && !s.hasReceiptKey() {
		return Share{}, "", fmt.Errorf("%w: máy chủ chưa cấu hình khoá biên nhận giao ảnh", ErrInvalid)
	}
	if in.Orders {
		// Chỉ bật được khi studio đã có bảng giá + tài khoản nhận tiền; nếu không
		// khách mở link sẽ thấy nút đặt nhưng không gửi được.
		st, err := s.repo.OrderSettings(ctx, ownerID)
		if errors.Is(err, ErrNotFound) || (err == nil && !st.Enabled) {
			return Share{}, "", fmt.Errorf("%w: hãy bật nhận đặt ảnh và nhập bảng giá, thông tin chuyển khoản trong Cài đặt trước", ErrInvalid)
		}
		if err != nil {
			return Share{}, "", err
		}
	}

	var pwHash []byte
	if in.Password != "" {
		if utf8.RuneCountInString(in.Password) < minPasswordRunes {
			return Share{}, "", fmt.Errorf("%w: mật khẩu cần ít nhất %d ký tự", ErrInvalid, minPasswordRunes)
		}
		if len(in.Password) > maxPasswordBytes {
			return Share{}, "", fmt.Errorf("%w: mật khẩu quá dài", ErrInvalid)
		}
		if pwHash, err = bcrypt.GenerateFromPassword([]byte(in.Password), s.cost); err != nil {
			return Share{}, "", fmt.Errorf("băm mật khẩu: %w", err)
		}
	}

	token, err := newToken()
	if err != nil {
		return Share{}, "", err
	}
	now := s.clock()
	sh := Share{
		ID: ids.New(), SessionID: sessionID, OwnerID: ownerID, Title: title,
		TokenHash: hashToken(token), PasswordHash: pwHash,
		MinRating: in.MinRating, FlaggedOnly: in.FlaggedOnly, ShowFilenames: in.ShowFilenames,
		Graded: in.Graded, Watermark: mark, Logo: logo, AllowDownload: in.AllowDownload,
		Selection: selection, SelectionLimit: selectionLimit, Live: in.Live, Receipt: in.Receipt, Orders: in.Orders,
		CreatedAt: now, ExpiresAt: now.Add(time.Duration(days) * 24 * time.Hour),
	}
	if err := s.repo.CreateShare(ctx, sh, maxActiveShares); err != nil {
		return Share{}, "", err
	}
	return sh, token, nil
}

// open đổi token lấy link còn hiệu lực. viewerToken là cookie mở khoá, có thể rỗng.
func (s *service) open(ctx context.Context, token, viewerToken string) (Share, error) {
	sh, err := s.lookup(ctx, token)
	if err != nil {
		return Share{}, err
	}
	if len(sh.PasswordHash) == 0 {
		return sh, nil
	}
	if !validToken(viewerToken) {
		return Share{}, ErrLocked
	}
	ok, err := s.repo.ViewerSessionValid(ctx, sh.ID, hashToken(viewerToken), s.clock())
	if err != nil {
		return Share{}, err
	}
	if !ok {
		return Share{}, ErrLocked
	}
	return sh, nil
}

func (s *service) lookup(ctx context.Context, token string) (Share, error) {
	if !validToken(token) {
		return Share{}, ErrNotFound
	}
	return s.repo.ActiveShare(ctx, hashToken(token), s.clock())
}

// unlock kiểm tra mật khẩu và mở một phiên xem ngắn hạn.
func (s *service) unlock(ctx context.Context, token, password, clientIP string) (string, time.Time, error) {
	sh, err := s.lookup(ctx, token)
	if err != nil {
		return "", time.Time{}, err
	}
	if len(sh.PasswordHash) == 0 {
		return "", time.Time{}, fmt.Errorf("%w: album không đặt mật khẩu", ErrInvalid)
	}

	// Theo địa chỉ TRƯỚC, theo link sau: một địa chỉ đã bị chặn không được phép
	// tiếp tục ăn vào hạn mức chung và khoá luôn khách thật.
	clientKey := hitKey("pw", sh.ID, clientIP)
	if err := s.limit(ctx, sh.ID, clientKey, maxPasswordTriesClient); err != nil {
		return "", time.Time{}, err
	}
	if err := s.limit(ctx, sh.ID, "pw:*", maxPasswordTriesShare); err != nil {
		return "", time.Time{}, err
	}

	if err := bcrypt.CompareHashAndPassword(sh.PasswordHash, []byte(password)); err != nil {
		return "", time.Time{}, ErrWrongPassword
	}
	// Chỉ xoá bộ đếm của địa chỉ này. Bộ đếm chung giữ nguyên để người biết mật khẩu
	// không vô tình tiếp thêm lượt cho người đang dò.
	if err := s.repo.ResetHits(ctx, sh.ID, clientKey); err != nil {
		return "", time.Time{}, err
	}

	viewer, err := newToken()
	if err != nil {
		return "", time.Time{}, err
	}
	exp := s.clock().Add(viewerSessionTTL)
	if exp.After(sh.ExpiresAt) {
		exp = sh.ExpiresAt
	}
	if err := s.repo.CreateViewerSession(ctx, sh.ID, hashToken(viewer), exp); err != nil {
		return "", time.Time{}, err
	}
	return viewer, exp, nil
}

func (s *service) limit(ctx context.Context, shareID, key string, max int) error {
	n, reset, err := s.repo.Hit(ctx, shareID, key, s.clock(), hitWindow)
	if err != nil {
		return err
	}
	if n > max {
		return rateError{retryAfter: reset.Sub(s.clock())}
	}
	return nil
}

func (s *service) setFavourite(ctx context.Context, sh Share, imageID string, viewer []byte, on bool, clientIP string) error {
	if _, err := s.repo.Photo(ctx, sh, imageID); err != nil {
		return err
	}
	if err := s.limit(ctx, sh.ID, hitKey("fav", sh.ID, clientIP), maxFavouritesClient); err != nil {
		return err
	}
	return s.repo.SetFavourite(ctx, sh.ID, imageID, viewer, on, s.clock(), maxFavouritesPerShare)
}

func (s *service) addComment(ctx context.Context, sh Share, imageID, author, text, clientIP string) (Comment, error) {
	author, err := cleanText("tên", author, maxAuthorRunes, false)
	if err != nil {
		return Comment{}, err
	}
	if author == "" {
		author = "Khách"
	}
	text, err = cleanText("nhận xét", text, maxCommentRunes, true)
	if err != nil {
		return Comment{}, err
	}
	if text == "" {
		return Comment{}, fmt.Errorf("%w: nhận xét không được rỗng", ErrInvalid)
	}
	if _, err := s.repo.Photo(ctx, sh, imageID); err != nil {
		return Comment{}, err
	}
	if err := s.limit(ctx, sh.ID, hitKey("cm", sh.ID, clientIP), maxCommentsClient); err != nil {
		return Comment{}, err
	}
	c := Comment{ID: ids.New(), ImageID: imageID, Author: author, Text: text, CreatedAt: s.clock()}
	if err := s.repo.AddComment(ctx, sh.ID, c, maxCommentsPerShare); err != nil {
		return Comment{}, err
	}
	return c, nil
}

// pickTier chọn bản tồn tại gần nhất với bản được xin. Chỉ xoay quanh hai bản
// công khai — không bao giờ "tạm" trả bản gốc khi thiếu preview.
func pickTier(p Photo, want protocol.AssetTier) protocol.AssetTier {
	switch {
	case want == protocol.TierThumb && !p.HasThumb:
		return protocol.TierPreview
	case want == protocol.TierPreview && !p.HasPreview:
		return protocol.TierThumb
	}
	return want
}

// clock cắt về micro giây vì timestamptz chỉ giữ tới đó.
func (s *service) clock() time.Time { return s.now().UTC().Truncate(time.Microsecond) }

// newToken: 256 bit ngẫu nhiên. Đủ lớn để không cần giới hạn tốc độ đoán link.
func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("sinh token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func validToken(t string) bool {
	if len(t) != 43 {
		return false
	}
	_, err := base64.RawURLEncoding.Strict().DecodeString(t)
	return err == nil
}

func hashToken(t string) []byte {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}

// hitKey băm địa chỉ IP: bộ đếm chỉ cần phân biệt người gọi, không cần giữ địa chỉ
// của khách trong cơ sở dữ liệu.
func hitKey(kind, shareID, ip string) string {
	sum := sha256.Sum256([]byte(shareID + "|" + clientip.Bucket(ip)))
	return kind + ":" + hex.EncodeToString(sum[:16])
}

// cleanText chuẩn hoá chữ do người lạ nhập. KHÔNG escape HTML ở đây: escape lúc lưu
// làm hỏng dữ liệu ("Tom &amp; Jerry" trong app của nhiếp ảnh gia), và trang web chỉ
// chèn bằng textContent.
func cleanText(field, v string, maxRunes int, multiline bool) (string, error) {
	if !utf8.ValidString(v) {
		return "", fmt.Errorf("%w: %s chứa ký tự không hợp lệ", ErrInvalid, field)
	}
	v = strings.ReplaceAll(v, "\r\n", "\n")
	bad := false
	v = strings.Map(func(r rune) rune {
		switch {
		// Ký tự đảo chiều chữ dùng để giả mạo nội dung hiển thị, không có ích gì ở đây.
		case r >= 0x202A && r <= 0x202E, r >= 0x2066 && r <= 0x2069:
			return -1
		case multiline && (r == '\n' || r == '\t'):
			return r
		case unicode.IsControl(r):
			bad = true
		}
		return r
	}, v)
	if bad {
		return "", fmt.Errorf("%w: %s chứa ký tự không hợp lệ", ErrInvalid, field)
	}
	v = strings.TrimSpace(v)
	if utf8.RuneCountInString(v) > maxRunes {
		return "", fmt.Errorf("%w: %s dài quá %d ký tự", ErrInvalid, field, maxRunes)
	}
	return v, nil
}

func encodeCursor(p Photo) string {
	return base64.RawURLEncoding.EncodeToString(
		[]byte(strconv.FormatInt(p.CapturedAt.UnixMicro(), 10) + "|" + p.ID))
}

var (
	minCursorMicro = time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC).UnixMicro()
	maxCursorMicro = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC).UnixMicro()
)

func decodeCursor(v string) (*Cursor, error) {
	if v == "" {
		return nil, nil
	}
	errBad := fmt.Errorf("%w: cursor không hợp lệ", ErrInvalid)
	raw, err := base64.RawURLEncoding.DecodeString(v)
	if err != nil {
		return nil, errBad
	}
	ts, id, ok := strings.Cut(string(raw), "|")
	if !ok || !validID(id) {
		return nil, errBad
	}
	us, err := strconv.ParseInt(ts, 10, 64)
	// Ngoài năm 1..9999 thì Postgres từ chối câu lệnh, tức lỗi 500 cho cursor bịa.
	if err != nil || us < minCursorMicro || us > maxCursorMicro {
		return nil, errBad
	}
	return &Cursor{CapturedAt: time.UnixMicro(us).UTC(), ID: id}, nil
}

func asRate(err error) (rateError, bool) {
	var re rateError
	ok := errors.As(err, &re)
	return re, ok
}
