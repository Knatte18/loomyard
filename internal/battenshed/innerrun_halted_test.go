// innerrun_halted_test.go covers the inner-run watch's halted arm:
// a blocked, paused or failed child is a budget-exempt wait that never spawns or resumes it.
// Each halt logs one Info line per episode, and a dead driver strand is revived once per episode.
// The tests that capture log output replace the process-global logger output, so they do not run in parallel.

package battenshed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func haltedStatus(state shedengine.State, historyLen int) statusResult {
	return statusResult{
		status: shedengine.Status{
			State:           state,
			Error:           "loom session halted",
			CurrentProducer: "loom-side-producer",
			History:         make([]shedengine.HistoryEntry, historyLen),
		},
		found: true,
	}
}

// TestInnerRun_HaltedStatesWaitExemptWithoutSpawning asserts that a halted child yields on each pass.
// The test's pause ends the run with a budget-exempt Stuck, and nothing is spawned.
// A child blocked at Finalize gets one state-changed notice like every other halt.
func TestInnerRun_HaltedStatesWaitExemptWithoutSpawning(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name        string
		state       shedengine.State
		producer    string
		wantNotices int
	}{
		{name: "Paused", state: shedengine.StatePaused, producer: "loom-side-producer"},
		{name: "Blocked", state: shedengine.StateBlocked, producer: "loom-side-producer"},
		{name: "Failed", state: shedengine.StateFailed, producer: "loom-side-producer"},
		{name: "BlockedAtFinalize", state: shedengine.StateBlocked, producer: "Finalize", wantNotices: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scratchDir := t.TempDir()
			clock := &fakeClock{}
			halted := haltedStatus(tt.state, 2)
			halted.status.CurrentProducer = tt.producer
			_, spawnCalls, deps := newInnerRunDeps(t, nil, nil, []statusResult{halted}, clock)
			clock.watchReason(scratchDir)
			var notified []string
			if tt.wantNotices > 0 {
				deps.Notify = func(_ context.Context, line string) (bool, error) {
					notified = append(notified, line)
					return true, nil
				}
				deps.PairDir = func() (string, error) { return "/wt/task", nil }
				deps.StopReport = func() (string, time.Time, bool, error) {
					return "/wt/task/_lym/stop-report.md", clock.Now(), true, nil
				}
			}

			producer := clock.passes(func() shedengine.ShedProducer {
				return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
			}, time.Second)
			outcome, ptr, err := producer.Call(context.Background())
			if err != nil || outcome != shedengine.Stuck || !ptr.BudgetExempt {
				t.Fatalf("Call() = %v %+v %v; want an exempt Stuck", outcome, ptr, err)
			}
			for _, want := range []string{string(tt.state), "loom session halted", tt.producer, "lym loom resume", "lym loom start"} {
				if !strings.Contains(clock.lastReason(), want) {
					t.Errorf("wait reason = %q; want substring %q", clock.lastReason(), want)
				}
			}
			if clock.sleepCalls != 1 {
				t.Errorf("Sleep calls = %d; want 1", clock.sleepCalls)
			}
			if *spawnCalls != 0 {
				t.Errorf("Spawn calls = %d; want 0 against a halted child", *spawnCalls)
			}
			if len(notified) != tt.wantNotices {
				t.Errorf("notices = %v; want %d", notified, tt.wantNotices)
			}
		})
	}
}

// TestInnerRun_HaltWarnsOncePerEpisode asserts that passes at one unchanged status log one Info line.
// A longer history in the same state, written between passes, starts a new episode.
func TestInnerRun_HaltWarnsOncePerEpisode(t *testing.T) {
	tiergate.Require(t, 0)
	buf := logcapture.CaptureVerbose(t)

	const warnText = "level=INFO msg=\"battenshed: inner shed run halted"
	scratchDir := t.TempDir()
	clock := &fakeClock{}
	_, _, deps := newInnerRunDeps(t, nil, nil, []statusResult{haltedStatus(shedengine.StatePaused, 3)}, clock)
	deps.ReadStatus = func(string, string) (shedengine.Status, bool, error) {
		if clock.sleepCalls >= 4 {
			return haltedStatus(shedengine.StatePaused, 5).status, true, nil
		}
		return haltedStatus(shedengine.StatePaused, 3).status, true, nil
	}
	clock.pauseAtSleep = 5
	var warnsBeforeRegrowth int
	clock.onSleep = func(call int) {
		if call == 4 {
			warnsBeforeRegrowth = strings.Count(buf.String(), warnText)
			clock.bumpStatus()
		}
	}
	producer := clock.passes(func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	}, time.Second)

	if _, _, err := producer.Call(context.Background()); err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if warnsBeforeRegrowth != 1 {
		t.Fatalf("INFO count over four passes at one history length = %d; want 1\nlog: %s", warnsBeforeRegrowth, buf.String())
	}
	if got := strings.Count(buf.String(), warnText); got != 2 {
		t.Errorf("INFO count after the history grew = %d; want 2", got)
	}
	raw, err := os.ReadFile(haltWarnedFile(scratchDir, "innerrun"))
	if err != nil {
		t.Fatalf("halt-warned marker: %v; want it written", err)
	}
	if got := strings.TrimSpace(string(raw)); got != "5" {
		t.Errorf("halt-warned marker = %q; want %q", got, "5")
	}
}

