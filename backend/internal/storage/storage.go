// Package storage trừu tượng hoá nơi lưu ảnh, để người dùng tự chọn.
//
// Xem docs/adr/0002-auth-and-storage.md. Tóm tắt lý do: một buổi chụp là hơn
// 100GB RAW. Mặc định nhét toàn bộ vào hạ tầng của mình vừa đắt vừa không cần
// thiết — và với storefront ngoài Hoa Kỳ, bán dung lượng của mình còn mất 15-30%
// hoa hồng cho Apple. Cho người dùng dùng Drive của chính họ vừa rẻ hơn cho ta,
// vừa không phát sinh giao dịch số nào để Apple thu phí.
package storage

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

type ProviderID string

const (
	// ProviderDevice: ảnh ở lại trên thẻ nhớ và điện thoại. Không ai trả tiền
	// dung lượng. Đây là mặc định, khớp với kiến trúc "để ảnh trên thẻ" của ADR 0001.
	ProviderDevice ProviderID = "device"
	// ProviderManaged: hạ tầng của ta. Người dùng mua dung lượng.
	ProviderManaged ProviderID = "managed"
	// ProviderGoogleDrive: Drive của người dùng, scope drive.file.
	ProviderGoogleDrive ProviderID = "google_drive"
	// ProviderICloud: iCloud của người dùng.
	ProviderICloud ProviderID = "icloud"
)

// Capability mô tả nhà cung cấp làm được gì.
//
// Cùng khuôn mẫu với CameraCapability bên mobile, và cùng lý do: rẽ nhánh theo
// KHẢ NĂNG chứ không theo tên nhà cung cấp. Viết `if provider == ProviderICloud`
// rải rác trong code là cách chắc chắn để bỏ sót một nhánh khi thêm nhà cung cấp
// thứ năm.
type Capability string

const (
	// CapServerSideRender: server đọc được bytes, nên render RAW chất lượng cao
	// phía server khả dụng.
	//
	// KHÔNG phải nhà cung cấp nào cũng có. Với icloud và device, server không
	// bao giờ thấy file — bản xuất chất lượng cao phải render trên thiết bị hoặc
	// không có. Đây là khác biệt TÍNH NĂNG thật, phải hiển thị cho người dùng
	// thấy lúc họ chọn, không phải để họ phát hiện khi bấm xuất file.
	CapServerSideRender Capability = "serverSideRender"

	// CapEnforcedQuota: ta cưỡng chế được hạn mức. Chỉ đúng với managed —
	// với Drive và iCloud, hạn mức là chuyện giữa người dùng và Google/Apple.
	CapEnforcedQuota Capability = "enforcedQuota"

	// CapDurable: dữ liệu không biến mất khi người dùng thu hồi quyền hoặc hết
	// dung lượng ở dịch vụ bên thứ ba.
	CapDurable Capability = "durable"
)

var (
	ErrQuotaExceeded    = errors.New("vượt quá dung lượng")
	ErrNotLinked        = errors.New("chưa liên kết tài khoản lưu trữ")
	ErrUnsupported      = errors.New("nhà cung cấp không hỗ trợ thao tác này")
	ErrProviderNotFound = errors.New("không tìm thấy nhà cung cấp")
	ErrObjectNotFound   = errors.New("không tìm thấy file ở nơi lưu trữ")
	ErrKeyMismatch      = errors.New("file không thuộc về ảnh này")
)

// Target là chỉ dẫn để client tự upload.
//
// File KHÔNG đi qua Go API. Client upload thẳng lên nơi lưu trữ. Cho một NEF
// 60MB chảy qua handler sẽ giữ goroutine và băng thông của API server suốt thời
// gian upload; với hàng chục client đang tether cùng lúc thì đó là cách làm sập
// service.
type Target struct {
	Provider  ProviderID        `json:"provider"`
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers,omitempty"`
	Key       string            `json:"key"`
	ExpiresAt time.Time         `json:"expiresAt"`
}

