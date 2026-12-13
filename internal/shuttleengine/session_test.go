// session_test.go covers Runner's session surface: ReadEvents' offset rules and the SessionCycler-backed methods.
// It also covers the plain-engine refusals of ContextTokens, SessionIdle, ClearSession and CompactSession.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cyclerEngine is a fakeEngine that also implements SessionCycler with scripted answers.
type cyclerEngine struct {
	fakeEngine
	idle     bool
	tooShort bool
	clear    []PaneInput
	captures []string
	foci     []string
}

// readyCyclerEngine returns a cyclerEngine whose pane starts ready and reads idle.
func readyCyclerEngine() *cyclerEngine {
	return &cyclerEngine{fakeEngine: fakeEngine{StartupScript: []StartupState{StartupReady}}, idle: true}
}

func (e *cyclerEngine) ContextTokens(Event) ContextReading { return ContextReading{} }
func (e *cyclerEngine) CompactedSince(Event, time.Time) (CompactionBoundary, bool) {
	return CompactionBoundary{}, false
}
func (e *cyclerEngine) IdleSession(capture string) bool {
	e.captures = append(e.captures, capture)
	return e.idle
}
func (e *cyclerEngine) PaneTooShort(string) bool          { return e.tooShort }
func (e *cyclerEngine) ClearSessionSequence() []PaneInput { return e.clear }
func (e *cyclerEngine) ReloadPluginsSequence() []PaneInput {
	return []PaneInput{{Text: "/reload-plugins", Submit: true}}
}
func (e *cyclerEngine) CompactSessionSequence(focus string) []PaneInput {
	e.foci = append(e.foci, focus)
	return []PaneInput{{Text: "/compact " + focus, Submit: true}}
}