func TestInnerRun_ReHaltAfterObservedResumeWarnsAgainAtTheSameHistoryLength(t *testing.T) {
	tiergate.Require(t, 0)
	buf := logcapture.CaptureVerbose(t)

	// A failed child resumed and failing again on the same producer appends no history entry, so both halts read length 4.
	failed := haltedStatus(shedengine.StateFailed, 4).status
	running := shedengine.Status{State: shedengine.StateRunning, History: make([]shedengine.HistoryEntry, 4)}
	current := failed
	clock := &fakeClock{}
	_, _, deps := newInnerRunDeps(t, nil, nil, []statusResult{{status: failed, found: true}}, clock)
	deps.ReadStatus = func(string, string) (shedengine.Status, bool, error) { return current, true, nil }
	scratchDir := t.TempDir()
	// The operator's resume ran the child's own driver, so a spawn is already confirmed.
	if err := os.WriteFile(SpawnConfirmedFile(scratchDir, "innerrun"), pidMarker(os.Getpid()), 0o644); err != nil {
		t.Fatal(err)
	}
	// The first Call sees the resume, the second the re-halt, and the third begins in the new episode.
	clock.pauseAtSleep = 3
	clock.onSleep = func(call int) {
		switch call {
		case 1:
			current = running
			clock.bumpStatus()
		case 2:
			current = failed
			clock.bumpStatus()
		}
	}
	producer := clock.passes(func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	}, time.Second)

	for i := 0; i < 3; i++ {
		if _, _, err := producer.Call(context.Background()); err != nil {
			t.Fatalf("Call() %d error = %v", i, err)
		}
	}
	if got := strings.Count(buf.String(), "level=INFO msg=\"battenshed: inner shed run halted"); got != 2 {
		t.Errorf("INFO count across two halt episodes at one history length = %d; want 2\nlog: %s", got, buf.String())
	}
}

func TestInnerRun_PausedThenRunningThenDoneReachesDone(t *testing.T) {
	tiergate.Require(t, 0)
	clock := &fakeClock{}
	paused := haltedStatus(shedengine.StatePaused, 2).status
	current := paused
	_, spawnCalls, deps := newInnerRunDeps(t, nil, nil, []statusResult{{status: paused, found: true}}, clock)
	deps.ReadStatus = func(string, string) (shedengine.Status, bool, error) { return current, true, nil }
	deps.NoticeProbe = 0
	clock.pauseAtSleep = 0
	clock.onSleep = func(call int) {
		switch call {
		case 1:
			current = shedengine.Status{State: shedengine.StateRunning}
		case 2:
			current = shedengine.Status{State: shedengine.StateDone}
		}
		clock.bumpStatus()
	}
	scratchDir := t.TempDir()
	// The operator's resume ran the child's own driver, so a spawn is already confirmed.
	if err := os.WriteFile(SpawnConfirmedFile(scratchDir, "innerrun"), pidMarker(os.Getpid()), 0o644); err != nil {
		t.Fatal(err)
	}
	producer := clock.passes(func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	}, time.Second)

	outcome, ptr, err := producer.Call(context.Background())
	if err != nil || outcome != shedengine.Stuck || !ptr.BudgetExempt || ptr.Path != "child paused → running" {
		t.Fatalf("paused Call() = %v %+v %v; want an exempt Stuck for the resume", outcome, ptr, err)
	}
	outcome, ptr, err = producer.Call(context.Background())
	if err != nil || outcome != shedengine.Stuck || !ptr.BudgetExempt || ptr.Path != "child running → done" {
		t.Fatalf("running Call() = %v %+v %v; want an exempt Stuck for the finish", outcome, ptr, err)
	}
	outcome, _, err = producer.Call(context.Background())
	if err != nil || outcome != shedengine.Done {
		t.Fatalf("done Call() = %v %v; want Done", outcome, err)
	}
	if *spawnCalls != 0 {
		t.Errorf("Spawn calls = %d; want 0", *spawnCalls)
	}
}

// driverStrandScript answers DriverStrand with the next entry of strands on each call, holding on the last.
func driverStrandScript(strands ...ChildDriverStrand) func(context.Context) (ChildDriverStrand, error) {
	calls := 0
	return func(context.Context) (ChildDriverStrand, error) {
		i := calls
		calls++
		if i >= len(strands) {
			i = len(strands) - 1
		}
		return strands[i], nil
	}
}

