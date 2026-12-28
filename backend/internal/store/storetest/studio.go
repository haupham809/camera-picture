package storetest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/store"
)

var studioBase = time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
var studioInviteSeq atomic.Int64

func newStudioInviteID() string {
	n := studioInviteSeq.Add(1)
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
}

func studioInvite(ownerID, role string) store.StudioInvite {
	return store.StudioInvite{
		ID: newStudioInviteID(), StudioOwnerID: ownerID, Role: store.StudioRole(role),
		TokenHash: []byte("hash:" + ownerID + ":" + role), CreatedBy: ownerID,
		MaxUses: 1, ExpiresAt: studioBase.Add(7 * 24 * time.Hour), CreatedAt: studioBase,
	}
}

func acceptStudio(t *testing.T, s store.Store, inv store.StudioInvite, userID string, now time.Time) store.StudioMember {
	t.Helper()
	m, err := s.AcceptStudioInvite(context.Background(), inv.TokenHash, userID, now)
	if err != nil {
		t.Fatalf("AcceptStudioInvite(%s): %v", userID, err)
	}
	return m
}

func testStudioInviteAcceptAndMembers(t *testing.T, s store.Store) {
	ctx := context.Background()
	owner, editor, viewer := newUserID(t, s), newUserID(t, s), newUserID(t, s)
	inv1 := studioInvite(owner, "editor")
	inv2 := studioInvite(owner, "viewer")
	inv2.ID = newStudioInviteID()
	inv2.TokenHash = append([]byte(nil), inv2.TokenHash...)
	inv2.TokenHash[0] = 'H'
	for _, inv := range []store.StudioInvite{inv1, inv2} {
		if err := s.CreateStudioInvite(ctx, inv, 20); err != nil {
			t.Fatalf("CreateStudioInvite: %v", err)
		}
	}
	now := studioBase.Add(time.Hour)
	m := acceptStudio(t, s, inv1, editor, now)
	if m.StudioOwnerID != owner || m.UserID != editor || m.Role != store.StudioRoleEditor {
		t.Fatalf("thành viên nhận được = %+v", m)
	}
	// Chấp nhận lại là idempotent: không tốn thêm lượt.
	again := acceptStudio(t, s, inv1, editor, now.Add(time.Minute))
	if again.Role != store.StudioRoleEditor {
		t.Fatalf("nhận lại = %+v", again)
	}
	acceptStudio(t, s, inv2, viewer, now)

	invites, err := s.ListStudioInvites(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	var got *store.StudioInvite
	for i := range invites {
		if invites[i].ID == inv1.ID {
			got = &invites[i]
		}
	}
	if got == nil || got.Uses != 1 || !bytes.Equal(got.TokenHash, inv1.TokenHash) {
		t.Fatalf("lời mời sau khi nhận = %+v", invites)
	}
	if other, err := s.ListStudioInvites(ctx, editor); err != nil || len(other) != 0 {
		t.Fatalf("studio khác thấy lời mời: %v %v", other, err)
	}

	members, err := s.ListStudioMembers(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	roles := map[string]store.StudioRole{}
	for _, mem := range members {
		roles[mem.UserID] = mem.Role
	}
	if len(members) != 3 || roles[owner] != store.StudioRoleOwner ||
		roles[editor] != store.StudioRoleEditor || roles[viewer] != store.StudioRoleViewer {
		t.Fatalf("danh sách thành viên = %+v", members)
	}
	// Studio khác không thấy thành viên này.
	if list, err := s.ListStudioMembers(ctx, editor); err != nil || len(list) != 0 {
		t.Fatalf("studio riêng của editor có thành viên lạ: %v %v", list, err)
	}
	if _, err := s.GetStudioMember(ctx, owner, newUserID(t, s)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("người ngoài GetStudioMember = %v, muốn ErrNotFound", err)
	}
	byUser, err := s.ListStudioMembershipsOfUser(ctx, editor)
	if err != nil || len(byUser) != 1 || byUser[0].StudioOwnerID != owner {
		t.Fatalf("ListStudioMembershipsOfUser(editor) = %+v, %v", byUser, err)
	}
}

func testStudioInviteLimitsAndLifetime(t *testing.T, s store.Store) {
	ctx := context.Background()
	owner := newUserID(t, s)
	u1, u2, u3 := newUserID(t, s), newUserID(t, s), newUserID(t, s)

	// Vai trò chủ không mời bằng link.
	badRole := studioInvite(owner, "owner")
	badRole.ID = newStudioInviteID()
	badRole.TokenHash = []byte("bad-role")
	if err := s.CreateStudioInvite(ctx, badRole, 10); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("mời vai trò owner = %v, muốn ErrInvalidInput", err)
	}

	// Trần lời mời còn hiệu lực.
	first := studioInvite(owner, "editor")
	if err := s.CreateStudioInvite(ctx, first, 1); err != nil {
		t.Fatal(err)
	}
	second := studioInvite(owner, "viewer")
	second.ID = newStudioInviteID()
	second.TokenHash = []byte("hash-second")
	if err := s.CreateStudioInvite(ctx, second, 1); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("vượt trần lời mời = %v, muốn ErrConflict", err)
	}

	// Hết hạn.
	expiredAt := studioBase.Add(8 * 24 * time.Hour)
	if _, err := s.AcceptStudioInvite(ctx, first.TokenHash, u1, expiredAt); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("lời mời hết hạn = %v, muốn ErrNotFound", err)
	}
	// Thu hồi idempotent, giữ nguyên thời điểm lần đầu; studio khác không thu hồi được.
	revokeAt := studioBase.Add(time.Hour)
	if err := s.RevokeStudioInvite(ctx, newUserID(t, s), first.ID, revokeAt); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("thu hồi bởi studio khác = %v", err)
	}
	if err := s.RevokeStudioInvite(ctx, owner, first.ID, revokeAt); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeStudioInvite(ctx, owner, first.ID, revokeAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	invites, _ := s.ListStudioInvites(ctx, owner)
	for _, inv := range invites {
		if inv.ID == first.ID {
			if inv.RevokedAt == nil || !inv.RevokedAt.Equal(revokeAt) {
				t.Fatalf("thời điểm thu hồi = %v, muốn %v", inv.RevokedAt, revokeAt)
			}
		}
	}
	if _, err := s.AcceptStudioInvite(ctx, first.TokenHash, u1, studioBase.Add(2*time.Hour)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("nhận lời mời đã thu hồi = %v, muốn ErrNotFound", err)
	}
	// Đã thu hồi thì không còn chiếm suất lời mời.
	second.CreatedAt = studioBase.Add(30 * time.Minute)
	second.ExpiresAt = studioBase.Add(48 * time.Hour)
	if err := s.CreateStudioInvite(ctx, second, 1); err != nil {
		t.Fatalf("tạo sau khi thu hồi: %v", err)
	}

	// Giới hạn số lần dùng.
	multi := studioInvite(owner, "viewer")
	multi.ID = newStudioInviteID()
	multi.TokenHash = []byte("hash-multi")
	multi.MaxUses = 2
	if err := s.CreateStudioInvite(ctx, multi, 10); err != nil {
		t.Fatal(err)
	}
	now := studioBase.Add(time.Hour)
	acceptStudio(t, s, multi, u1, now)
	acceptStudio(t, s, multi, u2, now)
	if _, err := s.AcceptStudioInvite(ctx, multi.TokenHash, u3, now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("lời mời hết lượt = %v, muốn ErrConflict", err)
	}
	// Người đã là thành viên chấp nhận lại không bị chặn bởi hết lượt.
	if _, err := s.AcceptStudioInvite(ctx, multi.TokenHash, u1, now); err != nil {
		t.Fatalf("thành viên nhận lại: %v", err)
	}
}

