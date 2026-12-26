// produceroutcomes_test.go holds the outcome tables of the create, teardown, land and seed-child producers.
// Each row is one Call over fake seams.

package battenshed

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requireCallError checks the error of a Call.
// A nil want requires none, and any other requires an error wrapping it that carries wantText.
func requireCallError(t *testing.T, err, want error, wantText string) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("Call() error = %v; want %v", err, want)
	}
	if want != nil && !strings.Contains(err.Error(), wantText) {
		t.Errorf("Call() error = %q; want it to contain %q", err, wantText)
	}
}

func TestWorktreeCreate_Outcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const cancelledRun = "context cancelled during run"
	lockErr := errors.New("flock: device error")
	busyReason := `prime lock "/lock/path" is still held after waiting 10m0s; another batten producer is creating or tearing down a task worktree`
	dirty := &PreconditionError{Unmet: "the source worktree has uncommitted tracked changes: a.go", WayForward: `commit or revert them, then run "lym batten run myslug" again`, Err: errors.New("cause")}
	leftBranch := fmt.Errorf("create the pair: %w", &PreconditionError{Unmet: "task branch task-myslug is left from an earlier pair of this slug", WayForward: `run "lym batten cancel myslug --remove" from the prime`})
	branchExists := errors.New(`branch "task-slug" already exists; switch a pair onto it with "lym fabric checkout task-slug", or delete it first with "git branch -D task-slug" if it is a leftover from a removed pair`)

	tests := []struct {
		name string
		// contended is the number of Acquire calls that find the lock held; -1 never frees it.
		contended int
		// lockErr is what Acquire returns after the contended calls.
		lockErr error
		// cancelAt is where the context is cancelled: before, acquire, sleep or work.
		cancelAt string
		// holds is how many times the closure takes the hold, releasing each but the only one.
		holds     int
		createErr error

		wantOutcome  shedengine.Outcome
		wantErr      error
		wantErrText  string
		wantReason   string
		wantHalt     bool
		wantAcquires int
		wantReleases int
		wantSleeps   int
		wantWorked   bool
	}{
		{name: "a closure that takes no hold never touches the lock", wantOutcome: shedengine.Done, wantWorked: true},
		{name: "a free lock is released by the row", holds: 1, wantOutcome: shedengine.Done, wantAcquires: 1, wantReleases: 1, wantWorked: true},
		{name: "a hold taken again after its release", holds: 2, wantOutcome: shedengine.Done, wantAcquires: 2, wantReleases: 2, wantWorked: true},
		{name: "a contended lock is waited out", holds: 1, contended: 3, wantOutcome: shedengine.Done, wantAcquires: 4, wantReleases: 1, wantSleeps: 3, wantWorked: true},
		{name: "a lock held past its bound", holds: 1, contended: -1, wantOutcome: shedengine.Stuck, wantReason: busyReason, wantAcquires: 301, wantSleeps: 300},
		{name: "an acquire error", holds: 1, lockErr: lockErr, wantErr: lockErr, wantAcquires: 1},
		{name: "an acquire error on a later attempt", holds: 1, contended: 1, lockErr: lockErr, wantErr: lockErr, wantAcquires: 2, wantSleeps: 1},
		{name: "a context cancelled before the call", holds: 1, cancelAt: "before", wantErr: context.Canceled},
		{name: "a cancel during an acquire error", holds: 1, cancelAt: "acquire", lockErr: lockErr, wantErr: context.Canceled, wantErrText: cancelledRun, wantAcquires: 1},
		{name: "a cancel during the lock wait", holds: 1, contended: -1, cancelAt: "sleep", wantErr: context.Canceled, wantErrText: cancelledRun, wantAcquires: 1, wantSleeps: 1},
		{name: "a cancel after a successful create", holds: 1, cancelAt: "work", wantErr: context.Canceled, wantErrText: cancelledRun, wantAcquires: 1, wantReleases: 1, wantWorked: true},
		{name: "a failure is stuck verbatim", holds: 1, createErr: errors.New("source worktree has uncommitted changes"), wantOutcome: shedengine.Stuck, wantReason: "source worktree has uncommitted changes", wantAcquires: 1, wantReleases: 1, wantWorked: true},
		{name: "a refusal keeps its own remedy", holds: 1, createErr: branchExists, wantOutcome: shedengine.Stuck, wantReason: branchExists.Error(), wantAcquires: 1, wantReleases: 1, wantWorked: true},
		{name: "a failed precondition halts", holds: 1, createErr: dirty, wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: shedengine.ReasonPreconditionUnmet + `: the source worktree has uncommitted tracked changes: a.go; way forward: commit or revert them, then run "lym batten run myslug" again`, wantAcquires: 1, wantReleases: 1, wantWorked: true},
		{name: "a wrapped failed precondition halts", holds: 1, createErr: leftBranch, wantOutcome: shedengine.Stuck, wantHalt: true, wantReason: shedengine.ReasonPreconditionUnmet + `: create the pair: task branch task-myslug is left from an earlier pair of this slug; way forward: run "lym batten cancel myslug --remove" from the prime`, wantAcquires: 1, wantReleases: 1, wantWorked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelAt == "before" {
				cancel()
			}
			acquires, releases, sleeps := 0, 0, 0
			worked := false
			lock := PrimeLock{
				Path: "/lock/path",
				Acquire: func() (func() error, bool, error) {
					acquires++
					if tt.cancelAt == "acquire" {
						cancel()
					}
					if tt.contended < 0 || acquires <= tt.contended {
						return nil, false, nil
					}
					if tt.lockErr != nil {
						return nil, false, tt.lockErr
					}
					return func() error { releases++; return nil }, true, nil
				},
				Sleep: func(context.Context, time.Duration) {
					sleeps++
					if tt.cancelAt == "sleep" {
						cancel()
					}
				},
			}
			create := func(_ context.Context, hold HoldPrimeLock) error {
				for range tt.holds {
					release, err := hold()
					if err != nil {
						return err
					}
					if tt.holds > 1 {
						// The second release of one hold must release nothing.
						release()
						release()
					}
				}
				worked = true
				if tt.cancelAt == "work" {
					cancel()
				}
				return tt.createErr
			}
			scratchDir := t.TempDir()

			outcome, ptr, err := NewWorktreeCreate("create", "myslug", create, lock, scratchDir).Call(ctx)

			requireCallError(t, err, tt.wantErr, tt.wantErrText)
			if outcome != tt.wantOutcome || ptr.Halt != tt.wantHalt || ptr.Reason != tt.wantReason {
				t.Errorf("Call() = %q halt=%v reason=%q; want %q halt=%v reason=%q", outcome, ptr.Halt, ptr.Reason, tt.wantOutcome, tt.wantHalt, tt.wantReason)
			}
			if outcome == shedengine.Stuck {
				readStuckFile(t, scratchDir, "create", ptr)
			}
			if acquires != tt.wantAcquires || releases != tt.wantReleases || sleeps != tt.wantSleeps || worked != tt.wantWorked {
				t.Errorf("acquires, releases, sleeps, worked = %d, %d, %d, %v; want %d, %d, %d, %v",
					acquires, releases, sleeps, worked, tt.wantAcquires, tt.wantReleases, tt.wantSleeps, tt.wantWorked)
			}
		})
	}
}

