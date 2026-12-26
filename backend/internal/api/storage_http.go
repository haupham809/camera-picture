package api

import (
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/protocol"
	"github.com/hauph/camera/backend/internal/secrets"
	"github.com/hauph/camera/backend/internal/storage"
	"github.com/hauph/camera/backend/internal/storage/gdrive"
	"github.com/hauph/camera/backend/internal/store"
)

// StorageDeps gom các phụ thuộc của tính năng lưu trữ và mua dung lượng.
//
// Cho phép nil từng phần: một bản triển khai chưa cấu hình MinIO hay Google
// vẫn phải khởi động được và trả 501 rõ ràng cho đúng những endpoint đó, thay vì
// sập lúc khởi động hoặc trả 500 khó hiểu lúc chạy.
type StorageDeps struct {
	Registry *storage.Registry
	Drive    *gdrive.Store
	Billing  *billing.Service
	// AppleNotifications xác minh thông báo server-to-server của App Store.
	// nil nghĩa là chưa cấu hình — webhook trả 501.
	AppleNotifications AppleNotificationVerifier
	// Selection lưu lựa chọn nhà cung cấp của từng người dùng.
	Selection SelectionStore
	// StateCipher niêm phong tham số state của luồng OAuth Drive. Bắt buộc khi có
	// Drive, và phải GIỐNG NHAU giữa các bản sao server: người dùng có thể nhận
	// auth-url từ bản này rồi quay lại bản kia.
	StateCipher *secrets.Cipher
}

// AppleNotificationVerifier là appstore.Verifier. Khai interface tại đây để
// package api không phụ thuộc trực tiếp vào chi tiết của App Store.
type AppleNotificationVerifier interface {
	VerifyNotification(signedPayload string) (billing.Purchase, string, error)
}

type SelectionStore interface {
	Selected(userID string) (storage.ProviderID, error)
	Select(userID string, p storage.ProviderID) error
}

func (s *Server) storageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/storage/options", s.requireAuth(s.storageOptions))
	mux.HandleFunc("GET /v1/storage/usage", s.requireAuth(s.storageUsage))
	mux.HandleFunc("POST /v1/storage/select", s.requireAuth(s.storageSelect))
	mux.HandleFunc("GET /v1/storage/drive/auth-url", s.requireAuth(s.driveAuthURL))
	mux.HandleFunc("POST /v1/storage/drive/link", s.requireAuth(s.driveLink))
	mux.HandleFunc("GET /v1/storage/drive/callback", driveCallback)
	mux.HandleFunc("GET /v1/billing/plans", s.requireAuth(s.billingPlans))
	mux.HandleFunc("POST /v1/billing/redeem", s.requireAuth(s.redeemPurchase))

	// KHÔNG có requireAuth — Apple gọi endpoint này, và Apple không có token của
	// ta. Xác thực ở đây là CHỮ KÝ JWS trong chính payload: nó được ký bằng chuỗi
	// chứng thư bắt nguồn từ chứng thư gốc của Apple, thứ mà không ai giả được.
	// Đây là lý do việc kiểm tra gốc tin cậy trong appstore.Verifier là bắt buộc
	// chứ không phải tuỳ chọn.
	mux.HandleFunc("POST /v1/billing/apple/notifications", s.appleNotification)
}

func (s *Server) notConfigured(w http.ResponseWriter, what string) {
	// 501 chứ không phải 500: đây không phải lỗi, mà là tính năng chưa được bật
	// trên bản triển khai này. Client phân biệt được để ẩn nút thay vì báo lỗi.
	fail(w, http.StatusNotImplemented, protocol.ErrCodeNotConfigured,
		what+" chưa được cấu hình trên máy chủ này")
}

func (s *Server) storageOptions(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())

	selected, err := s.selectedProvider(user.ID)
	if err != nil {
		s.failStorage(w, err)
		return
	}

	respond(w, http.StatusOK, map[string]any{
		"options":  s.storage.Registry.Options(),
		"selected": selected,
	})
}

