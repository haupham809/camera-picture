package memory

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/hauph/camera/backend/internal/store"
)

func cloneStudioMember(m store.StudioMember) store.StudioMember { return m }

func cloneStudioInvite(inv store.StudioInvite) store.StudioInvite {
	inv.TokenHash = append([]byte(nil), inv.TokenHash...)
	if inv.RevokedAt != nil {
		t := *inv.RevokedAt
		inv.RevokedAt = &t
	}
	return inv
}

func (s *Store) GetStudioMember(_ context.Context, studioOwnerID, userID string) (store.StudioMember, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	members := s.studioMembers[studioOwnerID]
	if members == nil {
		return store.StudioMember{}, store.ErrNotFound
	}
	m, ok := members[userID]
	if !ok {
		return store.StudioMember{}, store.ErrNotFound
	}
	return cloneStudioMember(m), nil
}

func (s *Store) ListStudioMembers(_ context.Context, studioOwnerID string) ([]store.StudioMember, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.StudioMember{}
	for _, m := range s.studioMembers[studioOwnerID] {
		out = append(out, cloneStudioMember(m))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].UserID < out[j].UserID
	})
	return out, nil
}

func (s *Store) ListStudioMembershipsOfUser(_ context.Context, userID string) ([]store.StudioMember, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.StudioMember{}
	for _, members := range s.studioMembers {
		if m, ok := members[userID]; ok {
			out = append(out, cloneStudioMember(m))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StudioOwnerID != out[j].StudioOwnerID {
			return out[i].StudioOwnerID < out[j].StudioOwnerID
		}
		return out[i].UserID < out[j].UserID
	})
	return out, nil
}

func (s *Store) CreateStudioInvite(_ context.Context, inv store.StudioInvite, maxActive int) error {
	if err := inv.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.studioInvites[inv.ID]; exists {
		return fmt.Errorf("%w: id lời mời đã tồn tại", store.ErrConflict)
	}
	n := 0
	for _, other := range s.studioInvites {
		if bytes.Equal(other.TokenHash, inv.TokenHash) {
			return fmt.Errorf("%w: token lời mời đã tồn tại", store.ErrConflict)
		}
		if other.StudioOwnerID == inv.StudioOwnerID && other.Active(inv.CreatedAt) {
			n++
		}
	}
	if maxActive > 0 && n >= maxActive {
		return fmt.Errorf("%w: đã đạt giới hạn lời mời còn hiệu lực", store.ErrConflict)
	}
	inv.Uses = 0
	inv.RevokedAt = nil
	s.studioInvites[inv.ID] = cloneStudioInvite(inv)
	return nil
}