func TestWorktreeTeardown_Outcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const cancelledRun = "context cancelled during run"
	lockErr := errors.New("flock: device error")
	toLevel := []string{"lock", "shutdown", "release", "push", "lock", "level"}
	removed := append(slices.Clone(toLevel), "remove", "release")

	tests := []struct {
		name string
		// contended is the number of Acquire calls that find the lock held; -1 never frees it.
		contended int
		lockErr   error
		// cancelAt is where the context is cancelled: before, acquire or sleep.
		cancelAt        string
		shutdownErr     error
		pushErr         error
		levelErr        error
		removeErr       error
		levelFalseReads int

		wantOutcome shedengine.Outcome
		wantErr     error
		wantErrText string
		wantReason  string
		wantCalls   []string
		wantSleeps  int
	}{
		{name: "a free lock tears down in order", wantOutcome: shedengine.Done, wantCalls: removed},
		{name: "a contended lock is waited out", contended: 2, wantOutcome: shedengine.Done, wantCalls: removed, wantSleeps: 2},
		{name: "a false level ends done with the pair standing", levelFalseReads: 1, wantOutcome: shedengine.Done, wantCalls: append(slices.Clone(toLevel), "release")},
		{name: "a failed shutdown never removes", shutdownErr: errors.New("session would not end"), wantOutcome: shedengine.Stuck,
			wantReason: "session shutdown failed: session would not end", wantCalls: []string{"lock", "shutdown", "release"}},
		{name: "a refused push keeps the pair", pushErr: errors.New("push refused: way forward: fix the credentials"), wantOutcome: shedengine.Stuck,
			wantReason: "the push step failed and the pair is kept: push refused: way forward: fix the credentials; once its way forward is done, resume with `lym batten run myslug`",
			wantCalls:  []string{"lock", "shutdown", "release", "push"}},
		{name: "a failed level read keeps the pair", levelErr: errors.New("tracking ref unreadable"), wantOutcome: shedengine.Stuck,
			wantReason: "reading whether the pair may be removed failed and the pair is kept: tracking ref unreadable; resume with `lym batten run myslug`",
			wantCalls:  append(slices.Clone(toLevel), "release")},
		{name: "a failed removal names its half", removeErr: errors.New("worktree remove refused: merge in progress"), wantOutcome: shedengine.Stuck,
			wantReason: "worktree removal failed (session shutdown already succeeded): worktree remove refused: merge in progress", wantCalls: removed},
		{name: "a lock held past its bound", contended: -1, wantOutcome: shedengine.Stuck,
			wantReason: `prime lock "/lock/path" is still held after waiting 10m0s; another batten producer is creating or tearing down a task worktree`, wantSleeps: 300},
		{name: "an acquire error", lockErr: lockErr, wantErr: lockErr},
		{name: "a context cancelled before the call", cancelAt: "before", wantErr: context.Canceled},
		{name: "a cancel during an acquire error", cancelAt: "acquire", lockErr: lockErr, wantErr: context.Canceled, wantErrText: cancelledRun},
		{name: "a cancel during the lock wait", contended: -1, cancelAt: "sleep", wantErr: context.Canceled, wantErrText: cancelledRun, wantSleeps: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelAt == "before" {
				cancel()
			}
			rec := &teardownCallRecorder{pushErr: tt.pushErr, levelErr: tt.levelErr, levelFalseReads: tt.levelFalseReads}
			lock := recordingPrimeLock(rec)
			take := lock.Acquire
			acquires, sleeps := 0, 0
			lock.Acquire = func() (func() error, bool, error) {
				acquires++
				if tt.cancelAt == "acquire" {
					cancel()
				}
				if tt.lockErr != nil {
					return nil, false, tt.lockErr
				}
				if tt.contended < 0 || acquires <= tt.contended {
					return nil, false, nil
				}
				return take()
			}
			lock.Sleep = func(context.Context, time.Duration) {
				sleeps++
				if tt.cancelAt == "sleep" {
					cancel()
				}
			}
			scratchDir := t.TempDir()

			outcome, ptr, err := NewWorktreeTeardown("teardown", "myslug", rec.deps(tt.shutdownErr, "", tt.removeErr), lock, scratchDir).Call(ctx)

			requireCallError(t, err, tt.wantErr, tt.wantErrText)
			if outcome != tt.wantOutcome || ptr.Reason != tt.wantReason {
				t.Errorf("Call() = %q reason=%q; want %q reason=%q", outcome, ptr.Reason, tt.wantOutcome, tt.wantReason)
			}
			if outcome == shedengine.Stuck {
				readStuckFile(t, scratchDir, "teardown", ptr)
			}
			if !slices.Equal(rec.calls, tt.wantCalls) || sleeps != tt.wantSleeps {
				t.Errorf("calls = %v after %d sleeps; want %v after %d", rec.calls, sleeps, tt.wantCalls, tt.wantSleeps)
			}
		})
	}
}

