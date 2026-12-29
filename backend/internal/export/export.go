// Package export kết xuất ảnh giao khách phía server: chỉnh màu, LUT, thu nhỏ, và
// ghi lại thành asset tier `export`.
//
// Giới hạn phải nói rõ: server KHÔNG giải mã được RAW (không có libraw). Với ảnh
// RAW, bản xuất đi từ JPEG lớn nhất trong số: proxy hoặc preview do điện thoại tải
// lên, và JPEG máy ảnh nhúng sẵn trong file RAW. Kết quả ghi rõ sourceTier để giao
// diện không hứa chất lượng mà nó không có.
//
// Hàng đợi nằm trong Postgres thay vì một message broker: số lượng việc nhỏ, và
// việc xuất phải sống sót qua lần khởi động lại server — xem pgrepo.go.
package export

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/jpegmeta"
	"github.com/hauph/camera/backend/internal/imaging/watermark"
	"github.com/hauph/camera/backend/internal/protocol"
)

// Kind là giá trị cột jobs.kind của package này.
const Kind = "export"

type Status string

const (
	StatusQueued  Status = "queued"
	StatusRunning Status = "running"
	StatusDone    Status = "done"
	StatusFailed  Status = "failed"
)

// ErrNotFound dùng chung cho không tồn tại và của người khác.
var ErrNotFound = errors.New("không tìm thấy")

// ErrForbidden: thành viên studio nhưng vai trò không đủ (ví dụ viewer xin xuất).
var ErrForbidden = errors.New("không đủ quyền")

// ArtifactTTL là thời gian giữ file đã kết xuất của công thức xuất. Sau mốc này
// object được dọn; ZIP phải được tải trước đó.
const ArtifactTTL = 24 * time.Hour

// Job là một việc trong hàng đợi.
type Job struct {
	ID        string
	Kind      string
	Status    Status
	UserID    string
	SessionID string
	ImageID   string
	Payload   Payload
	Result    json.RawMessage
	Error     string
	// Attempts tăng mỗi lần được lấy ra, và đồng thời là "vé" của lần chạy đó:
	// worker chỉ ghi được kết quả khi vé còn khớp. Worker treo rồi tỉnh lại sau
	// khi việc đã giao cho người khác sẽ không đè lên kết quả mới.
	Attempts  int
	CreatedAt time.Time
}

// Payload là ảnh chụp các chỉnh sửa TẠI LÚC bấm xuất.
//
// Không đọc lại chỉnh sửa lúc chạy: người dùng bấm xuất rồi kéo tiếp slider thì
// file nhận được phải là thứ họ thấy khi bấm, không phụ thuộc hàng đợi dài bao lâu.
type Payload struct {
	PresetID  string         `json:"presetId,omitempty"`
	Overrides map[string]any `json:"overrides,omitempty"`
	// LongEdge = 0 nghĩa là giữ nguyên kích thước.
	LongEdge int `json:"longEdge,omitempty"`
	Quality  int `json:"quality"`
	// Watermark đã được kiểm tra lúc nhận việc.
	Watermark string `json:"watermark,omitempty"`
	// WatermarkLogo là logo đóng dấu album. Nằm ngoài JSON của việc xuất: tính năng
	// chỉ dùng cho album, và ảnh logo có thể tới vài MB — không chỗ nào cần nhét nó
	// vào payload lưu trong hàng đợi.
	WatermarkLogo *Logo `json:"-"`
	// WatermarkLogoConfig là tuỳ chọn đóng logo cho công thức xuất; ảnh logo được
	// đọc lại lúc kết xuất nên payload chỉ giữ toạ độ và độ đậm.
	WatermarkLogoConfig *LogoConfig `json:"watermarkLogo,omitempty"`
	// Trace là mã truy vết vô hình của album cho khách (trace.Code, 5 byte). Cũng
	// ngoài JSON vì chỉ đường dựng ảnh album dùng; hàng đợi xuất của chủ ảnh không.
	Trace []byte `json:"-"`
	// ImageID chỉ dùng để sinh seed hạt phim, không ghi vào payload của việc xuất:
	// worker và album gán từ id ảnh đang dựng để hạt khớp bản xem trước trên máy.
	ImageID string `json:"-"`
	// SessionID chỉ dùng để rút mã buổi chụp công khai trong manifest nguồn gốc;
	// gán lúc kết xuất như ImageID nên không lưu vào payload hàng đợi.
	SessionID string `json:"-"`
	// RunID khác rỗng nghĩa là bản của một công thức xuất trong lượt RunID: worker
	// ghi khoá riêng và không ghi đè asset tier export của ảnh.
	RunID    string `json:"runId,omitempty"`
	RecipeID string `json:"recipeId,omitempty"`
	// Folder và OutputName là vị trí của file trong ZIP, chụp lại lúc bấm xuất.
	Folder     string `json:"folder,omitempty"`
	OutputName string `json:"outputName,omitempty"`
}

