// finalize_recheck_test.go drives Finalize's parent lock over a real parentlock.Store:
// a paused wait for it, its release on an error and its re-check before the landing.

package landingshed

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFinalize_LockRecheckAndLanding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// newFixture builds a Finalize over a passing gate.
	// Its parent-records commit runs `release` at call number `at`, counted from one, and at no other call,
	// so a release there falls between the lock's acquire and the re-check within one Call.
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

	t.Run("a landing that ends in an error frees the lock", func(t *testing.T) {
		t.Parallel()
		fx := newFixture(t, 0, nil)
		// The first reconcile runs with no lock held, and the second under it.
		reconciles := 0
		heldAtFailure := false
		fx.fz.deps.Reconcile = func() (fabriclayout.OriginReport, error) {
			reconciles++
			if reconciles == 1 {
				return fabriclayout.OriginReport{}, nil
			}
			_, heldAtFailure, _ = fx.deps.Lock.Store.Read("main")
			return fabriclayout.OriginReport{}, errors.New("ls-remote failed")
		}

		if _, _, err := fx.fz.Call(context.Background()); err == nil {
			t.Error("Call() error = nil; want the failed reconcile")
		}
		if reconciles != 2 || !heldAtFailure {
			t.Errorf("reconciles = %d, lock held at the failure = %v; want the second to fail under the lock", reconciles, heldAtFailure)
		}
		requireNoLock(t, fx)
	})

	t.Run("a paused lock wait halts, spends the pause and lands nothing", func(t *testing.T) {
		t.Parallel()
		fx := newFixture(t, 0, nil)
		other := parentlock.Owner{Slug: "other", Pair: "/p/other", RunID: "r9", PID: 111, StartTime: "t1"}
		if _, err := fx.deps.Lock.Store.TryAcquire("main", other); err != nil {
			t.Fatalf("take the lock for the other run: %v", err)
		}
		// The pause then meets the first lock wait.
		fx.fz.deps.PushSkipped = true
		fx.deps.Lock.PauseRequested = func() (bool, error) { return true, nil }
		fx.deps.Lock.Sleep = func(context.Context, time.Duration) error { return errors.New("the wait missed the pause") }
		fx.fz.guard = newParentGuard(fx.deps)

		outcome, ptr := fx.call(t)

		if outcome != shedengine.Stuck || !ptr.Halt || !ptr.ClearPauseAfter {
			t.Errorf("Call() = %q, %+v; want a halting Stuck that spends the pause", outcome, ptr)
		}
		if len(fx.merger.calls) != 0 {
			t.Errorf("parent-side merges = %d; want none", len(fx.merger.calls))
		}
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
