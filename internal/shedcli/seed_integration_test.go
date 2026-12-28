// seed_integration_test.go proves the batten recipe's seed-location rule against a real hub.
// The rule needs a git worktree listing, which the Test Tier Purity Invariant bars from untagged files.

package shedcli

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWriteSeed_BattenIsSeededInThePrimeAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, hub, "seeded")
	task, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree("seeded"))
	if err != nil {
		t.Fatalf("resolve the task worktree: %v", err)
	}

	if err := writeSeed(hub.Location, "some-run", shedrun.RecipeBatten, shedrun.DriverGo, nil); err != nil {
		t.Fatalf("writeSeed(prime, batten) = %v; want nil", err)
	}

	err = writeSeed(task, "some-run", shedrun.RecipeBatten, shedrun.DriverGo, nil)
	if err == nil {
		t.Fatal("writeSeed(task worktree, batten) = nil; want the prime-only refusal")
	}
	if !strings.Contains(err.Error(), "prime worktree only") {
		t.Errorf("writeSeed(task worktree, batten) = %q; want the prime-only wording", err.Error())
	}
	if _, found, readErr := shedrun.ReadSeed(task, "some-run"); readErr != nil || found {
		t.Errorf("ReadSeed in the task worktree after the refusal = (found=%v, err=%v); want (false, nil)", found, readErr)
	}

	if err := writeSeed(task, "some-run", shedrun.RecipeTapestry, shedrun.DriverGo, nil); err != nil {
		t.Errorf("writeSeed(task worktree, tapestry) = %v; want nil: a loom recipe is seeded wherever its verbs drive", err)
	}
}