// TestRunner_ReadEvents covers ReadEvents' offset rules.
// It advances past complete lines only, so a partial trailing line is left for the next read.
// An absent events file keeps the caller's offset, and an unknown strand guid is an error.
// Over an engine that reads session signals it also covers the event times.
// Each event takes its stamp's time, and a stamp ahead of its payload stays unconsumed.
// A read whose marked signals do not pair with its events gives every event the zero time.
// An engine without a signal reading gives the zero time.
func TestRunner_ReadEvents(t *testing.T) {
	tiergate.Require(t, 0)
	const complete = "STOP:one\nSTOP:two\n"
	stampOne := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	stampTwo := stampOne.Add(time.Minute)
	tests := []struct {
		name string
		// events is the events file's seed; nil leaves it absent.
		events *string
		// signals runs the row over a sessionFakeEngine that marks event lines; false runs it over a fakeEngine.
		signals     bool
		guid        string
		fromOffset  int64
		wantMessage []string
		wantAt      []time.Time
		wantOffset  int64
		// appended is written to the events file after the first read, and the file is read again from the returned offset.
		appended         string
		wantMessageAfter []string
		wantAtAfter      []time.Time
		wantOffsetAfter  int64
		wantErr          bool
	}{
		{
			name: "advances past complete lines only", events: ptrTo(complete + "STOP:par"), guid: "strand-1",
			wantMessage: []string{"one", "two"}, wantAt: []time.Time{{}, {}}, wantOffset: int64(len(complete)),
		},
		{name: "an absent file keeps the offset", guid: "strand-1", fromOffset: 7, wantOffset: 7},
		{name: "an unknown guid is an error", guid: "nope", wantErr: true},
		{
			name: "a stamped stop takes its stamp's time", signals: true, guid: "strand-1",
			events:      ptrTo("@" + stampOne.Format(time.RFC3339) + "\nSTOP:one\n@" + stampTwo.Format(time.RFC3339) + "\nSTOP:two\n"),
			wantMessage: []string{"one", "two"}, wantAt: []time.Time{stampOne, stampTwo},
			wantOffset: int64(len("@" + stampOne.Format(time.RFC3339) + "\nSTOP:one\n@" + stampTwo.Format(time.RFC3339) + "\nSTOP:two\n")),
		},
		{
			name: "a stop with no stamp takes the zero time", signals: true, guid: "strand-1",
			events:      ptrTo(complete),
			wantMessage: []string{"one", "two"}, wantAt: []time.Time{{}, {}}, wantOffset: int64(len(complete)),
		},
		{
			name: "a stamp with no payload stays unconsumed until the payload arrives", signals: true, guid: "strand-1",
			events:      ptrTo("STOP:one\n@" + stampTwo.Format(time.RFC3339) + "\n"),
			wantMessage: []string{"one"}, wantAt: []time.Time{{}}, wantOffset: int64(len("STOP:one\n")),
			appended:         "STOP:two\n",
			wantMessageAfter: []string{"two"}, wantAtAfter: []time.Time{stampTwo},
			wantOffsetAfter: int64(len("STOP:one\n@" + stampTwo.Format(time.RFC3339) + "\nSTOP:two\n")),
		},
		{
			name: "marked signals outnumbering the events leave every event unstamped", signals: true, guid: "strand-1",
			events:      ptrTo("@" + stampOne.Format(time.RFC3339) + "\nSTOP:one\nMARK\n"),
			wantMessage: []string{"one"}, wantAt: []time.Time{{}},
			wantOffset: int64(len("@" + stampOne.Format(time.RFC3339) + "\nSTOP:one\nMARK\n")),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var engine Engine = &fakeEngine{}
			if tt.signals {
				engine = &sessionFakeEngine{markEvents: true}
			}
			fx := newFixture(t, &fakeReed{}, engine, withStrand("strand-1"))
			runner, eventsPath := fx.Runner, fx.EventsPath
			if tt.events != nil {
				if err := os.WriteFile(eventsPath, []byte(*tt.events), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			events, off, err := runner.ReadEvents(tt.guid, tt.fromOffset)
			if tt.wantErr {
				if err == nil {
					t.Error("ReadEvents(unknown guid) = nil error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ReadEvents: %v", err)
			}
			checkReadEvents(t, events, off, tt.wantMessage, tt.wantAt, tt.wantOffset)

			if tt.appended != "" {
				f, err := os.OpenFile(eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteString(tt.appended); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				events, off, err = runner.ReadEvents(tt.guid, off)
				if err != nil {
					t.Fatalf("ReadEvents after append: %v", err)
				}
				checkReadEvents(t, events, off, tt.wantMessageAfter, tt.wantAtAfter, tt.wantOffsetAfter)
			}

			// A re-read from the returned offset finds nothing new and leaves the offset where it is.
			again, off2, err := runner.ReadEvents(tt.guid, off)
			if err != nil || len(again) != 0 || off2 != off {
				t.Errorf("re-read = %+v, %d, %v; want no events and offset %d", again, off2, err, off)
			}
		})
	}
}

// checkReadEvents asserts a ReadEvents answer: the events' messages and times, in order, and the returned offset.
func checkReadEvents(t *testing.T, events []Event, offset int64, wantMessage []string, wantAt []time.Time, wantOffset int64) {
	t.Helper()
	var gotMessage []string
	var gotAt []time.Time
	for _, event := range events {
		gotMessage = append(gotMessage, event.Message)
		gotAt = append(gotAt, event.At)
	}
	if !reflect.DeepEqual(gotMessage, wantMessage) {
		t.Errorf("events = %+v, want messages %v", events, wantMessage)
	}
	if !reflect.DeepEqual(gotAt, wantAt) {
		t.Errorf("event times = %v, want %v", gotAt, wantAt)
	}
	if offset != wantOffset {
		t.Errorf("offset = %d, want %d", offset, wantOffset)
	}
}

// ptrTo returns a pointer to value, for table rows that distinguish an absent string from an empty one.
func ptrTo[T any](value T) *T { return &value }

func TestRunner_SessionMethods_ErrorOnPlainEngine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reed := &fakeReed{StatusQueue: liveStrandStatus(true)}
	runner := newFixture(t, reed, &fakeEngine{}, withStrand("strand-1")).Runner

	if _, err := runner.ContextTokens("strand-1", Event{}); err == nil {
		t.Error("ContextTokens on a plain engine = nil error")
	}
	if _, _, err := runner.CompactedSince("strand-1", Event{}, time.Time{}); err == nil || !strings.Contains(err.Error(), "SessionCycler") {
		t.Errorf("CompactedSince on a plain engine = %v, want an error naming SessionCycler", err)
	}
	if _, err := runner.SessionIdle("strand-1"); err == nil {
		t.Error("SessionIdle on a plain engine = nil error")
	}
	if err := runner.ClearSession("strand-1"); err == nil {
		t.Error("ClearSession on a plain engine = nil error")
	}
	err := runner.CompactSession("strand-1", "focus")
	if err == nil || !strings.Contains(err.Error(), "CompactSessionSequence") {
		t.Errorf("CompactSession on a plain engine = %v, want an error naming the capability", err)
	}
	err = runner.ReloadPlugins("strand-1")
	if err == nil || !strings.Contains(err.Error(), "ReloadPluginsSequence") {
		t.Errorf("ReloadPlugins on a plain engine = %v, want an error naming the capability", err)
	}
	if len(reed.CallLog) != 0 {
		t.Errorf("reed touched despite missing capability: %v", reed.CallLog)
	}
}

func TestRunner_SessionIdle_DeadStrandErrors(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{StatusQueue: liveStrandStatus(false)}
	runner := newFixture(t, reed, &cyclerEngine{idle: true}, withStrand("strand-1")).Runner
	if _, err := runner.SessionIdle("strand-1"); err == nil {
		t.Error("SessionIdle on a dead strand = nil error")
	}
}

// TestRunner_SessionIdle_RecordlessStrandReadsThroughProvider pins which engine probes a strand with no run record.
// The probe goes through the engine its live provider names, never the set's default.
func TestRunner_SessionIdle_RecordlessStrandReadsThroughProvider(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{"composer"}}
	reed.StatusQueue[0].Strands[0].Provider = "second"
	first := &cyclerEngine{}
	second := &cyclerEngine{idle: true}
	fx := newFixture(t, reed, first, withEngines(NewEngineSet("first", map[string]Engine{"first": first, "second": second})))

	got, err := fx.Runner.SessionIdle("strand-1")
	if err != nil {
		t.Fatalf("SessionIdle() error = %v; want nil", err)
	}
	if !got.Idle {
		t.Errorf("SessionIdle() = %+v; want Idle, read by the provider's engine", got)
	}
	if len(first.captures) != 0 {
		t.Errorf("the default engine read captures %v; want only the provider's engine consulted", first.captures)
	}
}

// TestRunner_SessionIdle_ReturnsScriptedClassification drives Runner.SessionIdle over a fake reed and an engine.
// The engine has the signal parser, the cycler and the box reader.
// A guarded row has the box reader and the running-turn check instead.
// Each row is a series of probes of one strand on one runner.
// Each probe appends events and moves the clock before it reads one pane capture.
// An engine without the signal parser falls back to the pane probe.
// That probe reports TooShort only for a pane that is not idle.
//
// It is not parallel: logcapture redirects the process-global logger.
func TestRunner_SessionIdle_ReturnsScriptedClassification(t *testing.T) {
	tiergate.Require(t, 0)
	type probe struct {
		// events is appended to the run's events file before the probe.
		events string
		// advance moves the fake clock before the probe.
		advance time.Duration
		capture string
		// active makes the fake reed report an operator active in the pane.
		active bool
		want   IdleProbe
		// wantReason is a substring of the held reason; empty when the probe is not held by the reading.
		wantReason string
	}
	const (
		idleFrame   = "IDLE\n❯ "
		needleFrame = "working (esc to interrupt)\n❯ "
		// endStamp stamps the line after it, so the state it causes begins at endedAt.
		endStamp  = "@2026-10-08T07:59:00Z\n"
		turnEnded = "START\n" + endStamp + "STOP:done\n"
		// suggestionFrame is an idle pane whose box shows only a placeholder, marked the way a styled capture marks it.
		suggestionFrame = "IDLE\n❯ ~Try something~"
	)
	shell := BackgroundTask{Kind: BackgroundShell, ID: "bsh1", Label: "sleep 600", Signal: SignalPayload}
	endedAt := time.Date(2026, 10, 8, 7, 59, 0, 0, time.UTC)
	// idleAtEnd is the ready answer of a session whose turn ended at endedAt;
	// atEnd adds the no-turn reading of that turn end to a held answer.
	idleAtEnd := IdleProbe{Idle: true, NoTurn: true, TurnEndedAt: endedAt}
	atEnd := func(held IdleProbe) IdleProbe {
		held.NoTurn, held.TurnEndedAt = true, endedAt
		return held
	}
	tests := []struct {
		name string
		// engine settings; the zero value is a live process.
		dead, interrupted, tooShort bool
		interactive, outputsExist   bool
		// unreadable points the run record at an unreadable events file, so the state is unknown and the pane decides.
		unreadable bool
		// seeded is written to the events file before the first probe, and its length is the run's prompt offset.
		seeded string
		// styled gives the engine the styled box read, which blanks a capture's ~…~ spans.
		styled bool
		// styledLosesBox gives the engine a styled box read that loses the box the plain capture shows.
		styledLosesBox bool
		// plainFails fails every capture after the first, which for a box-losing styled read is the plain one.
		plainFails bool
		// guarded runs the row on guardedReadinessEngine, which adds the running-turn check Claude's pane probe uses.
		guarded     bool
		outstanding []BackgroundTask
		// progress is what the engine reads of any turn start.
		progress TurnProgress
		probes   []probe
		// wantLog is a substring the probes' log must hold.
		wantLog string
	}{
		{name: "idle-done is ready", outputsExist: true, probes: []probe{{events: turnEnded, capture: idleFrame, want: idleAtEnd}}},
		{name: "idle-stalled is ready", probes: []probe{{events: turnEnded, capture: idleFrame, want: idleAtEnd}}},
		{name: "asking at an awaited turn end is ready", interactive: true, probes: []probe{{events: turnEnded, capture: idleFrame, want: idleAtEnd}}},
		{name: "busy on background work is ready", outstanding: []BackgroundTask{shell}, probes: []probe{{events: "START\n" + endStamp + "WAIT:bg\n", capture: idleFrame, want: idleAtEnd}}},
		{name: "a running turn is held", probes: []probe{{events: "START\n", capture: idleFrame, want: IdleProbe{Reason: "a turn is running"}, wantReason: "a turn is running"}}},
		{name: "an ask is held", probes: []probe{{events: "START\nASK\n", capture: idleFrame, want: IdleProbe{Reason: "the session waits on an answer"}, wantReason: "waits on an answer"}}},
		{name: "a dead process is held", dead: true, probes: []probe{{events: turnEnded, capture: idleFrame, want: IdleProbe{Reason: "the session's process is gone"}, wantReason: "process is gone"}}},
		{name: "an unknown reading falls back to an idle pane", unreadable: true, probes: []probe{{events: turnEnded, capture: idleFrame, want: IdleProbe{Idle: true, NoTurn: true}}}},
		{name: "an unknown reading falls back to a busy pane, too short or not", unreadable: true, tooShort: true, probes: []probe{{events: turnEnded, capture: needleFrame, want: IdleProbe{TooShort: true}}}},
		{name: "a draft in the box is held with its reason", probes: []probe{{events: turnEnded, capture: "IDLE\n❯ half a draft", want: atEnd(IdleProbe{Reason: `the input box holds a draft: "half a draft"`, Draft: true}), wantReason: "draft"}}},
		{name: "a placeholder in the box is idle for a styled box read", styled: true, probes: []probe{{events: turnEnded, capture: suggestionFrame, want: idleAtEnd}}},
		{name: "a placeholder in the box is a draft for a plain box read", probes: []probe{{events: turnEnded, capture: suggestionFrame, want: atEnd(IdleProbe{Reason: `the input box holds a draft: "~Try something~"`, Draft: true}), wantReason: "draft"}}},
		{name: "an unknown reading over a placeholder falls back to an idle pane for a styled box read", unreadable: true, styled: true, probes: []probe{{events: turnEnded, capture: suggestionFrame, want: IdleProbe{Idle: true, NoTurn: true}}}},
		{name: "an unknown reading falls back to a busy pane holding a draft", unreadable: true, probes: []probe{{events: turnEnded, capture: "BUSY\n❯ half a draft", want: IdleProbe{Draft: true, NoTurn: true}}}},
		{name: "a guarded pane holding a draft with no running turn reads no turn while not idle", unreadable: true, guarded: true, probes: []probe{{events: turnEnded, capture: "BUSY\n❯ half a draft", want: IdleProbe{Draft: true, NoTurn: true}}}},
		{name: "a guarded pane showing a running turn reads a turn", unreadable: true, guarded: true, probes: []probe{{events: turnEnded, capture: "RUNNING\n❯ half a draft", want: IdleProbe{Draft: true}}}},
		{name: "a guarded pane too short reads a turn as possible", unreadable: true, guarded: true, tooShort: true, probes: []probe{{events: turnEnded, capture: "BUSY\n❯ ", want: IdleProbe{TooShort: true}}}},
		{name: "a guarded pane showing no input box reads a turn as possible", unreadable: true, guarded: true, probes: []probe{{events: turnEnded, capture: "BUSY no box here", want: IdleProbe{NoInputBox: true}}}},
		{name: "a pane too short is held and reported too short", tooShort: true, probes: []probe{{events: turnEnded, capture: "IDLE", want: atEnd(IdleProbe{TooShort: true, Reason: readinessReasonPaneTooShort}), wantReason: "too short"}}},
		{
			name:    "a hook turn end beside a pane needle reads idle and logs the disagreement",
			probes:  []probe{{events: turnEnded, capture: needleFrame, want: idleAtEnd}},
			wantLog: "readiness reads ready beside a pane that does not show idle",
		},
		{
			name:   "no signal past the prompt offset reads the load turn's end",
			seeded: "SESSIONSTART:startup\nSTART\n" + endStamp + "STOP:done\n",
			probes: []probe{{capture: idleFrame, want: idleAtEnd}},
		},
		{
			name:   "no signal past the prompt offset keeps a stale unmatched turn start held",
			seeded: "START\n",
			probes: []probe{{capture: idleFrame, want: IdleProbe{Reason: "a turn is running"}, wantReason: "a turn is running"}},
		},
		{
			name:   "no signal at a zero offset reads unknown and falls back to the pane",
			probes: []probe{{capture: idleFrame, want: IdleProbe{Idle: true, NoTurn: true}}},
		},
		{name: "a pane with no readable box is held for an engine that reads one", probes: []probe{{events: turnEnded, capture: "no box here", want: atEnd(IdleProbe{Reason: readinessReasonNoInputBox, NoInputBox: true}), wantReason: "no input box"}}},
		{
			name:           "a styled capture that loses the box reads the plain capture's box",
			styledLosesBox: true,
			probes:         []probe{{events: turnEnded, capture: idleFrame, want: idleAtEnd}},
			wantLog:        "the styled capture showed no input box where the plain capture shows one",
		},
		{name: "a styled capture and a plain one that both show no box are held", styledLosesBox: true, probes: []probe{{events: turnEnded, capture: "no box here", want: atEnd(IdleProbe{Reason: readinessReasonNoInputBox, NoInputBox: true}), wantReason: "no input box"}}},
		{name: "a failed plain capture keeps the styled reading", styledLosesBox: true, plainFails: true, probes: []probe{{events: turnEnded, capture: idleFrame, want: atEnd(IdleProbe{Reason: readinessReasonNoInputBox, NoInputBox: true}), wantReason: "no input box"}}},
		{name: "an active operator is held with the activity reason", probes: []probe{{events: turnEnded, capture: idleFrame, active: true, want: atEnd(IdleProbe{Reason: "the operator typed in this pane within the last 5 s"}), wantReason: "operator typed"}}},
		{
			name: "a turn start with no turn end is held, then released by a later turn end",
			probes: []probe{
				{events: "START\n", capture: idleFrame, want: IdleProbe{Reason: "a turn is running"}, wantReason: "a turn is running"},
				{events: endStamp + "STOP:done\n", capture: idleFrame, want: idleAtEnd},
			},
		},
		{name: "a reported interrupt releases the turn start", interrupted: true, probes: []probe{{events: "START\n", capture: idleFrame, want: IdleProbe{Idle: true, NoTurn: true}}}},
		{
			name: "the idle override releases a turn start the pane has read idle across polls",
			probes: []probe{
				{events: endStamp + "START\n", capture: idleFrame, want: IdleProbe{Reason: "a turn is running"}, wantReason: "a turn is running"},
				{advance: turnStartIdleOverride, capture: idleFrame, want: idleAtEnd},
			},
			wantLog: "released an unmatched turn start",
		},
		{
			name:     "an in-flight turn start stays held past the idle override",
			progress: TurnInFlight,
			probes: []probe{
				{events: "START\n", capture: idleFrame, want: IdleProbe{Reason: "a turn is running"}, wantReason: "a turn is running"},
				{advance: turnStartIdleOverride, capture: idleFrame, want: IdleProbe{Reason: "a turn is running"}, wantReason: "a turn is running"},
			},
		},
		{name: "a session start after a turn end leaves it idle", probes: []probe{{events: turnEnded + "SESSIONSTART\n", capture: idleFrame, want: idleAtEnd}}},
		{name: "idle-fresh with an empty box is ready", probes: []probe{{events: endStamp + "SESSIONSTART:startup\n", capture: idleFrame, want: idleAtEnd}}},
		{name: "idle-fresh with a draft is held with its reason", probes: []probe{{events: endStamp + "SESSIONSTART:clear\n", capture: "IDLE\n❯ half a draft", want: atEnd(IdleProbe{Reason: `the input box holds a draft: "half a draft"`, Draft: true}), wantReason: "draft"}}},
		{name: "idle-fresh with a pane too short is held and reported too short", tooShort: true, probes: []probe{{events: endStamp + "SESSIONSTART:startup\n", capture: "IDLE", want: atEnd(IdleProbe{TooShort: true, Reason: readinessReasonPaneTooShort}), wantReason: "too short"}}},
		{name: "idle-fresh with no readable box is held", probes: []probe{{events: endStamp + "SESSIONSTART:resume\n", capture: "no box here", want: atEnd(IdleProbe{Reason: readinessReasonNoInputBox, NoInputBox: true}), wantReason: "no input box"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := logcapture.Capture(t)
			logger.SetVerbosity(2)
			clock := newFakeClock(time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC))
			reed := &fakeReed{StatusQueue: liveStrandStatus(true)}
			if tt.plainFails {
				reed.CaptureErrQueue = []error{nil, errors.New("pane gone")}
			}
			engine := &readinessEngine{tooShort: tt.tooShort}
			engine.StartupScript = []StartupState{StartupReady}
			engine.liveness = LivenessAlive
			if tt.dead {
				engine.liveness = LivenessDead
			}
			engine.interrupted = tt.interrupted
			engine.markEvents = true
			engine.progress = tt.progress
			engine.outstanding = tt.outstanding
			var probed Engine = engine
			if tt.guarded {
				probed = &guardedReadinessEngine{readinessEngine: engine}
			}
			if tt.styled {
				probed = &styledReadinessEngine{readinessEngine: engine}
			}
			if tt.styledLosesBox {
				probed = &boxLosingStyledEngine{readinessEngine: engine}
			}
			fx := newFixture(t, reed, probed, withStrand("strand-1"), withClock(clock))
			runDir := filepath.Dir(fx.EventsPath)
			state := RunState{RunID: "run-1", StrandGUID: "strand-1", EventsPath: fx.EventsPath, Interactive: tt.interactive, PromptOffset: int64(len(tt.seeded))}
			if tt.unreadable {
				state.EventsPath = filepath.Join(runDir, "missing-events.jsonl")
			}
			if tt.outputsExist {
				output := filepath.Join(runDir, "report.md")
				if err := os.WriteFile(output, []byte("done"), 0o644); err != nil {
					t.Fatal(err)
				}
				state.OutputFiles = []string{output}
			}
			if err := saveRunState(runDir, state); err != nil {
				t.Fatalf("saveRunState: %v", err)
			}

			events := tt.seeded
			for i, p := range tt.probes {
				events += p.events
				if err := os.WriteFile(fx.EventsPath, []byte(events), 0o644); err != nil {
					t.Fatal(err)
				}
				clock.Sleep(p.advance)
				reed.CaptureQueue = []string{p.capture}
				reed.ActiveQueue = []bool{p.active}
				got, err := fx.Runner.SessionIdle("strand-1")
				if err != nil || got != p.want {
					t.Errorf("probe %d: SessionIdle = %+v, %v; want %+v, nil", i, got, err, p.want)
				}
				if p.wantReason != "" && !strings.Contains(got.Reason, p.wantReason) {
					t.Errorf("probe %d: reason %q does not contain %q", i, got.Reason, p.wantReason)
				}
			}
			if tt.wantLog != "" && !strings.Contains(buf.String(), tt.wantLog) {
				t.Errorf("log does not contain %q: %s", tt.wantLog, buf.String())
			}
		})
	}

	t.Run("a strand with no run record reads the pane for a draft", func(t *testing.T) {
		tests := []struct {
			name   string
			styled bool
			// readsNoBox swaps in an engine that reads no input box.
			readsNoBox bool
			capture    string
			want       IdleProbe
		}{
			{name: "a pane with no box for an engine that reads one", capture: "no box here", want: IdleProbe{NoInputBox: true}},
			{name: "a pane with no box for an engine that reads none", readsNoBox: true, capture: "no box here", want: IdleProbe{}},
			{name: "an idle pane", capture: "IDLE\n❯ ", want: IdleProbe{Idle: true, NoTurn: true}},
			{name: "a busy pane holding a draft", capture: "BUSY\n❯ half a draft", want: IdleProbe{Draft: true, NoTurn: true}},
			{name: "a placeholder in the box for a styled box read", styled: true, capture: "IDLE\n❯ ~Try something~", want: IdleProbe{Idle: true, NoTurn: true}},
		}
		for _, tt := range tests {
			reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{tt.capture}}
			engine := &readinessEngine{}
			var probed Engine = engine
			if tt.styled {
				probed = &styledReadinessEngine{readinessEngine: engine}
			}
			if tt.readsNoBox {
				probed = &cyclerEngine{}
			}
			got, err := newFixture(t, reed, probed).Runner.SessionIdle("strand-1")
			if err != nil || got != tt.want {
				t.Errorf("%s: SessionIdle = %+v, %v; want %+v, nil", tt.name, got, err, tt.want)
			}
		}
	})

	t.Run("a styled capture that fails is the probe's error", func(t *testing.T) {
		captureErr := errors.New("pane gone")
		reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureErr: captureErr}
		runner := newFixture(t, reed, &styledReadinessEngine{readinessEngine: &readinessEngine{}}, withStrand("strand-1")).Runner
		if _, err := runner.SessionIdle("strand-1"); !errors.Is(err, captureErr) {
			t.Errorf("SessionIdle error = %v, want it to wrap %v", err, captureErr)
		}
	})

	t.Run("an engine without the signal parser reads the pane", func(t *testing.T) {
		// TooShort is reported only for a pane that is not idle.
		for _, want := range []IdleProbe{{Idle: true, NoTurn: true}, {}, {TooShort: true}} {
			reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{"the pane"}}
			engine := &cyclerEngine{idle: want.Idle, tooShort: want.TooShort || want.Idle}
			runner := newFixture(t, reed, engine, withStrand("strand-1")).Runner
			got, err := runner.SessionIdle("strand-1")
			if err != nil || got != want {
				t.Errorf("SessionIdle = %+v, %v; want %+v, nil", got, err, want)
			}
			if !reflect.DeepEqual(engine.captures, []string{"the pane"}) {
				t.Errorf("classified captures = %v, want [the pane]", engine.captures)
			}
		}
	})
}