// Usage là tình trạng dung lượng.
type Usage struct {
	Provider  ProviderID `json:"provider"`
	UsedBytes int64      `json:"usedBytes"`
	// LimitBytes = 0 nghĩa là KHÔNG BIẾT hoặc không áp dụng, không phải "bằng 0".
	// Với Drive và iCloud, ta chỉ đọc được nếu nhà cung cấp cho biết.
	LimitBytes int64 `json:"limitBytes"`
	Enforced   bool  `json:"enforced"`
}

func (u Usage) Remaining() int64 {
	if !u.Enforced || u.LimitBytes <= 0 {
		return -1 // không xác định
	}
	if r := u.LimitBytes - u.UsedBytes; r > 0 {
		return r
	}
	return 0
}

// UserPrefix là tiền tố chứa mọi object của một người dùng trên hạ tầng của ta.
func UserPrefix(userID string) string { return "users/" + userID + "/" }

// UploadSpec mô tả file sắp tải lên.
type UploadSpec struct {
	// Key do SERVER đặt: "<sessionId>/<imageId>/<tier><ext>".
	Key  string
	Size int64
	// Name là tên cho con người đọc. Chỉ có ý nghĩa ở nơi người dùng tự mở ra xem,
	// như Drive — ở đó mà file nào cũng tên "original.nef" thì vô dụng.
	Name string
	// Folder là thư mục hiển thị, dạng "2026-08-30 Minh & Lan/goc" (xem FolderPath).
	// Cùng lý do với Name: chỉ Drive dùng, nơi lưu trữ của ta bỏ qua.
	Folder string
}

type Provider interface {
	ID() ProviderID
	Capabilities() []Capability
	// Upload trả chỉ dẫn để client tự tải lên. KHÔNG kiểm tra hạn mức: provider
	// không biết upload này có thay thế một file cũ hay không, nên con số nó tính
	// ra sẽ sai. Tầng gọi kiểm tra.
	Upload(ctx context.Context, userID string, spec UploadSpec) (Target, error)
	// Confirm hỏi thẳng nơi lưu trữ rằng storageKey có tồn tại, thuộc về userID và
	// đúng là file đã cấp cho key hay không, rồi trả kích thước THẬT.
	//
	// Không ghi nhận dung lượng: việc đó phải nằm cùng giao dịch với bản ghi asset,
	// nếu không thì mỗi lần client retry lại cộng thêm một lần.
	Confirm(ctx context.Context, userID, key, storageKey string) (int64, error)
	// Download trả chỉ dẫn để client tự tải về.
	//
	// Trả Target chứ không phải một chuỗi URL: S3 ký sẵn quyền vào URL nên không
	// cần gì thêm, nhưng Google Drive KHÔNG có cơ chế URL ký sẵn — nó đòi header
	// Authorization. Ép cả hai vào kiểu string sẽ khiến Drive không cài được, và
	// phát hiện điều đó sau khi đã viết xong tầng gọi thì tốn hơn nhiều.
	Download(ctx context.Context, userID, key string) (Target, error)
	Delete(ctx context.Context, userID, key string) error
	Usage(ctx context.Context, userID string) (Usage, error)
}

func Has(p Provider, c Capability) bool {
	for _, got := range p.Capabilities() {
		if got == c {
			return true
		}
	}
	return false
}

// Registry chứa các nhà cung cấp đã cấu hình.
type Registry struct {
	providers map[ProviderID]Provider
}

func NewRegistry(ps ...Provider) *Registry {
	m := make(map[ProviderID]Provider, len(ps))
	for _, p := range ps {
		m[p.ID()] = p
	}
	return &Registry{providers: m}
}

func (r *Registry) Get(id ProviderID) (Provider, error) {
	p, ok := r.providers[id]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrProviderNotFound, id)
	}
	return p, nil
}

