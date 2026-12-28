// Package store định nghĩa tầng lưu trữ của backend.
//
// Có interface thay vì gọi thẳng Postgres không phải để "dễ đổi database" — đó
// là lý do thường được viện dẫn và hiếm khi thành sự thật. Lý do thật: logic đồng
// bộ delta là phần dễ sai nhất và đắt nhất khi sai (client mất ảnh, hoặc lặp vô
// hạn), nên nó cần được test kỹ mà không cần dựng Postgres. Bản in-memory trong
// store/memory tồn tại cho mục đích đó.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/storage"
)

var (
	ErrNotFound = errors.New("không tìm thấy")
	ErrConflict = errors.New("xung đột")
	// ErrInvalidCursor: con trỏ phân trang do client gửi không dùng được.
	ErrInvalidCursor = errors.New("con trỏ phân trang không hợp lệ")
	// ErrInvalidInput dành cho dữ liệu mà chỉ tầng store mới kiểm được — ví dụ
	// ảnh trỏ tới máy ảnh của người khác. Tách khỏi ErrNotFound để tầng HTTP trả
	// 400 chứ không phải 404: đây là lỗi của client, không phải thiếu tài nguyên.
	ErrInvalidInput = errors.New("dữ liệu không hợp lệ")
	// ErrForbidden: người gọi là thành viên thật của studio nhưng vai trò không đủ
	// cho thao tác. Người ngoài studio vẫn nhận ErrNotFound, không phải lỗi này.
	ErrForbidden = errors.New("không đủ quyền")
)

const (
	// ObjectGCDelay là thời gian chờ trước khi xoá object không còn ai dùng.
	//
	// Phải DÀI HƠN hạn của URL upload (30 phút): xoá sớm hơn thì client vẫn còn URL
	// hợp lệ để ghi lại đúng khoá đó, và object mới sẽ không còn ai dọn.
	ObjectGCDelay = time.Hour
	// UploadGrace là hạn để client xác nhận một upload. Dài hẳn, vì buổi chụp thật
	// có thể mất mạng nhiều giờ giữa lúc tải xong và lúc báo được cho server.
	UploadGrace = 24 * time.Hour

	DefaultSessionLimit = 50
	MaxSessionLimit     = 200

	DefaultClientLimit = 50
	MaxClientLimit     = 200

	// EditHistoryKeep là số phiên bản chỉnh sửa giữ lại cho mỗi ảnh. Mỗi lần kéo
	// thanh trượt là một trạng thái mới, nên không chặn thì bảng lịch sử lớn theo
	// cấp số nhân của số lần chỉnh sửa, không theo số ảnh.
	EditHistoryKeep = 50
)

// ClampEditHistoryLimit đặt ở đây để mọi bản triển khai phân trang giống hệt nhau.
func ClampEditHistoryLimit(n int) int {
	if n <= 0 || n > EditHistoryKeep {
		return EditHistoryKeep
	}
	return n
}

type Session struct {
	ID         string
	UserID     string
	Name       string
	ClientName string
	// ClientID trỏ tới sổ khách; rỗng là buổi chụp chỉ có tên khách tự do như cũ.
	ClientID  string `json:"ClientID,omitempty"`
	StartedAt time.Time
	// Revision là đồng hồ logic của buổi chụp. Xem chú thích trong
	// migrations/0001_init.sql về việc vì sao không dùng timestamp.
	Revision int64
	// Look là màu cho ảnh chụp tiếp; nil là không đặt.
	Look *protocol.Look
}

