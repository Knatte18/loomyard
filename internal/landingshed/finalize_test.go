// finalize_test.go covers Finalize against a faked resolver and a faked parent-pair opener:
// the opener returns a fake parent pair whose merge outcome is scripted.
// It lives in the package itself, because the resolver seam and the parentMerger seam it substitutes are unexported.

package landingshed

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/mergeresolve"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFinalize_HeadReadFailureFailsAWiredLanding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	headFailure := errors.New("no head")
	var landed []string
	deps := newTestDeps(t)
	deps.LandLocally = func(tip string) error { landed = append(landed, tip); return nil }
	merger := &recordingParentMerger{headErr: headFailure}
	fz := &Finalize{deps: deps, resolver: &recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved}}, guard: newParentGuard(deps), parentOpener: func() (parentMerger, error) { return merger, nil }}

	if _, _, err := fz.Call(context.Background()); !errors.Is(err, headFailure) {
		t.Errorf("Call() error = %v; want it to wrap %v", err, headFailure)
	}
	if len(landed) != 0 || len(merger.calls) != 0 {
		t.Errorf("LandLocally tips = %q, moves of the parent = %v; want neither", landed, merger.calls)
	}
}

// TestFinalize_StuckReasons pins the ways a landing stops Stuck.
// Nothing but a parent that moved is retried, and no landing is recorded or marked done.
// Only a run whose work the parent lacks is told how to remove its pair.
func TestFinalize_StuckReasons(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const removal = "run `lym fabric remove me` to clear it"
	stopped := &fabriclayout.OriginReport{
		Branches: []fabriclayout.BranchOutcome{{Branch: "parent", State: fabriclayout.BranchDiverged, WayForward: removal}},
		Entries:  []fabriclayout.EntryOutcome{{Slug: "me", State: fabriclayout.EntryStopped, WayForward: removal}},
	}
	tests := []struct {
		name     string
		resolved mergeresolve.Result
		mergeErr error
		// parentMoves makes the parent move during every gate.
		parentMoves bool
		// branchErr fails the read of the parent's branch, as for a checkout on no branch.
		branchErr error
		// report is what the run-scope reconcile returns; nil wires none.
		report      *fabriclayout.OriginReport
		parentHolds bool
		// openerErr, recordsErr and reapErr, when set, fail the parent pair's opening, its records commit and the reap.
		openerErr       error
		recordsErr      error
		reapErr         error
		wantMerges      int
		wantInReason    []string
		wantNotInReason string
	}{
		{
			name:            "a run stopped by a branch merges nothing and names the removal's follow-up",
			report:          stopped,
			wantInReason:    []string{"branch parent is diverged against origin", removal, "lym batten cancel me --remove"},
			wantNotInReason: "lym loom resume",
		},
		{
			name:            "a stopped run whose work the parent holds is told to resume, never to remove its pair",
			report:          stopped,
			parentHolds:     true,
			wantInReason:    []string{`then run "lym loom resume"`},
			wantNotInReason: "lym batten cancel",
		},
		{
			name:         "a dirty-worktree guard error names the checkout and its paths",
			resolved:     resolved(false),
			mergeErr:     &fabricengine.MergeGuardError{Reasons: []string{"worktree dirty"}, Checkout: "/hub/parent", DirtyPaths: []string{"a b.go"}},
			wantMerges:   1,
			wantInReason: []string{"/hub/parent", `"a b.go"`},
		},
		{
			name:         "an unrecognized merge error surfaces",
			resolved:     resolved(false),
			mergeErr:     errors.New("some unrecognized failure"),
			wantMerges:   1,
			wantInReason: []string{"some unrecognized failure"},
		},
		{
			name:         "a parent that moves during the second gate too lands nothing",
			resolved:     resolved(false),
			parentMoves:  true,
			wantMerges:   2,
			wantInReason: []string{`the parent branch "main" moved`, "`lym loom resume`"},
		},
		{
			name:         "a parent that is on no branch lands nothing",
			resolved:     resolved(false),
			branchErr:    errors.New("HEAD is detached"),
			wantInReason: []string{`not on parent branch "main"`, "`lym loom resume`"},
		},
		{
			name:         "a merge-in the resolver gave up on never reaches the parent",
			resolved:     mergeresolve.Result{Outcome: mergeresolve.OutcomeStuck, Reason: "conflict could not be resolved"},
			wantInReason: []string{"conflict could not be resolved"},
		},
		{
			name:         "a parent branch with no live pair merges nothing",
			resolved:     resolved(false),
			openerErr:    errors.New("pair gone"),
			wantInReason: []string{"no live pair for parent branch", "pair gone"},
		},
		{
			name:         "parent run records that cannot be committed merge nothing",
			resolved:     resolved(false),
			recordsErr:   errors.New("index locked"),
			wantInReason: []string{"run records could not be committed", "index locked"},
		},
		{
			name:         "a failed sandbox reap merges nothing",
			reapErr:      errors.New("sandbox busy"),
			wantInReason: []string{"the sandbox reap failed", "sandbox busy"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			landed := false
			deps.MarkTaskDone = func() error { landed = true; return nil }
			deps.RecordLanding = func(string, bool) error { landed = true; return nil }
			deps.RemoveFollowUp = func() string { return "then run `lym batten cancel me --remove`" }
			deps.ParentHoldsTaskWork = func() (bool, error) { return tt.parentHolds, nil }
			if tt.report != nil {
				deps.Reconcile = func() (fabriclayout.OriginReport, error) { return *tt.report, nil }
			}
			if tt.recordsErr != nil {
				deps.CommitParentRecords = func() error { return tt.recordsErr }
			}
			if tt.reapErr != nil {
				deps.Reap = func() error { return tt.reapErr }
			}
			merger := &recordingParentMerger{branchErr: tt.branchErr, results: []moveResult{{moved: !tt.parentMoves && tt.mergeErr == nil, err: tt.mergeErr}}}
			fz := &Finalize{deps: deps, resolver: &recordingResolver{result: tt.resolved}, parentOpener: func() (parentMerger, error) { return merger, tt.openerErr }}

			got := requireFinalizeReason(t, shedfake.RequireOutcome(t, fz, shedengine.Stuck))

			for _, want := range tt.wantInReason {
				if !strings.Contains(got, want) {
					t.Errorf("stuck reason %q does not carry %q", got, want)
				}
			}
			if tt.wantNotInReason != "" && strings.Contains(got, tt.wantNotInReason) {
				t.Errorf("stuck reason %q carries %q; want it free of it", got, tt.wantNotInReason)
			}
			if len(merger.calls) != tt.wantMerges {
				t.Errorf("parent-side merge calls = %d; want %d", len(merger.calls), tt.wantMerges)
			}
			if landed {
				t.Error("a stuck landing was recorded or marked done")
			}
		})
	}
}

