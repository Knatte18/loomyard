// dialog_test.go covers the notice Wait sends a parent for a dialog a run's pane shows past a bound.
// It pins when the notice is sent, how often, and the DialogNotifiedOffset it persists.

package shuttleengine

import (
	"cmp"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// dialogEnv is what a scripted step changes between two ticks.
type dialogEnv struct {
	appendEvents func(line string)
	reed         *fakeReed
	// resume ends the pause a covered row began with.
	resume func()
}

const (
	// dialogPaneNoBox is a pane with no caret, so the engine reads no input box.
	dialogPaneNoBox = "Do you want to proceed?\n1. Yes\n2. No"
	// dialogPaneBox is a pane showing an empty caret input box.
	dialogPaneBox = "❯ "
	// dialogTick is the clock jump per Sleep.
	dialogTick = 5 * time.Second
)

// TestWait_DialogNotice captures the process-global logger in every row.
// Neither it nor its rows may run in parallel.
func TestWait_DialogNotice(t *testing.T) {
	tiergate.Require(t, 0)
	const strandName = "lym:slug:driver"
	shell := []BackgroundTask{{Kind: BackgroundShell, ID: "sh-1", Label: "sleep 9999", Signal: SignalTranscript}}
	// steps[k] runs after the (k+1)th sleep, at (k+1)*dialogTick on the run clock.
	// It runs just before that tick's wait-loop pass.
	tests := []struct {
		name   string
		events string
		// noReader makes the engine parse session signals but read no input box.
		noReader   bool
		tooShort   bool
		outstand   []BackgroundTask
		interact   bool
		quiet      bool
		noNotifier bool
		strand     string
		// covered tells the runner that a live hub entry covers the run's pause record until a step calls env.resume.
		covered bool
		// dialogOffset is the persisted DialogNotifiedOffset the run starts with.
		dialogOffset int64
		failCapture  bool
		steps        map[int]func(env *dialogEnv)
		// deferral builds the run's Spec.HoldDeferral from the time elapsed since Wait began.
		deferral func(elapsed func() time.Duration) func() bool
		// wantAt holds each dialog notice's elapsed time; wantPersisted holds the DialogNotifiedOffset at each notifier call.
		wantAt        []time.Duration
		wantPersisted []int64
		// wantFinal is the DialogNotifiedOffset the record holds when Wait returns.
		wantFinal int64
		wantHold  int
		// wantCaptureEpisode asserts the failing capture warned once and logged its recovery once.
		wantCaptureEpisode bool
	}{
		{
			name: "an ask with no input box notifies once at the bound, with the offset persisted before the call", events: "ASK\n", strand: strandName,
			wantAt: []time.Duration{DialogNoticeBound}, wantPersisted: []int64{4}, wantFinal: 4,
		},
		{
			name: "an ask followed by a turn end with outstanding tasks still notifies", events: "ASK\nWAIT:background work\n", outstand: shell,
			wantAt: []time.Duration{DialogNoticeBound}, wantPersisted: []int64{int64(len("ASK\nWAIT:background work\n"))}, wantFinal: int64(len("ASK\nWAIT:background work\n")),
		},
		{
			name: "an input box shown before the bound sends nothing", events: "ASK\n",
			steps: map[int]func(*dialogEnv){1: func(env *dialogEnv) { env.reed.CaptureQueue = []string{dialogPaneBox} }},
		},
		{
			name: "a dialog the provider ends by itself after two minutes sends nothing", events: "ASK\n",
			steps: map[int]func(*dialogEnv){23: func(env *dialogEnv) { env.reed.CaptureQueue = []string{dialogPaneBox} }},
		},
		{
			name: "a dialog latched past the bound while a pause covers the run sends no notice", events: "ASK\n", covered: true,
			steps: map[int]func(*dialogEnv){31: func(env *dialogEnv) {
				env.reed.CaptureQueue = []string{dialogPaneBox}
				env.resume()
			}},
		},
		{name: "an interactive run sends nothing", events: "ASK\n", interact: true},
		{name: "a runner with no notifier sends nothing and persists no offset", events: "ASK\n", noNotifier: true},
		{
			name: "a quiet-hold run still notifies", events: "ASK\n", quiet: true,
			wantAt: []time.Duration{DialogNoticeBound}, wantPersisted: []int64{4}, wantFinal: 4,
		},
		{
			name: "two asks within the bound notify once, a bound after the second", events: "ASK\n",
			steps:  map[int]func(*dialogEnv){23: func(env *dialogEnv) { env.appendEvents("ASK") }},
			wantAt: []time.Duration{120*time.Second + DialogNoticeBound}, wantPersisted: []int64{8}, wantFinal: 8,
		},
		{
			name: "an input box between two asks restarts the bound from the second ask", events: "ASK\n",
			steps: map[int]func(*dialogEnv){
				1:  func(env *dialogEnv) { env.reed.CaptureQueue = []string{dialogPaneBox} },
				2:  func(env *dialogEnv) { env.reed.CaptureQueue = []string{dialogPaneNoBox} },
				10: func(env *dialogEnv) { env.appendEvents("ASK") },
			},
			wantAt: []time.Duration{55*time.Second + DialogNoticeBound}, wantPersisted: []int64{8}, wantFinal: 8,
		},
		{
			name: "a notified dialog answered and then asked again notifies a second time", events: "ASK\n",
			steps: map[int]func(*dialogEnv){
				31: func(env *dialogEnv) { env.reed.CaptureQueue = []string{dialogPaneBox} },
				32: func(env *dialogEnv) { env.reed.CaptureQueue = []string{dialogPaneNoBox} },
				33: func(env *dialogEnv) { env.appendEvents("ASK") },
			},
			wantAt: []time.Duration{DialogNoticeBound, 170*time.Second + DialogNoticeBound}, wantPersisted: []int64{4, 8}, wantFinal: 8,
		},
		{
			name: "a hold deferral's pending held-turn-end notice is still sent after a dialog notice", events: "STOP:hello\nASK\n",
			deferral: func(elapsed func() time.Duration) func() bool {
				return func() bool { return elapsed() < 200*time.Second }
			},
			wantAt: []time.Duration{DialogNoticeBound}, wantPersisted: []int64{int64(len("STOP:hello\nASK\n"))}, wantFinal: int64(len("STOP:hello\nASK\n")), wantHold: 1,
		},
		{
			name: "a failed capture sends nothing on that tick and the notice follows on a later tick that reads no box", events: "ASK\n", failCapture: true,
			steps:  map[int]func(*dialogEnv){30: func(env *dialogEnv) { env.reed.CaptureErr = nil }},
			wantAt: []time.Duration{155 * time.Second}, wantPersisted: []int64{4}, wantFinal: 4, wantCaptureEpisode: true,
		},
		{name: "an engine that reads no input box sends nothing", events: "ASK\n", noReader: true},
		{name: "a pane too short to draw the box sends nothing", events: "ASK\n", tooShort: true},
		{
			name: "a further ask after the notice advances the persisted offset past it", events: "ASK\n",
			steps:  map[int]func(*dialogEnv){31: func(env *dialogEnv) { env.appendEvents("ASK") }},
			wantAt: []time.Duration{DialogNoticeBound}, wantPersisted: []int64{4}, wantFinal: 8,
		},
		{
			name: "a reattach with a pending ask past the persisted offset notifies once", events: "ASK\nASK\n", dialogOffset: 4,
			wantAt: []time.Duration{DialogNoticeBound}, wantPersisted: []int64{8}, wantFinal: 8,
		},
		{
			name: "a reattach whose persisted offset is past every ask sends nothing", events: "ASK\nASK\n", dialogOffset: 8,
			wantFinal: 8,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.CaptureVerbose(t)
			var engine Engine
			if tt.noReader {
				engine = &sessionFakeEngine{waitingEngine: waitingEngine{outstanding: tt.outstand}}
			} else {
				engine = &readinessEngine{idleEngine: idleEngine{sessionFakeEngine: sessionFakeEngine{waitingEngine: waitingEngine{outstanding: tt.outstand}}}, tooShort: tt.tooShort}
			}
			reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{dialogPaneNoBox}}
			if tt.failCapture {
				reed.CaptureErr = errors.New("pane gone")
			}
			fx := newFixture(t, reed, engine, withConfig(gateConfig))
			fc := newFakeClock(time.Now())
			start := fc.Now()
			elapsed := func() time.Duration { return fc.Now().Sub(start) }
			steps := make([]func(), 1+slices.Max(append([]int{0}, slices.Collect(maps.Keys(tt.steps))...)))
			for index := range steps {
				steps[index] = func() {}
			}
			clk := &jumpStepClock{multiStepClock: &multiStepClock{fakeClock: fc, steps: steps}, jump: dialogTick}
			var holdDeferral func() bool
			if tt.deferral != nil {
				holdDeferral = tt.deferral(elapsed)
			}
			timeout := 6 * time.Minute
			run := fx.newRun(Spec{OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}, Timeout: timeout, Interactive: tt.interact, QuietHold: tt.quiet, HoldDeferral: holdDeferral},
				withRunState(RunState{StrandGUID: "strand-1", StrandName: tt.strand, SessionID: "session-1", DialogNotifiedOffset: tt.dialogOffset}),
				withRunEvents(tt.events),
				withRunClock(clk, fc.Now().Add(timeout)))
			env := &dialogEnv{appendEvents: func(line string) { appendEventsLine(t, run.state.EventsPath, line) }, reed: reed}
			if tt.covered {
				geometry, resume := coverHub(t, fc.Now())
				fx.Runner.SetPause(geometry)
				env.resume = func() { resume(fc.Now()) }
			}
			for index, step := range tt.steps {
				steps[index] = func() { step(env) }
			}

			var gotAt []time.Duration
			var gotPersisted []int64
			var gotHold int
			if !tt.noNotifier {
				wantName := cmp.Or(tt.strand, "strand-1")
				const runningLym = "/opt/lym-dev/lym"
				fx.Runner.lymBinary = func() (string, error) { return runningLym, nil }
				fx.Runner.SetNotifier(func(line string) error {
					if !strings.Contains(line, "permission or input dialog") {
						gotHold++
						return nil
					}
					if !strings.HasPrefix(line, "Shuttle notice: Agent "+wantName+" ") || !strings.Contains(line, runningLym+"' reed attach`") || strings.ContainsAny(line, "\n\r") {
						t.Errorf("dialog notice = %q, want a single line naming the agent %s and an attach with the running binary %s", line, wantName, runningLym)
					}
					state, _, err := loadRunState(run.runDir)
					if err != nil {
						t.Fatalf("loadRunState in notifier: %v", err)
					}
					gotAt = append(gotAt, elapsed())
					gotPersisted = append(gotPersisted, state.DialogNotifiedOffset)
					return nil
				})
			}
			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error: %v", err)
			}
			if result.Outcome != OutcomeTimeout {
				t.Errorf("outcome = %q, want %q: a dialog notice changes no outcome", result.Outcome, OutcomeTimeout)
			}
			if !slices.Equal(gotAt, tt.wantAt) {
				t.Errorf("dialog notices at %v, want %v", gotAt, tt.wantAt)
			}
			if !slices.Equal(gotPersisted, tt.wantPersisted) {
				t.Errorf("DialogNotifiedOffset at each notifier call = %v, want %v", gotPersisted, tt.wantPersisted)
			}
			if gotHold != tt.wantHold {
				t.Errorf("hold notices = %d, want %d", gotHold, tt.wantHold)
			}
			final, _, err := loadRunState(run.runDir)
			if err != nil {
				t.Fatalf("loadRunState after Wait: %v", err)
			}
			if final.DialogNotifiedOffset != tt.wantFinal {
				t.Errorf("final DialogNotifiedOffset = %d, want %d", final.DialogNotifiedOffset, tt.wantFinal)
			}
			if tt.wantCaptureEpisode {
				if got := countLevelLines(buf.String(), "WARN", "capture pane for the dialog watch failed"); got != 1 {
					t.Errorf("capture failure WARN lines = %d, want 1; log: %s", got, buf.String())
				}
				if got := countLevelLines(buf.String(), "INFO", "capture pane for the dialog watch works again"); got != 1 {
					t.Errorf("capture recovery INFO lines = %d, want 1; log: %s", got, buf.String())
				}
			}
		})
	}
}