// slashPasteEngine is a paste-path engine whose session commands are one slash-command line each.
type slashPasteEngine struct {
	*scriptedPasteEngine
}

func (e *slashPasteEngine) ProcessLiveness(string) Liveness { return LivenessAlive }

// ParseSessionSignals adds the "SESSIONSTART:<source>" and "START:<text>" lines after the scripted engine's own.
// A "START:<text>" line is a turn start carrying <text> as its instruction.
func (e *slashPasteEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	signals, end := e.scriptedPasteEngine.ParseSessionSignals(data)
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if source, found := strings.CutPrefix(trimmed, "SESSIONSTART:"); found {
			signals = append(signals, SessionSignal{Kind: SessionSignalSessionStart, Source: SessionStartSource(source)})
		}
		if instruction, found := strings.CutPrefix(trimmed, "START:"); found {
			signals = append(signals, SessionSignal{Kind: SessionSignalTurnStart, Instruction: instruction})
		}
	}
	return signals, end
}

// QueuedInput reads a capture ending "QUEUED <command>" as a pane showing command queued behind a running turn.
func (e *slashPasteEngine) QueuedInput(capture, command string) bool {
	return strings.HasSuffix(capture, "QUEUED "+command)
}

// pasteLineReed is a fakeReed that appends line to the events file after every paste.
// The provider's hook appends such a line when a pasted command restarts the session.
// An empty line appends nothing.
// A non-nil onPaste runs after every paste, before the line is appended.
type pasteLineReed struct {
	*fakeReed

	eventsPath string
	line       string
	onPaste    func()
}