// Client là một khách trong sổ khách hàng của nhiếp ảnh gia.
type Client struct {
	ID        string
	UserID    string
	Name      string
	Phone     string
	Email     string
	Note      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ClientCursor trỏ tới khách CUỐI của trang trước (created_at, id), cùng lý do với
// SessionCursor: hai khách tạo cùng mili giây là có thật.
type ClientCursor struct {
	CreatedAt time.Time
	ID        string
}

// Camera là một thân máy đã ghép nối với tài khoản.
//
// Tồn tại để biết ảnh đến từ đường capture nào và tin được tới đâu: cùng một
// thân máy qua CascableCore và qua libgphoto2 có tập khả năng khác hẳn nhau.
type Camera struct {
	ID           string
	UserID       string
	Manufacturer string
	Model        string
	Firmware     string
	Transport    string
	Capabilities []string
	LastSeenAt   time.Time
}

// BatchResult tách created và updated để client biết lô vừa gửi có thật sự thay
// đổi gì không — hữu ích khi chẩn đoán vòng lặp retry.
type BatchResult struct {
	IDs      map[string]string
	Created  int
	Updated  int
	Revision int64
}

// ClampSessionLimit đặt ở đây để mọi bản triển khai phân trang giống hệt nhau.
func ClampSessionLimit(n int) int {
	switch {
	case n <= 0:
		return DefaultSessionLimit
	case n > MaxSessionLimit:
		return MaxSessionLimit
	default:
		return n
	}
}

// ClampClientLimit đặt ở đây để mọi bản triển khai phân trang giống hệt nhau.
func ClampClientLimit(n int) int {
	switch {
	case n <= 0:
		return DefaultClientLimit
	case n > MaxClientLimit:
		return MaxClientLimit
	default:
		return n
	}
}

// SessionSummary là một dòng trong danh sách buổi chụp.
type SessionSummary struct {
	Session
	// ShotCount chỉ đếm ảnh chưa xoá.
	ShotCount int
}

// SessionCursor trỏ tới buổi chụp CUỐI của trang trước.
//
// Phân trang theo khoá chứ không theo OFFSET: người dùng tạo buổi chụp mới trong
// lúc đang cuộn thì OFFSET trượt đi một dòng và trang sau lặp lại bản ghi. Có ID
// vì hai buổi chụp trùng StartedAt là chuyện có thật.
type SessionCursor struct {
	StartedAt time.Time
	ID        string
}

// AssetCommit là một asset ĐÃ được nơi lưu trữ xác minh.
//
// Tách khỏi protocol.ConfirmAssetRequest có chủ ý: kiểu kia là lời khai của client,
// kiểu này là sự thật, và trộn hai thứ chính là cách hạn mức từng bị bỏ qua.
type AssetCommit struct {
	Tier       protocol.AssetTier
	Provider   storage.ProviderID
	StorageKey string
	ByteSize   int64
	Width      int
	Height     int
	// QuotaBytes là hạn mức phải cưỡng chế; âm nghĩa là không áp dụng.
	QuotaBytes int64
}

// DeleteObjectFunc xoá một object khỏi nơi lưu trữ. Xoá object không tồn tại phải
// được coi là thành công, vì lần dọn trước có thể đã xoá xong rồi mới đứt.
type DeleteObjectFunc func(ctx context.Context, p storage.ProviderID, userID, key string) error

type Store interface {
	// ListSessions trả các buổi chụp của người dùng, mới nhất trước.
	//
	// query lọc theo tên buổi chụp và tên khách, theo từng từ, không phân biệt hoa thường
	// và dấu (xem SearchWords). Rỗng là không lọc.
	ListSessions(ctx context.Context, userID, query string, limit int, before *SessionCursor) ([]SessionSummary, error)
	CreateSession(ctx context.Context, userID, name, clientName string, startedAt time.Time) (Session, error)
	// CreateSessionWithClient như CreateSession, nhưng gắn luôn vào một khách trong
	// CÙNG giao dịch. clientID rỗng thì tương đương CreateSession.
	CreateSessionWithClient(ctx context.Context, userID, name, clientName, clientID string, startedAt time.Time) (Session, error)
	GetSession(ctx context.Context, sessionID string) (Session, error)
	RenameSession(ctx context.Context, sessionID, name, clientName string) (Session, error)
	// UpdateSession đổi tên và tên khách; clientID nil giữ liên kết hiện có, trỏ vào
	// chuỗi rỗng để gỡ, trỏ vào id để gắn (tên khách lấy theo khách đã chọn).
	UpdateSession(ctx context.Context, sessionID, name, clientName string, clientID *string) (Session, error)
	// SetSessionClient gắn buổi chụp vào một khách (clientID rỗng: gỡ liên kết).
	// Xoá khách không gọi hàm này: FK ON DELETE SET NULL tự gỡ.
	SetSessionClient(ctx context.Context, sessionID, clientID string) (Session, error)
	// SetSessionLook đặt màu cho ảnh chụp tiếp; nil là tắt.
	//
	// Ảnh đã có trong buổi KHÔNG đổi: mỗi ảnh nhận màu đang đặt vào lúc
	// BatchUpsertImages tạo ra nó, và gửi lại ảnh đó không bao giờ đổi màu này.
	SetSessionLook(ctx context.Context, sessionID string, look *protocol.Look) (Session, error)
	// DeleteSession xoá HẲN buổi chụp cùng ảnh, chỉnh sửa và link chia sẻ của nó, trả
	// lại dung lượng ngay và lên lịch xoá file managed.
	//
	// Khác xoá từng ảnh, ở đây không cần giữ bia mộ: client đang mở buổi chụp này sẽ
	// nhận 404 cho cả buổi. File trong Drive của người dùng không bị đụng tới.
	DeleteSession(ctx context.Context, sessionID string) error

	// --- sổ khách hàng ---

	// CreateClient tạo một khách; dữ liệu đã chuẩn hoá ở internal/clients.
	CreateClient(ctx context.Context, userID, name, phone, email, note string) (Client, error)
	// GetClient trả một khách theo id; tầng HTTP tự kiểm UserID để người khác nhận 404.
	GetClient(ctx context.Context, clientID string) (Client, error)
	// ListClients trả khách của người dùng, mới nhất trước. query lọc theo tên, điện
	// thoại, email và ghi chú theo từng từ, không phân biệt hoa thường và dấu.
	ListClients(ctx context.Context, userID, query string, limit int, before *ClientCursor) ([]Client, error)
	UpdateClient(ctx context.Context, clientID, name, phone, email, note string) (Client, error)
	// DeleteClient xoá khách và để các buổi chụp lại, chỉ gỡ liên kết (client_name giữ nguyên).
	DeleteClient(ctx context.Context, clientID string) error
	// ListClientSessions trả các buổi chụp gắn với khách, mới nhất trước.
	ListClientSessions(ctx context.Context, userID, clientID string) ([]SessionSummary, error)

	// RegisterCamera ghi nhận một thân máy và trả về bản ghi của nó.
	//
	// Idempotent theo (userID, manufacturer, model): cắm lại cùng một máy không
	// được sinh bản ghi mới, nếu không mỗi lần mở app lại đẻ thêm một "máy ảnh".
	// Firmware, transport, capabilities và last_seen_at được cập nhật theo lần
	// gặp gần nhất — chúng đổi theo lần kết nối, khác với danh tính của máy.
	RegisterCamera(ctx context.Context, userID string, in protocol.RegisterCameraRequest) (Camera, error)

	GetCamera(ctx context.Context, cameraID string) (Camera, error)

	// BatchUpsertImages ghi metadata một lô ảnh. PHẢI idempotent theo ClientID:
	// buổi chụp thật hay rớt mạng và client buộc phải retry mù.
	BatchUpsertImages(ctx context.Context, sessionID string, in []protocol.ImageInput) (BatchResult, error)

	// RenameImages đổi tên một tập ảnh chưa xoá của buổi chụp theo mẫu, NGUYÊN TỬ:
	// hoặc mọi ảnh được đổi tên, hoặc không ảnh nào đổi. Mỗi ảnh thực sự đổi tên
	// nhận revision riêng, tăng dần theo thứ tự xác định, để /changes giao tên mới
	// cho mọi thiết bị. Ảnh có tên mới trùng tên cũ không tốn revision.
	//
	// Lỗi: ErrNotFound nếu không có buổi chụp; ErrInvalidInput cho mẫu/tên/imageId
	// không hợp lệ hoặc trùng tên trong lô; ErrConflict khi tên mới trùng tên một
	// ảnh chưa xoá KHÁC không nằm trong lô.
	RenameImages(ctx context.Context, sessionID string, req protocol.RenameImagesRequest) ([]protocol.RenamedImage, error)

	// Changes trả về mọi thay đổi có revision > since, sắp xếp tăng dần theo
	// revision, tối đa limit bản ghi.
	//
	// Hợp đồng quan trọng: mỗi bản ghi thay đổi mang một revision RIÊNG BIỆT.
	// Nếu nhiều bản ghi dùng chung một revision, việc phân trang sẽ bỏ sót —
	// client lấy được nửa nhóm, đặt con trỏ bằng revision đó, rồi nửa còn lại
	// không bao giờ thoả điều kiện "> since". Đó là kiểu lỗi mất ảnh âm thầm.
	Changes(ctx context.Context, sessionID string, since int64, limit int) (protocol.ChangesResponse, error)

	// PutEdit ghi chỉnh sửa mới nhất. Mỗi lần ghi THÀNH CÔNG cấp revision mới và ghi
	// trạng thái kết quả vào lịch sử, trừ khi trạng thái giống hệt bản đang có: gửi
	// lại y hệt (retry mù, khôi phục đúng bản hiện tại) không đẻ thêm phiên bản trùng.
	// Còn revision vẫn tăng như cũ để client biết lệnh đã tới nơi.
	PutEdit(ctx context.Context, imageID string, in protocol.PutEditRequest) (protocol.EditRecord, error)
	// EditHistory trả lịch sử chỉnh sửa của ảnh, mới nhất trước, tối đa
	// ClampEditHistoryLimit(limit) bản. Ảnh chưa từng chỉnh trả slice rỗng.
	EditHistory(ctx context.Context, imageID string, limit int) ([]protocol.EditHistoryEntry, error)
	// GetEditHistoryEntry trả một phiên bản của ĐÚNG ảnh đó; không có thì ErrNotFound.
	// Khôi phục ghép hàm này với PutEdit: đọc trạng thái cũ rồi ghi lại thành lần
	// chỉnh sửa mới, để nó có revision mới, tới được mọi máy khác và bản thân cũng
	// hoàn tác được.
	GetEditHistoryEntry(ctx context.Context, imageID, entryID string) (protocol.EditHistoryEntry, error)

	// ConfirmAsset gắn asset vào ảnh VÀ cập nhật dung lượng đã dùng trong cùng một
	// bước nguyên tử. Dung lượng thay đổi đúng bằng (mới - cũ), nên retry mù cộng
	// 0 và thay tier không cộng dồn bản cũ.
	//
	// Vượt hạn mức thì trả storage.ErrQuotaExceeded và lên lịch xoá object. Asset cũ
	// còn nguyên, TRỪ KHI bản mới đã ghi đè lên chính khoá của nó — khi đó bản cũ
	// không còn tồn tại nên asset bị gỡ. Ảnh đã xoá trả ErrNotFound.
	ConfirmAsset(ctx context.Context, imageID string, in AssetCommit) error

	// Used trả dung lượng managed đã dùng của người dùng.
	Used(ctx context.Context, userID string) (int64, error)

	// DeferObjectDelete lên lịch xoá một object vào thời điểm notBefore, trừ khi nó
	// được ConfirmAsset trước đó. Gọi lại sẽ dời lịch.
	DeferObjectDelete(ctx context.Context, p storage.ProviderID, userID, key string, notBefore time.Time) error
	// PurgeObjects xoá các object đã tới hạn, tối đa limit. Object đang được một
	// asset dùng thì KHÔNG bao giờ bị xoá. Xoá lỗi thì thử lại ở lần chạy sau.
	PurgeObjects(ctx context.Context, limit int, del DeleteObjectFunc) (int, error)

	GetImage(ctx context.Context, imageID string) (protocol.ImageRecord, error)
	// GetEdit trả bản ghi rỗng (Revision 0) khi ảnh chưa từng được chỉnh.
	GetEdit(ctx context.Context, imageID string) (protocol.EditRecord, error)
	// SessionOfImage cần cho việc phân quyền và cấp phát revision.
	SessionOfImage(ctx context.Context, imageID string) (string, error)

	// SoftDeleteImage giữ lại bản ghi nhưng giải phóng asset managed: trả lại dung
	// lượng ngay và lên lịch xoá object. File trong Drive của người dùng không bị đụng.
	SoftDeleteImage(ctx context.Context, imageID string) error

	// SessionStats tổng hợp thống kê của một buổi chụp trong MỘT lượt (bản pg làm
	// trọn phép tổng hợp bằng một truy vấn SQL, không kéo từng ảnh về Go). Chỉ tính
	// ảnh chưa xoá; ảnh thiếu thông số được đếm riêng ở Missing. Buổi chụp không tồn
	// tại trả ErrNotFound. Xem docs/session-stats.md.
	SessionStats(ctx context.Context, sessionID string) (protocol.SessionStats, error)

	// StudioStore gom thành viên và lời mời của studio.
	StudioStore
}

// IDGen tách ra để test sinh id xác định, thay vì phải so khớp UUID ngẫu nhiên.
type IDGen func() string

// Clock tách ra vì lý do tương tự. Đừng gọi time.Now() trực tiếp trong tầng store.
type Clock func() time.Time