// TestLand_Outcomes captures the process-global logger, so neither it nor its rows are parallel.
func TestLand_Outcomes(t *testing.T) {
	tiergate.Require(t, 0)

	boom := errors.New("boom")
	unreachable := shedengine.MarkTransient(shedengine.TransientGitTransport, errors.New("origin unreachable"))
	const (
		deployWay    = `way forward: fix the cause, then run "lym batten run myslug" from the prime`
		pauseWay     = `batten stays blocked at Land, so run "lym batten goto myslug --to Land" and then "lym batten run myslug"`
		recordsLine  = "[batten notice] myslug: landed; the prime's records did not pull: records diverged"
		heldWarning  = "row notice held back; no orch strand is recorded"
		cancelledRun = "context cancelled during run"
	)
	full := []string{"dirty", "pull", "deploy", "prune"}
	noDeploy := []string{"dirty", "pull", "prune"}
	// pushWait is the sleeps of a push wait that runs to its bound, and of every other prime wait, which polls as often.
	pushWait := slices.Repeat([]time.Duration{5 * time.Second}, 120)
	seconds := func(n ...int) []time.Duration {
		var d []time.Duration
		for _, s := range n {
			d = append(d, time.Duration(s)*time.Second)
		}
		return d
	}

	tests := []struct {
		name      string
		configure func(f *landFixture)
		// cancelAtSleep cancels the context at the first sleep.
		cancelAtSleep bool
		// again runs a second Call, which must end as the first and add no notice.
		again bool

		wantErr       error
		wantErrText   string
		wantStuck     bool
		wantReason    []string
		wantCalls     []string
		wantSlept     []time.Duration
		wantNotices   []string
		wantHeldWarns int
	}{
		{name: "a parent on the prime's branch pulls, deploys and prunes", configure: func(*landFixture) {}, wantCalls: full},
		{name: "another parent only prunes", configure: func(f *landFixture) { f.parent = "feature" }, wantCalls: []string{"prune"}},
		{name: "a parent outside the deploy list", configure: func(f *landFixture) { f.parent, f.prime = "dev", "dev" }, wantCalls: noDeploy},
		{name: "an empty deploy list", configure: func(f *landFixture) { f.landing.DeployBranches = []string{} }, wantCalls: noDeploy},
		{name: "an empty deploy command", configure: func(f *landFixture) { f.landing.Deploy = "" }, wantCalls: noDeploy},
		{name: "a child that landed nothing only prunes", configure: func(f *landFixture) { f.childLandedNothing = true }, wantCalls: []string{"prune"}},
		{name: "a transient pull failure is the error", configure: func(f *landFixture) { f.pullErr = unreachable }, wantErr: unreachable, wantCalls: []string{"dirty", "pull"}},

		{name: "a deploy that exits non-zero with the tip on origin", again: true, configure: func(f *landFixture) { f.deployResults = []DeployResult{{ExitCode: 2}} },
			wantStuck: true, wantReason: []string{"deploy failed: exit code 2; log: ", deployWay}, wantCalls: []string{"dirty", "pull", "deploy", "dirty", "pull", "deploy"}},
		{name: "a deploy that times out", configure: func(f *landFixture) { f.deployResult = DeployResult{TimedOut: true} },
			wantStuck: true, wantReason: []string{"timed out after 30m0s; log: ", deployWay}, wantCalls: []string{"dirty", "pull", "deploy"}},
		{name: "a deploy shell that cannot start", configure: func(f *landFixture) { f.deployErr = boom },
			wantStuck: true, wantReason: []string{"the shell could not start (boom); log: ", deployWay}, wantCalls: []string{"dirty", "pull", "deploy"}},
		{name: "a refused pull", again: true, configure: func(f *landFixture) { f.pullErr = boom },
			wantStuck: true, wantReason: []string{"pull failed: boom"}, wantCalls: []string{"dirty", "pull", "dirty", "pull"}},
		{name: "a prime lock wait that runs out", configure: func(f *landFixture) { f.primeLockBusy = -1 },
			wantStuck: true, wantReason: []string{`prime lock "/lock/prime" is still held`}, wantCalls: []string{"dirty"}},
		{name: "a failed prune", configure: func(f *landFixture) { f.pruneErr = boom },
			wantStuck: true, wantReason: []string{"board prune failed: boom"}, wantCalls: full},
		{name: "a failed landing check", configure: func(f *landFixture) { f.childLandedErr = boom },
			wantStuck: true, wantReason: []string{"landing check failed: boom"}},
		{name: "a failed prune of a child that landed nothing", configure: func(f *landFixture) { f.childLandedNothing, f.pruneErr = true, boom },
			wantStuck: true, wantReason: []string{"board prune failed: boom"}, wantCalls: []string{"prune"}},
		{name: "an unreadable parent branch", configure: func(f *landFixture) { f.parentErr = boom },
			wantStuck: true, wantReason: []string{"prime check failed: boom"}},
		{name: "no parent branch", configure: func(f *landFixture) { f.parent = "" },
			wantStuck: true, wantReason: []string{"carries no parent branch"}},
		{name: "an unreadable prime branch", configure: func(f *landFixture) { f.primeErr = boom },
			wantStuck: true, wantReason: []string{"prime check failed: boom"}},
		{name: "unreadable prime paths", configure: func(f *landFixture) { f.dirtyErr = boom },
			wantStuck: true, wantReason: []string{"uncommitted paths: boom"}, wantCalls: []string{"dirty"}},
		{name: "an unreadable landing config", configure: func(f *landFixture) { f.landingErr = boom },
			wantStuck: true, wantReason: []string{"read the landing config: boom"}, wantCalls: []string{"dirty", "pull"}},
		{name: "a failed land lock", configure: func(f *landFixture) { f.landLockErr = boom },
			wantStuck: true, wantReason: []string{`acquire "/lock/land": boom`}},
		{name: "an unreadable pause flag in the land lock wait", configure: func(f *landFixture) { f.landLockBusy, f.pauseErr = 100, boom },
			wantStuck: true, wantReason: []string{"read the pause flag: boom"}},
		{name: "an unreadable pause flag in the dirty-prime wait", configure: func(f *landFixture) { f.dirty, f.pauseErr = [][]string{{"a.go"}}, boom },
			wantStuck: true, wantReason: []string{"read the pause flag: boom"}, wantCalls: []string{"dirty"}},

		{name: "a contended land lock is polled with doubling sleeps", configure: func(f *landFixture) { f.landLockBusy = 7 },
			wantCalls: full, wantSlept: seconds(1, 2, 4, 8, 16, 30, 30)},
		{name: "a pause ends the land lock wait", configure: func(f *landFixture) { f.landLockBusy, f.pauseAfterSleeps = 100, 2 },
			wantStuck: true, wantReason: []string{"waiting for the land lock", pauseWay}, wantSlept: seconds(1, 2)},
		{name: "a cancel in the land lock wait", cancelAtSleep: true, configure: func(f *landFixture) { f.landLockBusy = 100 },
			wantErr: context.Canceled, wantErrText: cancelledRun, wantSlept: seconds(1)},

		{name: "a prime that turns clean within the bound", configure: func(f *landFixture) { f.dirty = [][]string{{"a.go"}, {"a.go"}, nil} },
			wantCalls: []string{"dirty", "dirty", "dirty", "pull", "deploy", "prune"}, wantSlept: seconds(5, 5)},
		{name: "a prime dirty past the bound", configure: func(f *landFixture) { f.dirty = [][]string{{"a.go", "b.go"}} },
			wantStuck: true, wantReason: []string{`after 10m0s: a.go, b.go; way forward: commit or discard them, then run "lym batten run myslug" from the prime`},
			wantCalls: slices.Repeat([]string{"dirty"}, 121), wantSlept: pushWait},
		{name: "a pause ends the dirty-prime wait", configure: func(f *landFixture) { f.dirty, f.pauseAfterSleeps = [][]string{{"a.go"}}, 1 },
			wantStuck: true, wantReason: []string{"waiting for a clean prime", pauseWay}, wantCalls: []string{"dirty", "dirty"}, wantSlept: seconds(5)},

		{name: "a merge in the prime that ends within the bound", configure: func(f *landFixture) { f.pullErrs = []error{ErrPrimeMerging, ErrPrimeMerging, nil} },
			wantCalls: []string{"dirty", "pull", "pull", "pull", "deploy", "prune"}, wantSlept: seconds(5, 5)},
		{name: "a merge standing in the prime past the bound", configure: func(f *landFixture) { f.pullErr = ErrPrimeMerging },
			wantStuck: true, wantReason: []string{`the merge still stands after 10m0s; way forward: settle it in the prime, then run "lym batten run myslug" from the prime`},
			wantCalls: append([]string{"dirty"}, slices.Repeat([]string{"pull"}, 121)...), wantSlept: pushWait},

		{name: "a tip off origin is pushed and waited for", configure: func(f *landFixture) { f.onOrigin = []bool{false, false, true} },
			wantCalls: []string{"dirty", "pull", "push", "deploy", "prune"}, wantSlept: seconds(5, 5)},
		{name: "a tip off origin past the bound", configure: func(f *landFixture) { f.onOrigin = []bool{false} },
			wantStuck: true, wantReason: []string{"origin's main still lacks the landed tip after 10m0s; way forward: from the prime, run `lym loom pusher --worktree . --landing --push-now`"},
			wantCalls: []string{"dirty", "pull", "push"}, wantSlept: pushWait},
		{name: "a deploy that failed off origin runs again once origin holds the tip", configure: func(f *landFixture) {
			f.onOrigin, f.deployResults = []bool{true, false, false, true}, []DeployResult{{ExitCode: 1}, {}}
		}, wantCalls: []string{"dirty", "pull", "deploy", "push", "deploy", "prune"}, wantSlept: seconds(5)},
		{name: "a tip origin never holds after a failed deploy names that deploy", configure: func(f *landFixture) {
			f.onOrigin, f.deployResults = []bool{true, false}, []DeployResult{{ExitCode: 1}}
		}, wantStuck: true, wantReason: []string{"still lacks the landed tip after 10m0s", "then run \"lym batten run myslug\" from the prime; the first deploy failed with exit code 1, log: "},
			wantCalls: []string{"dirty", "pull", "deploy", "push"}, wantSlept: pushWait},
		{name: "a failed push request", configure: func(f *landFixture) { f.onOrigin, f.pushErr = []bool{false}, boom },
			wantStuck: true, wantReason: []string{"ask for the push of the landed tip: boom"}, wantCalls: []string{"dirty", "pull", "push"}},
		{name: "a failed origin read", configure: func(f *landFixture) { f.onOriginErr = boom },
			wantStuck: true, wantReason: []string{"read whether origin's main holds the landed tip: boom"}, wantCalls: []string{"dirty", "pull"}},
		{name: "a pause ends the push wait", configure: func(f *landFixture) { f.onOrigin, f.pauseAfterSleeps = []bool{false}, 1 },
			wantStuck: true, wantReason: []string{"waiting for origin to hold the landed tip", pauseWay}, wantCalls: []string{"dirty", "pull", "push"}, wantSlept: seconds(5)},

		{name: "a records stop is noticed once and still deploys", again: true, configure: func(f *landFixture) { f.recordsStop = "records diverged" },
			wantCalls: slices.Concat(full, full), wantNotices: []string{recordsLine}},
		{name: "a records stop with no orch strand warns and queues nothing", configure: func(f *landFixture) { f.recordsStop, f.orchUnrecorded = "records diverged", true },
			wantCalls: full, wantHeldWarns: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.CaptureVerbose(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := newLandFixture(t)
			tt.configure(f)
			if tt.cancelAtSleep {
				f.onSleep = cancel
			}
			wantOutcome := shedengine.Done
			switch {
			case tt.wantErr != nil:
				wantOutcome = ""
			case tt.wantStuck:
				wantOutcome = shedengine.Stuck
			}
			producer := f.producer()

			outcome, ptr, err := producer.Call(ctx)

			requireCallError(t, err, tt.wantErr, tt.wantErrText)
			if outcome != wantOutcome {
				t.Fatalf("Call() = %q; want %q", outcome, wantOutcome)
			}
			for _, want := range tt.wantReason {
				if !strings.Contains(ptr.Reason, want) {
					t.Errorf("reason = %q; want it to contain %q", ptr.Reason, want)
				}
			}
			if tt.again {
				if outcome := shedfake.RequireOutcome(t, producer, wantOutcome); outcome.Reason != ptr.Reason {
					t.Errorf("re-entry reason = %q; want %q", outcome.Reason, ptr.Reason)
				}
			}
			if !slices.Equal(f.calls, tt.wantCalls) {
				t.Errorf("calls = %v; want %v", f.calls, tt.wantCalls)
			}
			if !slices.Equal(f.slept, tt.wantSlept) {
				t.Errorf("sleeps = %v; want %v", f.slept, tt.wantSlept)
			}
			if !slices.Equal(f.notices, tt.wantNotices) {
				t.Errorf("notices = %q; want %q", f.notices, tt.wantNotices)
			}
			if got := countLogLines(logs.String(), "WARN", heldWarning); got != tt.wantHeldWarns {
				t.Errorf("WARN lines %q = %d; want %d\n%s", heldWarning, got, tt.wantHeldWarns, logs.String())
			}
			if tt.wantHeldWarns > 0 && !strings.Contains(logs.String(), "slug=myslug") {
				t.Errorf("held-back warning does not name the slug\n%s", logs.String())
			}
			if f.pulledWithoutPrime || f.deployWithPrime {
				t.Errorf("pull without the prime lock = %v, deploy with it = %v; want neither", f.pulledWithoutPrime, f.deployWithPrime)
			}
		})
	}
}

