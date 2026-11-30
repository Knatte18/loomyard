// resume_test.go pins each outcome of `lym loom resume` over fakes for the driver directory, merge probe and sender.
// Real status, run-lock and park-marker files in a temp directory back the verb.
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
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// fakeDriverDirectory answers DriverRow with a canned row.
type fakeDriverDirectory struct {
	row   reedengine.DirectoryRow
	found bool
}

func (f fakeDriverDirectory) DriverRow() (reedengine.DirectoryRow, bool, error) {
	return f.row, f.found, nil
}

// resumeEnvelope is the envelope fields the verb's outcomes are asserted on.
type resumeEnvelope struct {
	OK         bool      `json:"ok"`
	Error      string    `json:"error"`
	Kind       string    `json:"kind"`
	Message    string    `json:"message"`
	StopReport string    `json:"stop_report"`
	Conflicts  *[]string `json:"conflicts"`
	// StencilsChanged lists the stencils changed since the run started.
	StencilsChanged []string `json:"stencils_changed"`
	// StatusPane is the warning of a status-pane restore that failed.
	StatusPane string `json:"status_pane"`
	// Waiting is the wait record of a Go driver that waits out a network failure.
	Waiting *sheddriver.DriveWait `json:"waiting"`
}

// newResumeVerbReceiver builds a receiver for the resume verb over the shared temp-directory fixture.
// The receiver reports the given driver strand and a clean merge probe.
// c.reed stays nil,
// so a call into reed would panic: the verb must touch only its seams.
func newResumeVerbReceiver(t *testing.T, sender *fakeDriverSender, directory fakeDriverDirectory) (*loomCLI, *fakeDriverStarter, *fakeDriverPaneProbeFull) {
	t.Helper()
	starter := &fakeDriverStarter{}
	probe := &fakeDriverPaneProbeFull{strandsFn: noStrands}
	c, _ := newTestSpawnAndWaitReceiver(t, starter, probe)
	c.driverSender = sender
	c.driverResumeWait = func() {}
	c.driverDirectory = directory
	c.bouncerSubdir = fakeBouncerSubdir
	return c, starter, probe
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
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "round-1-review.md"), []byte("review\n"), 0o644); err != nil {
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

func holdRunLock(t *testing.T, c *loomCLI) {
	t.Helper()
	held, err := lock.AcquireWriteLock(c.shedPaths.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

func putParkMarker(t *testing.T, c *loomCLI) string {
	t.Helper()
	marker := shedrun.ParkMarker(c.location, shedrun.ResolveRunID(c.location, c.runID))
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return marker
}

// pendingAcceptDecision is a circling decision file for round 1 that is recorded and not yet settled.
const pendingAcceptDecision = "---\nround: 1\ndecision: accept\ncause: circling\nsettled: false\n---\n"

// eventSender is a driverSender that notes each send as a wake in events, then forwards it to inner.
type eventSender struct {
	inner  *fakeDriverSender
	events *[]string
}

func (s eventSender) SendDriver(guid, text string) error {
	*s.events = append(*s.events, "wake")
	return s.inner.SendDriver(guid, text)
}

// TestResumeVerb reaches every outcome of `lym loom resume` and asserts for each the envelope and the exit code.
// It asserts that nothing was spawned, added or removed.
// It asserts that a resume line was typed only when a parked driver was woken.
// It asserts that no message names `lym loom start` as the retry of resume.
// It asserts that the status pane is restored once exactly when a driver is about to be put to work.
// Rows that name their events assert the pusher starts once, then the pane is restored, before any driver wake.
// They assert it does not start for a done or covered run.
func TestResumeVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	liveDriver := fakeDriverDirectory{found: true, row: reedengine.DirectoryRow{Name: driverStrandDisplayName, GUID: "g-drv", Live: true}}
	deadDriver := fakeDriverDirectory{found: true, row: reedengine.DirectoryRow{Name: driverStrandDisplayName, GUID: "g-drv"}}
	retiringDriver := fakeDriverDirectory{found: true, row: reedengine.DirectoryRow{Name: driverStrandDisplayName, GUID: "g-drv", Live: true, Retiring: true}}
	noDriver := fakeDriverDirectory{}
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
		directory fakeDriverDirectory
		runLock   bool
		// driverLock makes the test hold the real driver lock, as a settling Go driver does.
		driverLock bool
		// seedDriver is the driver the run's seed records;
		// empty writes no seed.
		seedDriver string
		// wantSpawns is how many times the Go-driver spawn seam is reached.
		wantSpawns int
		marker     bool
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
		// wantSent is whether the resume line was typed and the driver woken.
		wantSent bool
		// sendErr makes every send fail;
		// the line is then attempted but never lands.
		sendErr error
		// verdict is the act rule's answer a fake runVerdict gives, and verdictErr fails the read;
		// with neither set the seam stays nil and checks nothing.
		verdict    *runfsm.Verdict
		verdictErr error
		// refusedByAct is true when the act rule refuses before the bootstrap lock is taken.
		refusedByAct bool
		// ordered makes the row assert wantEvents, the pusher starts and driver wakes in call order.
		ordered    bool
		wantEvents []string
		// paneErr makes the status-pane restore fail.
		paneErr error
		// wantPaneIn holds substrings of the envelope's status_pane warning;
		// empty means the envelope carries none.
		wantPaneIn []string
	}{
		{name: "no status file", wantIn: []string{`"lym loom start"`, "task worktree"}},
		{name: "done is a no-op success", runState: shedengine.StateDone, directory: noDriver, wantOK: true, wantIn: []string{"done"}, ordered: true},
		{name: "awaiting at a Bouncer row with a pending decision wakes the parked driver", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, bouncerRun: true, decision: pendingAcceptDecision, directory: liveDriver, marker: true, wantOK: true, wantSent: true, wantIn: []string{"woken"}},
		{name: "awaiting at a Bouncer row with a pending decision and no park marker is refused", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, bouncerRun: true, decision: pendingAcceptDecision, directory: liveDriver, wantKind: shedrun.StartNotParkedKind, wantIn: []string{"has not parked yet"}},
		{name: "awaiting at a Bouncer row with no decision names the circling verbs and resume", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, bouncerRun: true, directory: liveDriver, marker: true, wantIn: []string{"lym loom circling accept <slug>", "lym loom circling continue <slug>", `"lym loom resume"`}},
		{name: "awaiting at a Bouncer row with a malformed decision file names the file and its way forward", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, bouncerRun: true, decision: "accept\n", directory: liveDriver, marker: true, wantIn: []string{"round-1-circling-decision.md", "delete it", "lym loom circling accept <slug>", `re-run "lym loom resume"`}},
		{name: "awaiting with a failing recipe lookup names the rebuild", runState: shedengine.StateAwaiting, producer: loomshed.NamePlanBouncer, lookupErr: errors.New("loomrecipe: parse failed"), directory: liveDriver, marker: true, wantIn: []string{"loomrecipe: parse failed", "rebuild or reinstall lym", `re-run "lym loom resume"`}},
		{name: "running with a live driver is a no-op", runState: shedengine.StateRunning, directory: liveDriver, wantOK: true, wantIn: []string{"already running"}},
		{name: "running with the run lock held is a no-op", runState: shedengine.StateRunning, directory: noDriver, runLock: true, wantOK: true, wantIn: []string{"already running"}},
		{name: "running with the scratch directory absent answers from the run's state", runState: shedengine.StateRunning, directory: liveDriver, noScratch: true, wantOK: true, wantIn: []string{"already running"}},
		{name: "running with no live driver is refused", runState: shedengine.StateRunning, directory: noDriver, wantIn: []string{"no live driver", `"lym loom start"`}},
		{name: "halted with the run lock held is refused", runState: shedengine.StateBlocked, directory: liveDriver, runLock: true, marker: true, wantKind: shedrun.StartNotParkedKind, wantIn: []string{"post-run work", `"lym loom resume"`}},
		{name: "halted live driver without a marker is refused", runState: shedengine.StatePaused, directory: liveDriver, wantKind: shedrun.StartNotParkedKind, wantIn: []string{"has not parked yet", "`lym loom resume`"}},
		{name: "halted live driver without a marker is not probed for a merge", runState: shedengine.StateFailed, directory: liveDriver, merge: mergeParked, wantKind: shedrun.StartNotParkedKind, wantIn: []string{"has not parked yet"}},
		{name: "blocked parked driver is woken", runState: shedengine.StateBlocked, directory: liveDriver, marker: true, wantOK: true, wantSent: true, wantIn: []string{"woken"}},
		{name: "parked driver whose pane holds a draft is refused as busy", runState: shedengine.StateBlocked, directory: liveDriver, marker: true, sendErr: fmt.Errorf("the input box holds a draft: %w", shuttleengine.ErrSessionBusy), wantKind: shedrun.StartDriverBusyKind, wantIn: []string{"draft", `"lym loom resume" again`, "lym batten run <slug>"}},
		{name: "paused parked driver is woken", runState: shedengine.StatePaused, directory: liveDriver, marker: true, wantOK: true, wantSent: true, wantIn: []string{"woken"},
			ordered: true, wantEvents: []string{"pusher", "pane", "wake"}},
		{name: "parked driver whose pane a pause holds is refused as paused", runState: shedengine.StateBlocked, directory: liveDriver, marker: true, sendErr: &shuttleengine.PausedError{Slug: "pair", Err: shuttleengine.ErrPaused}, wantKind: shedrun.StartPausedKind, wantIn: []string{"lym tender resume", `"lym loom resume" again`}},
		{name: "failed parked driver is woken", runState: shedengine.StateFailed, directory: liveDriver, marker: true, wantOK: true, wantSent: true, wantIn: []string{"woken"}},
		{name: "parked driver over an unfinished merge is refused", runState: shedengine.StateBlocked, directory: liveDriver, marker: true, merge: mergeParked, wantKind: shedrun.StartMergeInProgressKind, wantIn: []string{`"lym loom resume"`, "lym fabric merge"}},
		{name: "no live driver over an unfinished merge is refused", runState: shedengine.StateBlocked, directory: deadDriver, merge: mergeParked, wantKind: shedrun.StartMergeInProgressKind, wantIn: []string{`"lym loom resume"`}},
		{name: "parked driver at Parent-Align over the own leftover is woken", runState: shedengine.StateBlocked, producer: loomshed.NameParentAlign, directory: liveDriver, marker: true, merge: ownLeftoverState, wantOK: true, wantSent: true, wantIn: []string{"woken"}},
		{name: "a parked driver under a pause is refused and not woken", runState: shedengine.StateBlocked, directory: liveDriver, marker: true, covered: true, wantKind: shedrun.StartPausedKind, wantIn: []string{"lym tender resume", `"lym loom resume" again`}, ordered: true},
		{name: "no live driver at Parent-Align over the own leftover reports the dead driver", runState: shedengine.StateBlocked, producer: loomshed.NameParentAlign, directory: deadDriver, merge: ownLeftoverState, wantIn: []string{"dead", "lym batten run <slug>"}},
		{name: "own leftover at another row keeps the merge refusal", runState: shedengine.StateBlocked, producer: loomshed.NameCodeBouncer, directory: liveDriver, marker: true, merge: ownLeftoverState, wantKind: shedrun.StartMergeInProgressKind, wantIn: []string{"lym fabric merge"}},
		{name: "parked merge of another source at Finalize keeps the merge refusal", runState: shedengine.StateBlocked, producer: loomshed.NameFinalize, directory: liveDriver, marker: true, merge: fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: "merge-in", Source: "other", Conflicts: []string{"a.go"}}, wantKind: shedrun.StartMergeInProgressKind, wantIn: []string{"lym fabric merge"}},
		{name: "dead driver strand names batten then resume, or start", runState: shedengine.StateBlocked, directory: deadDriver, wantIn: []string{"dead", "lym batten run <slug>", `"lym loom resume" again`, `"lym loom start"`}},
		{name: "retiring driver strand names start", runState: shedengine.StateBlocked, directory: retiringDriver, marker: true, wantIn: []string{"retiring", `"lym loom start"`}},
		{name: "no driver strand names start", runState: shedengine.StateBlocked, directory: noDriver, wantIn: []string{"no driver strand", `"lym loom start"`}},
		{name: "a held driver lock over a blocked run is refused as not parked", runState: shedengine.StateBlocked, directory: noDriver, driverLock: true, wantKind: shedrun.StartNotParkedKind, wantIn: []string{"Go driver", "settling", `"lym loom resume" again`}},
		{name: "a held driver lock over a running run is the already-running success", runState: shedengine.StateRunning, directory: noDriver, driverLock: true, wantOK: true, wantIn: []string{"already running"}},
		{name: "a go-seeded blocked run with no strand spawns a Go driver once", runState: shedengine.StateBlocked, directory: noDriver, seedDriver: shedrun.DriverGo, wantOK: true, wantSpawns: 1, wantIn: []string{"a Go driver was spawned"},
			ordered: true, wantEvents: []string{"pusher", "pane", "wake"}},
		{name: "a failed status-pane restore still spawns the Go driver and names start", runState: shedengine.StateBlocked, directory: noDriver, seedDriver: shedrun.DriverGo, paneErr: errors.New("reed up failed"),
			wantOK: true, wantSpawns: 1, wantIn: []string{"a Go driver was spawned"}, wantPaneIn: []string{"reed up failed", `"lym loom start"`}},
		{name: "a go-seeded run under an unfinished merge is refused with no spawn", runState: shedengine.StateBlocked, directory: noDriver, seedDriver: shedrun.DriverGo, merge: mergeParked, wantKind: shedrun.StartMergeInProgressKind, wantIn: []string{"lym fabric merge"}},
		{name: "an llm-seeded blocked run with no strand keeps the no-driver-strand refusal", runState: shedengine.StateBlocked, directory: noDriver, seedDriver: shedrun.DriverLLM, wantIn: []string{"no driver strand", `"lym loom start"`}},
		{name: "a go-seeded running run with no driver keeps the no-live-driver refusal", runState: shedengine.StateRunning, directory: noDriver, seedDriver: shedrun.DriverGo, wantIn: []string{"no live driver", `"lym loom start"`}},
		{name: "a cancelling run is refused naming the cancel", runState: shedengine.StateRunning, directory: liveDriver, refusedByAct: true,
			verdict: &runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonCancelling, State: runfsm.Cancelling, CancelMachine: "there"},
			wantIn:  []string{"a cancel started on machine there has not finished", "lym batten cancel pair"}},
		{name: "a cancelled run is refused naming the removing cancel", runState: shedengine.StateRunning, directory: liveDriver, refusedByAct: true,
			verdict: &runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonTerminal, State: runfsm.Cancelled},
			wantIn:  []string{"was cancelled", "lym batten cancel pair --remove"}},
		{name: "a failed state read is refused naming the cause and the re-run", runState: shedengine.StateRunning, directory: liveDriver, refusedByAct: true,
			verdictErr: errors.New("origin read exploded"),
			wantIn:     []string{"origin read exploded", `run "lym loom resume" again`}},
		{name: "a record that does not decode goes on for the driver to diagnose", runState: shedengine.StateDone, directory: noDriver,
			verdictErr: fmt.Errorf("read the child run record of pair: %w", state.ErrDecode), wantOK: true, wantIn: []string{"done"}},
		{name: "an act verdict goes on to the state read", runState: shedengine.StateDone, directory: noDriver,
			verdict: &runfsm.Verdict{Answer: runfsm.AnswerAct}, wantOK: true, wantIn: []string{"done"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sender := &fakeDriverSender{repeatErr: tt.sendErr}
			c, starter, probe := newResumeVerbReceiver(t, sender, tt.directory)
			c.midMerge = func(*lymcwd.Location) (fabriclayout.MidMergeState, error) { return tt.merge, nil }
			c.recordedParentBranch = parentBranchSeam(nil)
			var events []string
			c.startPusher = func() { events = append(events, "pusher") }
			c.driverSender = eventSender{inner: sender, events: &events}
			paneRestores := 0
			c.restoreStatusPane = func() error {
				paneRestores++
				events = append(events, "pane")
				return tt.paneErr
			}
			spawns := 0
			c.spawnGoDriver = func() (int, error) {
				spawns++
				events = append(events, "wake")
				return 4242, nil
			}
			if tt.seedDriver != "" {
				if err := shedrun.WriteSeed(c.location, c.runID, shedrun.Seed{Recipe: shedrun.RecipeTapestry, Driver: tt.seedDriver}); err != nil {
					t.Fatalf("write seed: %v", err)
				}
			}
			if tt.driverLock {
				driverLockPath := shedrun.DriverLock(c.location, c.runID)
				if err := os.MkdirAll(filepath.Dir(driverLockPath), 0o755); err != nil {
					t.Fatal(err)
				}
				held, acquired, err := lock.TryAcquireWriteLock(driverLockPath)
				if err != nil || !acquired {
					t.Fatalf("test could not take the driver lock: acquired %t, %v", acquired, err)
				}
				t.Cleanup(func() { _ = held.Release() })
			}
			if tt.producer != "" {
				if err := state.WriteJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, shedengine.Status{State: tt.runState, CurrentProducer: tt.producer}); err != nil {
					t.Fatalf("write status: %v", err)
				}
			} else if tt.runState != "" {
				writeTestRunState(t, c, tt.runState)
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
			marker := ""
			if tt.marker {
				marker = putParkMarker(t, c)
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
			if starter.called || probe.removeCalled {
				t.Errorf("the verb spawned (%v) or removed (%v) a strand", starter.called, probe.removeCalled)
			}
			if spawns != tt.wantSpawns {
				t.Errorf("Go driver spawns = %d; want %d", spawns, tt.wantSpawns)
			}
			wantPaneRestores := 0
			if tt.wantSpawns > 0 || tt.wantSent || tt.sendErr != nil {
				wantPaneRestores = 1
			}
			if paneRestores != wantPaneRestores {
				t.Errorf("status-pane restores = %d; want %d", paneRestores, wantPaneRestores)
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
				t.Errorf("pusher starts and driver wakes = %v; want %v", events, tt.wantEvents)
			}
			if sent := len(sender.texts) > 0; sent != (tt.wantSent || tt.sendErr != nil) {
				t.Errorf("resume line typed = %v, want %v", sent, tt.wantSent)
			}
			if tt.wantSent {
				if env.StopReport == "" || !strings.Contains(sender.texts[0], env.StopReport) {
					t.Errorf("stop_report %q is not the path the typed line %q names", env.StopReport, sender.texts)
				}
				if _, err := os.Stat(marker); !os.IsNotExist(err) {
					t.Errorf("park marker still on disk after the wake (stat err %v)", err)
				}
			} else if tt.marker {
				if _, err := os.Stat(marker); err != nil {
					t.Errorf("park marker removed by a refused resume: %v", err)
				}
			}
			// A covered run and a run the act rule refuses are refused before the bootstrap lock is taken,
			// so there is no lock to release.
			if !tt.covered && !tt.refusedByAct {
				assertBootstrapLockReleased(t, loomengine.LoomBootstrapLock(c.location))
			}
		})
	}
}

