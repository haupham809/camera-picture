// Package gallery là album duyệt ảnh cho khách: nhiếp ảnh gia chia sẻ một buổi
// chụp bằng đường link, khách mở bằng trình duyệt mà không cần tài khoản, đánh
// dấu ảnh yêu thích và để lại nhận xét.
//
// Đây là bề mặt CÔNG KHAI duy nhất chạm vào ảnh của người dùng, nên nguyên tắc
// xuyên suốt là: ai không có link hợp lệ thì không phân biệt được link sai, link
// hết hạn và link đã thu hồi; ai có link thì chỉ thấy đúng những ảnh lọt qua bộ
// lọc, không thấy tên file, khoá lưu trữ, bản gốc hay email chủ album.
package gallery

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hauph/camera/backend/internal/imaging/watermark"
	"github.com/hauph/camera/backend/internal/protocol"
)

var (
	ErrNotFound = errors.New("không tìm thấy")
	ErrInvalid  = errors.New("dữ liệu không hợp lệ")
	// ErrLimit là chạm trần số lượng (link, nhận xét, lượt yêu thích).
	ErrLimit = errors.New("đã đạt giới hạn")
	// ErrLocked: album có mật khẩu và người xem chưa mở khoá, hoặc phiên đã hết hạn.
	ErrLocked        = errors.New("album cần mật khẩu")
	ErrWrongPassword = errors.New("mật khẩu không đúng")
	// ErrUnavailable: file không còn, hoặc nằm ở nơi server không đọc được.
	ErrUnavailable = errors.New("ảnh chưa xem được trên web")
	// ErrNoDirectURL để DownloadURL báo "nơi lưu trữ này không cấp được URL mở thẳng
	// trong trình duyệt" (ví dụ Google Drive đòi header Authorization).
	ErrNoDirectURL = fmt.Errorf("%w: không có URL mở thẳng", ErrUnavailable)
	// ErrStorageOffline: chủ album đã gỡ quyền đọc kho ảnh. Ảnh vẫn còn, nên khách
	// không được thấy câu trả lời giống hệt ảnh đã xoá.
	ErrStorageOffline = errors.New("kho ảnh của nhiếp ảnh gia đang mất kết nối")
	// ErrForbidden: thành viên studio thật nhưng vai trò không đủ. Người ngoài vẫn
	// nhận ErrNotFound để không lộ tài nguyên có tồn tại.
	ErrForbidden = errors.New("không đủ quyền")
)

// Share là một đường link đã chia sẻ. Không có trường nào chứa token thô.
type Share struct {
	ID            string
	SessionID     string
	OwnerID       string
	Title         string
	TokenHash     []byte
	PasswordHash  []byte // rỗng = không đặt mật khẩu
	MinRating     int
	FlaggedOnly   bool
	ShowFilenames bool
	// Graded: khách thấy ảnh đã áp preset và chỉnh màu, không phải màu gốc của máy.
	Graded bool
	// Watermark là chữ đóng lên mọi ảnh khách xem. Rỗng là không đóng.
	Watermark string
	// Logo là logo đã chụp vào link lúc tạo; nil là link không đóng logo. Đọc lại
	// từ cơ sở dữ liệu thì chỉ có thông tin định vị, không kèm ảnh.
	Logo *ShareLogo
	// AllowDownload: khách tải được ảnh, đúng bản mà album đang hiện.
	AllowDownload bool
	// Selection: khách chốt được danh sách ảnh. SelectionLimit là số ảnh tối đa, 0 là
	// không giới hạn.
	Selection      bool
	SelectionLimit int
	// Live: trang khách tự hỏi ảnh mới và có chế độ trình chiếu. Tắt thì mọi thứ như cũ.
	Live bool
	// Receipt: khách ký xác nhận đã nhận ảnh; mặc định tắt.
	Receipt bool
	// Orders: khách đặt mua ảnh in/bản số trên link này; mặc định tắt và chỉ bật
	// được khi studio đã cấu hình bán hàng.
	Orders    bool
	ExpiresAt time.Time
	CreatedAt time.Time
	RevokedAt *time.Time
}

// ShareLogo là logo studio đã chụp vào một link. Ảnh nằm riêng để mọi truy vấn
// danh sách link không kéo theo cả MB bytea cho từng link.
type ShareLogo struct {
	Position       watermark.Position
	Scale, Opacity float64
	SHA256         []byte
	// PNG có khi vừa tạo hoặc khi đọc qua Repo.ShareLogo; nil ở metadata của link.
	PNG []byte
}