// reviveFailedWarn is the log text of a revive that left the driver strand not live.
const reviveFailedWarn = "the revive left the child's driver strand not live"

// TestInnerRun_HaltedRevivesADeadDriverOncePerEpisode asserts that a dead driver strand is revived once per episode.
// The child is never spawned or resumed, however many passes the halt takes.
// A retiring, live or absent strand is not revived.
// The reason names `lym loom resume`, and `lym loom start` too only when no driver can be woken.
func TestInnerRun_HaltedRevivesADeadDriverOncePerEpisode(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name         string
		strands      []ChildDriverStrand
		reviveErr    error
		marker       string
		warned       string
		wantRevives  int
		wantWarns    int
		wantStart    bool
		wantMarkerAs string
	}{
		{name: "DeadStrandRevivedOnce", strands: []ChildDriverStrand{ChildDriverDead, ChildDriverLive}, wantRevives: 1, wantMarkerAs: strconv.Itoa(os.Getpid()) + " ok"},
		{name: "FailedReviveWarnsOnceAndNamesStart", strands: []ChildDriverStrand{ChildDriverDead}, reviveErr: errors.New("tmux gone"), wantRevives: 1, wantWarns: 1, wantStart: true, wantMarkerAs: strconv.Itoa(os.Getpid()) + " failed"},
		{name: "ReviveLeavingTheStrandDeadWarnsOnceAndNamesStart", strands: []ChildDriverStrand{ChildDriverDead}, wantRevives: 1, wantWarns: 1, wantStart: true, wantMarkerAs: strconv.Itoa(os.Getpid()) + " failed"},
		{name: "AReHaltAtANewHistoryLengthRevivesAgain", strands: []ChildDriverStrand{ChildDriverDead, ChildDriverLive}, marker: strconv.Itoa(os.Getpid()) + " ok\n", warned: "1\n", wantRevives: 1, wantMarkerAs: strconv.Itoa(os.Getpid()) + " ok"},
		{name: "AnEarlierPassMarkerStandsForTheEpisode", strands: []ChildDriverStrand{ChildDriverDead}, marker: strconv.Itoa(os.Getpid()+1) + " failed\n", warned: "2\n", wantStart: true, wantMarkerAs: strconv.Itoa(os.Getpid()+1) + " failed"},
		{name: "RetiringStrandIsLeftToStart", strands: []ChildDriverStrand{ChildDriverRetiring}},
		{name: "LiveStrandNeedsNothing", strands: []ChildDriverStrand{ChildDriverLive}},
		{name: "NoStrandHasNothingToReviveAndNamesStart", strands: []ChildDriverStrand{ChildDriverNone}, wantStart: true, wantMarkerAs: strconv.Itoa(os.Getpid()) + " none"},
		{name: "AStrandDeadAfterNoneIsStillRevived", strands: []ChildDriverStrand{ChildDriverDead, ChildDriverLive}, marker: strconv.Itoa(os.Getpid()) + " none\n", warned: "2\n", wantRevives: 1, wantMarkerAs: strconv.Itoa(os.Getpid()) + " ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger.SetOutput(&buf)
			t.Cleanup(func() { logger.SetOutput(logger.DefaultOutput()) })

			scratchDir := t.TempDir()
			if tt.marker != "" {
				if err := os.WriteFile(revivedFile(scratchDir, "innerrun"), []byte(tt.marker), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tt.warned != "" {
				if err := os.WriteFile(haltWarnedFile(scratchDir, "innerrun"), []byte(tt.warned), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			clock := &fakeClock{}
			_, spawnCalls, deps := newInnerRunDeps(t, nil, nil, []statusResult{haltedStatus(shedengine.StateBlocked, 2)}, clock)
			clock.watchReason(scratchDir)
			// Every pass probes, so a second revive would be tried at the second pass.
			deps.NoticeProbe = 0
			revives := 0
			deps.DriverStrand = driverStrandScript(tt.strands...)
			deps.ReviveStrands = func(context.Context) error {
				revives++
				return tt.reviveErr
			}

			for i := 0; i < 2; i++ {
				outcome, got, err := NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace).Call(context.Background())
				if err != nil || outcome != shedengine.Yield {
					t.Fatalf("pass %d = %v %+v %v; want a Yield", i, outcome, got, err)
				}
			}
			reason := clock.lastReason()

			if revives != tt.wantRevives {
				t.Errorf("revives across two passes in one episode = %d; want %d", revives, tt.wantRevives)
			}
			if *spawnCalls != 0 {
				t.Errorf("Spawn calls = %d; want 0: the child is never resumed", *spawnCalls)
			}
			if got := strings.Count(buf.String(), reviveFailedWarn); got != tt.wantWarns {
				t.Errorf("revive warn count = %d; want %d\nlog: %s", got, tt.wantWarns, buf.String())
			}
			if !strings.Contains(reason, `"lym loom resume"`) {
				t.Errorf("wait reason = %q; want it to name lym loom resume", reason)
			}
			if got := strings.Contains(reason, `"lym loom start"`); got != tt.wantStart {
				t.Errorf("wait reason = %q; names lym loom start = %v, want %v", reason, got, tt.wantStart)
			}
			raw, err := os.ReadFile(revivedFile(scratchDir, "innerrun"))
			if tt.wantMarkerAs == "" {
				if err == nil && tt.marker == "" {
					t.Errorf("revived marker %q written; want none", raw)
				}
				return
			}
			if err != nil || strings.TrimSpace(string(raw)) != tt.wantMarkerAs {
				t.Errorf("revived marker = %q, %v; want %q", raw, err, tt.wantMarkerAs)
			}
		})
	}
}

// TestInnerRun_StrandReadErrorSkipsTheReviveWithAWarn asserts that a DriverStrand read error warns once per episode.
// It never fails the row or revives.
// The strand read fails on the first three probes and then answers live.
// The halted arm's revive is therefore skipped three times and never needed.
func TestInnerRun_StrandReadErrorSkipsTheReviveWithAWarn(t *testing.T) {
	tiergate.Require(t, 0)
	var buf bytes.Buffer
	logger.SetOutput(&buf)
	logger.SetVerbosity(2)
	t.Cleanup(func() {
		logger.SetOutput(logger.DefaultOutput())
		logger.SetVerbosity(0)
	})

	clock := &fakeClock{}
	_, _, deps := newInnerRunDeps(t, nil, nil, []statusResult{haltedStatus(shedengine.StatePaused, 2)}, clock)
	deps.NoticeProbe = 0
	clock.pauseAtSleep = 4
	strandReads := 0
	deps.DriverStrand = func(context.Context) (ChildDriverStrand, error) {
		strandReads++
		if strandReads > 3 {
			return ChildDriverLive, nil
		}
		return ChildDriverNone, errors.New("directory unreadable")
	}
	deps.ReviveStrands = func(context.Context) error {
		t.Error("revive called after a failed strand read")
		return nil
	}

	scratchDir := t.TempDir()
	outcome, ptr, err := clock.passes(func() shedengine.ShedProducer {
		return NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)
	}, time.Second).Call(context.Background())

	if err != nil || outcome != shedengine.Stuck || !ptr.BudgetExempt {
		t.Fatalf("Call() = %v %+v %v; want an exempt Stuck", outcome, ptr, err)
	}
	assertRepeatedFailureEpisode(t, buf.String(), "could not read the child's driver strand")
}

