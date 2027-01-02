// sessionend_test.go covers the session-end hook on the stop path, where a run's record alone reports the ended session.

package shuttleengine

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunner_SessionEnd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reading := SessionUsage{Known: true, Fresh: 100, CacheRead: 900, SplitKnown: true, Input: 40, CacheWrite: 10, Output: 50}
	started := time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)
	stopped := started.Add(12 * time.Minute)

	tests := []struct {
		name     string
		reader   bool
		recorded string
		// resumed makes the record's run a later one that resumed the session.
		resumed bool
		// finishedStop ends the run through StopFinishedStrand, over a record naming one output file.
		finishedStop bool
		// written writes that output file before the stop.
		written bool
		// events is the run's events file, none when empty.
		events    string
		wantCalls int
		wantDone  bool
		wantUsage SessionUsage
		// wantIDs is every id the ended session had, oldest first; nil stands for the launched one alone.
		wantIDs []string
	}{
		{
			name: "SessionThatGotNewIDsIsReadUnderEachOnce", reader: true, recorded: runOutcomeRunning,
			events:    "SESSION@2026-11-05T09:00:00Z|session-1\nEND@2026-11-05T09:01:00Z|session-2\nEND@2026-11-05T09:02:00Z|session-3\nEND@2026-11-05T09:03:00Z|session-2\n",
			wantCalls: 1, wantUsage: reading, wantIDs: []string{"session-1", "session-3", "session-2"},
		},
		{name: "RunningRecordOnAReaderEngine", reader: true, recorded: runOutcomeRunning, wantCalls: 1, wantUsage: reading},
		{name: "RunningRecordOnAnEngineWithoutTheCapability", recorded: runOutcomeRunning, wantCalls: 1},
		{name: "ResumedSessionReportsItsFirstStart", recorded: runOutcomeRunning, resumed: true, wantCalls: 1},
		{name: "TerminalRecordIsNotReportedAgain", reader: true, recorded: string(OutcomeDied)},
		{name: "FinishedRunIsReportedDone", reader: true, recorded: runOutcomeRunning, finishedStop: true, written: true, wantCalls: 1, wantDone: true, wantUsage: reading},
		{name: "UnfinishedRunOfAFinishedStopIsReportedStopped", recorded: runOutcomeRunning, finishedStop: true, wantCalls: 1},
		{name: "TerminalRecordOfAFinishedStopIsNotReported", recorded: string(OutcomeDied), finishedStop: true, written: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var engine Engine = &fakeEngine{}
			usage := &usageEngine{reading: reading}
			if tt.reader {
				engine = usage
			}
			fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}}}
			fx := newFixture(t, fake, engine, withConfig(fastConfig), withSeparateRunDir(), withClock(newFakeClock(stopped)))
			record := RunState{
				RunID: "run-1", StrandGUID: "strand-1", SessionID: "session-1", Engine: "fake", Role: "sampler", Model: "opus",
				CreatedAt: started.Format(time.RFC3339), Outcome: tt.recorded,
			}
			if tt.resumed {
				record.SessionStartedAt = record.CreatedAt
				record.CreatedAt = started.Add(5 * time.Minute).Format(time.RFC3339)
			}
			if tt.finishedStop {
				output := filepath.Join(t.TempDir(), "report.yaml")
				record.OutputFiles = []string{output}
				if tt.written {
					if err := os.WriteFile(output, []byte("status: OK\n"), 0o644); err != nil {
						t.Fatalf("write output file: %v", err)
					}
				}
			}
			runDir := filepath.Join(fx.RunRoot, "run-1")
			if err := os.MkdirAll(runDir, 0o755); err != nil {
				t.Fatalf("mkdir run dir: %v", err)
			}
			record.EventsPath = filepath.Join(runDir, eventsFileName)
			if err := os.WriteFile(record.EventsPath, []byte(tt.events), 0o644); err != nil {
				t.Fatalf("write events file: %v", err)
			}
			if err := saveRunState(runDir, record); err != nil {
				t.Fatalf("saveRunState: %v", err)
			}
			var ends []SessionEnd
			fx.Runner.SetSessionEnd(func(end SessionEnd) {
				ends = append(ends, end)
				if len(fake.RemoveStrandCalls) != 1 {
					t.Errorf("strand removals before the session end = %d; want 1", len(fake.RemoveStrandCalls))
				}
			})

			stop := fx.Runner.StopStrand
			if tt.finishedStop {
				stop = fx.Runner.StopFinishedStrand
			}
			for range 2 {
				if err := stop("strand-1"); err != nil {
					t.Fatalf("stop error = %v; want nil", err)
				}
			}

			if len(ends) != tt.wantCalls {
				t.Fatalf("session end calls = %+v; want %d", ends, tt.wantCalls)
			}
			if tt.wantCalls == 0 {
				return
			}
			got := ends[0]
			if !got.StartedAt.Equal(started) || !got.EndedAt.Equal(stopped) {
				t.Errorf("session end times = %v to %v; want %v to %v", got.StartedAt, got.EndedAt, started, stopped)
			}
			got.StartedAt, got.EndedAt = time.Time{}, time.Time{}
			wantOutcome := Outcome(runOutcomeStopped)
			if tt.wantDone {
				wantOutcome = OutcomeDone
			}
			want := SessionEnd{SessionID: "session-1", Engine: "fake", Role: "sampler", Model: "opus", Worktree: fx.Runner.paneCwd, Outcome: wantOutcome, Usage: tt.wantUsage}
			wantRead := []string{"session-1"}
			if tt.wantIDs != nil {
				wantRead = tt.wantIDs
				want.SessionID, want.EarlierSessionIDs = tt.wantIDs[len(tt.wantIDs)-1], tt.wantIDs[:len(tt.wantIDs)-1]
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("session end = %+v; want %+v", got, want)
			}
			if tt.reader && (len(usage.calls) != 1 || !slices.Equal(usage.calls[0].SessionIDs, wantRead)) {
				t.Errorf("SessionUsage calls = %+v; want one over %v", usage.calls, wantRead)
			}
		})
	}
}