func testStudioMembershipConflict(t *testing.T, s store.Store) {
	ctx := context.Background()
	ownerA, ownerB := newUserID(t, s), newUserID(t, s)
	member, free, ownTeamUser := newUserID(t, s), newUserID(t, s), newUserID(t, s)

	invA := studioInvite(ownerA, "editor")
	if err := s.CreateStudioInvite(ctx, invA, 10); err != nil {
		t.Fatal(err)
	}
	acceptStudio(t, s, invA, member, studioBase.Add(time.Hour))

	invB := studioInvite(ownerB, "viewer")
	invB.ID = newStudioInviteID()
	invB.TokenHash = []byte("hash-b")
	if err := s.CreateStudioInvite(ctx, invB, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptStudioInvite(ctx, invB.TokenHash, member, studioBase.Add(2*time.Hour)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("người đã ở studio A nhận lời mời B = %v, muốn ErrConflict", err)
	}
	// Tài khoản gốc đang có thành viên thì không nhận lời mời studio khác.
	if _, err := s.AcceptStudioInvite(ctx, invB.TokenHash, ownerA, studioBase.Add(2*time.Hour)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("chủ studio có thành viên nhận lời mời khác = %v, muốn ErrConflict", err)
	}

	// Tài khoản gốc studio có thành viên không được bỏ đi.
	invOwn := studioInvite(ownTeamUser, "editor")
	invOwn.ID = newStudioInviteID()
	invOwn.TokenHash = []byte("hash-own")
	if err := s.CreateStudioInvite(ctx, invOwn, 10); err != nil {
		t.Fatal(err)
	}
	someone := newUserID(t, s)
	acceptStudio(t, s, invOwn, someone, studioBase.Add(time.Hour))
	if _, err := s.AcceptStudioInvite(ctx, invB.TokenHash, ownTeamUser, studioBase.Add(2*time.Hour)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("tài khoản đã neo studio riêng có thành viên = %v, muốn ErrConflict", err)
	}
	// Người chưa có gì thì nhận được.
	acceptStudio(t, s, invB, free, studioBase.Add(2*time.Hour))
}

func testStudioRolesAndInvariants(t *testing.T, s store.Store) {
	ctx := context.Background()
	owner, editor, viewer := newUserID(t, s), newUserID(t, s), newUserID(t, s)
	invE, invV := studioInvite(owner, "editor"), studioInvite(owner, "viewer")
	invV.ID = newStudioInviteID()
	invV.TokenHash = []byte("hash-v")
	for _, inv := range []store.StudioInvite{invE, invV} {
		if err := s.CreateStudioInvite(ctx, inv, 10); err != nil {
			t.Fatal(err)
		}
	}
	now := studioBase.Add(time.Hour)
	acceptStudio(t, s, invE, editor, now)
	acceptStudio(t, s, invV, viewer, now)

	if err := s.SetStudioMemberRole(ctx, owner, editor, viewer, store.StudioRoleViewer, now); !errors.Is(err, store.ErrForbidden) {
		t.Fatalf("editor đổi vai trò = %v, muốn ErrForbidden", err)
	}
	if err := s.SetStudioMemberRole(ctx, owner, owner, owner, store.StudioRoleEditor, now); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("tự đổi vai trò = %v, muốn ErrInvalidInput", err)
	}
	if err := s.SetStudioMemberRole(ctx, owner, owner, newUserID(t, s), store.StudioRoleEditor, now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("đổi vai trò người ngoài = %v, muốn ErrNotFound", err)
	}
	if err := s.SetStudioMemberRole(ctx, owner, owner, viewer, store.StudioRole("boss"), now); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("vai trò lạ = %v, muốn ErrInvalidInput", err)
	}
	if err := s.SetStudioMemberRole(ctx, owner, owner, viewer, store.StudioRoleEditor, now); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.GetStudioMember(ctx, owner, viewer); m.Role != store.StudioRoleEditor {
		t.Fatalf("vai trò mới = %v", m.Role)
	}

	if err := s.RemoveStudioMember(ctx, owner, editor, viewer); !errors.Is(err, store.ErrForbidden) {
		t.Fatalf("editor xoá thành viên = %v, muốn ErrForbidden", err)
	}
	if err := s.RemoveStudioMember(ctx, owner, owner, owner); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("chủ xoá tài khoản gốc = %v, muốn ErrConflict", err)
	}
	if err := s.RemoveStudioMember(ctx, owner, owner, newUserID(t, s)); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("xoá người ngoài = %v, muốn ErrNotFound", err)
	}

	// Chuyển quyền chủ: trong cùng bước, người cũ thành editor, người mới thành owner.
	if err := s.TransferStudioOwnership(ctx, owner, owner, newUserID(t, s), now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("chuyển cho người ngoài = %v, muốn ErrNotFound", err)
	}
	if err := s.TransferStudioOwnership(ctx, owner, owner, owner, now); !errors.Is(err, store.ErrInvalidInput) {
		t.Fatalf("chuyển cho chính mình = %v, muốn ErrInvalidInput", err)
	}
	if err := s.TransferStudioOwnership(ctx, owner, editor, viewer, now); !errors.Is(err, store.ErrForbidden) {
		t.Fatalf("editor chuyển quyền chủ = %v, muốn ErrForbidden", err)
	}
	if err := s.TransferStudioOwnership(ctx, owner, owner, editor, now); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.GetStudioMember(ctx, owner, owner); m.Role != store.StudioRoleEditor {
		t.Fatalf("cựu chủ = %v, muốn editor", m.Role)
	}
	if m, _ := s.GetStudioMember(ctx, owner, editor); m.Role != store.StudioRoleOwner {
		t.Fatalf("chủ mới = %v, muốn owner", m.Role)
	}
	// Tài khoản gốc vẫn không xoá được, dù vai trò đã hạ.
	if err := s.RemoveStudioMember(ctx, owner, editor, owner); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("chủ mới xoá tài khoản gốc = %v, muốn ErrConflict", err)
	}
	// Chủ duy nhất không tự xoá được.
	if err := s.RemoveStudioMember(ctx, owner, editor, editor); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("chủ cuối tự xoá = %v, muốn ErrConflict", err)
	}
	// Cựu chủ không còn quản lý được studio.
	if err := s.RemoveStudioMember(ctx, owner, owner, viewer); !errors.Is(err, store.ErrForbidden) {
		t.Fatalf("cựu chủ xoá thành viên = %v, muốn ErrForbidden", err)
	}
	if err := s.RemoveStudioMember(ctx, owner, editor, viewer); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetStudioMember(ctx, owner, viewer); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("thành viên đã xoá vẫn còn: %v", err)
	}
	// Chỉ còn tài khoản gốc (editor) + chủ mới -> xoá chủ mới bị chặn vì là chủ cuối.
	if err := s.RemoveStudioMember(ctx, owner, editor, editor); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("xoá chủ cuối = %v", err)
	}
}