// TestInnerRun_ARunningChildEndsTheReviveEpisode asserts the revived marker is removed once the child is seen running,
// so the next halt revives afresh.
func TestInnerRun_ARunningChildEndsTheReviveEpisode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	scratchDir := t.TempDir()
	statuses := []statusResult{
		haltedStatus(shedengine.StateBlocked, 2),
		{status: shedengine.Status{State: shedengine.StateRunning}, found: true},
	}
	_, _, deps := newInnerRunDeps(t, nil, nil, statuses, &fakeClock{})
	deps.DriverStrand = driverStrandScript(ChildDriverDead, ChildDriverLive)
	deps.ReviveStrands = func(context.Context) error { return nil }
	if err := os.WriteFile(SpawnConfirmedFile(scratchDir, "innerrun"), pidMarker(os.Getpid()), 0o644); err != nil {
		t.Fatal(err)
	}
	producer := NewInnerRun("innerrun", "myslug", deps, time.Millisecond, scratchDir, testGrace)

	if _, _, err := producer.Call(context.Background()); err != nil {
		t.Fatalf("halted Call() error = %v", err)
	}
	if _, err := os.Stat(revivedFile(scratchDir, "innerrun")); err != nil {
		t.Fatalf("revived marker after the halted Call: %v; want it written", err)
	}
	if _, _, err := producer.Call(context.Background()); err != nil {
		t.Fatalf("running Call() error = %v", err)
	}
	if _, err := os.Stat(revivedFile(scratchDir, "innerrun")); !os.IsNotExist(err) {
		t.Errorf("revived marker after the running Call: stat err %v; want it removed", err)
	}
}

