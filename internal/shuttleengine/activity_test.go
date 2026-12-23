// activity_test.go covers the files-only readings of run directories written by the test.
// The ReadAgentActivity test replaces the liveness seam, so no process is spawned,
// and it runs an engine double that answers the transcript reading.
// The seam is process-global state, so that test does not run in parallel.

package shuttleengine

import (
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

// activityRun describes one run directory under the run-directory root.
type activityRun struct {
	outcome      string
	pid          int
	strandName   string
	events       string
	promptOffset int64
	// noEventsFile leaves the events file unwritten.
	noEventsFile bool
	// engine is the engine name the record carries; empty leaves the record naming none.
	engine string
	// stampWritten, when set, writes the run's activity stamp with that modification time.
	stampWritten time.Time
	// beatWritten, when set, writes the run's session beat with that modification time.
	beatWritten time.Time
	// relaunchingAt is the RFC 3339 relaunching mark the record carries; empty leaves none.
	relaunchingAt string
}

func TestReadAgentActivity(t *testing.T) {
	tiergate.Require(t, 0)
	const livePID = 4242
	prev := isAlive
	isAlive = func(pid int) bool { return pid == livePID }
	t.Cleanup(func() { isAlive = prev })

	created := time.Date(2026, 10, 7, 9, 0, 0, 0, time.UTC)
	eventsWritten := created.Add(10 * time.Minute)
	transcriptWritten := created.Add(20 * time.Minute)
	live := activityRun{outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", events: "STOP:turn\n"}
	// The relaunching marks are read against the real clock, with a bound of twice the config's startup timeout.
	const startupTimeoutS = 30
	markedWithin := time.Now().Add(-time.Second).UTC().Format(time.RFC3339)
	markedPast := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	limited := map[string]TurnEndActivity{"turn": {TranscriptModTime: transcriptWritten, APIError: true, APIErrorText: "You've hit your weekly limit", UsageLimit: UsageLimit{Limited: true}}}

	tests := []struct {
		name string
		runs map[string]activityRun
		// transcript answers the engine's transcript reading by turn-end message;
		// nil runs the plain engine with no ActivityReader.
		transcript map[string]TurnEndActivity
		// signals gives the engine a session-signal parser.
		signals bool
		want    []AgentActivity
	}{
		{
			name:    "a stamped stop followed by an idle notice reads the stop's stamp, not the file's write time",
			runs:    map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", events: "SIG-STOP@2026-10-07T09:05:00Z\nSIG-IDLE@2026-10-07T09:15:00Z\n"}},
			signals: true,
			want:    []AgentActivity{{StrandName: "hub:task:driver", LastActivity: created.Add(5 * time.Minute)}},
		},
		{
			name:    "an unstamped stop reads the file's write time as before",
			runs:    map[string]activityRun{"run-a": live},
			signals: true,
			want:    []AgentActivity{{StrandName: "hub:task:driver", LastActivity: eventsWritten}},
		},
		{
			name:    "a file with only an idle notice reads no events activity",
			runs:    map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", events: "SIG-IDLE@2026-10-07T09:15:00Z\n"}},
			signals: true,
			want:    []AgentActivity{{StrandName: "hub:task:driver", LastActivity: created}},
		},
		{
			name:    "a stop before the prompt offset still counts when none follows it",
			runs:    map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", events: "SIG-STOP@2026-10-07T09:05:00Z\nSIG-IDLE@2026-10-07T09:15:00Z\n", promptOffset: int64(len("SIG-STOP@2026-10-07T09:05:00Z\n"))}},
			signals: true,
			want:    []AgentActivity{{StrandName: "hub:task:driver", LastActivity: created.Add(5 * time.Minute)}},
		},
		{
			name:       "transcript newer than the events file reports the transcript time",
			runs:       map[string]activityRun{"run-a": live},
			transcript: map[string]TurnEndActivity{"turn": {TranscriptModTime: transcriptWritten}},
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten}},
		},
		{
			name:       "an unreadable transcript falls back to the events file",
			runs:       map[string]activityRun{"run-a": live},
			transcript: map[string]TurnEndActivity{},
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: eventsWritten}},
		},
		{
			name: "an engine without the capability is judged by the events file",
			runs: map[string]activityRun{"run-a": live},
			want: []AgentActivity{{StrandName: "hub:task:driver", LastActivity: eventsWritten}},
		},
		{
			name: "a run with no events file falls back to its creation time",
			runs: map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", noEventsFile: true}},
			want: []AgentActivity{{StrandName: "hub:task:driver", LastActivity: created}},
		},
		{
			name: "a run with no turn end yet is judged by its events file alone",
			runs: map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", events: "ASK:question\n"}},
			transcript: map[string]TurnEndActivity{
				"": {TranscriptModTime: transcriptWritten},
			},
			want: []AgentActivity{{StrandName: "hub:task:driver", LastActivity: eventsWritten}},
		},
		{
			name:       "an API-error turn end is reported with its text",
			runs:       map[string]activityRun{"run-a": live},
			transcript: map[string]TurnEndActivity{"turn": {TranscriptModTime: transcriptWritten, APIError: true, APIErrorText: "API Error: 529 overloaded"}},
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten, APIError: true, APIErrorText: "API Error: 529 overloaded"}},
		},
		{
			name:       "a usage-limited turn end carries its limit",
			runs:       map[string]activityRun{"run-a": live},
			transcript: map[string]TurnEndActivity{"turn": {TranscriptModTime: transcriptWritten, APIError: true, APIErrorText: "You've hit your weekly limit", UsageLimit: UsageLimit{Limited: true, ResetsAt: transcriptWritten.Add(time.Hour)}}},
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten, APIError: true, APIErrorText: "You've hit your weekly limit", UsageLimit: UsageLimit{Limited: true, ResetsAt: transcriptWritten.Add(time.Hour)}}},
		},
		{
			name: "a usage limit on a turn end before the prompt offset is not the run's own",
			runs: map[string]activityRun{"run-a": {
				outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver",
				events: "STOP:skill\nSTOP:turn\n", promptOffset: int64(len("STOP:skill\n")),
			}},
			transcript: map[string]TurnEndActivity{
				"skill": {UsageLimit: UsageLimit{Limited: true, ResetsAt: transcriptWritten.Add(time.Hour)}},
				"turn":  {TranscriptModTime: transcriptWritten},
			},
			want: []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten}},
		},
		{
			name: "turn ends before the prompt offset are not the run's own",
			runs: map[string]activityRun{"run-a": {
				outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver",
				events: "STOP:skill\nSTOP:turn\n", promptOffset: int64(len("STOP:skill\n")),
			}},
			transcript: map[string]TurnEndActivity{
				"skill": {APIError: true, APIErrorText: "from the skill load"},
				"turn":  {TranscriptModTime: transcriptWritten},
			},
			want: []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten}},
		},
		{
			name: "a first turn not yet ended reads the session's activity through the turn end before the prompt offset, without its API error",
			runs: map[string]activityRun{"run-a": {
				outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver",
				events: "STOP:skill\n", promptOffset: int64(len("STOP:skill\n")),
			}},
			transcript: map[string]TurnEndActivity{
				"skill": {TranscriptModTime: transcriptWritten, APIError: true, APIErrorText: "from the skill load"},
			},
			want: []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten}},
		},
		{
			name: "an API error that ends the run's first turn is the run's own, read from its hook line",
			runs: map[string]activityRun{"run-a": {
				outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver",
				events: "STOP:skill\nSIG-APIERR:overloaded\n", promptOffset: int64(len("STOP:skill\n")),
			}},
			transcript: map[string]TurnEndActivity{"skill": {TranscriptModTime: transcriptWritten}},
			signals:    true,
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: eventsWritten, APIError: true, APIErrorText: "overloaded"}},
		},
		{
			name:       "a turn end newer than an API-error turn end reads no API error",
			runs:       map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", events: "SIG-APIERR:overloaded\nSTOP:turn\n"}},
			transcript: map[string]TurnEndActivity{"turn": {TranscriptModTime: transcriptWritten}},
			signals:    true,
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten}},
		},
		{
			name: "a prompt offset past the end of the file reads the whole file as the session's earlier activity",
			runs: map[string]activityRun{"run-a": {
				outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver",
				events: "STOP:skill\n", promptOffset: 1000,
			}},
			transcript: map[string]TurnEndActivity{
				"skill": {TranscriptModTime: transcriptWritten, APIError: true, APIErrorText: "from the skill load"},
			},
			want: []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten}},
		},
		{
			name: "a record without a strand name reports the strand guid",
			runs: map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, events: "STOP:turn\n"}},
			want: []AgentActivity{{StrandName: "guid-run-a", LastActivity: eventsWritten}},
		},
		{
			name:       "an activity stamp newer than the transcript and the events file is the last activity",
			runs:       map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", events: "STOP:turn\n", stampWritten: transcriptWritten.Add(10 * time.Minute)}},
			transcript: map[string]TurnEndActivity{"turn": {TranscriptModTime: transcriptWritten}},
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten.Add(10 * time.Minute)}},
		},
		{
			name:       "an activity stamp older than the transcript leaves the transcript time",
			runs:       map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver", events: "STOP:turn\n", stampWritten: created.Add(time.Minute)}},
			transcript: map[string]TurnEndActivity{"turn": {TranscriptModTime: transcriptWritten}},
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten}},
		},
		{
			name:       "a running run whose waiter is gone reads its activity without its API error or usage limit",
			runs:       map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: 4343, strandName: "hub:task:driver", events: "STOP:turn\n", stampWritten: transcriptWritten.Add(time.Minute)}},
			transcript: map[string]TurnEndActivity{"turn": {TranscriptModTime: transcriptWritten, APIError: true, APIErrorText: "You've hit your weekly limit", UsageLimit: UsageLimit{Limited: true}}},
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten.Add(time.Minute), WaiterGone: true}},
		},
		{
			name:       "a relaunching record within its bound is listed relaunching, with no usage limit and no gone waiter",
			runs:       map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: 4343, strandName: "hub:task:driver", events: "STOP:turn\n", relaunchingAt: markedWithin}},
			transcript: limited,
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten, Relaunching: true}},
		},
		{
			name:       "a relaunching record past its bound with a dead waiter reads waiter-gone",
			runs:       map[string]activityRun{"run-a": {outcome: runOutcomeRunning, pid: 4343, strandName: "hub:task:driver", events: "STOP:turn\n", relaunchingAt: markedPast}},
			transcript: limited,
			want:       []AgentActivity{{StrandName: "hub:task:driver", LastActivity: transcriptWritten, WaiterGone: true}},
		},
		{
			name: "a finished run is skipped, and dead-pid and pid-less running runs are read",
			runs: map[string]activityRun{
				"run-a": {outcome: runOutcomeRunning, pid: 4343, events: "STOP:turn\n"},
				"run-b": {outcome: runOutcomeRunning, events: "STOP:turn\n"},
				"run-c": {outcome: string(OutcomeDone), pid: livePID, events: "STOP:turn\n"},
				"run-d": live,
			},
			want: []AgentActivity{
				{StrandName: "guid-run-a", LastActivity: eventsWritten, WaiterGone: true},
				{StrandName: "guid-run-b", LastActivity: eventsWritten, WaiterGone: true},
				{StrandName: "hub:task:driver", LastActivity: eventsWritten},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for name, run := range tt.runs {
				writeActivityRun(t, root, name, run, created, eventsWritten)
			}
			var engine Engine = &fakeEngine{}
			if tt.transcript != nil || tt.signals {
				engine = &activityEngine{fakeEngine: &fakeEngine{}, byMessage: tt.transcript}
			}
			if tt.signals {
				engine = signalActivityEngine{engine.(*activityEngine)}
			}

			got, err := ReadAgentActivity(Config{RunDir: root, StartupTimeoutS: startupTimeoutS}, t.TempDir(), singleEngineSet(engine))

			if err != nil {
				t.Fatalf("ReadAgentActivity error = %v; want nil", err)
			}
			// File modification times come back in the local zone; compare them as instants.
			for i := range got {
				got[i].LastActivity = got[i].LastActivity.UTC()
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ReadAgentActivity = %+v; want %+v", got, tt.want)
			}
		})
	}

	t.Run("an absent root returns none", func(t *testing.T) {
		got, err := ReadAgentActivity(Config{RunDir: filepath.Join(t.TempDir(), "missing")}, t.TempDir(), singleEngineSet(&fakeEngine{}))
		if err != nil || got != nil {
			t.Errorf("ReadAgentActivity = (%v, %v); want (nil, nil)", got, err)
		}
	})

	// It captures the process-global logger at Debug, so it does not run in parallel.
	t.Run("events that fail to parse log once per episode", func(t *testing.T) {
		buf := logcapture.CaptureVerbose(t)
		logger.SetVerbosity(2)
		root := t.TempDir()
		writeActivityRun(t, root, "run-a", live, created, eventsWritten)
		engine := &fakeEngine{ParseEventsFailCount: 3}

		for range 4 {
			if _, err := ReadAgentActivity(Config{RunDir: root}, t.TempDir(), singleEngineSet(engine)); err != nil {
				t.Fatal(err)
			}
		}

		requireFailureEpisode(t, buf.String(), "could not parse a run's events", 2, "run events parse again")
	})

	// It captures the process-global logger at Debug, so it does not run in parallel.
	t.Run("a pre-offset part that fails to parse after the own part parsed logs one episode", func(t *testing.T) {
		buf := logcapture.CaptureVerbose(t)
		logger.SetVerbosity(2)
		root := t.TempDir()
		run := activityRun{
			outcome: runOutcomeRunning, pid: livePID, strandName: "hub:task:driver",
			events: "BAD\nnoise\n", promptOffset: int64(len("BAD\n")),
		}
		writeActivityRun(t, root, "run-a", run, created, eventsWritten)
		engine := &fakeEngine{ParseEventsFailOn: "BAD"}

		for range 4 {
			if _, err := ReadAgentActivity(Config{RunDir: root}, t.TempDir(), singleEngineSet(engine)); err != nil {
				t.Fatal(err)
			}
		}

		failure := "could not parse a run's events"
		if got := countLevelLines(buf.String(), "WARN", failure); got != 1 {
			t.Errorf("WARN lines of %q = %d, want 1; log: %s", failure, got, buf.String())
		}
		if got := countLevelLines(buf.String(), "INFO", "run events parse again"); got != 0 {
			t.Errorf("INFO recovery lines = %d, want 0; log: %s", got, buf.String())
		}
	})

	// It captures the process-global logger at Debug, so it does not run in parallel.
	t.Run("a running record whose waiter is gone logs once per episode until it reads live", func(t *testing.T) {
		buf := logcapture.CaptureVerbose(t)
		logger.SetVerbosity(2)
		root := t.TempDir()
		waiterless := live
		waiterless.pid = 4343
		writeActivityRun(t, root, "run-a", waiterless, created, eventsWritten)
		writeActivityRun(t, root, "run-b", activityRun{outcome: runOutcomeRunning, events: "STOP:turn\n"}, created, eventsWritten)
		writeActivityRun(t, root, "run-c", activityRun{outcome: string(OutcomeDone), pid: 4343, events: "STOP:turn\n"}, created, eventsWritten)
		read := func() []AgentActivity {
			got, err := ReadAgentActivity(Config{RunDir: root}, t.TempDir(), singleEngineSet(&fakeEngine{}))
			if err != nil {
				t.Fatalf("ReadAgentActivity error = %v; want nil", err)
			}
			return got
		}

		for range 3 {
			if got := read(); len(got) != 2 {
				t.Fatalf("ReadAgentActivity = %+v; want the waiterless and the pid-less running runs read", got)
			}
		}
		writeActivityRun(t, root, "run-a", live, created, eventsWritten)
		if got := read(); len(got) != 2 {
			t.Fatalf("ReadAgentActivity = %+v; want the run whose waiter is live again and the pid-less run", got)
		}

		log := buf.String()
		requireFailureEpisode(t, log, "reads running but its waiting process is gone", 2, waiterlessRecovered)

		// A record that stops reading running, or vanishes, ends an open episode with one Info each.
		writeActivityRun(t, root, "run-a", waiterless, created, eventsWritten)
		read()
		finished := waiterless
		finished.outcome = string(OutcomeDone)
		writeActivityRun(t, root, "run-a", finished, created, eventsWritten)
		read()
		read()
		if got := countLevelLines(buf.String(), "INFO", waiterlessRecovered); got != 2 {
			t.Errorf("INFO lines of %q after the record turned terminal = %d, want 2; log: %s", waiterlessRecovered, got, buf.String())
		}
		writeActivityRun(t, root, "run-a", waiterless, created, eventsWritten)
		read()
		if err := os.Remove(filepath.Join(root, "run-a", runStateFileName)); err != nil {
			t.Fatal(err)
		}
		read()
		read()
		if got := countLevelLines(buf.String(), "INFO", waiterlessRecovered); got != 3 {
			t.Errorf("INFO lines of %q after the record vanished = %d, want 3; log: %s", waiterlessRecovered, got, buf.String())
		}

		if !strings.Contains(log, filepath.Join(root, "run-a")) {
			t.Errorf("log names no run-a directory; log: %s", log)
		}
		for _, other := range []string{"run-b", "run-c"} {
			if strings.Contains(log, filepath.Join(root, other)) {
				t.Errorf("log names %s, a pid-less or finished record; log: %s", other, log)
			}
		}
	})

	// It captures the process-global logger at Debug, so it does not run in parallel.
	t.Run("each run is read through the engine its record names", func(t *testing.T) {
		buf := logcapture.CaptureVerbose(t)
		logger.SetVerbosity(2)
		root := t.TempDir()
		alphaWritten, betaWritten := created.Add(20*time.Minute), created.Add(30*time.Minute)
		engines := NewEngineSet("alpha", map[string]Engine{
			"alpha": &activityEngine{fakeEngine: &fakeEngine{}, byMessage: map[string]TurnEndActivity{"turn": {TranscriptModTime: alphaWritten}}},
			"beta":  &activityEngine{fakeEngine: &fakeEngine{}, byMessage: map[string]TurnEndActivity{"turn": {TranscriptModTime: betaWritten}}},
		})
		for name, engine := range map[string]string{"run-a": "alpha", "run-b": "beta", "run-c": "", "run-d": "gamma"} {
			run := live
			run.engine = engine
			writeActivityRun(t, root, name, run, created, eventsWritten)
		}
		read := func() []AgentActivity {
			got, err := ReadAgentActivity(Config{RunDir: root}, t.TempDir(), engines)
			if err != nil {
				t.Fatalf("ReadAgentActivity error = %v; want nil", err)
			}
			for i := range got {
				got[i].LastActivity = got[i].LastActivity.UTC()
			}
			return got
		}
		want := []AgentActivity{
			{StrandName: "hub:task:driver", LastActivity: alphaWritten},
			{StrandName: "hub:task:driver", LastActivity: betaWritten},
			{StrandName: "hub:task:driver", LastActivity: alphaWritten},
		}

		for range 3 {
			if got := read(); !reflect.DeepEqual(got, want) {
				t.Fatalf("ReadAgentActivity = %+v; want %+v (alpha, beta, the default alpha; the gamma run skipped)", got, want)
			}
		}
		rewritten := live
		rewritten.engine = "beta"
		writeActivityRun(t, root, "run-d", rewritten, created, eventsWritten)
		want = append(want, AgentActivity{StrandName: "hub:task:driver", LastActivity: betaWritten})
		if got := read(); !reflect.DeepEqual(got, want) {
			t.Errorf("ReadAgentActivity after run-d names beta = %+v; want %+v", got, want)
		}

		requireEngineSkipEpisode(t, buf.String(), filepath.Join(root, "run-d"))
	})
}

