// finalize_queue_rules_test.go covers the queue rules Finalize applies to a landing over fake seams:
// the entry a run writes when it joins the queue, the marks, guards and refusals of a move of the parent,
// and the halt of a batch gate whose worktree cannot be put back on its branch.

package landingshed

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingqueue"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestJoinQueue_WritesTheEntryALandingTakes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name          string
		squash        bool
		mode          string
		wantEntry     bool
		wantTrueMerge bool
	}{
		{"ASquashingRunWritesAnEntryThatSquashes", true, "", true, false},
		{"ANonSquashingRunWritesAnEntryThatMergesTruly", false, "", true, true},
		{"AMergeInPullRequestModeMakesASquashingRunsEntryAMergeTruly", true, beamsetting.PullRequestMergeIn, true, true},
		{"ALandingThroughItsPullRequestWritesNoEntry", true, beamsetting.PullRequestTrail, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			deps.Slug = "me"
			deps.Config.Squash = tt.squash
			deps.RecordsHead = func() (string, error) { return "records-head", nil }
			deps.Queue = &landingqueue.Store{Dir: t.TempDir(), Branch: "main"}
			if tt.mode != "" {
				dir := t.TempDir()
				deps.PullRequest.RecordPath = filepath.Join(dir, "pull-request.json")
				deps.PullRequest.RecordLockPath = filepath.Join(dir, "pull-request.lock")
				deps.PullRequest.Mode = func() (string, error) { return tt.mode, nil }
			}
			fz := &Finalize{deps: deps}
			start := time.Now().UTC()

			end := fz.joinQueue(context.Background(), summaryparser.Summary{Title: "A title", Body: "A body."}, "")

			if end != nil {
				t.Fatalf("joinQueue() ending = %+v; want the call to go on", end)
			}
			entry, found, err := deps.Queue.Read("me")
			if err != nil || found != tt.wantEntry {
				t.Fatalf("queue entry of me = %+v, found %v, %v; want found %v", entry, found, err, tt.wantEntry)
			}
			if !tt.wantEntry {
				return
			}
			trailer := "\n\n" + fabriclayout.LandingTrailerKey + ": me"
			if entry.Pair != deps.WorktreeRoot || entry.RunID != "seeded-1" || entry.PID != 222 || entry.StartTime != "t2" ||
				entry.TaskHead != "task-head" || entry.RecordsHead != "records-head" || !strings.HasSuffix(entry.Message, trailer) {
				t.Errorf("entry = %+v; want the run's pair, run id, process, heads and a message ending in %q", entry, trailer)
			}
			if entry.TrueMerge != tt.wantTrueMerge {
				t.Errorf("entry TrueMerge = %v; want %v", entry.TrueMerge, tt.wantTrueMerge)
			}
			if wantMergeTask := tt.mode == beamsetting.PullRequestMergeIn; entry.MergeTask != wantMergeTask {
				t.Errorf("entry MergeTask = %v; want %v", entry.MergeTask, wantMergeTask)
			}
			if entry.JoinedAt.Before(start) || entry.JoinedAt.After(time.Now().UTC()) {
				t.Errorf("entry joined at %v; want a time during the call", entry.JoinedAt)
			}
		})
	}
}

// basePinnedParent is a parent pair that answers a scripted head and records each move of its code branch.
type basePinnedParent struct {
	head    string
	moved   bool
	moveErr error
	moves   [][2]string
	// onMove runs at each move, before it is answered.
	onMove func()
}

// HeadSHA returns the scripted head.
func (p *basePinnedParent) HeadSHA() (string, error) { return p.head, nil }

// CurrentBranch returns "main".
func (p *basePinnedParent) CurrentBranch() (string, error) { return "main", nil }

// CodeDivergedWayForward returns no steps.
func (p *basePinnedParent) CodeDivergedWayForward(string) (string, error) { return "", nil }

// CodePushStep returns no push.
func (p *basePinnedParent) CodePushStep() (string, error) { return "", nil }

// MidMerge returns an empty mid-merge state.
func (p *basePinnedParent) MidMerge() (fabriclayout.MidMergeState, error) {
	return fabriclayout.MidMergeState{}, nil
}

// FastForwardPair returns an empty fast-forward result.
func (p *basePinnedParent) FastForwardPair(fabricengine.SyncOptions) (fabriclayout.FastForwardResult, error) {
	return fabriclayout.FastForwardResult{}, nil
}

// CodeDirtyPaths returns no dirty path.
func (p *basePinnedParent) CodeDirtyPaths() (string, []string, error) { return "", nil, nil }

// MoveCodeTo records the move from base to tip and returns the scripted answer.
func (p *basePinnedParent) MoveCodeTo(base, tip string) (bool, error) {
	p.moves = append(p.moves, [2]string{base, tip})
	p.onMove()
	return p.moved, p.moveErr
}