// restepHarness holds the fake child, the fake seams of the binary re-step and what they recorded.
type restepHarness struct {
	t          *testing.T
	scratchDir string
	clock      *fakeClock
	status     shedengine.Status

	strand     ChildDriverStrand
	runLock    bool
	driverLock bool
	build      string
	changed    bool
	dirty      []string
	// handBack, when set, is the check the binary re-step asks about the halted status.
	handBack func(status shedengine.Status) bool
	// resumeStop, when set, is the check the resume re-step asks about the failed status.
	resumeStop func(status shedengine.Status) bool
	// spawnErrs is consumed one per spawn; a spawn past the end succeeds.
	spawnErrs []error
	spawns    int
	// spawnAt is when each spawn happened, as an offset from the clock's start.
	spawnAt []time.Duration
	// buildReads is when each read of the build seam happened, as an offset from the clock's start.
	buildReads []time.Duration
	started    time.Time
	probe      time.Duration
	poll       time.Duration
	// deps is built on the first producer and shared by every later one, since passes share the seams.
	deps *InnerRunDeps
}

// newRestepHarness builds a harness over a driverless child blocked at a row, with a changed build and a clean tree.
func newRestepHarness(t *testing.T) *restepHarness {
	t.Helper()
	h := &restepHarness{
		t:          t,
		scratchDir: t.TempDir(),
		clock:      &fakeClock{},
		strand:     ChildDriverNone,
		build:      "build-1",
		changed:    true,
		probe:      2 * time.Second,
		poll:       time.Second,
	}
	h.started = h.clock.Now()
	h.status = haltedStatus(shedengine.StateBlocked, 2).status
	return h
}

// producer builds a producer over the harness's scratch directory;
// a new one is built for each pass, so only the memory record carries state from one pass to the next.
func (h *restepHarness) producer() shedengine.ShedProducer {
	if h.deps == nil {
		_, _, deps := newInnerRunDeps(h.t, nil, nil, []statusResult{{found: true}}, h.clock)
		h.clock.pauseAtSleep = 0
		deps.ReadStatus = func(string, string) (shedengine.Status, bool, error) { return h.status, true, nil }
		deps.Spawn = func(context.Context) error {
			h.spawns++
			h.spawnAt = append(h.spawnAt, h.clock.Now().Sub(h.started))
			if len(h.spawnErrs) == 0 {
				return nil
			}
			err := h.spawnErrs[0]
			h.spawnErrs = h.spawnErrs[1:]
			return err
		}
		deps.DriverStrand = func(context.Context) (ChildDriverStrand, error) { return h.strand, nil }
		deps.ChildRunLockHeld = func() (bool, error) { return h.runLock, nil }
		deps.ChildDriverLockHeld = func() (bool, error) { return h.driverLock, nil }
		deps.ChildBuildChanged = func() (string, bool, error) {
			h.buildReads = append(h.buildReads, h.clock.Now().Sub(h.started))
			return h.build, h.changed, nil
		}
		deps.ChildDirtyPaths = func() ([]string, error) { return h.dirty, nil }
		deps.HandBack = h.handBack
		deps.ResumeStop = h.resumeStop
		h.deps = &deps
		// The child's own driver ran before it halted, so a spawn is already confirmed,
		// and the pass that sees it running spawns nothing.
		recordSpawnConfirmed("innerrun", "myslug", h.scratchDir, SpawnConfirmedFile(h.scratchDir, "innerrun"))
	}
	h.deps.NoticeProbe = h.probe
	return NewInnerRun("innerrun", "myslug", *h.deps, h.poll, h.scratchDir, testGrace)
}

// call runs passes, one poll interval apart, until the child reads as running, checks intervals after the call began.
// It leaves the child halted again afterwards.
// A call after an earlier one begins with the pass that sees the child back in its halt;
// that pass ends on the change of state and counts as one of the checks.
func (h *restepHarness) call(checks int) {
	h.t.Helper()
	halted := h.status
	end := h.clock.sleepCalls + checks
	h.clock.onSleep = func(call int) {
		if call == end {
			h.status = shedengine.Status{State: shedengine.StateRunning}
			h.clock.bumpStatus()
		}
	}
	for first := true; ; first = false {
		outcome, ptr, err := h.producer().Call(context.Background())
		intoTheHalt := outcome == shedengine.Stuck && strings.HasSuffix(ptr.Path, "→ "+string(halted.State)+" at "+halted.CurrentProducer)
		switch {
		case err != nil:
			h.t.Fatalf("Call() error = %v", err)
		case outcome == shedengine.Stuck && h.status.State == shedengine.StateRunning:
			h.status = halted
			return
		case outcome == shedengine.Yield || (first && intoTheHalt):
		default:
			h.t.Fatalf("Call() = %v %+v; want a Yield, or the Stuck of the child leaving its halt", outcome, ptr)
		}
		h.clock.Sleep(context.Background(), h.poll)
	}
}

// marker is the binary re-step marker's content, empty when there is none.
func (h *restepHarness) marker() string {
	raw, err := os.ReadFile(binaryRestepFile(h.scratchDir, "innerrun"))
	if err != nil {
		return ""
	}
	return string(raw)
}

