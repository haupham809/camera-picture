// Package billing xử lý mua dung lượng qua In-App Purchase.
//
// Bối cảnh thương mại quan trọng (xem docs/adr/0002-auth-and-storage.md): bán
// dung lượng do mình quản lý là dịch vụ số, nên ở mọi storefront TRỪ Hoa Kỳ thì
// bắt buộc qua IAP và Apple thu 15-30%. Con số đó phải nằm trong mô hình giá.
//
// Nguyên tắc bảo mật bao trùm: KHÔNG BAO GIỜ tin lời client nói rằng đã mua.
// Client sửa được thì khai được là đã mua gói lớn nhất. Mọi giao dịch phải được
// xác minh với Apple hoặc Google trước khi cấp quyền lợi.
package billing

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

type Platform string

const (
	PlatformApple  Platform = "apple"
	PlatformGoogle Platform = "google"
)

var (
	ErrUnknownProduct      = errors.New("mã sản phẩm không xác định")
	ErrReceiptInvalid      = errors.New("hoá đơn không hợp lệ")
	ErrAlreadyClaimed      = errors.New("giao dịch đã thuộc về tài khoản khác")
	ErrEntitlementNotFound = errors.New("không tìm thấy quyền lợi")
)

const GiB = 1 << 30

// Product là một gói dung lượng bán trên store.
type Product struct {
	ID           string
	Name         string
	StorageBytes int64
	// Group là nhóm thuê bao trên store: mỗi người chỉ có MỘT gói hiệu lực trong một
	// nhóm. Ba gói dung lượng PHẢI nằm chung một subscription group ở App Store
	// Connect, nếu không store cho mua hai gói cùng lúc mà ở đây chỉ tính một.
	Group string
}

const groupStorage = "storage"

// Catalog ánh xạ mã sản phẩm của store sang quyền lợi.
//
// Cố ý giữ ở phía SERVER chứ không để client gửi lên dung lượng tương ứng: client
// gửi "gói này 10TB" thì server không có cách nào kiểm chứng. Server phải là nơi
// duy nhất biết mỗi mã sản phẩm đáng bao nhiêu.
type Catalog map[string]Product

func DefaultCatalog() Catalog {
	return Catalog{
		"storage_100gb_monthly": {ID: "storage_100gb_monthly", Name: "100 GB", StorageBytes: 100 * GiB, Group: groupStorage},
		"storage_1tb_monthly":   {ID: "storage_1tb_monthly", Name: "1 TB", StorageBytes: 1024 * GiB, Group: groupStorage},
		"storage_2tb_monthly":   {ID: "storage_2tb_monthly", Name: "2 TB", StorageBytes: 2048 * GiB, Group: groupStorage},
	}
}

// FreeQuotaBytes là hạn mức khi chưa mua gì.
//
// Đủ để thử sản phẩm với vài chục ảnh preview, không đủ để lưu một buổi chụp.
// Đó là chủ ý: giá trị chính của app không nằm ở việc ta giữ file hộ, mà ở màu
// và AI — người dùng có thể dùng ProviderDevice hoặc Drive của họ mà không tốn
// đồng nào.
const FreeQuotaBytes = 2 * GiB

// Purchase là giao dịch ĐÃ ĐƯỢC XÁC MINH với store.
type Purchase struct {
	Platform Platform
	// TransactionID phải ỔN ĐỊNH qua các lần gia hạn. Với Apple là
	// originalTransactionId; với Google là purchaseToken. Dùng id của từng lần
	// gia hạn sẽ khiến mỗi tháng tạo ra một quyền lợi mới thay vì cập nhật cái cũ.
	TransactionID string
	ProductID     string
	ExpiresAt     time.Time
	// GraceExpiresAt khác rỗng khi store không trừ được tiền gia hạn nhưng còn cho
	// dùng tiếp. Chỉ có trong thông báo của store.
	GraceExpiresAt time.Time
	// PurchasedAt là lúc bắt đầu KỲ này, SignedAt là lúc store ký bản này. Hai mốc
	// quyết định bản nào mới hơn (xem Merge).
	PurchasedAt time.Time
	SignedAt    time.Time
	// AccountToken là id người dùng mà app gắn vào lúc mua. Rỗng khi mua ngoài app
	// (mã ưu đãi, trang App Store) hoặc trước khi đăng nhập.
	AccountToken string
	// FamilyShared: người dùng được chia sẻ trong gia đình, không phải người trả tiền.
	FamilyShared bool
	// Revoked = true khi giao dịch bị hoàn tiền hoặc huỷ. Store báo qua server
	// notification; bỏ qua tín hiệu này nghĩa là người hoàn tiền vẫn giữ quyền lợi.
	Revoked bool
}