func TestParentMove_MarksGuardsAndRefusesAsEachWayToLandDoes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	oneMove := [][2]string{{"base", "chain-1"}}
	dirty := &fabricengine.MergeGuardError{Reasons: []string{"worktree dirty"}, Checkout: "/hub/parent", DirtyPaths: []string{"a b.go"}}
	detached := &fabricengine.MergeGuardError{Reasons: []string{"checkout is not on a branch"}}
	broken := errors.New("index locked")
	tests := []struct {
		name string
		// head is the parent's head when the move is judged;
		// the batch was built on base.
		head string
		// moved is what the parent's move answers.
		moved bool
		// moveErr is what the parent's move fails with.
		moveErr error
		// lockLost leaves the parent lock with no record naming the run.
		lockLost bool
		// alone lands the run with no batch.
		alone     bool
		pushesOff bool
		// recordsUnread fails the read of the run's records commit.
		recordsUnread bool
		// wantLanded is the first answer: true when the call ends, false when the parent is to be read again.
		wantLanded bool
		wantHalt   bool
		// wantReason is part of the reason of a Stuck that halts nothing, and wantErr part of the call's error.
		wantReason string
		wantErr    string
		wantMoves  [][2]string
		// wantNoMark asserts that no mark stood during the move, and wantMarkKept that one stands after the call.
		wantNoMark   bool
		wantMarkKept bool
		// wantRecords is the records commit the mark holds during the move, the run's own head when empty.
		wantRecords string
	}{
		{name: "AParentThatMovedFromTheBaseIsNotMoved", head: "moved-head", wantLanded: false},
		{name: "AMoveThatFastForwardsNothingBuildsTheChainAgain", head: "base", wantLanded: false, wantMoves: oneMove},
		{name: "ALockThatNoLongerNamesTheRunHaltsBeforeAnyMove", head: "base", lockLost: true, wantLanded: true, wantHalt: true},
		{name: "ABatchMarksItsMoveWithPushesOffToo", head: "base", pushesOff: true, wantMoves: oneMove},
		{name: "ADirtyParentStopsABatch", head: "base", moveErr: dirty, wantLanded: true, wantReason: `/hub/parent has uncommitted tracked paths: "a b.go"`, wantMoves: oneMove},
		{name: "ADetachedParentStopsABatchNamingTheBranchToCheckOut", head: "base", moveErr: detached, wantLanded: true, wantReason: `check out the parent branch "main"`, wantMoves: oneMove},
		{name: "AFailedMoveFailsABatch", head: "base", moveErr: broken, wantLanded: true, wantErr: "move the parent onto the chain: index locked", wantMoves: oneMove},
		{name: "AMoveThatFastForwardsNothingSendsALoneRunBack", head: "base", alone: true, wantMoves: oneMove, wantMarkKept: true},
		{name: "ALoneRunMarksNoMoveWithPushesOff", head: "base", alone: true, pushesOff: true, wantMoves: oneMove, wantNoMark: true},
		{name: "ADirtyParentStopsALoneRun", head: "base", alone: true, moveErr: dirty, wantLanded: true, wantReason: `/hub/parent has uncommitted tracked paths: "a b.go"`, wantMoves: oneMove, wantMarkKept: true},
		{name: "ADetachedParentStopsALoneRunAsAFailedMerge", head: "base", alone: true, moveErr: detached, wantLanded: true, wantReason: "parent-side merge failed: fabricengine: merge preconditions failed: checkout is not on a branch", wantMoves: oneMove, wantMarkKept: true},
		{name: "AFailedMoveStopsALoneRun", head: "base", alone: true, moveErr: broken, wantLanded: true, wantReason: "parent-side merge failed: index locked", wantMoves: oneMove, wantMarkKept: true},
		{name: "AnUnreadableRecordsCommitMarksABatchWithItsEntrysOwn", head: "base", recordsUnread: true, wantMoves: oneMove, wantRecords: "entry-records"},
		{name: "AnUnreadableRecordsCommitFailsALoneRunBeforeItsMove", head: "base", alone: true, recordsUnread: true, wantLanded: true, wantErr: "read the records commit the landing holds"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			deps.Slug = "me"
			deps.Queue = &landingqueue.Store{Dir: t.TempDir(), Branch: "main"}
			deps.RecordsHead = func() (string, error) { return "records-head", nil }
			deps.RecordsToHold = func(records string) (string, error) { return records, nil }
			deps.LandLocally = func(string) error { return nil }
			deps.BuildChain = chainLandingAt("chain-1")
			deps.PushSkipped = tt.pushesOff
			if tt.recordsUnread {
				deps.RecordsHead = func() (string, error) { return "", errors.New("records unreadable") }
			}
			fz := &Finalize{deps: deps, gated: gatedPair{parentHead: "base", taskHead: "task-head"}}
			if tt.lockLost {
				fz.guard = newParentGuard(deps)
			}
			parent := &basePinnedParent{head: tt.head, moved: tt.moved, moveErr: tt.moveErr}
			parent.onMove = func() {
				mark, marked, err := deps.Queue.ReadMark()
				if err != nil || marked == tt.wantNoMark {
					t.Errorf("move mark standing during the move = %v, %v; want %v", marked, err, !tt.wantNoMark)
				}
				wantRecords := cmp.Or(tt.wantRecords, "records-head")
				if !tt.wantNoMark && (len(mark.Members) != 1 || mark.Members[0].Records != wantRecords) {
					t.Errorf("marked members = %+v; want one holding records commit %q", mark.Members, wantRecords)
				}
			}

			var landed bool
			var end *ending
			if tt.alone {
				var moved string
				_, moved, end = fz.moveParentToGated(context.Background(), parent, fabricengine.ChainLink{Slug: "me", TaskHead: "task-head"})
				landed = moved == ""
			} else {
				members := []batchMember{{entry: landingqueue.Entry{Slug: "me", TaskHead: "task-head", RecordsHead: "entry-records"}, deps: deps}}
				prefix := []fabricengine.ChainCommit{{Slug: "me", Commit: "chain-1"}}
				landed, end = fz.landPrefix(context.Background(), parent, "base", prefix, members, "")
			}

			if landed != tt.wantLanded {
				t.Errorf("the call ends = %v; want %v", landed, tt.wantLanded)
			}
			if wantEnd := tt.wantHalt || tt.wantReason != "" || tt.wantErr != ""; (end != nil) != wantEnd {
				t.Fatalf("ending = %+v; want one: %v", end, wantEnd)
			}
			if end != nil && (end.out.Halt != tt.wantHalt || (end.err == nil) != (end.outcome == shedengine.Stuck)) {
				t.Errorf("ending = %+v; want an error or a Stuck, halting = %v", end, tt.wantHalt)
			}
			if tt.wantHalt && !strings.HasPrefix(end.out.Reason, LandingStopPrefix) {
				t.Errorf("reason = %q; want it to open with %q", end.out.Reason, LandingStopPrefix)
			}
			if tt.wantReason != "" && !strings.Contains(end.out.Reason, tt.wantReason) {
				t.Errorf("reason = %q; want it to hold %q", end.out.Reason, tt.wantReason)
			}
			if tt.wantErr != "" && (end.err == nil || !strings.Contains(end.err.Error(), tt.wantErr)) {
				t.Errorf("error = %v; want it to hold %q", end.err, tt.wantErr)
			}
			if len(parent.moves) != len(tt.wantMoves) || (len(tt.wantMoves) == 1 && parent.moves[0] != tt.wantMoves[0]) {
				t.Errorf("parent moves = %v; want %v", parent.moves, tt.wantMoves)
			}
			if _, marked, err := deps.Queue.ReadMark(); err != nil || marked != tt.wantMarkKept {
				t.Errorf("move mark standing = %v, %v after the call; want %v", marked, err, tt.wantMarkKept)
			}
		})
	}
}

