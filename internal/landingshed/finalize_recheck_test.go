// finalize_recheck_test.go drives Finalize's lock re-check before the landing over a real parentlock.Store.

package landingshed

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFinalize_LockRecheckAndLanding pins Finalize's re-check of the parent lock record before the landing.
// When the record does not name the run then, Finalize lands nothing, halts with `LandingStopPrefix` and takes no lock.
// The parent-records commit runs the release,
// so the release happens between the guard's acquire and the re-check within one `Call`.
func TestFinalize_LockRecheckAndLanding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// newFixture builds a Finalize over a passing gate.
	// Its parent-records commit runs `release` at call number `at`, counted from one, and at no other call.
	newFixture := func(t *testing.T, at int, release func(fx *finalizeGateFixture)) *finalizeGateFixture {
		t.Helper()
		fx := newFinalizeGateFixture(t)
		fx.fz.guard = newParentGuard(fx.deps)
		calls := 0
		fx.fz.deps.CommitParentRecords = func() error {
			calls++
			if calls == at {
				release(fx)
			}
			return nil
		}
		return fx
	}
	releaseOwn := func(fx *finalizeGateFixture) {
		owner, err := fx.deps.Lock.Owner()
		if err != nil {
			t.Error(err)
			return
		}
		if _, err := fx.deps.Lock.Store.Release("main", owner); err != nil {
			t.Error(err)
		}
	}
	requireNoLock := func(t *testing.T, fx *finalizeGateFixture) {
		t.Helper()
		if _, found, _ := fx.deps.Lock.Store.Read("main"); found {
			t.Error("the parent lock outlived the call")
		}
	}

	t.Run("a released record halts the landing, and the resume lands under a fresh lock", func(t *testing.T) {
		t.Parallel()
		fx := newFixture(t, 1, releaseOwn)

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, "no longer names this run")
		requireNoLock(t, fx)

		outcome, ptr = fx.call(t)

		fx.requireLanded(t, outcome, ptr)
		requireNoLock(t, fx)
	})

	t.Run("a release during the retry after a merge-in-required error halts before the retry's landing", func(t *testing.T) {
		t.Parallel()
		fx := newFixture(t, 2, releaseOwn)
		fx.merger.results = []mergeCallResult{{err: &fabricengine.ErrMergeInRequired{Source: fx.deps.TaskBranch}}, {result: fabriclayout.MergeResult{Committed: true}}}

		outcome, ptr := fx.call(t)

		requireHalt(t, outcome, ptr, "no longer names this run")
		if len(fx.merger.calls) != 1 {
			t.Errorf("parent-side merges = %d; want the first attempt's one", len(fx.merger.calls))
		}
	})

	t.Run("an unreadable record halts naming the release verb", func(t *testing.T) {
		t.Parallel()
		fx := newFixture(t, 1, func(fx *finalizeGateFixture) {
			recordFile := filepath.Join(fx.deps.Lock.Store.Dir, hex.EncodeToString([]byte("main"))+".json")
			if err := os.WriteFile(recordFile, []byte("{nope"), 0o644); err != nil {
				t.Error(err)
			}
		})

		outcome, ptr := fx.call(t)

		fx.requireHaltNoLanding(t, outcome, ptr, "is unreadable before the landing", `"lym batten lock release main"`)
	})
}
