package store

import (
	"context"
	"fmt"
	"time"
)

// StudioRole là vai trò của một tài khoản trong studio.
type StudioRole string

const (
	StudioRoleOwner  StudioRole = "owner"
	StudioRoleEditor StudioRole = "editor"
	StudioRoleViewer StudioRole = "viewer"
)

func (r StudioRole) Valid() bool {
	switch r {
	case StudioRoleOwner, StudioRoleEditor, StudioRoleViewer:
		return true
	}
	return false
}

// StudioInviteMinMaxUses/MaxStudioInviteUses chặn một link mời dùng vô hạn lần.
const (
	MaxStudioInviteUses = 100
	MaxStudioMembers    = 50
)

// StudioMember là một dòng trong studio_members.
type StudioMember struct {
	StudioOwnerID string
	UserID        string
	Role          StudioRole
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// StudioInvite là một lời mời bằng link. Token chỉ lưu dạng băm.
type StudioInvite struct {
	ID            string
	StudioOwnerID string
	Role          StudioRole
	TokenHash     []byte
	CreatedBy     string
	MaxUses       int
	Uses          int
	ExpiresAt     time.Time
	CreatedAt     time.Time
	RevokedAt     *time.Time
}

// Active cho biết link còn nhận được người mới tại thời điểm now.
func (i StudioInvite) Active(now time.Time) bool {
	return i.RevokedAt == nil && now.Before(i.ExpiresAt) && i.Uses < i.MaxUses
}

// Validate kiểm tra lời mời trước khi lưu, để hai bản lưu trữ từ chối giống nhau.
func (i StudioInvite) Validate() error {
	if i.ID == "" || i.StudioOwnerID == "" || i.CreatedBy == "" || len(i.TokenHash) == 0 {
		return fmt.Errorf("%w: lời mời thiếu trường bắt buộc", ErrInvalidInput)
	}
	if i.Role != StudioRoleEditor && i.Role != StudioRoleViewer {
		return fmt.Errorf("%w: lời mời chỉ nhận vai trò editor hoặc viewer", ErrInvalidInput)
	}
	if i.MaxUses < 1 || i.MaxUses > MaxStudioInviteUses {
		return fmt.Errorf("%w: maxUses phải trong khoảng 1..%d", ErrInvalidInput, MaxStudioInviteUses)
	}
	if !i.ExpiresAt.After(i.CreatedAt) {
		return fmt.Errorf("%w: expiresAt phải sau createdAt", ErrInvalidInput)
	}
	return nil
}

// StudioStore là phần studio của Store. Tách interface nhỏ để tầng phân quyền chỉ
// phụ thuộc đúng những gì nó cần.
type StudioStore interface {
	// GetStudioMember trả ErrNotFound khi không có dòng tường minh. Tài khoản gốc
	// của studio mà chưa có dòng nào được tầng phân quyền coi là chủ.
	GetStudioMember(ctx context.Context, studioOwnerID, userID string) (StudioMember, error)
	// ListStudioMembers trả các dòng tường minh của studio, cũ trước mới sau.
	ListStudioMembers(ctx context.Context, studioOwnerID string) ([]StudioMember, error)
	// ListStudioMembershipsOfUser trả mọi dòng có user_id bằng userID, kể cả dòng
	// của tài khoản gốc trong studio riêng.
	ListStudioMembershipsOfUser(ctx context.Context, userID string) ([]StudioMember, error)

	// CreateStudioInvite chèn lời mời, chặn trần maxActive lời mời còn hiệu lực.
	// Chỉ nhận vai trò editor hoặc viewer.
	CreateStudioInvite(ctx context.Context, inv StudioInvite, maxActive int) error
	ListStudioInvites(ctx context.Context, studioOwnerID string) ([]StudioInvite, error)
	// RevokeStudioInvite idempotent: thu hồi lần hai giữ nguyên thời điểm lần đầu.
	// Không tồn tại hoặc của studio khác trả ErrNotFound.
	RevokeStudioInvite(ctx context.Context, studioOwnerID, inviteID string, at time.Time) error
	// AcceptStudioInvite tiêu một lượt lời mời và thêm thành viên trong CÙNG giao
	// dịch. Đã là thành viên của studio này thì trả lại dòng hiện có (idempotent,
	// không tốn thêm lượt). Lời mời không tồn tại/thu hồi/hết hạn trả ErrNotFound;
	// hết lượt hoặc người dùng đã ở studio khác trả ErrConflict.
	AcceptStudioInvite(ctx context.Context, tokenHash []byte, userID string, now time.Time) (StudioMember, error)

	// SetStudioMemberRole đổi vai trò một thành viên. Chỉ chủ gọi được; không để
	// studio mất chủ cuối cùng. Lỗi: ErrForbidden (không phải chủ), ErrNotFound
	// (không có thành viên), ErrConflict (vi phạm bất biến), ErrInvalidInput.
	SetStudioMemberRole(ctx context.Context, studioOwnerID, actorID, targetID string, role StudioRole, at time.Time) error
	// RemoveStudioMember xoá thành viên. Không xoá được tài khoản gốc (neo dữ liệu)
	// và không xoá được chủ cuối cùng.
	RemoveStudioMember(ctx context.Context, studioOwnerID, actorID, targetID string) error
	// TransferStudioOwnership chuyển vai trò chủ sang target và hạ actor xuống
	// editor trong cùng một bước, nên không có khoảnh khắc studio không có chủ.
	TransferStudioOwnership(ctx context.Context, studioOwnerID, actorID, targetID string, at time.Time) error
}

// studioAnchorQueries thu gọn các câu kiểm tra dùng chung: tài khoản gốc được neo.
// Không dùng vì hai bản lưu trữ khác SQL; giữ chú thích hành vi hợp đồng ở interface.