func TestGateChainCommit_ARestoreThatFailsHaltsNamingItsPathsAndKeepsTheMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dir := t.TempDir()
	markers, restoreAttempts := 0, 0
	verify := func(context.Context, verifytree.Paths, verifytree.Site, string) (verifytree.Result, error) {
		return verifytree.Result{Status: verifytree.StatusPassed}, nil
	}
	fz := &Finalize{
		deps: Deps{
			GateKey:       "finalize",
			WorktreeRoot:  dir,
			VerifyDir:     filepath.Join(dir, "verify"),
			ParentBranch:  "main",
			VerifyCommand: func(string) (string, error) { return "lym gate test --wait --tier 0 --all", nil },
			TaskHead:      func() (string, error) { return "task-head", nil },
			Detach: DetachDeps{
				WriteMarker: func() error { markers++; return nil },
				Checkout:    func(string) error { return nil },
				Discard:     func() ([]string, error) { return nil, nil },
				Restore: func() error {
					restoreAttempts++
					return context.DeadlineExceeded
				},
			},
		},
		gate: verifyGate{verify: verify, dirty: func(string) ([]string, error) {
			if restoreAttempts == 0 {
				return nil, nil
			}
			return []string{"stray.txt"}, nil
		}},
	}

	_, _, _, end := fz.gateChainCommit(context.Background(), "chain-commit", testsProbe{})

	if end == nil || end.outcome != shedengine.Stuck || !end.out.Halt {
		t.Fatalf("gateChainCommit() ending = %+v; want a halting Stuck", end)
	}
	for _, want := range []string{"chain-commit", `"stray.txt"`, "`lym loom resume`"} {
		if !strings.Contains(end.out.Reason, want) {
			t.Errorf("reason = %q; want it to hold %q", end.out.Reason, want)
		}
	}
	if markers != 1 {
		t.Errorf("detach markers written = %d; want one, left standing for the resume", markers)
	}
}
