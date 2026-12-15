// wait_test.go covers Run.Wait's poll loop against fakeReed/fakeEngine and a fake clock.
// Its cases cover every outcome classification and KeepPane skipping cleanup.
// They also cover the startup probe's trust-dismiss and fast-fail-on-timeout paths.
// They cover multi-Stop offset tracking and events-offset resilience across a partial line.
// They cover finalize's fork-audit attach, which runs only for a fork-mode spec's done classification.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"gopkg.in/yaml.v3"
)

// fakeClock is a virtual clock: Sleep instantly advances Now() by d instead of blocking.
// It lets Wait's poll loop run an arbitrarily long scripted sequence at zero real wall-clock cost.
// It is also an AwakeClock:
// Sleep advances the awake reading with wall time, and asleep advances wall time alone, as a machine sleep does.
type fakeClock struct {
	mu    sync.Mutex
	now   time.Time
	awake time.Duration
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{now: start}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Awake() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.awake
}

func (c *fakeClock) Sleep(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.awake += d
	c.mu.Unlock()
}

// asleep moves wall time forward by d without moving the awake reading.
func (c *fakeClock) asleep(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

var _ AwakeClock = (*fakeClock)(nil)

// scriptedClock wraps a fakeClock and runs onSleep once, after its first Sleep call.
// onSleep lets a test mutate on-disk fixtures, such as completing a partial events.jsonl line, between two poll ticks.
type scriptedClock struct {
	*fakeClock
	onSleep func()
	fired   bool
}

func (c *scriptedClock) Sleep(d time.Duration) {
	c.fakeClock.Sleep(d)
	if !c.fired && c.onSleep != nil {
		c.fired = true
		c.onSleep()
	}
}

var _ Clock = (*scriptedClock)(nil)

// TestPollInterval_FloorsNonPositive pins the busy-spin guard for a shuttle.poll_interval_ms below one second.
// Zero and negative values are floored to one second too, so Wait never ticks with a short sleep.
//
//testtiming:keep pins the busy-spin guard: a shuttle.poll_interval_ms below one second is floored to one second, which no Wait test measures
func TestPollInterval_FloorsNonPositive(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		intervalMS int
		want       time.Duration
	}{
		{"zero_floored", 0, pollFloor},
		{"negative_floored", -100, pollFloor},
		{"sub_second_floored", 250, pollFloor},
		{"floor_passthrough", 1000, time.Second},
		{"above_floor_passthrough", 2500, 2500 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pollInterval(Config{PollIntervalMS: tt.intervalMS})
			if got != tt.want {
				t.Errorf("pollInterval({PollIntervalMS: %d}) = %v; want %v", tt.intervalMS, got, tt.want)
			}
		})
	}
}

// TestRun_Wait_MechanismFailure_KeepsRunIdentity pins that a Wait which reaches no classification
// still hands its caller the run's identity.
// A mechanism failure is when the handles matter most: finalize never ran, so the run directory is still on disk,
// and the strand may still be registered.
// A wholly zero Result would leave the caller unable to diagnose, resume, or tear down what it started.
func TestRun_Wait_MechanismFailure_KeepsRunIdentity(t *testing.T) {
	tiergate.Require(t, 0)
	// A permanently failing reed.Status makes Wait give up after maxStatusRetries consecutive failures.
	// A torn-down session answers every Status the same way.
	reed := &fakeReed{StatusErr: errors.New(`no reed session; run "lym reed up"`)}
	fx := newFixture(t, reed, &fakeEngine{}, withConfig(fastConfig))
	runDir := t.TempDir()
	fc := newFakeClock(time.Now())
	run := fx.newRun(Spec{OutputFiles: []string{filepath.Join(runDir, "out.md")}, Timeout: time.Minute},
		withRunDir(runDir),
		withRunState(RunState{StrandGUID: "strand-1", SessionID: "session-1", EventsPath: filepath.Join(runDir, "events.jsonl")}),
		withRunClock(fc, fc.Now().Add(time.Minute)))

	result, err := run.Wait()
	if err == nil {
		t.Fatal("Wait() = nil error, want the consecutive-status-failure mechanism error")
	}
	if result.Outcome != "" {
		t.Errorf("Outcome = %q; want empty — a mechanism failure reached no classification", result.Outcome)
	}
	if result.StrandGUID != "strand-1" {
		t.Errorf("StrandGUID = %q; want %q, so the caller can still reach the strand", result.StrandGUID, "strand-1")
	}
	if result.SessionID != "session-1" {
		t.Errorf("SessionID = %q; want %q, so the caller can still resume the session", result.SessionID, "session-1")
	}
	if result.RunDir != runDir {
		t.Errorf("RunDir = %q; want %q, so the caller can still diagnose and clean up the run dir", result.RunDir, runDir)
	}
}

// heldTestTimeout is the short run deadline a held-run test lets expire, in virtual time.
const heldTestTimeout = 10 * time.Second

// cleanupExpectation says what a Wait that finalized must have done to the strand and run dir.
type cleanupExpectation int

const (
	// cleanupUnchecked leaves the strand and run dir unasserted.
	cleanupUnchecked cleanupExpectation = iota
	// cleanupPerformed expects the strand removed (non-recursively) and the run dir gone.
	cleanupPerformed
	// cleanupSkipped expects the strand kept and the run dir kept for diagnosis.
	cleanupSkipped
	// cleanupDiedCaptureKept expects the strand removed, the run dir kept, and the capture in died-capture.txt.
	cleanupDiedCaptureKept
)

