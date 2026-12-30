package preset

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image/png"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/imaging/adjust"
	"github.com/hauph/camera/backend/internal/imaging/lut"
	"github.com/hauph/camera/backend/internal/protocol"
)

const (
	// MaxNameRunes đếm theo ký tự, không theo byte: tiếng Việt có dấu tốn 2-3 byte
	// mỗi chữ, đếm byte là phạt người dùng vì ngôn ngữ của họ.
	MaxNameRunes = 80

	// MaxCubeSize là lưới lớn nhất mà phần mềm chỉnh màu xuất ra thông dụng (65³).
	//
	// lut.ParseCube cho tới 256 và cấp phát ngay khi gặp LUT_3D_SIZE — một request
	// vài chục byte có thể đòi 200MB bộ nhớ. Vì vậy phải chặn TRƯỚC khi parse.
	MaxCubeSize = 65

	// MaxPerUser chặn cơ sở dữ liệu phình vô hạn: mỗi PNG có thể tới gần 1MB.
	MaxPerUser = 100

	// maxLUTValue chừa rộng cho LUT HDR vượt 1.0, nhưng chặn các giá trị khiến
	// phép nội suy float32 tràn thành NaN.
	maxLUTValue = 1e6
)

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

func (s *Service) List(ctx context.Context, userID string) ([]Preset, error) {
	return s.repo.List(ctx, userID)
}

func (s *Service) ListStudio(ctx context.Context, ownerID string) ([]Preset, error) {
	return s.repo.ListStudio(ctx, ownerID)
}

func (s *Service) Create(ctx context.Context, userID, name, cube string) (Preset, error) {
	l, err := Convert(cube)
	if err != nil {
		return Preset{}, err
	}
	return s.create(ctx, userID, name, nil, ToneCurves{}, l)
}

// ToneCurves là bốn đường cong của một preset. Kiểu riêng để chữ ký CreateLook
// không phải nhận bốn tham số cùng kiểu.
type ToneCurves struct {
	Master, Red, Green, Blue [][2]float64
}

// CreateBasic lưu bộ thanh chỉnh người dùng vừa kéo thành preset dùng lại được.
func (s *Service) CreateBasic(ctx context.Context, userID, name string, basic map[string]float64) (Preset, error) {
	return s.CreateLook(ctx, userID, name, basic, ToneCurves{})
}

// CreateLook lưu bộ thanh chỉnh và/hoặc đường cong tông màu. Chặt hơn đường đọc
// overrides: giá trị lạ bị từ chối thay vì kẹp êm, để app và server không hiểu
// khác nhau về cái người dùng tưởng đã lưu.
func (s *Service) CreateLook(ctx context.Context, userID, name string, basic map[string]float64, curves ToneCurves) (Preset, error) {
	if err := validateLook(basic, curves); err != nil {
		return Preset{}, err
	}
	return s.create(ctx, userID, name, maps.Clone(basic), cloneCurves(curves), LUT{})
}

func validateLook(basic map[string]float64, curves ToneCurves) error {
	if len(basic) == 0 && len(curves.Master) == 0 && len(curves.Red) == 0 &&
		len(curves.Green) == 0 && len(curves.Blue) == 0 {
		return fmt.Errorf("%w: chưa có chỉnh màu nào để lưu", ErrInvalid)
	}
	for k, v := range basic {
		// Từ chối thay vì bỏ qua: khoá lạ nghĩa là app và server hiểu khác nhau, và
		// lưu êm một nửa thì người dùng chỉ thấy preset "ra màu khác".
		lo, hi, ok := adjust.Range(k)
		if !ok {
			return fmt.Errorf("%w: không có thanh chỉnh %q", ErrInvalid, k)
		}
		if math.IsNaN(v) || v < lo || v > hi {
			return fmt.Errorf("%w: %s phải nằm trong khoảng %g..%g", ErrInvalid, k, lo, hi)
		}
	}
	for label, pts := range map[string][][2]float64{
		"toneCurve": curves.Master, "toneCurveRed": curves.Red,
		"toneCurveGreen": curves.Green, "toneCurveBlue": curves.Blue,
	} {
		if err := adjust.ValidateToneCurve(pts); err != nil {
			return fmt.Errorf("%w: %s không hợp lệ (cần 2..%d điểm trong [0,1], x tăng dần)",
				ErrInvalid, label, adjust.MaxToneCurvePoints)
		}
	}
	return nil
}