func (s *Server) selectedProvider(userID string) (storage.ProviderID, error) {
	id, err := s.storage.Selection.Selected(userID)
	if err != nil {
		// Không lùi về device: cơ sở dữ liệu trục trặc mà báo "chỉ lưu trên máy" là
		// nói với người dùng rằng ảnh của họ chưa từng được tải lên.
		return "", err
	}
	if id == "" {
		id = storage.ProviderDevice
	}
	return id, nil
}

func (s *Server) storageUsage(w http.ResponseWriter, r *http.Request) {
	user, _ := userFrom(r.Context())

	id, err := s.selectedProvider(user.ID)
	if err != nil {
		s.failStorage(w, err)
		return
	}
	// device không có gì để báo: ảnh nằm trên thẻ và điện thoại, server không
	// biết và không nên đoán.
	if id == storage.ProviderDevice {
		respond(w, http.StatusOK, storage.Usage{Provider: storage.ProviderDevice})
		return
	}

	p, err := s.storage.Registry.Get(id)
	if err != nil {
		s.notConfigured(w, string(id))
		return
	}
	usage, err := p.Usage(r.Context(), user.ID)
	if err != nil {
		s.failStorage(w, err)
		return
	}
	respond(w, http.StatusOK, usage)
}

type selectRequest struct {
	Provider storage.ProviderID `json:"provider"`
}

func (s *Server) storageSelect(w http.ResponseWriter, r *http.Request) {
	var req selectRequest
	if !decode(w, r, &req) {
		return
	}
	user, _ := userFrom(r.Context())

	// device luôn hợp lệ và không cần provider nào đăng ký — nó nghĩa là "không
	// đồng bộ lên đâu cả".
	if req.Provider != storage.ProviderDevice {
		if _, err := s.storage.Registry.Get(req.Provider); err != nil {
			fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
				"nhà cung cấp không khả dụng")
			return
		}
	}

	if err := s.storage.Selection.Select(user.ID, req.Provider); err != nil {
		s.log.Error("lưu lựa chọn nhà cung cấp", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}
	s.record(r.Context(), user.ID, audit.ActionStorageSelect, "storage", string(req.Provider), nil)

	// Đổi nhà cung cấp KHÔNG di chuyển dữ liệu cũ. Nói rõ trong phản hồi để giao
	// diện hiển thị được, thay vì để người dùng phát hiện khi ảnh cũ biến mất.
	respond(w, http.StatusOK, map[string]any{
		"selected": req.Provider,
		"note":     "Ảnh đã lưu ở nhà cung cấp trước vẫn ở nguyên đó và không tự động chuyển sang.",
	})
}

// driveStateTTL đủ để đọc màn hình đồng ý của Google, không đủ để một URL bị lộ còn
// giá trị về sau.
const driveStateTTL = 10 * time.Minute

func driveStateContext(userID string) string {
	return "drive_oauth_state\x00" + userID
}

// driveState gói hạn dùng và gắn nó với người dùng.
//
// userID đi vào phần dữ liệu xác thực của AES-GCM chứ không nằm trong chuỗi: state
// của người khác đơn giản là không mở được, và URL gửi sang Google không lộ id.
func (s *Server) driveState(userID string) (string, error) {
	exp := time.Now().Add(driveStateTTL).UTC().Format(time.RFC3339)
	b, err := s.storage.StateCipher.Encrypt([]byte(exp), driveStateContext(userID))
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Server) validDriveState(userID, state string) bool {
	b, err := base64.RawURLEncoding.DecodeString(state)
	if err != nil {
		return false
	}
	plain, err := s.storage.StateCipher.Decrypt(b, driveStateContext(userID))
	if err != nil {
		return false
	}
	exp, err := time.Parse(time.RFC3339, string(plain))
	return err == nil && time.Now().Before(exp)
}