// TestRun_Wait_Classification drives Run.Wait over each pane, events and file state that decides an outcome.
// It also checks what each state leaves behind.
//
// The file contract outranks every negative liveness answer:
// an agent that wrote every output file finished its work, whatever reed still tracks.
// That holds for an untracked strand, a dead pane, or a cleared pane binding.
// It also holds past the retry cap of a failing reed.Status or of an unparseable events file.
// The same contract wins over a live ask.
//
// Reed clears the pane bindings of a state file whose pane generation is not the current session incarnation,
// so the strand reports an empty PaneID.
// For an ordinary strand that is a mechanism failure, not a dead pane.
// An anchor:hidden strand never has a pane, so its empty PaneID is normal and its run is classified died.
//
// A mechanism failure must keep the run's identity.
// The agent may still be live, so the caller needs the handles to reach it.
// Finalize also logs the teardown through internal/logger.
// The Info+ trace file therefore records every shuttle run's end as well as its start.
//
//testtiming:keep pins the outcome, hold log and cleanup of every pane, events and file state Wait classifies, of which the held-run test reaches only a few
func TestRun_Wait_Classification(t *testing.T) {
	tiergate.Require(t, 0)
	liveStrands := []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}}
	deadPane := []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%0", Live: false}}}}
	clearedBinding := []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "", Live: false}}}}
	ready := []StartupState{StartupReady}

	tests := []struct {
		name           string
		cfg            Config
		timeout        time.Duration
		status         []reedengine.StatusResult
		statusErr      error
		startup        []StartupState
		parseEventsErr error
		// events is the events file's seed; empty leaves it uncreated.
		events      string
		output      bool
		keepPane    bool
		capture     string
		anchor      render.Anchor
		wantOutcome Outcome
		// wantErr is the error Wait must wrap; wantErrIn is a fragment it must name.
		// wantIdentity says whether the Result still carries the run's identity.
		wantErr      error
		wantErrIn    string
		wantIdentity bool
		wantCleanup  cleanupExpectation
		wantLogged   []string
		// death, when set, runs the wait over a session-signal engine.
		// Its registry reading starts at death.liveness and changes as the wait sleeps between ticks.
		// apiErrorLine is the turn-end line that engine reads as an API error.
		death        *deathScript
		apiErrorLine string
		// wantDeathCause and wantAPIError are the Result's stall report; empty means the run reports none.
		wantDeathCause string
		wantAPIError   string
		// tented says the record reads the session inside tenter.
		// loginFile, when set, is the login file the engine names for the run's account.
		tented    bool
		loginFile string
	}{
		{
			name: "a session that stalled on an API error and then died reports the stall", status: liveStrands, startup: ready,
			events: "START\nSTOP:what now?\n", apiErrorLine: "STOP:what now?",
			death:       &deathScript{liveness: LivenessAlive, steps: []deathStep{{liveness: LivenessDead}}},
			wantOutcome: OutcomeDied, wantCleanup: cleanupSkipped,
			wantDeathCause: "api-error", wantAPIError: "overloaded",
		},
		{
			name: "a process-ending session end past the first tick with the registry unproven ends the run died", status: liveStrands, startup: ready,
			death:       &deathScript{steps: []deathStep{{appendLine: "SESSIONEND:other"}}},
			wantOutcome: OutcomeDied, wantCleanup: cleanupSkipped,
		},
		{
			name: "the session end of /exit ends the run died", status: liveStrands, startup: ready,
			death:       &deathScript{steps: []deathStep{{appendLine: "SESSIONEND:prompt_input_exit"}}},
			wantOutcome: OutcomeDied, wantCleanup: cleanupSkipped,
		},
		{
			name: "a session read alive whose entry then reads dead ends the run died", status: liveStrands, startup: ready,
			death:       &deathScript{liveness: LivenessAlive, steps: []deathStep{{liveness: LivenessDead}}},
			wantOutcome: OutcomeDied, wantCleanup: cleanupSkipped,
		},
		{
			name: "a process-ending session end with every output file present ends the run done", status: liveStrands, startup: ready, output: true,
			death:       &deathScript{steps: []deathStep{{appendLine: "SESSIONEND:other"}}},
			wantOutcome: OutcomeDone,
		},
		{
			name: "a session read alive whose entry then reads dead with every output file present ends the run done", status: liveStrands, startup: ready, output: true,
			death:       &deathScript{liveness: LivenessAlive, steps: []deathStep{{liveness: LivenessDead}}},
			wantOutcome: OutcomeDone,
		},
		{
			name: "an unproven liveness ends nothing", status: liveStrands, startup: ready, timeout: heldTestTimeout,
			death:       &deathScript{},
			wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
		},
		{
			name: "a session end that does not end the process ends nothing", status: liveStrands, startup: ready, timeout: heldTestTimeout,
			death:       &deathScript{steps: []deathStep{{appendLine: "SESSIONEND:clear"}}},
			wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
		},
		{
			name: "a process-ending session end beside an alive registry reading ends nothing", status: liveStrands, startup: ready, timeout: heldTestTimeout,
			death:       &deathScript{liveness: LivenessAlive, steps: []deathStep{{appendLine: "SESSIONEND:other"}}},
			wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
		},
		{
			name: "a crashed launch's dead entry before a resumed launch reads alive ends nothing", status: liveStrands, startup: ready, timeout: heldTestTimeout,
			death:       &deathScript{liveness: LivenessDead, steps: []deathStep{{liveness: LivenessAlive}}},
			wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
		},
		{
			// The earlier launch's session end is the newest signal, but it lies before the first tick's size.
			// Neither an unproven registry before the resumed process registers nor one after it reads alive ends the run.
			name: "an earlier launch's process-ending session end ends nothing, before or after the resumed process reads alive", status: liveStrands, startup: ready, timeout: heldTestTimeout,
			events:      "SESSIONEND:other\n",
			death:       &deathScript{steps: []deathStep{{liveness: LivenessAlive}, {liveness: LivenessUnproven}}},
			wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
		},
		{
			name: "done cleans up", status: liveStrands, startup: ready, events: "STOP:done\n", output: true,
			wantOutcome: OutcomeDone, wantCleanup: cleanupPerformed,
			wantLogged: []string{"shuttle: run finished", "outcome=done", "strand-1", "cleanedUp=true"},
		},
		{
			name: "done with KeepPane skips cleanup", status: liveStrands, startup: ready, events: "STOP:done\n", output: true, keepPane: true,
			wantOutcome: OutcomeDone, wantCleanup: cleanupSkipped,
			wantLogged: []string{"shuttle: run finished", "outcome=done", "strand-1", "cleanedUp=false"},
		},
		{
			// A Stop with output files missing never ends the run.
			// It is held and logged with its message, and the run ends only at its unchanged deadline.
			name: "a stop with output missing is held to the deadline", status: liveStrands, startup: ready, events: "STOP:need operator input\n",
			timeout: heldTestTimeout, wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
			wantLogged: []string{"turn end held", "need operator input"},
		},
		{
			// An EventAsk with no output files present is held like the turn-end case.
			// It shows that the one pollEventsTick branch also covers the live-ask signal ParseEvents emits.
			name: "a live ask with output missing is held to the deadline", status: liveStrands, startup: ready, events: "ASK:which approach?\n",
			timeout: heldTestTimeout, wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
			wantLogged: []string{"turn end held", "which approach?"},
		},
		{
			// An EventAsk never overrides an already-satisfied file contract.
			name: "live ask with output files already present is done first", status: liveStrands, startup: ready, events: "ASK:which approach?\n", output: true,
			wantOutcome: OutcomeDone,
		},
		{name: "dead pane is died and keeps the strand", status: deadPane, wantOutcome: OutcomeDied, wantCleanup: cleanupSkipped},
		{
			name:   "a died own-window run keeps its capture and loses its strand",
			status: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%0", OwnWindow: true, Present: true}}}}, startup: ready, capture: "last screen",
			wantOutcome: OutcomeDied, wantCleanup: cleanupDiedCaptureKept,
		},
		{
			// The pane wraps tenter's line mid-word.
			name: "a tented session tenter ended over its login replaced from outside reports that cause", status: deadPane,
			tented: true, loginFile: "/home/u/.claude-account2/.credentials.json",
			capture: "lym tenter: a process outside the start replaced, removed or renamed /home/u/.claude-acco\n" +
				"unt2/.credentials.json, a read-only path or pin, so its mount no longer holds; the start is ended; check the entry\n",
			wantOutcome: OutcomeDied, wantCleanup: cleanupSkipped, wantDeathCause: "login-replaced",
		},
		{
			name: "a tented session tenter ended over another read-only path reports no cause", status: deadPane,
			tented: true, loginFile: "/home/u/.claude-account2/.credentials.json",
			capture:     "lym tenter: a process outside the start replaced, removed or renamed /work/.git/config, a read-only path or pin, so its mount no longer holds; the start is ended\n",
			wantOutcome: OutcomeDied, wantCleanup: cleanupSkipped,
		},
		{
			name:   "a timed-out own-window run keeps its strand",
			status: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%0", OwnWindow: true, Present: true, Live: true}}}}, startup: ready, timeout: heldTestTimeout,
			wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
		},
		{
			name:        "strand absent from reed's table is a mechanism failure, not died",
			status:      []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "someone-elses-strand", Live: true}}}},
			wantOutcome: "", wantErr: errStrandNotTracked, wantErrIn: "strand-1", wantIdentity: true, wantCleanup: cleanupSkipped,
		},
		{
			// An agent that wrote every output file finished its work, even if it was then untracked.
			// A caller must not be told to diagnose a run that succeeded.
			name: "untracked strand with output files is still done", status: []reedengine.StatusResult{{Strands: nil}}, output: true,
			wantOutcome: OutcomeDone,
		},
		{
			// The pane died but every output file already exists on disk.
			// The agent must have written its result, then been killed or exited, before its Stop hook appended a turn-end line.
			// A caller must not respawn work that is already complete.
			// A done outcome without KeepPane still runs the normal cleanup path.
			name: "dead pane with output files is done", status: deadPane, output: true,
			wantOutcome: OutcomeDone, wantCleanup: cleanupPerformed,
		},
		{
			name: "cleared pane binding under an ordinary run is a mechanism failure", status: clearedBinding, anchor: render.AnchorOwnWindow,
			wantOutcome: "", wantErr: errStrandPaneBindingCleared, wantIdentity: true, wantCleanup: cleanupSkipped,
		},
		{
			name: "hidden strand never had a pane and is still died", status: clearedBinding, anchor: render.AnchorHidden,
			wantOutcome: OutcomeDied, wantCleanup: cleanupSkipped,
		},
		{
			// The output files are the run's return value.
			name: "cleared pane binding with output files is still done", status: clearedBinding, anchor: render.AnchorOwnWindow, output: true,
			wantOutcome: OutcomeDone,
		},
		{
			// reed.Status errors on every call.
			// That is the shape a crash-corrupted or truncated reed.json, or a torn-down session, produces.
			// The run reaches maxStatusRetries consecutive liveness failures.
			// Every declared output file is on disk, so the run finishes done.
			// events.jsonl is never created, so the only path to done is the mechanism-failure cap's file-contract check.
			name:      "status failure cap with output files is done",
			statusErr: errors.New(`reed state file is unreadable: unmarshal state: unexpected end of JSON input`), output: true,
			wantOutcome: OutcomeDone,
		},
		{
			// ParseEvents fails on every call, so the run reaches maxEventsReadRetries consecutive
			// parse failures.
			// Every declared output file is on disk, so the run finishes done.
			// LivenessEveryNPolls is high, so the events cap fires, not a liveness tick.
			name: "events unreadable cap with output files is done", cfg: sparseProbeConfig, status: boundLivePane(), events: "garbage that never parses\n", output: true,
			parseEventsErr: errors.New("parse events: malformed"), wantOutcome: OutcomeDone,
		},
		{
			name: "timeout keeps the strand", cfg: Config{PollIntervalMS: 1000, LivenessEveryNPolls: 1, StartupTimeoutS: 30}, timeout: time.Second,
			status: liveStrands, startup: ready, wantOutcome: OutcomeTimeout, wantCleanup: cleanupSkipped,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			eventsPath := filepath.Join(runDir, "events.jsonl")
			outputFile := filepath.Join(runDir, "out.md")
			if tt.events != "" {
				if err := os.WriteFile(eventsPath, []byte(tt.events), 0o644); err != nil {
					t.Fatalf("seed events: %v", err)
				}
			}
			if tt.output {
				touchOutputFile(t, outputFile)
			}
			cfg := tt.cfg
			if reflect.DeepEqual(cfg, Config{}) {
				cfg = fastConfig
			}
			timeout := tt.timeout
			if timeout == 0 {
				timeout = time.Minute
			}

			reed := &fakeReed{StatusQueue: tt.status, StatusErr: tt.statusErr}
			if tt.capture != "" {
				reed.CaptureQueue = []string{tt.capture}
			}
			var engine Engine = &fakeEngine{StartupScript: tt.startup, ParseEventsErr: tt.parseEventsErr}
			if tt.loginFile != "" {
				engine = loginFileEngine{fakeEngine: engine.(*fakeEngine), loginFile: tt.loginFile}
			}
			fc := newFakeClock(time.Now())
			var runClock Clock = fc
			if tt.death != nil {
				sessionEngine := &sessionFakeEngine{liveness: tt.death.liveness, apiErrorLine: tt.apiErrorLine}
				sessionEngine.StartupScript = tt.startup
				engine = sessionEngine
				runClock = &multiStepClock{fakeClock: fc, steps: tt.death.stepsOn(t, sessionEngine, eventsPath)}
			}
			fx := newFixture(t, reed, engine, withConfig(cfg))
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: timeout, KeepPane: tt.keepPane, Display: render.Display{Anchor: tt.anchor}},
				withRunDir(runDir),
				withRunState(RunState{StrandGUID: "strand-1", SessionID: "session-1", EventsPath: eventsPath, Tented: tt.tented}),
				withRunClock(runClock, fc.Now().Add(timeout)))

			buf := logcapture.CaptureVerbose(t)
			result, err := run.Wait()
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("Wait() = (%+v, nil); want an error wrapping %v", result, tt.wantErr)
				}
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("Wait() error = %v; want one wrapping %v", err, tt.wantErr)
				}
				if tt.wantErrIn != "" && !strings.Contains(err.Error(), tt.wantErrIn) {
					t.Errorf("Wait() error = %v; want it to name %q so the operator can find the pane", err, tt.wantErrIn)
				}
			} else if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if tt.wantIdentity && (result.StrandGUID != "strand-1" || result.SessionID != "session-1" || result.RunDir != runDir) {
				t.Errorf("Wait() result = %+v; want the run's identity preserved (guid strand-1, session session-1, runDir %s)", result, runDir)
			}
			if result.Outcome != tt.wantOutcome {
				t.Errorf("Outcome = %q; want %q", result.Outcome, tt.wantOutcome)
			}
			if result.DeathCause != tt.wantDeathCause || result.APIError != tt.wantAPIError {
				t.Errorf("DeathCause, APIError = %q, %q; want %q, %q", result.DeathCause, result.APIError, tt.wantDeathCause, tt.wantAPIError)
			}

			// A row that wants an error fails before finalize, so only a finalized run is stamped.
			if tt.wantErr == nil {
				stamp, statErr := os.Stat(filepath.Join(filepath.Dir(runDir), runEndStampFileName))
				if statErr != nil {
					t.Errorf("run-end stamp: %v; want every finalize to stamp", statErr)
				} else if stamp.ModTime().Before(result.EndedAt.Add(-time.Second)) {
					t.Errorf("run-end stamp modified %v; want it at or after the run's end %v", stamp.ModTime(), result.EndedAt)
				}
			}

			switch tt.wantCleanup {
			case cleanupPerformed:
				foundRemove := false
				for _, c := range reed.RemoveStrandCalls {
					if c.GUID == "strand-1" && !c.Recursive {
						foundRemove = true
					}
				}
				if !foundRemove {
					t.Errorf("RemoveStrand(strand-1, false) not recorded, calls = %+v", reed.RemoveStrandCalls)
				}
				if _, err := os.Stat(runDir); !os.IsNotExist(err) {
					t.Errorf("run dir still exists after cleanup, stat err = %v", err)
				}
				if ended, err := ReadNewestRunEnd(Config{RunDir: filepath.Dir(runDir)}, ""); err != nil || ended.Before(result.EndedAt.Add(-time.Second)) {
					t.Errorf("ReadNewestRunEnd() after cleanup = %v, %v; want the run-end stamp at or after the run's end %v", ended, err, result.EndedAt)
				}
			case cleanupDiedCaptureKept:
				if len(reed.RemoveStrandCalls) != 1 || reed.RemoveStrandCalls[0].GUID != "strand-1" || reed.RemoveStrandCalls[0].Recursive {
					t.Errorf("RemoveStrand calls = %+v; want the one removal of strand-1 (non-recursive)", reed.RemoveStrandCalls)
				}
				kept, err := os.ReadFile(filepath.Join(runDir, diedCaptureFileName))
				if err != nil {
					t.Fatalf("read %s: %v; want the run dir kept with the capture", diedCaptureFileName, err)
				}
				if string(kept) != tt.capture {
					t.Errorf("%s = %q; want %q", diedCaptureFileName, kept, tt.capture)
				}
			case cleanupSkipped:
				if len(reed.RemoveStrandCalls) != 0 {
					t.Errorf("RemoveStrand calls = %+v; want none — this exit keeps the strand", reed.RemoveStrandCalls)
				}
				if _, err := os.Stat(runDir); err != nil {
					t.Errorf("run dir removed: %v; want it kept for diagnosis", err)
				}
			}
			logged := buf.String()
			for _, want := range tt.wantLogged {
				if !strings.Contains(logged, want) {
					t.Errorf("teardown log = %q; want it to contain %q", logged, want)
				}
			}
		})
	}
}

