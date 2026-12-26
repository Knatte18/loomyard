// finalize_queue_rules_test.go covers the queue rules Finalize applies to a landing over fake seams:
// the entry a run writes when it joins the queue, the guards on a batch's move of the parent,
// and the halt of a batch gate whose worktree cannot be put back on its branch.

package landingshed

import (
	"context"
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
			if entry.Pair != deps.WorktreeRoot || entry.RunID != "r1" || entry.PID != 222 || entry.StartTime != "t2" ||
				entry.TaskHead != "task-head" || entry.RecordsHead != "records-head" || !strings.HasSuffix(entry.Message, trailer) {
				t.Errorf("entry = %+v; want the run's pair, owner, heads and a message ending in %q", entry, trailer)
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
	head  string
	moved bool
	moves [][2]string
}

// Merge returns an empty merge result.
func (p *basePinnedParent) Merge(string, fabriclayout.MergeOptions) (fabriclayout.MergeResult, error) {
	return fabriclayout.MergeResult{}, nil
}

// HeadSHA returns the scripted head.
func (p *basePinnedParent) HeadSHA() (string, error) { return p.head, nil }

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
	return p.moved, nil
}

func TestLandPrefix_MovesTheParentOnlyFromItsBaseWhileTheLockIsHeld(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// head is the parent's head when the move is judged;
		// the batch was built on base.
		head string
		// moved is what the parent's move answers.
		moved bool
		// lockLost leaves the parent lock with no record naming the run.
		lockLost bool
		// wantLanded is the first answer: true when the call ends, false when the chain is built again.
		wantLanded bool
		wantHalt   bool
		wantMoves  [][2]string
	}{
		{name: "AParentThatMovedFromTheBaseIsNotMoved", head: "moved-head", wantLanded: false},
		{name: "AMoveThatFastForwardsNothingBuildsTheChainAgain", head: "base", wantLanded: false, wantMoves: [][2]string{{"base", "chain-1"}}},
		{name: "ALockThatNoLongerNamesTheRunHaltsBeforeAnyMove", head: "base", lockLost: true, wantLanded: true, wantHalt: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps := newTestDeps(t)
			deps.Slug = "me"
			deps.Queue = &landingqueue.Store{Dir: t.TempDir(), Branch: "main"}
			deps.RecordsHead = func() (string, error) { return "records-head", nil }
			deps.RecordsToHold = func(records string) (string, error) { return records, nil }
			fz := &Finalize{deps: deps}
			if tt.lockLost {
				fz.guard = newParentGuard(deps)
			}
			parent := &basePinnedParent{head: tt.head, moved: tt.moved}
			members := []batchMember{{entry: landingqueue.Entry{Slug: "me", TaskHead: "task-head"}, deps: deps}}
			prefix := []fabricengine.ChainCommit{{Slug: "me", Commit: "chain-1"}}

			landed, end := fz.landPrefix(context.Background(), parent, "base", prefix, members, "")

			if landed != tt.wantLanded {
				t.Errorf("landPrefix() landed = %v; want %v", landed, tt.wantLanded)
			}
			if halted := end != nil && end.outcome == shedengine.Stuck && end.out.Halt; halted != tt.wantHalt || (end != nil) != tt.wantHalt {
				t.Errorf("landPrefix() ending = %+v; want a halting Stuck = %v", end, tt.wantHalt)
			}
			if tt.wantHalt && !strings.HasPrefix(end.out.Reason, LandingStopPrefix) {
				t.Errorf("landPrefix() reason = %q; want it to open with %q", end.out.Reason, LandingStopPrefix)
			}
			if len(parent.moves) != len(tt.wantMoves) || (len(tt.wantMoves) == 1 && parent.moves[0] != tt.wantMoves[0]) {
				t.Errorf("parent moves = %v; want %v", parent.moves, tt.wantMoves)
			}
			if _, marked, err := deps.Queue.ReadMark(); err != nil || marked {
				t.Errorf("move mark standing = %v, %v; want none after the call", marked, err)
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
