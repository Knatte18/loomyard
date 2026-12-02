package shuttleengine

import (
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// shadowRun is what one Wait over a scenario returned and logged.
type shadowRun struct {
	result  Result
	notices []string
	log     string
}

var (
	sessionStateLine   = regexp.MustCompile(`shuttle: session state" .*state=(\S+) cause=(\S+) .*loop=(\S+)`)
	shadowPayloadShell = []BackgroundTask{{Kind: BackgroundShell, ID: "shell-1", Label: "sleep 600", Signal: SignalPayload}}
)

// stateChanges returns the "state/cause loop" of every `shuttle: session state` line in log, in order.
func stateChanges(log string) []string {
	var changes []string
	for _, line := range strings.Split(log, "\n") {
		if m := sessionStateLine.FindStringSubmatch(line); m != nil {
			changes = append(changes, m[1]+"/"+m[2]+" "+m[3])
		}
	}
	return changes
}

// TestLoopAgreesWithState_APIError pins the pairing the fixed mapping allows for the api-error loop classification.
// It is checked here in isolation, since an engine without the session parser never ends a run api-error.
func TestLoopAgreesWithState_APIError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		state SessionStateName
		want  bool
	}{
		{"IdleStalled", SessionIdleStalled, true},
		{"Busy", SessionBusy, false},
		{"IdleDone", SessionIdleDone, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loopAgreesWithState(loopAPIError, SessionState{Name: tt.state}, false); got != tt.want {
				t.Errorf("loopAgreesWithState(api-error, %s) = %v; want %v", tt.state, got, tt.want)
			}
		})
	}
}

// TestAPIErrorStallBeforeDeath pins which session histories read as a death in an API-error stall.
func TestAPIErrorStallBeforeDeath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stall := SessionState{Name: SessionIdleStalled, Cause: SessionCauseAPIError, Detail: "overloaded"}
	busy := SessionState{Name: SessionBusy, Cause: SessionCauseTurn}
	dead := SessionState{Name: SessionDead, Cause: "other"}
	tests := []struct {
		name      string
		states    []SessionState
		wantStall SessionState
		wantOK    bool
	}{
		{"DeadAfterTheStall", []SessionState{busy, stall, dead}, stall, true},
		{"UnknownBetweenTheStallAndTheDeath", []SessionState{stall, {Name: SessionUnknown, Cause: "session-end"}, dead}, stall, true},
		{"StallStillShownWhenTheLoopSawTheDeathFirst", []SessionState{busy, stall}, stall, true},
		{"NewTurnAfterTheStall", []SessionState{stall, busy, dead}, SessionState{}, false},
		{"NoOutputStall", []SessionState{busy, {Name: SessionIdleStalled, Cause: SessionCauseNoOutput}, dead}, SessionState{}, false},
		{"OnlyDead", []SessionState{dead}, SessionState{}, false},
		{"NoStates", nil, SessionState{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := apiErrorStallBeforeDeath(tt.states)
			if ok != tt.wantOK || !reflect.DeepEqual(got, tt.wantStall) {
				t.Errorf("apiErrorStallBeforeDeath(%v) = %+v, %v; want %+v, %v", tt.states, got, ok, tt.wantStall, tt.wantOK)
			}
		})
	}
}