// TestResumeVerb_FailedDeliveryNamesResume asserts that a resume line that cannot be delivered is refused.
// The refusal names `lym loom status` and a re-run of `lym loom resume`, and the park marker stays on disk.
func TestResumeVerb_FailedDeliveryNamesResume(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	sender := &fakeDriverSender{repeatErr: notReady()}
	directory := fakeDriverDirectory{found: true, row: reedengine.DirectoryRow{Name: driverStrandDisplayName, GUID: "g-drv", Live: true}}
	c, _, _ := newResumeVerbReceiver(t, sender, directory)
	c.midMerge = func(*lymcwd.Location) (fabriclayout.MidMergeState, error) {
		return fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeNone}, nil
	}
	writeTestRunState(t, c, shedengine.StateBlocked)
	marker := putParkMarker(t, c)

	env, code := runResume(t, c)

	if env.OK || code == 0 {
		t.Fatalf("envelope ok = %v, exit code = %d; want a refusal", env.OK, code)
	}
	for _, want := range []string{`"lym loom status"`, `"lym loom resume" again`} {
		if !strings.Contains(env.Error, want) {
			t.Errorf("error %q lacks %q", env.Error, want)
		}
	}
	if strings.Contains(env.Error, `"lym loom start"`) {
		t.Errorf("error %q names start as the retry of resume", env.Error)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("park marker removed by a failed delivery: %v", err)
	}
}

// TestResumeVerb_BlocksOnTheBootstrapLockThenReadsState asserts that the verb waits for a held bootstrap lock.
// The status file is written while the lock is held, and the verb must report that state.
// Reading before the release would find no state, so the verb must read after it.
func TestResumeVerb_BlocksOnTheBootstrapLockThenReadsState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	c, _, _ := newResumeVerbReceiver(t, &fakeDriverSender{}, fakeDriverDirectory{})
	lockPath := loomengine.LoomBootstrapLock(c.location)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	held := acquireTestBootstrapLock(t, lockPath)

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

	writeTestRunState(t, c, shedengine.StateDone)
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
