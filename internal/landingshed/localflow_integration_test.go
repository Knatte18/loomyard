// localflow_integration_test.go drives Finalize through a lone local landing over a real hub, with production Deps.

package landingshed_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The steps share one hub and run in order, so no step runs in parallel.
func TestFinalize_LandsALocalLandingAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, plainTrackedHub)
	taskCode, parentCode := h.PairCodeWorktree("task"), h.PairCodeWorktree(landingRigParentSlug)
	parentBefore := gitkit.RevParse(t, parentCode, "HEAD")

	if !t.Run("the task commits a change", func(t *testing.T) {
		gitkit.CommitFile(t, taskCode, "feature.txt", "task feature\n", "task: add feature.txt")
	}) {
		return
	}

	t.Run("Finalize lands it alone", func(t *testing.T) {
		fz, err := landingshed.NewFinalize(newLandingDeps(t, h, "task"))
		if err != nil {
			t.Fatalf("NewFinalize() error = %v", err)
		}

		shedfake.RequireOutcome(t, fz, shedengine.Done)

		if got := gitkit.RevParse(t, parentCode, "HEAD^"); got != parentBefore {
			t.Errorf("parent HEAD^ = %s; want the parent's tip before the landing, %s", got, parentBefore)
		}
		requireParentHolds(t, h, landingRigParentSlug, "feature.txt", "task feature\n")
	})
}