// TestReadNewestRunEnd covers the end-time reading over run directories written by the test.
// It reads no liveness seam, so it runs in parallel.
func TestReadNewestRunEnd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	created := time.Date(2026, 11, 1, 11, 0, 0, 0, time.UTC)
	type endedRun struct {
		outcome   string
		recordAt  time.Time
		noRecord  bool
		corrupted bool
	}
	tests := []struct {
		name string
		runs map[string]endedRun
		// endStamp is the run-end stamp's modification time, zero for no stamp.
		endStamp time.Time
		want     time.Time
	}{
		{
			name: "NoRunReadsZero",
		},
		{
			name:     "TheEndStampOfARemovedRunCountsWithNoRecordLeft",
			endStamp: created.Add(30 * time.Minute),
			want:     created.Add(30 * time.Minute),
		},
		{
			name:     "AnEndStampNewerThanEveryRecordWins",
			runs:     map[string]endedRun{"run-a": {outcome: "done", recordAt: created.Add(10 * time.Minute)}},
			endStamp: created.Add(30 * time.Minute),
			want:     created.Add(30 * time.Minute),
		},
		{
			name:     "ARecordNewerThanTheEndStampWins",
			runs:     map[string]endedRun{"run-a": {outcome: "died", recordAt: created.Add(40 * time.Minute)}},
			endStamp: created.Add(30 * time.Minute),
			want:     created.Add(40 * time.Minute),
		},
		{
			name: "OnlyARunningRunReadsZero",
			runs: map[string]endedRun{"run-a": {outcome: runOutcomeRunning, recordAt: created.Add(time.Hour)}},
		},
		{
			name: "TheNewestEndedRecordWins",
			runs: map[string]endedRun{
				"run-a": {outcome: "done", recordAt: created.Add(10 * time.Minute)},
				"run-b": {outcome: "died", recordAt: created.Add(20 * time.Minute)},
				"run-c": {outcome: runOutcomeStopped, recordAt: created.Add(15 * time.Minute)},
			},
			want: created.Add(20 * time.Minute),
		},
		{
			name: "ANewerRunningRecordIsNoEnd",
			runs: map[string]endedRun{
				"run-a": {outcome: "done", recordAt: created.Add(10 * time.Minute)},
				"run-b": {outcome: runOutcomeRunning, recordAt: created.Add(time.Hour)},
			},
			want: created.Add(10 * time.Minute),
		},
		{
			name: "ADirectoryWithNoRecordOrAnUndecodableRecordIsSkipped",
			runs: map[string]endedRun{
				"run-a": {outcome: "done", recordAt: created.Add(10 * time.Minute)},
				"run-b": {noRecord: true},
				"run-c": {corrupted: true, recordAt: created.Add(time.Hour)},
			},
			want: created.Add(10 * time.Minute),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, run := range tt.runs {
				runDir := filepath.Join(root, name)
				if err := os.MkdirAll(runDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if run.noRecord {
					continue
				}
				recordPath := filepath.Join(runDir, runStateFileName)
				if run.corrupted {
					if err := os.WriteFile(recordPath, []byte("{not json"), 0o644); err != nil {
						t.Fatal(err)
					}
				} else if err := saveRunState(runDir, RunState{RunID: name, Outcome: run.outcome, CreatedAt: created.Format(time.RFC3339)}); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(recordPath, run.recordAt, run.recordAt); err != nil {
					t.Fatal(err)
				}
			}
			if !tt.endStamp.IsZero() {
				if err := stampRunEnd(root, tt.endStamp); err != nil {
					t.Fatal(err)
				}
			}
			got, err := ReadNewestRunEnd(Config{RunDir: root}, t.TempDir())
			if err != nil || !got.Equal(tt.want) {
				t.Errorf("ReadNewestRunEnd() = %v, %v; want %v, nil", got, err, tt.want)
			}
		})
	}

	t.Run("AnAbsentRootReadsZero", func(t *testing.T) {
		t.Parallel()
		got, err := ReadNewestRunEnd(Config{RunDir: filepath.Join(t.TempDir(), "missing")}, t.TempDir())
		if err != nil || !got.IsZero() {
			t.Errorf("ReadNewestRunEnd() = %v, %v; want the zero time, nil", got, err)
		}
	})
}