// LogoConfig là vị trí và độ đậm của logo studio, cùng bộ tham số với logo album.
type LogoConfig struct {
	Position watermark.Position `json:"position"`
	Scale    float64            `json:"scale"`
	Opacity  float64            `json:"opacity"`
}

// Logo là logo đã chuẩn hoá (PNG) kèm vị trí đóng lên ảnh album.
type Logo struct {
	PNG      []byte
	SHA256   []byte
	Position watermark.Position
	Scale    float64
	Opacity  float64
}

// Result là nội dung cột jobs.result khi xong.
type Result struct {
	Tier     protocol.AssetTier `json:"tier"`
	Width    int                `json:"width"`
	Height   int                `json:"height"`
	ByteSize int64              `json:"byteSize"`
	// SourceTier cho biết bản xuất dựng từ đâu. "preview" nghĩa là chỉ ~2MP.
	SourceTier protocol.AssetTier `json:"sourceTier"`
	// StorageKey chỉ có với bản của công thức xuất: nơi ZIP đọc lại file.
	StorageKey string `json:"storageKey,omitempty"`
}

// SourceEmbedded là SourceTier khi bản xuất dựng từ JPEG máy ảnh nhúng trong file RAW.
//
// Không dùng "original": giao diện sẽ hiểu là ảnh được dựng từ dữ liệu RAW, trong khi
// màu và dải sáng của nó đã bị máy ảnh chốt lại. Không bao giờ là tier của một asset.
const SourceEmbedded protocol.AssetTier = "embedded"

// Repo là hàng đợi. Các hàm nhận Job từ Claim đều so vé (ID + Attempts) và trả
// ErrLostClaim khi việc không còn thuộc về người gọi.
type Repo interface {
	// Enqueue ghi cả lô hoặc không gì cả, trả id theo đúng thứ tự đầu vào.
	//
	// Nếu việc chưa xong MỚI NHẤT của một ảnh đang chờ và có payload y hệt thì trả
	// lại id của nó: bấm đúp nút xuất không được thành hai lần render.
	Enqueue(ctx context.Context, jobs []Job) ([]string, error)
	Get(ctx context.Context, userID, id string) (Job, error)
	// RunJobs trả mọi việc của một lượt xuất theo công thức, chỉ của người dùng đó,
	// theo thứ tự tạo. RunID không có việc nào trả slice rỗng.
	RunJobs(ctx context.Context, userID, runID string) ([]Job, error)

	// Claim lấy việc cũ nhất đến hạn, hoặc ok=false nếu không có.
	//
	// Các việc của CÙNG một ảnh chạy tuần tự theo thứ tự tạo. Chúng ghi vào cùng
	// một asset, nên chạy song song thì bản cũ có thể xong sau và đè bản mới.
	Claim(ctx context.Context) (job Job, ok bool, err error)
	Heartbeat(ctx context.Context, j Job) error
	Complete(ctx context.Context, j Job, result json.RawMessage) error
	Fail(ctx context.Context, j Job, message string) error
	// Retry trả việc về hàng đợi, chạy lại sau delay.
	Retry(ctx context.Context, j Job, delay time.Duration) error
	// Release trả việc về hàng đợi và hoàn lại lần thử: server tắt giữa chừng
	// không phải lỗi của việc đó.
	Release(ctx context.Context, j Job) error
	// RecoverStale xử lý việc "đang chạy" mà không có heartbeat quá olderThan, tức
	// worker đã chết. Hết lượt thử thì cho hỏng hẳn: ảnh làm sập tiến trình mà cứ
	// được chạy lại sẽ làm sập server mãi mãi.
	RecoverStale(ctx context.Context, olderThan time.Duration, maxAttempts int) (int, error)
}