func TestFinalize_LockFirstAndFastForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name        string
		relation    fabriclayout.ParentRelation
		midMerge    fabriclayout.MidMergeState
		fastForward fabriclayout.FastForwardResult
		wantReason  string
	}{
		{
			name: "a pair mid-merge", relation: fabriclayout.ParentEqual,
			midMerge:   fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked},
			wantReason: `a merge is in progress in the parent pair of "main"`,
		},
		{
			name: "a behind parent that is no longer a fast-forward", relation: fabriclayout.ParentBehind,
			fastForward: fabriclayout.FastForwardResult{Refusal: fabriclayout.FastForwardNotFastForward},
			wantReason:  `the upstream of "main" is no longer a fast-forward of the parent pair; way forward: merge origin's main, then run "lym loom resume"`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) {
				return fabriclayout.ParentTips{Local: "p1", Upstream: "u2", Relation: tt.relation}, nil
			}
			res := &scriptedResolver{results: []mergeresolve.Result{resolved(false)}}
			merger := &recordingParentMerger{midMerge: tt.midMerge, ffResult: tt.fastForward}
			fz := &Finalize{deps: deps, resolver: res, guard: newParentGuard(deps), parentOpener: func() (parentMerger, error) { return merger, nil }}

			got := requireFinalizeReason(t, shedfake.RequireOutcome(t, fz, shedengine.Stuck))

			if !strings.Contains(got, tt.wantReason) {
				t.Errorf("reason = %q; want it to carry %q", got, tt.wantReason)
			}
			if res.calls != 1 || len(merger.calls) != 0 {
				t.Errorf("merge-ins %d, merges %d; want the lock-free merge-in alone", res.calls, len(merger.calls))
			}
			if _, held, _ := deps.Lock.Store.Read("main"); held {
				t.Error("the parent lock is still held after the Stuck")
			}
		})
	}
}
