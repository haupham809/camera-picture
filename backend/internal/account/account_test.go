package account_test

import (
	"testing"
	"time"

	"github.com/hauph/camera/backend/internal/account"
	"github.com/hauph/camera/backend/internal/account/accounttest"
	"github.com/hauph/camera/backend/internal/auth/memrepo"
	"github.com/hauph/camera/backend/internal/billing"
	"github.com/hauph/camera/backend/internal/delivery"
	"github.com/hauph/camera/backend/internal/ids"
	"github.com/hauph/camera/backend/internal/preset"
	"github.com/hauph/camera/backend/internal/store/memory"
)

func TestMemConformance(t *testing.T) {
	accounttest.Run(t, func(*testing.T) accounttest.Env {
		var ahead time.Duration
		clock := func() time.Time { return time.Now().Add(ahead) }
		users, st, bills := memrepo.New(time.Now), memory.New(ids.New, clock), billing.NewMemRepo()
		presets, profiles := preset.NewMemRepo(), delivery.NewMemRepo()
		return accounttest.Env{
			Accounts: account.NewMemRepo(users.DeleteUser, st.DeleteUser, bills.DeleteUser,
				presets.DeleteUser, profiles.DeleteUser),
			Auth: users, Store: st, Billing: bills, Presets: presets, Delivery: profiles,
			NewID: ids.New, Advance: func(d time.Duration) { ahead += d },
		}
	})
}
