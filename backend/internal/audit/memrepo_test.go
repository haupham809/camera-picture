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