func testStudioConcurrentAccept(t *testing.T, s store.Store) {
	ctx := context.Background()
	owner := newUserID(t, s)
	inv := studioInvite(owner, "editor")
	inv.ID = newStudioInviteID()
	inv.TokenHash = []byte("hash-race")
	inv.MaxUses = 2
	if err := s.CreateStudioInvite(ctx, inv, 10); err != nil {
		t.Fatal(err)
	}
	const n = 8
	users := make([]string, n)
	for i := range users {
		users[i] = newUserID(t, s)
	}
	now := studioBase.Add(time.Hour)
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range users {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = s.AcceptStudioInvite(ctx, inv.TokenHash, users[i], now)
		}(i)
	}
	wg.Wait()
	ok, conflict, other := 0, 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, store.ErrConflict):
			conflict++
		default:
			other++
			t.Errorf("lỗi lạ: %v", err)
		}
	}
	if ok != 2 || conflict != n-2 || other != 0 {
		t.Fatalf("ok=%d conflict=%d other=%d, muốn 2/%d/0", ok, conflict, other, n-2)
	}
	invites, _ := s.ListStudioInvites(ctx, owner)
	for _, got := range invites {
		if got.ID == inv.ID && got.Uses != 2 {
			t.Fatalf("uses = %d, muốn 2", got.Uses)
		}
	}
	members, _ := s.ListStudioMembers(ctx, owner)
	if len(members) != 3 { // chủ + 2 người nhận thành công
		t.Fatalf("số thành viên = %d, muốn 3", len(members))
	}
}