// Options mô tả các lựa chọn để hiển thị cho người dùng.
//
// Trả kèm capabilities chứ không chỉ tên: người dùng phải thấy được rằng chọn
// iCloud nghĩa là mất khả năng render phía server, TRƯỚC khi chọn.
type Option struct {
	Provider     ProviderID   `json:"provider"`
	Capabilities []Capability `json:"capabilities"`
	// Warning là cảnh báo phải hiển thị ngay tại màn hình chọn, không phải giấu
	// trong điều khoản sử dụng.
	Warning string `json:"warning,omitempty"`
}

// Options luôn có `device` đứng đầu, kể cả khi chưa cấu hình nhà cung cấp nào: nó
// không cần hạ tầng gì. Thứ tự cố định vì duyệt map của Go là ngẫu nhiên, và danh
// sách nhảy chỗ mỗi lần mở màn hình khiến người dùng bấm nhầm.
func (r *Registry) Options() []Option {
	out := []Option{{
		Provider:     ProviderDevice,
		Capabilities: []Capability{},
		Warning:      warningFor(ProviderDevice),
	}}
	ids := make([]ProviderID, 0, len(r.providers))
	for id := range r.providers {
		if id != ProviderDevice {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		if a, b := optionRank(ids[i]), optionRank(ids[j]); a != b {
			return a < b
		}
		return ids[i] < ids[j]
	})
	for _, id := range ids {
		out = append(out, Option{
			Provider:     id,
			Capabilities: r.providers[id].Capabilities(),
			Warning:      warningFor(id),
		})
	}
	return out
}

func optionRank(id ProviderID) int {
	switch id {
	case ProviderManaged:
		return 0
	case ProviderGoogleDrive:
		return 1
	default:
		return 2
	}
}

// MemSelection giữ lựa chọn nhà cung cấp trong bộ nhớ, cho chế độ chạy thử không
// có cơ sở dữ liệu.
type MemSelection struct {
	mu sync.Mutex
	m  map[string]ProviderID
}

func NewMemSelection() *MemSelection {
	return &MemSelection{m: map[string]ProviderID{}}
}

func (s *MemSelection) Selected(userID string) (ProviderID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.m[userID]; ok {
		return p, nil
	}
	return ProviderDevice, nil
}

func (s *MemSelection) Select(userID string, p ProviderID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[userID] = p
	return nil
}

// DeleteUser là phần của lựa chọn lưu trữ khi xoá tài khoản.
func (s *MemSelection) DeleteUser(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, userID)
	return nil
}

// warningFor trả cảnh báo cho các lựa chọn có rủi ro mất dữ liệu.
//
// Đây là yêu cầu sản phẩm, không phải trang trí: với Drive và iCloud, dữ liệu
// nằm ngoài tầm kiểm soát của app. Người dùng hết dung lượng, thu hồi quyền,
// hoặc xoá file trực tiếp thì ảnh biến mất và ta không làm gì được. Nói rõ lúc
// họ chọn là khác biệt giữa một sản phẩm trung thực và một vụ mất ảnh cưới.
func warningFor(id ProviderID) string {
	switch id {
	case ProviderGoogleDrive:
		return "Ảnh lưu trong Google Drive của bạn. Nếu bạn hết dung lượng Drive, " +
			"thu hồi quyền truy cập, hoặc xoá file trực tiếp trong Drive, ảnh sẽ " +
			"biến mất khỏi ứng dụng và không khôi phục được."
	case ProviderICloud:
		return "Ảnh lưu trong iCloud của bạn. Ứng dụng không đọc được file để kết " +
			"xuất chất lượng cao phía máy chủ, và ảnh sẽ mất nếu bạn hết dung lượng " +
			"iCloud hoặc xoá file trực tiếp."
	case ProviderDevice:
		return "Ảnh chỉ nằm trên thẻ nhớ và điện thoại. Mất máy hoặc mất thẻ là mất ảnh."
	default:
		return ""
	}
}
