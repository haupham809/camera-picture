package memrepo_test

import (
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/auth/recoverytest"
)

func TestRecoveryConformance(t *testing.T) {
	recoverytest.Run(t, func(_ *testing.T, now func() time.Time) auth.Repo { return memrepo.New(now) })
}
