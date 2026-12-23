// finalize_unlocked_test.go drives Finalize's lock-free merge and its gate under the parent lock.
// It runs over the gate fixture and a real parentlock.Store.

package landingshed

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFinalize_MergesWithNoLockAndGatesUnderTheLock pins which merges and gates run with the parent lock held.
// The parent's tip is merged with no lock, and under the lock the parent is merged again and the merged tree gated.
// A parent already holding the task's work is merged under the lock alone.
// A local parent behind its upstream is fast-forwarded under the lock.
// A local parent ahead of its upstream by owed landing tips alone is merged at its local head.
// Parent commits the lock-free merge brings onto a fixer's let-through change are not counted as the fixer's.
func TestFinalize_MergesWithNoLockAndGatesUnderTheLock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		held bool
		// behind makes the local parent p0 sit behind its upstream u1 until the parent pair is fast-forwarded.
		behind bool
		// owedAhead makes the local parent p1 sit ahead of its upstream u0 by landing tips whose push is owed.
		owedAhead bool
		// fixed seeds a fixer's change let through at the task head, which the first merge of the parent moves on.
		fixed bool
		// wantTips is the tip of each merge of the parent, in order; "" merges the local parent branch.
		wantTips []string
		// wantLockAtMerge is whether the run held the parent lock at each merge of the parent.
		wantLockAtMerge []bool
		// wantMerged is the parent commit the last merge brought in.
		wantMerged string
		// wantParentCalls is what the parent pair was asked to do, in order.
		wantParentCalls []string
	}{
		{name: "an unmoved parent is merged with no lock and gated under it", wantTips: []string{"p1", ""}, wantLockAtMerge: []bool{false, true}, wantMerged: "p1", wantParentCalls: []string{"merge"}},
		{name: "a parent already holding the work runs no lock-free merge", held: true, wantTips: []string{""}, wantLockAtMerge: []bool{true}, wantMerged: "p1", wantParentCalls: []string{"merge"}},
		{name: "a parent behind its upstream is merged at the upstream tip and fast-forwarded", behind: true, wantTips: []string{"u1", ""}, wantLockAtMerge: []bool{false, true}, wantMerged: "u1", wantParentCalls: []string{"fast-forward", "merge"}},
		{name: "a parent ahead by owed landing tips is merged at its local head", owedAhead: true, wantTips: []string{"p1", ""}, wantLockAtMerge: []bool{false, true}, wantMerged: "p1", wantParentCalls: []string{"merge"}},
		{name: "parent commits of the lock-free merge are not the fixer's change", fixed: true, wantTips: []string{"p1", ""}, wantLockAtMerge: []bool{false, true}, wantMerged: "p1", wantParentCalls: []string{"merge"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFinalizeGateFixture(t)
			parent := "p1"
			if tt.behind {
				parent = "p0"
				fx.merger.onFastForward = func() { parent = "u1" }
			}
			fx.fz.deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
				switch {
				case tt.behind:
					return fabriclayout.ParentTips{Local: parent, Upstream: "u1", Relation: fabriclayout.ParentBehind}, nil
				case tt.owedAhead:
					return fabriclayout.ParentTips{Local: parent, Upstream: "u0", Relation: fabriclayout.ParentAhead}, nil
				}
				return fabriclayout.ParentTips{Local: parent, Upstream: parent, Relation: fabriclayout.ParentEqual}, nil
			}
			fx.fz.deps.ParentAheadByOwed = func() (bool, error) { return tt.owedAhead, nil }
			fx.fz.deps.ParentHoldsTaskWork = func() (bool, error) { return tt.held, nil }
			fx.merger.preMergeHeadSHA = &parent
			var parentCalls []string
			fx.merger.order = &parentCalls
			fx.fz.guard = newParentGuard(fx.deps)
			lockHeld := func() bool {
				record, found, _ := fx.deps.Lock.Store.Read("main")
				return found && record.Owner.Slug == "me"
			}
			if tt.fixed {
				fx.seed(t, FixerAttempts{Entry: fx.entry, Baseline: "t0", Judged: fx.head})
			}
			var lockAtMerge []bool
			res := &tipRecordingResolver{local: &parent}
			res.onResolve = func(call int) {
				lockAtMerge = append(lockAtMerge, lockHeld())
				if call == 1 && tt.fixed {
					fx.head = "t3"
				}
			}
			fx.fz.resolver = res
			var lockAtVerify []bool
			fx.gate.fake.onVerify = func() { lockAtVerify = append(lockAtVerify, lockHeld()) }

			outcome, ptr := fx.call(t)

			fx.requireLanded(t, outcome, ptr)
			if want := []bool{true}; !slices.Equal(lockAtVerify, want) {
				t.Errorf("lock held at each verify = %v; want %v", lockAtVerify, want)
			}
			if !slices.Equal(res.tips, tt.wantTips) {
				t.Errorf("merged parent tips = %q; want %q", res.tips, tt.wantTips)
			}
			if !slices.Equal(lockAtMerge, tt.wantLockAtMerge) {
				t.Errorf("lock held at each merge = %v; want %v", lockAtMerge, tt.wantLockAtMerge)
			}
			if res.merged != tt.wantMerged {
				t.Errorf("last merged parent commit = %q; want %q", res.merged, tt.wantMerged)
			}
			if !slices.Equal(parentCalls, tt.wantParentCalls) {
				t.Errorf("parent pair calls = %q; want %q", parentCalls, tt.wantParentCalls)
			}
			if len(fx.lineChangeCalls) != 0 {
				t.Errorf("fixer change reads = %q; want none", fx.lineChangeCalls)
			}
			if lockHeld() {
				t.Error("the lock outlived the landed Finalize")
			}
		})
	}
}