// ReceiptVerifier gọi tới Apple hoặc Google để xác minh hoá đơn.
//
// Là interface để test được toàn bộ logic quyền lợi mà không cần gọi mạng thật,
// và để bản triển khai thật (App Store Server API, Google Play Developer API) có
// thể thay vào sau mà không đụng tới logic.
type ReceiptVerifier interface {
	Verify(ctx context.Context, platform Platform, receipt string) (Purchase, error)
}

type Entitlement struct {
	UserID         string
	Platform       Platform
	TransactionID  string
	ProductID      string
	StorageBytes   int64
	ExpiresAt      time.Time
	GraceExpiresAt time.Time
	PurchasedAt    time.Time
	SignedAt       time.Time
	Revoked        bool
	UpdatedAt      time.Time
	// BoughtByUser: chính UserID đã bấm mua kỳ này. Chỉ dùng lúc ghi, không lưu.
	BoughtByUser bool
}

// Until là lúc quyền lợi thật sự hết, đã tính ân hạn.
func (e Entitlement) Until() time.Time {
	if e.GraceExpiresAt.After(e.ExpiresAt) {
		return e.GraceExpiresAt
	}
	return e.ExpiresAt
}

func (e Entitlement) ActiveAt(t time.Time) bool {
	return !e.Revoked && t.Before(e.Until())
}

// Merge quyết định trạng thái còn lại khi store báo thêm về một thuê bao đã biết.
//
// Kỳ mới hơn thay kỳ cũ; cùng một kỳ thì bản ký sau thắng. Hoàn tiền của một kỳ đã
// qua vì vậy không đụng tới kỳ đang dùng, và hoá đơn lưu từ trước lúc hoàn tiền
// không khôi phục được gì.
func Merge(cur, next Entitlement) Entitlement {
	if next.PurchasedAt.Before(cur.PurchasedAt) {
		return cur
	}
	// Chủ chỉ đổi khi chính tài khoản kia mua một KỲ MỚI. Apple giữ nguyên mã thuê bao
	// theo Apple ID, nên người mua lại bằng tài khoản hfoto khác vẫn mang mã cũ; giữ
	// chủ cũ là họ trả tiền mà không nhận được gì. Mọi trường hợp còn lại là lấy của
	// người khác.
	if cur.UserID != next.UserID && !(next.BoughtByUser && next.PurchasedAt.After(cur.PurchasedAt)) {
		return cur
	}
	if next.PurchasedAt.After(cur.PurchasedAt) {
		return next
	}

	out := next
	if next.SignedAt.Before(cur.SignedAt) {
		out = cur
	} else if next.SignedAt.Equal(cur.SignedAt) {
		out.Revoked = cur.Revoked || next.Revoked
	}
	// Bản giao dịch app gửi lên không có ân hạn, nên thiếu nghĩa là "không biết" chứ
	// không phải "đã hết".
	out.GraceExpiresAt = cur.GraceExpiresAt
	if next.GraceExpiresAt.After(cur.GraceExpiresAt) {
		out.GraceExpiresAt = next.GraceExpiresAt
	}
	return out
}

type Repo interface {
	// ByTransaction tra theo (platform, transactionID). Đây là khoá chống trùng
	// và chống một giao dịch được dùng cho nhiều tài khoản.
	//
	// Giao dịch của tài khoản đã xoá trả ErrAlreadyClaimed, KHÔNG phải "chưa thấy": nếu
	// không thì xoá rồi tạo lại tài khoản là chuyền được một lần mua cho người khác.
	ByTransaction(ctx context.Context, p Platform, txID string) (Entitlement, error)
	// Upsert ghi kết quả của Merge với bản đang có và trả về trạng thái sau khi ghi.
	// Đọc và ghi phải nằm trong một khoá: hai thông báo tới cùng lúc không được đè nhau.
	Upsert(ctx context.Context, e Entitlement) (Entitlement, error)
	OfUser(ctx context.Context, userID string) ([]Entitlement, error)
}

type Service struct {
	repo     Repo
	verifier ReceiptVerifier
	catalog  Catalog
	now      func() time.Time
	// accountExists nil thì coi như mọi tài khoản đều còn.
	accountExists func(ctx context.Context, userID string) (bool, error)
}

