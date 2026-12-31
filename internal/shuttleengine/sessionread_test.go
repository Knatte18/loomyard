// sessionread_test.go covers ReadSessionStates and ReadDialogWaits over run directories the test writes.
// Its engine double parses session signals and answers the prober and the transcript reading.
// TestReadSessionStates captures the process-global logger, so it does not run in parallel.

package shuttleengine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readRun describes one run directory under the run-directory root.
type readRun struct {
	outcome      string
	sessionID    string
	events       string
	promptOffset int64
	// outputExists makes the run declare one output file that exists.
	outputExists bool
	// engine is the engine name the record carries; empty leaves the record naming none.
	engine string
	// relaunchingAt is the RFC 3339 relaunching mark the record carries; empty leaves none.
	relaunchingAt string
	// inTent marks the run's session as one in a tent.
	inTent bool
}

func TestReadSessionStates(t *testing.T) {
	tiergate.Require(t, 0)
	now := time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC)
	start := time.Date(2026, 10, 8, 7, 0, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)
	const (
		startLine = "START@2026-10-08T07:00:00Z\n"
		endLine   = "END@2026-10-08T07:05:00Z\n"
		askLine   = "ASK@2026-10-08T07:05:00Z\n"
	)
	finished := readRun{outcome: runOutcomeRunning, events: startLine + endLine, outputExists: true}

	type wanted struct {
		name  string
		state SessionStateName
		cause string
		since time.Time
	}
	tests := []struct {
		name string
		runs map[string]readRun
		// stray adds a non-run file and a run directory with an undecodable record.
		stray bool
		// plain gives the engine no session-signal parser.
		plain  bool
		engine readEngine
		want   []wanted
		// wantSessionStartAt is the first reading's SessionStartAt; zero when no session start is read.
		wantSessionStartAt time.Time
		// wantSessionID is the first reading's SessionID.
		wantSessionID string
		// wantRelaunching is the first reading's Relaunching.
		wantRelaunching bool
		// wantDialogs is what ReadDialogWaits returns.
		wantDialogs []wanted
	}{
		{
			name:          "an open dialog reads asking, and is a dialog wait",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: startLine + askLine}},
			want:          []wanted{{"hub:task:driver", SessionAsking, SessionCauseAsk, end}},
			wantSessionID: "recorded-session",
			wantDialogs:   []wanted{{"hub:task:driver", SessionAsking, SessionCauseAsk, end}},
		},
		{
			name:          "an ended dialog reads busy again, and is no dialog wait",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: startLine + askLine + "ASKEND@2026-10-08T07:07:00Z\n"}},
			want:          []wanted{{"hub:task:driver", SessionBusy, SessionCauseTurn, start.Add(7 * time.Minute)}},
			wantSessionID: "recorded-session",
		},
		{
			name:          "an open dialog of a dead process is no dialog wait",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: startLine + askLine}},
			engine:        readEngine{livenessByID: map[string]Liveness{"recorded-session": LivenessDead}},
			want:          []wanted{{"hub:task:driver", SessionDead, SessionCauseProcessGone, now}},
			wantSessionID: "recorded-session",
		},
		{
			name:            "a relaunching record within its bound reads unknown relaunching, whatever its events end on",
			runs:            map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: startLine + endLine, relaunchingAt: now.Add(-time.Second).Format(time.RFC3339)}},
			engine:          readEngine{apiError: true},
			want:            []wanted{{"hub:task:driver", SessionUnknown, SessionCauseRelaunching, now}},
			wantSessionID:   "recorded-session",
			wantRelaunching: true,
		},
		{
			name:          "a relaunching record past its bound reads from its events like any running record",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: startLine, relaunchingAt: now.Add(-time.Hour).Format(time.RFC3339)}},
			want:          []wanted{{"hub:task:driver", SessionBusy, SessionCauseTurn, start}},
			wantSessionID: "recorded-session",
		},
		{
			name:               "a session start after the turn end leaves the reading and is reported as SessionStartAt",
			runs:               map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: startLine + endLine + "SESSION@2026-10-08T07:10:00Z\n", outputExists: true}},
			want:               []wanted{{"hub:task:driver", SessionIdleDone, SessionCauseDone, end}},
			wantSessionStartAt: end.Add(5 * time.Minute),
			wantSessionID:      "recorded-session",
		},
		{
			name:          "a stamped turn end with outputs present reads idle-done at the turn end's time",
			runs:          map[string]readRun{"run-a": finished},
			want:          []wanted{{"hub:task:driver", SessionIdleDone, SessionCauseDone, end}},
			wantSessionID: "recorded-session",
		},
		{
			name: "a non-running record, a non-run file and an undecodable record are skipped",
			runs: map[string]readRun{"run-a": finished, "run-b": {outcome: string(OutcomeDone), events: startLine + endLine}},
			// the stray entries sort around run-a and must not hide it.
			stray:         true,
			want:          []wanted{{"hub:task:driver", SessionIdleDone, SessionCauseDone, end}},
			wantSessionID: "recorded-session",
		},
		{
			name:          "signals before the prompt offset are not folded",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: endLine + startLine, promptOffset: int64(len(endLine))}},
			want:          []wanted{{"hub:task:driver", SessionBusy, SessionCauseTurn, start}},
			wantSessionID: "recorded-session",
		},
		{
			name:          "a later signal naming no id keeps the newest id named",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, sessionID: "launch", events: "END@2026-10-08T07:05:00Z|post-clear\nSTART@2026-10-08T07:20:00Z\n"}},
			want:          []wanted{{"hub:task:driver", SessionBusy, SessionCauseTurn, start.Add(20 * time.Minute)}},
			wantSessionID: "post-clear",
		},
		{
			name: "a run in a tent reads no signal that names another run's session",
			runs: map[string]readRun{
				"run-a": {outcome: runOutcomeRunning, inTent: true, events: startLine + "END@2026-10-08T07:05:00Z|anothers\n"},
				"run-b": {outcome: string(OutcomeDone), sessionID: "anothers"},
			},
			want:          []wanted{{"hub:task:driver", SessionBusy, SessionCauseTurn, start}},
			wantSessionID: "recorded-session",
		},
		{
			name:          "liveness is looked up by the newest signal's session id, not the record's",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, sessionID: "recorded", events: "START@2026-10-08T07:00:00Z|recorded\nEND@2026-10-08T07:05:00Z|newer\n", outputExists: true}},
			engine:        readEngine{livenessByID: map[string]Liveness{"recorded": LivenessDead}},
			want:          []wanted{{"hub:task:driver", SessionIdleDone, SessionCauseDone, end}},
			wantSessionID: "newer",
		},
		{
			name:          "a dead process reads dead",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, sessionID: "recorded", events: startLine}},
			engine:        readEngine{livenessByID: map[string]Liveness{"recorded": LivenessDead}},
			want:          []wanted{{"hub:task:driver", SessionDead, SessionCauseProcessGone, now}},
			wantSessionID: "recorded",
		},
		{
			name:          "the transcript's API-error marker makes the turn end a stall",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: startLine + endLine}},
			engine:        readEngine{apiError: true},
			want:          []wanted{{"hub:task:driver", SessionIdleStalled, SessionCauseAPIError, end}},
			wantSessionID: "recorded-session",
		},
		{
			name:          "an interrupt marker on the turn start makes the turn a stall at the interrupt's time",
			runs:          map[string]readRun{"run-a": {outcome: runOutcomeRunning, events: startLine}},
			engine:        readEngine{interruptAt: start.Add(time.Minute)},
			want:          []wanted{{"hub:task:driver", SessionIdleStalled, SessionCauseInterrupt, start.Add(time.Minute)}},
			wantSessionID: "recorded-session",
		},
		{
			name:          "an engine without a signal parser reads unknown unsupported",
			runs:          map[string]readRun{"run-a": {outcome: finished.outcome, events: finished.events, outputExists: finished.outputExists, sessionID: "recorded"}},
			plain:         true,
			want:          []wanted{{"hub:task:driver", SessionUnknown, SessionCauseUnsupported, now}},
			wantSessionID: "recorded",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for name, run := range tt.runs {
				writeReadRun(t, root, name, run)
			}
			if tt.stray {
				if err := os.WriteFile(filepath.Join(root, "a-stray.txt"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
				badDir := filepath.Join(root, "run-bad")
				if err := os.MkdirAll(badDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(badDir, runStateFileName), []byte("{not json"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var engine Engine = &tt.engine
			tt.engine.fakeEngine = &fakeEngine{}
			if tt.plain {
				engine = tt.engine.fakeEngine
			}

			cfg := Config{RunDir: root, StartupTimeoutS: 30}
			got, err := ReadSessionStates(cfg, t.TempDir(), singleEngineSet(engine), now)
			if err != nil {
				t.Fatalf("ReadSessionStates error = %v; want nil", err)
			}
			wantedOf := func(readings []RunSessionState) []wanted {
				var all []wanted
				for _, reading := range readings {
					all = append(all, wanted{reading.StrandName, reading.State.Name, reading.State.Cause, reading.State.Since})
				}
				return all
			}
			if gotWanted := wantedOf(got); !reflect.DeepEqual(gotWanted, tt.want) {
				t.Errorf("ReadSessionStates = %+v; want %+v", gotWanted, tt.want)
			}
			dialogs, err := ReadDialogWaits(cfg, t.TempDir(), singleEngineSet(engine), now)
			if gotDialogs := wantedOf(dialogs); err != nil || !reflect.DeepEqual(gotDialogs, tt.wantDialogs) {
				t.Errorf("ReadDialogWaits = %+v, %v; want %+v", gotDialogs, err, tt.wantDialogs)
			}
			if len(got) > 0 && !got[0].SessionStartAt.Equal(tt.wantSessionStartAt) {
				t.Errorf("ReadSessionStates SessionStartAt = %v; want %v", got[0].SessionStartAt, tt.wantSessionStartAt)
			}
			if len(got) > 0 && got[0].SessionID != tt.wantSessionID {
				t.Errorf("ReadSessionStates SessionID = %q; want %q", got[0].SessionID, tt.wantSessionID)
			}
			if len(got) > 0 && got[0].Relaunching != tt.wantRelaunching {
				t.Errorf("ReadSessionStates Relaunching = %v; want %v", got[0].Relaunching, tt.wantRelaunching)
			}
		})
	}

	t.Run("an absent root returns none", func(t *testing.T) {
		got, err := ReadSessionStates(Config{RunDir: filepath.Join(t.TempDir(), "missing")}, t.TempDir(), singleEngineSet(&fakeEngine{}), now)
		if err != nil || got != nil {
			t.Errorf("ReadSessionStates = (%v, %v); want (nil, nil)", got, err)
		}
	})

	t.Run("an undecodable run record logs once per episode", func(t *testing.T) {
		buf := logcapture.CaptureVerbose(t)
		logger.SetVerbosity(2)
		root := t.TempDir()
		runDir := filepath.Join(root, "run-a")
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(runDir, runStateFileName), []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		engine := &readEngine{fakeEngine: &fakeEngine{}}

		for range 3 {
			if _, err := ReadSessionStates(Config{RunDir: root}, t.TempDir(), singleEngineSet(engine), now); err != nil {
				t.Fatal(err)
			}
		}
		writeReadRun(t, root, "run-a", finished)
		if _, err := ReadSessionStates(Config{RunDir: root}, t.TempDir(), singleEngineSet(engine), now); err != nil {
			t.Fatal(err)
		}

		requireFailureEpisode(t, buf.String(), "skipping an unreadable run record", 2, "run record readable again")
	})

	t.Run("each run is read through the engine its record names", func(t *testing.T) {
		buf := logcapture.CaptureVerbose(t)
		logger.SetVerbosity(2)
		root := t.TempDir()
		// Only beta reads the recorded session's process as gone, so a run's state names the engine that read it.
		engines := NewEngineSet("alpha", map[string]Engine{
			"alpha": &readEngine{fakeEngine: &fakeEngine{}},
			"beta":  &readEngine{fakeEngine: &fakeEngine{}, livenessByID: map[string]Liveness{"recorded-session": LivenessDead}},
		})
		for name, engine := range map[string]string{"run-a": "alpha", "run-b": "beta", "run-c": "", "run-d": "gamma"} {
			writeReadRun(t, root, name, readRun{outcome: runOutcomeRunning, events: startLine, engine: engine})
		}
		read := func() []SessionStateName {
			got, err := ReadSessionStates(Config{RunDir: root}, t.TempDir(), engines, now)
			if err != nil {
				t.Fatalf("ReadSessionStates error = %v; want nil", err)
			}
			var names []SessionStateName
			for _, reading := range got {
				names = append(names, reading.State.Name)
			}
			return names
		}
		want := []SessionStateName{SessionBusy, SessionDead, SessionBusy}

		for range 3 {
			if got := read(); !reflect.DeepEqual(got, want) {
				t.Fatalf("ReadSessionStates states = %v; want %v (alpha, beta, the default alpha; the gamma run skipped)", got, want)
			}
		}
		writeReadRun(t, root, "run-d", readRun{outcome: runOutcomeRunning, events: startLine, engine: "beta"})
		want = append(want, SessionDead)
		if got := read(); !reflect.DeepEqual(got, want) {
			t.Errorf("ReadSessionStates states after run-d names beta = %v; want %v", got, want)
		}

		requireEngineSkipEpisode(t, buf.String(), filepath.Join(root, "run-d"))
	})
}

// writeReadRun writes the run directory name under root:
// its run.json, its events file and, when the run declares one, an existing output file.
func writeReadRun(t *testing.T, root, name string, run readRun) {
	t.Helper()
	runDir := filepath.Join(root, name)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	eventsPath := filepath.Join(runDir, eventsFileName)
	if run.sessionID == "" {
		run.sessionID = "recorded-session"
	}
	state := RunState{
		RunID: name, StrandGUID: "guid-" + name, StrandName: "hub:task:driver", SessionID: run.sessionID,
		EventsPath: eventsPath, Outcome: run.outcome, PID: 4343, PromptOffset: run.promptOffset, Engine: run.engine,
		RelaunchingAt: run.relaunchingAt, InTent: run.inTent, PromptPath: filepath.Join(runDir, promptFileName),
	}
	if run.outputExists {
		output := filepath.Join(runDir, "report.md")
		if err := os.WriteFile(output, []byte("done"), 0o644); err != nil {
			t.Fatal(err)
		}
		state.OutputFiles = []string{output}
	}
	if err := saveRunState(runDir, state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(eventsPath, []byte(run.events), 0o644); err != nil {
		t.Fatal(err)
	}
}