// deathScript scripts the registry's liveness reading and the events file across the ticks of one wait.
// liveness is the reading from the first tick, and steps[i] is applied when the wait sleeps after tick i+1.
type deathScript struct {
	liveness Liveness
	steps    []deathStep
}

// deathStep is one change between two ticks: a new liveness reading, a line appended to the events file, or both.
type deathStep struct {
	liveness   Liveness
	appendLine string
}

// stepsOn returns the clock steps that apply the script's steps to engine and the events file at eventsPath.
func (d *deathScript) stepsOn(t *testing.T, engine *sessionFakeEngine, eventsPath string) []func() {
	var steps []func()
	for _, step := range d.steps {
		steps = append(steps, func() {
			if step.appendLine == "" {
				engine.liveness = step.liveness
				return
			}
			file, err := os.OpenFile(eventsPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
			if err != nil {
				t.Errorf("open events: %v", err)
				return
			}
			defer file.Close()
			if _, err := file.WriteString(step.appendLine + "\n"); err != nil {
				t.Errorf("append events: %v", err)
			}
		})
	}
	return steps
}

// boundLivePane is a reed Status answer for strand-1 with a bound pane that is live.
func boundLivePane() []reedengine.StatusResult {
	return []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%0", Live: true}}}}
}

// multiStepClock wraps a fakeClock and runs the next entry of steps once per Sleep call, in order.
// It serves tests that mutate on-disk fixtures between several ticks, not just between two.
// Once steps is exhausted, further Sleep calls run no step.
type multiStepClock struct {
	*fakeClock
	steps []func()
	next  int
}

func (c *multiStepClock) Sleep(d time.Duration) {
	c.fakeClock.Sleep(d)
	if c.next < len(c.steps) {
		step := c.steps[c.next]
		c.next++
		step()
	}
}

var _ Clock = (*multiStepClock)(nil)

// skillLoadEvents is an events file holding one skill-load turn, and skillLoadOffset the prompt offset past it.
const (
	skillLoadEvents       = "START\nSTOP:loaded\n"
	skillLoadOffset int64 = int64(len(skillLoadEvents))
)

// sessionEngine returns a builder of a sessionFakeEngine whose liveness probe answers liveness.
func sessionEngine(liveness Liveness) func() Engine {
	return func() Engine {
		return &sessionFakeEngine{waitingEngine: waitingEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}}, liveness: liveness}
	}
}

