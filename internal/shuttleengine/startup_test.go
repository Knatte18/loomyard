// startup_test.go covers the startup step (awaitStartup, abandonStartup) that Start, StartGated and RunGated run.
// It covers the pending-to-ready path, the not-ready teardown, the retry and tick-count caps, and the probe backoff.
// Every case runs on a fake clock; none sleeps on the real one.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// frozenClock never advances on its own: Now always returns the same fixed instant and Sleep is a no-op.
// The tick-count-cap cases need that, so the loop is bounded only by startupTickCap, never by the startup deadline.
type frozenClock struct {
	now time.Time
}

func (c *frozenClock) Now() time.Time      { return c.now }
func (c *frozenClock) Sleep(time.Duration) {}

var _ Clock = (*frozenClock)(nil)

// flakyStatusReed embeds *fakeReed and overrides Status to return a scripted error for its first failFirst calls.
// Later calls delegate to the embedded fakeReed.Status.
// The retry-cap tests use it to script a bounded run of transient reed.Status failures.
type flakyStatusReed struct {
	*fakeReed
	// passFirst is how many Status calls answer from the embedded reed before the failures begin.
	passFirst int
	failFirst int
	calls     int
	err       error
}

func (r *flakyStatusReed) Status() (reedengine.StatusResult, error) {
	r.calls++
	if r.calls > r.passFirst && r.calls <= r.passFirst+r.failFirst {
		return reedengine.StatusResult{}, r.err
	}
	return r.fakeReed.Status()
}

var _ ReedOps = (*flakyStatusReed)(nil)

// undismissableEngine embeds *fakeEngine and overrides TrustDismissSequence to return no inputs.
// It models an engine that cannot locate the gate's accepting option.
type undismissableEngine struct {
	*fakeEngine
}

func (e *undismissableEngine) TrustDismissSequence(capture string) []PaneInput {
	return nil
}

var _ Engine = (*undismissableEngine)(nil)

// seedStartupFakes seeds reed.AddStrandResult and engine.PrepareLaunch when they are still zero,
// so a test that has already scripted its own values is left alone.
func seedStartupFakes(reed *fakeReed, engine *fakeEngine) {
	if reflect.DeepEqual(reed.AddStrandResult, reedengine.Strand{}) {
		reed.AddStrandResult = reedengine.Strand{GUID: "strand-1"}
	}
	if reflect.DeepEqual(engine.PrepareLaunch, Launch{}) {
		engine.PrepareLaunch = Launch{Cmd: "cmd", SessionID: "session-1"}
	}
}

// soleStartupRunDir returns the one run directory under cfg/anchorPath's run-dir root.
// It fails the test unless there is exactly one, the way a test recovers the directory a failed Start built.
// A StartGated error carries no *Run handle to read RunDir() from.
func soleStartupRunDir(t *testing.T, cfg Config, anchorPath string) string {
	t.Helper()
	root := runDirRoot(cfg, anchorPath)
	dirs := runDirsUnder(t, root)
	if len(dirs) != 1 {
		t.Fatalf("run dir root %s has %d run directories; want exactly 1", root, len(dirs))
	}
	return dirs[0]
}

// runDirsUnder returns the paths of the directories under root, skipping the files Start keeps beside them.
// An absent root holds none.
func runDirsUnder(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read run dir root %s: %v", root, err)
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, filepath.Join(root, entry.Name()))
		}
	}
	return dirs
}

// TestStartup_TrustPromptThenReady covers the readiness path that also dismisses a trust gate along the way.
// It is driven through the real Start/StartGated flow.
// A handle is returned once StartupReady lands, run.json records Started/running,
// and the capture handed to TrustDismissSequence is the one Startup classified StartupTrustPrompt from.
//
//testtiming:keep pins trust-gate dismissal through the real Start flow: the Enter key, the capture handed to the engine, the persisted Started and running Outcome, and the logged dismissal
func TestStartup_TrustPromptThenReady(t *testing.T) {
	tiergate.Require(t, 0)
	const gateCapture = "❯ No, exit\n  Yes, I trust this folder"
	reed := &fakeReed{
		StatusQueue:  []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
		CaptureQueue: []string{"", gateCapture},
	}
	engine := &fakeEngine{StartupScript: []StartupState{StartupPending, StartupTrustPrompt, StartupReady}}
	fc := newFakeClock(time.Now())
	seedStartupFakes(reed, engine)
	runner := newFixture(t, reed, engine, withConfig(fastConfig), withClock(fc)).Runner

	outputFile := filepath.Join(t.TempDir(), "out.md")
	buf := logcapture.CaptureVerbose(t)
	run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, GateSpec{})
	if err != nil {
		t.Fatalf("StartGated() error = %v; want nil", err)
	}
	if run == nil {
		t.Fatal("StartGated() returned a nil run")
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
	if len(captures) == 0 || captures[0] != gateCapture {
		t.Errorf("TrustDismissCaptures() = %v; want [%q]", captures, gateCapture)
	}

	rs, found, err := loadRunState(run.RunDir())
	if err != nil || !found {
		t.Fatalf("loadRunState: found=%v err=%v", found, err)
	}
	if !rs.Started {
		t.Errorf("loadRunState().Started = false; want true")
	}
	if rs.Outcome != runOutcomeRunning {
		t.Errorf("loadRunState().Outcome = %q; want %q", rs.Outcome, runOutcomeRunning)
	}
	if !strings.Contains(buf.String(), "shuttle: dismissed startup gate") {
		t.Errorf("logger output = %q; want it to contain %q", buf.String(), "shuttle: dismissed startup gate")
	}
}

