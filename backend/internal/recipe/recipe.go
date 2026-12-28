// Package recipe quản lý công thức xuất nhiều bản của một tài khoản: cạnh dài,
// chất lượng JPEG, đóng dấu (chữ và logo studio) và mẫu tên file.
//
// Mỗi công thức là một bản chụp lại tham số; lượt xuất chép giá trị vào payload
// của từng việc trong hàng đợi export, nên sửa hay xoá công thức sau đó không đổi
// bản đang xuất.
package recipe

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
	"github.com/hauph/camera/backend/internal/rename"
)

var (
	// ErrNotFound dùng chung cho không tồn tại, sai định dạng id, và của người khác:
	// ba trường hợp phải trông giống hệt nhau với người gọi.
	ErrNotFound = errors.New("không tìm thấy công thức xuất")
	// ErrInvalid bọc mọi lỗi do dữ liệu người dùng gửi. Nội dung hiển thị được.
	ErrInvalid = errors.New("công thức xuất không hợp lệ")
	// ErrLimit: người dùng đã có đủ số công thức tối đa.
	ErrLimit = errors.New("đã đạt số công thức xuất tối đa")
)

const (
	// MaxPerUser chặn danh sách công thức phình vô hạn.
	MaxPerUser = 20
	// MaxNameRunes đếm theo ký tự, không theo byte, như tên preset.
	MaxNameRunes = 80
	// DefaultQuality dùng khi client không gửi quality.
	DefaultQuality = 90
	MinLongEdge    = 64
	MaxLongEdge    = 20000
	// DefaultFilenamePattern giữ tên gốc của ảnh (đuôi luôn là .jpg).
	DefaultFilenamePattern = "{goc}"
	// maxFolderBytes đủ cho tên công thức tiếng Việt và phần hậu tố "(2)".
	maxFolderBytes = 100
)

// LogoOptions là vị trí và độ đậm của logo studio đã chuẩn hoá, cùng bộ tham số
// với logo của link album.
type LogoOptions struct {
	Position watermark.Position `json:"position"`
	Scale    float64            `json:"scale"`
	Opacity  float64            `json:"opacity"`
}

// Recipe là một công thức đã lưu.
type Recipe struct {
	ID              string
	UserID          string
	Name            string
	LongEdge        int
	Quality         int
	Watermark       string
	WatermarkLogo   *LogoOptions
	FilenamePattern string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// LogoDraft là logo trong body create/update: trường vắng lấy mặc định, số 0
// tường minh là sai khoảng (cùng luật với logo album).
type LogoDraft struct {
	Position string   `json:"position"`
	Scale    *float64 `json:"scale"`
	Opacity  *float64 `json:"opacity"`
}

// Draft là body tạo/sửa công thức. Con trỏ để phân biệt "bỏ trống" với số 0 tường minh.
type Draft struct {
	Name            string     `json:"name"`
	LongEdge        *int       `json:"longEdge"`
	Quality         *int       `json:"quality"`
	Watermark       string     `json:"watermark"`
	WatermarkLogo   *LogoDraft `json:"watermarkLogo"`
	FilenamePattern string     `json:"filenamePattern"`
}

// Repo lưu công thức xuất. Mọi hàm đều nhận userID để không có đường nào đọc
// hay ghi mà quên lọc chủ sở hữu.
type Repo interface {
	// List trả công thức của người dùng, cũ trước mới sau.
	List(ctx context.Context, userID string) ([]Recipe, error)
	Get(ctx context.Context, userID, id string) (Recipe, error)
	// Create trả ErrLimit nếu người dùng đã có maxPerUser công thức. Đếm và chèn
	// phải nguyên tử: hai request song song không được cùng lọt qua.
	Create(ctx context.Context, r Recipe, maxPerUser int) error
	// Update đổi các trường nội dung và trả bản đã lưu (CreatedAt giữ nguyên).
	Update(ctx context.Context, r Recipe) (Recipe, error)
	Delete(ctx context.Context, userID, id string) error
}

// ValidID chỉ nhận UUID dạng chuẩn, chữ thường — cùng luật với preset.ValidID.
func ValidID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
				return false
			}
		}
	}
	return true
}

// Service đặt quy tắc nghiệp vụ lên trên Repo.
type Service struct {
	repo Repo
	now  func() time.Time
}

