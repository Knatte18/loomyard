// finalize_test.go covers Finalize against a faked resolver and a faked parent-pair opener:
// the opener returns a scripted merge outcome.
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

// TestFinalize_HeadReadFailureFailsAWiredLanding pins that a wired landing needs the head after the parent-side merge.
// A failed read of that head fails the call, and no landing is recorded.
func TestFinalize_HeadReadFailureFailsAWiredLanding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	headFailure := errors.New("no head")
	var landed []string
	deps := newTestDeps(t)
	deps.LandLocally = func(tip string) error { landed = append(landed, tip); return nil }
	merger := &recordingParentMerger{results: []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}}}, headSHA: "landed1", headErr: headFailure, preMergeHeadSHA: stringPointer("parent0")}
	fz := &Finalize{deps: deps, resolver: &recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved}}, guard: newParentGuard(deps), parentOpener: func() (parentMerger, error) { return merger, nil }}

	if _, _, err := fz.Call(context.Background()); !errors.Is(err, headFailure) {
		t.Errorf("Call() error = %v; want it to wrap %v", err, headFailure)
	}
	if len(landed) != 0 {
		t.Errorf("LandLocally tips = %q; want no call", landed)
	}
}

// TestFinalize_StuckReasons pins the ways a landing stops Stuck with the task's work still off the parent.
// Nothing is retried, and no landing is recorded or marked done.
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
			merger := &recordingParentMerger{results: []mergeCallResult{{err: tt.mergeErr}}}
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

// TestFinalize_LockFirstAndFastForward pins the parent pairs Finalize refuses once it holds the parent lock.
// Each refusal comes before any merge past the lock-free one, and frees the lock.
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
			wantReason:  `the upstream of "main" is no longer a fast-forward of the parent pair`,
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