func (r *pasteLineReed) PasteSubmit(guid, text string, submit bool) error {
	err := r.fakeReed.PasteSubmit(guid, text, submit)
	if r.onPaste != nil {
		r.onPaste()
	}
	if r.line == "" {
		return err
	}
	file, openErr := os.OpenFile(r.eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if openErr != nil {
		return openErr
	}
	defer file.Close()
	if _, writeErr := file.WriteString(r.line + "\n"); writeErr != nil {
		return writeErr
	}
	return err
}

func (e *slashPasteEngine) ClearSessionSequence() []PaneInput {
	return []PaneInput{{Text: "/clear", Submit: true}}
}

func (e *slashPasteEngine) ReloadPluginsSequence() []PaneInput {
	return []PaneInput{{Text: "/reload-plugins", Submit: true}}
}

func (e *slashPasteEngine) RemoteControlSequence(name string) []PaneInput {
	return []PaneInput{{Text: "/remote-control " + name, Submit: true}}
}

func (e *slashPasteEngine) CompactSessionSequence(focus string) []PaneInput {
	return []PaneInput{{Text: "/compact " + focus, Submit: true}}
}

// parserlessPasteEngine is a paste-path engine with no SessionSignalParser:
// it exposes only the capabilities of the engine it wraps that the paste path reads.
// Those are Engine, TextPaster, InputBoxReader, InputBoxClearer, SessionCycler and RemoteController.
type parserlessPasteEngine struct {
	Engine
	TextPaster
	InputBoxReader
	InputBoxClearer
	SessionCycler
	RemoteController
}

// clearlessPasteEngine is a paste-path engine with no InputBoxClearer.
type clearlessPasteEngine struct {
	Engine
	TextPaster
	InputBoxReader
	SessionCycler
	RemoteController
}

// pasteEngineShape names which capabilities of the slash paste engine a test hides from the runner.
type pasteEngineShape int

const (
	// fullPasteEngine hides nothing.
	fullPasteEngine pasteEngineShape = iota
	// parserlessPasteShape hides the session-signal parsing.
	parserlessPasteShape
	// clearlessPasteShape hides the input-box clear.
	clearlessPasteShape
	// remoteControlReadingShape adds a scripted record of remote-control connections, which starts empty.
	remoteControlReadingShape
)

// newSlashPasteRunner returns a runner over a live strand "strand-1" on a paste-path engine.
// Its input box reads box, and its pane shows an operator when active is set.
// The returned reed is the one the runner drives.
func newSlashPasteRunner(t *testing.T, box string, active bool) (*Runner, *fakeReed, string) {
	t.Helper()
	runner, reed, runDir, _ := newSlashPasteRunnerAppending(t, box, active, "", fullPasteEngine, nil)
	return runner, reed, runDir
}

// newSlashPasteRunnerAppending returns a runner over a live strand "strand-1" on a paste-path engine.
// Every paste appends pasteLine to the events file, and the runner's clock is returned as well.
// A non-nil afterPaste replaces the box's answers once the paste is made, so the reads that confirm the send see it.
// shape hides capabilities of the engine from the runner.
// The input box reads box at the idle wait, then each of afterIdleBoxes in turn, the last answer sticking:
// the first of those is what the clear before a command reads.
func newSlashPasteRunnerAppending(t *testing.T, box string, active bool, pasteLine string, shape pasteEngineShape, afterPaste []inputBoxAnswer, afterIdleBoxes ...inputBoxAnswer) (*Runner, *fakeReed, string, *fakeClock) {
	t.Helper()
	reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{"IDLE"}, ActiveQueue: []bool{active}}
	appending := &pasteLineReed{fakeReed: reed, line: pasteLine}
	clock := newFakeClock(time.Now())
	boxes := &inputBoxEngine{fakeEngine: readyAgentEngine(), boxes: append([]inputBoxAnswer{{box, true}}, afterIdleBoxes...), settle: 100 * time.Millisecond}
	if afterPaste != nil {
		appending.onPaste = func() { boxes.boxes = afterPaste }
	}
	slash := &slashPasteEngine{scriptedPasteEngine: &scriptedPasteEngine{clearableBoxEngine: &clearableBoxEngine{inputBoxEngine: boxes}, pasteSubmits: true}}
	var engine Engine = slash
	switch shape {
	case parserlessPasteShape:
		engine = parserlessPasteEngine{Engine: slash, TextPaster: slash, InputBoxReader: slash, InputBoxClearer: slash, SessionCycler: slash, RemoteController: slash}
	case clearlessPasteShape:
		engine = clearlessPasteEngine{Engine: slash, TextPaster: slash, InputBoxReader: slash, SessionCycler: slash, RemoteController: slash}
	case remoteControlReadingShape:
		engine = &remoteControlPasteEngine{slashPasteEngine: slash, remoteControlRecord: &remoteControlRecord{}}
	}
	cfg := Config{SubmitSettleMS: 100, SubmitConfirmTimeoutS: 30, SendReadyTimeoutS: 60}
	fx := newFixture(t, appending, engine, withConfig(cfg), withStrand("strand-1"), withClock(clock))
	appending.eventsPath = fx.EventsPath
	// A finished turn makes the hook-derived session state known, so the idle wait reads the input box.
	if err := os.WriteFile(fx.EventsPath, []byte("START\nSTOP:done\n"), 0o644); err != nil {
		t.Fatalf("write events: %v", err)
	}
	record := RunState{RunID: "run-1", StrandGUID: "strand-1", SessionID: "session-1", EventsPath: fx.EventsPath}
	if err := saveRunState(filepath.Dir(fx.EventsPath), record); err != nil {
		t.Fatalf("saveRunState: %v", err)
	}
	return fx.Runner, reed, filepath.Dir(fx.EventsPath), clock
}