// TestInnerRun_BinaryChangeRestepsADriverlessGoChild asserts a halted child with no driver strand;
// no held lock, a clean tree and a changed build is re-stepped once per halt and build.
// The marker survives a restart, a newer build re-steps again, a refused spawn writes no marker and is retried,
// and every other condition spawns nothing.
// The check backs off from the notice probe up to the ceiling while nothing changes.
func TestInnerRun_BinaryChangeRestepsADriverlessGoChild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OnceAndSurvivesARestart", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)

		h.call(6)
		if h.spawns != 1 {
			t.Fatalf("spawns = %d; want 1 across the due checks of one episode", h.spawns)
		}
		if got, want := h.marker(), restepStopKey(h.status)+"\nbuild-1\n"; got != want {
			t.Errorf("marker = %q; want %q", got, want)
		}

		h.call(6)
		if h.spawns != 1 {
			t.Errorf("spawns = %d after a fresh producer over the same scratch directory; want still 1", h.spawns)
		}

		h.build = "build-2"
		h.call(6)
		if h.spawns != 2 {
			t.Errorf("spawns = %d after a newer build; want 2", h.spawns)
		}
	})

	t.Run("ARefusedSpawnWritesNoMarkerAndIsRetried", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)
		h.spawnErrs = []error{fmt.Errorf("%w: not parked", ErrChildNotParked)}

		h.call(2)
		if h.spawns != 1 || h.marker() != "" {
			t.Fatalf("after a refused spawn: spawns = %d, marker = %q; want 1 and none", h.spawns, h.marker())
		}
		h.call(6)
		if h.spawns != 2 || h.marker() == "" {
			t.Errorf("after the retry: spawns = %d, marker = %q; want 2 and a marker", h.spawns, h.marker())
		}
	})

	tests := []struct {
		name       string
		configure  func(h *restepHarness)
		wantSpawns int
	}{
		{name: "FailedChildQualifies", configure: func(h *restepHarness) { h.status.State = shedengine.StateFailed }, wantSpawns: 1},
		{name: "PausedChildDoesNot", configure: func(h *restepHarness) { h.status.State = shedengine.StatePaused }},
		{name: "DeadDriverStrandDoesNot", configure: func(h *restepHarness) { h.strand = ChildDriverDead }},
		{name: "LiveDriverStrandDoesNot", configure: func(h *restepHarness) { h.strand = ChildDriverLive }},
		{name: "HeldRunLockDoesNot", configure: func(h *restepHarness) { h.runLock = true }},
		{name: "HeldDriverLockDoesNot", configure: func(h *restepHarness) { h.driverLock = true }},
		{name: "DirtyTreeDoesNot", configure: func(h *restepHarness) { h.dirty = []string{"src/a.go"} }},
		{name: "NewUntrackedFileDoesNot", configure: func(h *restepHarness) { h.dirty = []string{"notes.txt"} }},
		{name: "UnchangedBuildDoesNot", configure: func(h *restepHarness) { h.changed = false }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			tt.configure(h)

			h.call(6)

			if h.spawns != tt.wantSpawns {
				t.Errorf("spawns = %d; want %d", h.spawns, tt.wantSpawns)
			}
		})
	}

	t.Run("TheCheckBacksOffFromTheProbeUpToTheCeiling", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)
		h.changed = false
		h.probe, h.poll = time.Minute, time.Minute

		h.call(62)

		want := []time.Duration{0, 1, 3, 7, 15, 31, 61}
		for i := range want {
			want[i] *= time.Minute
		}
		if !slices.Equal(h.buildReads, want) {
			t.Errorf("build reads at %v; want %v: the probe, then twice it, up to the ceiling", h.buildReads, want)
		}
	})
}

// TestInnerRun_BinaryChangeSkipsALandingHalt pins that a halt marked by the hand-back check is never re-stepped.
// Even on a changed build it writes no marker; an unmarked blocked halt still is re-stepped.
// One landing-halt row covers every kind, since the re-step reads only the check's answer.
func TestInnerRun_BinaryChangeSkipsALandingHalt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	handBack := func(status shedengine.Status) bool {
		return status.State == shedengine.StateBlocked && status.CurrentProducer == "Finalize" && strings.HasPrefix(status.Error, "landing stop: ")
	}
	tests := []struct {
		name       string
		producer   string
		wantSpawns int
	}{
		{name: "FinalizeLandingStopIsLeftToTheOrch", producer: "Finalize"},
		{name: "WebsterHaltIsReSteppedAsToday", producer: "Webster", wantSpawns: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			h.handBack = handBack
			h.status.CurrentProducer = tt.producer
			h.status.Error = "landing stop: the fixer spent every attempt of " + tt.producer + "; way forward: x"

			h.call(6)

			if h.spawns != tt.wantSpawns {
				t.Errorf("spawns = %d; want %d", h.spawns, tt.wantSpawns)
			}
			if (h.marker() != "") != (tt.wantSpawns > 0) {
				t.Errorf("marker = %q; want one only when the child was re-stepped", h.marker())
			}
		})
	}
}