// TestStartup_NeedsSessionStartLine covers the startup criterion of a launch that records session starts.
// A ready pane starts the run only once the events file also holds a session-start line.
// A session start followed by a turn start starts the run whatever the pane shows.
// A turn start before the session start, or on a launch that does not record, does not start the run.
// A missing line and an unreadable events file each fail the start, naming the cause and the events path.
// A gate on screen is dismissed whatever the file holds.
// A launch that does not declare the recording starts on the pane alone.
func TestStartup_NeedsSessionStartLine(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		records bool
		script  []StartupState
		// events seeds the events file; eventsIsDir makes the events path a directory instead.
		events      string
		eventsIsDir bool
		wantStarted bool
		// wantEnter asserts the gate was dismissed with Enter.
		wantEnter bool
		// wantErr is a substring of the start error, empty for none; wantNoErr is one it must not hold.
		wantErr   string
		wantNoErr string
		// wantNamesEvents asserts the start error names the events path.
		wantNamesEvents bool
		// death scripts the registry's liveness reading across the startup ticks.
		death *deathScript
	}{
		{name: "a ready pane with no session-start line is not started", records: true, script: []StartupState{StartupReady}, wantErr: "no session-start line in the events file", wantNamesEvents: true},
		{name: "an unreadable events file is not started and says so", records: true, script: []StartupState{StartupReady}, eventsIsDir: true, wantErr: "could not be read for a session-start line", wantNamesEvents: true},
		{
			name: "a process read alive after its session-start line that dies before the pane is ready fails the start as died", records: true, script: []StartupState{StartupPending},
			events: "SESSIONSTART:startup\n", death: &deathScript{liveness: LivenessAlive, steps: []deathStep{{liveness: LivenessDead}}}, wantErr: `outcome "died"`,
		},
		{name: "a session-start line and a ready pane start the run", records: true, script: []StartupState{StartupReady}, events: "SESSIONSTART:startup\n", wantStarted: true},
		{name: "a gate on screen is dismissed beside a session-start line, then the ready pane starts the run", records: true, script: []StartupState{StartupTrustPrompt, StartupReady}, events: "SESSIONSTART:startup\n", wantStarted: true, wantEnter: true},
		{name: "a session-start line of an earlier launch with a pane not yet ready is not started", records: true, script: []StartupState{StartupPending}, events: "SESSIONSTART:startup\n", wantErr: `outcome "died"`, wantNoErr: "session-start line"},
		{name: "a launch that does not record session starts starts on the pane alone", script: []StartupState{StartupReady}, wantStarted: true},
		{name: "a session start then a turn start start the run while every capture is blank", records: true, script: []StartupState{StartupPending}, events: "SESSIONSTART:startup\nSTART\n", wantStarted: true},
		{name: "a trust gate beside a session start and no turn start is dismissed and not ready", records: true, script: []StartupState{StartupTrustPrompt}, events: "SESSIONSTART:startup\n", wantEnter: true, wantErr: `outcome "died"`},
		{name: "a turn start before any session start does not start the run", records: true, script: []StartupState{StartupPending}, events: "START\nSESSIONSTART:startup\n", wantErr: `outcome "died"`},
		{name: "a launch that does not record session starts ignores a turn start", script: []StartupState{StartupPending}, events: "SESSIONSTART:startup\nSTART\n", wantErr: `outcome "died"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{
				StatusQueue:  []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
				CaptureQueue: []string{"gate"},
			}
			engine := &sessionFakeEngine{}
			if tt.death != nil {
				engine.liveness = tt.death.liveness
			}
			engine.StartupScript = tt.script
			engine.PrepareLaunch = Launch{Cmd: "cmd", SessionID: "session-1", RecordsSessionStarts: tt.records}
			engine.PrepareHook = func(runDir string) {
				eventsPath := filepath.Join(runDir, eventsFileName)
				if tt.eventsIsDir {
					if err := os.Mkdir(eventsPath, 0o755); err != nil {
						t.Errorf("mkdir events path: %v", err)
					}
					return
				}
				if tt.events != "" {
					if err := os.WriteFile(eventsPath, []byte(tt.events), 0o644); err != nil {
						t.Errorf("write events: %v", err)
					}
				}
			}
			seedStartupFakes(reed, &engine.fakeEngine)
			runner := newFixture(t, reed, engine, withConfig(shortStartupConfig)).Runner
			if tt.death != nil {
				runner.clock = &multiStepClock{fakeClock: newFakeClock(time.Now()), steps: tt.death.stepsOn(t, engine, "")}
			}

			run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}}, GateSpec{})
			if tt.wantStarted {
				if err != nil || run == nil {
					t.Fatalf("StartGated() = %v, %v; want a started run", run, err)
				}
			} else {
				if run != nil || !errors.Is(err, ErrNotStarted) {
					t.Fatalf("StartGated() = %v, %v; want no run and an error wrapping ErrNotStarted", run, err)
				}
				if tt.wantErr != "" && !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v; want it to contain %q", err, tt.wantErr)
				}
				if tt.wantNamesEvents && !strings.Contains(err.Error(), eventsFileName) {
					t.Errorf("error = %v; want it to name the events path %q", err, eventsFileName)
				}
				if tt.wantNoErr != "" && strings.Contains(err.Error(), tt.wantNoErr) {
					t.Errorf("error = %v; want it not to contain %q", err, tt.wantNoErr)
				}
			}
			foundEnter := false
			for _, call := range reed.SendKeyCalls {
				foundEnter = foundEnter || call.Key == "Enter"
			}
			if foundEnter != tt.wantEnter {
				t.Errorf("Enter sent = %v; want %v", foundEnter, tt.wantEnter)
			}
		})
	}
}

// TestStartup_ReadyProbeTiming covers the ready paths' timing on the virtual clock.
// Ready on the first probe is the fast path: no dismissal is attempted and no Sleep runs before the handle returns.
// Otherwise the startup step probes every poll interval while the pane redraws.
// While the pane does not redraw, the step backs off to the dismissal gap, here 10 s.
//
//testtiming:keep pins the ready path's virtual-clock timing: no sleep when ready on the first probe, the base interval while the pane redraws, and the backoff to the dismissal gap while it does not
func TestStartup_ReadyProbeTiming(t *testing.T) {
	tiergate.Require(t, 0)
	probeConfig := Config{PollIntervalMS: 1000, LivenessEveryNPolls: 10, StartupTimeoutS: 60, RunTimeoutMin: 5}
	tests := []struct {
		name            string
		cfg             Config
		script          []StartupState
		captures        []string
		wantStatusCalls int
		wantElapsed     time.Duration
	}{
		{name: "ready on the first probe never sleeps", cfg: fastConfig, script: []StartupState{StartupReady}, wantStatusCalls: 1},
		{
			name:            "a pane that redraws between probes is probed every poll interval",
			cfg:             probeConfig,
			script:          []StartupState{StartupPending, StartupPending, StartupReady},
			captures:        []string{"booting", "booting.", "booting.."},
			wantStatusCalls: 3,
			wantElapsed:     2 * time.Second,
		},
		{
			name:            "an unchanged pane backs off to the dismissal gap",
			cfg:             probeConfig,
			script:          []StartupState{StartupPending, StartupPending, StartupPending, StartupPending, StartupPending, StartupPending, StartupReady},
			captures:        []string{"booting"},
			wantStatusCalls: 7,
			wantElapsed:     (1 + 2 + 4 + 8 + 10 + 10) * time.Second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reed := &fakeReed{
				StatusQueue:  []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
				CaptureQueue: tt.captures,
			}
			engine := &fakeEngine{StartupScript: tt.script}
			fc := newFakeClock(time.Now())
			seedStartupFakes(reed, engine)
			runner := newFixture(t, reed, engine, withConfig(tt.cfg), withClock(fc)).Runner
			start := fc.Now()

			outputFile := filepath.Join(t.TempDir(), "out.md")
			run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, GateSpec{})
			if err != nil {
				t.Fatalf("StartGated() error = %v; want nil", err)
			}
			if run == nil {
				t.Fatal("StartGated() returned a nil run")
			}

			statusCalls := 0
			for _, c := range reed.CallLog {
				if c == "Status" {
					statusCalls++
				}
			}
			if statusCalls != tt.wantStatusCalls {
				t.Errorf("Status call count = %d; want %d", statusCalls, tt.wantStatusCalls)
			}
			if len(reed.SendKeyCalls) != 0 {
				t.Errorf("SendKeyCalls = %+v; want none", reed.SendKeyCalls)
			}
			if elapsed := fc.Now().Sub(start); elapsed != tt.wantElapsed {
				t.Errorf("virtual elapsed = %s; want exactly %s", elapsed, tt.wantElapsed)
			}
		})
	}
}

// TestStartup_PaneNotLiveMidStartup covers the pane going not-live before StartupReady.
// The run is torn down as ErrNotStarted: the strand is removed and run.json's Outcome is died.
// The run directory is kept, and startup-capture.txt holds the last successful capture.
//
// Further variants share that teardown.
// A removal that fails is tried again on the run clock, and one that succeeds reports the strand removed.
// A teardown whose every removal try fails still reports ErrNotStarted and says the strand could not be removed.
// It carries reed's own error text and persists the Outcome.
// Spec.KeepPane does not apply to the not-ready teardown: the strand is removed whatever KeepPane says.
// KeepPane governs a COMPLETED run's pane retention, not a startup failure's.
func TestStartup_PaneNotLiveMidStartup(t *testing.T) {
	tiergate.Require(t, 0)
	const lastCapture = "still booting..."
	removeErr := errors.New("tmux: kill-pane failed")
	tests := []struct {
		name            string
		removeStrandErr error
		// removeStrandErrs are the errors the first removal tries return, ahead of removeStrandErr.
		removeStrandErrs []error
		keepPane         bool
		wantRemoveCalls  int
		// wantSleeps is every run-clock sleep: the poll before the pane is seen dead, then the waits between removal tries.
		wantSleeps []time.Duration
		// wantCapture asserts startup-capture.txt holds the last successful capture.
		wantCapture bool
		// wantTail asserts the error ends with the last capture's lines.
		wantTail bool
	}{
		{name: "pane goes not-live", wantRemoveCalls: 1, wantCapture: true, wantTail: true},
		{name: "a failing strand removal is retried and then reported", removeStrandErr: removeErr, wantRemoveCalls: startupRemoveAttempts,
			wantSleeps: []time.Duration{time.Second, startupRemoveFirstDelay, 2 * startupRemoveFirstDelay}},
		{name: "a strand removal that succeeds on a retry reports the strand removed", removeStrandErrs: []error{removeErr}, wantRemoveCalls: 2,
			wantSleeps: []time.Duration{time.Second, startupRemoveFirstDelay}},
		{name: "KeepPane does not apply", keepPane: true, wantRemoveCalls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reed := &fakeReed{
				StatusQueue: []reedengine.StatusResult{
					{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}},
					{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: false}}},
				},
				CaptureQueue:         []string{lastCapture},
				RemoveStrandErr:      tt.removeStrandErr,
				RemoveStrandErrQueue: tt.removeStrandErrs,
			}
			engine := &fakeEngine{StartupScript: []StartupState{StartupPending}}
			fc := &awaitClock{fakeClock: newFakeClock(time.Now())}
			cfg := fastConfig
			seedStartupFakes(reed, engine)
			fx := newFixture(t, reed, engine, withConfig(cfg), withClock(fc))
			runner, anchorPath := fx.Runner, fx.Anchor

			outputFile := filepath.Join(t.TempDir(), "out.md")
			run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}, KeepPane: tt.keepPane}, GateSpec{})
			if run != nil {
				t.Errorf("StartGated() run = %+v; want nil", run)
			}
			if !errors.Is(err, ErrNotStarted) {
				t.Fatalf("StartGated() error = %v; want one wrapping ErrNotStarted", err)
			}
			if tt.removeStrandErr != nil && (!strings.Contains(err.Error(), "could NOT be removed") || !strings.Contains(err.Error(), removeErr.Error())) {
				t.Errorf("StartGated() error = %v; want it to say the strand could not be removed and carry %q", err, removeErr.Error())
			}
			if tt.removeStrandErr == nil && !strings.Contains(err.Error(), "the strand was removed") {
				t.Errorf("StartGated() error = %v; want it to say the strand was removed", err)
			}

			if len(reed.RemoveStrandCalls) != tt.wantRemoveCalls {
				t.Errorf("RemoveStrand calls = %d; want %d", len(reed.RemoveStrandCalls), tt.wantRemoveCalls)
			}
			for _, call := range reed.RemoveStrandCalls {
				if call.GUID != "strand-1" {
					t.Errorf("RemoveStrandCalls = %+v; want every call for strand-1", reed.RemoveStrandCalls)
				}
			}
			if tt.wantSleeps != nil && !reflect.DeepEqual(fc.sleeps, tt.wantSleeps) {
				t.Errorf("run clock sleeps = %v; want %v", fc.sleeps, tt.wantSleeps)
			}

			runDir := soleStartupRunDir(t, cfg, anchorPath)
			rs, found, rerr := loadRunState(runDir)
			if rerr != nil || !found {
				t.Fatalf("loadRunState: found=%v err=%v", found, rerr)
			}
			if rs.Outcome != string(OutcomeDied) {
				t.Errorf("loadRunState().Outcome = %q; want %q", rs.Outcome, OutcomeDied)
			}
			if _, statErr := os.Stat(runDir); statErr != nil {
				t.Errorf("run dir removed; want it kept: %v", statErr)
			}
			if tt.wantTail && !strings.HasSuffix(err.Error(), "The pane's last lines:\n"+lastCapture) {
				t.Errorf("StartGated() error = %v; want it to end with the pane's last lines %q", err, lastCapture)
			}
			if tt.wantCapture {
				capture, rerr := os.ReadFile(filepath.Join(runDir, startupCaptureFileName))
				if rerr != nil {
					t.Fatalf("read %s: %v", startupCaptureFileName, rerr)
				}
				if string(capture) != lastCapture {
					t.Errorf("%s = %q; want %q", startupCaptureFileName, capture, lastCapture)
				}
			}
		})
	}
}

// TestStartup_DiedStartLaunchesAgain covers Config.StartRetries.
// A start whose provider died before it was ready is launched again in a fresh run directory.
// It is launched again only when the teardown removed its strand.
// With the retry off, a timed-out start, or a strand the teardown could not remove, the start fails after one launch.
// A start on the provider's setup screen fails at its first probe and is not launched again.
// Its error names the screen and the engine's step.
// When every launch fails, the returned error is the last attempt's.
// The waits run on the run clock:
// startRetryDelay between launches; 1 s then 2 s between the removal tries of a strand that will not go.
func TestStartup_DiedStartLaunchesAgain(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	removeErr := errors.New("tmux: kill-pane failed")
	live := reedengine.StatusResult{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}
	dead := reedengine.StatusResult{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: false}}}
	tests := []struct {
		name            string
		retries         int
		startupTimeoutS int
		statusQueue     []reedengine.StatusResult
		script          []StartupState
		removeStrandErr error
		wantErr         bool
		wantLaunches    int
		wantDied        int
		// wantRetryWaits is how many startRetryDelay sleeps the run clock sees.
		wantRetryWaits int
		// wantRemoveWaits lists the run clock's sleeps between removal tries, in order.
		wantRemoveWaits []time.Duration
		// wantErrTexts lists texts the start error holds.
		wantErrTexts []string
		// wantNoSleep asserts the run clock never sleeps, so the start ended at its first probe.
		wantNoSleep bool
		// wantSetupScreen asserts the start error matches ErrSetupScreen.
		wantSetupScreen bool
	}{
		{name: "a start on the provider's setup screen ends at once and is not launched again", retries: 1, statusQueue: []reedengine.StatusResult{live},
			script: []StartupState{StartupSetup}, wantErr: true, wantLaunches: 1, wantDied: 1, wantNoSleep: true, wantSetupScreen: true,
			wantErrTexts: []string{"shuttle: the provider shows its first-run setup or login screen, which no run answers; way forward: " + fakeSetupWayForward}},
		{name: "a died start launches again and returns the ready run", retries: 1, statusQueue: []reedengine.StatusResult{live, dead, live},
			script: []StartupState{StartupPending, StartupReady}, wantLaunches: 2, wantDied: 1, wantRetryWaits: 1},
		{name: "with the retry off a died start fails after one launch", retries: 0, statusQueue: []reedengine.StatusResult{live, dead, live},
			script: []StartupState{StartupPending, StartupReady}, wantErr: true, wantLaunches: 1, wantDied: 1},
		{name: "a died start whose strand was not removed is not launched again", retries: 1, statusQueue: []reedengine.StatusResult{live, dead, live},
			script: []StartupState{StartupPending, StartupReady}, removeStrandErr: removeErr, wantErr: true, wantLaunches: 1, wantDied: 1,
			wantRemoveWaits: []time.Duration{startupRemoveFirstDelay, 2 * startupRemoveFirstDelay}},
		// The run's own deadline expires inside the startup window.
		{name: "a start that timed out is not launched again", retries: 1, startupTimeoutS: 3600, statusQueue: []reedengine.StatusResult{live},
			script: []StartupState{StartupPending}, wantErr: true, wantLaunches: 1},
		{name: "a start that dies on every launch fails with the last attempt's error", retries: 1, statusQueue: []reedengine.StatusResult{live, dead, live, dead},
			script: []StartupState{StartupPending}, wantErr: true, wantLaunches: 2, wantDied: 2, wantRetryWaits: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{
				StatusQueue:     tt.statusQueue,
				CaptureQueue:    []string{"$ claude ...", "❯ "},
				RemoveStrandErr: tt.removeStrandErr,
			}
			engine := &fakeEngine{StartupScript: tt.script}
			seedStartupFakes(reed, engine)
			cfg := fastConfig
			cfg.StartRetries = tt.retries
			if tt.startupTimeoutS > 0 {
				cfg.StartupTimeoutS = tt.startupTimeoutS
			}
			clock := &awaitClock{fakeClock: newFakeClock(time.Now())}
			fx := newFixture(t, reed, engine, withConfig(cfg), withClock(clock))

			run, err := fx.Runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}}, GateSpec{})
			if tt.wantErr {
				if run != nil || !errors.Is(err, ErrNotStarted) {
					t.Errorf("StartGated() = %v, %v; want a nil run and an error wrapping ErrNotStarted", run, err)
				}
			} else if err != nil || run == nil {
				t.Fatalf("StartGated() = %v, %v; want the ready run", run, err)
			}
			if got := errors.Is(err, ErrSetupScreen); got != tt.wantSetupScreen {
				t.Errorf("errors.Is(StartGated() error, ErrSetupScreen) = %v; want %v", got, tt.wantSetupScreen)
			}
			if got := len(reed.AddStrandCalls); got != tt.wantLaunches {
				t.Errorf("AddStrand calls = %d; want %d", got, tt.wantLaunches)
			}
			dirs := runDirsUnder(t, runDirRoot(cfg, fx.Anchor))
			if len(dirs) != tt.wantLaunches {
				t.Fatalf("run directories = %d; want one per launch, %d", len(dirs), tt.wantLaunches)
			}
			outcomes := map[string]int{}
			for _, dir := range dirs {
				state, found, err := loadRunState(dir)
				if err != nil || !found {
					t.Fatalf("loadRunState(%s): found=%v err=%v", dir, found, err)
				}
				outcomes[state.Outcome]++
			}
			if outcomes[string(OutcomeDied)] != tt.wantDied {
				t.Errorf("run outcomes = %v; want %d died attempts", outcomes, tt.wantDied)
			}
			if tt.wantErr {
				named := 0
				for _, dir := range dirs {
					if strings.Contains(err.Error(), dir) {
						named++
					}
				}
				if named != 1 {
					t.Errorf("StartGated() error = %v; want it to name exactly one run directory, the last attempt's", err)
				}
				for _, want := range tt.wantErrTexts {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("StartGated() error = %v; want it to hold %q", err, want)
					}
				}
			}
			if tt.wantNoSleep && len(clock.sleeps) != 0 {
				t.Errorf("run clock sleeps = %v; want none", clock.sleeps)
			}
			retryWaits := 0
			for _, d := range clock.sleeps {
				if d == startRetryDelay {
					retryWaits++
				}
			}
			if retryWaits != tt.wantRetryWaits {
				t.Errorf("run clock sleeps of %s = %d; want %d (all sleeps %v)", startRetryDelay, retryWaits, tt.wantRetryWaits, clock.sleeps)
			}
			if wait := len(tt.wantRemoveWaits); wait > 0 {
				if len(clock.sleeps) < wait || !reflect.DeepEqual(clock.sleeps[len(clock.sleeps)-wait:], tt.wantRemoveWaits) {
					t.Errorf("run clock sleeps = %v; want them to end with the removal waits %v", clock.sleeps, tt.wantRemoveWaits)
				}
			}
		})
	}
}

// TestStartupCaptureExcerpt pins the pane lines a not-ready error ends with: a capture that fits one tail is shown whole as the last lines.
// A longer one shows its first lines, never one the tail repeats, before its last paneTailLines lines.
func TestStartupCaptureExcerpt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	numbered := func(from, to int) []string {
		var lines []string
		for i := from; i <= to; i++ {
			lines = append(lines, fmt.Sprintf("line %d", i))
		}
		return lines
	}
	capture := func(count int) string { return strings.Join(numbered(1, count), "\n  \n") + "\n" }
	tests := []struct {
		name  string
		lines int
		want  string
	}{
		{"a short capture shows once", 3, "The pane's last lines:\n" + strings.Join(numbered(1, 3), "\n")},
		{"a capture of one tail shows once", paneTailLines, "The pane's last lines:\n" + strings.Join(numbered(1, paneTailLines), "\n")},
		{"a capture a little past one tail shows only the lines the tail leaves out first", paneTailLines + 4,
			"The pane's first lines:\n" + strings.Join(numbered(1, 4), "\n") + "\nThe pane's last lines:\n" + strings.Join(numbered(5, paneTailLines+4), "\n")},
		{"a long capture shows its head and its tail", 3 * paneTailLines,
			"The pane's first lines:\n" + strings.Join(numbered(1, paneTailLines), "\n") + "\nThe pane's last lines:\n" + strings.Join(numbered(2*paneTailLines+1, 3*paneTailLines), "\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := startupCaptureExcerpt(capture(tt.lines)); got != tt.want {
				t.Errorf("startupCaptureExcerpt(%d lines) = %q; want %q", tt.lines, got, tt.want)
			}
		})
	}
}

// keyTimesReed records the clock time of every SendKey call and fails the calls whose key is failKey, after recording them.
type keyTimesReed struct {
	*fakeReed
	clock   Clock
	failKey string
	times   []time.Time
}

func (r *keyTimesReed) SendKey(guid, key string) error {
	r.times = append(r.times, r.clock.Now())
	if key == r.failKey {
		return errors.New("tmux: send-keys failed")
	}
	return r.fakeReed.SendKey(guid, key)
}

var _ ReedOps = (*keyTimesReed)(nil)

// twoKeyEngine embeds *fakeEngine and overrides TrustDismissSequence to return a two-key dismissal.
type twoKeyEngine struct {
	*fakeEngine
}

func (e *twoKeyEngine) TrustDismissSequence(string) []PaneInput {
	return []PaneInput{{Key: "Enter"}, {Key: "Down"}}
}

var _ Engine = (*twoKeyEngine)(nil)

// TestStartup_GateNeverClearsUntilWindowExpires covers a startup gate that never clears:
// the startup window expires with a not-ready teardown.
// Each row pins the virtual times of the gate's dismissals, at most one play per dismissal gap.
// It owns the process-global logger capture, so its rows do not run in parallel.
//
//testtiming:keep pins a gate that never clears: its dismissals' virtual times, at most one play per dismissal gap, until the window expires
func TestStartup_GateNeverClearsUntilWindowExpires(t *testing.T) {
	tiergate.Require(t, 0)
	startupGateConfig := Config{StartupTimeoutS: 30, RunTimeoutMin: 5, PollIntervalMS: 1000, LivenessEveryNPolls: 10}
	// distinctCaptures gives every probe its own capture, so the probe backoff stays at the base interval.
	distinctCaptures := func() []string {
		captures := make([]string, 100)
		for i := range captures {
			captures[i] = fmt.Sprintf("❯ No, exit\n  Yes, I trust this folder %d", i)
		}
		return captures
	}
	perGap := []time.Duration{0, 10 * time.Second, 20 * time.Second, 30 * time.Second}
	everyProbe := make([]time.Duration, 32)
	for i := range everyProbe {
		everyProbe[i] = time.Duration(i) * time.Second
	}
	twice := func(offsets []time.Duration) []time.Duration {
		var doubled []time.Duration
		for _, offset := range offsets {
			doubled = append(doubled, offset, offset)
		}
		return doubled
	}
	tests := []struct {
		name     string
		cfg      Config
		captures []string
		engine   func() Engine
		// sendKeyErr fails every key of the fake reed.
		sendKeyErr error
		// failKey fails the calls of that one key.
		failKey         string
		wantKeyOffsets  []time.Duration
		wantDismissLogs int
	}{
		{
			name:     "a gate whose accepting option cannot be located sends no key",
			cfg:      shortStartupConfig,
			captures: []string{"❯ No, exit\n  Yes, I trust this folder"},
			engine: func() Engine {
				return &undismissableEngine{fakeEngine: &fakeEngine{StartupScript: []StartupState{StartupTrustPrompt}}}
			},
		},
		{
			name:            "a gate that never clears is dismissed once per gap",
			cfg:             startupGateConfig,
			captures:        distinctCaptures(),
			engine:          func() Engine { return &fakeEngine{StartupScript: []StartupState{StartupTrustPrompt}} },
			wantKeyOffsets:  perGap,
			wantDismissLogs: len(perGap),
		},
		{
			name:           "a play whose first key fails leaves the next probe free",
			cfg:            startupGateConfig,
			captures:       distinctCaptures(),
			engine:         func() Engine { return &fakeEngine{StartupScript: []StartupState{StartupTrustPrompt}} },
			sendKeyErr:     errors.New("tmux: send-keys failed"),
			wantKeyOffsets: everyProbe,
		},
		{
			name:     "a play that sends its first key and fails a later one starts the gap",
			cfg:      startupGateConfig,
			captures: distinctCaptures(),
			engine: func() Engine {
				return &twoKeyEngine{fakeEngine: &fakeEngine{StartupScript: []StartupState{StartupTrustPrompt}}}
			},
			failKey:        "Down",
			wantKeyOffsets: twice(perGap),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inner := &fakeReed{
				AddStrandResult: reedengine.Strand{GUID: "strand-1"},
				StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
				CaptureQueue:    tt.captures,
				SendKeyErr:      tt.sendKeyErr,
			}
			fc := newFakeClock(time.Now())
			reed := &keyTimesReed{fakeReed: inner, clock: fc, failKey: tt.failKey}
			fx := newFixture(t, reed, tt.engine(), withConfig(tt.cfg), withClock(fc))
			runner, anchorPath := fx.Runner, fx.Anchor
			start := fc.Now()

			outputFile := filepath.Join(t.TempDir(), "out.md")
			buf := logcapture.CaptureVerbose(t)
			run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, GateSpec{})
			if run != nil {
				t.Errorf("StartGated() run = %+v; want nil", run)
			}
			if !errors.Is(err, ErrNotStarted) {
				t.Fatalf("StartGated() error = %v; want one wrapping ErrNotStarted", err)
			}
			var gotOffsets []time.Duration
			for _, at := range reed.times {
				gotOffsets = append(gotOffsets, at.Sub(start))
			}
			if !reflect.DeepEqual(gotOffsets, tt.wantKeyOffsets) {
				t.Errorf("SendKey virtual times = %v; want %v", gotOffsets, tt.wantKeyOffsets)
			}
			if got := strings.Count(buf.String(), "shuttle: dismissed startup gate"); got != tt.wantDismissLogs {
				t.Errorf("dismissal log lines = %d; want %d", got, tt.wantDismissLogs)
			}

			runDir := soleStartupRunDir(t, tt.cfg, anchorPath)
			rs, found, rerr := loadRunState(runDir)
			if rerr != nil || !found {
				t.Fatalf("loadRunState: found=%v err=%v", found, rerr)
			}
			if rs.Outcome != string(OutcomeDied) {
				t.Errorf("loadRunState().Outcome = %q; want %q", rs.Outcome, OutcomeDied)
			}
			if len(inner.RemoveStrandCalls) != 1 {
				t.Errorf("RemoveStrandCalls = %+v; want exactly one", inner.RemoveStrandCalls)
			}
		})
	}
}

// TestStartup_HandleReturned covers the startup paths that return a handle while the pane never reaches ready.
// A single transient reed.Status failure recovers before the retry cap.
// The retry cap is exhausted with the file contract already satisfied by then.
// The file contract wins through classifyStartupWindow while the pane stays pending forever;
// the strand is never torn down.
// The output file cannot exist before Start, since Spec.validate refuses a pre-existing entry,
// so a multiStepClock writes it from inside the first Sleep call.
func TestStartup_HandleReturned(t *testing.T) {
	tiergate.Require(t, 0)
	liveStatusQueue := func() []reedengine.StatusResult {
		return []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}}
	}
	tests := []struct {
		name string
		// build returns the runner under test and the reed double whose teardown calls are checked.
		build func(t *testing.T, outputFile string) (*Runner, *fakeReed)
		// wantNoTeardown asserts the strand is never removed.
		wantNoTeardown bool
	}{
		{
			name: "one transient status error then ready",
			build: func(t *testing.T, outputFile string) (*Runner, *fakeReed) {
				inner := &fakeReed{StatusQueue: liveStatusQueue(), AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
				reed := &flakyStatusReed{fakeReed: inner, failFirst: 1, err: errors.New("reed status: transient")}
				engine := &fakeEngine{StartupScript: []StartupState{StartupReady}, PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
				fc := newFakeClock(time.Now())
				return newFixture(t, reed, engine, withConfig(fastConfig), withClock(fc)).Runner, inner
			},
		},
		{
			name: "status errors exhaust the retry cap with the output file present",
			build: func(t *testing.T, outputFile string) (*Runner, *fakeReed) {
				inner := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
				reed := &flakyStatusReed{fakeReed: inner, failFirst: maxStatusRetries + 5, err: errors.New("reed status: unavailable")}
				engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
				runner := newFixture(t, reed, engine, withConfig(fastConfig)).Runner
				runner.clock = &multiStepClock{fakeClock: newFakeClock(time.Now()), steps: []func(){
					func() { touchOutputFile(t, outputFile) },
				}}
				return runner, inner
			},
		},
		{
			name: "file contract satisfied while the pane stays pending",
			build: func(t *testing.T, outputFile string) (*Runner, *fakeReed) {
				reed := &fakeReed{StatusQueue: liveStatusQueue(), AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
				engine := &fakeEngine{StartupScript: []StartupState{StartupPending}}
				runner := newFixture(t, reed, engine, withConfig(shortStartupConfig)).Runner
				runner.clock = &multiStepClock{fakeClock: newFakeClock(time.Now()), steps: []func(){
					func() { touchOutputFile(t, outputFile) },
				}}
				return runner, reed
			},
			wantNoTeardown: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outputFile := filepath.Join(t.TempDir(), "out.md")
			runner, reed := tt.build(t, outputFile)

			run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, GateSpec{})
			if err != nil {
				t.Fatalf("StartGated() error = %v; want nil", err)
			}
			if run == nil {
				t.Fatal("StartGated() returned a nil run")
			}
			if tt.wantNoTeardown && len(reed.RemoveStrandCalls) != 0 {
				t.Errorf("RemoveStrandCalls = %+v; want none", reed.RemoveStrandCalls)
			}
		})
	}
}

// startupCheckEngine is a fakeEngine that counts its checks after startup.
type startupCheckEngine struct {
	*fakeEngine
	checks atomic.Int32
}

// CheckAfterStartup counts one check.
func (e *startupCheckEngine) CheckAfterStartup() {
	e.checks.Add(1)
}

// TestStartup_ChecksAfterStartup pins that a start whose provider came up runs the engine's check after startup once;
// the check runs before the handle is returned.
func TestStartup_ChecksAfterStartup(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{
		StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
		AddStrandResult: reedengine.Strand{GUID: "strand-1"},
	}
	engine := &startupCheckEngine{fakeEngine: &fakeEngine{StartupScript: []StartupState{StartupReady}, PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}}
	runner := newFixture(t, reed, engine, withConfig(fastConfig), withClock(newFakeClock(time.Now()))).Runner

	if _, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}}, GateSpec{}); err != nil {
		t.Fatalf("StartGated() error = %v; want nil", err)
	}
	if got := engine.checks.Load(); got != 1 {
		t.Errorf("CheckAfterStartup calls = %d; want 1", got)
	}
}

// TestRunner_StartSession covers the unawaited start.
// A ready start returns the strand, session id and engine with a run record reading running.
// A spec without Unawaited is refused before any strand is added, and a ResumeSessionID reaches the engine's launch.
// StopStrand on the started run records it stopped and removes its strand.
// A spec with EndsWithSession registers a strand that removes itself and that a resume drops.
// A strand already gone at the startup teardown counts as removed.
// A spec with NoCarryOver takes no operator instructions over and records no role key.
func TestRunner_StartSession(t *testing.T) {
	tiergate.Require(t, 0)
	newReed := func() *fakeReed {
		return &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1", Name: "pr-review"}}
	}
	unawaited := Spec{Prompt: "x", Unawaited: true, Role: "pr-review"}

	t.Run("a ready start returns the strand, session id and engine and records running", func(t *testing.T) {
		reed := newReed()
		engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
		readyStart(reed, engine)
		fx := newFixture(t, reed, engine, withConfig(fastConfig))

		got, err := fx.Runner.StartSession(unawaited)
		if err != nil {
			t.Fatalf("StartSession() error = %v; want nil", err)
		}
		runDir := soleStartupRunDir(t, fastConfig, fx.Anchor)
		want := OpenResult{StrandGUID: "strand-1", StrandName: "pr-review", SessionID: "session-1", Engine: "fake", RunDir: runDir}
		if got != want {
			t.Errorf("StartSession() = %+v; want %+v", got, want)
		}
		rs, found, err := loadRunState(runDir)
		if err != nil || !found {
			t.Fatalf("loadRunState: found=%v err=%v", found, err)
		}
		if rs.Outcome != runOutcomeRunning {
			t.Errorf("run record Outcome = %q; want %q", rs.Outcome, runOutcomeRunning)
		}
	})

	t.Run("a spec without Unawaited is refused before any strand is added", func(t *testing.T) {
		reed := newReed()
		engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
		readyStart(reed, engine)
		fx := newFixture(t, reed, engine, withConfig(fastConfig))

		_, err := fx.Runner.StartSession(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}})
		if err == nil || !strings.Contains(err.Error(), "StartSession needs Spec.Unawaited") {
			t.Fatalf("StartSession() error = %v; want one naming Spec.Unawaited", err)
		}
		if len(reed.AddStrandCalls) != 0 {
			t.Errorf("AddStrandCalls = %+v; want none", reed.AddStrandCalls)
		}
	})

	t.Run("a ResumeSessionID reaches the engine's launch", func(t *testing.T) {
		reed := newReed()
		engine := newResumeTestEngine()
		readyStart(reed, engine.fakeEngine)
		fx := newFixture(t, reed, engine, withConfig(fastConfig))

		spec := unawaited
		spec.ResumeSessionID = "11111111-2222-3333-4444-555555555555"
		if _, err := fx.Runner.StartSession(spec); err != nil {
			t.Fatalf("StartSession() error = %v; want nil", err)
		}
		if len(engine.PrepareCalls) != 1 || engine.PrepareCalls[0].Spec.ResumeSessionID != spec.ResumeSessionID {
			t.Errorf("Prepare calls = %+v; want one carrying ResumeSessionID %q", engine.PrepareCalls, spec.ResumeSessionID)
		}
	})

	for _, tt := range []struct {
		name   string
		resume string
		// wantResumed is the statement the resume line opens with, empty for a resume line that only exits.
		wantResumed string
	}{
		{"EndsWithSession chains the self-removal and marks the strand done on exit", "resume", "resume"},
		{"EndsWithSession removes the strand of a resume that revives no session", "exit", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			reed := newReed()
			engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", ResumeCmd: tt.resume, SessionID: "session-1"}}
			readyStart(reed, engine)
			fx := newFixture(t, reed, engine, withConfig(fastConfig))

			spec := unawaited
			spec.EndsWithSession = true
			if _, err := fx.Runner.StartSession(spec); err != nil {
				t.Fatalf("StartSession() error = %v; want nil", err)
			}

			if len(reed.AddStrandCalls) != 1 {
				t.Fatalf("AddStrandCalls = %+v; want one", reed.AddStrandCalls)
			}
			add := reed.AddStrandCalls[0]
			marker := filepath.Join(soleStartupRunDir(t, fastConfig, fx.Anchor), "session.exited")
			if !reflect.DeepEqual(add.DoneWhen, []string{marker}) {
				t.Errorf("DoneWhen = %v; want [%s]", add.DoneWhen, marker)
			}
			sh := shell.ForGOOS()
			selfRemove := sh.Invoke("lym") + " reed remove --name " + sh.EnvRef(agentname.StrandNameEnv) + " --detach"
			if want := sh.Chain("cmd", sh.Touch(marker), selfRemove, "exit"); add.Cmd != want {
				t.Errorf("Cmd = %q; want %q", add.Cmd, want)
			}
			if want := sh.Chain(tt.wantResumed, sh.Touch(marker), selfRemove, "exit"); add.ResumeCmd != want {
				t.Errorf("ResumeCmd = %q; want %q", add.ResumeCmd, want)
			}
		})
	}

	t.Run("a strand that removed itself before the startup teardown counts as removed", func(t *testing.T) {
		reed := newReed()
		reed.RemoveStrandErr = fmt.Errorf("%w %q", reedengine.ErrUnknownStrand, "strand-1")
		engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}, StartupScript: []StartupState{StartupPending}}
		readyStart(reed, engine)
		fx := newFixture(t, reed, engine, withConfig(shortStartupConfig))

		_, err := fx.Runner.StartSession(unawaited)

		if err == nil || !strings.Contains(err.Error(), "the strand was removed") {
			t.Fatalf("StartSession() error = %v; want one saying the strand was removed", err)
		}
		if len(reed.RemoveStrandCalls) != 1 {
			t.Errorf("RemoveStrandCalls = %+v; want one, with no retry", reed.RemoveStrandCalls)
		}
	})

	t.Run("NoCarryOver takes no instructions from an unfinished run of the role", func(t *testing.T) {
		reed := newReed()
		engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
		readyStart(reed, engine)
		fx := newFixture(t, reed, instructionEngine{engine}, withConfig(fastConfig))
		var notices []string
		fx.Runner.SetNotifier(func(line string) error {
			notices = append(notices, line)
			return nil
		})
		seedPredecessor(t, fx, RunState{RunID: "run-old", CreatedAt: "2026-10-28T08:00:00Z", Outcome: runOutcomeRunning, PID: -1, RoleKey: "pr-review"}, predecessorEvents)

		spec := unawaited
		spec.NoCarryOver = true
		if _, err := fx.Runner.StartSession(spec); err != nil {
			t.Fatalf("StartSession() error = %v; want nil", err)
		}

		if len(engine.PrepareCalls) != 1 || engine.PrepareCalls[0].Spec.Prompt != "x" {
			t.Errorf("Prepare calls = %+v; want one with the prompt %q alone", engine.PrepareCalls, "x")
		}
		if len(notices) != 0 {
			t.Errorf("notices = %q; want none", notices)
		}
		for _, runDir := range runDirsUnder(t, fx.RunRoot) {
			if filepath.Base(runDir) == "run-old" {
				continue
			}
			rs, found, err := loadRunState(runDir)
			if err != nil || !found {
				t.Fatalf("loadRunState: found=%v err=%v", found, err)
			}
			if rs.RoleKey != "" || rs.CarriedInstructions != nil {
				t.Errorf("new record RoleKey, CarriedInstructions = %q, %q; want both empty", rs.RoleKey, rs.CarriedInstructions)
			}
		}
	})

	t.Run("StopStrand records the unawaited run stopped and removes its strand", func(t *testing.T) {
		reed := newReed()
		engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
		readyStart(reed, engine)
		fx := newFixture(t, reed, engine, withConfig(fastConfig))

		started, err := fx.Runner.StartSession(unawaited)
		if err != nil {
			t.Fatalf("StartSession() error = %v; want nil", err)
		}
		if err := fx.Runner.StopStrand(started.StrandGUID); err != nil {
			t.Fatalf("StopStrand() error = %v; want nil", err)
		}
		rs, found, err := loadRunState(soleStartupRunDir(t, fastConfig, fx.Anchor))
		if err != nil || !found {
			t.Fatalf("loadRunState: found=%v err=%v", found, err)
		}
		if rs.Outcome != runOutcomeStopped {
			t.Errorf("run record Outcome = %q; want %q", rs.Outcome, runOutcomeStopped)
		}
		if len(reed.RemoveStrandCalls) != 1 || reed.RemoveStrandCalls[0].GUID != "strand-1" {
			t.Errorf("RemoveStrandCalls = %+v; want one for strand-1", reed.RemoveStrandCalls)
		}
	})
}

// TestStartup_MechanismFailure covers the startup status-cap paths.
// One is the status retry cap exhausted with no output files; the other is reed never tracking the strand at all.
// Each returns a non-nil error wrapping both ErrNotStarted and the failure's own sentinel;
// it removes the strand once and finalizes run.json's Outcome to died.
func TestStartup_MechanismFailure(t *testing.T) {
	tiergate.Require(t, 0)
	scriptedErr := errors.New("reed status: unavailable")
	tests := []struct {
		name string
		// build returns the reed double, whose teardown calls are checked;
		// it also returns the error the start must wrap.
		build   func() (ReedOps, *fakeReed)
		wantErr error
	}{
		{
			name: "status errors exhaust the retry cap",
			build: func() (ReedOps, *fakeReed) {
				inner := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
				return &flakyStatusReed{fakeReed: inner, failFirst: maxStatusRetries, err: scriptedErr}, inner
			},
			wantErr: scriptedErr,
		},
		{
			name: "status errors after a pending capture exhaust the retry cap",
			build: func() (ReedOps, *fakeReed) {
				inner := &fakeReed{
					AddStrandResult: reedengine.Strand{GUID: "strand-1"},
					StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
					CaptureQueue:    []string{"still booting..."},
				}
				return &flakyStatusReed{fakeReed: inner, passFirst: 1, failFirst: maxStatusRetries, err: scriptedErr}, inner
			},
			wantErr: scriptedErr,
		},
		{
			name: "reed never tracks the strand",
			build: func() (ReedOps, *fakeReed) {
				inner := &fakeReed{
					AddStrandResult: reedengine.Strand{GUID: "strand-1"},
					StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "someone-elses-strand", Live: true}}}},
				}
				return inner, inner
			},
			wantErr: errStrandNotTracked,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reed, inner := tt.build()
			engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
			fc := newFakeClock(time.Now())
			cfg := fastConfig
			fx := newFixture(t, reed, engine, withConfig(cfg), withClock(fc))
			runner, anchorPath := fx.Runner, fx.Anchor

			outputFile := filepath.Join(t.TempDir(), "out.md")
			run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, GateSpec{})
			if run != nil {
				t.Errorf("StartGated() run = %+v; want nil", run)
			}
			if err == nil {
				t.Fatal("StartGated() error = nil; want a non-nil error")
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("StartGated() error = %v; want one wrapping %v", err, tt.wantErr)
			}
			if !errors.Is(err, ErrNotStarted) {
				t.Errorf("StartGated() error = %v; want one wrapping ErrNotStarted -- no start error past AddStrand leaves a live strand behind", err)
			}
			if strings.Contains(err.Error(), "The pane's last lines:") {
				t.Errorf("StartGated() error = %v; want no pane tail on a mechanism failure", err)
			}
			if len(inner.RemoveStrandCalls) != 1 {
				t.Errorf("RemoveStrandCalls = %+v; want exactly one", inner.RemoveStrandCalls)
			}

			runDir := soleStartupRunDir(t, cfg, anchorPath)
			rs, found, rerr := loadRunState(runDir)
			if rerr != nil || !found {
				t.Fatalf("loadRunState: found=%v err=%v", found, rerr)
			}
			if rs.Outcome != string(OutcomeDied) {
				t.Errorf("loadRunState().Outcome = %q; want %q", rs.Outcome, OutcomeDied)
			}
		})
	}
}

// TestStartup_TickCap covers the tick-count cap under a frozen clock;
// its subtest covers the file-contract-satisfied variant.
func TestStartup_TickCap(t *testing.T) {
	tiergate.Require(t, 0)
	cfg := shortStartupConfig

	t.Run("NoOutputFiles_ErrNotStartedWithTeardown", func(t *testing.T) {
		reed := &fakeReed{
			AddStrandResult: reedengine.Strand{GUID: "strand-1"},
			StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
		}
		engine := &fakeEngine{StartupScript: []StartupState{StartupPending}, PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
		fc := &frozenClock{now: time.Now()}
		fx := newFixture(t, reed, engine, withConfig(cfg), withClock(fc))
		runner, anchorPath := fx.Runner, fx.Anchor

		outputFile := filepath.Join(t.TempDir(), "out.md")
		run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}, Timeout: 10 * time.Minute}, GateSpec{})
		if run != nil {
			t.Errorf("StartGated() run = %+v; want nil", run)
		}
		if !errors.Is(err, ErrNotStarted) {
			t.Fatalf("StartGated() error = %v; want one wrapping ErrNotStarted", err)
		}

		wantTicks := startupTickCap(time.Duration(cfg.StartupTimeoutS)*time.Second, pollInterval(cfg))
		gotTicks := 0
		for _, c := range reed.CallLog {
			if c == "Status" {
				gotTicks++
			}
		}
		if gotTicks != wantTicks {
			t.Errorf("Status call count = %d; want %d (startupTickCap)", gotTicks, wantTicks)
		}
		if len(reed.RemoveStrandCalls) != 1 {
			t.Errorf("RemoveStrandCalls = %+v; want exactly one", reed.RemoveStrandCalls)
		}

		runDir := soleStartupRunDir(t, cfg, anchorPath)
		rs, found, rerr := loadRunState(runDir)
		if rerr != nil || !found {
			t.Fatalf("loadRunState: found=%v err=%v", found, rerr)
		}
		if rs.Outcome != string(OutcomeDied) {
			t.Errorf("loadRunState().Outcome = %q; want %q", rs.Outcome, OutcomeDied)
		}
	})

	t.Run("OutputFilePresentAtCap_HandleReturned", func(t *testing.T) {
		reed := &fakeReed{
			AddStrandResult: reedengine.Strand{GUID: "strand-1"},
			StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
		}
		engine := &fakeEngine{StartupScript: []StartupState{StartupPending}, PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
		fc := &frozenClock{now: time.Now()}
		runner := newFixture(t, reed, engine, withConfig(cfg), withClock(fc)).Runner

		outputFile := filepath.Join(t.TempDir(), "out.md")
		// A frozen clock never advances via Sleep, and the run dir cannot be predicted before Start returns.
		// The file is created by the engine's PrepareHook.
		// It runs synchronously inside Start, before the startup probe's first tick, not by a clock step.
		var createdOnce bool
		engine.PrepareHook = func(runDir string) {
			if createdOnce {
				return
			}
			createdOnce = true
			touchOutputFile(t, outputFile)
		}

		run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}, Timeout: 10 * time.Minute}, GateSpec{})
		if err != nil {
			t.Fatalf("StartGated() error = %v; want nil (file contract satisfied at the cap)", err)
		}
		if run == nil {
			t.Fatal("StartGated() returned a nil run")
		}
	})
}

// TestStartupTickCap covers startupTickCap's own boundary arithmetic.
func TestStartupTickCap(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name     string
		timeout  time.Duration
		interval time.Duration
		want     int
	}{
		{"zero_timeout", 0, time.Second, 1 + maxStatusRetries},
		{"negative_timeout", -5 * time.Second, time.Second, 1 + maxStatusRetries},
		{"exact_multiple", 10 * time.Second, 5 * time.Second, 2 + 1 + maxStatusRetries},
		{"needs_ceiling", 11 * time.Second, 5 * time.Second, 3 + 1 + maxStatusRetries},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := startupTickCap(tt.timeout, tt.interval)
			if got != tt.want {
				t.Errorf("startupTickCap(%v, %v) = %d; want %d", tt.timeout, tt.interval, got, tt.want)
			}
		})
	}
}

// TestStartup_CaptureAlwaysErroringUntilWindowExpires covers a pane whose CapturePane always fails:
// no capture is ever recorded, so the not-ready teardown saves nothing and says so.
//
//testtiming:keep pins the not-ready teardown's message and the absent startup capture file when every capture fails
func TestStartup_CaptureAlwaysErroringUntilWindowExpires(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{
		AddStrandResult: reedengine.Strand{GUID: "strand-1"},
		StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
		CaptureErr:      errors.New("tmux: capture-pane failed"),
	}
	engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
	cfg := shortStartupConfig
	fc := newFakeClock(time.Now())
	fx := newFixture(t, reed, engine, withConfig(cfg), withClock(fc))
	runner, anchorPath := fx.Runner, fx.Anchor

	outputFile := filepath.Join(t.TempDir(), "out.md")
	run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, GateSpec{})
	if run != nil {
		t.Errorf("StartGated() run = %+v; want nil", run)
	}
	if !errors.Is(err, ErrNotStarted) {
		t.Fatalf("StartGated() error = %v; want one wrapping ErrNotStarted", err)
	}
	if !strings.Contains(err.Error(), "no pane capture was saved") {
		t.Errorf("StartGated() error = %v; want it to say no pane capture was saved", err)
	}
	if strings.Contains(err.Error(), "The pane's last lines:") {
		t.Errorf("StartGated() error = %v; want no pane tail when no capture succeeded", err)
	}

	runDir := soleStartupRunDir(t, cfg, anchorPath)
	if _, statErr := os.Stat(filepath.Join(runDir, startupCaptureFileName)); !os.IsNotExist(statErr) {
		t.Errorf("%s exists; want it absent (no capture ever succeeded)", startupCaptureFileName)
	}
}

// TestStartup_RunGatedMappings pins RunGated's mapping of the two startup failures.
// A not-ready start (errors.Is(err, ErrNotStarted)) is swallowed into a died Result.
// It carries the run's identity and a nil error.
// The status-cap exit is swallowed the same way;
// it tears the run down and wraps ErrNotStarted beside its own sentinel.
// In both cases the gate closure never runs: finalize never evaluates a gate for a non-Done outcome.
func TestStartup_RunGatedMappings(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name           string
		status         []reedengine.StatusResult
		script         []StartupState
		wantOutcome    Outcome
		wantNotStarted bool
		wantStartError bool
		// wantSetupScreen asserts the result is marked as ended on the provider's setup screen.
		wantSetupScreen bool
	}{
		{
			name:            "a start on the setup screen is a died result marked as such with a nil error",
			status:          []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
			script:          []StartupState{StartupSetup},
			wantOutcome:     OutcomeDied,
			wantNotStarted:  true,
			wantStartError:  true,
			wantSetupScreen: true,
		},
		{
			name: "not-ready start is a died result with a nil error",
			status: []reedengine.StatusResult{
				{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}},
				{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: false}}},
			},
			script:         []StartupState{StartupPending},
			wantOutcome:    OutcomeDied,
			wantNotStarted: true,
			wantStartError: true,
		},
		{
			name:           "status-cap exit is a died not-started result with a nil error",
			status:         []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "someone-elses-strand", Live: true}}}},
			wantOutcome:    OutcomeDied,
			wantNotStarted: true,
			wantStartError: true,
		},
		{
			name: "a run that dies after a ready start carries no start error",
			status: []reedengine.StatusResult{
				{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}},
				{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: false}}},
			},
			script:      []StartupState{StartupReady},
			wantOutcome: OutcomeDied,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: tt.status}
			engine := &fakeEngine{StartupScript: tt.script, PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
			fc := newFakeClock(time.Now())
			seedStartupFakes(reed, engine)
			runner := newFixture(t, reed, engine, withConfig(fastConfig), withClock(fc)).Runner

			gateCalls := 0
			gate := GateSpec{{Attempts: 3, Gate: func() (GateResult, error) {
				gateCalls++
				return GateResult{Passed: true}, nil
			}}}

			outputFile := filepath.Join(t.TempDir(), "out.md")
			result, err := runner.RunGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, gate)
			if err != nil {
				t.Fatalf("RunGated() error = %v; want nil (a not-ready start is not surfaced as an error)", err)
			}
			if result.Outcome != tt.wantOutcome {
				t.Errorf("RunGated() Outcome = %q; want %q", result.Outcome, tt.wantOutcome)
			}
			if result.NotStarted != tt.wantNotStarted {
				t.Errorf("RunGated() NotStarted = %v; want %v", result.NotStarted, tt.wantNotStarted)
			}
			if result.SetupScreen != tt.wantSetupScreen {
				t.Errorf("RunGated() SetupScreen = %v; want %v", result.SetupScreen, tt.wantSetupScreen)
			}
			if (result.StartError != "") != tt.wantStartError || (tt.wantStartError && !tt.wantSetupScreen && !strings.Contains(result.StartError, ErrNotStarted.Error())) {
				t.Errorf("RunGated() StartError = %q; want non-empty and containing %q: %v", result.StartError, ErrNotStarted.Error(), tt.wantStartError)
			}
			if result.StrandGUID != "strand-1" || result.RunDir == "" || result.SessionID == "" {
				t.Errorf("RunGated() result = %+v; want StrandGUID/RunDir/SessionID all populated", result)
			}
			if gateCalls != 0 {
				t.Errorf("gate closure called %d time(s); want 0", gateCalls)
			}
		})
	}
}

// TestStartup_RunDeadlineShorterThanWindow_NeverReady pins the run-deadline anchoring:
// a Spec.Timeout far shorter than shuttle.startup_timeout_s still expires the run on its own schedule,
// classified OutcomeTimeout rather than OutcomeDied from the longer startup window.
func TestStartup_RunDeadlineShorterThanWindow_NeverReady(t *testing.T) {
	tiergate.Require(t, 0)
	newRig := func(t *testing.T) (*Runner, *fakeReed, time.Time) {
		reed := &fakeReed{
			AddStrandResult: reedengine.Strand{GUID: "strand-1"},
			StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
		}
		engine := &fakeEngine{StartupScript: []StartupState{StartupPending}, PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
		cfg := Config{PollIntervalMS: 1000, LivenessEveryNPolls: 1, StartupTimeoutS: 3600, RunTimeoutMin: 5}
		fc := newFakeClock(time.Now())
		runner := newFixture(t, reed, engine, withConfig(cfg), withClock(fc)).Runner
		return runner, reed, fc.Now()
	}

	t.Run("StartGated", func(t *testing.T) {
		runner, reed, start := newRig(t)
		fc := runner.clock.(*fakeClock)
		outputFile := filepath.Join(t.TempDir(), "out.md")
		specTimeout := 2 * time.Second
		run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}, Timeout: specTimeout}, GateSpec{})
		if run != nil {
			t.Errorf("StartGated() run = %+v; want nil", run)
		}
		if !errors.Is(err, ErrNotStarted) {
			t.Fatalf("StartGated() error = %v; want one wrapping ErrNotStarted", err)
		}
		if len(reed.RemoveStrandCalls) != 1 {
			t.Errorf("RemoveStrandCalls = %+v; want exactly one -- the not-ready teardown still runs", reed.RemoveStrandCalls)
		}
		if elapsed := fc.Now().Sub(start); elapsed < specTimeout {
			t.Errorf("virtual elapsed = %s; want at least Spec.Timeout (%s) -- the run deadline, not the startup window, must be what expired", elapsed, specTimeout)
		}
	})

	t.Run("RunGated", func(t *testing.T) {
		runner, _, start := newRig(t)
		fc := runner.clock.(*fakeClock)
		outputFile := filepath.Join(t.TempDir(), "out.md")
		specTimeout := 2 * time.Second
		result, err := runner.RunGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}, Timeout: specTimeout}, GateSpec{})
		if err != nil {
			t.Fatalf("RunGated() error = %v; want nil", err)
		}
		if result.Outcome != OutcomeTimeout {
			t.Errorf("RunGated() Outcome = %q; want %q -- the run's own deadline expired, not the startup window", result.Outcome, OutcomeTimeout)
		}
		elapsed := fc.Now().Sub(start)
		// The elapsed time lands near Spec.Timeout, not exactly on it: the loop samples the deadline once per probe
		// interval (1s here), so it can overshoot by up to one interval, but it must not land near the 3600s startup window.
		if elapsed < specTimeout || elapsed > specTimeout+5*time.Second {
			t.Errorf("virtual elapsed = %s; want it near Spec.Timeout (%s), not the startup window", elapsed, specTimeout)
		}
	})
}

// TestStartup_RunDeadlineShorterThanWindow_OutputFilePresentAtDeadline covers the shorter deadline shape:
// the file contract is satisfied by the time the run deadline arrives.
// StartGated returns a handle, and RunGated classifies OutcomeDone through the same run deadline exit.
func TestStartup_RunDeadlineShorterThanWindow_OutputFilePresentAtDeadline(t *testing.T) {
	tiergate.Require(t, 0)
	newRig := func(t *testing.T, outputFile string) *Runner {
		reed := &fakeReed{
			AddStrandResult: reedengine.Strand{GUID: "strand-1"},
			StatusQueue:     []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}},
		}
		engine := &fakeEngine{StartupScript: []StartupState{StartupPending}, PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
		cfg := Config{PollIntervalMS: 1000, LivenessEveryNPolls: 1, StartupTimeoutS: 3600, RunTimeoutMin: 5}
		fc := newFakeClock(time.Now())
		mc := &multiStepClock{fakeClock: fc, steps: []func(){
			func() { touchOutputFile(t, outputFile) },
		}}
		return newFixture(t, reed, engine, withConfig(cfg), withClock(mc)).Runner
	}

	t.Run("StartGated_HandleReturned", func(t *testing.T) {
		outputFile := filepath.Join(t.TempDir(), "out.md")
		runner := newRig(t, outputFile)
		run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}, Timeout: 2 * time.Second}, GateSpec{})
		if err != nil {
			t.Fatalf("StartGated() error = %v; want nil (file contract satisfied at the run deadline)", err)
		}
		if run == nil {
			t.Fatal("StartGated() returned a nil run")
		}
	})

	t.Run("RunGated_ClassifiesDone", func(t *testing.T) {
		outputFile := filepath.Join(t.TempDir(), "out.md")
		runner := newRig(t, outputFile)
		result, err := runner.RunGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}, Timeout: 2 * time.Second}, GateSpec{})
		if err != nil {
			t.Fatalf("RunGated() error = %v; want nil", err)
		}
		if result.Outcome != OutcomeDone {
			t.Errorf("RunGated() Outcome = %q; want %q", result.Outcome, OutcomeDone)
		}
	})
}

// TestStartup_FailedStartThenAttach_RespawnEligible covers a not-ready teardown followed by an Attach over its files.
// The failed start leaves a died run.json behind with the strand removed.
// A later Attach over the same output files does not harvest that run as a leftover to wait on.
// With reed no longer tracking the strand and its state file present, Attach returns found == false and a nil error.
// A terminal Outcome makes the run respawn-eligible regardless of its directory's age.
//
//testtiming:keep pins the seam between a not-ready teardown and Attach: the died run.json left behind is respawn-eligible, not attachable, at any directory age
func TestStartup_FailedStartThenAttach_RespawnEligible(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{
		AddStrandResult: reedengine.Strand{GUID: "strand-1"},
		StatusQueue: []reedengine.StatusResult{
			{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}},
			{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: false}}},
		},
	}
	engine := &fakeEngine{StartupScript: []StartupState{StartupPending}, PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}}
	fc := newFakeClock(time.Now())
	cfg := fastConfig
	seedStartupFakes(reed, engine)
	fx := newFixture(t, reed, engine, withConfig(cfg), withClock(fc))
	runner, anchorPath := fx.Runner, fx.Anchor

	outputFile := filepath.Join(t.TempDir(), "out.md")
	run, err := runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{outputFile}}, GateSpec{})
	if run != nil {
		t.Fatalf("StartGated() run = %+v; want nil", run)
	}
	if !errors.Is(err, ErrNotStarted) {
		t.Fatalf("StartGated() error = %v; want one wrapping ErrNotStarted", err)
	}

	runDir := soleStartupRunDir(t, cfg, anchorPath)
	// The run dir is younger than 2*StartupTimeoutS, the leftover-then-age rule's own minAge.
	// That makes the terminal-Outcome check, not the age escape, what marks this run respawn-eligible.
	if info, statErr := os.Stat(runDir); statErr != nil || time.Since(info.ModTime()) >= 2*time.Duration(cfg.StartupTimeoutS)*time.Second {
		t.Fatalf("run dir age check invalid: statErr=%v", statErr)
	}

	// Reed no longer tracks the strand (it was just removed); rescript Status() to reflect that for
	// Attach's own liveness read, and seed a present reed state file for the first gate.
	reed.StatusQueue = []reedengine.StatusResult{{Strands: nil}}
	dotLymDir := filepath.Join(anchorPath, lymdirs.DotLymDirName)
	seedPresentReedState(t, dotLymDir)

	result, found, err := runner.Attach(Spec{OutputFiles: []string{outputFile}, Timeout: time.Minute})
	if err != nil {
		t.Fatalf("Attach() error = %v; want nil", err)
	}
	if found {
		t.Errorf("Attach() found = true; want false -- a terminal-Outcome record is respawn-eligible, not attachable")
	}
	if !isZeroResult(result) {
		t.Errorf("Attach() result = %+v; want zero Result", result)
	}
}

// skillStartFixtureWith starts a run whose launch defers its prompt.
// The run's doubles are a skillReed that adds strand and a skillFakeEngine.
// The reports script each load turn's classification.
// Hangs and dies name the load turns, counted from zero, that never end or kill the pane.
// When configure is set, it lets the test adjust the doubles before the start.
// It returns the started run (nil with the error on a refused start), the reed double and the virtual time Start took.
func skillStartFixtureWith(t *testing.T, strand reedengine.Strand, spec Spec, reports []SkillLoadReport, hangs, dies []int, configure func(*skillReed, *skillFakeEngine)) (*Run, *skillReed, time.Duration, error) {
	t.Helper()
	base := &fakeReed{
		AddStrandResult: strand,
		StatusQueue:     liveStrandStatus(true),
	}
	engine := &skillFakeEngine{
		fakeEngine: &fakeEngine{
			PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1", PromptLine: "do the task"},
			StartupScript: []StartupState{StartupReady},
		},
		Timeout: time.Minute,
		Reports: reports,
	}
	reed := &skillReed{fakeReed: base, Hangs: map[int]bool{}, Dies: map[int]bool{}}
	for _, turn := range hangs {
		reed.Hangs[turn] = true
	}
	for _, turn := range dies {
		reed.Dies[turn] = true
	}
	if configure != nil {
		configure(reed, engine)
	}
	fc := newFakeClock(time.Now())
	var used Engine = engine
	if engine.HookState {
		engine.PrepareHook = func(runDir string) {
			if err := os.WriteFile(filepath.Join(runDir, eventsFileName), []byte("SESSIONSTART:startup\n"), 0o644); err != nil {
				t.Errorf("seed the events file: %v", err)
			}
		}
		hooked := &hookStateSkillEngine{skillFakeEngine: engine}
		hooked.hooks.apiErrorLine = engine.APIErrorLine
		hooked.Interrupted = engine.Interrupted
		used = hooked
	}
	fx := newFixture(t, reed, used, withConfig(fastConfig), withClock(fc))
	reed.EventsPath = func() string { return filepath.Join(soleStartupRunDir(t, fastConfig, fx.Anchor), eventsFileName) }
	if reed.Notifier != nil {
		fx.Runner.SetNotifier(reed.Notifier)
	}
	spec.Prompt = "x"
	spec.OutputFiles = []string{filepath.Join(t.TempDir(), "out.md")}
	start := fc.Now()
	run, err := fx.Runner.Start(spec)
	return run, reed, fc.Now().Sub(start), err
}

// typedTexts returns the texts typed into the pane, without the Escape keys.
func typedTexts(reed *skillReed) []string {
	var texts []string
	for _, call := range reed.SendTextCalls {
		texts = append(texts, call.Text)
	}
	return texts
}

//testtiming:keep pins that a launch with no skills and no deferred prompt line types nothing, which the skill-load table never reaches
func TestStartup_NoSkillsNoPromptLineSendsNothing(t *testing.T) {
	tiergate.Require(t, 0)
	base := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)}
	engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "s"}, StartupScript: []StartupState{StartupReady}}
	runner := newFixture(t, base, engine, withConfig(fastConfig)).Runner
	if _, err := runner.Start(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}}); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if len(base.SendTextCalls) != 0 || len(base.SendKeyCalls) != 0 {
		t.Errorf("typed %+v / %+v; want no input", base.SendTextCalls, base.SendKeyCalls)
	}
}

// TestStartup_SkillLoadTurns does not call t.Parallel: it asserts on the logger output,
// which is process-global.
func TestStartup_SkillLoadTurns(t *testing.T) {
	tiergate.Require(t, 0)
	const (
		atLeastTimeout = "atLeastTimeout"
		zero           = "zero"
	)
	loaded := func(skills ...string) SkillLoadReport { return SkillLoadReport{Verified: true, Loaded: skills} }
	tests := []struct {
		name       string
		spec       Spec
		reports    []SkillLoadReport
		hangs      []int
		dies       []int
		wantTyped  string
		wantSkips  int
		wantLogs   []string
		wantDied   bool
		wantOffset bool
		elapsed    string
		// afterClassify, when set, runs with the events file's path after each load turn is classified.
		afterClassify func(t *testing.T, eventsPath string)
		// hookState starts over a hook-state engine: its events file holds only SessionStart(startup), and the pane looks busy.
		hookState bool
	}{
		{
			name:       "every skill loads in one turn before the prompt",
			spec:       Spec{Skills: []string{"a", "b"}},
			reports:    []SkillLoadReport{loaded("a", "b")},
			wantTyped:  "do the task",
			wantOffset: true,
			elapsed:    zero,
		},
		{
			name:      "a line appended after the last load turn end lies before the prompt offset",
			spec:      Spec{Skills: []string{"a"}},
			reports:   []SkillLoadReport{loaded("a")},
			wantTyped: "do the task",
			afterClassify: func(t *testing.T, eventsPath string) {
				f, err := os.OpenFile(eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if _, err := f.WriteString("START\n"); err != nil {
					t.Fatal(err)
				}
			},
			wantOffset: true,
			elapsed:    zero,
		},
		{
			name:       "unknown skill is skipped at once with no retry",
			spec:       Spec{Skills: []string{"ghost", "b"}},
			reports:    []SkillLoadReport{{Verified: true, Loaded: []string{"b"}, Unknown: []string{"ghost"}}},
			wantTyped:  "do the task",
			wantSkips:  1,
			wantLogs:   []string{"skill=ghost", "cause=unknown"},
			wantOffset: true,
			elapsed:    zero,
		},
		{
			name:       "missing skill is retried once, naming only it",
			spec:       Spec{Skills: []string{"a", "b"}},
			reports:    []SkillLoadReport{{Verified: true, Loaded: []string{"a"}, Missing: []string{"b"}}, loaded("b")},
			wantTyped:  "LOAD:b|do the task",
			wantOffset: true,
			elapsed:    zero,
		},
		{
			name:       "skill still missing after the retry is skipped",
			spec:       Spec{Skills: []string{"a", "b"}},
			reports:    []SkillLoadReport{{Verified: true, Loaded: []string{"a"}, Missing: []string{"b"}}, {Verified: true, Missing: []string{"b"}}},
			wantTyped:  "LOAD:b|do the task",
			wantSkips:  1,
			wantLogs:   []string{"skill=b", "cause=\"not loaded\""},
			wantOffset: true,
			elapsed:    zero,
		},
		{
			name:       "unverified first turn confirms with no retry",
			spec:       Spec{Skills: []string{"a", "b"}},
			reports:    []SkillLoadReport{{}},
			wantTyped:  "do the task",
			wantLogs:   []string{"skill load unverified"},
			wantOffset: true,
			elapsed:    zero,
		},
		{
			name:       "unverified retry confirms with no further turn",
			spec:       Spec{Skills: []string{"a", "b"}},
			reports:    []SkillLoadReport{{Verified: true, Loaded: []string{"a"}, Missing: []string{"b"}}, {}},
			wantTyped:  "LOAD:b|do the task",
			wantLogs:   []string{"skill load unverified"},
			wantOffset: true,
			elapsed:    zero,
		},
		{
			name:      "first turn that never ends is skipped at the timeout with no retry",
			spec:      Spec{Skills: []string{"slow", "b"}, SkillLoadTimeout: 50 * time.Millisecond},
			hangs:     []int{0},
			wantTyped: "do the task",
			wantSkips: 2,
			wantLogs:  []string{"cause=timeout"},
			elapsed:   atLeastTimeout,
		},
		{
			name:       "the hook state's idle reading after the load turn sends the prompt into a pane the pane fallback refuses",
			spec:       Spec{Skills: []string{"a"}},
			reports:    []SkillLoadReport{loaded("a")},
			wantTyped:  "do the task",
			wantOffset: true,
			elapsed:    zero,
			hookState:  true,
		},
		{
			name:      "pane that dies during a load turn is a died startup",
			spec:      Spec{Skills: []string{"a", "b"}},
			dies:      []int{0},
			wantTyped: "",
			wantDied:  true,
			elapsed:   zero,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.Capture(t)
			run, reed, elapsed, err := skillStartFixtureWith(t, reedengine.Strand{GUID: "strand-1"}, tt.spec, tt.reports, tt.hangs, tt.dies, func(reed *skillReed, engine *skillFakeEngine) {
				reed.Screen = "the ready screen"
				engine.HookState = tt.hookState
				if tt.afterClassify != nil {
					engine.OnClassify = func() { tt.afterClassify(t, reed.EventsPath()) }
				}
			})
			if tt.wantDied {
				if !errors.Is(err, ErrNotStarted) {
					t.Fatalf("Start() error = %v; want one wrapping ErrNotStarted", err)
				}
				// The provider was ready before the pane died, so the recorded ready screen is no diagnosis.
				if len(tt.dies) > 0 && strings.Contains(err.Error(), "The pane's last lines:") {
					t.Errorf("Start() error = %v; want no pane tail after a ready start", err)
				}
				// The death is loadSkillTurn's after a ready startup, not the startup probe's.
				if len(tt.dies) > 0 {
					record, _, rerr := loadRunState(filepath.Dir(reed.EventsPath()))
					if rerr != nil || !record.Started {
						t.Errorf("run record Started = %v (err %v); want true", record.Started, rerr)
					}
				}
			} else if err != nil {
				t.Fatalf("Start() error = %v", err)
			}
			if got := strings.Join(typedTexts(reed), "|"); got != tt.wantTyped {
				t.Errorf("typed = %q; want %q", got, tt.wantTyped)
			}
			if got := strings.Count(buf.String(), "skill skipped"); got != tt.wantSkips {
				t.Errorf("skill skipped warnings = %d; want %d; log:\n%s", got, tt.wantSkips, buf.String())
			}
			for _, want := range tt.wantLogs {
				if !strings.Contains(buf.String(), want) {
					t.Errorf("log lacks %q; log:\n%s", want, buf.String())
				}
			}
			switch tt.elapsed {
			case atLeastTimeout:
				if elapsed < tt.spec.SkillLoadTimeout {
					t.Errorf("virtual elapsed = %s; want at least the %s timeout", elapsed, tt.spec.SkillLoadTimeout)
				}
			case zero:
				if elapsed != 0 {
					t.Errorf("virtual elapsed = %s; want 0 — a settled turn must not wait out the timeout", elapsed)
				}
			default:
				t.Fatalf("elapsed expectation %q is not one of the declared constants", tt.elapsed)
			}
			if !tt.wantOffset {
				return
			}
			// Every load turn end lies behind the run's own read offset,
			// so Wait never classifies one.
			info, err := os.Stat(run.state.EventsPath)
			if err != nil {
				t.Fatal(err)
			}
			if run.offset != info.Size() || run.offset == 0 {
				t.Errorf("offset = %d; want the events file's size %d", run.offset, info.Size())
			}
			// run.json carries the same offset, so a reader that never Waits on this Run starts past the load turns too.
			persisted, _, err := loadRunState(run.runDir)
			if err != nil {
				t.Fatal(err)
			}
			if persisted.PromptOffset != run.offset {
				t.Errorf("persisted PromptOffset = %d; want %d", persisted.PromptOffset, run.offset)
			}
		})
	}
}

// TestStartup_LoadTurnAPIError does not call t.Parallel: it asserts on the logger output,
// which is process-global.
func TestStartup_LoadTurnAPIError(t *testing.T) {
	tiergate.Require(t, 0)
	const (
		failed = "APIERR:overloaded"
		marked = "STOP:API Error"
	)
	loaded := func(skills ...string) SkillLoadReport { return SkillLoadReport{Verified: true, Loaded: skills} }
	cappedTurns := cappedLoadTurnEnds()
	var cappedHold time.Duration
	for i, backoff := 0, apiErrorRetryBackoff; i < loadHoldMaxAPIErrors-1; i++ {
		cappedHold += backoff
		backoff = min(2*backoff, loadHoldBackoffCeiling)
	}
	tests := []struct {
		name         string
		spec         Spec
		reports      []SkillLoadReport
		turnEnds     map[int]string
		lateEnds     map[int]int
		carries      map[int]carriedTurn
		loadSendErrs []error
		notifyErr    error
		interrupted  bool
		hangs        []int
		dies         []int
		apiErrorLine string
		wantTyped    string
		wantSkips    int
		// wantHeld is the least virtual time the start took and the run's deadline moved, zero for a start that fails.
		// A start that succeeds takes less than wantHeld plus one apiErrorRetryBackoff,
		// so a back-off longer than the scheduled one fails the row.
		wantHeld    time.Duration
		wantNotices int
		wantFailed  bool
		wantOutcome string
		// wantFailedAfter is the least virtual time a failing start took, zero when the start waited out no hold.
		// A non-zero value also bounds it from above:
		// the start fails before wantFailedAfter plus one apiErrorRetryBackoff.
		wantFailedAfter time.Duration
		wantHoldOver    bool
		// wantErrText is a text a failing start's error carries, empty for none checked.
		wantErrText string
		// wantNoticeContains is a text the parent's first notice carries, empty for none checked.
		wantNoticeContains string
	}{
		{
			name:      "a turn the API ended runs again after the back-off and the prompt follows it",
			spec:      Spec{Skills: []string{"a"}},
			reports:   []SkillLoadReport{loaded("a")},
			turnEnds:  map[int]string{0: failed},
			wantTyped: "LOAD:a|do the task",
			wantHeld:  apiErrorRetryBackoff,
		},
		{
			name:      "a turn past its timeout that then ends on an API error skips nothing",
			spec:      Spec{Skills: []string{"a"}, SkillLoadTimeout: 50 * time.Millisecond},
			reports:   []SkillLoadReport{loaded("a")},
			turnEnds:  map[int]string{0: failed},
			lateEnds:  map[int]int{0: 8},
			wantTyped: "LOAD:a|do the task",
			wantHeld:  apiErrorRetryBackoff,
		},
		{
			name:      "an open turn past its timeout that then ends loads its skills and the prompt follows",
			spec:      Spec{Skills: []string{"a"}, SkillLoadTimeout: 50 * time.Millisecond},
			reports:   []SkillLoadReport{loaded("a")},
			lateEnds:  map[int]int{0: 8},
			wantTyped: "do the task",
		},
		{
			name:         "a turn end the transcript marks an API error counts as one",
			spec:         Spec{Skills: []string{"a"}},
			reports:      []SkillLoadReport{loaded("a")},
			turnEnds:     map[int]string{0: marked},
			apiErrorLine: marked,
			wantTyped:    "LOAD:a|do the task",
			wantHeld:     apiErrorRetryBackoff,
		},
		{
			name:        "each further API error doubles the wait and the parent hears once",
			spec:        Spec{Skills: []string{"a"}},
			reports:     []SkillLoadReport{loaded("a")},
			turnEnds:    map[int]string{0: failed, 1: failed, 2: failed},
			wantTyped:   "LOAD:a|LOAD:a|LOAD:a|do the task",
			wantHeld:    7 * apiErrorRetryBackoff,
			wantNotices: 1,
		},
		{
			name:        "a retry turn the API ended spends no retry",
			spec:        Spec{Skills: []string{"a", "b"}},
			reports:     []SkillLoadReport{{Verified: true, Loaded: []string{"a"}, Missing: []string{"b"}}, loaded("b")},
			turnEnds:    map[int]string{1: failed},
			wantTyped:   "LOAD:b|LOAD:b|do the task",
			wantHeld:    apiErrorRetryBackoff,
			wantNotices: 0,
		},
		{
			name:         "a pane that dies during the hold is a died startup",
			spec:         Spec{Skills: []string{"a"}},
			turnEnds:     map[int]string{0: failed},
			dies:         []int{1},
			wantTyped:    "LOAD:a",
			wantFailed:   true,
			wantOutcome:  "died",
			wantHoldOver: true,
		},
		{
			name:            "an open turn that never ends fails the start at the run deadline and types no prompt",
			spec:            Spec{Skills: []string{"a"}, SkillLoadTimeout: 50 * time.Millisecond},
			hangs:           []int{0},
			wantFailed:      true,
			wantOutcome:     "timeout",
			wantFailedAfter: time.Hour,
		},
		{
			name:            "an open turn after a hold fails the start at the deadline the hold moved",
			spec:            Spec{Skills: []string{"a"}},
			turnEnds:        map[int]string{0: failed},
			hangs:           []int{1},
			wantTyped:       "LOAD:a",
			wantFailed:      true,
			wantOutcome:     "timeout",
			wantFailedAfter: time.Hour + apiErrorRetryBackoff,
			wantHoldOver:    true,
		},
		{
			name:        "an open turn the operator interrupted is skipped at once and the prompt follows",
			spec:        Spec{Skills: []string{"a"}, SkillLoadTimeout: 50 * time.Millisecond},
			hangs:       []int{0},
			interrupted: true,
			wantTyped:   "do the task",
			wantSkips:   1,
		},
		{
			name:      "a turn start read during the back-off takes the place of the typed load",
			spec:      Spec{Skills: []string{"a"}},
			reports:   []SkillLoadReport{loaded("a")},
			turnEnds:  map[int]string{0: failed},
			carries:   map[int]carriedTurn{0: {startAfter: 2, endAfter: 3}},
			wantTyped: "do the task",
			wantHeld:  apiErrorRetryBackoff,
		},
		{
			name:         "a busy session moves the typed load to the next doubled back-off",
			spec:         Spec{Skills: []string{"a"}},
			reports:      []SkillLoadReport{loaded("a")},
			turnEnds:     map[int]string{0: failed},
			loadSendErrs: []error{fmt.Errorf("held: %w", ErrSessionBusy)},
			wantTyped:    "LOAD:a|do the task",
			wantHeld:     3 * apiErrorRetryBackoff,
		},
		{
			name:         "a typed load that fails for another reason is a died startup",
			spec:         Spec{Skills: []string{"a"}},
			turnEnds:     map[int]string{0: failed},
			loadSendErrs: []error{errors.New("reed is gone")},
			wantTyped:    "",
			wantFailed:   true,
			wantOutcome:  "died",
			wantHoldOver: true,
		},
		{
			name:        "the wait stops doubling at the ceiling",
			spec:        Spec{Skills: []string{"a"}},
			reports:     []SkillLoadReport{loaded("a")},
			turnEnds:    map[int]string{0: failed, 1: failed, 2: failed, 3: failed, 4: failed, 5: failed},
			wantTyped:   "LOAD:a|LOAD:a|LOAD:a|LOAD:a|LOAD:a|LOAD:a|do the task",
			wantHeld:    apiErrorRetryBackoff*(1+2+4+8) + 2*loadHoldBackoffCeiling,
			wantNotices: 1,
		},
		{
			name:               "the hold's last API error under the cap ends the start as an API outage naming the cap",
			spec:               Spec{Skills: []string{"a"}},
			turnEnds:           cappedTurns,
			wantTyped:          strings.TrimSuffix(strings.Repeat("LOAD:a|", loadHoldMaxAPIErrors-1), "|"),
			wantNotices:        1,
			wantFailed:         true,
			wantOutcome:        "api-error",
			wantFailedAfter:    cappedHold,
			wantHoldOver:       true,
			wantErrText:        fmt.Sprintf("failed %d skill-load turns, the cap on one start's hold of %d", loadHoldMaxAPIErrors, loadHoldMaxAPIErrors),
			wantNoticeContains: fmt.Sprintf("At %d API errors", loadHoldMaxAPIErrors),
		},
		{
			name:        "an interactive run holds with no notice",
			spec:        Spec{Skills: []string{"a"}, Interactive: true},
			reports:     []SkillLoadReport{loaded("a")},
			turnEnds:    map[int]string{0: failed, 1: failed},
			wantTyped:   "LOAD:a|LOAD:a|do the task",
			wantHeld:    3 * apiErrorRetryBackoff,
			wantNotices: 0,
		},
		{
			name:        "a notifier that fails does not fail the start",
			spec:        Spec{Skills: []string{"a"}},
			reports:     []SkillLoadReport{loaded("a")},
			turnEnds:    map[int]string{0: failed, 1: failed},
			notifyErr:   errors.New("queue full"),
			wantTyped:   "LOAD:a|LOAD:a|do the task",
			wantHeld:    3 * apiErrorRetryBackoff,
			wantNotices: 1,
		},
		{
			name:         "a turn end marking the model rejected ends the start with no load typed again",
			spec:         Spec{Skills: []string{"a"}},
			turnEnds:     map[int]string{0: "REJECT:model_not_found"},
			wantTyped:    "",
			wantFailed:   true,
			wantOutcome:  "api-error",
			wantHoldOver: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.CaptureVerbose(t)
			var notices []string
			tt.spec.Timeout = time.Hour
			run, reed, elapsed, err := skillStartFixtureWith(t, reedengine.Strand{GUID: "strand-1"}, tt.spec, tt.reports, tt.hangs, tt.dies, func(reed *skillReed, engine *skillFakeEngine) {
				reed.Screen = "the ready screen"
				reed.TurnEnds = tt.turnEnds
				reed.LateEnds = tt.lateEnds
				reed.Carries = tt.carries
				reed.LoadSendErrs = tt.loadSendErrs
				reed.OpenTurns = true
				reed.Notifier = func(line string) error {
					notices = append(notices, line)
					return tt.notifyErr
				}
				engine.HookState = true
				engine.Interrupted = tt.interrupted
				engine.APIErrorLine = tt.apiErrorLine
			})
			if got := strings.Join(typedTexts(reed), "|"); got != tt.wantTyped {
				t.Errorf("typed = %q; want %q", got, tt.wantTyped)
			}
			if got := strings.Count(buf.String(), "skill skipped"); got != tt.wantSkips {
				t.Errorf("skill skipped warnings = %d; want %d; log:\n%s", got, tt.wantSkips, buf.String())
			}
			if len(notices) != tt.wantNotices {
				t.Errorf("notices = %q; want %d", notices, tt.wantNotices)
			}
			if tt.wantNoticeContains != "" && (len(notices) == 0 || !strings.Contains(notices[0], tt.wantNoticeContains)) {
				t.Errorf("notices = %q; want the first to carry %q", notices, tt.wantNoticeContains)
			}
			if tt.wantFailed {
				if !errors.Is(err, ErrNotStarted) {
					t.Fatalf("Start() error = %v; want one wrapping ErrNotStarted", err)
				}
				if want := `outcome "` + tt.wantOutcome + `"`; !strings.Contains(err.Error(), want) {
					t.Errorf("Start() error = %v; want it to name %s", err, want)
				}
				if !strings.Contains(err.Error(), tt.wantErrText) {
					t.Errorf("Start() error = %v; want it to carry %q", err, tt.wantErrText)
				}
				if elapsed < tt.wantFailedAfter {
					t.Errorf("virtual elapsed = %s; want at least %s", elapsed, tt.wantFailedAfter)
				}
				if limit := tt.wantFailedAfter + apiErrorRetryBackoff; tt.wantFailedAfter > 0 && elapsed >= limit {
					t.Errorf("virtual elapsed = %s; want less than %s", elapsed, limit)
				}
				if got := strings.Contains(buf.String(), "load turn hold over"); got != tt.wantHoldOver {
					t.Errorf("log holds the hold-over line = %v; want %v; log:\n%s", got, tt.wantHoldOver, buf.String())
				}
				return
			}
			if err != nil {
				t.Fatalf("Start() error = %v", err)
			}
			if elapsed < tt.wantHeld {
				t.Errorf("virtual elapsed = %s; want at least %s", elapsed, tt.wantHeld)
			}
			if limit := tt.wantHeld + apiErrorRetryBackoff; elapsed >= limit {
				t.Errorf("virtual elapsed = %s; want less than %s", elapsed, limit)
			}
			if moved := run.deadline.Sub(run.createdAt) - tt.spec.Timeout; moved < tt.wantHeld {
				t.Errorf("deadline moved %s; want at least %s", moved, tt.wantHeld)
			}
			// The prompt offset lies past every load turn, the re-typed ones included.
			// So Wait never reads one of them as the prompt's turn.
			info, err := os.Stat(run.state.EventsPath)
			if err != nil {
				t.Fatal(err)
			}
			if run.offset != info.Size() || run.offset == 0 {
				t.Errorf("offset = %d; want the events file's size %d", run.offset, info.Size())
			}
			persisted, _, err := loadRunState(run.runDir)
			if err != nil {
				t.Fatal(err)
			}
			if persisted.PromptOffset != run.offset {
				t.Errorf("persisted PromptOffset = %d; want %d", persisted.PromptOffset, run.offset)
			}
		})
	}
}

func TestRun_LoadTurnModelRejectedEndsTheStart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	base := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)}
	engine := &skillFakeEngine{
		fakeEngine: &fakeEngine{
			PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1", PromptLine: "do the task"},
			StartupScript: []StartupState{StartupReady},
		},
		Timeout: time.Minute,
	}
	engine.PrepareHook = func(runDir string) {
		if err := os.WriteFile(filepath.Join(runDir, eventsFileName), []byte("SESSIONSTART:startup\n"), 0o644); err != nil {
			t.Errorf("seed the events file: %v", err)
		}
	}
	reed := &skillReed{fakeReed: base, Hangs: map[int]bool{}, Dies: map[int]bool{}, TurnEnds: map[int]string{0: "REJECT:model_not_found"}}
	fx := newFixture(t, reed, &hookStateSkillEngine{skillFakeEngine: engine}, withConfig(fastConfig), withClock(newFakeClock(time.Now())))
	reed.EventsPath = func() string { return filepath.Join(soleStartupRunDir(t, fastConfig, fx.Anchor), eventsFileName) }

	result, err := fx.Runner.Run(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}, Skills: []string{"a"}})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if result.Outcome != OutcomeAPIError || result.APIError != "model_not_found" || !result.NotStarted {
		t.Errorf("Run() outcome, API error, not started = %q, %q, %v; want %q, %q, true", result.Outcome, result.APIError, result.NotStarted, OutcomeAPIError, "model_not_found")
	}
	if got := typedTexts(reed); len(got) != 0 {
		t.Errorf("typed = %q; want nothing", got)
	}
	if len(base.RemoveStrandCalls) != 1 {
		t.Errorf("RemoveStrand calls = %d; want 1", len(base.RemoveStrandCalls))
	}
}

// cappedNewestErrorText is the error text of the last API-error turn end that cappedLoadTurnEnds scripts.
const cappedNewestErrorText = "overloaded, newest"

// cappedLoadTurnEnds scripts an API error on each of the first loadHoldMaxAPIErrors load turns.
// The last one carries cappedNewestErrorText.
func cappedLoadTurnEnds() map[int]string {
	turns := map[int]string{}
	for i := 0; i < loadHoldMaxAPIErrors; i++ {
		turns[i] = "APIERR:overloaded"
	}
	turns[loadHoldMaxAPIErrors-1] = "APIERR:" + cappedNewestErrorText
	return turns
}

func TestRun_LoadTurnCappedHold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// outputWritten makes the agent's output file exist by the time the start reads its API errors.
		outputWritten bool
		wantOutcome   Outcome
		wantAPIError  string
	}{
		{"a capped hold ends the run naming the newest error", false, OutcomeAPIError, cappedNewestErrorText},
		{"a capped hold with every output file present returns the run", true, OutcomeDone, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)}
			engine := &skillFakeEngine{
				fakeEngine: &fakeEngine{
					PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1", PromptLine: "do the task"},
					StartupScript: []StartupState{StartupReady},
				},
				Timeout: time.Minute,
			}
			output := filepath.Join(t.TempDir(), "out.md")
			engine.PrepareHook = func(runDir string) {
				if err := os.WriteFile(filepath.Join(runDir, eventsFileName), []byte("SESSIONSTART:startup\n"), 0o644); err != nil {
					t.Errorf("seed the events file: %v", err)
				}
				if tt.outputWritten {
					if err := os.WriteFile(output, []byte("done"), 0o644); err != nil {
						t.Errorf("write the output file: %v", err)
					}
				}
			}
			reed := &skillReed{fakeReed: base, Hangs: map[int]bool{}, Dies: map[int]bool{}, TurnEnds: cappedLoadTurnEnds(), OpenTurns: true}
			fx := newFixture(t, reed, &hookStateSkillEngine{skillFakeEngine: engine}, withConfig(fastConfig), withClock(newFakeClock(time.Now())))
			reed.EventsPath = func() string { return filepath.Join(soleStartupRunDir(t, fastConfig, fx.Anchor), eventsFileName) }

			result, err := fx.Runner.Run(Spec{Prompt: "x", OutputFiles: []string{output}, Skills: []string{"a"}, Timeout: time.Hour})
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			if result.Outcome != tt.wantOutcome || result.APIError != tt.wantAPIError {
				t.Errorf("Run() outcome, API error = %q, %q; want %q, %q", result.Outcome, result.APIError, tt.wantOutcome, tt.wantAPIError)
			}
			if result.NotStarted != (tt.wantOutcome == OutcomeAPIError) {
				t.Errorf("Run() not started = %v; want %v", result.NotStarted, tt.wantOutcome == OutcomeAPIError)
			}
		})
	}
}

func TestStartup_SkillsRefusedWithoutSkillLoader(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)}
	engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "s"}, StartupScript: []StartupState{StartupReady}}
	fx := newFixture(t, reed, engine, withConfig(fastConfig))
	_, err := fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}, Skills: []string{"a"}})
	if err == nil || !strings.Contains(err.Error(), "SkillLoader") {
		t.Fatalf("Start() error = %v; want one naming SkillLoader", err)
	}
	if len(reed.AddStrandCalls) != 0 {
		t.Error("a strand was added; the refusal must come before any run exists")
	}
	if _, statErr := os.Stat(fx.RunRoot); !os.IsNotExist(statErr) {
		t.Errorf("run root exists (%v); want no run directory", statErr)
	}
}

// startSendEngine is skillFakeEngine plus the idle reading, an input-box reader and session signals;
// so start's sends can be made busy or unlandable.
// IdleSession answers idle for every capture, InputBoxText answers box and runs onRead first;
// "START" is a turn start.
type startSendEngine struct {
	*skillFakeEngine

	idle bool
	// idleWhen, when set, answers the idle reading in place of idle.
	idleWhen func() bool
	box      string
	onRead   func()
}

func (e *startSendEngine) ContextTokens(Event) ContextReading { return ContextReading{} }
func (e *startSendEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	return CompactionBoundary{}, false
}
func (e *startSendEngine) IdleSession(string) bool {
	if e.idleWhen != nil {
		return e.idleWhen()
	}
	return e.idle
}
func (e *startSendEngine) PaneTooShort(string) bool                  { return false }
func (e *startSendEngine) ClearSessionSequence() []PaneInput         { return nil }
func (e *startSendEngine) ReloadPluginsSequence() []PaneInput        { return nil }
func (e *startSendEngine) CompactSessionSequence(string) []PaneInput { return nil }
func (e *startSendEngine) SubmitSettle() time.Duration               { return 100 * time.Millisecond }
func (e *startSendEngine) TypeSequence(text string) []PaneInput      { return []PaneInput{{Text: text}} }
func (e *startSendEngine) InputBoxText(string) (text string, ok bool) {
	if e.onRead != nil {
		e.onRead()
	}
	return e.box, true
}
func (e *startSendEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	var signals []SessionSignal
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "START" {
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart})
		}
	}
	return signals, len(data)
}

var (
	_ SessionCycler       = (*startSendEngine)(nil)
	_ InputBoxReader      = (*startSendEngine)(nil)
	_ SessionSignalParser = (*startSendEngine)(nil)
)

// startPasteEngine is a startSendEngine that takes pastes, whose Enter submits them.
type startPasteEngine struct {
	*startSendEngine
}

func (e *startPasteEngine) PasteSubmits() bool                   { return true }
func (e *startPasteEngine) OwnPastePlaceholder(_, _ string) bool { return false }

// brokenRunRecordReed is a skillReed that, once a load turn is typed, replaces run.json with a non-empty directory,
// so the next save of the record fails.
type brokenRunRecordReed struct {
	*skillReed
}

func (r *brokenRunRecordReed) SendText(guid, text string, submit bool) error {
	if err := r.skillReed.SendText(guid, text, submit); err != nil {
		return err
	}
	if !strings.HasPrefix(text, "LOAD:") {
		return nil
	}
	record := filepath.Join(filepath.Dir(r.EventsPath()), runStateFileName)
	if err := os.Remove(record); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(record, "blocker"), 0o755); err != nil {
		return err
	}
	return nil
}

// TestStartup_SendFailuresTearDown pins that a send failing past AddStrand tears the run down as not started:
// the error wraps ErrNotStarted and the send's own sentinel, the strand is removed and the record reads died.
// A failed prompt delivery saves the pane at the failure as the startup capture.
// A prompt that fails ErrSubmissionNotLanded landed late when a turn start lands past the pre-send offset;
// and start returns the run.
// A prompt held busy for one whole send window is sent again, typed once, and start returns the run.
// A prompt held busy on every send fails the start after startPromptBusyRetries more sends and types nothing.
// One whose run deadline ends inside the first wait is not sent again.
// The saved capture is the styled pane for an engine that reads a styled capture.
// It is the boot capture when the failure capture itself fails.
func TestStartup_SendFailuresTearDown(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const prompt = "do the task"
	const bootScreen = "BOOT SCREEN"
	skillMissing := []SkillLoadReport{{Verified: true, Missing: []string{"a"}}}
	tests := []struct {
		name  string
		skill bool
		// reports scripts each load turn's classification; skill-load rows name the skill missing, so the retry turn is typed.
		reports []SkillLoadReport
		// idle is what the idle reading answers.
		idle bool
		// box is what the input box holds throughout.
		box string
		// breakRecord replaces run.json after the load turn, so the prompt-offset persist fails.
		breakRecord bool
		// startOnWindowClose appends a turn start once the submit window has closed.
		startOnWindowClose bool
		// active scripts the operator-activity answers of the fake reed.
		active []bool
		// paste gives the engine the paste path.
		paste bool
		// busyFor holds the idle reading not idle for this long from its first reading, then idle.
		busyFor time.Duration
		// timeout is Spec.Timeout, left at its default when zero.
		timeout time.Duration
		// styled makes the engine read a styled capture, and is what a styled capture shows.
		styled string
		// failCaptureAfter makes every plain capture fail from this long after the start.
		failCaptureAfter time.Duration
		wantIs           []error
		wantStarted      bool
		// wantPromptTypings, when non-zero, is how many times the prompt is typed.
		wantPromptTypings int
		// wantWaits, when non-zero, is how many idle waits the start made.
		wantWaits int
		// wantNoSend asserts the prompt was neither typed nor pasted.
		wantNoSend bool
		// wantPastes, when non-zero, is how many times the prompt is pasted.
		wantPastes int
		// wantCaptureHolds, when set, is text the saved startup capture holds.
		wantCaptureHolds string
		// wantCaptureLacks, when set, is text the saved startup capture does not hold.
		wantCaptureLacks string
		// wantDiedRecord is false when the record itself is made unwritable.
		wantDiedRecord bool
		// wantOneTail asserts the pane's last lines appear once in the error: the cause carries them and the teardown adds none.
		wantOneTail bool
		// wantHeldNotice is true when the start prompt stays held busy, so the parent gets one notice naming the strand;
		// every other row sends no notice.
		wantHeldNotice bool
		// wantHeldReason is the literal delimited reason the held-start notice carries, checked when wantHeldNotice is set.
		wantHeldReason string
		// interactive sets Spec.Interactive.
		interactive bool
	}{
		{name: "a skill-load send that stays busy", skill: true, reports: skillMissing, idle: false, wantIs: []error{ErrNotStarted, ErrSessionBusy}, wantDiedRecord: true, wantOneTail: true},
		{name: "a prompt delivery that does not land", idle: true, box: prompt, wantIs: []error{ErrNotStarted, ErrSubmissionNotLanded}, wantDiedRecord: true, wantCaptureHolds: prompt},
		{name: "a skill load held past the send window by an active operator", skill: true, reports: skillMissing, idle: true, active: []bool{true}, wantIs: []error{ErrNotStarted, ErrSessionBusy}, wantDiedRecord: true},
		{name: "a prompt delivery held past the send window by an active operator", idle: true, active: []bool{true}, wantIs: []error{ErrNotStarted, ErrSessionBusy}, wantDiedRecord: true, wantHeldNotice: true, wantHeldReason: "because «the operator typed in this pane within the last "},
		{name: "a prompt delivery that finds a foreign box", idle: true, box: "somebody else's draft", paste: true, wantIs: []error{ErrNotStarted, ErrSessionBusy}, wantDiedRecord: true, wantPastes: 1},
		{name: "a prompt-offset persist that fails", skill: true, reports: skillMissing, idle: true, breakRecord: true, wantIs: []error{ErrNotStarted}},
		{name: "an unlanded prompt followed by a turn start landed late", idle: true, box: prompt, startOnWindowClose: true, wantStarted: true},
		{name: "a prompt held busy for one send window is sent again", busyFor: sendReadyTimeout(fastConfig) + time.Second, wantStarted: true, wantPromptTypings: 1, wantWaits: 2},
		{name: "a prompt that stays busy is sent again up to the retry cap", wantIs: []error{ErrNotStarted, ErrSessionBusy}, wantDiedRecord: true, wantWaits: startPromptBusyRetries + 1, wantNoSend: true, wantHeldNotice: true, wantHeldReason: "because «the pane is not idle»."},
		{name: "an interactive run whose prompt stays busy sends no notice", interactive: true, wantIs: []error{ErrNotStarted, ErrSessionBusy}, wantDiedRecord: true, wantWaits: startPromptBusyRetries + 1, wantNoSend: true},
		{name: "a busy prompt send past the run's deadline is not sent again", timeout: sendReadyTimeout(fastConfig) / 2, wantIs: []error{ErrNotStarted, ErrSessionBusy}, wantDiedRecord: true, wantWaits: 1, wantNoSend: true, wantHeldNotice: true, wantHeldReason: "because «the pane is not idle»."},
		{name: "a failed prompt delivery saves the styled pane for an engine that reads one", idle: true, box: prompt, styled: "STYLED PANE", wantIs: []error{ErrNotStarted, ErrSubmissionNotLanded}, wantDiedRecord: true, wantCaptureHolds: "STYLED PANE", wantCaptureLacks: prompt},
		{name: "a failure capture that fails keeps the boot capture", failCaptureAfter: time.Second, wantIs: []error{ErrNotStarted, ErrSessionBusy}, wantDiedRecord: true, wantCaptureHolds: bootScreen, wantHeldNotice: true, wantHeldReason: "because «the pane could not be captured: pane gone"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true), ActiveQueue: tt.active}
			engine := &startSendEngine{
				skillFakeEngine: &skillFakeEngine{
					fakeEngine: &fakeEngine{
						PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1", PromptLine: prompt},
						StartupScript: []StartupState{StartupReady},
					},
					Timeout: time.Minute,
					Reports: tt.reports,
				},
				idle: tt.idle,
				box:  tt.box,
			}
			skills := &skillReed{fakeReed: base, Hangs: map[int]bool{}, Dies: map[int]bool{}, Screen: bootScreen}
			clock := newFakeClock(time.Now())
			var reed ReedOps = skills
			if tt.breakRecord {
				reed = &brokenRunRecordReed{skillReed: skills}
			}
			if tt.styled != "" || tt.failCaptureAfter > 0 {
				scripted := &captureReed{skillReed: skills, styled: tt.styled, clock: clock}
				if tt.failCaptureAfter > 0 {
					scripted.failFrom = clock.Now().Add(tt.failCaptureAfter)
				}
				reed = scripted
			}
			idleAnswer := func() bool { return tt.idle }
			if tt.busyFor > 0 {
				var firstReading time.Time
				idleAnswer = func() bool {
					if firstReading.IsZero() {
						firstReading = clock.Now()
					}
					return clock.Now().Sub(firstReading) >= tt.busyFor
				}
			}
			// An idle wait sleeps between its own readings, so a reading made at the instant of the one before it opens a new wait.
			waits, readings := 0, 0
			var lastReading time.Time
			engine.idleWhen = func() bool {
				now := clock.Now()
				if readings == 0 || now.Equal(lastReading) {
					waits++
				}
				readings++
				lastReading = now
				return idleAnswer()
			}
			var runEngine Engine = engine
			if tt.paste {
				runEngine = &startPasteEngine{engine}
			}
			if tt.styled != "" {
				runEngine = &styledStartSendEngine{engine}
			}
			fx := newFixture(t, reed, runEngine, withConfig(fastConfig), withClock(clock))
			var notices []string
			fx.Runner.SetNotifier(func(line string) error {
				notices = append(notices, line)
				return nil
			})
			skills.EventsPath = func() string { return filepath.Join(soleStartupRunDir(t, fastConfig, fx.Anchor), eventsFileName) }
			if tt.startOnWindowClose {
				start := clock.Now()
				appended := false
				engine.onRead = func() {
					if appended || clock.Now().Sub(start) < submitConfirmTimeout(fastConfig) {
						return
					}
					appended = true
					f, err := os.OpenFile(skills.EventsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
					if err != nil {
						t.Errorf("open events: %v", err)
						return
					}
					defer f.Close()
					if _, err := f.WriteString("START\n"); err != nil {
						t.Errorf("append turn start: %v", err)
					}
				}
			}
			spec := Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}, Timeout: tt.timeout, Interactive: tt.interactive}
			if tt.skill {
				spec.Skills = []string{"a"}
			}

			run, err := fx.Runner.Start(spec)

			if tt.wantWaits > 0 && waits != tt.wantWaits {
				t.Errorf("idle waits = %d; want %d", waits, tt.wantWaits)
			}
			heldNotices := 0
			for _, notice := range notices {
				if strings.Contains(notice, "Agent strand-1 never took its start prompt") {
					heldNotices++
				}
			}
			wantNotices := 0
			if tt.wantHeldNotice {
				wantNotices = 1
			}
			if heldNotices != wantNotices || len(notices) != wantNotices {
				t.Errorf("notices = %q; want %d naming strand-1's held start prompt", notices, wantNotices)
			}
			if tt.wantHeldNotice && len(notices) == 1 && !strings.Contains(notices[0], tt.wantHeldReason) {
				t.Errorf("notice = %q; want it to hold %q", notices[0], tt.wantHeldReason)
			}
			if tt.wantStarted {
				if err != nil || run == nil {
					t.Fatalf("Start() = %v, %v; want the run started", run, err)
				}
				if len(base.RemoveStrandCalls) != 0 {
					t.Errorf("RemoveStrandCalls = %+v; want none", base.RemoveStrandCalls)
				}
				if tt.wantPromptTypings > 0 {
					typings := 0
					for _, call := range base.SendTextCalls {
						if call.Text == prompt {
							typings++
						}
					}
					if typings != tt.wantPromptTypings {
						t.Errorf("prompt typed %d times; want %d", typings, tt.wantPromptTypings)
					}
				}
				return
			}
			if run != nil {
				t.Errorf("Start() run = %+v; want nil", run)
			}
			for _, want := range tt.wantIs {
				if !errors.Is(err, want) {
					t.Errorf("Start() error = %v; want one wrapping %v", err, want)
				}
			}
			if len(base.RemoveStrandCalls) != 1 {
				t.Errorf("RemoveStrandCalls = %+v; want exactly one", base.RemoveStrandCalls)
			}
			typings, pastes := 0, 0
			for _, call := range base.SendTextCalls {
				if call.Text == prompt {
					typings++
				}
			}
			for _, call := range base.PasteSubmitCalls {
				if call.Text == prompt {
					pastes++
				}
			}
			if tt.wantNoSend && typings+pastes != 0 {
				t.Errorf("prompt typed %d and pasted %d times; want neither", typings, pastes)
			}
			if tt.wantPastes > 0 && pastes != tt.wantPastes {
				t.Errorf("prompt pasted %d times; want %d", pastes, tt.wantPastes)
			}
			if tt.wantOneTail {
				if got := strings.Count(err.Error(), "The pane's last lines:"); got != 1 {
					t.Errorf("Start() error has the pane's last lines %d times; want once: %v", got, err)
				}
			}
			if tt.wantCaptureHolds != "" {
				saved, readErr := os.ReadFile(filepath.Join(soleStartupRunDir(t, fastConfig, fx.Anchor), startupCaptureFileName))
				if readErr != nil {
					t.Fatalf("read the startup capture: %v", readErr)
				}
				if !strings.Contains(string(saved), tt.wantCaptureHolds) {
					t.Errorf("startup capture = %q; want it to hold %q", saved, tt.wantCaptureHolds)
				}
				if tt.wantCaptureLacks != "" && strings.Contains(string(saved), tt.wantCaptureLacks) {
					t.Errorf("startup capture = %q; want it not to hold %q", saved, tt.wantCaptureLacks)
				}
			}
			if !tt.wantDiedRecord {
				return
			}
			rs, found, rerr := loadRunState(soleStartupRunDir(t, fastConfig, fx.Anchor))
			if rerr != nil || !found {
				t.Fatalf("loadRunState: found=%v err=%v", found, rerr)
			}
			if rs.Outcome != string(OutcomeDied) {
				t.Errorf("loadRunState().Outcome = %q; want %q", rs.Outcome, OutcomeDied)
			}
		})
	}
}

// styledStartSendEngine is a startSendEngine whose box reading judges a styled capture, which it takes as plain as it is.
type styledStartSendEngine struct {
	*startSendEngine
}

func (e *styledStartSendEngine) PlainBoxCapture(styled string) string { return styled }

var _ StyledBoxReader = (*styledStartSendEngine)(nil)

// captureReed is a skillReed whose captures a row scripts.
// A non-empty styled is what CapturePaneStyled answers.
// A plain capture fails once the clock has reached a non-zero failFrom.
type captureReed struct {
	*skillReed
	styled   string
	clock    Clock
	failFrom time.Time
}

func (r *captureReed) CapturePane(guid string) (string, error) {
	if !r.failFrom.IsZero() && !r.clock.Now().Before(r.failFrom) {
		return "", errors.New("pane gone")
	}
	return r.skillReed.CapturePane(guid)
}

func (r *captureReed) CapturePaneStyled(guid string) (string, error) {
	if r.styled != "" {
		return r.styled, nil
	}
	return r.skillReed.CapturePaneStyled(guid)
}

// promptTurnStartReed is a skillReed whose typed prompt starts a turn when turnStarts is set.
// The turn start is what a provider's hook records on submit.
type promptTurnStartReed struct {
	*skillReed
	prompt     string
	turnStarts bool
}

func (r *promptTurnStartReed) SendText(guid, text string, submit bool) error {
	if err := r.skillReed.SendText(guid, text, submit); err != nil {
		return err
	}
	if r.turnStarts && text == r.prompt {
		return r.appendEvents("START\n")
	}
	return nil
}

// TestStart_RetypesAPromptLineThatStartedNoTurn pins the lost-prompt retype of a fresh start:
// the prompt line a start typed that no turn start follows within the submit window is typed once more.
// Wait does so while the run waits.
// A line whose turn starts is typed once.
func TestStart_RetypesAPromptLineThatStartedNoTurn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const prompt = "do the task"
	tests := []struct {
		name        string
		turnStarts  bool
		wantTypings int
	}{
		{name: "a line no turn follows is typed once more", wantTypings: 2},
		{name: "a line whose turn starts is typed once", turnStarts: true, wantTypings: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)}
			engine := &startSendEngine{
				skillFakeEngine: &skillFakeEngine{
					fakeEngine: &fakeEngine{
						PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1", PromptLine: prompt},
						StartupScript: []StartupState{StartupReady},
					},
					Timeout: time.Minute,
				},
				idle: true,
			}
			skills := &skillReed{fakeReed: base, Hangs: map[int]bool{}, Dies: map[int]bool{}}
			reed := &promptTurnStartReed{skillReed: skills, prompt: prompt, turnStarts: tt.turnStarts}
			fx := newFixture(t, reed, engine, withConfig(fastConfig), withClock(newFakeClock(time.Now())))
			skills.EventsPath = func() string { return filepath.Join(soleStartupRunDir(t, fastConfig, fx.Anchor), eventsFileName) }
			spec := Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}, Timeout: 3 * submitConfirmTimeout(fastConfig)}

			if _, err := fx.Runner.Run(spec); err != nil {
				t.Fatalf("Run() error = %v; want nil", err)
			}

			typings := 0
			for _, call := range base.SendTextCalls {
				if call.Text == prompt {
					typings++
				}
			}
			if typings != tt.wantTypings {
				t.Errorf("prompt typed %d times; want %d", typings, tt.wantTypings)
			}
		})
	}
}

// pausingReed is a skillReed that runs onAddStrand right after it adds the strand.
type pausingReed struct {
	*skillReed
	onAddStrand func()
}

func (r *pausingReed) AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error) {
	strand, err := r.skillReed.AddStrand(spec)
	if err == nil {
		r.onAddStrand()
	}
	return strand, err
}

// TestStart_PromptSendWaitsOutAPauseLongerThanTheRunTimeout pins the pause rule of a start's prompt send.
// A pause landing after the strand is added does not count against the run's timeout.
// The start types its prompt once the pause lifts, and returns the run.
func TestStart_PromptSendWaitsOutAPauseLongerThanTheRunTimeout(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const prompt = "do the task"
	const timeout = 30 * time.Second
	fc := newFakeClock(time.Now())
	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	resumeAt := fc.Now().Add(4 * timeout)
	clock := &scheduledClock{fakeClock: fc, actions: []*scheduledAction{{at: resumeAt, run: func() {
		_, err := pauserecord.Update(recordPath, resumeAt, func(record *pauserecord.Record) error {
			entry := record.Live[0]
			entry.ResumedAt = resumeAt
			record.Live = nil
			record.Resumed = append(record.Resumed, entry)
			return nil
		})
		if err != nil {
			t.Errorf("resume the pause: %v", err)
		}
	}}}}
	base := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)}
	engine := &startSendEngine{
		skillFakeEngine: &skillFakeEngine{
			fakeEngine: &fakeEngine{
				PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1", PromptLine: prompt},
				StartupScript: []StartupState{StartupReady},
			},
			Timeout: time.Minute,
		},
		idle: true,
	}
	skills := &skillReed{fakeReed: base, Hangs: map[int]bool{}, Dies: map[int]bool{}}
	reed := &pausingReed{skillReed: skills, onAddStrand: func() { addLiveEntry(t, recordPath, pauserecord.ScopeHub, fc.Now()) }}
	fx := newFixture(t, reed, engine, withConfig(fastConfig), withClock(clock))
	fx.Runner.SetPause(pauserecord.Geometry{RecordPath: recordPath, Slug: "slug"})
	skills.EventsPath = func() string { return filepath.Join(soleStartupRunDir(t, fastConfig, fx.Anchor), eventsFileName) }

	run, err := fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}, Timeout: timeout})

	if err != nil || run == nil {
		t.Fatalf("Start() = %v, %v; want the run started", run, err)
	}
	typings := 0
	for _, call := range base.SendTextCalls {
		if call.Text == prompt {
			typings++
		}
	}
	if typings != 1 {
		t.Errorf("prompt typed %d times; want once, after the pause lifted", typings)
	}
}

// TestRunner_AcceptStartupGate covers the seam that accepts a provider's startup gate on a live strand:
// a gate capture plays the engine's accept sequence with that same capture.
// A ready, pending or unlocatable-gate capture sends nothing.
// A strand with no run record is accepted through its live provider's engine.
// A damaged run record, a dead strand and a failing capture each return an error with nothing sent.
func TestRunner_AcceptStartupGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const gateCapture = "❯ No, exit\n  Yes, I trust this folder"
	tests := []struct {
		name          string
		startup       StartupState
		undismissable bool
		// recordless leaves the strand with no run record and names a second engine as its provider.
		recordless bool
		damaged    bool
		dead       bool
		captureErr error
		wantSent   bool
		wantErr    bool
	}{
		{name: "a trust gate is accepted", startup: StartupTrustPrompt, wantSent: true},
		{name: "a ready pane sends nothing", startup: StartupReady},
		{name: "a pending pane sends nothing", startup: StartupPending},
		{name: "a gate with no locatable accepting option sends nothing", startup: StartupTrustPrompt, undismissable: true},
		{name: "a strand with no run record is accepted through its provider's engine", startup: StartupTrustPrompt, recordless: true, wantSent: true},
		{name: "a run record that cannot be read is an error", startup: StartupTrustPrompt, damaged: true, wantErr: true},
		{name: "a dead strand is an error", startup: StartupTrustPrompt, dead: true, wantErr: true},
		{name: "a failing capture is an error", startup: StartupTrustPrompt, captureErr: errors.New("pane gone"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{StatusQueue: liveStrandStatus(!tt.dead), CaptureQueue: []string{gateCapture}, CaptureErr: tt.captureErr}
			first := &fakeEngine{StartupScript: []StartupState{tt.startup}}
			second := &fakeEngine{StartupScript: []StartupState{tt.startup}}
			var engine Engine = first
			if tt.undismissable {
				engine = &undismissableEngine{fakeEngine: first}
			}
			handler := first
			opts := []fixtureOpt{withStrand("strand-1")}
			if tt.recordless {
				reed.StatusQueue[0].Strands[0].Provider = "second"
				opts = []fixtureOpt{withEngines(NewEngineSet("first", map[string]Engine{"first": engine, "second": second}))}
				handler = second
			}
			fx := newFixture(t, reed, engine, opts...)
			if tt.damaged {
				if err := os.WriteFile(filepath.Join(fx.RunRoot, "run-1", runStateFileName), []byte("{"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			sent, err := fx.Runner.AcceptStartupGate("strand-1")
			if (err != nil) != tt.wantErr {
				t.Fatalf("AcceptStartupGate error = %v; want error %v", err, tt.wantErr)
			}
			if sent != tt.wantSent {
				t.Errorf("AcceptStartupGate sent = %v; want %v", sent, tt.wantSent)
			}
			var wantKeys []struct{ GUID, Key string }
			var wantCaptures []string
			if tt.wantSent {
				wantKeys = append(wantKeys, struct{ GUID, Key string }{"strand-1", "Enter"})
				wantCaptures = []string{gateCapture}
			}
			if !reflect.DeepEqual(reed.SendKeyCalls, wantKeys) {
				t.Errorf("SendKey calls = %+v; want %+v", reed.SendKeyCalls, wantKeys)
			}
			if tt.undismissable || tt.wantErr || tt.startup != StartupTrustPrompt {
				return
			}
			if got := handler.TrustDismissCaptures(); !reflect.DeepEqual(got, wantCaptures) {
				t.Errorf("TrustDismissCaptures = %v; want %v", got, wantCaptures)
			}
			if tt.recordless {
				if got := first.TrustDismissCaptures(); len(got) != 0 {
					t.Errorf("the default engine was handed %v; want only the provider's engine consulted", got)
				}
			}
		})
	}
}