func testStudioIsolation(t *testing.T, s store.Store) {
	ctx := context.Background()
	ownerA, ownerB := newUserID(t, s), newUserID(t, s)
	member := newUserID(t, s)
	invA := studioInvite(ownerA, "viewer")
	invA.ID = newStudioInviteID()
	invA.TokenHash = []byte("hash-iso")
	if err := s.CreateStudioInvite(ctx, invA, 10); err != nil {
		t.Fatal(err)
	}
	acceptStudio(t, s, invA, member, studioBase.Add(time.Hour))

	if _, err := s.GetStudioMember(ctx, ownerB, member); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("studio B thấy thành viên studio A: %v", err)
	}
	if list, _ := s.ListStudioMembers(ctx, ownerB); len(list) != 0 {
		t.Fatalf("studio B có thành viên: %+v", list)
	}
	if err := s.RemoveStudioMember(ctx, ownerB, ownerB, member); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("studio B xoá thành viên studio A = %v, muốn ErrNotFound", err)
	}
	if err := s.SetStudioMemberRole(ctx, ownerB, ownerB, member, store.StudioRoleOwner, storeBaseAdd()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("studio B đổi vai trò của studio A = %v, muốn ErrNotFound", err)
	}
	// Studio A vẫn nguyên vẹn.
	if m, err := s.GetStudioMember(ctx, ownerA, member); err != nil || m.Role != store.StudioRoleViewer {
		t.Fatalf("studio A bị động: %+v %v", m, err)
	}
}

func storeBaseAdd() time.Time { return studioBase.Add(2 * time.Hour) }