// resumeStopError is the error a dead loop's stop writes when lym ended the loop for the run's next driver.
const resumeStopError = "shedverbs: step B interrupted (loop-ended-by-lym-for-resume); way forward: lym ended the loop for the run's next driver, which re-steps it; re-run lym shed step run-1 --until-stop only when no driver does"

// configureResumeStop makes the harness's child a failed resume stop on an unchanged build.
// Only the resume re-step then spawns.
func configureResumeStop(h *restepHarness) {
	h.status.State, h.status.Error, h.changed = shedengine.StateFailed, resumeStopError, false
	h.resumeStop = func(status shedengine.Status) bool { return status.Error == resumeStopError }
}

// TestInnerRun_ResumeStopRestepsAFailedChild asserts a failed resume stop is re-stepped once per stop.
// The re-step waits while a child lock is held, goes before the revive and holds across a restart.
// A refused spawn is retried with a doubling wait, up to the cap unless the driver has only not parked yet,
// and every other condition spawns nothing.
func TestInnerRun_ResumeStopRestepsAFailedChild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("OncePerStopAndAcrossARestart", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)
		configureResumeStop(h)
		// Unlike call, passes never show the child running.
		passes := func() {
			for range 6 {
				if outcome, ptr, err := h.producer().Call(context.Background()); err != nil || outcome != shedengine.Yield {
					t.Fatalf("pass = %v %+v %v; want a Yield", outcome, ptr, err)
				}
				h.clock.Sleep(context.Background(), h.poll)
			}
		}

		passes()
		if h.spawns != 1 {
			t.Fatalf("spawns = %d; want 1 across the passes over one stop", h.spawns)
		}
		// The next stop writes the status file again at the same state, row and history length.
		h.clock.bumpStatus()
		passes()
		if h.spawns != 2 {
			t.Errorf("spawns = %d after a second stop at the same halt; want 2", h.spawns)
		}
	})

	t.Run("ADeadDriverStrandIsReplacedBeforeAnyRevive", func(t *testing.T) {
		t.Parallel()
		h := newRestepHarness(t)
		configureResumeStop(h)
		h.strand = ChildDriverDead
		h.producer()
		revives := 0
		spawn := h.deps.Spawn
		h.deps.Spawn = func(ctx context.Context) error {
			h.strand = ChildDriverLive
			return spawn(ctx)
		}
		h.deps.ReviveStrands = func(context.Context) error {
			revives++
			h.strand = ChildDriverLive
			return nil
		}

		h.call(6)

		if h.spawns != 1 || revives != 0 {
			t.Errorf("spawns = %d, revives = %d; want 1 and 0", h.spawns, revives)
		}
	})

	refusals := []struct {
		name    string
		refusal error
		// wantAt is when the spawns happen, in seconds, at a probe of one second.
		wantAt []time.Duration
	}{
		{name: "AFailedSpawnIsRetriedUpToTheCap", refusal: errors.New("bootstrap failed"), wantAt: []time.Duration{0, 1, 3, 7, 15}},
		{name: "ADriverNotYetParkedIsRetriedPastTheCap", refusal: ErrChildNotParked, wantAt: []time.Duration{0, 1, 3, 7, 15, 31}},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			configureResumeStop(h)
			h.probe = time.Second
			for range resumeRestepAttemptCap + 1 {
				h.spawnErrs = append(h.spawnErrs, tt.refusal)
			}

			h.call(40)

			want := slices.Clone(tt.wantAt)
			for i := range want {
				want[i] *= time.Second
			}
			if !slices.Equal(h.spawnAt, want) {
				t.Errorf("spawns at %v; want %v", h.spawnAt, want)
			}
		})
	}

	tests := []struct {
		name       string
		configure  func(h *restepHarness)
		wantSpawns int
	}{
		{name: "UnwiredCheckDoesNot", configure: func(h *restepHarness) { h.resumeStop = nil }},
		{name: "AnotherFailureDoesNot", configure: func(h *restepHarness) {
			h.status.Error = "shedverbs: step B interrupted (loop-ended-by-lym); way forward: x"
		}},
		{name: "BlockedChildDoesNot", configure: func(h *restepHarness) { h.status.State = shedengine.StateBlocked }},
		{name: "LiveDriverStrandIsLeftToTheBootstrap", configure: func(h *restepHarness) { h.strand = ChildDriverLive }, wantSpawns: 1},
		{name: "HeldRunLockDoesNot", configure: func(h *restepHarness) { h.runLock = true }},
		{name: "HeldDriverLockDoesNot", configure: func(h *restepHarness) { h.driverLock = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			configureResumeStop(h)
			tt.configure(h)

			h.call(6)

			if h.spawns != tt.wantSpawns {
				t.Errorf("spawns = %d; want %d", h.spawns, tt.wantSpawns)
			}
		})
	}
}

