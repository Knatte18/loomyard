// prreview_wait_test.go covers the wait of the PR-Review row.
// Each state of the pull request and the task worktree has a known effect: the wait ends or goes on.
// The wait gates and pushes the commits made in the task worktree.

package landingshed

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// waitWorld is the world a PR-Review wait runs in.
// It scripts the heads and dirty paths, and it runs a clock that moves only when the wait sleeps.
// It also records every push.
// onSleep runs after each sleep with its 1-based count, so a test changes the world between two wakes.
type waitWorld struct {
	deps   Deps
	api    *fakePullRequestAPI
	tree   *fakeVerifyTree
	cancel context.CancelFunc

	now    time.Time
	sleeps int
	head   string
	dirty  []string
	pushes []string
	// missing is what the CommitsMissing seam answers, and missingErr is the error it fails with.
	// missingCalls records each call as "<merged>|<task>".
	missing      []string
	missingErr   error
	missingCalls []string
	onSleep      func(w *waitWorld, n int)
}

// newWaitWorld builds a world over scripts, with the task head "h1", a clean tree and no gate command.
func newWaitWorld(t *testing.T, scripts map[string][]scriptedCall) (*waitWorld, context.Context) {
	t.Helper()
	api := &fakePullRequestAPI{scripts: scripts}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w := &waitWorld{
		deps:   prReviewTestDeps(t, api),
		api:    api,
		tree:   &fakeVerifyTree{result: verifytree.Result{Status: verifytree.StatusPassed}},
		cancel: cancel,
		now:    prReviewFixtureNow,
		head:   "h1",
	}
	w.deps.TaskHead = func() (string, error) { return w.head, nil }
	w.deps.GateKey = "pr-review"
	pr := &w.deps.PullRequest
	pr.DirtyPaths = func() ([]string, error) { return w.dirty, nil }
	pr.PushTask = func() error {
		w.pushes = append(w.pushes, w.head)
		return nil
	}
	pr.CommitsMissing = func(merged, task string) ([]string, error) {
		w.missingCalls = append(w.missingCalls, merged+"|"+task)
		return w.missing, w.missingErr
	}
	pr.Now = func() time.Time { return w.now }
	pr.Sleep = func(ctx context.Context, d time.Duration) error {
		w.sleeps++
		w.now = w.now.Add(d)
		if w.onSleep != nil {
			w.onSleep(w, w.sleeps)
		}
		return ctx.Err()
	}
	return w, ctx
}

// withGateCommand makes the row's gate run a command, which the world's fake verify tree answers.
func (w *waitWorld) withGateCommand() {
	w.deps.VerifyCommand = func(string) (string, error) { return "gate cmd", nil }
}

// cancelAfter cancels the wait's context at the n-th sleep, ending a wait that would otherwise keep waiting.
func (w *waitWorld) cancelAfter(n int) {
	w.onSleep = func(w *waitWorld, count int) {
		if count >= n {
			w.cancel()
		}
	}
}