// TestRun_Wait_HeldTurnEnd drives Run.Wait over turn ends that leave the output files missing:
// each is held and polling continues, so the run ends only through done, died or timeout.
// A later Stop with every output file finalizes done, also through a gate.
// A held run finalizes died on a dead pane, and done when its outputs appear as the pane dies.
// It finalizes timeout at its unchanged deadline.
func TestRun_Wait_HeldTurnEnd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	passingGate := GateSpec{{Gate: func() (GateResult, error) { return GateResult{Passed: true}, nil }, Attempts: 1}}
	live := []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}}
	dead := []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%0", Live: false}}}}

	// agentActions are what a held run's agent does between two ticks.
	type agentActions struct {
		writeOutput func()
		appendLine  func(line string)
	}
	tests := []struct {
		name   string
		events string
		status []reedengine.StatusResult
		gate   GateSpec
		// script returns the actions run once per Sleep, in order.
		script      func(a agentActions) []func()
		timeout     time.Duration
		wantOutcome Outcome
		wantGate    bool
		// engine builds the run's engine, a fakeEngine when nil.
		engine func() Engine
		// promptOffset is the run's persisted PromptOffset and readOffset the byte offset it starts reading from.
		promptOffset, readOffset int64
		// wantHeld is, per script step, whether the held marker is on show when the step runs;
		// nil means every step shows a hold, each stamped later than the one before.
		wantHeld []bool
	}{
		{
			name: "a stop with output missing keeps polling until a later stop with outputs", events: "STOP:need operator input\n", status: live,
			script: func(a agentActions) []func() {
				return []func(){func() { a.writeOutput(); a.appendLine("STOP:done") }}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
		},
		{
			name: "several held stops in a row then done", events: "STOP:question batch one\n", status: live,
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("STOP:question batch two") },
					func() { a.appendLine("ASK:question batch three") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
		},
		{
			name: "a held run through a gate finalizes done on the later stop", events: "STOP:need operator input\n", status: live, gate: passingGate,
			script: func(a agentActions) []func() {
				return []func(){func() { a.writeOutput(); a.appendLine("STOP:done") }}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone, wantGate: true,
		},
		{
			name: "a held run on a dead pane is died", events: "STOP:need operator input\n", status: dead,
			timeout:     time.Minute,
			wantOutcome: OutcomeDied,
		},
		{
			name: "a held run whose outputs appear as the pane dies is done", events: "STOP:need operator input\n", status: slices.Concat(live, dead),
			script:      func(a agentActions) []func() { return []func(){a.writeOutput} },
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
		},
		{
			name: "a held run times out at its unchanged deadline", events: "STOP:need operator input\n", status: live,
			timeout:     heldTestTimeout,
			wantOutcome: OutcomeTimeout,
		},
		{
			name: "a stray stop before the prompt's turn start holds nothing, and the turn start read alone lifts the guard", events: skillLoadEvents, status: live,
			engine: sessionEngine(LivenessAlive), promptOffset: skillLoadOffset, readOffset: skillLoadOffset,
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("STOP:stray") },
					func() { a.appendLine("START") },
					func() { a.appendLine("STOP:question") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{false, false, false, true},
		},
		{
			name: "a turn start and a stop read in one batch hold at once", events: skillLoadEvents, status: live,
			engine: sessionEngine(LivenessAlive), promptOffset: skillLoadOffset, readOffset: skillLoadOffset,
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("START"); a.appendLine("STOP:question") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{false, true},
		},
		{
			name: "a run attached past the prompt's turn start holds its first stop", events: skillLoadEvents + "START\n", status: live,
			engine: sessionEngine(LivenessAlive), promptOffset: skillLoadOffset, readOffset: skillLoadOffset + int64(len("START\n")),
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("STOP:question") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{false, true},
		},
		{
			name: "unproven liveness leaves the shadow's facts incomplete and changes no hold", events: skillLoadEvents, status: live,
			engine: sessionEngine(LivenessUnproven), promptOffset: skillLoadOffset, readOffset: skillLoadOffset,
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("STOP:stray") },
					func() { a.appendLine("START") },
					func() { a.appendLine("STOP:question") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{false, false, false, true},
		},
		{
			name: "an engine without the session capability holds the first stop whatever the prompt offset", events: skillLoadEvents, status: live,
			promptOffset: skillLoadOffset, readOffset: skillLoadOffset,
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("STOP:question") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{false, true},
		},
		{
			name: "a turn start read alone ends the hold and shows no new one", events: "STOP:question\n", status: live,
			engine: sessionEngine(LivenessAlive),
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("START") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{true, false},
		},
		{
			name: "a stop and the turn start past it read in one batch show no hold", events: "START\n", status: live,
			engine: sessionEngine(LivenessAlive),
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("STOP:question"); a.appendLine("START") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{false, false},
		},
		{
			name: "a turn start before a new stop in one batch leaves the new hold on show", events: "STOP:question\n", status: live,
			engine: sessionEngine(LivenessAlive),
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("START"); a.appendLine("STOP:question again") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{true, true},
		},
		{
			name: "a zero prompt offset holds the first stop", events: skillLoadEvents, status: live,
			engine: sessionEngine(LivenessAlive), readOffset: skillLoadOffset,
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("STOP:question") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{false, true},
		},
		{
			name: "no turn start before the prompt offset leaves the guard off", events: "STOP:loaded\n", status: live,
			engine: sessionEngine(LivenessAlive), promptOffset: int64(len("STOP:loaded\n")), readOffset: int64(len("STOP:loaded\n")),
			script: func(a agentActions) []func() {
				return []func(){
					func() { a.appendLine("STOP:question") },
					func() { a.writeOutput(); a.appendLine("STOP:done") },
				}
			},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
			wantHeld:    []bool{false, true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			eventsPath := filepath.Join(runDir, "events.jsonl")
			outputFile := filepath.Join(runDir, "out.md")
			if err := os.WriteFile(eventsPath, []byte(tt.events), 0o644); err != nil {
				t.Fatalf("seed events: %v", err)
			}

			reed := &fakeReed{StatusQueue: tt.status}
			var engine Engine = &fakeEngine{StartupScript: []StartupState{StartupReady}}
			if tt.engine != nil {
				engine = tt.engine()
			}
			fx := newFixture(t, reed, engine, withConfig(fastConfig))
			fc := newFakeClock(time.Now())
			var clk Clock = fc
			// holds is the wait marker on disk at each step, where the agent acts between two ticks.
			var holds []WaitMarker
			if tt.script != nil {
				actions := tt.script(agentActions{
					writeOutput: func() { touchOutputFile(t, outputFile) },
					appendLine:  func(line string) { appendEventsLine(t, eventsPath, line) },
				})
				for i, action := range actions {
					actions[i] = func() {
						var marker WaitMarker
						if data, err := os.ReadFile(filepath.Join(runDir, waitMarkerFileName)); err == nil {
							if err := yaml.Unmarshal(data, &marker); err != nil {
								t.Errorf("decode wait marker: %v", err)
							}
						}
						holds = append(holds, marker)
						action()
					}
				}
				clk = &multiStepClock{fakeClock: fc, steps: actions}
			}
			firstTick := clk.Now()
			opts := []runOpt{
				withRunDir(runDir),
				withRunState(RunState{StrandGUID: "strand-1", EventsPath: eventsPath, PromptOffset: tt.promptOffset}),
				withRunOffset(tt.readOffset),
				withRunClock(clk, clk.Now().Add(tt.timeout)),
			}
			if tt.gate != nil {
				opts = append(opts, withRunGate(tt.gate))
			}
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: tt.timeout}, opts...)

			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != tt.wantOutcome {
				t.Errorf("Outcome = %q, want %q", result.Outcome, tt.wantOutcome)
			}
			if (result.Gate != nil) != tt.wantGate {
				t.Errorf("Gate = %+v, want gate report = %v", result.Gate, tt.wantGate)
			}

			// A held turn end shows the held wait stamped with the hold's time.
			// Each later hold replaces it with the next, and a return that is not a hold leaves no mark or marker file behind.
			if tt.wantHeld != nil && len(holds) != len(tt.wantHeld) {
				t.Fatalf("script steps run = %d; want %d", len(holds), len(tt.wantHeld))
			}
			for i, hold := range holds {
				if tt.wantHeld != nil {
					if hold.Held() != tt.wantHeld[i] {
						t.Errorf("wait marker at step %d = %+v; want held = %v", i, hold, tt.wantHeld[i])
					}
					continue
				}
				if !hold.Held() {
					t.Errorf("wait marker at step %d = %+v; want the held label", i, hold)
				}
				if i == 0 && !hold.Started.Equal(firstTick) {
					t.Errorf("first hold started %v; want the first tick's time %v", hold.Started, firstTick)
				}
				if i > 0 && !hold.Started.After(holds[i-1].Started) {
					t.Errorf("hold %d started %v; want after the previous hold's %v, since a new event clears the old one", i, hold.Started, holds[i-1].Started)
				}
			}
			var labels []string
			for _, call := range reed.WaitMarkCalls {
				labels = append(labels, call.Label)
			}
			if wantShown := tt.wantHeld == nil || slices.Contains(tt.wantHeld, true); wantShown {
				if !slices.Contains(labels, heldWaitLabel) || labels[len(labels)-1] != "" {
					t.Errorf("pane mark labels = %q; want the held label set and the mark cleared last", labels)
				}
			} else if slices.Contains(labels, heldWaitLabel) {
				t.Errorf("pane mark labels = %q; want the held label never set", labels)
			}
			if _, err := os.Stat(filepath.Join(runDir, waitMarkerFileName)); !os.IsNotExist(err) {
				t.Errorf("wait marker file after Wait: stat error = %v; want it removed", err)
			}
		})
	}
}

// wantLogLines is the exact number of captured log lines at level that contain text.
type wantLogLines struct {
	level, text string
	count       int
}