func (s *Server) driveAuthURL(w http.ResponseWriter, r *http.Request) {
	if s.storage.Drive == nil || s.storage.StateCipher == nil {
		s.notConfigured(w, "Google Drive")
		return
	}
	user, _ := userFrom(r.Context())

	// state gắn với người dùng để chống CSRF ở luồng OAuth: không có nó, kẻ tấn
	// công dụ nạn nhân hoàn tất luồng uỷ quyền bằng mã của CHÍNH kẻ tấn công, và
	// ảnh của nạn nhân sẽ đổ vào Drive của hắn.
	state, err := s.driveState(user.ID)
	if err != nil {
		s.failStorage(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]string{
		"url": s.storage.Drive.AuthURL(state),
	})
}

type driveLinkRequest struct {
	Code  string `json:"code"`
	State string `json:"state"`
}

func (s *Server) driveLink(w http.ResponseWriter, r *http.Request) {
	if s.storage.Drive == nil || s.storage.StateCipher == nil {
		s.notConfigured(w, "Google Drive")
		return
	}
	var req driveLinkRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Code == "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thiếu code")
		return
	}
	user, _ := userFrom(r.Context())
	if !s.validDriveState(user.ID, req.State) {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput,
			"state không hợp lệ hoặc đã hết hạn, hãy bắt đầu liên kết lại")
		return
	}

	if err := s.storage.Drive.Link(r.Context(), user.ID, req.Code); err != nil {
		s.failStorage(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type planView struct {
	ProductID    string `json:"productId"`
	Name         string `json:"name"`
	StorageBytes int64  `json:"storageBytes"`
}

type currentPlanView struct {
	planView
	Platform billing.Platform `json:"platform"`
	// ExpiresAt đã tính ân hạn.
	ExpiresAt time.Time `json:"expiresAt"`
	// InGrace: store chưa trừ được tiền kỳ mới, người dùng cần sửa cách thanh toán.
	InGrace bool `json:"inGrace"`
}

// billingPlans trả các gói bán được và gói đang dùng. Giá KHÔNG nằm ở đây: chỉ cửa hàng
// biết giá theo quốc gia và thuế của người mua.
func (s *Server) billingPlans(w http.ResponseWriter, r *http.Request) {
	// Chưa xác minh được hoá đơn thì phải giấu luôn việc bán: khách sẽ bị trừ tiền mà
	// máy chủ từ chối hoá đơn.
	if s.storage.AppleNotifications == nil || s.storage.Billing == nil {
		s.notConfigured(w, "mua dung lượng")
		return
	}
	user, _ := userFrom(r.Context())
	active, err := s.storage.Billing.Active(r.Context(), user.ID)
	if err != nil {
		s.failBilling(w, err)
		return
	}

	plans := []planView{}
	names := map[string]string{}
	for _, p := range s.storage.Billing.Products() {
		plans = append(plans, planView{p.ID, p.Name, p.StorageBytes})
		names[p.ID] = p.Name
	}
	current := []currentPlanView{}
	for _, e := range active {
		name := names[e.ProductID]
		if name == "" {
			name = e.ProductID
		}
		current = append(current, currentPlanView{
			planView:  planView{e.ProductID, name, e.StorageBytes},
			Platform:  e.Platform,
			ExpiresAt: e.Until(),
			InGrace:   !time.Now().Before(e.ExpiresAt),
		})
	}
	respond(w, http.StatusOK, map[string]any{
		"plans": plans, "current": current, "freeBytes": int64(billing.FreeQuotaBytes),
	})
}

type redeemRequest struct {
	Platform billing.Platform `json:"platform"`
	Receipt  string           `json:"receipt"`
}

func (s *Server) redeemPurchase(w http.ResponseWriter, r *http.Request) {
	if s.storage.Billing == nil {
		s.notConfigured(w, "mua dung lượng")
		return
	}
	var req redeemRequest
	if !decode(w, r, &req) {
		return
	}
	if req.Platform != billing.PlatformApple && req.Platform != billing.PlatformGoogle {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "platform phải là apple hoặc google")
		return
	}
	if req.Receipt == "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thiếu receipt")
		return
	}
	user, _ := userFrom(r.Context())

	// userID lấy từ TOKEN, không phải từ body. Cho client tự khai userID nghĩa là
	// bất kỳ ai cũng gán quyền lợi cho tài khoản bất kỳ.
	ent, err := s.storage.Billing.Redeem(r.Context(), user.ID, req.Platform, req.Receipt)
	if err != nil {
		s.failBilling(w, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{
		"productId":    ent.ProductID,
		"storageBytes": ent.StorageBytes,
		"expiresAt":    ent.Until(),
		// false khi hoá đơn là thật nhưng kỳ đó đã hết hoặc đã hoàn tiền: app vẫn phải
		// đóng giao dịch, nhưng không được báo là đã cộng dung lượng.
		"active": ent.ActiveAt(time.Now()),
	})
}