func TestPRReview_Wait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const editSeven = "Edit 7|Change title|" + wantPRBody
	const cancelStep = "lym batten cancel the-slug"
	const doneStep = `lym board set-status '{"slug":"the-slug","status":"done"}'`
	open := scriptedCall{status: pullrequest.Status{State: pullrequest.StateOpen}}
	closed := scriptedCall{status: pullrequest.Status{State: pullrequest.StateClosed}}
	mergedAt := func(head string) scriptedCall {
		return scriptedCall{status: pullrequest.Status{State: pullrequest.StateMerged, HeadSHA: head}}
	}
	approvedAt := func(head string, changesRequested bool) scriptedCall {
		return scriptedCall{status: pullrequest.Status{State: pullrequest.StateOpen, HeadSHA: head, Approved: true, ChangesRequested: changesRequested}}
	}
	statusScript := func(calls ...scriptedCall) map[string][]scriptedCall {
		return map[string][]scriptedCall{"Status": calls}
	}
	seed := func(gated string, mutate ...func(*pullrequest.Record)) *pullrequest.Record {
		rec := &pullrequest.Record{Number: 7, URL: "u7", GatedHead: gated}
		for _, m := range mutate {
			m(rec)
		}
		return rec
	}
	recorded := func(gated string, mutate ...func(*pullrequest.Record)) *pullrequest.Record {
		rec := seed(gated, mutate...)
		rec.Base, rec.Head = "main", "task"
		return rec
	}
	withContinue := func(r *pullrequest.Record) { r.Continue = true }
	withReviewEnded := func(r *pullrequest.Record) { r.ReviewEnded = true }
	writeContinue := func(w *waitWorld) {
		err := pullrequest.UpdateRecord(w.deps.PullRequest.RecordPath, w.deps.PullRequest.RecordLockPath, func(r *pullrequest.Record) error {
			r.Continue = true
			return nil
		})
		if err != nil {
			t.Errorf("write the continue flag: %v", err)
		}
	}
	failingGate := func(w *waitWorld) {
		w.withGateCommand()
		w.tree.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1, Log: "/logs/gate.log"}
	}

	// passesOnlyInItsRerun gates with first, and with a pass from the second run on.
	passesOnlyInItsRerun := func(first verifytree.Result) func(*waitWorld) {
		return func(w *waitWorld) {
			w.withGateCommand()
			w.cancelAfter(2)
			w.tree.onVerify = func() {
				w.tree.result = first
				if w.tree.verifyCalls > 1 {
					w.tree.result = verifytree.Result{Status: verifytree.StatusPassed}
				}
			}
		}
	}

	// openAtGitHubHead is an open pull request whose branch on GitHub is at head.
	openAtGitHubHead := func(head string) scriptedCall {
		return scriptedCall{status: pullrequest.Status{State: pullrequest.StateOpen, HeadSHA: head}}
	}

	tests := []struct {
		name    string
		record  *pullrequest.Record
		scripts map[string][]scriptedCall
		head    string
		dirty   []string
		setup   func(w *waitWorld)

		wantOutcome shedengine.Outcome
		wantHalt    bool
		wantReason  []string
		wantErr     error
		wantCalls   []string
		wantRecord  *pullrequest.Record
		// noEntryPush marks a row whose task head is not the recorded gated head, so Call itself pushes nothing.
		noEntryPush bool
		// entryHalt marks a row whose entry halts, so Call pushes nothing and never starts the wait.
		entryHalt bool
		// gatePushes counts the pushes the wait makes after Call's own.
		gatePushes int
		check      func(t *testing.T, w *waitWorld)
	}{
		{
			name: "MergedAtTheGatedHeadOnACleanTreeIsDone", record: seed("h1"), scripts: statusScript(mergedAt("h1")),
			wantOutcome: shedengine.Done, wantCalls: []string{"Status 7"}, wantRecord: seed("h1"),
		},
		{
			name: "MergedOnADirtyTreeHaltsNamingTheFiles", record: seed("h1"), scripts: statusScript(mergedAt("h1")), dirty: []string{"wip.go"},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"uncommitted changes: wip.go", "lym loom resume"},
		},
		{
			name: "MergedWithoutTaskCommitsHaltsNamingThemAndTheBoardWayForward", record: seed("h1"), scripts: statusScript(mergedAt("h1")),
			setup:       func(w *waitWorld) { w.missing = []string{"abc1234 late fix"} },
			wantOutcome: shedengine.Stuck, wantHalt: true,
			wantReason: []string{"abc1234 late fix", cancelStep, doneStep},
		},
		{
			name: "MergedAtACommitTheParentFetchBringsIsJudgedByThatCommit", record: seed("h1"), scripts: statusScript(mergedAt("m9")),
			setup: func(w *waitWorld) {
				w.missingErr = errors.New("reference m9 not found")
				w.deps.ReadParentTips = func(fetch bool) (fabriclayout.ParentTips, error) {
					if fetch {
						w.missing, w.missingErr = []string{"abc1234 late fix"}, nil
					}
					return fabriclayout.ParentTips{}, nil
				}
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"without these task commits: abc1234 late fix"},
		},
		{
			name: "MergedAtACommitNoFetchBringsHaltsNamingTheCancel", record: seed("h1"), scripts: statusScript(mergedAt("m9")),
			setup: func(w *waitWorld) {
				w.missingErr = errors.New("reference m9 not found")
				w.deps.ReadParentTips = func(bool) (fabriclayout.ParentTips, error) { return fabriclayout.ParentTips{}, nil }
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"reference m9 not found", "compare the commits GitHub lists", cancelStep, doneStep},
		},
		{
			name: "MergedAtAnotherHeadHaltsNamingBothHeadsAndTheCancel", record: seed("h1"), scripts: statusScript(mergedAt("m9")),
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"m9", "h1", cancelStep, doneStep},
		},
		{
			name: "MergedAtAnUngatedTaskHeadHaltsWithoutGatingOrPushingIt", record: seed("h1"), scripts: statusScript(mergedAt("h2")), head: "h2", noEntryPush: true,
			setup:       func(w *waitWorld) { w.withGateCommand() },
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"h2", "h1", cancelStep, doneStep},
			check: func(t *testing.T, w *waitWorld) {
				if w.tree.verifyCalls != 0 {
					t.Errorf("the gate ran %d times on a merged pull request; want none", w.tree.verifyCalls)
				}
			},
		},
		{
			name: "AHeadMovedAfterTheEntryPollIsNotGatedWhenTheForcedPollReadsItMerged", record: seed("h1"), scripts: statusScript(open, mergedAt("h2")),
			setup: func(w *waitWorld) {
				w.withGateCommand()
				w.onSleep = func(w *waitWorld, n int) {
					if n == 1 {
						w.head = "h2"
					}
				}
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"h2", "h1", cancelStep, doneStep},
			check: func(t *testing.T, w *waitWorld) {
				if w.tree.verifyCalls != 0 {
					t.Errorf("the gate ran %d times on a merged pull request; want none", w.tree.verifyCalls)
				}
			},
		},
		{
			name: "ClosedWithoutAFlagHaltsNamingReopenAndCancel", record: seed("h1"), scripts: statusScript(closed),
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"reopen it on GitHub", "lym batten cancel the-slug"},
		},
		{
			name: "ReviewEndedOnADirtyTreeHaltsNamingTheFiles", record: seed("h1", withReviewEnded), scripts: statusScript(closed), dirty: []string{"wip.go"},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"uncommitted changes: wip.go", "discard them", "lym loom resume"},
		},
		{
			name: "ContinueOnAClosedPullRequestAtTheGatedHeadIsDoneAndRecordsIt", record: seed("h1", withContinue), scripts: statusScript(closed),
			wantOutcome: shedengine.Done, wantRecord: seed("h1", withContinue, withReviewEnded),
		},
		{
			name: "ContinueOnAClosedPullRequestOnADirtyTreeKeepsWaiting", record: seed("h1", withContinue), scripts: statusScript(closed), dirty: []string{"wip.go"},
			setup:   func(w *waitWorld) { w.cancelAfter(3) },
			wantErr: context.Canceled, wantCalls: []string{"Status 7"}, wantRecord: seed("h1", withContinue),
		},
		{
			name: "ContinueOnAnOpenPullRequestAtTheGatedHeadRecordsTheEndingLeavesItOpenAndIsDone", record: seed("h1", withContinue), scripts: statusScript(open),
			wantOutcome: shedengine.Done, wantCalls: []string{"Status 7", editSeven},
			wantRecord: recorded("h1", withContinue, withReviewEnded),
		},
		{
			name: "ReviewEndedOnAnOpenPullRequestOnADirtyTreeHaltsNamingTheFiles", record: seed("h1", withContinue, withReviewEnded), scripts: statusScript(open), dirty: []string{"wip.go"},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"uncommitted changes: wip.go", "discard them", "lym loom resume"},
		},
		{
			name: "ContinueOnAnOpenPullRequestAtAnUngatedCleanHeadGatesItAndEndsTheReview", record: seed("h1", withContinue), scripts: statusScript(open), head: "h2", noEntryPush: true,
			setup:       func(w *waitWorld) { w.withGateCommand() },
			wantOutcome: shedengine.Done, gatePushes: 1,
			wantCalls:  []string{"Status 7", editSeven},
			wantRecord: recorded("h2", withContinue, withReviewEnded),
			check: func(t *testing.T, w *waitWorld) {
				if w.tree.verifyCalls != 1 {
					t.Errorf("the gate ran %d times; want once over the ungated head", w.tree.verifyCalls)
				}
			},
		},
		{
			name: "ContinueOnAnOpenPullRequestOnADirtyTreeKeepsWaiting", record: seed("h1", withContinue), scripts: statusScript(open), dirty: []string{"wip.go"},
			setup:   func(w *waitWorld) { w.cancelAfter(2) },
			wantErr: context.Canceled, wantRecord: recorded("h1", withContinue),
		},
		{
			name: "ApprovalAtTheGatedAndTaskHeadIsDone", record: seed("h1"), scripts: statusScript(approvedAt("h1", false)),
			wantOutcome: shedengine.Done, wantCalls: []string{"Status 7", editSeven}, wantRecord: recorded("h1"),
		},
		{
			name: "ApprovalOnADirtyTreeKeepsWaiting", record: seed("h1"), scripts: statusScript(approvedAt("h1", false)), dirty: []string{"wip.go"},
			setup:   func(w *waitWorld) { w.cancelAfter(2) },
			wantErr: context.Canceled,
		},
		{
			name: "ApprovalOfAnOlderHeadKeepsWaiting", record: seed("h1"), scripts: statusScript(approvedAt("h0", false)),
			setup: func(w *waitWorld) { w.cancelAfter(2) }, wantErr: context.Canceled,
		},
		{
			name: "ACommentAfterAChangeRequestKeepsWaiting", record: seed("h1"), scripts: statusScript(approvedAt("h1", true)),
			setup: func(w *waitWorld) { w.cancelAfter(2) }, wantErr: context.Canceled,
		},
		{
			name: "ADirtyTreeWaitsWithoutGating", record: seed("h1"), scripts: statusScript(open), head: "h2", noEntryPush: true, dirty: []string{"wip.go"},
			setup:   func(w *waitWorld) { w.withGateCommand(); w.cancelAfter(2) },
			wantErr: context.Canceled, wantRecord: recorded("h1"),
			check: func(t *testing.T, w *waitWorld) {
				if w.tree.verifyCalls != 0 {
					t.Errorf("the gate ran %d times on a dirty tree; want none", w.tree.verifyCalls)
				}
			},
		},
		{
			name: "AMovedCleanHeadIsGatedPushedAndRecorded", record: seed("h1"), scripts: statusScript(open), head: "h2", noEntryPush: true,
			setup: func(w *waitWorld) {
				w.withGateCommand()
				w.cancelAfter(2)
				push := w.deps.PullRequest.PushTask
				w.deps.PullRequest.PushTask = func() error {
					if w.tree.verifyCalls != 1 {
						t.Errorf("pushed after %d gate runs; want the push after the one gate run", w.tree.verifyCalls)
					}
					return push()
				}
			},
			wantErr: context.Canceled, gatePushes: 1, wantRecord: recorded("h2"),
			check: func(t *testing.T, w *waitWorld) {
				if w.tree.verifyCalls != 1 {
					t.Errorf("the gate ran %d times; want once for the one moved head", w.tree.verifyCalls)
				}
			},
		},
		{
			name: "AGateFailureOnAPullRequestClosedWithNoFlagHaltsAndMailsNothing", record: seed("h1"), scripts: statusScript(closed), head: "h2", noEntryPush: true,
			setup:       failingGate,
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"refused task head h2", "lym loom resume"},
			wantRecord: seed("h1"),
		},
		{
			name: "AGateShellASignalEndedOnAPullRequestClosedWithNoFlagSaysSo", record: seed("h1"), scripts: statusScript(closed), head: "h2", noEntryPush: true,
			setup: func(w *waitWorld) {
				w.withGateCommand()
				w.tree.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: -1, Log: "/logs/gate.log"}
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"refused task head h2", "the pr-review gate's shell was ended by a signal; output: "},
		},
		{
			name: "AGateFailureInAnEndedReviewHaltsAndMailsNothing", record: seed("h1", withReviewEnded), scripts: statusScript(open),
			setup: func(w *waitWorld) {
				failingGate(w)
				// The entry reads the gated head, and the first wake reads a commit made since.
				reads := 0
				w.deps.TaskHead = func() (string, error) {
					reads++
					if reads == 1 {
						return "h1", nil
					}
					return "h2", nil
				}
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"refused task head h2", "lym loom resume"},
		},
		{
			name: "ARunnerCrashHaltsTheRowNamingTheCrashAndMailsNothing", record: seed("h1"), scripts: statusScript(open), head: "h2", noEntryPush: true,
			setup: func(w *waitWorld) {
				w.withGateCommand()
				w.tree.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 134, Cause: gateslot.CauseRunnerCrash, Detail: "gate test runner crashed with no failing test: tier1 (exit 134, SIGABRT)", Log: "/logs/gate.log"}
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{LandingStopPrefix, "tier1 (exit 134, SIGABRT)"},
		},
		{
			name: "AGateConfigThatDidNotLoadIsGatedOnceMoreAndItsPassPushed", record: seed("h1"), scripts: statusScript(open), head: "h2", noEntryPush: true,
			setup:   passesOnlyInItsRerun(verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1, Cause: gateslot.CauseConfigRefused}),
			wantErr: context.Canceled, gatePushes: 1, wantRecord: recorded("h2"),
		},
		{
			name: "ALostPrebuiltBinaryIsGatedOnceMoreAndItsPassPushed", record: seed("h1"), scripts: statusScript(open), head: "h2", noEntryPush: true,
			setup:   passesOnlyInItsRerun(verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1, Cause: gateslot.CausePrebuiltLost}),
			wantErr: context.Canceled, gatePushes: 1, wantRecord: recorded("h2"),
		},
		{
			name: "AGateTheCPUWatchdogQuitNamesTheWindowAndTheKeyToRaise", record: seed("h1"), scripts: statusScript(closed), head: "h2", noEntryPush: true,
			setup: func(w *waitWorld) {
				failingGate(w)
				w.deps.VerifyDir = t.TempDir()
				w.tree.writeLog = func(path string) {
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Error(err)
					}
					if err := os.WriteFile(path, []byte(gateslot.WatchdogLine("a.test", 7, 90*time.Second)+"\n"), 0o644); err != nil {
						t.Error(err)
					}
				}
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"refused task head h2", "busy for 1m30s", "gate.busy_quit_sec"},
		},
		{
			name: "AForeignGitHubHeadAtEntryHaltsNamingItsCommitsAndPushesNothing", record: seed("h1"), scripts: statusScript(openAtGitHubHead("x9")), entryHalt: true,
			setup:       func(w *waitWorld) { w.missing = []string{"abc1234 hand fix"} },
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"x9", "abc1234 hand fix"},
			wantCalls: []string{"Status 7"},
			check: func(t *testing.T, w *waitWorld) {
				if diff := cmp.Diff([]string{"h1|x9"}, w.missingCalls); diff != "" {
					t.Errorf("CommitsMissing calls mismatch (-want +got):\n%s", diff)
				}
			},
		},
		{
			name: "AForeignGitHubHeadBesideATaskHeadMovedDuringTheWaitHaltsBeforeTheGate", record: seed("h1"), scripts: statusScript(open, openAtGitHubHead("x9")),
			setup: func(w *waitWorld) {
				w.withGateCommand()
				w.missing = []string{"abc1234 hand fix"}
				w.onSleep = func(w *waitWorld, n int) {
					if n == 1 {
						w.head = "h2"
					}
				}
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"holds these commits the task worktree lacks: abc1234 hand fix"},
			check: func(t *testing.T, w *waitWorld) {
				if w.tree.verifyCalls != 0 {
					t.Errorf("the gate ran %d times beside a hand commit; want none", w.tree.verifyCalls)
				}
			},
		},
		{
			name: "AForeignGitHubHeadHaltsAContinuedReviewWithoutRecordingAnEnding", record: seed("h1"), scripts: statusScript(open, openAtGitHubHead("x9")),
			setup: func(w *waitWorld) {
				w.missing = []string{"abc1234 hand fix"}
				w.onSleep = func(w *waitWorld, n int) {
					if n == 1 {
						writeContinue(w)
					}
				}
			},
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"holds these commits the task worktree lacks: abc1234 hand fix"},
			wantRecord: recorded("h1", withContinue),
		},
		{
			name: "AGitHubHeadTheTaskWorktreeCannotReadHaltsNamingTheReadError", record: seed("h1"), scripts: statusScript(openAtGitHubHead("x9")), entryHalt: true,
			setup:       func(w *waitWorld) { w.missingErr = errors.New("unknown revision x9") },
			wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: []string{"unknown revision x9"},
			wantCalls: []string{"Status 7"},
		},
		{
			name: "AHeadMovedDuringTheGateDiscardsTheVerdict", record: seed("h1"), scripts: statusScript(open), head: "h2", noEntryPush: true,
			setup: func(w *waitWorld) {
				w.withGateCommand()
				w.tree.onVerify = func() { w.head = "h3" }
				w.cancelAfter(1)
			},
			wantErr: context.Canceled, wantRecord: recorded("h1"),
		},
		{
			name: "ATreeDirtiedDuringTheGateDiscardsTheVerdict", record: seed("h1"), scripts: statusScript(open), head: "h2", noEntryPush: true,
			setup: func(w *waitWorld) {
				w.withGateCommand()
				w.tree.onVerify = func() { w.dirty = []string{"wip.go"} }
				w.cancelAfter(1)
			},
			wantErr: context.Canceled, wantRecord: recorded("h1"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w, ctx := newWaitWorld(t, tt.scripts)
			if tt.head != "" {
				w.head = tt.head
			}
			w.dirty = tt.dirty
			if tt.setup != nil {
				tt.setup(w)
			}
			if err := pullrequest.WriteRecord(w.deps.PullRequest.RecordPath, w.deps.PullRequest.RecordLockPath, *tt.record); err != nil {
				t.Fatalf("write record: %v", err)
			}
			row := NewPRReview("PR-Review", w.deps)
			row.gate.verify = w.tree.verify

			outcome, pointer, err := row.Call(ctx)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Call() error = %v; want %v", err, tt.wantErr)
			}
			if err == nil {
				if outcome != tt.wantOutcome || pointer.Halt != tt.wantHalt {
					t.Errorf("Call() = %q, halt %v; want %q, halt %v (reason %q)", outcome, pointer.Halt, tt.wantOutcome, tt.wantHalt, pointer.Reason)
				}
				for _, want := range tt.wantReason {
					if !strings.Contains(pointer.Reason, want) {
						t.Errorf("Call() reason %q lacks %q", pointer.Reason, want)
					}
				}
			}
			if tt.wantCalls != nil {
				if diff := cmp.Diff(tt.wantCalls, w.api.calls); diff != "" {
					t.Errorf("GitHub calls mismatch (-want +got):\n%s", diff)
				}
			}
			wantPushes := tt.gatePushes
			if !tt.noEntryPush && !tt.entryHalt {
				wantPushes++
			}
			if len(w.pushes) != wantPushes {
				t.Errorf("pushed %d times (%q); want %d", len(w.pushes), w.pushes, wantPushes)
			}
			if tt.wantRecord != nil {
				got, found, rerr := pullrequest.ReadRecord(w.deps.PullRequest.RecordPath, w.deps.PullRequest.RecordLockPath)
				if rerr != nil || !found {
					t.Fatalf("ReadRecord() = %+v, %v, %v; want the record", got, found, rerr)
				}
				if diff := cmp.Diff(*tt.wantRecord, got, recordComparison(*tt.wantRecord)...); diff != "" {
					t.Errorf("record mismatch (-want +got):\n%s", diff)
				}
			}
			if tt.check != nil {
				tt.check(t, w)
			}
		})
	}
}

