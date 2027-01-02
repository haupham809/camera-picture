package booking

import (
	"context"
	"time"

	"github.com/hauph/camera/backend/internal/store"
)

// Repo là tầng lưu trữ của đặt lịch. Hai bản triển khai (bộ nhớ và Postgres)
// chạy chung bộ kiểm conformance. Mọi phương thức nhận ownerID trả ErrNotFound
// khi tài nguyên thuộc người khác hoặc không tồn tại.
type Repo interface {
	Settings(ctx context.Context, ownerID string) (BookingSettings, error)
	PutSettings(ctx context.Context, ownerID string, s BookingSettings) error

	// Availability trả cấu hình lịch của studio; chưa cấu hình thì ErrNotFound.
	Availability(ctx context.Context, ownerID string) (Availability, error)
	// PutAvailability ghi đè toàn bộ cấu hình lịch + khoảng làm việc + ngày nghỉ
	// trong một giao dịch.
	PutAvailability(ctx context.Context, ownerID string, a Availability) error
	// SlotBookings trả các yêu cầu còn chiếm khung giờ tại now (đã xác nhận hoặc
	// chờ còn hạn giữ chỗ) chồng lấn [from, to).
	SlotBookings(ctx context.Context, ownerID string, from, to, now time.Time) ([]SlotBooking, error)

	Packages(ctx context.Context, ownerID string) ([]ServicePackage, error)
	Package(ctx context.Context, ownerID, packageID string) (ServicePackage, error)
	CreatePackage(ctx context.Context, ownerID string, p *ServicePackage) error
	UpdatePackage(ctx context.Context, ownerID string, p *ServicePackage) error
	DeletePackage(ctx context.Context, ownerID, packageID string) error

	Links(ctx context.Context, ownerID string) ([]BookingLink, error)
	Link(ctx context.Context, ownerID, linkID string) (BookingLink, error)
	// CreateLink kiểm trần số link còn hiệu lực trong cùng giao dịch với lệnh chèn.
	CreateLink(ctx context.Context, ownerID string, l *BookingLink, maxActive int) error
	UpdateLink(ctx context.Context, ownerID, linkID string, title *string, enabled *bool, at time.Time) (BookingLink, error)
	// RevokeLink idempotent: thu hồi lần hai giữ nguyên thời điểm lần đầu.
	RevokeLink(ctx context.Context, ownerID, linkID string, at time.Time) error
	// ActiveLink chỉ trả link còn hiệu lực (đang bật, chưa thu hồi, chưa hết hạn).
	// Sai, hết hạn, thu hồi, tắt đều ErrNotFound như nhau.
	ActiveLink(ctx context.Context, tokenHash []byte, now time.Time) (BookingLink, error)

	// CreateRequest khoá link, kiểm link còn hiệu lực, idempotency key và trần
	// tổng / trần yêu cầu mở trong ngày rồi chèn yêu cầu. Khoá đã dùng trả lại yêu
	// cầu cũ (replayed=true). Với yêu cầu có khung giờ, khoá cả studio và kiểm sức
	// chứa còn lại trong cùng giao dịch (hết chỗ trả ErrSlotFull). Bên gọi điền
	// sẵn các trường chụp từ gói.
	CreateRequest(ctx context.Context, link BookingLink, r *BookingRequest, maxTotal, maxOpenPerDay int) (replayed bool, err error)
	// RequestByCode tra yêu cầu theo mã trong đúng link đó; sai mã ErrNotFound.
	RequestByCode(ctx context.Context, linkID, code string) (BookingRequest, error)
	// RequestByKey tra yêu cầu đã gửi trước đó theo khoá idempotency trong link;
	// chưa có thì ErrNotFound. Dùng để trả lại yêu cầu cũ trước khi kiểm khung giờ.
	RequestByKey(ctx context.Context, linkID, key string) (BookingRequest, error)
	// Requests trả yêu cầu của studio, mới nhất trước; lọc theo linkId/clientId/sessionId nếu khác rỗng.
	Requests(ctx context.Context, ownerID, linkID, clientID, sessionID string) ([]BookingRequest, error)
	Request(ctx context.Context, ownerID, requestID string) (BookingRequest, error)
	// SetRequestStatus chuyển trạng thái hợp lệ; cùng trạng thái là idempotent.
	SetRequestStatus(ctx context.Context, ownerID, requestID string, to RequestStatus, at time.Time) (BookingRequest, error)
	// SetRequestDeposit xác nhận đã nhận cọc THỦ CÔNG; idempotent, giữ thời điểm đầu.
	SetRequestDeposit(ctx context.Context, ownerID, requestID string, paid bool, reference string, at time.Time) (BookingRequest, error)
	// ConvertRequest tạo khách trong sổ khách (TN-06) + buổi chụp liên kết trong
	// cùng giao dịch rồi nối hai chiều vào yêu cầu. Gọi lại khi đã nối trả nguyên
	// khách/buổi cũ (created=false), không nhân bản. Yêu cầu đã huỷ (và chưa nối)
	// trả ErrState.
	ConvertRequest(ctx context.Context, ownerID, requestID, sessionName string, at time.Time) (BookingRequest, store.Client, store.Session, bool, error)
}