// TestReadStrandSessionWrites covers the reading of one strand's session writes over run directories written by the test.
// It reads no liveness seam, so it runs in parallel.
func TestReadStrandSessionWrites(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	created := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	eventsWritten := created.Add(10 * time.Minute)
	driver := func(strandName string) bool { return strandName == "hub:task:driver" }
	other := activityRun{outcome: runOutcomeRunning, strandName: "hub:task:writer", events: "STOP:turn\n", stampWritten: created.Add(time.Hour)}
	tests := []struct {
		name      string
		runs      map[string]activityRun
		wantAt    time.Time
		wantFound bool
	}{
		{
			name: "TheNewestEventsFileOrStampOfTheStrandsRunsWinsWhateverTheirOutcome",
			runs: map[string]activityRun{
				"run-a": {outcome: runOutcomeRunning, strandName: "hub:task:driver", events: "STOP:turn\n", stampWritten: created.Add(5 * time.Minute)},
				"run-b": {outcome: string(OutcomeDone), strandName: "hub:task:driver", noEventsFile: true, stampWritten: created.Add(30 * time.Minute)},
				"run-c": other,
			},
			wantAt:    created.Add(30 * time.Minute),
			wantFound: true,
		},
		{
			name:      "AnEventsFileNewerThanTheStampWins",
			runs:      map[string]activityRun{"run-a": {outcome: runOutcomeRunning, strandName: "hub:task:driver", events: "STOP:turn\n", stampWritten: created.Add(time.Minute)}},
			wantAt:    eventsWritten,
			wantFound: true,
		},
		{
			name: "ASessionBeatDuringALongToolCallWins",
			runs: map[string]activityRun{
				"run-a": {outcome: runOutcomeRunning, strandName: "hub:task:driver", events: "STOP:turn\n", stampWritten: created.Add(15 * time.Minute), beatWritten: created.Add(40 * time.Minute)},
			},
			wantAt:    created.Add(40 * time.Minute),
			wantFound: true,
		},
		{
			name: "OnlyRunsOfAnotherStrandReadNone",
			runs: map[string]activityRun{"run-c": other},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, run := range tt.runs {
				writeActivityRun(t, root, name, run, created, eventsWritten)
			}

			at, found, err := ReadStrandSessionWrites(Config{RunDir: root}, t.TempDir(), driver)

			if err != nil || found != tt.wantFound || !at.Equal(tt.wantAt) {
				t.Errorf("ReadStrandSessionWrites() = %v, %v, %v; want %v, %v, nil", at, found, err, tt.wantAt, tt.wantFound)
			}
		})
	}

	t.Run("AnAbsentRootReadsNone", func(t *testing.T) {
		t.Parallel()
		at, found, err := ReadStrandSessionWrites(Config{RunDir: filepath.Join(t.TempDir(), "missing")}, t.TempDir(), driver)
		if err != nil || found || !at.IsZero() {
			t.Errorf("ReadStrandSessionWrites() = %v, %v, %v; want the zero time, false, nil", at, found, err)
		}
	})
}