type appleNotificationRequest struct {
	SignedPayload string `json:"signedPayload"`
}

func (s *Server) appleNotification(w http.ResponseWriter, r *http.Request) {
	if s.storage.AppleNotifications == nil || s.storage.Billing == nil {
		s.notConfigured(w, "thông báo App Store")
		return
	}
	var req appleNotificationRequest
	if !decode(w, r, &req) {
		return
	}
	if req.SignedPayload == "" {
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "thiếu signedPayload")
		return
	}

	purchase, kind, err := s.storage.AppleNotifications.VerifyNotification(req.SignedPayload)
	if err != nil {
		// Ghi log ở mức cảnh báo: thông báo không xác minh được nghĩa là hoặc có
		// người đang thử giả mạo, hoặc cấu hình chứng thư gốc đã sai. Cả hai đều
		// cần biết.
		s.log.Warn("thông báo App Store không xác minh được", "err", err)
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "chữ ký không hợp lệ")
		return
	}

	if err := s.storage.Billing.HandleStoreNotification(r.Context(), purchase); err != nil {
		// Trả 500 để Apple GỬI LẠI. Trả 200 khi chưa xử lý xong nghĩa là mất
		// vĩnh viễn thông báo đó — và nếu đó là thông báo hoàn tiền, người dùng
		// giữ dung lượng mãi mãi.
		s.log.Error("xử lý thông báo App Store", "kind", kind, "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
		return
	}

	s.log.Info("đã xử lý thông báo App Store", "kind", kind, "revoked", purchase.Revoked)
	w.WriteHeader(http.StatusOK)
}

func (s *Server) failStorage(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrQuotaExceeded):
		fail(w, http.StatusInsufficientStorage, protocol.ErrCodeQuotaExceeded, "vượt quá dung lượng")
	case errors.Is(err, gdrive.ErrInvalidCode):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	case errors.Is(err, storage.ErrNotLinked), errors.Is(err, gdrive.ErrNoRefreshToken):
		// Mã riêng để giao diện hiển thị đúng hành động: "liên kết lại Drive",
		// chứ không phải một thông báo lỗi chung mà người dùng không làm gì được.
		fail(w, http.StatusConflict, protocol.ErrCodeNotLinked,
			"cần liên kết lại tài khoản lưu trữ")
	case errors.Is(err, storage.ErrKeyMismatch):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, err.Error())
	case errors.Is(err, storage.ErrObjectNotFound), errors.Is(err, store.ErrNotFound):
		fail(w, http.StatusNotFound, protocol.ErrCodeNotFound, "không tìm thấy")
	case errors.Is(err, storage.ErrProviderNotFound):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "nhà cung cấp không khả dụng")
	default:
		s.log.Error("lỗi lưu trữ", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}

func (s *Server) failBilling(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, billing.ErrReceiptInvalid):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "hoá đơn không hợp lệ")
	case errors.Is(err, billing.ErrUnknownProduct):
		fail(w, http.StatusBadRequest, protocol.ErrCodeInvalidInput, "mã sản phẩm không xác định")
	case errors.Is(err, billing.ErrAlreadyClaimed):
		fail(w, http.StatusConflict, protocol.ErrCodeConflict,
			"giao dịch này đã thuộc về một tài khoản khác")
	default:
		s.log.Error("lỗi thanh toán", "err", err)
		fail(w, http.StatusInternalServerError, protocol.ErrCodeInternal, "lỗi máy chủ")
	}
}