// checkLandingStartConfirmation drives call over a paste-path engine.
// call is a session command that restarts the session with the source landing.
// Unless a row scripts it, the box reads empty after the paste.
// A session-start line of landing appended by the paste confirms the send at its first read.
// A line of other, or none, leaves the send waiting out the whole submit window before the empty box confirms it.
// A line of landing already in the events file before the send is older than the pre-send offset and is waited out too.
// A pending record of the command with a line of landing past its offset shows the command took effect:
// the retry types nothing and confirms at once.
// An engine that parses no session signals confirms on the empty box at once.
// A box that reads empty after the paste stays confirmed when it then holds other text.
// The same holds when an operator types during a compaction, when the box holds sentText, or when it cannot be read.
// Other text before any empty read fails the send with ErrForeignBoxText.
// Every row's one key is the clear right before the paste, and no row sends a key after it.
func checkLandingStartConfirmation(t *testing.T, landing, other SessionStartSource, sentText string, call func(*Runner) error) {
	t.Helper()
	window := submitConfirmTimeout(Config{SubmitConfirmTimeoutS: 30})
	tests := []struct {
		name        string
		priorLine   string
		pasteLine   string
		parserless  bool
		pending     bool
		afterPaste  []inputBoxAnswer
		wantWait    bool
		wantUntyped bool
		wantErr     error
	}{
		{name: "a session start of the matching source confirms the send at once", pasteLine: "SESSIONSTART:" + string(landing)},
		{name: "a session start of the other source is waited out", pasteLine: "SESSIONSTART:" + string(other), wantWait: true},
		{name: "no session start confirms on the empty box once the window closes", wantWait: true},
		{name: "a session start of the matching source before the send is waited out", priorLine: "SESSIONSTART:" + string(landing), wantWait: true},
		{name: "a pending record of the command with a session start of the matching source since types nothing", priorLine: "SESSIONSTART:" + string(landing), pending: true, wantUntyped: true},
		{name: "an engine that parses no session signals confirms on the empty box at once", parserless: true},
		{name: "a box that read empty and then holds the operator's draft confirms once the window closes", afterPaste: []inputBoxAnswer{{"", true}, {"the operator's draft", true}}, wantWait: true},
		{name: "a box holding the operator's draft before any empty read fails as foreign text", afterPaste: []inputBoxAnswer{{"the operator's draft", true}}, wantErr: ErrForeignBoxText},
		{name: "a box that read empty and then cannot be read confirms once the window closes", afterPaste: []inputBoxAnswer{{"", true}, {"", false}}, wantWait: true},
		{name: "a box that read empty and then holds the sent text confirms once the window closes", afterPaste: []inputBoxAnswer{{"", true}, {sentText, true}}, wantWait: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shape := fullPasteEngine
			if tt.parserless {
				shape = parserlessPasteShape
			}
			runner, reed, runDir, clock := newSlashPasteRunnerAppending(t, "", false, tt.pasteLine, shape, tt.afterPaste)
			eventsPath := filepath.Join(runDir, eventsFileName)
			if tt.pending {
				if err := savePendingSend(runDir, pendingSend{Text: sentText, EventsOffset: eventsSize(eventsPath)}); err != nil {
					t.Fatalf("savePendingSend: %v", err)
				}
			}
			if tt.priorLine != "" {
				appendEventsLine(t, eventsPath, tt.priorLine)
			}
			start := clock.Now()
			err := call(runner)
			if tt.wantUntyped {
				if err != nil || len(reed.PasteSubmitCalls) != 0 || len(sentCalls(reed)) != 0 {
					t.Errorf("error = %v, PasteSubmit calls = %+v, sent calls = %v; want nil and nothing typed", err, reed.PasteSubmitCalls, sentCalls(reed))
				}
				return
			}
			checkClearBeforePaste(t, reed)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("error = %v, want one wrapping %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("error = %v, want the command confirmed", err)
			}
			waited := clock.Now().Sub(start)
			if tt.wantWait && waited < window {
				t.Errorf("waited %s, want at least the %s submit window", waited, window)
			}
			if !tt.wantWait && waited >= window {
				t.Errorf("waited %s, want less than the %s submit window", waited, window)
			}
		})
	}
}