func TestPRReview_ReEntryPastAnEndedReviewGatesTheHeadBeforeAnyPush(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	w, ctx := newWaitWorld(t, nil)
	w.withGateCommand()
	w.tree.result = verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1, Log: "/logs/gate.log"}
	w.head = "h2"
	rec := pullrequest.Record{Number: 7, URL: "u7", GatedHead: "h1", ReviewEnded: true}
	if err := pullrequest.WriteRecord(w.deps.PullRequest.RecordPath, w.deps.PullRequest.RecordLockPath, rec); err != nil {
		t.Fatalf("write record: %v", err)
	}
	row := NewPRReview("PR-Review", w.deps)
	row.gate.verify = w.tree.verify

	outcome, pointer, err := row.Call(ctx)

	if err != nil || outcome != shedengine.Stuck || !pointer.Halt || !strings.Contains(pointer.Reason, "refused task head h2") {
		t.Fatalf("Call() = %q, halt %v, reason %q, error %v; want a halt on the refused head", outcome, pointer.Halt, pointer.Reason, err)
	}
	if len(w.pushes) != 0 || len(w.api.calls) != 0 {
		t.Errorf("pushes = %q, GitHub calls = %q; want none", w.pushes, w.api.calls)
	}
	got, found, err := pullrequest.ReadRecord(w.deps.PullRequest.RecordPath, w.deps.PullRequest.RecordLockPath)
	if diff := cmp.Diff(rec, got); err != nil || !found || diff != "" {
		t.Errorf("record found = %v, error %v, mismatch (-want +got):\n%s", found, err, diff)
	}
}
