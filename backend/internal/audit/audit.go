// Package audit ghi lại các hoạt động tài khoản liên quan tới bảo mật: đăng nhập,
// xác thực hai lớp, xoá dữ liệu, đổi nơi lưu, preset. Chủ tài khoản đọc lại được
// qua GET /v1/audit.
//
// Nguyên tắc số một: GHI NHẬT KÝ KHÔNG BAO GIỜ LÀM HỎNG THAO TÁC NGƯỜI DÙNG. Nếu
// kho nhật ký lỗi hay chưa được cấu hình, Service.Record chỉ ghi cảnh báo rồi đi
// tiếp — người dùng vẫn đăng nhập được, vẫn xoá được ảnh.
//
// Nguyên tắc số hai: KHÔNG GHI BÍ MẬT. Metadata chỉ nhận một danh sách khoá an
// toàn cố định (provider, factor, kind); mật khẩu, mã TOTP, mã dự phòng, token,
// email và mọi chữ do người dùng nhập đều bị chặn ở SanitizeMetadata.
package audit

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hauph/camera/backend/internal/ids"
)

var (
	// ErrInvalidCursor: con trỏ phân trang do client gửi không dùng được.
	ErrInvalidCursor = errors.New("con trỏ phân trang không hợp lệ")
	// ErrNotConfigured: máy chủ chưa nối kho nhật ký.
	ErrNotConfigured = errors.New("nhật ký hoạt động chưa được bật")
)

// Giới hạn trang. Đặt ở đây để bản in-memory và bản Postgres kẹp giống hệt nhau.
const (
	DefaultLimit = 50
	MaxLimit     = 100
)

// ClampLimit đặt giá trị mặc định và trần cho mọi bản triển khai.
func ClampLimit(n int) int {
	switch {
	case n <= 0:
		return DefaultLimit
	case n > MaxLimit:
		return MaxLimit
	default:
		return n
	}
}

// Action là mã ổn định của một loại hoạt động. Đừng đổi giá trị đã phát hành:
// app đã cài và dữ liệu cũ đều dựa vào chuỗi này.
type Action string

const (
	ActionSignUp            Action = "auth.signup"
	ActionSignIn            Action = "auth.signin"
	ActionSignInTOTP        Action = "auth.signin_totp"
	ActionSignInOIDC        Action = "auth.signin_oidc"
	ActionSignOutEverywhere Action = "auth.signout_everywhere"
	ActionTOTPEnable        Action = "auth.totp_enable"
	ActionTOTPDisable       Action = "auth.totp_disable"
	ActionTOTPBackupCodes   Action = "auth.totp_backup_codes"
	ActionSessionDelete     Action = "session.delete"
	ActionImageDelete       Action = "image.delete"
	ActionPresetCreate      Action = "preset.create"
	ActionPresetDelete      Action = "preset.delete"
	ActionStorageSelect     Action = "storage.select"
	ActionPaymentImport     Action = "payment.import"
	ActionPaymentMatch      Action = "payment.match"
)