// TestFinalize_LockFreePassMergesTheUpstreamTipOfAnAheadParent pins a parent that takes a commit just before the lock.
// Until then the parent is ahead of its upstream by owed landing tips alone.
// The lock-free pass merges the upstream tip, and the locked pass refuses the parent.
func TestFinalize_LockFreePassMergesTheUpstreamTipOfAnAheadParent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fx := newFinalizeGateFixture(t)
	fx.fz.deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
		return fabriclayout.ParentTips{Local: "p1", Upstream: "u0", Relation: fabriclayout.ParentAhead}, nil
	}
	reads := 0
	fx.fz.deps.ParentAheadByOwed = func() (bool, error) {
		reads++
		return reads == 1, nil
	}
	res := &tipRecordingResolver{}
	fx.fz.resolver = res
	fx.fz.guard = newParentGuard(fx.fz.deps)

	outcome, ptr := fx.call(t)

	if outcome != shedengine.Stuck || !strings.Contains(ptr.Reason, "is ahead of its upstream") {
		t.Errorf("Call() = %q, %+v; want Stuck on the ahead parent", outcome, ptr)
	}
	if want := []string{"u0"}; !slices.Equal(res.tips, want) {
		t.Errorf("merged parent tips = %q; want %q", res.tips, want)
	}
	if len(fx.merger.calls) != 0 {
		t.Errorf("parent-side merges = %d; want none", len(fx.merger.calls))
	}
}

// TestFinalize_LockFreePassStops pins steps before the parent-side merge that end the call with nothing landed.
func TestFinalize_LockFreePassStops(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	injected := errors.New("injected failure")
	// owedParent makes the parent read as ahead of its upstream u0 by owed landing tips alone.
	owedParent := func(d *Deps) {
		d.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
			return fabriclayout.ParentTips{Local: "p1", Upstream: "u0", Relation: fabriclayout.ParentAhead}, nil
		}
		d.ParentAheadByOwed = func() (bool, error) { return true, nil }
	}
	for _, tt := range []struct {
		name      string
		configure func(*Deps)
		// wantHalt is what a halting reason must carry; empty wants the call to return the injected error.
		wantHalt string
		// wantTips is the tip of each merge of the parent before the call stopped.
		wantTips []string
	}{
		{
			name: "a run origin ended",
			configure: func(d *Deps) {
				d.Reconcile = reconcileTo(fabriclayout.EntryOutcome{Slug: "me", State: fabriclayout.EntryEnded, How: "removed"})
			},
			wantHalt: "origin ended this run",
		},
		{
			name: "a failed second read, under the lock, of whether the parent is ahead by owed landings alone",
			configure: func(d *Deps) {
				owedParent(d)
				d.PullRequest = PullRequestDeps{}
				reads := 0
				d.ParentAheadByOwed = func() (bool, error) {
					if reads++; reads > 1 {
						return false, injected
					}
					return true, nil
				}
			},
		},
		{
			name: "a landing known to need GitHub merges the upstream tip of an owed-ahead parent",
			configure: func(d *Deps) {
				owedParent(d)
				d.PullRequest = PullRequestDeps{
					RecordPath:     filepath.Join(d.ScratchDir, "pull-request.json"),
					RecordLockPath: filepath.Join(d.ScratchDir, "pull-request.lock"),
					Mode:           func() (string, error) { return beamsetting.PullRequestTrail, nil },
				}
				d.ParentPushState = func() (ParentPush, error) { return ParentPush{}, injected }
			},
			wantTips: []string{"u0"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFinalizeGateFixture(t)
			res := &tipRecordingResolver{}
			fx.fz.resolver = res
			tt.configure(&fx.fz.deps)
			fx.fz.guard = newParentGuard(fx.fz.deps)

			outcome, ptr, err := fx.fz.Call(context.Background())

			if tt.wantHalt == "" {
				if !errors.Is(err, injected) {
					t.Errorf("Call() error = %v; want it to wrap %v", err, injected)
				}
			} else if err != nil || outcome != shedengine.Stuck || !ptr.Halt || !strings.Contains(ptr.Reason, tt.wantHalt) {
				t.Errorf("Call() = %q, %+v, %v; want a halting Stuck carrying %q", outcome, ptr, err, tt.wantHalt)
			}
			if !slices.Equal(res.tips, tt.wantTips) {
				t.Errorf("merged parent tips = %q; want %q", res.tips, tt.wantTips)
			}
			if len(fx.merger.calls) != 0 {
				t.Errorf("parent-side merges = %d; want none", len(fx.merger.calls))
			}
		})
	}
}