// ErrLostClaim: việc đã bị thu hồi hoặc giao cho worker khác.
var ErrLostClaim = errors.New("việc không còn thuộc về worker này")

const staleMessage = "kết xuất bị gián đoạn quá nhiều lần"

// Image là phần thông tin ảnh mà việc xuất cần.
type Image struct {
	ID        string
	SessionID string
	Format    protocol.ImageFormat
	IsRaw     bool
	// Assets chỉ gồm những tier mà SERVER đọc được, ánh xạ sang storage key. Asset
	// nằm trên iCloud hay trên máy người dùng phải bị lọc bỏ trước khi tới đây.
	Assets map[protocol.AssetTier]string

	// Filename, CapturedAt và SessionName dùng để tính tên file trong ZIP theo mẫu
	// công thức ({goc}, {ten}, {ngay}, {so}) và sắp thứ tự xác định.
	Filename    string
	CapturedAt  time.Time
	SessionName string

	PresetID  string
	Overrides map[string]any
	Rating    int
	Flagged   bool
	Rejected  bool

	// Width, Height là kích thước pixel của nguồn JPEG tốt nhất server đọc được,
	// sau khi xoay theo EXIF (0 nếu chưa biết). Dàn trang album dùng để chọn khung.
	Width, Height int
}

// Lookup đọc ảnh kèm kiểm tra quyền. Ảnh đã xoá, không tồn tại, hoặc của người
// khác đều là ErrNotFound; SessionImages không trả ảnh đã xoá.
type Lookup interface {
	Image(ctx context.Context, userID, imageID string) (Image, error)
	SessionImages(ctx context.Context, userID, sessionID string) ([]Image, error)
}

// Objects đọc ghi file.
type Objects interface {
	Open(ctx context.Context, userID, storageKey string) (io.ReadCloser, error)
	Put(ctx context.Context, userID, storageKey, contentType string, data []byte) (storedKey string, err error)
}

// LUTs trả hald PNG của preset, hoặc ErrNotFound. nil kèm lỗi nil nghĩa là preset có
// thật nhưng không có LUT (chỉ gồm thanh chỉnh, đã chép sẵn vào overrides của ảnh).
type LUTs interface {
	HaldPNG(ctx context.Context, userID, presetID string) ([]byte, error)
}

// Delivery là hồ sơ giao ảnh lúc kết xuất: metadata nhúng (có thể nil) và công
// tắc ký nguồn gốc.
type Delivery struct {
	Meta *jpegmeta.Metadata
	// Provenance bật chữ ký nguồn gốc; chỉ có hiệu lực khi khoá máy chủ được cấu hình.
	Provenance bool
}

// DeliveryProfiles đọc hồ sơ giao ảnh của nhiếp ảnh gia để nhúng vào bản xuất.
//
// Đọc LÚC KẾT XUẤT chứ không chụp vào Payload lúc xếp hàng: người dùng sửa hồ sơ
// rồi bấm xuất lại thì việc đã xếp hàng từ trước cũng phải nhận hồ sơ mới nhất.
// nil kèm lỗi nil nghĩa là người dùng chưa đặt gì (hoặc đã xoá hết).
type DeliveryProfiles interface {
	DeliveryProfile(ctx context.Context, userID string) (*Delivery, error)
}