func cloneCurves(c ToneCurves) ToneCurves {
	return ToneCurves{
		Master: slices.Clone(c.Master), Red: slices.Clone(c.Red),
		Green: slices.Clone(c.Green), Blue: slices.Clone(c.Blue),
	}
}

func (s *Service) create(ctx context.Context, userID, name string, basic map[string]float64, c ToneCurves, l LUT) (Preset, error) {
	name, err := cleanName(name)
	if err != nil {
		return Preset{}, err
	}
	now := s.clock()
	p := Preset{
		ID: ids.New(), UserID: userID, Scope: ScopePersonal, Name: name, Basic: basic,
		ToneCurve: c.Master, ToneCurveRed: c.Red, ToneCurveGreen: c.Green, ToneCurveBlue: c.Blue,
		Version: protocol.PresetVersion, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.Create(ctx, p, l, MaxPerUser); err != nil {
		return Preset{}, err
	}
	return p, nil
}

// CreateStudio tạo preset LUT trong thư viện studio (đăng ngay, không có trạng thái nháp).
func (s *Service) CreateStudio(ctx context.Context, ownerID, name, cube string) (Preset, error) {
	l, err := Convert(cube)
	if err != nil {
		return Preset{}, err
	}
	return s.createStudio(ctx, ownerID, name, nil, ToneCurves{}, l)
}

// CreateStudioLook tạo preset chỉnh màu (thanh và/hoặc đường cong) trong thư viện studio.
func (s *Service) CreateStudioLook(ctx context.Context, ownerID, name string, basic map[string]float64, curves ToneCurves) (Preset, error) {
	if err := validateLook(basic, curves); err != nil {
		return Preset{}, err
	}
	return s.createStudio(ctx, ownerID, name, maps.Clone(basic), cloneCurves(curves), LUT{})
}

func (s *Service) createStudio(ctx context.Context, ownerID, name string, basic map[string]float64, c ToneCurves, l LUT) (Preset, error) {
	name, err := cleanName(name)
	if err != nil {
		return Preset{}, err
	}
	now := s.clock()
	p := Preset{
		ID: ids.New(), UserID: ownerID, Scope: ScopeStudio, Name: name, Basic: basic,
		ToneCurve: c.Master, ToneCurveRed: c.Red, ToneCurveGreen: c.Green, ToneCurveBlue: c.Blue,
		Version: protocol.PresetVersion, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.CreateStudio(ctx, p, l, MaxStudioPresets, MaxStudioLUTBytes); err != nil {
		return Preset{}, err
	}
	return p, nil
}

func (s *Service) RenameStudio(ctx context.Context, ownerID, id, name string) (Preset, error) {
	name, err := cleanName(name)
	if err != nil {
		return Preset{}, err
	}
	return s.repo.UpdateStudio(ctx, ownerID, id, name, Preset{}, LUT{}, false, MaxStudioLUTBytes, s.clock())
}

// ReplaceStudio thay tên và nội dung LUT của preset studio.
func (s *Service) ReplaceStudio(ctx context.Context, ownerID, id, name, cube string) (Preset, error) {
	name, err := cleanName(name)
	if err != nil {
		return Preset{}, err
	}
	l, err := Convert(cube)
	if err != nil {
		return Preset{}, err
	}
	return s.replaceStudio(ctx, ownerID, id, name, nil, ToneCurves{}, l)
}

// ReplaceStudioLook thay tên và bộ chỉnh màu của preset studio.
func (s *Service) ReplaceStudioLook(ctx context.Context, ownerID, id, name string, basic map[string]float64, curves ToneCurves) (Preset, error) {
	name, err := cleanName(name)
	if err != nil {
		return Preset{}, err
	}
	if err := validateLook(basic, curves); err != nil {
		return Preset{}, err
	}
	return s.replaceStudio(ctx, ownerID, id, name, maps.Clone(basic), cloneCurves(curves), LUT{})
}

func (s *Service) replaceStudio(ctx context.Context, ownerID, id, name string, basic map[string]float64, c ToneCurves, l LUT) (Preset, error) {
	p := Preset{
		Basic: basic, ToneCurve: c.Master, ToneCurveRed: c.Red,
		ToneCurveGreen: c.Green, ToneCurveBlue: c.Blue, Version: protocol.PresetVersion,
	}
	return s.repo.UpdateStudio(ctx, ownerID, id, name, p, l, true, MaxStudioLUTBytes, s.clock())
}

func (s *Service) DeleteStudio(ctx context.Context, ownerID, id string) error {
	return s.repo.DeleteStudio(ctx, ownerID, id, s.clock())
}

func (s *Service) Publish(ctx context.Context, ownerID, id string) (Preset, error) {
	return s.repo.Publish(ctx, ownerID, id, s.clock(), MaxStudioPresets, MaxStudioLUTBytes)
}

func (s *Service) Unpublish(ctx context.Context, ownerID, id string) (Preset, error) {
	return s.repo.Unpublish(ctx, ownerID, id, s.clock())
}

func (s *Service) LUTStudioTag(ctx context.Context, ownerID, id string) (string, error) {
	return s.repo.LUTStudioTag(ctx, ownerID, id)
}

func (s *Service) LUTStudio(ctx context.Context, ownerID, id string) (LUT, error) {
	return s.repo.LUTStudio(ctx, ownerID, id)
}

func (s *Service) Rename(ctx context.Context, userID, id, name string) (Preset, error) {
	name, err := cleanName(name)
	if err != nil {
		return Preset{}, err
	}
	return s.repo.Rename(ctx, userID, id, name, s.clock())
}

func (s *Service) Delete(ctx context.Context, userID, id string) error {
	return s.repo.Delete(ctx, userID, id, s.clock())
}

func (s *Service) LUTTag(ctx context.Context, userID, id string) (string, error) {
	return s.repo.LUTTag(ctx, userID, id)
}

func (s *Service) LUT(ctx context.Context, userID, id string) (LUT, error) {
	return s.repo.LUT(ctx, userID, id)
}

func (s *Service) Owns(ctx context.Context, userID, id string) (bool, error) {
	return s.repo.Owns(ctx, userID, id)
}

// clock cắt về micro giây vì timestamptz chỉ giữ tới đó: nếu không, thời gian
// trong phản hồi POST sẽ khác thời gian đọc lại ở GET ngay sau.
func (s *Service) clock() time.Time {
	return s.now().UTC().Truncate(time.Microsecond)
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: tên không được rỗng", ErrInvalid)
	}
	if utf8.RuneCountInString(name) > MaxNameRunes {
		return "", fmt.Errorf("%w: tên dài quá %d ký tự", ErrInvalid, MaxNameRunes)
	}
	// Ký tự NUL còn làm Postgres từ chối cả câu lệnh, tức lỗi 500 cho một lỗi nhập.
	if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("%w: tên chứa ký tự không hợp lệ", ErrInvalid)
	}
	return name, nil
}