// WatermarkLogo là logo hiện tại của một tài khoản. Mỗi người chỉ có một logo.
type WatermarkLogo struct {
	PNG       []byte
	SHA256    []byte
	Width     int
	Height    int
	UpdatedAt time.Time
}

func (s Share) active(now time.Time) bool {
	return s.RevokedAt == nil && now.Before(s.ExpiresAt)
}

// ShareSummary là thứ chủ album thấy trong danh sách link.
type ShareSummary struct {
	Share
	Photos     int
	Favourites int // số ảnh có ít nhất một lượt yêu thích
	Comments   int
	// Submission là bản chốt còn hiệu lực, nil khi chưa ai chốt.
	Submission *Submission
	// ReceiptSummary là biên nhận giao ảnh còn hiệu lực, nil khi chưa ai xác nhận.
	ReceiptSummary *ReceiptSummary
}

// Photo là một ảnh ĐÃ lọt qua bộ lọc của link.
type Photo struct {
	ID         string
	Filename   string
	CapturedAt time.Time
	Width      int
	Height     int
	HasThumb   bool
	HasPreview bool
	Favourite  bool // theo người đang xem
	Submitted  bool // nằm trong bản chốt còn hiệu lực của link
	Comments   int
}

type Comment struct {
	ID        string
	ImageID   string
	Author    string
	Text      string
	CreatedAt time.Time
}

type FavouriteCount struct {
	ImageID string
	Count   int
}

type Feedback struct {
	Favourites []FavouriteCount
	Comments   []Comment
}

// InsightEvent là một lượt khách mở ảnh lớn đã kết thúc.
type InsightEvent struct {
	ImageID string
	Reopen  bool
	DwellMs int64
}

// InsightCaps là trần cộng dồn của một ảnh trong một link. Chặn ở tầng lưu để
// một người gửi lặp hay đồng hồ máy sai không đẩy con số lên vô hạn.
type InsightCaps struct {
	MaxOpens, MaxReopen int
	MaxDwellMs          int64
}

// ImageInsight là tổng hợp của một ảnh mà link hiện vẫn cho khách thấy.
type ImageInsight struct {
	ImageID, Filename string
	Opens, Reopen     int
	DwellMs           int64
}

// InsightReport là thống kê chủ album đọc được. Photos gồm MỌI ảnh link hiện cho
// thấy (kể cả ảnh chưa ai mở, Opens=0 để nhận ra ảnh bị bỏ qua); Hidden là số ảnh
// đã có số liệu nhưng không còn lọt bộ lọc hoặc đã bị xoá.
type InsightReport struct {
	Photos []ImageInsight
	Hidden int
}

// Cursor là vị trí trong thứ tự (CapturedAt, ID). Phân trang theo khoá chứ không
// theo OFFSET: ảnh có thể bị loại giữa hai lần tải trang, và OFFSET sẽ nhảy cóc.
type Cursor struct {
	CapturedAt time.Time
	ID         string
}

type PhotoQuery struct {
	After          *Cursor
	Limit          int
	FavouritesOnly bool
	SubmittedOnly  bool
}

// LiveQuery là một lần hỏi thay đổi của album trực tiếp.
type LiveQuery struct {
	// Snapshot: chỉ cần tổng số và con trỏ ảnh mới nhất, không kèm ảnh.
	Snapshot bool
	// After: lấy ảnh ĐÃ lọt bộ lọc có thứ tự lớn hơn mốc này. nil nghĩa là từ đầu
	// album (dùng khi khách bắt đầu từ album trống).
	After *Cursor
	Limit int
}

// LivePage là kết quả một lần hỏi /live. Cursor là con trỏ mã hoá của ảnh mới nhất
// lọt bộ lọc; rỗng khi album chưa có ảnh nào khách xem được.
type LivePage struct {
	Total  int
	Cursor string
	Photos []Photo
}