// Logos đọc logo studio hiện tại của tài khoản cho công thức xuất. ErrNotFound
// nghĩa là người dùng chưa tải logo lên.
type Logos interface {
	WatermarkLogo(ctx context.Context, userID string) ([]byte, error)
}

// Stored mô tả file vừa ghi, để tầng ngoài lưu thành asset.
type Stored struct {
	UserID     string
	ImageID    string
	Tier       protocol.AssetTier
	StorageKey string
	ByteSize   int64
	Width      int
	Height     int
}

// StoreAsset ghi nhận asset. Có thể được gọi lại với cùng key khi việc chạy lại,
// nên phải idempotent.
type StoreAsset func(ctx context.Context, s Stored) error

// Source chọn file JPEG tốt nhất server có, hoặc ok=false. Không tính JPEG nằm trong
// file RAW: xem rawOriginal.
func (im Image) Source() (tier protocol.AssetTier, key string, ok bool) {
	tiers := []protocol.AssetTier{protocol.TierProxy, protocol.TierPreview}
	if !im.IsRaw && im.Format == protocol.FormatJPEG {
		tiers = append([]protocol.AssetTier{protocol.TierOriginal}, tiers...)
	}
	for _, t := range tiers {
		if k := im.Assets[t]; k != "" {
			return t, k, true
		}
	}
	return "", "", false
}

// rawOriginal trả khoá của file RAW gốc có thể chứa JPEG nhúng, "" nếu không có.
//
// Ảnh RAW không phải của Nikon tới đây với định dạng "unknown" (xem ImageFormat bên
// app), nên nhận cả nó và để rawpreview nhận dạng bằng nội dung.
func (im Image) rawOriginal() string {
	if !im.IsRaw {
		return ""
	}
	switch im.Format {
	case protocol.FormatNEF, protocol.FormatNRW, protocol.FormatUnknown:
		return im.Assets[protocol.TierOriginal]
	}
	return ""
}

// exportable báo server có gì để dựng bản xuất không. Với ảnh chỉ có RAW đây mới là
// "có thể": trong file có JPEG nhúng hay không thì lúc chạy mới biết.
func (im Image) exportable() bool {
	_, _, ok := im.Source()
	return ok || im.rawOriginal() != ""
}

// noSourceMessage giải thích vì sao không xuất được, theo đúng việc cần làm tiếp.
func (im Image) noSourceMessage() string {
	if im.Assets[protocol.TierOriginal] != "" {
		return "máy chủ chưa giải mã được định dạng " + string(im.Format) +
			" — cần tải lên bản xem trước JPEG của ảnh này"
	}
	return "ảnh này chưa có bản JPEG nào trên máy chủ"
}

// permanentError là lỗi mà chạy lại cũng vô ích. Message hiển thị được cho người dùng.
type permanentError struct {
	message string
	cause   error
}

func (e *permanentError) Error() string {
	if e.cause == nil {
		return e.message
	}
	return e.message + ": " + e.cause.Error()
}
func (e *permanentError) Unwrap() error { return e.cause }

// Permanent đánh dấu lỗi không nên thử lại, kèm thông báo cho người dùng.
//
// Xuất ra ngoài package để các adapter dùng được: hết dung lượng khi ghi bản xuất,
// chẳng hạn, là lỗi chỉ tầng lưu trữ mới nhận ra.
func Permanent(message string, cause error) error { return &permanentError{message, cause} }

// IsPermanent cho package khác (dàn trang album) phân biệt lỗi chạy lại vô ích
// với lỗi tạm thời của kho/hàng đợi.
func IsPermanent(err error) bool {
	var p *permanentError
	return errors.As(err, &p)
}

// PermanentMessage trả câu dành cho người dùng của một lỗi Permanent, bỏ phần
// cause kỹ thuật.
func PermanentMessage(err error) (string, bool) {
	var p *permanentError
	if errors.As(err, &p) {
		return p.message, true
	}
	return "", false
}

var uuidRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// validID chặn id rác trước khi tới Postgres, nơi nó thành lỗi 500 thay vì 404.
func validID(id string) bool { return uuidRe.MatchString(id) }