// TestRun_Wait_StartupWindow drives Wait over a live pane that never reaches StartupReady, with the
// run deadline (10 minutes) an order of magnitude beyond the startup deadline (1 second).
// A run that classifies OutcomeDied or OutcomeDone within a minute of virtual time proves the window bound the path;
// OutcomeTimeout would mean the run deadline did.
//
// The startup deadline bounds every way a run can sit in the startup window:
// a trust prompt whose dismissal never takes, a pane that fails every capture, and a pane that stays booting.
// A run whose persisted RunState.Started is false still runs the startup probe,
// and it classifies OutcomeDied at the window's end, whatever an attach's own reed reads said of its pane's liveness.
// That state is left by a driver killed before its first liveness tick, or by a launch against a nonexistent binary.
//
// The window expiring is a negative answer, and a satisfied file contract outranks every negative answer.
// Every declared output file is already written and events.jsonl is never created.
// The file contract is then the only evidence the run finished, so the window must not classify it as OutcomeDied.
//
// A dismissed trust prompt is recorded: the engine must be handed the same capture Startup classified;
// a provider whose gate is a selection list can only tell which key confirms the accepting option by reading its caret.
//
//testtiming:keep pins that the startup window, not the run deadline, classifies every not-ready path, and that a satisfied file contract outranks the expired window
func TestRun_Wait_StartupWindow(t *testing.T) {
	tiergate.Require(t, 0)
	const gateCapture = "❯ No, exit\n  Yes, I trust this folder"
	tests := []struct {
		name string
		// startupScript drains FIFO and its last entry then repeats forever, so a single-entry
		// script pins the pane in that state for the whole run.
		startupScript []StartupState
		captureErr    error
		captureQueue  []string
		// captureErrQueue scripts capture failures per probe, FIFO, the last sticking; a nil entry uses captureQueue.
		captureErrQueue []error
		// sendKeyErr fails every key the dismissal sends; sendKeyErrQueue scripts them per key, FIFO, the last sticking.
		sendKeyErr      error
		sendKeyErrQueue []error
		output          bool
		wantOutcome     Outcome
		// wantTrustDismissed asserts an Enter was sent and the engine saw gateCapture.
		wantTrustDismissed bool
		// recordsSessionStarts marks a launch that records session starts; a ready pane then needs one.
		recordsSessionStarts bool
		// wantLogs are the exact counts of log lines by level and text across the window's probes.
		wantLogs []wantLogLines
		// events, when set, is written to the run's events path and the run goes over a sessionFakeEngine that reads it.
		events string
	}{
		{name: "ready pane without a session-start line on a recording launch", startupScript: []StartupState{StartupReady}, recordsSessionStarts: true, wantOutcome: OutcomeDied},
		{name: "a session start then a turn start beside a still-booting pane on a recording launch", startupScript: []StartupState{StartupPending}, recordsSessionStarts: true, events: "SESSIONSTART:startup\nSTART\n", wantOutcome: OutcomeDied},
		{name: "trust prompt that never clears", startupScript: []StartupState{StartupTrustPrompt}, wantOutcome: OutcomeDied},
		{
			name: "pane capture fails every probe", captureErr: errors.New("capture pane: no such pane"), wantOutcome: OutcomeDied,
			wantLogs: []wantLogLines{{"WARN", "capture pane during startup probe", 1}},
		},
		{name: "still booting", startupScript: []StartupState{StartupPending}, wantOutcome: OutcomeDied},
		{name: "trust prompt that never clears with output files", startupScript: []StartupState{StartupTrustPrompt}, output: true, wantOutcome: OutcomeDone},
		{
			name: "pane capture fails every probe with output files", captureErr: errors.New("capture pane: no such pane"), output: true, wantOutcome: OutcomeDone,
			wantLogs: []wantLogLines{{"WARN", "capture pane during startup probe", 1}},
		},
		{name: "still booting with output files", startupScript: []StartupState{StartupPending}, output: true, wantOutcome: OutcomeDone},
		{
			name:          "pane capture fails on the first probes then works",
			startupScript: []StartupState{StartupPending}, captureErrQueue: []error{errors.New("capture pane: no such pane"), errors.New("capture pane: no such pane"), nil},
			wantOutcome: OutcomeDied,
			wantLogs:    []wantLogLines{{"WARN", "capture pane during startup probe", 1}, {"INFO", "startup probe capture works again", 1}},
		},
		{
			name:          "trust dismissal fails every probe",
			startupScript: []StartupState{StartupTrustPrompt}, captureQueue: []string{gateCapture}, sendKeyErr: errors.New("send keys: no such pane"),
			wantOutcome: OutcomeDied,
			wantLogs:    []wantLogLines{{"WARN", "dismiss trust prompt", 1}},
		},
		{
			name:          "trust dismissal fails on the first probes then sends",
			startupScript: []StartupState{StartupTrustPrompt}, captureQueue: []string{gateCapture}, sendKeyErrQueue: []error{errors.New("send keys: no such pane"), errors.New("send keys: no such pane"), nil},
			wantOutcome: OutcomeDied,
			wantLogs:    []wantLogLines{{"WARN", "dismiss trust prompt", 1}, {"INFO", "trust prompt dismissal sends again", 1}},
		},
		{
			// The first probe sees the trust prompt (dismissed with Enter); every probe after that
			// sees a still-booting pane, so the run never becomes ready and fast-fails once the
			// startup deadline passes.
			name:          "dismissed trust prompt is recorded before the window expires",
			startupScript: []StartupState{StartupTrustPrompt, StartupPending}, captureQueue: []string{gateCapture},
			wantOutcome: OutcomeDied, wantTrustDismissed: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.CaptureVerbose(t)
			runDir := t.TempDir()
			eventsPath := filepath.Join(runDir, "events.jsonl")
			outputFile := filepath.Join(runDir, "out.md")
			if tt.output {
				touchOutputFile(t, outputFile)
			}

			reed := &fakeReed{
				StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}},
				CaptureErr:      tt.captureErr,
				CaptureQueue:    tt.captureQueue,
				CaptureErrQueue: tt.captureErrQueue,
				SendKeyErr:      tt.sendKeyErr,
				SendKeyErrQueue: tt.sendKeyErrQueue,
			}
			engine := &fakeEngine{StartupScript: tt.startupScript}
			var runEngine Engine = engine
			if tt.events != "" {
				session := &sessionFakeEngine{}
				session.StartupScript = tt.startupScript
				runEngine = session
				if err := os.WriteFile(eventsPath, []byte(tt.events), 0o644); err != nil {
					t.Fatalf("write events: %v", err)
				}
			}
			fx := newFixture(t, reed, runEngine, withConfig(shortStartupConfig))
			fc := newFakeClock(time.Now())
			// state.Started is the zero value (false): a persisted run.json whose provider never
			// reached StartupReady.
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: 10 * time.Minute},
				withRunDir(runDir),
				withRunState(RunState{StrandGUID: "strand-1", EventsPath: eventsPath, Started: false, RecordsSessionStarts: tt.recordsSessionStarts}),
				withRunClock(fc, fc.Now().Add(10*time.Minute)))

			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != tt.wantOutcome {
				t.Errorf("Outcome = %q; want %q — the 1s startup window, not the 10m run deadline, must be what classified this", result.Outcome, tt.wantOutcome)
			}
			// A run that reached the RUN deadline instead would have burned the whole 10 minutes of
			// virtual time; the startup deadline is 1s, so anything past a few seconds means the
			// window did not bind.
			if elapsed := fc.Now().Sub(run.deadline.Add(-10 * time.Minute)); elapsed > time.Minute {
				t.Errorf("virtual time elapsed = %s; want well under a minute (the 1s startup window), not the 10m run window", elapsed)
			}
			for _, want := range tt.wantLogs {
				if got := countLevelLines(buf.String(), want.level, want.text); got != want.count {
					t.Errorf("%s lines of %q = %d, want %d; log: %s", want.level, want.text, got, want.count, buf.String())
				}
			}

			if !tt.wantTrustDismissed {
				return
			}
			foundEnter := false
			for _, c := range reed.SendKeyCalls {
				if c.GUID == "strand-1" && c.Key == "Enter" {
					foundEnter = true
				}
			}
			if !foundEnter {
				t.Errorf("SendKey(strand-1, Enter) not recorded (trust dismiss), calls = %+v", reed.SendKeyCalls)
			}
			captures := engine.TrustDismissCaptures()
			if len(captures) == 0 {
				t.Fatalf("TrustDismissSequence was never called; SendKey calls = %+v", reed.SendKeyCalls)
			}
			if captures[0] != gateCapture {
				t.Errorf("TrustDismissSequence got capture %q; want the capture Startup classified, %q", captures[0], gateCapture)
			}
		})
	}
}