// Repo là tầng lưu trữ. Hai bản triển khai chạy chung một bộ test (repo_test.go).
//
// Mọi phương thức nhận ownerID trả ErrNotFound khi tài nguyên thuộc người khác.
type Repo interface {
	// CreateShare kiểm tra quyền sở hữu buổi chụp và trần số link CÒN HIỆU LỰC
	// trong cùng một giao dịch với lệnh chèn.
	CreateShare(ctx context.Context, s Share, maxActive int) error
	SharesOfSession(ctx context.Context, ownerID, sessionID string) ([]ShareSummary, error)
	// SharesOfOwner trả MỌI link của một chủ tài khoản, kể cả đã thu hồi hay hết hạn,
	// để xác minh ảnh nghi rò rỉ chỉ đối chiếu trong link của chính người đó.
	SharesOfOwner(ctx context.Context, ownerID string) ([]Share, error)
	// ShareOwner trả chủ tài khoản của link; không có thì ErrNotFound. Dùng để
	// phân quyền theo link trước khi đụng tới ownerID.
	ShareOwner(ctx context.Context, shareID string) (string, error)
	// RevokeShare idempotent: thu hồi lần hai giữ nguyên thời điểm lần đầu.
	RevokeShare(ctx context.Context, ownerID, shareID string, at time.Time) error
	Feedback(ctx context.Context, ownerID, shareID string) (Feedback, error)

	// AddInsights cộng dồn lượt mở/thời gian vào tổng hợp của link. Ảnh không còn
	// lọt bộ lọc hoặc không thuộc buổi chụp của link bị bỏ qua, không tạo dòng.
	AddInsights(ctx context.Context, s Share, events []InsightEvent, caps InsightCaps, at time.Time) error
	// Insights chỉ trả cho chủ link; người khác ErrNotFound.
	Insights(ctx context.Context, ownerID, shareID string) (InsightReport, error)

	// WatermarkLogo trả logo hiện tại của tài khoản, ErrNotFound nếu chưa có.
	WatermarkLogo(ctx context.Context, ownerID string) (WatermarkLogo, error)
	// PutWatermarkLogo thay logo của tài khoản. Trả ErrLimit nếu tổng byte lưu
	// của riêng người đó sau khi thay vượt maxTotal.
	PutWatermarkLogo(ctx context.Context, ownerID string, l WatermarkLogo, maxTotal int) error
	// DeleteWatermarkLogo idempotent: xoá logo không có vẫn thành công.
	DeleteWatermarkLogo(ctx context.Context, ownerID string) error
	// ShareLogo đọc logo đã chụp vào link, kèm PNG. Chỉ gọi khi Share.Logo != nil.
	ShareLogo(ctx context.Context, shareID string) (ShareLogo, error)

	// AlbumBranding trả metadata thương hiệu album của studio (không kèm byte
	// ảnh), ErrNotFound nếu chưa đặt.
	AlbumBranding(ctx context.Context, ownerID string) (AlbumBranding, error)
	// AlbumBrandingImage đọc bytes logo/ảnh bìa đã chuẩn hoá; ErrNotFound nếu
	// chưa có ảnh loại đó.
	AlbumBrandingImage(ctx context.Context, ownerID string, kind BrandingImageKind) (BrandingImage, error)
	// PutAlbumBranding ghi tên/lời chào/màu nhấn, giữ nguyên ảnh đang có.
	PutAlbumBranding(ctx context.Context, ownerID string, b AlbumBranding) error
	// DeleteAlbumBranding xoá cả thương hiệu lẫn ảnh; idempotent.
	DeleteAlbumBranding(ctx context.Context, ownerID string) error
	// PutAlbumBrandingImage thay một ảnh thương hiệu. Trả ErrLimit nếu tổng byte
	// của hai ảnh sau khi thay vượt maxTotal.
	PutAlbumBrandingImage(ctx context.Context, ownerID string, kind BrandingImageKind, img BrandingImage, maxTotal int) error
	// DeleteAlbumBrandingImage gỡ một ảnh; idempotent.
	DeleteAlbumBrandingImage(ctx context.Context, ownerID string, kind BrandingImageKind) error

	// ActiveShare chỉ trả link còn hiệu lực. Sai, hết hạn và thu hồi đều là
	// ErrNotFound ngay từ tầng này, nên tầng trên không có gì để lỡ tay tiết lộ.
	ActiveShare(ctx context.Context, tokenHash []byte, now time.Time) (Share, error)

	Photos(ctx context.Context, s Share, viewer []byte, q PhotoQuery) ([]Photo, error)
	// Live dùng cùng định nghĩa "ảnh khách được thấy" với Photos: ảnh ngoài bộ lọc
	// không bao giờ xuất hiện ở đây.
	Live(ctx context.Context, s Share, viewer []byte, q LiveQuery) (LivePage, error)
	CountPhotos(ctx context.Context, s Share, viewer []byte) (total, favourites int, err error)
	// Photo trả ErrNotFound nếu ảnh không lọt qua bộ lọc của link.
	Photo(ctx context.Context, s Share, imageID string) (Photo, error)

	// SetFavourite trả ErrSelectionLocked, cả khi bỏ chọn, nếu link đã có bản chốt.
	SetFavourite(ctx context.Context, shareID, imageID string, viewer []byte, on bool, at time.Time, maxPerShare int) error
	AddComment(ctx context.Context, shareID string, c Comment, maxPerShare int) error
	Comments(ctx context.Context, shareID, imageID string) ([]Comment, error)

	// Submit chụp danh sách yêu thích của sub.Viewer thành bản chốt. Mỗi link chỉ có một
	// bản còn hiệu lực: nhiều người chốt cùng lúc thì đúng một người được, số còn lại
	// nhận ErrSelectionLocked. expect là số ảnh khách đã xác nhận.
	Submit(ctx context.Context, s Share, sub Submission, expect int) error
	// OpenSubmission trả bản chốt còn hiệu lực và số ảnh trong đó mà link còn hiện.
	OpenSubmission(ctx context.Context, s Share) (sub Submission, shown int, err error)
	// Submissions trả mọi lần chốt của link, mới nhất trước, kèm danh sách ảnh.
	Submissions(ctx context.Context, ownerID, shareID string) ([]Submission, error)
	// ReopenSubmission nhận id của ĐÚNG bản chốt chủ album đang xem: mở lại "bản hiện
	// tại" có thể huỷ nhầm bản khách vừa chốt mà chủ album chưa thấy. Idempotent.
	ReopenSubmission(ctx context.Context, ownerID, shareID, submissionID string, at time.Time) error

	// ConfirmReceipt chụp danh sách ảnh link đang cho thấy và ký biên nhận trong cùng
	// giao dịch, rồi lưu. Mỗi link chỉ có một biên nhận hiện hành: đã có thì
	// ErrReceiptExists. sign phải điền Signature, KeyID, CodeHash từ rc.Photos.
	ConfirmReceipt(ctx context.Context, s Share, rc *Receipt, maxPhotos int, sign func(*Receipt) error) error
	// CurrentReceipt trả biên nhận hiện hành (chưa mở lại) của link thuộc ownerID;
	// chưa có thì ErrNotFound.
	CurrentReceipt(ctx context.Context, ownerID, shareID string) (Receipt, error)
	// Receipts trả mọi lần xác nhận của link, mới nhất trước, kèm ảnh chụp.
	Receipts(ctx context.Context, ownerID, shareID string) ([]Receipt, error)
	// ReopenReceipt đánh dấu biên nhận đã mở lại để khách xác nhận lần nữa; bản cũ
	// thành lịch sử. Idempotent, không đụng thời điểm mở lại lần đầu.
	ReopenReceipt(ctx context.Context, ownerID, shareID, receiptID string, at time.Time) error

	// OrderSettings trả cấu hình bán hàng của studio; chưa đặt thì ErrNotFound.
	OrderSettings(ctx context.Context, ownerID string) (OrderSettings, error)
	PutOrderSettings(ctx context.Context, ownerID string, s OrderSettings) error
	// CreatePhotoOrder khoá link, kiểm cờ nhận đặt ảnh và idempotency key rồi
	// chèn đơn + dòng đơn trong cùng giao dịch. Khoá client đã dùng trả lại đơn cũ
	// (replayed=true) thay vì tạo đơn trùng.
	CreatePhotoOrder(ctx context.Context, s Share, o *PhotoOrder, maxPerShare int) (replayed bool, err error)
	// PhotoOrderByCode tra đơn của khách theo mã trong đúng link đó; sai mã ErrNotFound.
	PhotoOrderByCode(ctx context.Context, share Share, code string) (PhotoOrder, error)
	// PhotoOrdersOfShare/OfSession trả đơn của studio, mới nhất trước; người khác ErrNotFound.
	PhotoOrdersOfShare(ctx context.Context, ownerID, shareID string) ([]PhotoOrder, error)
	PhotoOrdersOfSession(ctx context.Context, ownerID, sessionID string) ([]PhotoOrder, error)
	PhotoOrder(ctx context.Context, ownerID, shareID, orderID string) (PhotoOrder, error)
	// SetPhotoOrderStatus chuyển trạng thái hợp lệ; cùng trạng thái là idempotent.
	SetPhotoOrderStatus(ctx context.Context, ownerID, shareID, orderID string, to OrderStatus, at time.Time) (PhotoOrder, error)
	// SetPhotoOrderPaid xác nhận đã nhận tiền THỦ CÔNG; idempotent. Bỏ xác nhận sẽ
	// gỡ luôn giao dịch đối soát đã gắn (nếu có) để hai phía không lệch nhau.
	SetPhotoOrderPaid(ctx context.Context, ownerID, shareID, orderID string, paid bool, at time.Time) (PhotoOrder, error)

	// ReconcilePayments xem trước (apply=false, không ghi gì) hoặc nhập thật các dòng
	// giao dịch của studio trong một giao dịch. Idempotent theo (nguồn, mã giao dịch);
	// dòng khớp đơn chờ đủ tiền thì đánh dấu đơn đã nhận tiền (ghi số tiền thực nhận)
	// và chuyển đơn pending → confirmed.
	ReconcilePayments(ctx context.Context, ownerID string, source PaymentSource, rows []PaymentRowInput, apply bool, now time.Time) (PaymentReconcileResult, error)
	// PaymentTransactions liệt kê giao dịch của studio, mới nhất theo thời điểm giao
	// dịch trước; lọc theo trạng thái. Người ngoài không có đường đọc (ownerID lọc).
	PaymentTransactions(ctx context.Context, ownerID string, filter PaymentFilter, limit int) ([]PaymentTransaction, error)
	// MatchPaymentManual gắn thủ công giao dịch chưa khớp vào một đơn đang chờ của
	// cùng studio và đánh dấu đơn đã nhận tiền. Giao dịch/đơn của người khác ErrNotFound.
	MatchPaymentManual(ctx context.Context, ownerID, paymentID, orderID string, now time.Time) (PaymentTransaction, PhotoOrder, error)
	// PhotoOrdersAwaitingPayment trả đơn còn chờ thanh toán của studio, mới nhất trước.
	PhotoOrdersAwaitingPayment(ctx context.Context, ownerID string, limit int) ([]PhotoOrder, error)

	CreateViewerSession(ctx context.Context, shareID string, tokenHash []byte, expiresAt time.Time) error
	ViewerSessionValid(ctx context.Context, shareID string, tokenHash []byte, now time.Time) (bool, error)

	// Hit tăng bộ đếm một cách nguyên tử và trả giá trị SAU khi tăng. Đếm trước
	// rồi mới kiểm tra mật khẩu, nếu không 100 request song song cùng thấy "còn
	// lượt" và cùng được thử.
	Hit(ctx context.Context, shareID, key string, now time.Time, window time.Duration) (count int, resetAt time.Time, err error)
	ResetHits(ctx context.Context, shareID, key string) error
}

// viewableProvider: chỉ asset server cấp được URL. Ảnh trên thiết bị hoặc iCloud
// thì server không bao giờ thấy file.
func viewableProvider(p string) bool {
	return p == "" || p == "managed" || p == "google_drive"
}

// validID chỉ nhận UUID viết thường dạng 8-4-4-4-12.
//
// Postgres còn nhận {…}, không gạch nối, chữ hoa. Chặn ở đây để hai bản Repo hành
// xử giống nhau và để id rác thành 404 chứ không thành lỗi 500.
func validID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	raw := strings.ReplaceAll(id, "-", "")
	if len(raw) != 32 || strings.ToLower(raw) != raw {
		return false
	}
	_, err := hex.DecodeString(raw)
	return err == nil
}

// publicTier: khách chỉ xem được hai bản đã nén. Bản gốc, proxy và export không
// bao giờ đi qua đường này, kể cả khi đã nằm trên server.
func publicTier(name string) (protocol.AssetTier, bool) {
	switch t := protocol.AssetTier(name); t {
	case protocol.TierThumb, protocol.TierPreview:
		return t, true
	}
	return "", false
}