// checkPastedSessionCommand drives call, one of Runner's session commands, over a paste-path engine.
// Each row is a state of the pane that the caller's own idle probe would have passed.
// An empty box gets the clear key and then the command as one paste-submit of wantText, and no typed text.
// A box holding a draft and an operator active in the pane each hold the command:
// it fails wrapping ErrSessionBusy and writes nothing.
// So do a draft or an operator that shows only after the idle reading, when the clear is about to go.
// A failed clear key fails the send and pastes nothing.
// An engine with no input-box clear pastes the command once and sends no key.
// A pending record of the command with a turn started since is another turn, so the command is still pasted.
// A turn start the paste writes with no instruction fails the send with ErrCommandTakenAsPrompt.
// That is how a slash command read as a prompt is recorded, and the failure leaves a pending record of the command.
// A turn start with another instruction is no signal, and the empty box confirms the command.
// Nor is a turn start with no instruction while the pane shows the command queued behind a running turn.
// A command seen queued stays confirmed when the box then holds other text.
func checkPastedSessionCommand(t *testing.T, wantText string, call func(*Runner) error) {
	t.Helper()
	otherTurn := "START:an unrelated prompt"
	keyErr := errors.New("tmux send-keys failed")
	tests := []struct {
		name          string
		box           string
		boxAtClear    []inputBoxAnswer
		afterPaste    []inputBoxAnswer
		active        bool
		activeAtClear bool
		keyErr        error
		shape         pasteEngineShape
		pending       bool
		pasteLine     string
		pane          string
		wantHeld      bool
		wantErr       error
		wantPending   bool
	}{
		{name: "an empty box pastes the command once"},
		{name: "a drafted box holds the command", box: "a half-written draft", wantHeld: true},
		{name: "an active operator holds the command", active: true, wantHeld: true},
		{name: "a draft typed after the idle reading holds the command", boxAtClear: []inputBoxAnswer{{"a half-written draft", true}}, wantHeld: true},
		{name: "an operator active only at the clear holds the command", activeAtClear: true, wantHeld: true},
		{name: "a box that cannot be read at the clear still gets the clear", boxAtClear: []inputBoxAnswer{{"", false}}, afterPaste: []inputBoxAnswer{{"", true}}},
		{name: "a failed clear key pastes nothing", keyErr: keyErr, wantErr: keyErr},
		{name: "an engine with no input-box clear pastes the command once with no key", shape: clearlessPasteShape},
		{name: "a pending record of the command with a turn started since pastes it afresh", pending: true},
		{name: "a turn the paste started with no instruction fails the command as taken for a prompt", pasteLine: "START", wantErr: ErrCommandTakenAsPrompt, wantPending: true},
		{name: "a turn the paste started with another instruction leaves the command confirmed", pasteLine: otherTurn},
		{name: "a turn start with no instruction beside the command shown queued leaves the command confirmed", pasteLine: "START", pane: "IDLE QUEUED"},
		{name: "a command shown queued stays confirmed over an operator's text in the box", pasteLine: "START", pane: "IDLE QUEUED", afterPaste: []inputBoxAnswer{{"the operator's draft", true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runner, reed, runDir, _ := newSlashPasteRunnerAppending(t, tt.box, tt.active, tt.pasteLine, tt.shape, tt.afterPaste, tt.boxAtClear...)
			if tt.pane != "" {
				reed.CaptureQueue = []string{tt.pane + " " + wantText}
			}
			if tt.activeAtClear {
				reed.ActiveQueue = []bool{false, true}
			}
			reed.SendKeyErr = tt.keyErr
			if tt.pending {
				if err := savePendingSend(runDir, pendingSend{Text: wantText}); err != nil {
					t.Fatalf("savePendingSend: %v", err)
				}
			}
			err := call(runner)
			if len(reed.SendTextCalls) != 0 {
				t.Errorf("SendText calls = %+v, want none on the paste path", reed.SendTextCalls)
			}
			if tt.keyErr != nil {
				if !errors.Is(err, tt.keyErr) {
					t.Errorf("error = %v, want one wrapping %v", err, tt.keyErr)
				}
				if len(reed.PasteSubmitCalls) != 0 {
					t.Errorf("PasteSubmit calls = %+v, want none after a failed clear", reed.PasteSubmitCalls)
				}
				return
			}
			if tt.wantHeld {
				if !errors.Is(err, ErrSessionBusy) {
					t.Errorf("error = %v, want one wrapping ErrSessionBusy", err)
				}
				if len(reed.PasteSubmitCalls) != 0 || len(sentCalls(reed)) != 0 {
					t.Errorf("PasteSubmit calls = %+v, sent calls = %v, want none for a held command", reed.PasteSubmitCalls, sentCalls(reed))
				}
				return
			}
			if tt.shape == clearlessPasteShape {
				if sent := sentCalls(reed); len(sent) != 0 {
					t.Errorf("sent calls = %v, want none for an engine with no clear", sent)
				}
			} else {
				checkClearBeforePaste(t, reed)
			}
			if len(reed.PasteSubmitCalls) != 1 || reed.PasteSubmitCalls[0].Text != wantText {
				t.Errorf("PasteSubmit calls = %+v, want one of %q", reed.PasteSubmitCalls, wantText)
			}
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Errorf("error = %v, want one wrapping %v", err, tt.wantErr)
				}
				if pending, found, loadErr := loadPendingSend(runDir); tt.wantPending && (loadErr != nil || !found || pending.Text != wantText) {
					t.Errorf("pending send = %+v, %v, %v; want a record of %q", pending, found, loadErr, wantText)
				}
				return
			}
			if err != nil {
				t.Fatalf("error = %v, want the command confirmed", err)
			}
		})
	}
}