// writeActivityRun writes a run directory named name under root.
// It writes run.json, the activity stamp and the session beat when the run sets them, and the events file.
// The events file is stamped with eventsWritten unless the run has none.
func writeActivityRun(t *testing.T, root, name string, run activityRun, created, eventsWritten time.Time) {
	t.Helper()
	runDir := filepath.Join(root, name)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	eventsPath := filepath.Join(runDir, eventsFileName)
	state := RunState{
		RunID: name, StrandGUID: "guid-" + name, StrandName: run.strandName, EventsPath: eventsPath,
		CreatedAt: created.Format(time.RFC3339), Outcome: run.outcome, PID: run.pid, PromptOffset: run.promptOffset, Engine: run.engine,
		RelaunchingAt: run.relaunchingAt,
	}
	if err := saveRunState(runDir, state); err != nil {
		t.Fatal(err)
	}
	for fileName, written := range map[string]time.Time{ActivityStampFileName: run.stampWritten, SessionBeatFileName: run.beatWritten} {
		if written.IsZero() {
			continue
		}
		path := filepath.Join(runDir, fileName)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, written, written); err != nil {
			t.Fatal(err)
		}
	}
	if run.noEventsFile {
		return
	}
	if err := os.WriteFile(eventsPath, []byte(run.events), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(eventsPath, eventsWritten, eventsWritten); err != nil {
		t.Fatal(err)
	}
}