// TestRun_Wait_DeadlineExcludesSleptAndPausedTime pins that the run deadline counts awake, unpaused time only.
// It counts no time the session waits on a gate call of its own either.
// A one-hour run across a three-hour machine sleep, pause or gate call times out one hour after the time it excluded.
func TestRun_Wait_DeadlineExcludesSleptAndPausedTime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const timeout = time.Hour
	const excludedFor = 3 * time.Hour
	const strand = "task:darn-writer"
	tests := []struct {
		name string
		// arrange returns the run's clock and the span the run should not have counted, known once Wait returns.
		arrange func(fx *fixture, fc *fakeClock) (Clock, func() time.Duration)
	}{
		{
			name: "a detected sleep",
			arrange: func(fx *fixture, fc *fakeClock) (Clock, func() time.Duration) {
				return &liftClock{Clock: fc, liftAfter: 10, lift: func() { fc.asleep(excludedFor) }}, func() time.Duration { return excludedFor }
			},
		},
		{
			name: "a covering pause",
			arrange: func(fx *fixture, fc *fakeClock) (Clock, func() time.Duration) {
				pausedAt := fc.Now()
				geometry, resume := coverHub(t, pausedAt)
				fx.Runner.SetPause(geometry)
				var resumedAt time.Time
				covered := &liftClock{Clock: fc, liftAfter: 10, lift: func() { fc.Sleep(excludedFor) }}
				return &liftClock{Clock: covered, liftAfter: 11, lift: func() {
					resumedAt = fc.Now()
					resume(resumedAt)
				}}, func() time.Duration { return resumedAt.Sub(pausedAt) }
			},
		},
		{
			name: "a gate call of the run's own strand",
			arrange: func(fx *fixture, fc *fakeClock) (Clock, func() time.Duration) {
				var call pauserecord.Interval
				fx.Runner.SetGateWaits(func(name string, from, to time.Time) []pauserecord.Interval {
					if name != strand || call.End.IsZero() {
						return nil
					}
					return []pauserecord.Interval{call}
				})
				return &liftClock{Clock: fc, liftAfter: 10, lift: func() {
					call.Start = fc.Now()
					fc.Sleep(excludedFor)
					call.End = fc.Now()
				}}, func() time.Duration { return excludedFor }
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t, &fakeReed{StatusQueue: liveStrandStatus(true)}, &waitingEngine{}, withConfig(gateConfig))
			fc := newFakeClock(time.Now())
			start := fc.Now()
			clk, excluded := tt.arrange(fx, fc)
			run := fx.newRun(Spec{OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}, Timeout: timeout},
				withRunState(RunState{StrandGUID: "strand-1", StrandName: strand, SessionID: "session-1", Started: true}),
				withRunEvents(""),
				withRunClock(clk, start.Add(timeout)))

			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != OutcomeTimeout {
				t.Fatalf("Outcome = %q, want %q", result.Outcome, OutcomeTimeout)
			}
			if counted := fc.Now().Sub(start) - excluded(); counted < timeout || counted > timeout+3*time.Second {
				t.Errorf("run counted %v before it timed out, want %v (within a few poll ticks)", counted, timeout)
			}
		})
	}
}

// TestRun_Wait_RunDeadline_SatisfiedFileContractWinsOverTimeout pins that the file contract wins.
// The expired run deadline does not decide whether a run finished: a satisfied file contract outranks it.
//
// The run here has already reached StartupReady: started is seeded true through the persisted RunState,
// so the startup probe never runs and cannot be what classifies this.
// Every declared output file is on disk, and events.jsonl is never created,
// so the file contract is the only evidence of completion and the run deadline is the only thing that ever fires.
// A deadline that classifies OutcomeTimeout without consulting the file contract fails this test on the outcome.
//
//testtiming:keep pins that a satisfied file contract outranks the run deadline for a started run, with no startup probe run
func TestRun_Wait_RunDeadline_SatisfiedFileContractWinsOverTimeout(t *testing.T) {
	tiergate.Require(t, 0)
	runDir := t.TempDir()
	eventsPath := filepath.Join(runDir, "events.jsonl") // never created
	outputFile := filepath.Join(runDir, "out.md")
	touchOutputFile(t, outputFile)

	reed := &fakeReed{
		StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}},
	}
	// StartupScript is left empty: with started seeded true the startup probe must never run,
	// so any Startup call would mean this test is measuring the wrong deadline.
	engine := &fakeEngine{}
	fx := newFixture(t, reed, engine, withConfig(Config{PollIntervalMS: 1000, LivenessEveryNPolls: 1, StartupTimeoutS: 300}))
	fc := newFakeClock(time.Now())
	run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: time.Minute},
		withRunDir(runDir),
		withRunState(RunState{StrandGUID: "strand-1", EventsPath: eventsPath, Started: true}),
		withRunClock(fc, fc.Now().Add(time.Minute)))

	result, err := run.Wait()
	if err != nil {
		t.Fatalf("Wait() error: %v", err)
	}
	if result.Outcome != OutcomeDone {
		t.Errorf("Outcome = %q; want %q — every declared output file exists, so the run finished whatever the clock says", result.Outcome, OutcomeDone)
	}
	if len(engine.StartupCalls) != 0 {
		t.Errorf("engine.StartupCalls = %v; want none — started was seeded true, so the RUN deadline is what this case measures", engine.StartupCalls)
	}
}

// TestRun_Wait_StartedRun_SkipsStartupProbe pins that Wait over a started handle never re-runs the startup probe.
// A run from Runner.StartGated over readyStart-scripted fakes has already persisted Started: true.
// Start's own successful probe set it, so Wait must add no engine.StartupCalls entry;
// it must add no CapturePane call in reed.CallLog beyond what Start recorded.
//
//testtiming:keep pins that Wait over a started handle never re-runs the startup probe, with no new engine Startup call and no new capture
func TestRun_Wait_StartedRun_SkipsStartupProbe(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
	engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
	readyStart(reed, engine)
	fc := newFakeClock(time.Now())
	runner := newFixture(t, reed, engine, withConfig(fastConfig), withClock(fc)).Runner

	outputFile := filepath.Join(t.TempDir(), "out.md")
	run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, GateSpec{})
	if err != nil {
		t.Fatalf("StartGated() error: %v", err)
	}

	startupCallsAfterStart := len(engine.StartupCalls)
	captureCallsAfterStart := 0
	for _, c := range reed.CallLog {
		if c == "CapturePane" {
			captureCallsAfterStart++
		}
	}

	if err := os.WriteFile(filepath.Join(run.RunDir(), eventsFileName), []byte("STOP:done\n"), 0o644); err != nil {
		t.Fatalf("seed events: %v", err)
	}
	touchOutputFile(t, outputFile)

	result, err := run.Wait()
	if err != nil {
		t.Fatalf("Wait() error: %v", err)
	}
	if result.Outcome != OutcomeDone {
		t.Errorf("Outcome = %q; want %q", result.Outcome, OutcomeDone)
	}
	if len(engine.StartupCalls) != startupCallsAfterStart {
		t.Errorf("engine.StartupCalls grew from %d to %d; want unchanged -- Wait must not re-run the startup probe for a started run", startupCallsAfterStart, len(engine.StartupCalls))
	}
	captureCallsAfterWait := 0
	for _, c := range reed.CallLog {
		if c == "CapturePane" {
			captureCallsAfterWait++
		}
	}
	if captureCallsAfterWait != captureCallsAfterStart {
		t.Errorf("CapturePane calls grew from %d to %d; want unchanged", captureCallsAfterStart, captureCallsAfterWait)
	}
}

// TestRun_Wait_ForkAudit proves finalize's AuditForks wiring:
// a fork-authorized run record's done classification calls engine.AuditForks(sessionID, the runner's paneCwd);
// the result is attached to Result.ForkAudit.
// A record without authorization never calls AuditForks and leaves Result.ForkAudit nil.
// The audit gets the runner's paneCwd rather than its anchorPath.
// The two are the same value in the hub shape, so only a detached runner tells them apart:
// its pane runs at the worktree root while its anchor sits outside it (standalone geometry).
func TestRun_Wait_ForkAudit(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name          string
		forkSubagents bool
		// detachPaneCwd points the runner's paneCwd away from its anchorPath.
		detachPaneCwd bool
	}{
		{name: "fork mode on attaches the audit", forkSubagents: true},
		{name: "fork mode off makes no audit call"},
		{name: "the audit runs at paneCwd, not anchorPath", forkSubagents: true, detachPaneCwd: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			eventsPath := filepath.Join(runDir, "events.jsonl")
			outputFile := filepath.Join(runDir, "out.md")
			if err := os.WriteFile(outputFile, []byte("result"), 0o644); err != nil {
				t.Fatalf("seed output file: %v", err)
			}
			if err := os.WriteFile(eventsPath, []byte("STOP:done\n"), 0o644); err != nil {
				t.Fatalf("seed events: %v", err)
			}

			cannedAudit := ForkAudit{SpawnCalls: 1, NamedSpawns: 0}
			reed := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}}}
			engine := &fakeEngine{StartupScript: []StartupState{StartupReady}, AuditForksResult: cannedAudit}
			fx := newFixture(t, reed, engine, withConfig(fastConfig))
			if tt.detachPaneCwd {
				fx.Runner.paneCwd = t.TempDir()
			}
			fc := newFakeClock(time.Now())
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: time.Minute},
				withRunDir(runDir),
				withRunState(RunState{StrandGUID: "strand-1", SessionID: "session-1", EventsPath: eventsPath, ForkSubagents: tt.forkSubagents}),
				withRunClock(fc, fc.Now().Add(time.Minute)))

			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != OutcomeDone {
				t.Fatalf("Outcome = %q, want %q", result.Outcome, OutcomeDone)
			}

			if !tt.forkSubagents {
				if len(engine.AuditForksCalls) != 0 {
					t.Errorf("AuditForksCalls = %v; want none for a non-fork spec", engine.AuditForksCalls)
				}
				if result.ForkAudit != nil {
					t.Errorf("Result.ForkAudit = %+v; want nil for a non-fork spec", result.ForkAudit)
				}
				return
			}
			if len(engine.AuditForksCalls) != 1 {
				t.Fatalf("AuditForksCalls = %v; want exactly one call", engine.AuditForksCalls)
			}
			call := engine.AuditForksCalls[0]
			if call.SessionID != "session-1" || call.Workdir != fx.Runner.paneCwd {
				t.Errorf("AuditForks called with (%q, %q); want (%q, %q)", call.SessionID, call.Workdir, "session-1", fx.Runner.paneCwd)
			}
			if tt.detachPaneCwd && call.Workdir == fx.Runner.anchorPath {
				t.Errorf("AuditForks called with workdir %q == anchorPath; want it to differ, proving the audit moved off anchorPath", call.Workdir)
			}
			if result.ForkAudit == nil || !reflect.DeepEqual(*result.ForkAudit, cannedAudit) {
				t.Errorf("Result.ForkAudit = %+v; want it to carry the fake's canned audit %+v", result.ForkAudit, cannedAudit)
			}
		})
	}
}