func NewService(repo Repo, v ReceiptVerifier, catalog Catalog, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	if catalog == nil {
		catalog = DefaultCatalog()
	}
	return &Service{repo: repo, verifier: v, catalog: catalog, now: now}
}

// SetAccountLookup cho biết một tài khoản còn tồn tại không. Cần cho hai việc: cấp gói
// ngay từ thông báo của store khi app chưa kịp gửi hoá đơn, và không khoá vĩnh viễn một
// thuê bao còn hạn vào tài khoản đã xoá.
func (s *Service) SetAccountLookup(f func(ctx context.Context, userID string) (bool, error)) {
	s.accountExists = f
}

// Redeem xác minh hoá đơn rồi cấp quyền lợi.
//
// Bốn lớp phòng thủ, mỗi lớp chặn một cách lạm dụng khác nhau:
//
//  1. Xác minh với store — chặn hoá đơn tự chế.
//  2. So mã tài khoản gắn lúc mua — chặn hoá đơn của người khác, kể cả khi người đó
//     chưa kịp nhận gói.
//  3. Khoá theo TransactionID — chặn phát lại để cộng dồn, và chặn một lần mua chia
//     cho nhiều tài khoản.
//  4. Merge theo thời điểm — chặn phát lại bản ký từ trước lúc hoàn tiền.
//
// Quyền lợi trả về có thể ĐÃ HẾT HẠN hoặc bị thu hồi: hoá đơn thật thì vẫn nhận để app
// đóng được giao dịch, chỉ là không cấp thêm gì.
func (s *Service) Redeem(ctx context.Context, userID string, platform Platform, receipt string) (Entitlement, error) {
	if userID == "" {
		return Entitlement{}, fmt.Errorf("thiếu userID")
	}

	p, err := s.verifier.Verify(ctx, platform, receipt)
	if err != nil {
		return Entitlement{}, fmt.Errorf("%w: %v", ErrReceiptInvalid, err)
	}
	if p.TransactionID == "" {
		return Entitlement{}, fmt.Errorf("%w: thiếu mã giao dịch", ErrReceiptInvalid)
	}
	if err := s.checkBuyer(ctx, userID, p); err != nil {
		return Entitlement{}, err
	}
	return s.apply(ctx, userID, p)
}

// checkBuyer từ chối hoá đơn mà người mua là một tài khoản khác còn tồn tại.
//
// Giao dịch chia sẻ trong gia đình được bỏ qua: nó phát hành riêng cho từng thành viên
// nên mã tài khoản, nếu có, là của người trả tiền.
func (s *Service) checkBuyer(ctx context.Context, userID string, p Purchase) error {
	// Apple chuẩn hoá UUID theo cách của họ, không cam kết giữ chữ hoa thường.
	if p.AccountToken == "" || p.FamilyShared || strings.EqualFold(p.AccountToken, userID) {
		return nil
	}
	if s.accountExists != nil {
		exists, err := s.accountExists(ctx, strings.ToLower(p.AccountToken))
		if err != nil {
			return err
		}
		if !exists {
			return nil
		}
	}
	return ErrAlreadyClaimed
}

func (s *Service) apply(ctx context.Context, userID string, p Purchase) (Entitlement, error) {
	product, ok := s.catalog[p.ProductID]
	if !ok {
		// Mã sản phẩm lạ có thể là hoá đơn của app khác, hoặc cấu hình store lệch
		// với server. Cả hai đều phải dừng lại chứ không đoán.
		return Entitlement{}, fmt.Errorf("%w: %q", ErrUnknownProduct, p.ProductID)
	}
	saved, err := s.repo.Upsert(ctx, Entitlement{
		UserID:         userID,
		Platform:       p.Platform,
		TransactionID:  p.TransactionID,
		ProductID:      p.ProductID,
		StorageBytes:   product.StorageBytes,
		ExpiresAt:      p.ExpiresAt,
		GraceExpiresAt: p.GraceExpiresAt,
		PurchasedAt:    p.PurchasedAt,
		SignedAt:       p.SignedAt,
		Revoked:        p.Revoked,
		UpdatedAt:      s.now(),
		BoughtByUser:   !p.FamilyShared && strings.EqualFold(p.AccountToken, userID),
	})
	if err != nil {
		return Entitlement{}, err
	}
	if saved.UserID != userID {
		return Entitlement{}, ErrAlreadyClaimed
	}
	return saved, nil
}

