// Package authz là ĐIỂM DUY NHẤT quyết định ai được làm gì với tài nguyên của một
// studio. Handler không tự so userID với chủ tài nguyên: mọi route đi qua đây.
//
// Hai kết quả lỗi có chủ ý:
//   - Người ngoài studio nhận ErrNotFound (handler trả 404), không lộ tài nguyên
//     có tồn tại hay không.
//   - Thành viên thật nhưng vai trò không đủ nhận ErrForbidden (handler trả 403
//     forbidden). Họ đã biết studio/tài nguyên tồn tại, nên 403 nói đúng lý do;
//     dùng lại mã ErrCodeForbidden đã có trong protocol thay vì thêm mã mới.
package authz

import (
	"context"
	"errors"
	"sort"

	"github.com/hauph/camera/backend/internal/store"
)

type Role = store.StudioRole

const (
	RoleOwner  = store.StudioRoleOwner
	RoleEditor = store.StudioRoleEditor
	RoleViewer = store.StudioRoleViewer
)

// Action là nhóm thao tác mà ma trận quyền phân biệt.
type Action string

const (
	// ActionRead: xem danh sách, nội dung, tải ảnh, đọc lịch sử, xem link/feedback.
	ActionRead Action = "read"
	// ActionWrite: tạo/sửa/xoá buổi chụp, ảnh, chỉnh sửa, tải asset.
	ActionWrite Action = "write"
	// ActionExport: xếp việc xuất ảnh phía máy chủ.
	ActionExport Action = "export"
	// ActionShareManage: tạo/thu hồi link album, logo, mở lại bản chốt, truy vết.
	ActionShareManage Action = "share_manage"
	// ActionPresetManage: tạo/đổi tên/xoá preset của studio.
	ActionPresetManage Action = "preset_manage"
	// ActionStudioManage: mời, đổi vai trò, xoá thành viên, chuyển quyền chủ.
	ActionStudioManage Action = "studio_manage"
	// ActionFinanceRead: xem báo cáo doanh thu/kinh doanh của studio. Chỉ chủ
	// studio: editor/viewer không thấy số tiền thu, công nợ và cọc.
	ActionFinanceRead Action = "finance_read"
)

var (
	ErrNotFound  = store.ErrNotFound
	ErrForbidden = store.ErrForbidden
)

// Allowed là ma trận quyền duy nhất của tính năng nhóm.
func Allowed(role Role, action Action) bool {
	switch action {
	case ActionRead:
		return role == RoleOwner || role == RoleEditor || role == RoleViewer
	case ActionWrite, ActionExport, ActionShareManage, ActionPresetManage:
		return role == RoleOwner || role == RoleEditor
	case ActionStudioManage, ActionFinanceRead:
		return role == RoleOwner
	}
	return false
}

// Authorizer đọc quan hệ studio từ store và trả vai trò hiệu lực.
type Authorizer struct {
	s store.Store
}

func New(s store.Store) *Authorizer { return &Authorizer{s: s} }

// Role trả vai trò của actor trong studio của ownerID. Tài khoản gốc (actorID ==
// ownerID) mặc định là chủ khi chưa có dòng tường minh; đã có dòng thì dòng đó
// quyết định (chuyển quyền chủ hạ tài khoản gốc xuống editor).
func (a *Authorizer) Role(ctx context.Context, actorID, ownerID string) (Role, error) {
	m, err := a.s.GetStudioMember(ctx, ownerID, actorID)
	if err == nil {
		return m.Role, nil
	}
	if errors.Is(err, store.ErrNotFound) && actorID == ownerID {
		return RoleOwner, nil
	}
	if errors.Is(err, store.ErrNotFound) {
		return "", ErrNotFound
	}
	return "", err
}