func (s *Store) ListStudioInvites(_ context.Context, studioOwnerID string) ([]store.StudioInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []store.StudioInvite{}
	for _, inv := range s.studioInvites {
		if inv.StudioOwnerID == studioOwnerID {
			out = append(out, cloneStudioInvite(inv))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func (s *Store) RevokeStudioInvite(_ context.Context, studioOwnerID, inviteID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, ok := s.studioInvites[inviteID]
	if !ok || inv.StudioOwnerID != studioOwnerID {
		return store.ErrNotFound
	}
	if inv.RevokedAt == nil {
		t := at
		inv.RevokedAt = &t
		s.studioInvites[inviteID] = cloneStudioInvite(inv)
	}
	return nil
}

// ensureAnchorLocked đảm bảo tài khoản gốc có dòng tường minh trước khi studio
// có thành viên, để vai trò của nó đổi được mà dữ liệu vẫn neo đúng chỗ.
func (s *Store) ensureAnchorLocked(studioOwnerID string) map[string]store.StudioMember {
	if s.studioMembers[studioOwnerID] == nil {
		s.studioMembers[studioOwnerID] = map[string]store.StudioMember{}
	}
	members := s.studioMembers[studioOwnerID]
	if _, ok := members[studioOwnerID]; !ok {
		now := s.now()
		members[studioOwnerID] = store.StudioMember{
			StudioOwnerID: studioOwnerID, UserID: studioOwnerID,
			Role: store.StudioRoleOwner, CreatedAt: now, UpdatedAt: now,
		}
	}
	return members
}

func (s *Store) AcceptStudioInvite(_ context.Context, tokenHash []byte, userID string, now time.Time) (store.StudioMember, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *store.StudioInvite
	for _, inv := range s.studioInvites {
		if bytes.Equal(inv.TokenHash, tokenHash) {
			cp := cloneStudioInvite(inv)
			found = &cp
			break
		}
	}
	if found == nil || found.RevokedAt != nil || !now.Before(found.ExpiresAt) {
		return store.StudioMember{}, store.ErrNotFound
	}
	members := s.ensureAnchorLocked(found.StudioOwnerID)
	if existing, ok := members[userID]; ok {
		return cloneStudioMember(existing), nil
	}
	if found.Uses >= found.MaxUses {
		return store.StudioMember{}, fmt.Errorf("%w: lời mời đã hết lượt", store.ErrConflict)
	}
	// Một tài khoản chỉ tham gia một studio của người khác. Nếu đang neo một studio
	// riêng có thành viên thì không rời đi để tránh bỏ rơi nhóm đó.
	for ownerID, rows := range s.studioMembers {
		if ownerID == found.StudioOwnerID {
			continue
		}
		if _, ok := rows[userID]; ok && ownerID != userID {
			return store.StudioMember{}, fmt.Errorf("%w: tài khoản đã ở một studio khác", store.ErrConflict)
		}
		if ownerID == userID {
			for uid := range rows {
				if uid != userID {
					return store.StudioMember{}, fmt.Errorf("%w: studio riêng của tài khoản đã có thành viên", store.ErrConflict)
				}
			}
		}
	}
	if len(members) >= store.MaxStudioMembers {
		return store.StudioMember{}, fmt.Errorf("%w: studio đã đủ %d thành viên", store.ErrConflict, store.MaxStudioMembers)
	}
	found.Uses++
	s.studioInvites[found.ID] = cloneStudioInvite(*found)
	m := store.StudioMember{
		StudioOwnerID: found.StudioOwnerID, UserID: userID, Role: found.Role,
		CreatedAt: now, UpdatedAt: now,
	}
	members[userID] = m
	return cloneStudioMember(m), nil
}

func (s *Store) SetStudioMemberRole(_ context.Context, studioOwnerID, actorID, targetID string, role store.StudioRole, at time.Time) error {
	if !role.Valid() {
		return fmt.Errorf("%w: vai trò không hợp lệ", store.ErrInvalidInput)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	members := s.ensureAnchorLocked(studioOwnerID)
	actorRole, ok := studioActorRole(members, studioOwnerID, actorID)
	if !ok || actorRole != store.StudioRoleOwner {
		return store.ErrForbidden
	}
	target, ok := members[targetID]
	if !ok {
		return store.ErrNotFound
	}
	if targetID == actorID {
		return fmt.Errorf("%w: không tự đổi vai trò của mình — hãy dùng chuyển quyền chủ", store.ErrInvalidInput)
	}
	if target.Role == role {
		return nil
	}
	if target.Role == store.StudioRoleOwner && role != store.StudioRoleOwner && studioOwnerCounts(members) <= 1 {
		return fmt.Errorf("%w: studio phải còn ít nhất một chủ", store.ErrConflict)
	}
	target.Role, target.UpdatedAt = role, at
	members[targetID] = target
	return nil
}

func (s *Store) RemoveStudioMember(_ context.Context, studioOwnerID, actorID, targetID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	members := s.ensureAnchorLocked(studioOwnerID)
	actorRole, ok := studioActorRole(members, studioOwnerID, actorID)
	if !ok || actorRole != store.StudioRoleOwner {
		return store.ErrForbidden
	}
	target, ok := members[targetID]
	if !ok {
		return store.ErrNotFound
	}
	if targetID == studioOwnerID {
		return fmt.Errorf("%w: không thể xoá tài khoản gốc của studio", store.ErrConflict)
	}
	if target.Role == store.StudioRoleOwner && studioOwnerCounts(members) <= 1 {
		return fmt.Errorf("%w: studio phải còn ít nhất một chủ", store.ErrConflict)
	}
	delete(members, targetID)
	if len(members) == 1 {
		// Chỉ còn tài khoản gốc: trở về studio cá nhân, không cần dòng tường minh.
		if m, ok := members[studioOwnerID]; ok && m.Role == store.StudioRoleOwner {
			delete(s.studioMembers, studioOwnerID)
		}
	}
	return nil
}

func (s *Store) TransferStudioOwnership(_ context.Context, studioOwnerID, actorID, targetID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	members := s.ensureAnchorLocked(studioOwnerID)
	actorRole, ok := studioActorRole(members, studioOwnerID, actorID)
	if !ok || actorRole != store.StudioRoleOwner {
		return store.ErrForbidden
	}
	if targetID == actorID {
		return fmt.Errorf("%w: không thể chuyển quyền chủ cho chính mình", store.ErrInvalidInput)
	}
	target, ok := members[targetID]
	if !ok {
		return store.ErrNotFound
	}
	target.Role, target.UpdatedAt = store.StudioRoleOwner, at
	members[targetID] = target
	// Hạ người chuyển xuống editor trong cùng bước; nếu là tài khoản gốc thì vẫn
	// còn dòng thành viên nên dữ liệu không bị mồ côi.
	actor := members[actorID]
	actor.Role, actor.UpdatedAt = store.StudioRoleEditor, at
	members[actorID] = actor
	return nil
}

func (s *Store) deleteUserStudioRows(userID string) {
	for ownerID, members := range s.studioMembers {
		if ownerID == userID {
			delete(s.studioMembers, ownerID)
			continue
		}
		delete(members, userID)
	}
	for id, inv := range s.studioInvites {
		if inv.StudioOwnerID == userID || inv.CreatedBy == userID {
			delete(s.studioInvites, id)
		}
	}
}

func studioActorRole(members map[string]store.StudioMember, studioOwnerID, actorID string) (store.StudioRole, bool) {
	if m, ok := members[actorID]; ok {
		return m.Role, true
	}
	if actorID == studioOwnerID {
		return store.StudioRoleOwner, true
	}
	return "", false
}

func studioOwnerCounts(members map[string]store.StudioMember) int {
	n := 0
	for _, m := range members {
		if m.Role == store.StudioRoleOwner {
			n++
		}
	}
	return n
}