// Products liệt kê các gói, từ nhỏ tới lớn.
func (s *Service) Products() []Product {
	out := make([]Product, 0, len(s.catalog))
	for _, p := range s.catalog {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StorageBytes < out[j].StorageBytes })
	return out
}

// Active trả các gói đang có hiệu lực, lớn nhất đứng đầu, mỗi nhóm thuê bao một gói.
//
// KHÔNG cộng các gói trong cùng một nhóm: nâng từ 100 GB lên 1 TB là đổi gói chứ không
// phải mua thêm, và bản chia sẻ trong gia đình có thể chồng lên gói tự mua. Khác nhóm
// hoặc khác store thì là hai khoản tiền riêng nên vẫn cộng.
func (s *Service) Active(ctx context.Context, userID string) ([]Entitlement, error) {
	list, err := s.repo.OfUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	best := map[string]Entitlement{}
	for _, e := range list {
		if !e.ActiveAt(now) {
			continue
		}
		// Gói đã rút khỏi danh mục vẫn giữ quyền lợi, tính như một nhóm riêng.
		group := e.ProductID
		if p, ok := s.catalog[e.ProductID]; ok && p.Group != "" {
			group = p.Group
		}
		key := string(e.Platform) + "\x00" + group
		cur, ok := best[key]
		if !ok || e.StorageBytes > cur.StorageBytes ||
			(e.StorageBytes == cur.StorageBytes && e.Until().After(cur.Until())) {
			best[key] = e
		}
	}
	out := make([]Entitlement, 0, len(best))
	for _, e := range best {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StorageBytes != out[j].StorageBytes {
			return out[i].StorageBytes > out[j].StorageBytes
		}
		return out[i].Platform < out[j].Platform
	})
	return out, nil
}

// QuotaBytes tính hạn mức hiện tại của người dùng.
func (s *Service) QuotaBytes(ctx context.Context, userID string) (int64, error) {
	list, err := s.Active(ctx, userID)
	if err != nil {
		return 0, err
	}
	total := int64(FreeQuotaBytes)
	for _, e := range list {
		total += e.StorageBytes
	}
	return total, nil
}

// HasActive cho biết người dùng có quyền lợi mua còn hiệu lực.
func (s *Service) HasActive(ctx context.Context, userID string) (bool, error) {
	list, err := s.repo.OfUser(ctx, userID)
	if err != nil {
		return false, err
	}
	now := s.now()
	for _, e := range list {
		if e.ActiveAt(now) {
			return true, nil
		}
	}
	return false, nil
}

// HandleStoreNotification xử lý thông báo server-to-server của store.
//
// Bắt buộc phải có: gia hạn, hết hạn, hoàn tiền và huỷ đều xảy ra NGOÀI app.
// Nếu chỉ cập nhật quyền lợi lúc người dùng mở app, một người hoàn tiền rồi
// không mở app nữa sẽ giữ dung lượng vĩnh viễn.
func (s *Service) HandleStoreNotification(ctx context.Context, p Purchase) error {
	// Thông báo thử của store không kèm giao dịch nào.
	if p.TransactionID == "" {
		return nil
	}
	existing, err := s.repo.ByTransaction(ctx, p.Platform, p.TransactionID)
	// Giao dịch của tài khoản đã xoá: không còn ai để nhận, trả lỗi là bắt store
	// gửi lại mãi một thông báo vô ích.
	if errors.Is(err, ErrAlreadyClaimed) {
		return nil
	}
	known := err == nil
	if err != nil && !errors.Is(err, ErrEntitlementNotFound) {
		return err
	}
	if _, ours := s.catalog[p.ProductID]; !known && !ours {
		return nil
	}

	// Người bấm mua được ưu tiên hơn chủ cũ, xem Merge.
	if buyer := strings.ToLower(p.AccountToken); buyer != "" && !p.FamilyShared &&
		buyer != existing.UserID && s.accountExists != nil {
		exists, err := s.accountExists(ctx, buyer)
		if err != nil {
			return err
		}
		if exists {
			if _, err := s.apply(ctx, buyer, p); !errors.Is(err, ErrAlreadyClaimed) {
				return err
			}
		}
	}
	if !known {
		// Không biết của ai thì không cấp. Người dùng tự đồng bộ khi mở app.
		return nil
	}
	_, err = s.apply(ctx, existing.UserID, p)
	if errors.Is(err, ErrAlreadyClaimed) {
		// Vừa đổi chủ xen vào giữa, tức đã có bản mới hơn. Báo lỗi chỉ khiến store
		// gửi lại mãi.
		return nil
	}
	return err
}