// TestWait_LogsSessionStateBesideItsClassification drives Wait over the same scripted events twice:
// once with an engine that parses session signals, and once with an engine that cannot.
// The state changes and disagreements are logged by the first run only,
// and both runs return the same Result and notify the same lines.
// The log is captured process-wide, so the test does not run in parallel.
func TestWait_LogsSessionStateBesideItsClassification(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name           string
		events         string
		outstanding    []BackgroundTask
		liveness       Liveness
		outputsAtStart bool
		gate           func() GateSpec
		timeout        time.Duration
		// livenessEvery overrides gateConfig's polls per liveness tick, which is also the shadow's fact refresh; zero keeps it.
		livenessEvery int
		// jump is the clock advance per Sleep, zero for the scripted steps below.
		jump time.Duration
		// script returns the agent's actions between ticks, run once per Sleep;
		// markInterrupt marks each transcript turn start interrupted; markAPIError marks the turn end at line as an API error;
		// both are no-ops on an engine without the session capabilities.
		script func(appendLine func(string), touchOutput func(), markInterrupt func(), markAPIError func(line string)) []func()

		wantChanges       []string
		wantDisagreements int
		// promptOffset is the run's persisted prompt offset, also where it starts reading;
		// wantLog are substrings the shadowed drive must log, and a nonzero promptOffset makes the two drives' notices differ, since only the parser's engine skips a turn end before the prompt's turn start.
		promptOffset int64
		wantLog      []string
	}{
		{
			name:   "a turn start, a waiting turn end, a held turn end and done log one line each with the loop's classification",
			events: "START\n", outstanding: shadowPayloadShell, liveness: LivenessAlive, timeout: time.Hour,
			script: func(appendLine func(string), touchOutput func(), _ func(), _ func(string)) []func() {
				return []func(){
					func() { appendLine("WAIT:background work") },
					func() { appendLine("STOP:what now?") },
					func() { touchOutput(); appendLine("STOP:finished") },
				}
			},
			wantChanges: []string{"busy/turn running", "busy/background waiting", "idle-stalled/no-output held", "idle-done/done done"},
		},
		{
			name:   "an interrupt marker that lands after its turn start was folded is read at a later refresh",
			events: "START\n", liveness: LivenessAlive, livenessEvery: 1, timeout: time.Hour,
			script: func(appendLine func(string), touchOutput func(), markInterrupt func(), _ func(string)) []func() {
				return []func(){
					markInterrupt,
					func() {},
					func() { touchOutput(); appendLine("STOP:finished") },
				}
			},
			wantChanges:       []string{"busy/turn running", "idle-stalled/interrupt running", "idle-done/done done"},
			wantDisagreements: 1,
		},
		{
			name:   "an API-error marker that lands after its turn end was folded is read at a later refresh",
			events: "START\n", liveness: LivenessAlive, livenessEvery: 1, timeout: time.Hour,
			script: func(appendLine func(string), touchOutput func(), _ func(), markAPIError func(string)) []func() {
				return []func(){
					func() { appendLine("STOP:what now?") },
					func() { markAPIError("STOP:what now?") },
					func() {},
					func() { touchOutput(); appendLine("STOP:finished") },
				}
			},
			wantChanges: []string{"busy/turn running", "idle-stalled/no-output held", "idle-stalled/api-error held", "idle-done/done done"},
		},
		{
			name:   "a dead reading while the loop reads running logs one disagreement across several ticks",
			events: "START\n", liveness: LivenessDead, timeout: 30 * time.Minute, jump: 10 * time.Minute,
			wantChanges:       []string{"dead/process-gone running"},
			wantDisagreements: 1,
		},
		{
			name:   "a pending gate entry beside idle-done with every output present is expected",
			events: "STOP:finished\n", liveness: LivenessAlive, outputsAtStart: true, timeout: time.Hour, jump: 2 * time.Hour,
			gate: func() GateSpec {
				pending := func() (GateResult, error) { return GateResult{Pending: true}, nil }
				return GateSpec{{Name: "parent-review", Gate: pending, Final: pending, Attempts: 3, PassOnCap: true}}
			},
			wantChanges: []string{"idle-done/done waiting"},
		},
		{
			name:   "a turn end before the prompt's turn start is skipped with a Warn while the loop reads running, and the next turn end reads held",
			events: skillLoadEvents, liveness: LivenessAlive, timeout: time.Hour, promptOffset: skillLoadOffset,
			script: func(appendLine func(string), touchOutput func(), _ func(), _ func(string)) []func() {
				return []func(){
					func() { appendLine("STOP:stray") },
					func() { appendLine("START") },
					func() { appendLine("STOP:what now?") },
					func() { touchOutput(); appendLine("STOP:finished") },
				}
			},
			wantChanges:       []string{"unknown/no-signal running", "idle-stalled/no-output running", "busy/turn running", "idle-stalled/no-output held", "idle-done/done done"},
			wantDisagreements: 2,
			wantLog:           []string{"turn end before the prompt's turn start; not held"},
		},
		{
			name:   "a held turn end followed by a turn start returns the loop to running beside busy",
			events: "START\n", liveness: LivenessAlive, timeout: time.Hour,
			script: func(appendLine func(string), touchOutput func(), _ func(), _ func(string)) []func() {
				return []func(){
					func() { appendLine("STOP:what now?") },
					func() { appendLine("START") },
					func() { touchOutput(); appendLine("STOP:finished") },
				}
			},
			wantChanges: []string{"busy/turn running", "idle-stalled/no-output held", "busy/turn running", "idle-done/done done"},
		},
		{
			name:   "a held turn end followed by a clear start reads idle-fresh beside the held loop without a disagreement",
			events: "START\n", liveness: LivenessAlive, timeout: time.Hour,
			script: func(appendLine func(string), touchOutput func(), _ func(), _ func(string)) []func() {
				return []func(){
					func() { appendLine("STOP:what now?") },
					func() { appendLine("SESSIONSTART:clear") },
					func() { touchOutput(); appendLine("STOP:finished") },
				}
			},
			wantChanges: []string{"busy/turn running", "idle-stalled/no-output held", "idle-fresh/session-start held", "idle-done/done done"},
		},
		{
			name:   "a gated turn end held with unawaited shells running reads busy on background beside the held loop without a disagreement",
			events: "WAIT:background work\n", outstanding: shadowPayloadShell, liveness: LivenessAlive, timeout: time.Hour, jump: 2 * time.Hour,
			gate: func() GateSpec {
				pending := func() (GateResult, error) { return GateResult{Pending: true}, nil }
				return GateSpec{{Name: "parent-review", Gate: pending, Final: pending, Attempts: 3, PassOnCap: true}}
			},
			wantChanges: []string{"busy/background held"},
		},
		{
			name:   "done beside busy on background work is expected",
			events: "WAIT:background work\n", outstanding: shadowPayloadShell, liveness: LivenessAlive, outputsAtStart: true, timeout: time.Hour,
			wantChanges: []string{"busy/background done"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			drive := func(engine Engine) shadowRun {
				buf := logcapture.CaptureVerbose(t)
				cfg := gateConfig
				if tt.livenessEvery > 0 {
					cfg.LivenessEveryNPolls = tt.livenessEvery
				}
				fx := newFixture(t, &fakeReed{StatusQueue: liveStrandStatus(true)}, engine, withConfig(cfg))
				fc := newFakeClock(time.Now())
				var clk Clock = fc
				var steps *multiStepClock
				switch {
				case tt.jump > 0:
					clk = &jumpClock{fakeClock: fc, jump: tt.jump}
				case tt.script != nil:
					steps = &multiStepClock{fakeClock: fc}
					clk = steps
				}
				outputFile := filepath.Join(t.TempDir(), "out.md")
				if tt.outputsAtStart {
					touchOutputFile(t, outputFile)
				}
				var gate GateSpec
				if tt.gate != nil {
					gate = tt.gate()
				}
				run := fx.newRun(Spec{OutputFiles: []string{outputFile}, Timeout: tt.timeout},
					withRunState(RunState{StrandGUID: "strand-1", SessionID: "session-1", PromptOffset: tt.promptOffset}),
					withRunEvents(tt.events),
					withRunOffset(tt.promptOffset),
					withRunClock(clk, fc.Now().Add(tt.timeout)),
					withRunGate(gate))
				if steps != nil {
					steps.steps = tt.script(
						func(line string) { appendEventsLine(t, run.state.EventsPath, line) },
						func() { touchOutputFile(t, outputFile) },
						func() {
							if prober, ok := engine.(*sessionFakeEngine); ok {
								prober.interrupted, prober.interruptAt = true, fc.Now()
							}
						},
						func(line string) {
							if reader, ok := engine.(*sessionFakeEngine); ok {
								reader.apiErrorLine = line
							}
						})
				}
				var got shadowRun
				fx.Runner.SetNotifier(func(line string) error {
					got.notices = append(got.notices, line)
					return nil
				})
				result, err := run.Wait()
				if err != nil {
					t.Fatalf("Wait() error: %v", err)
				}
				result.RunDir = ""
				got.result, got.log = result, buf.String()
				return got
			}

			shadowed := drive(&sessionFakeEngine{waitingEngine: waitingEngine{outstanding: tt.outstanding}, liveness: tt.liveness})
			plain := drive(&waitingEngine{outstanding: tt.outstanding})

			if got := stateChanges(shadowed.log); !reflect.DeepEqual(got, tt.wantChanges) {
				t.Errorf("state changes = %q, want %q in %q", got, tt.wantChanges, shadowed.log)
			}
			if got := strings.Count(shadowed.log, "shuttle: session state disagrees"); got != tt.wantDisagreements {
				t.Errorf("disagreements = %d, want %d in %q", got, tt.wantDisagreements, shadowed.log)
			}
			if got := stateChanges(plain.log); len(got) != 0 || strings.Contains(plain.log, "disagrees") {
				t.Errorf("an engine without the parser logged session state: %q", plain.log)
			}
			var wantStates, gotStates []string
			for _, change := range tt.wantChanges {
				wantStates = append(wantStates, strings.SplitN(change, " ", 2)[0])
			}
			for _, state := range shadowed.result.SessionStates {
				gotStates = append(gotStates, string(state.Name)+"/"+state.Cause)
			}
			if !reflect.DeepEqual(gotStates, wantStates) {
				t.Errorf("Result.SessionStates = %q, want %q", gotStates, wantStates)
			}
			if len(plain.result.SessionStates) != 0 {
				t.Errorf("an engine without the parser reported session states: %v", plain.result.SessionStates)
			}
			// The fold's states are a report only, so the equality below compares everything else.
			shadowed.result.SessionStates, plain.result.SessionStates = nil, nil
			// The two drives read the real clock at different instants.
			shadowed.result.EndedAt, plain.result.EndedAt = time.Time{}, time.Time{}
			for _, result := range []*Result{&shadowed.result, &plain.result} {
				if result.Gate == nil {
					continue
				}
				for i := range result.Gate.Entries {
					result.Gate.Entries[i].Spans = nil
				}
			}
			if !reflect.DeepEqual(shadowed.result, plain.result) {
				t.Errorf("result with the parser = %+v, without = %+v", shadowed.result, plain.result)
			}
			if tt.wantDisagreements > 0 && !strings.Contains(shadowed.log, "stands=loop") {
				t.Errorf("disagreement lacks stands=loop in %q", shadowed.log)
			}
			for _, want := range tt.wantLog {
				if !strings.Contains(shadowed.log, want) {
					t.Errorf("shadowed log lacks %q in %q", want, shadowed.log)
				}
			}
			if tt.promptOffset == 0 && !reflect.DeepEqual(shadowed.notices, plain.notices) {
				t.Errorf("notices with the parser = %q, without = %q", shadowed.notices, plain.notices)
			}
		})
	}
}