// Event là một dòng nhật ký. TargetKind/TargetID trỏ tới đối tượng bị tác động
// (user, session, image, preset...) bằng id, không bằng nội dung người dùng nhập.
type Event struct {
	ID         string            `json:"id"`
	UserID     string            `json:"userId"`
	Action     Action            `json:"action"`
	TargetKind string            `json:"targetKind,omitempty"`
	TargetID   string            `json:"targetId,omitempty"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	CreatedAt  time.Time         `json:"createdAt"`
}

// Cursor trỏ tới sự kiện CUỐI của trang trước. Dùng bộ đôi (thời điểm, id) như
// danh sách buổi chụp: hai hoạt động trùng giờ là chuyện có thật, và chỉ so thời
// gian sẽ lặp hoặc bỏ sót đúng ở ranh giới trang.
type Cursor struct {
	CreatedAt time.Time
	ID        string
}

// Repo lưu và đọc nhật ký. Mọi hàm đọc đều bắt buộc nhận userID để không có đường
// nào đọc nhật ký của người khác.
type Repo interface {
	Add(ctx context.Context, ev Event) error
	// List trả sự kiện của userID, mới nhất trước, tối đa ClampLimit(limit) dòng,
	// chỉ gồm các dòng CŨ HƠN before khi before khác nil.
	List(ctx context.Context, userID string, limit int, before *Cursor) ([]Event, error)
}

// allowedMetadataKeys là danh sách ĐÓNG các khoá metadata được phép ghi. Danh
// sách trắng chứ không phải danh sách đen: một trường mới lỡ tay truyền vào mà
// chứa email hay token sẽ bị bỏ thay vì âm thầm lọt xuống kho.
var allowedMetadataKeys = map[string]struct{}{
	"provider": {},
	"factor":   {},
	"kind":     {},
}

const maxMetadataValueRunes = 64

// SanitizeMetadata chỉ giữ các khoá nằm trong danh sách trắng, bỏ khoá rỗng, ký
// tự điều khiển và cắt giá trị quá dài. Luôn trả map mới để người gọi không sửa
// được dữ liệu đã ghi qua tham chiếu.
func SanitizeMetadata(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		if _, ok := allowedMetadataKeys[k]; !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "" || !utf8.ValidString(v) || strings.ContainsAny(v, "\x00\r\n") {
			continue
		}
		if r := []rune(v); len(r) > maxMetadataValueRunes {
			v = string(r[:maxMetadataValueRunes])
		}
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Service vừa ghi vừa đọc nhật ký. Record không bao giờ trả lỗi và không bao giờ
// panic vì thiếu cấu hình; List trả lỗi để handler báo cho người dùng.
type Service struct {
	repo  Repo
	log   *slog.Logger
	now   func() time.Time
	newID func() string
}

// Option chỉnh Service, chủ yếu để test dùng đồng hồ giả.
type Option func(*Service)

// WithClock thay nguồn thời gian và id. Truyền nil để giữ mặc định.
func WithClock(now func() time.Time, newID func() string) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
		if newID != nil {
			s.newID = newID
		}
	}
}

func NewService(repo Repo, log *slog.Logger, opts ...Option) *Service {
	if log == nil {
		log = slog.Default()
	}
	s := &Service{repo: repo, log: log, now: time.Now, newID: ids.New}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Record ghi một hoạt động. Lỗi ở đây CHỈ được ghi cảnh báo: thao tác thật của
// người dùng đã thành công rồi, và làm nó thất bại chỉ vì không ghi được nhật ký
// là đổi một sự cố ghi log thành một sự cố đăng nhập/xoá ảnh.
func (s *Service) Record(ctx context.Context, userID string, action Action, targetKind, targetID string, metadata map[string]string) {
	if s == nil || s.repo == nil {
		if s != nil && s.log != nil {
			s.log.Warn("không ghi được nhật ký hoạt động: chưa cấu hình", "action", string(action))
		}
		return
	}
	if userID == "" {
		s.log.Warn("không ghi được nhật ký hoạt động: thiếu userID", "action", string(action))
		return
	}
	ev := Event{
		ID:         s.newID(),
		UserID:     userID,
		Action:     action,
		TargetKind: targetKind,
		TargetID:   targetID,
		Metadata:   SanitizeMetadata(metadata),
		CreatedAt:  s.now().UTC(),
	}
	if err := s.repo.Add(ctx, ev); err != nil {
		s.log.Warn("ghi nhật ký hoạt động thất bại — bỏ qua để không làm hỏng thao tác người dùng",
			"action", string(action), "err", err)
	}
}

// List đọc một trang nhật ký của đúng người gọi.
func (s *Service) List(ctx context.Context, userID string, limit int, before *Cursor) ([]Event, error) {
	if s == nil || s.repo == nil {
		return nil, ErrNotConfigured
	}
	return s.repo.List(ctx, userID, ClampLimit(limit), before)
}