func NewService(repo Repo, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{repo: repo, now: now}
}

func (s *Service) List(ctx context.Context, userID string) ([]Recipe, error) {
	return s.repo.List(ctx, userID)
}

func (s *Service) Get(ctx context.Context, userID, id string) (Recipe, error) {
	return s.repo.Get(ctx, userID, id)
}

func (s *Service) Create(ctx context.Context, userID string, d Draft) (Recipe, error) {
	clean, err := cleanDraft(d)
	if err != nil {
		return Recipe{}, err
	}
	now := s.clock()
	r := Recipe{
		ID: ids.New(), UserID: userID, Name: clean.name,
		LongEdge: clean.longEdge, Quality: clean.quality, Watermark: clean.watermark,
		WatermarkLogo: clean.logo, FilenamePattern: clean.pattern,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.Create(ctx, r, MaxPerUser); err != nil {
		return Recipe{}, err
	}
	return r, nil
}

func (s *Service) Update(ctx context.Context, userID, id string, d Draft) (Recipe, error) {
	if !ValidID(id) {
		return Recipe{}, ErrNotFound
	}
	clean, err := cleanDraft(d)
	if err != nil {
		return Recipe{}, err
	}
	return s.repo.Update(ctx, Recipe{
		ID: id, UserID: userID, Name: clean.name,
		LongEdge: clean.longEdge, Quality: clean.quality, Watermark: clean.watermark,
		WatermarkLogo: clean.logo, FilenamePattern: clean.pattern,
		UpdatedAt: s.clock(),
	})
}

func (s *Service) Delete(ctx context.Context, userID, id string) error {
	if !ValidID(id) {
		return ErrNotFound
	}
	return s.repo.Delete(ctx, userID, id)
}

// clock cắt về micro giây vì timestamptz chỉ giữ tới đó: nếu không, thời gian
// trong phản hồi POST sẽ khác thời gian đọc lại ở GET ngay sau.
func (s *Service) clock() time.Time {
	return s.now().UTC().Truncate(time.Microsecond)
}

type cleaned struct {
	name, watermark, pattern string
	longEdge, quality        int
	logo                     *LogoOptions
}

func cleanDraft(d Draft) (cleaned, error) {
	var out cleaned
	name := strings.TrimSpace(d.Name)
	if name == "" {
		return out, fmt.Errorf("%w: tên không được rỗng", ErrInvalid)
	}
	if utf8.RuneCountInString(name) > MaxNameRunes {
		return out, fmt.Errorf("%w: tên dài quá %d ký tự", ErrInvalid, MaxNameRunes)
	}
	// Ký tự NUL còn làm Postgres từ chối cả câu lệnh, tức lỗi 500 cho một lỗi nhập.
	if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return out, fmt.Errorf("%w: tên chứa ký tự không hợp lệ", ErrInvalid)
	}
	out.name = name

	if d.LongEdge != nil {
		if *d.LongEdge < MinLongEdge || *d.LongEdge > MaxLongEdge {
			return out, fmt.Errorf("%w: longEdge phải từ %d tới %d; bỏ trống để giữ nguyên cỡ",
				ErrInvalid, MinLongEdge, MaxLongEdge)
		}
		out.longEdge = *d.LongEdge
	}
	out.quality = DefaultQuality
	if d.Quality != nil {
		if *d.Quality < 1 || *d.Quality > 100 {
			return out, fmt.Errorf("%w: quality phải từ 1 tới 100", ErrInvalid)
		}
		out.quality = *d.Quality
	}

	mark, err := watermark.Clean(d.Watermark)
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	out.watermark = mark

	if d.WatermarkLogo != nil {
		cfg, err := watermark.CleanLogoConfig(d.WatermarkLogo.Position, d.WatermarkLogo.Scale, d.WatermarkLogo.Opacity)
		if err != nil {
			return out, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		out.logo = &LogoOptions{Position: cfg.Position, Scale: cfg.Scale, Opacity: cfg.Opacity}
	}

	pattern := strings.TrimSpace(d.FilenamePattern)
	if pattern == "" {
		pattern = DefaultFilenamePattern
	}
	if err := ValidatePattern(pattern); err != nil {
		return out, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	out.pattern = pattern
	return out, nil
}

// ValidatePattern kiểm mẫu tên file: cú pháp placeholder giống đổi tên hàng loạt
// ({ten}, {ngay}, {so}, {goc}), nhưng từ chối mọi ký tự cấm trên tệp và đường dẫn.
// Đuôi của file xuất luôn là .jpg; mẫu chỉ quyết định phần tên.
func ValidatePattern(pattern string) error {
	if strings.TrimSpace(pattern) == "" {
		return errors.New("mẫu tên file không được rỗng")
	}
	if !utf8.ValidString(pattern) {
		return errors.New("mẫu tên file chứa UTF-8 không hợp lệ")
	}
	for _, r := range pattern {
		if unicode.IsControl(r) || strings.ContainsRune(`/\<>:"|?*`, r) {
			return fmt.Errorf("mẫu tên file chứa ký tự không được phép: %q", r)
		}
	}
	_, err := rename.Eval(pattern, "buoi", 1, []rename.Image{{
		ID: "x", Filename: "anh.jpg", CapturedAt: time.Unix(0, 0).UTC(),
	}})
	if err != nil {
		return fmt.Errorf("mẫu tên file: %v", err)
	}
	return nil
}

// FileName tính tên file JPEG của một ảnh theo mẫu. base là tên gốc đã bỏ đuôi;
// seq bắt đầu từ 1 theo thứ tự xác định của buổi chụp.
func FileName(pattern, sessionName string, seq int, original string, capturedAt time.Time) (string, error) {
	base, _ := rename.SplitFilename(original)
	base = safeComponent(base)
	if base == "" {
		base = "anh"
	}
	// rename.Eval giữ đuôi của file truyền vào; truyền .jpg để bản xuất luôn là JPEG.
	changes, err := rename.Eval(pattern, sessionName, seq, []rename.Image{{
		ID: "x", Filename: base + ".jpg", CapturedAt: capturedAt,
	}})
	if err != nil {
		return "", err
	}
	return changes[0].NewFilename, nil
}

// SafeFolder biến tên công thức thành một thư mục dùng được trên mọi hệ điều
// hành, không có đường dẫn. Trả chuỗi mặc định khi tên không còn ký tự nào.
func SafeFolder(name string) string {
	v := safeComponent(name)
	if v == "" {
		return "cong-thuc"
	}
	return v
}

// UniqueFolders đặt tên thư mục duy nhất (không phân biệt hoa thường) cho các
// công thức trong một lượt xuất. Trùng tên — kể cả sau khi lọc ký tự cấm hoặc
// khác hoa/thường — nhận thêm " (2)", " (3)" theo thứ tự chọn, vì Windows và
// macOS sẽ ghi đè nhau nếu trùng không phân biệt hoa thường.
func UniqueFolders(names []string) []string {
	seen := map[string]bool{}
	out := make([]string, len(names))
	for i, n := range names {
		base := SafeFolder(n)
		name := base
		key := strings.ToLower(name)
		if seen[key] {
			for k := 2; ; k++ {
				name = fmt.Sprintf("%s (%d)", base, k)
				if !seen[strings.ToLower(name)] {
					break
				}
			}
		}
		seen[strings.ToLower(name)] = true
		out[i] = name
	}
	return out
}

// safeComponent lọc một đoạn tên thành tên tệp/thư mục an toàn, tối đa maxFolderBytes.
func safeComponent(v string) string {
	v = strings.ToValidUTF8(v, "_")
	v = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		case strings.ContainsRune(`/\<>:"|?*`, r):
			return '_'
		}
		return r
	}, v)
	v = strings.Trim(v, " .")
	if len(v) > maxFolderBytes {
		cut := maxFolderBytes
		for cut > 0 && !utf8.RuneStart(v[cut]) {
			cut--
		}
		v = strings.TrimRight(v[:cut], " .")
	}
	device, _, _ := strings.Cut(strings.ToUpper(v), ".")
	switch strings.TrimSpace(device) {
	case "CON", "PRN", "AUX", "NUL":
		return "_" + v
	}
	if len(device) == 4 && (strings.HasPrefix(device, "COM") || strings.HasPrefix(device, "LPT")) &&
		device[3] >= '0' && device[3] <= '9' {
		return "_" + v
	}
	return v
}