// checkClearBeforePaste asserts that reed's only key is one C-u, the engine's box clear, sent right before its one paste.
func checkClearBeforePaste(t *testing.T, reed *fakeReed) {
	t.Helper()
	if got, want := sentCalls(reed), []string{"SendKey:C-u"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent calls = %v, want %v", got, want)
	}
	for i, call := range reed.CallLog {
		if call == "SendKey:C-u" && (i+1 >= len(reed.CallLog) || !strings.HasPrefix(reed.CallLog[i+1], "paste:")) {
			t.Errorf("call log = %v, want the C-u right before the paste", reed.CallLog)
		}
	}
}

func TestRunner_ClearSession_PlaysScriptedSequence(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{"IDLE"}}
	engine := readyCyclerEngine()
	engine.clear = []PaneInput{{Key: "Escape"}, {Text: "/clear", Submit: true}}
	runner := newFixture(t, reed, engine, withStrand("strand-1")).Runner

	if err := runner.ClearSession("strand-1"); err != nil {
		t.Fatalf("ClearSession: %v", err)
	}
	if got, want := sentCalls(reed), []string{"SendKey:Escape", "SendText:/clear"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent calls = %v, want %v", got, want)
	}

	checkPastedSessionCommand(t, "/clear", func(r *Runner) error { return r.ClearSession("strand-1") })
	checkLandingStartConfirmation(t, SessionStartClear, SessionStartCompact, "/clear", func(r *Runner) error { return r.ClearSession("strand-1") })
}

// sentCalls returns the keys and texts reed was asked to write, in order.
func sentCalls(reed *fakeReed) []string {
	var sent []string
	for _, call := range reed.CallLog {
		if strings.HasPrefix(call, "SendKey:") || strings.HasPrefix(call, "SendText:") {
			sent = append(sent, call)
		}
	}
	return sent
}

func TestRunner_ReloadPlugins_PlaysSequenceOnALiveShuttleStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{"IDLE"}}
	runner := newFixture(t, reed, readyCyclerEngine(), withStrand("strand-1")).Runner

	if err := runner.ReloadPlugins("strand-1"); err != nil {
		t.Fatalf("ReloadPlugins: %v", err)
	}
	if got, want := sentCalls(reed), []string{"SendText:/reload-plugins"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent calls = %v, want %v", got, want)
	}

	checkPastedSessionCommand(t, "/reload-plugins", func(r *Runner) error { return r.ReloadPlugins("strand-1") })

	refusedReed := &fakeReed{StatusQueue: liveStrandStatus(true)}
	refused := newFixture(t, refusedReed, &cyclerEngine{}, withStrand("strand-1")).Runner
	if err := refused.ReloadPlugins("nope"); err == nil {
		t.Error("ReloadPlugins(unknown guid) = nil error")
	}
	if len(refusedReed.CallLog) != 0 {
		t.Errorf("reed touched: %v", refusedReed.CallLog)
	}
}

// TestRunner_TurnOnRemoteControl_PastesTheNamedCommandThroughTheGuardedSend sends the remote-control command.
// It goes into a live strand.
// A pasted `/remote-control <name>` goes through the guarded send path.
// A name spanning several lines is refused with nothing typed.
// An engine without the capability types nothing and returns nil.
// A runner with unusable told paths returns that error before reed is touched.
func TestRunner_TurnOnRemoteControl_PastesTheNamedCommandThroughTheGuardedSend(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const name = "neve::tst:orch"
	checkPastedSessionCommand(t, "/remote-control "+name, func(r *Runner) error {
		_, err := r.TurnOnRemoteControl("strand-1", name)
		return err
	})

	t.Run("a name spanning several lines is refused and nothing is typed", func(t *testing.T) {
		t.Parallel()
		for _, multiLine := range []string{"a\nb", "a\r\nb"} {
			runner, reed, _ := newSlashPasteRunner(t, "", false)
			if _, err := runner.TurnOnRemoteControl("strand-1", multiLine); err == nil {
				t.Errorf("TurnOnRemoteControl(%q) = nil error", multiLine)
			}
			if len(reed.PasteSubmitCalls) != 0 || len(sentCalls(reed)) != 0 {
				t.Errorf("typed despite refusal of %q: pastes %+v, sent %v", multiLine, reed.PasteSubmitCalls, sentCalls(reed))
			}
		}
	})

	t.Run("an engine without the capability types nothing", func(t *testing.T) {
		t.Parallel()
		reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{"IDLE"}}
		runner := newFixture(t, reed, readyCyclerEngine(), withStrand("strand-1")).Runner
		if connected, err := runner.TurnOnRemoteControl("strand-1", name); connected || err != nil {
			t.Errorf("TurnOnRemoteControl() = %v, %v; want false, nil", connected, err)
		}
		if len(reed.PasteSubmitCalls) != 0 || len(sentCalls(reed)) != 0 {
			t.Errorf("typed without the capability: pastes %+v, sent %v", reed.PasteSubmitCalls, sentCalls(reed))
		}
	})

	t.Run("unusable told paths are returned before reed is touched", func(t *testing.T) {
		t.Parallel()
		reed := &fakeReed{StatusQueue: liveStrandStatus(true)}
		runner := NewRunner(reed, singleEngineSet(&fakeEngine{}), "", t.TempDir(), Config{RunTimeoutMin: 5})
		if _, err := runner.TurnOnRemoteControl("strand-1", name); err == nil || !strings.Contains(err.Error(), "empty path") {
			t.Errorf("TurnOnRemoteControl() = %v, want an error naming the empty path", err)
		}
		if len(reed.CallLog) != 0 {
			t.Errorf("reed touched: %v", reed.CallLog)
		}
	})
}