// TestRun_Wait_ForkAuditFailure_KeepsTheClassifiedOutcome pins that an audit failure keeps the run's outcome.
//
// A fork-authorized run that satisfies the file contract has reached OutcomeDone before AuditForks is called,
// so an audit failure is a failure of the audit, not of the run.
// Wait reserves an empty Outcome for a mechanism failure that reached no classification.
// This branch also skips cleanup, leaving the strand and run dir in place as a mechanism failure does,
// so the Outcome is what tells the two apart.
func TestRun_Wait_ForkAuditFailure_KeepsTheClassifiedOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	// auditHidden wraps an Engine so that only the Engine interface is visible, hiding the wrapped engine's audit methods.
	type auditHidden struct{ Engine }
	tests := []struct {
		name       string
		wrap       func(*fakeEngine) Engine
		wantErrHas string
	}{
		{"an audit error", func(e *fakeEngine) Engine { return e }, "audit forks for session"},
		{"an engine that cannot audit", func(e *fakeEngine) Engine { return auditHidden{e} }, `engine "fake" cannot audit the forks its ForkSubagents record authorizes`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			eventsPath := filepath.Join(runDir, "events.jsonl")
			outputFile := filepath.Join(runDir, "out.md")
			if err := os.WriteFile(outputFile, []byte("result"), 0o644); err != nil {
				t.Fatalf("seed output file: %v", err)
			}
			if err := os.WriteFile(eventsPath, []byte("STOP:done\n"), 0o644); err != nil {
				t.Fatalf("seed events: %v", err)
			}

			reed := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}}}
			engine := &fakeEngine{
				StartupScript: []StartupState{StartupReady},
				AuditForksErr: errors.New("read parent transcript: no such file or directory"),
			}
			fx := newFixture(t, reed, tt.wrap(engine), withConfig(fastConfig))
			fc := newFakeClock(time.Now())
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: time.Minute},
				withRunDir(runDir),
				withRunState(RunState{StrandGUID: "strand-1", SessionID: "session-1", EventsPath: eventsPath, ForkSubagents: true}),
				withRunClock(fc, fc.Now().Add(time.Minute)))

			result, err := run.Wait()
			if err == nil {
				t.Fatalf("Wait() error = nil; want the audit failure surfaced")
			}
			if !strings.Contains(err.Error(), tt.wantErrHas) {
				t.Errorf("Wait() error = %v; want it to contain %q", err, tt.wantErrHas)
			}
			if result.Outcome != OutcomeDone {
				t.Errorf("Outcome = %q; want %q — the run satisfied the file contract before the audit was attempted", result.Outcome, OutcomeDone)
			}
			if result.StrandGUID != "strand-1" || result.SessionID != "session-1" || result.RunDir != runDir {
				t.Errorf("identity = (%q, %q, %q); want (%q, %q, %q)", result.StrandGUID, result.SessionID, result.RunDir, "strand-1", "session-1", runDir)
			}
			if result.ForkAudit != nil {
				t.Errorf("Result.ForkAudit = %+v; want nil — nil is what \"not audited\" means", result.ForkAudit)
			}
			// The audit failure must not have triggered the done-outcome cleanup: both the strand and the
			// run dir have to survive for the caller to diagnose what the audit could not read.
			if len(reed.RemoveStrandCalls) != 0 {
				t.Errorf("RemoveStrand calls = %+v; want none — an audit failure must not tear the run down", reed.RemoveStrandCalls)
			}
			if _, statErr := os.Stat(runDir); statErr != nil {
				t.Errorf("run dir removed after an audit failure: %v", statErr)
			}
		})
	}
}

// TestRun_Wait_EventsHandling drives Wait over an events file whose Stop events arrive in awkward shapes.
// The output file is never created, so a classified batch is a hold.
// Two Stops in one read classify as the last of them, with both consumed.
// A ParseEvents error must not advance run.offset past the bytes it failed to parse,
// or the batch's Stop would be discarded unread once parsing succeeds on a later tick.
// The same bytes are retried and classify once the transient failure clears;
// the test's failures stay under maxEventsReadRetries.
// A partial line, with no trailing newline yet, is not consumed until a later tick sees it complete.
//
//testtiming:keep pins the offset rules over the events file: the last of several Stops wins, a failed parse's bytes are re-read, and a partial line stays unconsumed
func TestRun_Wait_EventsHandling(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name   string
		events string
		// parseFailCount is the number of leading ParseEvents calls that fail.
		parseFailCount int
		// completeLineOnFirstSleep appends the newline that completes a partial line between tick 1
		// and tick 2.
		completeLineOnFirstSleep bool
		wantMessage              string
		// wantOffset is the offset once the whole file is consumed.
		wantOffset int64
	}{
		{name: "multiple stops classify as the last one", events: "STOP:first\nSTOP:second\n", wantMessage: "second", wantOffset: int64(len("STOP:first\nSTOP:second\n"))},
		{name: "a failed parse leaves its bytes to be re-read on retry", events: "STOP:hello\n", parseFailCount: 2, wantMessage: "hello", wantOffset: int64(len("STOP:hello\n"))},
		{name: "a partial line waits for its newline", events: "STOP:partial", completeLineOnFirstSleep: true, wantMessage: "partial", wantOffset: int64(len("STOP:partial\n"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			eventsPath := filepath.Join(runDir, "events.jsonl")
			if err := os.WriteFile(eventsPath, []byte(tt.events), 0o644); err != nil {
				t.Fatalf("seed events: %v", err)
			}
			outputFile := filepath.Join(runDir, "out.md") // never created -> the last turn end is held until the deadline

			engine := &fakeEngine{ParseEventsFailCount: tt.parseFailCount}
			fx := newFixture(t, &fakeReed{}, engine, withConfig(sparseProbeConfig))
			fc := newFakeClock(time.Now())
			var clk Clock = fc
			if tt.completeLineOnFirstSleep {
				clk = &scriptedClock{fakeClock: fc, onSleep: func() {
					appendEventsLine(t, eventsPath, "")
				}}
			}
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: heldTestTimeout},
				withRunDir(runDir),
				withRunState(RunState{StrandGUID: "strand-1", EventsPath: eventsPath}),
				withRunClock(clk, clk.Now().Add(heldTestTimeout)))

			buf := logcapture.CaptureVerbose(t)
			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != OutcomeTimeout {
				t.Errorf("Outcome = %q, want %q (the held turn end ends only at the deadline)", result.Outcome, OutcomeTimeout)
			}
			if !strings.Contains(buf.String(), "lastAssistantMessage="+tt.wantMessage) {
				t.Errorf("hold log = %q, want the last event's message %q", buf.String(), tt.wantMessage)
			}
			if run.offset != tt.wantOffset {
				t.Errorf("offset = %d, want %d (bytes consumed only after a successful parse of a complete line)", run.offset, tt.wantOffset)
			}
		})
	}
}