// Authorize kiểm actor có vai trò đủ cho action trên studio của ownerID không.
func (a *Authorizer) Authorize(ctx context.Context, actorID, ownerID string, action Action) (Role, error) {
	role, err := a.Role(ctx, actorID, ownerID)
	if err != nil {
		return "", err
	}
	if !Allowed(role, action) {
		return role, ErrForbidden
	}
	return role, nil
}

// ActiveStudio trả studio mà actor đang thao tác: studio đã tham gia (nếu có),
// ngược lại là studio riêng của actor. Dữ liệu tạo mới đi vào studio này.
func (a *Authorizer) ActiveStudio(ctx context.Context, actorID string) (string, Role, error) {
	rows, err := a.s.ListStudioMembershipsOfUser(ctx, actorID)
	if err != nil {
		return "", "", err
	}
	for _, m := range rows {
		if m.StudioOwnerID != actorID {
			return m.StudioOwnerID, m.Role, nil
		}
	}
	own := RoleOwner
	for _, m := range rows {
		if m.StudioOwnerID == actorID {
			own = m.Role
		}
	}
	return actorID, own, nil
}

// AuthorizeActive kiểm quyền trên studio đang thao tác và trả chủ tài khoản của nó.
func (a *Authorizer) AuthorizeActive(ctx context.Context, actorID string, action Action) (string, Role, error) {
	ownerID, role, err := a.ActiveStudio(ctx, actorID)
	if err != nil {
		return "", "", err
	}
	if !Allowed(role, action) {
		return ownerID, role, ErrForbidden
	}
	return ownerID, role, nil
}

// VisibleOwners là các studio mà actor có quan hệ (riêng + đã tham gia). Quyền
// trên từng studio vẫn phải kiểm bằng Authorize/Allowed.
func (a *Authorizer) VisibleOwners(ctx context.Context, actorID string) ([]string, error) {
	rows, err := a.s.ListStudioMembershipsOfUser(ctx, actorID)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{actorID: true}
	out := []string{actorID}
	for _, m := range rows {
		if !seen[m.StudioOwnerID] {
			seen[m.StudioOwnerID] = true
			out = append(out, m.StudioOwnerID)
		}
	}
	sort.Strings(out)
	return out, nil
}

// OwnersWithAction trả các chủ studio trong VisibleOwners mà vai trò hiện tại đủ
// cho action. Dùng cho các tài nguyên chỉ tra được theo id (job xuất, preset).
func (a *Authorizer) OwnersWithAction(ctx context.Context, actorID string, action Action) ([]string, error) {
	owners, err := a.VisibleOwners(ctx, actorID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(owners))
	for _, ownerID := range owners {
		role, err := a.Role(ctx, actorID, ownerID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if Allowed(role, action) {
			out = append(out, ownerID)
		}
	}
	return out, nil
}

// AuthorizeSession lấy buổi chụp và kiểm quyền trên studio sở hữu nó.
// Không tồn tại, của studio khác, hoặc actor là người ngoài đều là ErrNotFound.
func (a *Authorizer) AuthorizeSession(ctx context.Context, actorID, sessionID string, action Action) (store.Session, Role, error) {
	sess, err := a.s.GetSession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.Session{}, "", ErrNotFound
		}
		return store.Session{}, "", err
	}
	role, err := a.Authorize(ctx, actorID, sess.UserID, action)
	if err != nil {
		return store.Session{}, "", err
	}
	return sess, role, nil
}

// AuthorizeImage lấy chủ studio qua buổi chụp của ảnh rồi kiểm quyền.
func (a *Authorizer) AuthorizeImage(ctx context.Context, actorID, imageID string, action Action) (sessionID, ownerID string, role Role, err error) {
	sessionID, err = a.s.SessionOfImage(ctx, imageID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", "", "", ErrNotFound
		}
		return "", "", "", err
	}
	sess, role, err := a.AuthorizeSession(ctx, actorID, sessionID, action)
	if err != nil {
		return "", "", "", err
	}
	return sessionID, sess.UserID, role, nil
}