func TestRunner_CompactSession_PlaysSequenceForFocus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{"IDLE"}}
	engine := readyCyclerEngine()
	runner := newFixture(t, reed, engine, withStrand("strand-1")).Runner

	if err := runner.CompactSession("strand-1", "the plan"); err != nil {
		t.Fatalf("CompactSession: %v", err)
	}
	if !reflect.DeepEqual(engine.foci, []string{"the plan"}) {
		t.Errorf("focus passed to the engine = %v, want [the plan]", engine.foci)
	}
	if got, want := sentCalls(reed), []string{"SendText:/compact the plan"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sent calls = %v, want %v", got, want)
	}

	checkPastedSessionCommand(t, "/compact the plan", func(r *Runner) error { return r.CompactSession("strand-1", "the plan") })
	checkLandingStartConfirmation(t, SessionStartCompact, SessionStartClear, "/compact the plan", func(r *Runner) error { return r.CompactSession("strand-1", "the plan") })
}

func TestRunner_CompactSession_RefusesMultiLineFocus(t *testing.T) {
	tiergate.Require(t, 0)
	for _, focus := range []string{"a\nb", "a\r\nb"} {
		reed := &fakeReed{StatusQueue: liveStrandStatus(true)}
		engine := &cyclerEngine{}
		runner := newFixture(t, reed, engine, withStrand("strand-1")).Runner
		if err := runner.CompactSession("strand-1", focus); err == nil {
			t.Errorf("CompactSession(%q) = nil error", focus)
		}
		if len(reed.CallLog) != 0 || len(engine.foci) != 0 {
			t.Errorf("played despite refusal: calls %v, foci %v", reed.CallLog, engine.foci)
		}
	}
}

func TestRunner_ClearSession_UnknownGUID(t *testing.T) {
	tiergate.Require(t, 0)
	reed := &fakeReed{StatusQueue: liveStrandStatus(true)}
	runner := newFixture(t, reed, &cyclerEngine{}, withStrand("strand-1")).Runner
	if err := runner.ClearSession("nope"); err == nil {
		t.Error("ClearSession(unknown guid) = nil error")
	}
	if len(reed.CallLog) != 0 {
		t.Errorf("reed touched: %v", reed.CallLog)
	}
}

func TestRunner_LoadSkills_GuardStrands(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	refused := []struct {
		name string
		guid string
		live bool
	}{
		{"unknown guid", "nope", true},
		{"dead strand", "strand-1", false},
	}
	for _, tc := range refused {
		reed := &fakeReed{StatusQueue: liveStrandStatus(tc.live)}
		runner := newFixture(t, reed, &skillFakeEngine{fakeEngine: &fakeEngine{}}, withStrand("strand-1")).Runner
		if err := runner.LoadSkills(tc.guid, []string{"a", "b"}); err == nil {
			t.Errorf("%s: LoadSkills = nil error", tc.name)
		}
		if len(reed.SendTextCalls) != 0 {
			t.Errorf("%s: typed %+v; want nothing", tc.name, reed.SendTextCalls)
		}
	}
}

func TestRunner_LoadSkillsAndClassifySkillLoad_DriveTheEngine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	reed := &fakeReed{StatusQueue: liveStrandStatus(true), CaptureQueue: []string{"❯ ", "❯ ", "❯ LOAD:a,b"}}
	want := SkillLoadReport{Verified: true, Loaded: []string{"a"}, Missing: []string{"b"}}
	engine := &skillFakeEngine{fakeEngine: readyAgentEngine(), Reports: []SkillLoadReport{want}}
	runner := newFixture(t, reed, engine, withStrand("strand-1")).Runner
	if err := runner.LoadSkills("strand-1", []string{"a", "b"}); err != nil {
		t.Fatalf("LoadSkills: %v", err)
	}
	if len(reed.SendTextCalls) != 1 || reed.SendTextCalls[0].Text != "LOAD:a,b" || !reed.SendTextCalls[0].Submit {
		t.Errorf("SendTextCalls = %+v; want the engine's one-turn load message", reed.SendTextCalls)
	}
	got, err := runner.ClassifySkillLoad("strand-1", Event{Kind: EventStop}, []string{"a", "b"})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ClassifySkillLoad = %+v, %v; want %+v, nil", got, err, want)
	}
}

func TestRunner_LoadSkillsAndClassifySkillLoad_ErrorOnPlainEngine(t *testing.T) {
	tiergate.Require(t, 0)
	runner := newFixture(t, &fakeReed{StatusQueue: liveStrandStatus(true)}, &fakeEngine{}, withStrand("strand-1")).Runner
	if err := runner.LoadSkills("strand-1", []string{"a"}); err == nil || !strings.Contains(err.Error(), "SkillLoader") {
		t.Errorf("LoadSkills error = %v; want one naming SkillLoader", err)
	}
	if _, err := runner.ClassifySkillLoad("strand-1", Event{Kind: EventStop}, []string{"a"}); err == nil || !strings.Contains(err.Error(), "SkillLoader") {
		t.Errorf("ClassifySkillLoad error = %v; want one naming SkillLoader", err)
	}
}

// TestRunner_SessionState covers the state read of one run by guid:
// the found run reads at the runner's clock, and an unknown guid is an error.
func TestRunner_SessionState(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC)
	fx := newFixture(t, &fakeReed{}, &fakeEngine{}, withStrand("strand-1"), withClock(&frozenClock{now: now}))
	runner := fx.Runner

	got, err := runner.SessionState("strand-1")
	if err != nil {
		t.Fatalf("SessionState(found guid): %v", err)
	}
	if got.StrandGUID != "strand-1" || got.StrandName != "strand-1" || got.State.Name != SessionUnknown || got.State.Cause != SessionCauseUnsupported || !got.State.Since.Equal(now) {
		t.Errorf("SessionState = %+v; want strand-1 unknown/unsupported since %v", got, now)
	}

	fromHandle, err := fx.newRun(Spec{}, withRunState(RunState{StrandGUID: "strand-1"})).SessionState()
	if err != nil {
		t.Fatalf("Run.SessionState: %v", err)
	}
	if !reflect.DeepEqual(fromHandle, got) {
		t.Errorf("Run.SessionState = %+v; want Runner.SessionState's %+v", fromHandle, got)
	}

	if _, err := runner.SessionState("nope"); err == nil {
		t.Error("SessionState(unknown guid) = nil error")
	}
}
