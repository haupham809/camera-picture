package culling

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
)

var (
	ErrNotFound      = errors.New("không tìm thấy")
	ErrNotConfigured = errors.New("chưa cấu hình nơi lưu ảnh")
	// ErrLeaseLost: việc đã được giao cho worker khác hoặc preview đã đổi trong lúc
	// phân tích. Kết quả phải bị bỏ.
	ErrLeaseLost = errors.New("việc không còn thuộc về worker này")
)

// Objects đọc file từ nơi lưu trữ.
type Objects interface {
	Open(ctx context.Context, userID, storageKey string) (io.ReadCloser, error)
}

// Source là phần dữ liệu buổi chụp mà package này cần, và chỉ ĐỌC.
type Source interface {
	// SessionOwner trả ErrNotFound khi buổi chụp không tồn tại hoặc id sai dạng.
	SessionOwner(ctx context.Context, sessionID string) (userID string, err error)
	// SessionImages trả các ảnh chưa xoá.
	SessionImages(ctx context.Context, sessionID string) ([]Image, error)
}

type Image struct {
	ID         string
	CameraID   string
	Format     protocol.ImageFormat
	IsRaw      bool
	CapturedAt time.Time
	Assets     map[protocol.AssetTier]Asset
}

type Asset struct {
	Provider   string
	StorageKey string
	ByteSize   int64
	// Version đổi mỗi khi asset được ghi lại, KỂ CẢ khi khoá và kích thước giữ nguyên.
	Version int64
}

// RefFunc đổi nơi lưu và khoá thành chuỗi đưa cho Objects.Open, hoặc ok = false khi
// server không đọc được nơi đó (iCloud, máy người dùng).
type RefFunc func(provider, storageKey string) (ref string, ok bool)

func managedOnly(provider, storageKey string) (string, bool) {
	return storageKey, provider == string(storage.ProviderManaged)
}

// pickAsset chọn file để phân tích. ok = false nghĩa là ảnh này không phân tích được
// ở server — bình thường, vì phần lớn ảnh không bao giờ lên server (ADR 0001).
func (img Image) pickAsset(ref RefFunc) (tier protocol.AssetTier, a Asset, ok bool) {
	tiers := []protocol.AssetTier{protocol.TierPreview, protocol.TierProxy}
	// Không dùng thumb (256px không đủ để thấy mờ) hay export (đã qua chỉnh màu nên
	// phơi sáng không còn là của ảnh gốc). Bản gốc chỉ dùng được khi là JPEG vì
	// server không giải mã được RAW.
	if !img.IsRaw && img.Format == protocol.FormatJPEG {
		tiers = append(tiers, protocol.TierOriginal)
	}
	for _, t := range tiers {
		if a, ok := img.Assets[t]; ok {
			if _, readable := ref(a.Provider, a.StorageKey); readable {
				return t, a, true
			}
		}
	}
	return "", Asset{}, false
}

// algorithmVersion tăng khi cách ĐO thay đổi, để kết quả cũ tự thành lỗi thời. Đổi
// ngưỡng hay cách gom nhóm thì không cần.
const algorithmVersion = 1

func fingerprint(tier protocol.AssetTier, a Asset) string {
	return fmt.Sprintf("a%d|%s|%s|%d|%d|%s", algorithmVersion, tier, a.Provider, a.Version, a.ByteSize, a.StorageKey)
}

type Status string

const (
	StatusQueued  Status = "queued"
	StatusRunning Status = "running"
	StatusDone    Status = "done"
	StatusFailed  Status = "failed"
	StatusSkipped Status = "skipped"
)

// Task là yêu cầu phân tích một ảnh.
type Task struct {
	ImageID     string
	UserID      string
	StorageKey  string
	Fingerprint string
}

// Job là một Task đang được một worker giữ.
type Job struct {
	Task
	LeaseToken string
	Attempt    int // tính từ 1
}

type Record struct {
	ImageID     string
	Fingerprint string
	Status      Status
	Error       string
	Metrics     Metrics // chỉ có nghĩa khi StatusDone
}

// Outcome là kết cục của một lần chạy.
type Outcome struct {
	Status  Status // done, failed, skipped, hoặc queued để thử lại
	Metrics Metrics
	Error   string
	RetryAt time.Time
	// Refund trả lại lượt thử: server tắt giữa chừng không phải lỗi của tấm ảnh.
	Refund bool
}

// AbandonedError là lỗi ghi cho ảnh mà mọi worker nhận nó đều không báo lại.
const AbandonedError = "worker dừng đột ngột ở mọi lần thử"

// Repo lưu kết quả và hàng đợi. Cả hai bản triển khai qua chung một bộ test, xem
// cullingtest.
type Repo interface {
	// Enqueue xếp hàng các ảnh chưa có kết quả cho Fingerprint đó, và trả số ảnh thực
	// sự được xếp. Gọi lại là vô hại. Ảnh từng thất bại được thử lại từ đầu.
	Enqueue(ctx context.Context, tasks []Task, now time.Time) (int, error)

	// Claim nhận một việc tới hạn, gồm cả việc mà worker trước đã chết khi đang giữ.
	// Việc như vậy mà đã hết lượt thử thì bị đánh dấu thất bại: chính tấm ảnh đó có
	// thể là thứ làm tiến trình sập.
	Claim(ctx context.Context, now time.Time, lease time.Duration, maxAttempts int) (Job, bool, error)

	// Finish trả ErrLeaseLost nếu worker không còn giữ việc.
	Finish(ctx context.Context, job Job, out Outcome, now time.Time) error

	// Records trả bản ghi của các ảnh, bỏ qua ảnh chưa có. Không bảo đảm thứ tự.
	Records(ctx context.Context, imageIDs []string) ([]Record, error)
}
