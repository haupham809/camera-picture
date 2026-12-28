package recipe_test

import (
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/hauph/camera/backend/internal/recipe"
	"github.com/hauph/camera/backend/internal/recipe/recipetest"
)

var memUser atomic.Int32

func TestMemRepoConformance(t *testing.T) {
	recipetest.Run(t, func(t *testing.T) (recipe.Repo, func() string) {
		r := recipe.NewMemRepo()
		return r, func() string { return fmt.Sprintf("user-%d", memUser.Add(1)) }
	})
}