// TestRun_Wait_Finalize_PersistsOutcomeForEveryTerminalOutcome pins that finalize persists the outcome.
// Each terminal outcome writes its matching classification string into RunState.Outcome in run.json.
// A later Attach relies on that value.
// The done outcome with KeepPane also pins that the write happens before the done cleanup:
// the run dir survives cleanup, so its run.json must hold "done", not a stale "running".
//
//testtiming:keep pins that finalize persists the matching Outcome in run.json for every terminal outcome, and does so before the done cleanup
func TestRun_Wait_Finalize_PersistsOutcomeForEveryTerminalOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name        string
		seedEvents  string
		seedOutput  bool
		keepPane    bool
		statusQueue []reedengine.StatusResult
		startup     []StartupState
		timeout     time.Duration
		wantOutcome Outcome
	}{
		{
			name:        "done",
			seedEvents:  "STOP:done\n",
			seedOutput:  true,
			statusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}},
			startup:     []StartupState{StartupReady},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
		},
		{
			name:        "done with KeepPane",
			seedEvents:  "STOP:done\n",
			seedOutput:  true,
			keepPane:    true,
			statusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}},
			startup:     []StartupState{StartupReady},
			timeout:     time.Minute,
			wantOutcome: OutcomeDone,
		},
		{
			name:        "died",
			statusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%0", Live: false}}}},
			timeout:     time.Minute,
			wantOutcome: OutcomeDied,
		},
		{
			name:        "timeout",
			statusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}},
			startup:     []StartupState{StartupReady},
			timeout:     time.Second,
			wantOutcome: OutcomeTimeout,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			eventsPath := filepath.Join(runDir, "events.jsonl")
			outputFile := filepath.Join(runDir, "out.md")
			if tt.seedEvents != "" {
				if err := os.WriteFile(eventsPath, []byte(tt.seedEvents), 0o644); err != nil {
					t.Fatalf("seed events: %v", err)
				}
			}
			if tt.seedOutput {
				if err := os.WriteFile(outputFile, []byte("result"), 0o644); err != nil {
					t.Fatalf("seed output file: %v", err)
				}
			}

			reed := &fakeReed{StatusQueue: tt.statusQueue}
			engine := &fakeEngine{StartupScript: tt.startup}
			fx := newFixture(t, reed, engine, withConfig(Config{PollIntervalMS: 1000, LivenessEveryNPolls: 1, StartupTimeoutS: 30}))
			fc := newFakeClock(time.Now())
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: tt.timeout, KeepPane: tt.keepPane},
				withRunDir(runDir),
				withRunState(RunState{StrandGUID: "strand-1", SessionID: "session-1", EventsPath: eventsPath, Outcome: runOutcomeRunning}),
				withRunClock(fc, fc.Now().Add(tt.timeout)))

			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != tt.wantOutcome {
				t.Fatalf("Outcome = %q, want %q", result.Outcome, tt.wantOutcome)
			}
			if run.state.Outcome != string(tt.wantOutcome) {
				t.Errorf("run.state.Outcome = %q, want %q", run.state.Outcome, tt.wantOutcome)
			}

			// The done outcome without KeepPane cleans the run dir up entirely, so there is no run.json
			// left to read — the in-memory run.state assertion above is the only observable proof.
			if tt.wantOutcome == OutcomeDone && !tt.keepPane {
				return
			}
			rs, found, err := loadRunState(runDir)
			if err != nil {
				t.Fatalf("loadRunState: %v", err)
			}
			if !found {
				t.Fatal("loadRunState: run.json not found")
			}
			if rs.Outcome != string(tt.wantOutcome) {
				t.Errorf("persisted RunState.Outcome = %q, want %q", rs.Outcome, tt.wantOutcome)
			}
		})
	}
}

// TestRun_Wait_Finalize_OutcomeWriteFailure_StillReturnsClassifiedResult pins a best-effort write.
// A saveRunState failure inside finalize does not fail the run; the classified Result is returned unchanged.
// saveRunState is made to fail by replacing run.json's path with a directory before Wait finalizes.
func TestRun_Wait_Finalize_OutcomeWriteFailure_StillReturnsClassifiedResult(t *testing.T) {
	tiergate.Require(t, 0)
	runDir := t.TempDir()
	eventsPath := filepath.Join(runDir, "events.jsonl")
	outputFile := filepath.Join(runDir, "out.md")
	if err := os.WriteFile(eventsPath, []byte("STOP:need operator input\n"), 0o644); err != nil {
		t.Fatalf("seed events: %v", err)
	}
	// run.json as a directory makes saveRunState's write fail without disturbing anything else
	// finalize touches (the outcome is timeout, so no cleanup runs regardless).
	if err := os.MkdirAll(filepath.Join(runDir, runStateFileName), 0o755); err != nil {
		t.Fatalf("plant run.json dir: %v", err)
	}

	reed := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Live: true}}}}}
	engine := &fakeEngine{StartupScript: []StartupState{StartupReady}}
	fx := newFixture(t, reed, engine, withConfig(fastConfig))
	fc := newFakeClock(time.Now())
	run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: heldTestTimeout},
		withRunDir(runDir),
		withRunState(RunState{StrandGUID: "strand-1", SessionID: "session-1", EventsPath: eventsPath, Outcome: runOutcomeRunning}),
		withRunClock(fc, fc.Now().Add(heldTestTimeout)))

	buf := logcapture.CaptureVerbose(t)
	result, err := run.Wait()
	if err != nil {
		t.Fatalf("Wait() error: %v, want the classified Result returned despite the failed Outcome write", err)
	}
	if result.Outcome != OutcomeTimeout {
		t.Errorf("Outcome = %q, want %q", result.Outcome, OutcomeTimeout)
	}
	if !strings.Contains(buf.String(), "persist run outcome failed") {
		t.Errorf("logger output = %q; want the best-effort write failure logged", buf.String())
	}
}

// usageEngine is a fake engine that also implements UsageReader with a scripted reading and records its calls.
type usageEngine struct {
	fakeEngine
	reading SessionUsage
	calls   []struct{ SessionID, Workdir string }
}

func (e *usageEngine) SessionUsage(sessionID, workdir string) SessionUsage {
	e.calls = append(e.calls, struct{ SessionID, Workdir string }{sessionID, workdir})
	return e.reading
}

// TestRun_Finalize_ReportsUsageAndTimes covers the usage and times that finalize reports for each run.
// A done or died run on a UsageReader engine carries the reading, and a run with a session reports one session end.
// A run that never started reports no session end.
//
//testtiming:keep pins finalize's UsageReader wiring at every terminal outcome, which the Classification table covering its blocks does not assert
func TestRun_Finalize_ReportsUsageAndTimes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reading := SessionUsage{Known: true, Fresh: 100, CacheRead: 900, Forks: 2, ForkFresh: 60, ForkCacheRead: 500, SplitKnown: true, Input: 40, CacheWrite: 10, Output: 50}
	started := time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)
	ended := started.Add(7 * time.Minute)

	tests := []struct {
		name    string
		reader  bool
		outcome Outcome
		// noSession is a run that never started, whose record names no session.
		noSession bool
		wantUsage SessionUsage
	}{
		{name: "done run on a reader engine carries the reading", reader: true, outcome: OutcomeDone, wantUsage: reading},
		{name: "timed-out run carries the reading", reader: true, outcome: OutcomeTimeout, wantUsage: reading},
		{name: "died run carries the reading", reader: true, outcome: OutcomeDied, wantUsage: reading},
		{name: "engine without the capability leaves usage unknown", outcome: OutcomeDone},
		{name: "run that never started reports no session end", outcome: OutcomeDied, noSession: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			reed := &fakeReed{}
			var engine Engine = &fakeEngine{}
			usage := &usageEngine{reading: reading}
			if tt.reader {
				engine = usage
			}
			fx := newFixture(t, reed, engine, withConfig(fastConfig))
			var sessionEnds []SessionEnd
			fx.Runner.SetSessionEnd(func(end SessionEnd) { sessionEnds = append(sessionEnds, end) })
			sessionID := "session-1"
			if tt.noSession {
				sessionID = ""
			}
			run := fx.newRun(Spec{Timeout: time.Minute, Role: "implementer", ModelChoice: ModelChoice{Model: "opus"}},
				withRunDir(t.TempDir()),
				withRunState(RunState{StrandGUID: "strand-1", SessionID: sessionID, CreatedAt: started.Format(time.RFC3339)}),
				withRunClock(newFakeClock(ended), ended.Add(time.Minute)))

			result, err := run.finalize(tt.outcome)
			if err != nil {
				t.Fatalf("finalize(%s) error: %v", tt.outcome, err)
			}

			if result.Usage != tt.wantUsage {
				t.Errorf("Result.Usage = %+v; want %+v", result.Usage, tt.wantUsage)
			}
			if !result.StartedAt.Equal(started) {
				t.Errorf("Result.StartedAt = %v; want %v", result.StartedAt, started)
			}
			if !result.EndedAt.Equal(ended) {
				t.Errorf("Result.EndedAt = %v; want %v", result.EndedAt, ended)
			}
			if tt.reader {
				want := []struct{ SessionID, Workdir string }{{"session-1", fx.Runner.paneCwd}}
				if !reflect.DeepEqual(usage.calls, want) {
					t.Errorf("SessionUsage calls = %v; want %v", usage.calls, want)
				}
			}
			if tt.noSession {
				if len(sessionEnds) != 0 {
					t.Errorf("session end calls = %+v; want none for a run that never started", sessionEnds)
				}
				return
			}
			if len(sessionEnds) != 1 {
				t.Fatalf("session end calls = %+v; want one", sessionEnds)
			}
			got := sessionEnds[0]
			if !got.StartedAt.Equal(started) || !got.EndedAt.Equal(ended) {
				t.Errorf("session end times = %v to %v; want %v to %v", got.StartedAt, got.EndedAt, started, ended)
			}
			got.StartedAt, got.EndedAt = time.Time{}, time.Time{}
			want := SessionEnd{SessionID: "session-1", Engine: "fake", Role: "implementer", Model: "opus", Worktree: fx.Runner.paneCwd, Outcome: tt.outcome, Usage: tt.wantUsage}
			if got != want {
				t.Errorf("session end = %+v; want %+v", got, want)
			}
		})
	}
}