func TestSeedChild_Outcomes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type arrange = func(calls *seedChildCalls, deps *SeedChildDeps, cancel context.CancelFunc)
	// runSettings makes the run-settings seams record their calls over settings, failing where told.
	runSettings := func(settings map[string]any, readErr, prepareErr, layErr, writeErr error) arrange {
		return func(calls *seedChildCalls, deps *SeedChildDeps, _ context.CancelFunc) {
			deps.ReadRunSettings = func(context.Context) (RunSettings, error) { return RunSettings{Settings: settings}, readErr }
			deps.PrepareRunSettings = func(prepared RunSettings) (map[string][]byte, error) {
				calls.events = append(calls.events, "prepare "+prepared.Recipe)
				if prepareErr != nil {
					return nil, prepareErr
				}
				documents := map[string][]byte{}
				for module := range prepared.Settings {
					documents[module] = []byte(module + ": doc\n")
				}
				return documents, nil
			}
			deps.LayLocalOverride = func(context.Context, string, []byte, [][]byte) ([]byte, []byte, bool, error) {
				return nil, nil, false, layErr
			}
			deps.WriteLocalOverride = func(_ context.Context, module string, _ []byte) error {
				calls.events = append(calls.events, "write "+module)
				return writeErr
			}
			deps.RemoveLocalOverrides = func(_ context.Context, modules []string) ([]string, error) {
				calls.events = append(calls.events, fmt.Sprint("remove ", modules))
				return []string{"stale.local.yaml"}, nil
			}
		}
	}
	const (
		cancelledRun = "context cancelled during run"
		profileWay   = "way forward: correct the task's profile or run_settings with `lym board upsert`, or the profile itself with `lym config profiles` from the hub's prime worktree, then `lym batten run myslug`"
		overrideWay  = "way forward: correct that local override file or the task's run_settings, then `lym batten run myslug`"
	)
	seeded := []string{"driver", "seed", "commit", "push", "mark"}
	invalid := fmt.Errorf("%w: run_settings for module %q: key %q is execute-closed", ErrInvalidRunSettings, "darn", "verify")
	moved := fmt.Errorf("%w: run_settings for module %q: key loom.code_max_bounces was moved to loom.code.max_bounces", ErrInvalidRunSettings, "loom")
	badFile := fmt.Errorf("%w: loom.local.yaml: key \"x\" is not in the loom template", ErrInvalidRunSettings)
	unknown := fmt.Errorf("recipe %q: %w", "bogus", ErrUnknownRecipe)
	unsupported := fmt.Errorf("%w: only loom can", ErrUnsupportedChildRecipe)
	disagreeing := fmt.Errorf("%w: run \"self\" is already seeded with a different driver", ErrDisagreeingChildSeed)
	pathErr := errors.New("resolve seed path failed")
	driverErr := errors.New("driver read failed")
	diskFull := errors.New("disk full")
	marshalErr := errors.New("marshal failed")
	oneModule := map[string]any{"loom": map[string]any{"a": 1}}

	tests := []struct {
		name string
		// boardType is the Board's type when Call runs; wiredType, when set, is its type when the row is built.
		boardType string
		wiredType string
		boardErr  error
		driverErr error
		writeErr  error
		commitErr error
		pushErr   error
		markErr   error
		// cancelBefore cancels the context before the call.
		cancelBefore bool
		arrange      arrange

		wantOutcome shedengine.Outcome
		wantErr     error
		wantErrText string
		wantReason  []string
		wantEvents  []string
	}{
		{name: "the recipe comes from the board and the driver from the child driver", boardType: "batten", wantOutcome: shedengine.Done, wantEvents: seeded},
		{name: "a board type corrected after wiring is honoured", wiredType: "tapestry", boardType: "batten", wantOutcome: shedengine.Done, wantEvents: seeded},
		{name: "an unreadable board", boardErr: errors.New("board decode failed"), wantOutcome: shedengine.Stuck,
			wantReason: []string{"read Board task type failed: board decode failed"}},
		{name: "an unknown recipe", boardType: "bogus", writeErr: unknown, wantOutcome: shedengine.Stuck,
			wantReason: []string{`unknown recipe name "bogus": ` + unknown.Error()}, wantEvents: []string{"driver", "seed"}},
		{name: "a recipe the task worktree cannot run", boardType: "batten", writeErr: unsupported, wantOutcome: shedengine.Stuck,
			wantReason: []string{`Board task type "batten" cannot be the task worktree's own run: ` + unsupported.Error()}, wantEvents: []string{"driver", "seed"}},
		{name: "a disagreeing child seed", boardType: "tapestry", writeErr: disagreeing, wantOutcome: shedengine.Stuck,
			wantReason: []string{"the task worktree already has its own seed, and it disagrees with the one Seed-Child would write: " + disagreeing.Error()}, wantEvents: []string{"driver", "seed"}},
		{name: "any other seed write failure is an error", boardType: "batten", writeErr: pathErr, wantErr: pathErr, wantEvents: []string{"driver", "seed"}},
		{name: "a child driver failure is an error", boardType: "batten", driverErr: driverErr, wantErr: driverErr, wantEvents: []string{"driver"}},
		{name: "a failed commit", boardType: "batten", commitErr: errors.New("commit failed"), wantOutcome: shedengine.Stuck,
			wantReason: []string{"commit seed failed: commit failed"}, wantEvents: []string{"driver", "seed", "commit"}},
		{name: "a failed push warns and is done", boardType: "batten", pushErr: errors.New("push failed: offline"), wantOutcome: shedengine.Done, wantEvents: seeded},
		{name: "a failing watched marker is done", boardType: "batten", markErr: errors.New("task worktree gone"), wantOutcome: shedengine.Done, wantEvents: seeded},
		{name: "a context cancelled before the call", boardType: "batten", cancelBefore: true, wantErr: context.Canceled},
		{name: "a cancel during a child driver failure", boardType: "batten", wantErr: context.Canceled, wantErrText: cancelledRun, wantEvents: []string{"driver"},
			arrange: func(calls *seedChildCalls, deps *SeedChildDeps, cancel context.CancelFunc) {
				deps.ChildDriver = func(string) (string, error) {
					calls.events = append(calls.events, "driver")
					cancel()
					return "", driverErr
				}
			}},
		{name: "a cancel during a seed write failure", boardType: "batten", wantErr: context.Canceled, wantErrText: cancelledRun, wantEvents: []string{"driver", "seed"},
			arrange: func(calls *seedChildCalls, deps *SeedChildDeps, cancel context.CancelFunc) {
				deps.WriteSeed = func(context.Context, string, string) error {
					calls.events = append(calls.events, "seed")
					cancel()
					return pathErr
				}
			}},

		{name: "named modules are written before the driver is read", boardType: "darn",
			arrange:     runSettings(map[string]any{"loom": map[string]any{"a": 1}, "darn": map[string]any{"b": 2}}, nil, nil, nil, nil),
			wantOutcome: shedengine.Done, wantEvents: slices.Concat([]string{"prepare darn", "write darn", "write loom", "remove []"}, seeded)},
		{name: "absent settings on a first call remove no file", boardType: "tapestry", arrange: runSettings(nil, nil, nil, nil, nil),
			wantOutcome: shedengine.Done, wantEvents: slices.Concat([]string{"prepare tapestry", "remove []"}, seeded)},
		{name: "an invalid run-settings key", boardType: "batten", arrange: runSettings(oneModule, nil, invalid, nil, nil),
			wantOutcome: shedengine.Stuck, wantReason: []string{invalid.Error() + "; " + profileWay}, wantEvents: []string{"prepare batten"}},
		{name: "a moved run-settings key", boardType: "batten", arrange: runSettings(oneModule, nil, moved, nil, nil),
			wantOutcome: shedengine.Stuck, wantReason: []string{moved.Error() + "; " + profileWay}, wantEvents: []string{"prepare batten"}},
		{name: "unreadable run settings", boardType: "batten", arrange: runSettings(nil, errors.New("board decode failed"), nil, nil, nil),
			wantOutcome: shedengine.Stuck, wantReason: []string{"read Board task run settings failed: board decode failed"}},
		{name: "another writer's file that does not validate", boardType: "batten", arrange: runSettings(oneModule, nil, nil, badFile, nil),
			wantOutcome: shedengine.Stuck, wantReason: []string{badFile.Error() + "; " + overrideWay}, wantEvents: []string{"prepare batten"}},
		{name: "a failed override write is an error", boardType: "batten", arrange: runSettings(oneModule, nil, nil, nil, diskFull),
			wantErr: diskFull, wantEvents: []string{"prepare batten", "write loom"}},
		{name: "any other prepare failure is an error", boardType: "batten", arrange: runSettings(oneModule, nil, marshalErr, nil, nil),
			wantErr: marshalErr, wantEvents: []string{"prepare batten"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelBefore {
				cancel()
			}
			calls, deps := newSeedChildDeps("", tt.boardErr, "claude", tt.driverErr, tt.writeErr, tt.commitErr, tt.pushErr)
			currentType := tt.wiredType
			deps.ReadBoardType = func(context.Context) (string, error) { return currentType, tt.boardErr }
			if tt.arrange != nil {
				tt.arrange(calls, &deps, cancel)
			}
			commit, push := deps.CommitSeed, deps.PushSeed
			deps.CommitSeed = func(ctx context.Context) error {
				calls.events = append(calls.events, "commit")
				return commit(ctx)
			}
			deps.PushSeed = func(ctx context.Context) error {
				calls.events = append(calls.events, "push")
				return push(ctx)
			}
			deps.MarkWatched = func(context.Context) (bool, error) {
				calls.events = append(calls.events, "mark")
				return false, tt.markErr
			}
			scratchDir := t.TempDir()
			producer := NewSeedChild("seedchild", "myslug", deps, scratchDir)
			currentType = tt.boardType

			outcome, ptr, err := producer.Call(ctx)

			requireCallError(t, err, tt.wantErr, tt.wantErrText)
			if outcome != tt.wantOutcome {
				t.Fatalf("Call() = %q; want %q", outcome, tt.wantOutcome)
			}
			if !slices.Equal(calls.events, tt.wantEvents) {
				t.Errorf("events = %v; want %v", calls.events, tt.wantEvents)
			}
			if outcome == shedengine.Done {
				if calls.driverRecipe != tt.boardType || calls.writeRecipe != tt.boardType || calls.writeDriver != "claude" {
					t.Errorf("driver recipe, seed recipe, seed driver = %q, %q, %q; want %q, %q, \"claude\"",
						calls.driverRecipe, calls.writeRecipe, calls.writeDriver, tt.boardType, tt.boardType)
				}
			}
			if outcome == shedengine.Stuck {
				reason := readStuckFile(t, scratchDir, "seedchild", ptr)
				for _, want := range tt.wantReason {
					if !strings.Contains(reason, want) {
						t.Errorf("stuck-reason file = %q; want it to contain %q", reason, want)
					}
				}
			}
		})
	}

	t.Run("a call run again after an interruption settles what the interrupted call wrote", func(t *testing.T) {
		t.Parallel()

		// The operator made a file of a module the settings name (beam) and one of a module they do not.
		layer := map[string][]byte{"operator": []byte("operator: x\n"), "beam": []byte("kept: y\n")}
		current := map[string]any{"loom": map[string]any{"a": 1}, "beam": map[string]any{"c": 3}}
		failRemoval := true
		_, deps := newSeedChildDeps("tapestry", nil, "claude", nil, nil, nil, nil)
		deps.ReadRunSettings = func(context.Context) (RunSettings, error) { return RunSettings{Settings: current}, nil }
		deps.PrepareRunSettings = func(settings RunSettings) (map[string][]byte, error) {
			documents := map[string][]byte{}
			for module := range settings.Settings {
				documents[module] = []byte(module + ": doc\n")
			}
			return documents, nil
		}
		deps.LayLocalOverride = fakeLay(layer)
		deps.WriteLocalOverride = func(_ context.Context, module string, document []byte) error {
			layer[module] = document
			return nil
		}
		deps.RemoveLocalOverrides = func(_ context.Context, modules []string) ([]string, error) {
			if failRemoval {
				return nil, errors.New("interrupted")
			}
			for _, module := range modules {
				delete(layer, module)
			}
			return modules, nil
		}
		producer := NewSeedChild("seedchild", "myslug", deps, t.TempDir())

		if _, _, err := producer.Call(context.Background()); err == nil {
			t.Fatal("first Call() error = nil; want the interruption")
		}
		current = map[string]any{"darn": map[string]any{"b": 2}}
		failRemoval = false
		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if len(layer) != 3 || string(layer["darn"]) != "darn: doc\n" || string(layer["operator"]) != "operator: x\n" || string(layer["beam"]) != "kept: y\n" {
			t.Errorf("local layer = %q; want the current darn settings and both operator files, beam without the keys the interrupted call added, and no loom file", layer)
		}
	})

	t.Run("a file the failed call never wrote stays another writer's", func(t *testing.T) {
		t.Parallel()

		layer := map[string][]byte{}
		failWrite := true
		_, deps := newSeedChildDeps("tapestry", nil, "claude", nil, nil, nil, nil)
		deps.PrepareRunSettings = func(RunSettings) (map[string][]byte, error) {
			return map[string][]byte{"darn": []byte("darn: doc\n"), "loom": []byte("loom: doc\n")}, nil
		}
		deps.LayLocalOverride = fakeLay(layer)
		deps.WriteLocalOverride = func(_ context.Context, module string, document []byte) error {
			if failWrite {
				return errors.New("disk full")
			}
			layer[module] = document
			return nil
		}
		producer := NewSeedChild("seedchild", "myslug", deps, t.TempDir())

		if _, _, err := producer.Call(context.Background()); err == nil {
			t.Fatal("first Call() error = nil; want the write failure")
		}
		layer["loom"] = []byte("kept: z\n")
		failWrite = false
		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if string(layer["loom"]) != "loom: doc\nkept: z\n" {
			t.Errorf("loom local file = %q; want the other writer's key kept", layer["loom"])
		}
	})
}