// Convert chuyển nội dung .cube sang hald PNG, cùng các bước với cmd/lutconv.
func Convert(cube string) (LUT, error) {
	if err := checkCubeSize(cube); err != nil {
		return LUT{}, err
	}
	c, err := lut.ParseCube(strings.NewReader(cube))
	if err != nil {
		return LUT{}, fmt.Errorf("%w: file .cube: %v", ErrInvalid, err)
	}
	if err := checkValues(c); err != nil {
		return LUT{}, err
	}
	return lutFromCube(c)
}

// lutFromCube mã hoá một LUT 3D đã kiểm thành ảnh hald PNG. Tách ra để đường
// sinh LUT tại chỗ (khớp màu ảnh mẫu) không phải ghi .cube thành chữ rồi parse
// lại chính chuỗi vừa sinh.
func lutFromCube(c *lut.Cube) (LUT, error) {
	hald := c.ToHald()
	if err := lut.ValidateHald(hald); err != nil {
		return LUT{}, err
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, hald); err != nil {
		return LUT{}, fmt.Errorf("mã hoá PNG: %w", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return LUT{PNG: buf.Bytes(), SHA256: hex.EncodeToString(sum[:])}, nil
}

// CreateFromCube lưu một LUT 3D đã dựng sẵn (ví dụ từ gói refmatch) làm preset.
// Vẫn kiểm giá trị như Convert vì Cube có thể đến từ nơi khác ngoài parser .cube.
func (s *Service) CreateFromCube(ctx context.Context, userID, name string, c *lut.Cube) (Preset, error) {
	if c == nil {
		return Preset{}, fmt.Errorf("%w: thiếu LUT", ErrInvalid)
	}
	if err := checkValues(c); err != nil {
		return Preset{}, err
	}
	l, err := lutFromCube(c)
	if err != nil {
		return Preset{}, err
	}
	return s.create(ctx, userID, name, nil, ToneCurves{}, l)
}

// checkCubeSize đọc trước các dòng LUT_3D_SIZE để chặn cấp phát quá lớn.
//
// Tách từ khoá đúng như ParseCube (Fields rồi ToUpper). Tách khác đi, kể cả "chặt
// hơn", sẽ tạo ra cách viết mà ở đây bỏ qua còn ParseCube vẫn hiểu.
//
// Khai báo lặp cũng bị từ chối: ParseCube cấp phát lại ở mỗi lần gặp, nên hàng
// trăm nghìn dòng lặp trong 8MB đủ để chiếm CPU rất lâu.
func checkCubeSize(cube string) error {
	seen := false
	for line := range strings.Lines(cube) {
		line = strings.TrimSpace(line)
		// Dòng số chiếm gần như toàn bộ file và không thể là từ khoá.
		if line == "" || strings.IndexByte("0123456789+-.#", line[0]) >= 0 {
			continue
		}
		fields := strings.Fields(line)
		if strings.ToUpper(fields[0]) != "LUT_3D_SIZE" {
			continue
		}
		if seen {
			return fmt.Errorf("%w: file .cube khai báo LUT_3D_SIZE nhiều lần", ErrInvalid)
		}
		seen = true
		if len(fields) < 2 {
			continue // ParseCube báo lỗi kèm số dòng
		}
		if n, err := strconv.Atoi(fields[1]); err == nil && n > MaxCubeSize {
			return fmt.Errorf("%w: LUT %d³ quá lớn, tối đa %d³", ErrInvalid, n, MaxCubeSize)
		}
	}
	return nil
}

// checkValues chặn NaN/Inf: strconv.ParseFloat chấp nhận chúng, nhưng ép NaN sang
// uint8 cho kết quả tuỳ kiến trúc CPU, nên cùng một file sẽ ra hai màu trên hai máy.
func checkValues(c *lut.Cube) error {
	ok := func(v lut.RGB) bool {
		for _, f := range [3]float32{v.R, v.G, v.B} {
			// Viết dạng khẳng định để NaN (mọi so sánh đều sai) cũng bị loại.
			if !(f >= -maxLUTValue && f <= maxLUTValue) {
				return false
			}
		}
		return true
	}
	if !ok(c.DomainMin) || !ok(c.DomainMax) {
		return fmt.Errorf("%w: DOMAIN trong file .cube nằm ngoài khoảng cho phép", ErrInvalid)
	}
	for i, v := range c.Data {
		if !ok(v) {
			return fmt.Errorf("%w: entry thứ %d trong file .cube nằm ngoài khoảng cho phép", ErrInvalid, i+1)
		}
	}
	return nil
}
