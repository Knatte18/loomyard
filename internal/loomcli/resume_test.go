// resume_test.go pins each outcome of `lym loom resume` over fakes for the merge probe and the driver spawn.
// Real seed, status and lock files in a temp directory back the verb.
// It also pins that the verb takes the bootstrap lock before reading anything.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// resumeEnvelope is the envelope fields the verb's outcomes are asserted on.
type resumeEnvelope struct {
	OK        bool      `json:"ok"`
	Error     string    `json:"error"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
	Conflicts *[]string `json:"conflicts"`
	// StencilsChanged lists the stencils changed since the run started.
	StencilsChanged []string `json:"stencils_changed"`
	// StatusPane is the warning of a status-pane restore that failed.
	StatusPane string `json:"status_pane"`
	// Waiting is the wait record of a Go driver that waits out a network failure.
	Waiting *sheddriver.DriveWait `json:"waiting"`
}

// resumeBouncerSubdir is the run subdirectory of the Plan-Bouncer row's Bouncer in these tests.
const resumeBouncerSubdir = "plan-review-test"

// fakeBouncerSubdir reports the Plan-Bouncer row as a Bouncer with the fixed test subdirectory.
// Every other row reports no Bouncer.
func fakeBouncerSubdir(row string) (string, bool, error) {
	if row == loomshed.NamePlanBouncer {
		return resumeBouncerSubdir, true, nil
	}
	return "", false, nil
}

// layoutResumeBouncerRun creates the Plan-Bouncer run directory with one reviewed round.
// When decision is not empty, it also writes that round's circling decision file with decision as its content.
func layoutResumeBouncerRun(t *testing.T, c *loomCLI, decision string) {
	t.Helper()
	runDir := filepath.Join(loomengine.LoomReviewsDir(c.location), resumeBouncerSubdir)
	reviewerDir := filepath.Join(runDir, "round-1", "reviewer")
	if err := os.MkdirAll(reviewerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reviewerDir, "round-1-review.md"), []byte("review\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if decision == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(runDir, "round-1-circling-decision.md"), []byte(decision), 0o644); err != nil {
		t.Fatal(err)
	}
}

// invokeResume runs the verb with flags and returns its decoded envelope and exit code.
// It reports a failure as an error, so a goroutine can call it.
func invokeResume(c *loomCLI, flags ...string) (resumeEnvelope, int, error) {
	ctx, exit := clihelp.NewExitContext(context.Background())
	var out bytes.Buffer
	cmd := c.resumeCmd()
	if err := cmd.ParseFlags(flags); err != nil {
		return resumeEnvelope{}, 0, err
	}
	cmd.SetContext(ctx)
	cmd.SetOut(&out)
	if err := cmd.RunE(cmd, nil); err != nil {
		return resumeEnvelope{}, 0, err
	}
	var env resumeEnvelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		return resumeEnvelope{}, 0, fmt.Errorf("decode envelope %q: %w", out.String(), err)
	}
	return env, exit.Code(), nil
}

// runResume runs the verb with flags and returns its decoded envelope and exit code.
func runResume(t *testing.T, c *loomCLI, flags ...string) (resumeEnvelope, int) {
	t.Helper()
	env, code, err := invokeResume(c, flags...)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	return env, code
}

// holdRunLock holds c's run lock until the test ends.
func holdRunLock(t *testing.T, c *loomCLI) {
	t.Helper()
	held, err := lock.AcquireWriteLock(c.shedPaths.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// pendingAcceptDecision is a circling decision file for round 1 that is recorded and not yet settled.
const pendingAcceptDecision = "---\nround: 1\ndecision: accept\ncause: circling\nsettled: false\n---\n"

func TestResumeVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const spawned = "a Go driver was spawned"
	mergeParked := fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Conflicts: []string{"a.go"}}

	tests := []struct {
		name string
		// runState is the persisted run state;
		// empty writes no status file.
		runState shedengine.State
		// producer is the row the persisted status names as current;
		// empty leaves it unset.
		producer string
		// decision is the content of the Plan-Bouncer run's circling decision file;
		// empty lays out no Plan-Bouncer run directory at all unless bouncerRun is set.
		decision string
		// bouncerRun lays out the Plan-Bouncer run directory with one reviewed round, and its decision file if set.
		bouncerRun bool
		// lookupErr makes the Bouncer-row lookup fail.
		lookupErr error
		runLock   bool
		// driverLock makes the test hold the real driver lock, as a settling Go driver does.
		driverLock bool
		// seedDriver is the driver the run's seed file names;
		// empty writes no seed.
		seedDriver string
		// wantSpawns is how many times the Go-driver spawn seam is reached.
		wantSpawns int
		// covered records a live pause entry covering the run before the verb runs.
		covered bool
		// noScratch points the lock paths at a directory that does not exist, as on a pair re-created from its branch.
		noScratch bool
		merge     fabriclayout.MidMergeState
		wantOK    bool
		// wantKind is the refusal's envelope kind;
		// empty means none.
		wantKind string
		// wantIn holds substrings of the envelope's message or error.
		wantIn []string
		// verdict is the act rule's answer a fake runVerdict gives, and verdictErr fails the read;
		// with neither set the seam stays nil and checks nothing.
		verdict    *runfsm.Verdict
		verdictErr error
		// refusedByAct is true when the act rule refuses before the bootstrap lock is taken.
		refusedByAct bool
		// ordered makes the row assert wantEvents, the seams the verb reached in call order.
		ordered    bool
		wantEvents []string
		// paneErr makes the status-pane restore fail, and leftoverErr the end of an earlier lym's driver session.
		paneErr, leftoverErr error
		// wantPaneIn holds substrings of the envelope's status_pane warning;
		// empty means the envelope carries none.
		wantPaneIn []string
	}{
		{name: "no status file", wantIn: []string{`"lym loom start"`, "task worktree"}},
		{name: "done is a no-op success", runState: shedengine.StateDone, wantOK: true, wantIn: []string{"done"}, ordered: true},
		{name: "awaiting at a Bouncer row with a pending decision spawns a driver", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, bouncerRun: true, decision: pendingAcceptDecision, seedDriver: shedrun.DriverGo, wantOK: true, wantSpawns: 1, wantIn: []string{spawned}},
		{name: "awaiting at a Bouncer row with a pending decision and a settling driver is refused", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, bouncerRun: true, decision: pendingAcceptDecision, driverLock: true, wantKind: shedrun.StartNotParkedKind, wantIn: []string{"settling"}},
		{name: "awaiting at a Bouncer row with no decision names the circling verbs and resume", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, bouncerRun: true, wantIn: []string{"lym loom circling accept <slug>", "lym loom circling continue <slug>", `"lym loom resume"`}},
		{name: "awaiting at a Bouncer row with a malformed decision file names the file and its way forward", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, bouncerRun: true, decision: "accept\n", wantIn: []string{"round-1-circling-decision.md", "delete it", "lym loom circling accept <slug>", `re-run "lym loom resume"`}},
		{name: "awaiting at any other row names the goto that moves the run back", runState: shedengine.StateAwaiting, producer: loomshed.NameWeave, wantIn: []string{loomshed.NameWeave, "way forward:", `"lym loom goto --to <row>"`, `"lym loom resume"`}},
		{name: "awaiting with a failing recipe lookup names the rebuild", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, lookupErr: errors.New("loomrecipe: parse failed"), wantIn: []string{"loomrecipe: parse failed", "rebuild or reinstall lym", `re-run "lym loom resume"`}},
		{name: "running with the run lock held is a no-op", runState: shedengine.StateRunning, runLock: true, wantOK: true, wantIn: []string{"already running"}},
		{name: "running with the scratch directory absent answers from the run's state", runState: shedengine.StateRunning, driverLock: true, noScratch: true, wantOK: true, wantIn: []string{"already running"}},
		{name: "halted with the run lock held is refused", runState: shedengine.StateBlocked, runLock: true, wantKind: shedrun.StartNotParkedKind, wantIn: []string{"post-run work", `"lym loom resume"`}},
		{name: "a held driver lock over a halted run is refused as not parked without a merge probe", runState: shedengine.StateBlocked, driverLock: true, merge: mergeParked, wantKind: shedrun.StartNotParkedKind, wantIn: []string{"Go driver", "settling", `"lym loom resume" again`}},
		{name: "a held driver lock over a running run is the already-running success", runState: shedengine.StateRunning, driverLock: true, wantOK: true, wantIn: []string{"already running"}},
		{name: "a blocked run with no driver spawns one once", runState: shedengine.StateBlocked, seedDriver: shedrun.DriverGo, wantOK: true, wantSpawns: 1, wantIn: []string{spawned},
			ordered: true, wantEvents: []string{"pusher", "pane", "end leftovers", "spawn"}},
		// A run in progress whose seed names the removed llm driver goes on under the Go driver.
		{name: "a paused run seeded by an older lym spawns a Go driver", runState: shedengine.StatePaused, seedDriver: "llm", wantOK: true, wantSpawns: 1, wantIn: []string{spawned}},
		{name: "a failed run spawns a driver", runState: shedengine.StateFailed, seedDriver: shedrun.DriverGo, wantOK: true, wantSpawns: 1, wantIn: []string{spawned}},
		{name: "a leftover driver session that does not end never stops the resume", runState: shedengine.StateBlocked, seedDriver: shedrun.DriverGo, leftoverErr: errors.New("strand busy"), wantOK: true, wantSpawns: 1, wantIn: []string{spawned}},
		{name: "a failed status-pane restore still spawns the driver and names start", runState: shedengine.StateBlocked, seedDriver: shedrun.DriverGo, paneErr: errors.New("reed up failed"),
			wantOK: true, wantSpawns: 1, wantIn: []string{spawned}, wantPaneIn: []string{"reed up failed", `"lym loom start"`}},
		{name: "an unfinished merge is refused with no spawn", runState: shedengine.StateBlocked, seedDriver: shedrun.DriverGo, merge: mergeParked, wantKind: shedrun.StartMergeInProgressKind, wantIn: []string{`"lym loom resume"`, "lym fabric merge"}},
		{name: "the own leftover at Finalize spawns a driver", runState: shedengine.StateBlocked, producer: loomshed.NameFinalize, seedDriver: shedrun.DriverGo, merge: ownLeftoverState, wantOK: true, wantSpawns: 1, wantIn: []string{spawned}},
		{name: "own leftover at another row keeps the merge refusal", runState: shedengine.StateBlocked, producer: loomshed.NameCodeBouncer, seedDriver: shedrun.DriverGo, merge: ownLeftoverState, wantKind: shedrun.StartMergeInProgressKind, wantIn: []string{"lym fabric merge"}},
		{name: "parked merge of another source at Finalize keeps the merge refusal", runState: shedengine.StateBlocked, producer: loomshed.NameFinalize, seedDriver: shedrun.DriverGo, merge: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: "merge-in", Source: "other", Conflicts: []string{"a.go"}}, wantKind: shedrun.StartMergeInProgressKind, wantIn: []string{"lym fabric merge"}},
		{name: "a halted run under a pause is refused with no spawn", runState: shedengine.StateBlocked, seedDriver: shedrun.DriverGo, covered: true, wantKind: shedrun.StartPausedKind, wantIn: []string{"lym tender resume", `"lym loom resume" again`}, ordered: true},
		{name: "a halted run with no seed is refused with no spawn", runState: shedengine.StateBlocked, wantIn: []string{`"lym loom start"`}},
		{name: "a running run with no driver is refused with no spawn", runState: shedengine.StateRunning, seedDriver: shedrun.DriverGo, wantIn: []string{`"lym loom start"`}},
		{name: "a cancelling run is refused naming the cancel", runState: shedengine.StateRunning, refusedByAct: true,
			verdict: &runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonCancelling, State: runfsm.Cancelling, CancelMachine: "there"},
			wantIn:  []string{"a cancel started on machine there has not finished", "lym batten cancel pair"}},
		{name: "a cancelled run is refused naming the removing cancel", runState: shedengine.StateRunning, refusedByAct: true,
			verdict: &runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonTerminal, State: runfsm.Cancelled},
			wantIn:  []string{"was cancelled", "lym batten cancel pair --remove"}},
		{name: "a failed state read is refused naming the cause and the re-run", runState: shedengine.StateRunning, refusedByAct: true,
			verdictErr: errors.New("origin read exploded"),
			wantIn:     []string{"origin read exploded", `run "lym loom resume" again`}},
		{name: "a record that does not decode goes on for the driver to diagnose", runState: shedengine.StateDone,
			verdictErr: fmt.Errorf("read the child run record of pair: %w", state.ErrDecode), wantOK: true, wantIn: []string{"done"}},
		{name: "an act verdict goes on to the state read", runState: shedengine.StateDone,
			verdict: &runfsm.Verdict{Answer: runfsm.AnswerAct}, wantOK: true, wantIn: []string{"done"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newDriverReceiver(t)
			c.bouncerSubdir = fakeBouncerSubdir
			c.midMerge = func(*lymcwd.Location) (fabriclayout.MidMergeState, error) { return tt.merge, nil }
			c.recordedParentBranch = parentBranchSeam(nil)
			var events []string
			c.startPusher = func() { events = append(events, "pusher") }
			c.endLeftoverDrivers = func() error {
				events = append(events, "end leftovers")
				return tt.leftoverErr
			}
			paneRestores := 0
			c.restoreStatusPane = func() error {
				paneRestores++
				events = append(events, "pane")
				return tt.paneErr
			}
			spawns := 0
			c.spawnGoDriver = func() (int, error) {
				spawns++
				events = append(events, "spawn")
				return 4242, nil
			}
			if tt.seedDriver != "" {
				writeConfigFile(t, shedrun.SeedFile(c.location, c.runID), `{"recipe":"tapestry","driver":"`+tt.seedDriver+`"}`)
			}
			if tt.driverLock {
				holdTestLock(t, shedrun.DriverLock(c.location, c.runID))
			}
			if tt.producer != "" {
				if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: tt.runState, CurrentProducer: tt.producer}); err != nil {
					t.Fatalf("write status: %v", err)
				}
			} else if tt.runState != "" {
				writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: tt.runState})
			}
			if tt.bouncerRun {
				layoutResumeBouncerRun(t, c, tt.decision)
			}
			if tt.lookupErr != nil {
				c.bouncerSubdir = func(string) (string, bool, error) { return "", false, tt.lookupErr }
			}
			if tt.noScratch {
				absentScratch := filepath.Join(filepath.Dir(c.shedPaths.StatusPath), "absent-scratch")
				c.shedPaths.LockPath = filepath.Join(absentScratch, "run.lock")
				c.shedPaths.StatusLockPath = filepath.Join(absentScratch, "status.json.lock")
			}
			if tt.runLock {
				holdRunLock(t, c)
			}
			if tt.covered {
				coverRun(t, c)
			}
			if tt.verdict != nil || tt.verdictErr != nil {
				c.runVerdict = func(*lymcwd.Location, string, runfsm.Aside) (runfsm.Verdict, error) {
					if tt.verdict == nil {
						return runfsm.Verdict{}, tt.verdictErr
					}
					return *tt.verdict, tt.verdictErr
				}
			}

			env, code := runResume(t, c)

			if env.OK != tt.wantOK || (code == 0) != tt.wantOK {
				t.Fatalf("envelope ok = %v, exit code = %d; want ok = %v", env.OK, code, tt.wantOK)
			}
			if env.Kind != tt.wantKind {
				t.Errorf("kind = %q; want %q", env.Kind, tt.wantKind)
			}
			message := env.Message + env.Error
			for _, want := range tt.wantIn {
				if !strings.Contains(message, want) {
					t.Errorf("message %q lacks %q", message, want)
				}
			}
			for _, startRetry := range []string{"retry `lym loom start`", `re-run "lym loom start"`, `run "lym loom start" again`} {
				if strings.Contains(message, startRetry) {
					t.Errorf("message %q names start as the retry of resume (%s)", message, startRetry)
				}
			}
			if tt.wantKind == shedrun.StartMergeInProgressKind && (env.Conflicts == nil || len(*env.Conflicts) == 0) {
				t.Errorf("merge refusal carries no conflicts: %+v", env)
			}
			if spawns != tt.wantSpawns {
				t.Errorf("Go driver spawns = %d; want %d", spawns, tt.wantSpawns)
			}
			// The verb restores the pane once before each spawn, and only then.
			if paneRestores != tt.wantSpawns {
				t.Errorf("status-pane restores = %d; want %d", paneRestores, tt.wantSpawns)
			}
			if len(tt.wantPaneIn) == 0 && env.StatusPane != "" {
				t.Errorf("status_pane = %q; want none", env.StatusPane)
			}
			for _, want := range tt.wantPaneIn {
				if !strings.Contains(env.StatusPane, want) {
					t.Errorf("status_pane %q lacks %q", env.StatusPane, want)
				}
			}
			if tt.ordered && !slices.Equal(events, tt.wantEvents) {
				t.Errorf("seams reached = %v; want %v", events, tt.wantEvents)
			}
			// A covered run and a run the act rule refuses are refused before the bootstrap lock is taken,
			// so there is no lock to release.
			if !tt.covered && !tt.refusedByAct {
				assertBootstrapLockReleased(t, loomengine.LoomBootstrapLock(c.location))
			}
		})
	}
}

// TestResumeVerb_BlocksOnTheBootstrapLockThenReadsState asserts that the verb waits for a held bootstrap lock.
// The status file is written while the lock is held, and the verb must report that state.
// Reading before the release would find no state, so the verb must read after it.
func TestResumeVerb_BlocksOnTheBootstrapLockThenReadsState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	c, _ := newDriverReceiver(t)
	lockPath := loomengine.LoomBootstrapLock(c.location)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	held := acquireTestBootstrapLock(t, lockPath)

	// result is what one invocation of the verb returned.
	type result struct {
		env  resumeEnvelope
		code int
		err  error
	}
	done := make(chan result, 1)
	go func() {
		env, code, err := invokeResume(c)
		done <- result{env, code, err}
	}()

	writeStatusFixture(t, c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: shedengine.StateDone})
	select {
	case <-done:
		t.Fatal("resume returned while the bootstrap lock was held")
	default:
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}

	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	if !got.env.OK || got.code != 0 || !strings.Contains(got.env.Message, "done") {
		t.Errorf("resume = %+v, exit %d; want the done no-op read after the release", got.env, got.code)
	}
}
