// finalize_recheck_test.go drives Finalize's parent lock over a real parentlock.Store:
// a paused wait before the landing, the lock's release on an error and its re-check before the landing.

package landingshed

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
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

	garbleRecord := func(fx *finalizeGateFixture) {
		recordFile := filepath.Join(fx.deps.Lock.Store.Dir, hex.EncodeToString([]byte("main"))+".json")
		if err := os.WriteFile(recordFile, []byte("{nope"), 0o644); err != nil {
			t.Error(err)
		}
	}

	lost := []struct {
		name string
		// at is the parent-records commit at which loseLock runs, and loseLock what makes the re-check fail.
		at       int
		loseLock func(fx *finalizeGateFixture)
		// moves scripts the parent's moves, all made when nil,
		// and wantMerges is how many run before the halt.
		moves      []moveResult
		wantMerges int
		wantReason []string
		// resumes calls the row again after the halt, which then lands under a fresh lock.
		resumes bool
	}{
		{name: "a released record halts the landing, and the resume lands under a fresh lock",
			at: 1, loseLock: releaseOwn, wantReason: []string{"no longer names this run"}, resumes: true},
		{name: "a release during the retry after the parent moved halts before the retry's landing",
			at: 2, loseLock: releaseOwn, wantReason: []string{"no longer names this run"}, wantMerges: 1,
			moves: []moveResult{{moved: false}, {moved: true}}},
		{name: "an unreadable record halts naming the release verb",
			at: 1, loseLock: garbleRecord, wantReason: []string{"is unreadable before the landing", `"lym batten lock release main"`}},
	}
	for _, tt := range lost {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t, tt.at, tt.loseLock)
			fx.merger.results = tt.moves

			outcome, ptr := fx.call(t)

			requireHalt(t, outcome, ptr, tt.wantReason...)
			if ptr.Reroute || len(fx.merger.calls) != tt.wantMerges {
				t.Errorf("reroute = %v, parent-side merges = %d; want no reroute and %d", ptr.Reroute, len(fx.merger.calls), tt.wantMerges)
			}
			if !tt.resumes {
				return
			}
			requireNoLock(t, fx)

			outcome, ptr = fx.call(t)

			fx.requireLanded(t, outcome, ptr)
			requireNoLock(t, fx)
		})
	}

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

	paused := []struct {
		name string
		// block makes the run wait before its landing.
		block      func(t *testing.T, fx *finalizeGateFixture)
		wantReason string
	}{
		{"a paused lock wait halts, spends the pause and lands nothing", func(t *testing.T, fx *finalizeGateFixture) {
			other := parentlock.Owner{Slug: "other", Pair: "/p/other", RunID: "r9", PID: 111, StartTime: "t1"}
			if _, err := fx.deps.Lock.Store.TryAcquire("main", other); err != nil {
				t.Fatalf("take the lock for the other run: %v", err)
			}
		}, "held by other"},
		{"a paused wait for a held landing halts, spends the pause and lands nothing", func(_ *testing.T, fx *finalizeGateFixture) {
			fx.fz.deps.Hold = HoldDeps{
				Actions:    func() ([]string, error) { return []string{"A3"}, nil },
				ShowStatus: func(string) error { return nil },
			}
		}, "held by action A3"},
		{"a pause asked for while a gate that judges no code is called again halts, is spent and lands nothing", func(t *testing.T, fx *finalizeGateFixture) {
			writeVerifyLog(t, fx.gate, `{"error":"gate config: gate.yaml does not parse","ok":false}`+"\n")
			fx.scriptGate(verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1})
			var waited time.Duration
			fx.fz.deps.Gather.Sleep = func(_ context.Context, d time.Duration) error {
				if waited += d; waited > 10*time.Minute {
					return errors.New("the wait missed the pause")
				}
				return nil
			}
			// The request comes in the middle of the second wait.
			fx.deps.Lock.PauseRequested = func() (bool, error) { return waited >= 3*time.Minute, nil }
		}, "the landing gate judged no code"},
	}
	for _, tt := range paused {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t, 0, nil)
			missed := func(context.Context, time.Duration) error { return errors.New("the wait missed the pause") }
			// The pause then meets the first lock wait.
			fx.fz.deps.PushSkipped = true
			fx.fz.deps.Gather.Sleep = missed
			fx.deps.Lock.PauseRequested = func() (bool, error) { return true, nil }
			fx.deps.Lock.Sleep = missed
			tt.block(t, fx)
			fx.fz.guard = newParentGuard(fx.deps)

			outcome, ptr := fx.call(t)

			if outcome != shedengine.Stuck || !ptr.Halt || !ptr.ClearPauseAfter || !strings.Contains(ptr.Reason, tt.wantReason) {
				t.Errorf("Call() = %q, %+v; want a halting Stuck that says %q and spends the pause", outcome, ptr, tt.wantReason)
			}
			if len(fx.merger.calls) != 0 {
				t.Errorf("parent-side merges = %d; want none", len(fx.merger.calls))
			}
		})
	}
}