// TestHaltQuiet_ReadsWhetherAHaltsPassHasWorkBeforeItsReStep runs passes over a blocked child with a new producer each.
// It then reads the record they leave as a reader outside the row does.
// A halt is quiet once a pass saw it, spent its revive and sent its notices.
// It stays quiet until its binary or resume re-step is due or a failed resume stop is written again.
// A revive spent by finding no driver strand stays spent only until a driver beat is written after that finding.
func TestHaltQuiet_ReadsWhetherAHaltsPassHasWorkBeforeItsReStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		strand   ChildDriverStrand
		handBack bool
		unsent   bool
		// refusedResume makes the child a failed resume stop whose re-step spawn is refused.
		refusedResume bool
		passes        int
		// after is how long after the last pass the record is read.
		after time.Duration
		// rewritten reads the record against a status file written again since the last pass.
		rewritten bool
		// read changes the child status the record is read against.
		read func(status *shedengine.Status)
		// beatAt, when non-zero, dates a driver beat this far from the wall clock at the read.
		beatAt time.Duration
		want   bool
	}{
		{name: "ASpentHaltBeforeItsReStepIsQuiet", passes: 1, want: true},
		{name: "AHaltWhoseReStepIsDueIsNot", passes: 1, after: 2 * time.Second},
		{name: "AHandBackHaltHasNoReStepToWaitFor", handBack: true, passes: 1, after: time.Hour, want: true},
		{name: "ALiveDriverStrandLeavesTheReviveUnspent", strand: ChildDriverLive, passes: 1},
		{name: "AnUnsentNoticeIsNot", unsent: true, passes: 1},
		{name: "AFailedReviveOwesItsDriverDeadNotice", strand: ChildDriverDead, passes: 1},
		{name: "AFailedReviveWithBothNoticesSentIsQuiet", strand: ChildDriverDead, passes: 2, want: true},
		{name: "ALongerHistoryIsANewHalt", passes: 1, read: func(s *shedengine.Status) { s.History = append(s.History, shedengine.HistoryEntry{}) }},
		{name: "AChildBackRunningIsNot", passes: 1, read: func(s *shedengine.Status) { s.State = shedengine.StateRunning }},
		{name: "ARefusedResumeReStepNotYetDueIsQuiet", handBack: true, refusedResume: true, passes: 1, want: true},
		{name: "ARefusedResumeReStepDueIsNot", handBack: true, refusedResume: true, passes: 1, after: 2 * time.Second},
		{name: "AResumeStopWrittenAgainIsNot", handBack: true, refusedResume: true, passes: 1, rewritten: true},
		{name: "ADriverBeatBeforeTheNoStrandFindingLeavesItQuiet", passes: 1, beatAt: -time.Hour, want: true},
		{name: "ADriverBeatAfterTheNoStrandFindingUnspendsTheRevive", passes: 1, beatAt: time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newRestepHarness(t)
			if tt.refusedResume {
				configureResumeStop(h)
				h.spawnErrs = []error{fmt.Errorf("%w: not parked", ErrChildNotParked)}
			}
			h.strand, h.changed = tt.strand, false
			if tt.handBack {
				h.handBack = func(shedengine.Status) bool { return true }
			}
			h.producer()
			h.deps.PairDir = func() (string, error) { return "/wt/task", nil }
			h.deps.Notify = func(context.Context, string) (bool, error) { return !tt.unsent, nil }
			for pass := range tt.passes {
				if pass > 0 {
					h.clock.Sleep(context.Background(), h.poll)
				}
				if outcome, ptr, err := h.producer().Call(context.Background()); err != nil || outcome != shedengine.Yield {
					t.Fatalf("pass %d = %v %+v %v; want a Yield", pass, outcome, ptr, err)
				}
			}
			child := h.status
			child.History = slices.Clone(h.status.History)
			if tt.read != nil {
				tt.read(&child)
			}

			if tt.rewritten {
				h.clock.bumpStatus()
			}
			info, err := os.Stat(h.clock.statusPath)
			if err != nil {
				t.Fatal(err)
			}
			beat := filepath.Join(t.TempDir(), "driver.beat")
			if tt.beatAt != 0 {
				// The revived marker carries the wall clock's time, so the beat is dated against it.
				if err := os.WriteFile(beat, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				at := time.Now().Add(tt.beatAt)
				if err := os.Chtimes(beat, at, at); err != nil {
					t.Fatal(err)
				}
			}

			got, err := HaltQuiet(h.scratchDir, "innerrun", child, info.ModTime(), beat, h.clock.Now().Add(tt.after))

			if err != nil || got != tt.want {
				t.Errorf("HaltQuiet() = %v, %v; want %v, nil", got, err, tt.want)
			}
		})
	}
}
