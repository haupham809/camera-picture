package memrepo_test

import (
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/auth"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/auth/totptest"
)

func TestTOTPConformance(t *testing.T) {
	totptest.Run(t, func(t *testing.T, now func() time.Time) auth.Repo {
		return memrepo.New(now)
	})
}
