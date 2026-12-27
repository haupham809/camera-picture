package audit_test

import (
	"fmt"
	"testing"

	"github.com/hauph/camera/backend/internal/audit"
	"github.com/hauph/camera/backend/internal/audit/audittest"
)

// Bản in-memory chạy qua ĐÚNG bộ test tuân thủ mà bản Postgres chạy.
func TestConformance(t *testing.T) {
	users := 0
	audittest.Run(t, func(t *testing.T) (audit.Repo, func() string) {
		return audit.NewMemRepo(), func() string {
			users++
			return fmt.Sprintf("user-%d", users)
		}
	})
}

// DeleteUser là phần dọn khi xoá tài khoản ở chế độ không có Postgres: xoá nhật ký
// của đúng người đó, không đụng người khác.
func TestDeleteUserRemovesOnlyTheirEvents(t *testing.T) {
	ctx := t.Context()
	repo := audit.NewMemRepo()
	for i, uid := range []string{"u-an", "u-an", "u-binh"} {
		ev := audit.Event{ID: fmt.Sprintf("%s-%d", uid, i), UserID: uid, Action: audit.ActionSignIn}
		if err := repo.Add(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.DeleteUser(ctx, "u-an"); err != nil {
		t.Fatal(err)
	}
	gone, err := repo.List(ctx, "u-an", 10, nil)
	if err != nil || len(gone) != 0 {
		t.Errorf("u-an còn %d sự kiện (err=%v), muốn 0", len(gone), err)
	}
	stays, err := repo.List(ctx, "u-binh", 10, nil)
	if err != nil || len(stays) != 1 {
		t.Errorf("u-binh còn %d sự kiện (err=%v), muốn 1", len(stays), err)
	}
}