// TestFinalize_ConfigChangeNotice pins the one notice Finalize queues about the task's config changes.
// The notice is queued at Done only, as one line carrying what the operator needs to re-apply them.
// A read error is reported instead of stopping, and neither a failing nor an absent Notify changes the verdict.
func TestFinalize_ConfigChangeNotice(t *testing.T) {
	tiergate.Require(t, 0)
	changed := fabriclayout.ConfigChanges{
		Files: []string{"loom.yaml", "shuttle.yaml"}, Base: "base111", Tip: "tip222", ParentTip: "parent333",
		Contents: map[string]fabriclayout.ConfigFileContents{
			"loom.yaml":    {Base: []byte("code_max_bounces: 2\n"), Tip: []byte("code_max_bounces: 1\n"), Parent: []byte("code_max_bounces: 2\n")},
			"shuttle.yaml": {Tip: []byte("model: x\n")},
		},
	}
	commentsOnly := fabriclayout.ConfigChanges{
		Files: []string{"loom.yaml"}, Base: "base111", Tip: "tip222", ParentTip: "parent333",
		Contents: map[string]fabriclayout.ConfigFileContents{
			"loom.yaml": {Base: []byte("a: 1\n"), Tip: []byte("# note\na: 1\n"), Parent: []byte("a: 1\n")},
		},
	}
	unparseable := fabriclayout.ConfigChanges{
		Files: []string{"loom.yaml"}, Base: "base111", Tip: "tip222", ParentTip: "parent333",
		Contents: map[string]fabriclayout.ConfigFileContents{
			"loom.yaml": {Base: []byte("a: 1\n"), Tip: []byte("a: [1\n"), Parent: []byte("a: 1\n")},
		},
	}
	ownKeysOnly := fabriclayout.ConfigChanges{
		Files: []string{"beam.yaml"}, Base: "base111", Tip: "tip222", ParentTip: "parent333",
		Contents: map[string]fabriclayout.ConfigFileContents{
			"beam.yaml": {
				Base:   []byte("account: A\nautonomy: off\npull_request: trail\ntask_account: B\n"),
				Tip:    []byte("autonomy: halts\npull_request: off\n"),
				Parent: []byte("account: A\nautonomy: off\npull_request: trail\ntask_account: B\n"),
			},
		},
	}
	beamOwnAdditions := fabriclayout.ConfigChanges{
		Files: []string{"beam.yaml", "loom.yaml", "shuttle.yaml"}, Base: "base111", Tip: "tip222", ParentTip: "parent333",
		Contents: map[string]fabriclayout.ConfigFileContents{
			"beam.yaml":    {Tip: []byte("pull_request: review\nwindow_placement: own\n")},
			"loom.yaml":    {Base: []byte("code_max_bounces: 2\n"), Tip: []byte("code_max_bounces: 1\n"), Parent: []byte("code_max_bounces: 2\n")},
			"shuttle.yaml": {Tip: []byte("model: x\n")},
		},
	}
	autonomyAndMaxRuns := fabriclayout.ConfigChanges{
		Files: []string{"beam.yaml"}, Base: "base111", Tip: "tip222", ParentTip: "parent333",
		Contents: map[string]fabriclayout.ConfigFileContents{
			"beam.yaml": {Base: []byte("autonomy: off\nmax_runs: 3\n"), Tip: []byte("autonomy: halts\nmax_runs: 5\n"), Parent: []byte("autonomy: off\nmax_runs: 3\n")},
		},
	}
	autonomyCellsSet := fabriclayout.ConfigChanges{
		Files: []string{"beam.yaml"}, Base: "base111", Tip: "tip222", ParentTip: "parent333",
		Contents: map[string]fabriclayout.ConfigFileContents{
			"beam.yaml": {Base: []byte("max_runs: 3\n"), Tip: []byte("autonomy_cells:\n  queue-move@full: operator\nmax_runs: 3\n"), Parent: []byte("max_runs: 3\n")},
		},
	}
	parentMoved := fabriclayout.ConfigChanges{
		Files: []string{"loom.yaml"}, Base: "base111", Tip: "tip222", ParentTip: "parent444",
		Contents: map[string]fabriclayout.ConfigFileContents{
			"loom.yaml": {Base: []byte("code_max_bounces: 3\n"), Tip: []byte("code_max_bounces: 1\n"), Parent: []byte("code_max_bounces: 3\n")},
		},
	}
	tests := []struct {
		name    string
		changes fabriclayout.ConfigChanges
		// later, when set, is what every read after the first answers.
		later       *fabriclayout.ConfigChanges
		readErr     error
		notifyErr   error
		noNotify    bool
		mergeErr    error
		wantOutcome shedengine.Outcome
		// wantInNotice is empty when no notice may be queued.
		wantInNotice []string
		// wantNotInNotice names text the queued notice must not carry.
		wantNotInNotice []string
		// beam makes the landing a beam's.
		beam bool
	}{
		{
			name:         "changed keys queue one notice naming the branch, each file and module, each key with its base, tip and parent values, absent included, and the re-apply instruction",
			changes:      changed,
			wantOutcome:  shedengine.Done,
			wantInNotice: []string{"loom:", `"task-branch"`, "loom.yaml (module loom)", "loom.code_max_bounces: base 2, tip 1, parent 2", "shuttle.yaml (module shuttle)", "shuttle.model: base absent, tip x, parent absent", "does not carry them", "re-apply"},
		},
		{
			name:            "the base is the first read's, the parent values are the later read's, and a file the parent came to hold is left out",
			changes:         changed,
			later:           &parentMoved,
			wantOutcome:     shedengine.Done,
			wantInNotice:    []string{"loom.code_max_bounces: base 2, tip 1, parent 3"},
			wantNotInNotice: []string{"shuttle"},
		},
		{
			name:        "an empty diff queues none",
			wantOutcome: shedengine.Done,
		},
		{
			name:        "a comments-only change queues none",
			changes:     commentsOnly,
			wantOutcome: shedengine.Done,
		},
		{
			name:        "a beam's landing whose beam.yaml changes only autonomy, pull_request and the two account keys queues none",
			changes:     ownKeysOnly,
			beam:        true,
			wantOutcome: shedengine.Done,
		},
		{
			name:            "a task's landing names pull_request and the two account keys its beam.yaml changes, and not autonomy",
			changes:         ownKeysOnly,
			wantOutcome:     shedengine.Done,
			wantInNotice:    []string{"beam.account: base A, tip absent, parent A", "beam.pull_request: base trail, tip off, parent trail", "beam.task_account: base B, tip absent, parent B"},
			wantNotInNotice: []string{"autonomy"},
		},
		{
			name:            "a beam's landing leaves out every key neither the fork point nor the parent holds, and names the rest",
			changes:         beamOwnAdditions,
			beam:            true,
			wantOutcome:     shedengine.Done,
			wantInNotice:    []string{"loom.code_max_bounces: base 2, tip 1, parent 2"},
			wantNotInNotice: []string{"pull_request", "window_placement", "shuttle"},
		},
		{
			name:        "a beam.yaml that only sets an autonomy_cells override queues none",
			changes:     autonomyCellsSet,
			wantOutcome: shedengine.Done,
		},
		{
			name:            "a beam.yaml changing autonomy and max_runs names only max_runs",
			changes:         autonomyAndMaxRuns,
			wantOutcome:     shedengine.Done,
			wantInNotice:    []string{"beam.max_runs: base 3, tip 5, parent 3"},
			wantNotInNotice: []string{"autonomy"},
		},
		{
			name:         "a file that does not parse is reported as not compared and still reaches Done",
			changes:      unparseable,
			wantOutcome:  shedengine.Done,
			wantInNotice: []string{"loom:", "could not be compared key by key", "loom.yaml (module loom)", "parse the tip config"},
		},
		{
			name:         "a read error still reaches Done and queues a notice carrying the error text on one line",
			readErr:      errors.New("compare branches:\nno merge-base"),
			wantOutcome:  shedengine.Done,
			wantInNotice: []string{"loom:", "could not be read", "compare branches: no merge-base", "by hand"},
		},
		{
			name:         "a Notify error leaves the verdict Done",
			changes:      changed,
			notifyErr:    errors.New("queue unavailable"),
			wantOutcome:  shedengine.Done,
			wantInNotice: []string{"loom.code_max_bounces"},
		},
		{
			name:        "a failed parent-side merge is Stuck and queues none",
			changes:     changed,
			mergeErr:    errors.New("some unrecognized failure"),
			wantOutcome: shedengine.Stuck,
		},
		{
			name:        "a nil Notify still reaches Done",
			changes:     changed,
			noNotify:    true,
			wantOutcome: shedengine.Done,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var notices []string
			deps := newTestDeps(t)
			reads := 0
			deps.ConfigChanges = func() (fabriclayout.ConfigChanges, error) {
				reads++
				if reads > 1 && tt.later != nil {
					return *tt.later, nil
				}
				return tt.changes, tt.readErr
			}
			if tt.beam {
				deps.PullRequest.BeamRecord = func() (BeamPullRequest, bool, error) {
					return BeamPullRequest{}, false, nil
				}
			}
			if !tt.noNotify {
				deps.Notify = func(line string) error {
					notices = append(notices, line)
					return tt.notifyErr
				}
			}
			merger := &recordingParentMerger{results: []mergeCallResult{{result: fabriclayout.MergeResult{Committed: true}, err: tt.mergeErr}}}
			fz := &Finalize{
				deps:         deps,
				resolver:     &recordingResolver{result: mergeresolve.Result{Outcome: mergeresolve.OutcomeResolved}},
				parentOpener: func() (parentMerger, error) { return merger, nil },
			}

			shedfake.RequireOutcome(t, fz, tt.wantOutcome)
			if len(tt.wantInNotice) == 0 || tt.noNotify {
				if len(notices) != 0 {
					t.Fatalf("notices = %q; want none", notices)
				}
				return
			}
			if len(notices) != 1 {
				t.Fatalf("notices = %q; want exactly one", notices)
			}
			for _, want := range tt.wantInNotice {
				if !strings.Contains(notices[0], want) {
					t.Errorf("notice %q does not carry %q", notices[0], want)
				}
			}
			for _, unwanted := range tt.wantNotInNotice {
				if strings.Contains(notices[0], unwanted) {
					t.Errorf("notice %q carries %q; want it left out", notices[0], unwanted)
				}
			}
			if strings.ContainsAny(notices[0], "\r\n") {
				t.Errorf("notice %q spans more than one line", notices[0])
			}
		})
	}
}
