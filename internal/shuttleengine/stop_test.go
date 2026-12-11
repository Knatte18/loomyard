package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// statusHookReed wraps a fakeReed and runs onStatus, when set, at the start of every Status probe.
type statusHookReed struct {
	*fakeReed
	onStatus func()
}

func (r *statusHookReed) Status() (reedengine.StatusResult, error) {
	if r.onStatus != nil {
		r.onStatus()
	}
	return r.fakeReed.Status()
}

// deadPID is above the kernel's pid_max (at most 2^22), so no process carries it.
const deadPID = 1 << 30

// recordSeenReed wraps a fakeReed and notes the outcome run.json holds at the moment a strand is removed.
type recordSeenReed struct {
	*fakeReed
	runDir          string
	outcomeAtRemove string
}

func (r *recordSeenReed) RemoveStrand(guid string, recursive bool) (reedengine.Removed, error) {
	if record, found, err := loadRunState(r.runDir); err == nil && found {
		r.outcomeAtRemove = record.Outcome
	}
	return r.fakeReed.RemoveStrand(guid, recursive)
}

// TestStop_RecordsTheStopBeforeRemovingTheStrand tables the handle form and the guid form.
func TestStop_RecordsTheStopBeforeRemovingTheStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	liveStrand := []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}
	tests := []struct {
		name         string
		outcome      string
		outputExists bool
		strands      []reedengine.StrandStatus
		statusErr    error
		removeErr    error
		wantOutcome  string
		wantRemoved  bool
		wantErr      bool
	}{
		{name: "running_run_is_recorded_stopped_then_removed", outcome: runOutcomeRunning, strands: liveStrand, wantOutcome: runOutcomeStopped, wantRemoved: true},
		{name: "running_run_with_every_output_file_keeps_running", outcome: runOutcomeRunning, outputExists: true, strands: liveStrand, wantOutcome: runOutcomeRunning, wantRemoved: true},
		{name: "terminal_died_record_keeps_its_outcome", outcome: "died", strands: liveStrand, wantOutcome: "died", wantRemoved: true},
		{name: "dead_strand_is_recorded_and_not_removed", outcome: runOutcomeRunning, strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1"}}, wantOutcome: runOutcomeStopped},
		{name: "dead_own_window_strand_is_recorded_and_removed", outcome: runOutcomeRunning, strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", OwnWindow: true, Present: true}}, wantOutcome: runOutcomeStopped, wantRemoved: true},
		{name: "own_window_strand_with_no_present_pane_is_recorded_and_not_removed", outcome: runOutcomeRunning, strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", OwnWindow: true}}, wantOutcome: runOutcomeStopped},
		{name: "removal_failure_leaves_the_record_terminal_and_returns_the_error", outcome: runOutcomeRunning, strands: liveStrand, removeErr: errors.New("reed down"), wantOutcome: runOutcomeStopped, wantRemoved: true, wantErr: true},
		{name: "probe_failure_leaves_the_record_terminal_and_removes_nothing", outcome: runOutcomeRunning, statusErr: errors.New("reed unreadable"), wantOutcome: runOutcomeStopped, wantErr: true},
	}
	for _, form := range []string{"handle", "guid"} {
		for _, tt := range tests {
			t.Run(form+"/"+tt.name, func(t *testing.T) {
				t.Parallel()

				fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: tt.strands}}, StatusErr: tt.statusErr, RemoveStrandErr: tt.removeErr}
				fx := newFixture(t, fake, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())
				outputFile := filepath.Join(fx.RunRoot, "out.md")
				if tt.outputExists {
					touchOutputFile(t, outputFile)
				}
				runDir := seedAttachRun(t, fx.RunRoot, "run-1", seedAttachRunOpts{
					strandGUID: "strand-1", outputFiles: []string{outputFile}, outcome: tt.outcome, includeOutcome: true,
				})
				seen := &recordSeenReed{fakeReed: fake, runDir: runDir}
				fx.Runner.reed = seen

				var err error
				if form == "handle" {
					record, _, loadErr := loadRunState(runDir)
					if loadErr != nil {
						t.Fatalf("loadRunState: %v", loadErr)
					}
					err = fx.newRun(Spec{OutputFiles: []string{outputFile}}, withRunDir(runDir), withRunState(record)).Stop()
				} else {
					err = fx.Runner.StopStrand("strand-1")
				}

				if (err != nil) != tt.wantErr {
					t.Fatalf("stop error = %v; want error: %v", err, tt.wantErr)
				}
				record, _, loadErr := loadRunState(runDir)
				if loadErr != nil {
					t.Fatalf("loadRunState: %v", loadErr)
				}
				if record.Outcome != tt.wantOutcome {
					t.Errorf("recorded outcome = %q; want %q", record.Outcome, tt.wantOutcome)
				}
				if record.Interrupted {
					t.Errorf("recorded Interrupted = true; want false for a stop on purpose")
				}
				if removed := len(fake.RemoveStrandCalls) > 0; removed != tt.wantRemoved {
					t.Errorf("strand removed = %v; want %v", removed, tt.wantRemoved)
				}
				if tt.wantRemoved && seen.outcomeAtRemove != tt.wantOutcome {
					t.Errorf("record read %q when the strand was removed; want %q written first", seen.outcomeAtRemove, tt.wantOutcome)
				}
			})
		}
	}
}

// TestStop_FailedRecordWriteRemovesNothingAndRestoresTheHandle covers a handle whose record cannot be written.
func TestStop_FailedRecordWriteRemovesNothingAndRestoresTheHandle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}}}
	fx := newFixture(t, fake, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	run := fx.newRun(Spec{OutputFiles: []string{filepath.Join(fx.RunRoot, "out.md")}},
		withRunDir(filepath.Join(blocker, "run")), withRunState(RunState{StrandGUID: "strand-1", Outcome: runOutcomeRunning}))

	if err := run.Stop(); err == nil {
		t.Fatal("Stop() error = nil; want the record write failure")
	}
	if len(fake.RemoveStrandCalls) != 0 {
		t.Errorf("RemoveStrand calls = %v; want none after a failed record write", fake.RemoveStrandCalls)
	}
	if run.state.Outcome != runOutcomeRunning || run.stopMarked {
		t.Errorf("handle outcome = %q, stopMarked = %v; want %q unmarked", run.state.Outcome, run.stopMarked, runOutcomeRunning)
	}
}

// TestStopStrand_UnrecordableStopRemovesNothing covers the guid form's record that cannot be read or rewritten.
// The read row calls stopRecorded because FindRun skips an unreadable record;
// only a record that turns unreadable after the scan reaches that refusal.
func TestStopStrand_UnrecordableStopRemovesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		corrupt func(t *testing.T, runDir string)
	}{
		{name: "unreadable_record", corrupt: func(t *testing.T, runDir string) {
			if err := os.WriteFile(filepath.Join(runDir, runStateFileName), []byte("{not json"), 0o644); err != nil {
				t.Fatalf("corrupt run.json: %v", err)
			}
		}},
		{name: "unwritable_record", corrupt: func(t *testing.T, runDir string) {
			if _, _, err := loadRunState(runDir); err != nil {
				t.Fatalf("loadRunState: %v", err)
			}
			permkit.Chmod(t, runDir, 0o555)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}}}
			fx := newFixture(t, fake, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())
			runDir := seedAttachRun(t, fx.RunRoot, "run-1", seedAttachRunOpts{
				strandGUID: "strand-1", outputFiles: []string{filepath.Join(fx.RunRoot, "out.md")}, outcome: runOutcomeRunning, includeOutcome: true,
			})
			tt.corrupt(t, runDir)
			before, err := os.ReadFile(filepath.Join(runDir, runStateFileName))
			if err != nil {
				t.Fatalf("read run.json: %v", err)
			}

			if err := fx.Runner.stopRecorded(runDir, "strand-1", false); err == nil {
				t.Fatal("stopRecorded() error = nil; want the record failure")
			}

			if len(fake.RemoveStrandCalls) != 0 {
				t.Errorf("RemoveStrand calls = %v; want none when the stop cannot be recorded", fake.RemoveStrandCalls)
			}
			after, err := os.ReadFile(filepath.Join(runDir, runStateFileName))
			if err != nil {
				t.Fatalf("read run.json: %v", err)
			}
			if string(after) != string(before) {
				t.Errorf("run.json = %s; want it untouched: %s", after, before)
			}
		})
	}
}

// TestStopStrand_RelaunchingRecordStopsAndRemovesTheHeldStrand covers the guid form over a relaunching record.
// Its strand is held and has no pane, which a stop removes because the relaunch ended its process on purpose.
func TestStopStrand_RelaunchingRecordStopsAndRemovesTheHeldStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", Held: true}}}}}
	fx := newFixture(t, fake, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())
	runDir := seedAttachRun(t, fx.RunRoot, "run-1", seedAttachRunOpts{
		strandGUID: "strand-1", outputFiles: []string{filepath.Join(fx.RunRoot, "out.md")}, outcome: runOutcomeRunning, includeOutcome: true,
		relaunchingAt: fx.Runner.clock.Now().Add(-time.Second).UTC().Format(time.RFC3339),
	})

	if err := fx.Runner.StopStrand("strand-1"); err != nil {
		t.Fatalf("StopStrand() error = %v; want nil", err)
	}

	record, _, err := loadRunState(runDir)
	if err != nil {
		t.Fatalf("loadRunState: %v", err)
	}
	if record.Outcome != runOutcomeStopped {
		t.Errorf("recorded outcome = %q; want %q", record.Outcome, runOutcomeStopped)
	}
	if len(fake.RemoveStrandCalls) != 1 || fake.RemoveStrandCalls[0].GUID != "strand-1" {
		t.Errorf("RemoveStrand calls = %v; want the one removal of the held strand-1", fake.RemoveStrandCalls)
	}
}

// TestStopStrand_GuidWithNoRunRecordIsRemovedByStrandAlone covers the guid form for a strand shuttle never recorded.
func TestStopStrand_GuidWithNoRunRecordIsRemovedByStrandAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-9", PaneID: "%9", Live: true}}}}}
	fx := newFixture(t, fake, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())

	if err := fx.Runner.StopStrand("strand-9"); err != nil {
		t.Fatalf("StopStrand() error = %v; want nil", err)
	}
	if len(fake.RemoveStrandCalls) != 1 || fake.RemoveStrandCalls[0].GUID != "strand-9" {
		t.Errorf("RemoveStrand calls = %v; want the one removal of strand-9", fake.RemoveStrandCalls)
	}
}

// TestRecordInterruptedStop_RecordsTheStopAndLeavesTheStrand pins what recording an interrupted stop leaves behind:
// the record reads stopped and interrupted, and no strand is removed.
// A guid with no run record is no error.
func TestRecordInterruptedStop_RecordsTheStopAndLeavesTheStrand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fake := &fakeReed{}
	fx := newFixture(t, fake, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())
	runDir := seedAttachRun(t, fx.RunRoot, "run-1", seedAttachRunOpts{
		strandGUID: "strand-1", sessionID: "session-1", outputFiles: []string{filepath.Join(fx.RunRoot, "never-written.md")},
		outcome: runOutcomeRunning, includeOutcome: true,
	})

	if err := fx.Runner.RecordInterruptedStop("strand-1"); err != nil {
		t.Fatalf("RecordInterruptedStop(strand-1) error = %v; want nil", err)
	}
	if err := fx.Runner.RecordInterruptedStop("strand-unrecorded"); err != nil {
		t.Errorf("RecordInterruptedStop(strand-unrecorded) error = %v; want nil", err)
	}

	record, _, err := loadRunState(runDir)
	if err != nil {
		t.Fatalf("loadRunState: %v", err)
	}
	if record.Outcome != runOutcomeStopped || !record.Interrupted {
		t.Errorf("record = outcome %q, interrupted %v; want %q, true", record.Outcome, record.Interrupted, runOutcomeStopped)
	}
	if len(fake.RemoveStrandCalls) != 0 {
		t.Errorf("RemoveStrand calls = %v; want none", fake.RemoveStrandCalls)
	}
}

// TestRunner_StopStepRuns_StopsOnlyTheStepsRuns covers the step form over one run-directory root:
// every running run tied to the step is stopped, and only a live or dead own-window strand is removed;
// a run whose strand is a dead window 0 one has its record stopped with no removal;
// a run whose strand is untracked or has its pane binding cleared is stopped only when no live process holds its session;
// otherwise it is listed as held and left running;
// a relaunching run, within its bound or past it, is stopped and its held, paneless strand removed;
// whoever holds its session does not matter;
// a run whose output files all exist is listed as finished and keeps reading running;
// an untied run with a removable strand is listed and left alone;
// a run of another step and a terminal run are left alone;
// and a failed stop is reported and skipped.
func TestRunner_StopStepRuns_StopsOnlyTheStepsRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tie := StepTie{StepsDir: "/steps", TraceID: "trace-a"}
	otherTie := StepTie{StepsDir: "/steps", TraceID: "trace-b"}
	strands := []reedengine.StrandStatus{
		{GUID: "guid-tied", PaneID: "%1", Live: true},
		{GUID: "guid-other", PaneID: "%2", Live: true},
		{GUID: "guid-untied", PaneID: "%3", Live: true},
		{GUID: "guid-terminal", PaneID: "%4", Live: true},
		{GUID: "guid-dead-own", PaneID: "%6", OwnWindow: true, Present: true},
		{GUID: "guid-dead-window0", PaneID: "%7", Present: true},
		{GUID: "guid-failing", PaneID: "%5", Live: true},
		{GUID: "guid-cleared"},
		{GUID: "guid-relaunching", Held: true},
		{GUID: "guid-relaunching-past", Held: true},
	}
	fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: strands}}}
	engine := &resumableFakeEngine{fakeEngine: &fakeEngine{}, heldSessions: map[string]int{"session-held": 4242}}
	fx := newFixture(t, fake, engine, withConfig(fastConfig), withSeparateRunDir())
	finishedFile := filepath.Join(t.TempDir(), "finished.md")
	touchOutputFile(t, finishedFile)
	seed := func(id string, record RunState) string {
		t.Helper()
		runDir := filepath.Join(fx.RunRoot, id)
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatalf("mkdir run dir: %v", err)
		}
		record.RunID = id
		// A run with no output file reads finished, which a stop never turns into a stopped record.
		if record.OutputFiles == nil {
			record.OutputFiles = []string{filepath.Join(fx.RunRoot, "never-written.md")}
		}
		if err := saveRunState(runDir, record); err != nil {
			t.Fatalf("saveRunState: %v", err)
		}
		return runDir
	}
	dirs := map[string]string{
		"tied":         seed("run-1", RunState{StrandGUID: "guid-tied", StrandName: "name-tied", Outcome: runOutcomeRunning, Step: &tie}),
		"other":        seed("run-2", RunState{StrandGUID: "guid-other", StrandName: "name-other", Outcome: runOutcomeRunning, Step: &otherTie}),
		"untied":       seed("run-3", RunState{StrandGUID: "guid-untied", StrandName: "name-untied", Outcome: runOutcomeRunning}),
		"terminal":     seed("run-4", RunState{StrandGUID: "guid-terminal", StrandName: "name-terminal", Outcome: "died", Step: &tie}),
		"dead-own":     seed("run-5", RunState{StrandGUID: "guid-dead-own", StrandName: "name-dead-own", Outcome: runOutcomeRunning, Step: &tie}),
		"dead-window0": seed("run-6", RunState{StrandGUID: "guid-dead-window0", StrandName: "name-dead-window0", Outcome: runOutcomeRunning, Step: &tie}),
		"untracked":    seed("run-8", RunState{StrandGUID: "guid-untracked", StrandName: "name-untracked", SessionID: "session-free", Outcome: runOutcomeRunning, Step: &tie}),
		"cleared":      seed("run-9", RunState{StrandGUID: "guid-cleared", StrandName: "name-cleared", SessionID: "session-free", Outcome: runOutcomeRunning, Step: &tie}),
		"held":         seed("run-91", RunState{StrandGUID: "guid-held", StrandName: "name-held", SessionID: "session-held", Outcome: runOutcomeRunning, Step: &tie}),
		"finished":     seed("run-92", RunState{StrandGUID: "guid-finished", StrandName: "name-finished", SessionID: "session-free", OutputFiles: []string{finishedFile}, Outcome: runOutcomeRunning, Step: &tie}),
		// Its session is one a live process holds, which a run with no relaunching mark would be left running for.
		"relaunching": seed("run-94", RunState{
			StrandGUID: "guid-relaunching", StrandName: "name-relaunching", SessionID: "session-held", Outcome: runOutcomeRunning, Step: &tie,
			RelaunchingAt: fx.Runner.clock.Now().Add(-time.Second).UTC().Format(time.RFC3339),
		}),
		// Its mark is past its bound, which a stop treats as it does a mark within it.
		"relaunching-past": seed("run-95", RunState{
			StrandGUID: "guid-relaunching-past", StrandName: "name-relaunching-past", SessionID: "session-held", Outcome: runOutcomeRunning, Step: &tie,
			RelaunchingAt: fx.Runner.clock.Now().Add(-(relaunchBound(fastConfig) + time.Minute)).UTC().Format(time.RFC3339),
		}),
	}

	report, err := fx.Runner.StopStepRuns(tie)
	if err != nil {
		t.Fatalf("StopStepRuns() error = %v", err)
	}
	if !slices.Equal(report.Stopped, []string{"name-tied", "name-dead-own", "name-dead-window0", "name-untracked", "name-cleared", "name-relaunching", "name-relaunching-past"}) ||
		!slices.Equal(report.Held, []string{"name-held"}) || !slices.Equal(report.Finished, []string{"name-finished"}) ||
		!slices.Equal(report.Untied, []string{"name-untied"}) || len(report.Failed) != 0 {
		t.Errorf("report = %+v; want the unheld tied runs stopped, the held one and the finished one listed, and the untied one listed", report)
	}
	if len(fake.RemoveStrandCalls) != 4 || fake.RemoveStrandCalls[0].GUID != "guid-tied" || fake.RemoveStrandCalls[1].GUID != "guid-dead-own" ||
		fake.RemoveStrandCalls[2].GUID != "guid-relaunching" || fake.RemoveStrandCalls[3].GUID != "guid-relaunching-past" {
		t.Errorf("RemoveStrand calls = %v; want the removals of guid-tied, guid-dead-own, guid-relaunching and guid-relaunching-past", fake.RemoveStrandCalls)
	}
	for name, wantOutcome := range map[string]string{"tied": runOutcomeStopped, "other": runOutcomeRunning, "untied": runOutcomeRunning, "terminal": "died", "dead-own": runOutcomeStopped, "dead-window0": runOutcomeStopped, "untracked": runOutcomeStopped, "cleared": runOutcomeStopped, "held": runOutcomeRunning, "finished": runOutcomeRunning, "relaunching": runOutcomeStopped, "relaunching-past": runOutcomeStopped} {
		record, _, err := loadRunState(dirs[name])
		if err != nil {
			t.Fatalf("loadRunState %s: %v", name, err)
		}
		if record.Outcome != wantOutcome {
			t.Errorf("%s run outcome = %q; want %q", name, record.Outcome, wantOutcome)
		}
		if wantInterrupted := wantOutcome == runOutcomeStopped; record.Interrupted != wantInterrupted {
			t.Errorf("%s run interrupted = %v; want %v, since a step stop records every stop it makes as interrupted", name, record.Interrupted, wantInterrupted)
		}
	}

	seed("run-7", RunState{StrandGUID: "guid-failing", Outcome: runOutcomeRunning, Step: &tie})
	fake.RemoveStrandErr = errors.New("reed down")
	report, err = fx.Runner.StopStepRuns(tie)
	if err != nil {
		t.Fatalf("StopStepRuns() with a failing removal error = %v; want the failure in the report", err)
	}
	if len(report.Stopped) != 0 || len(report.Failed) != 1 {
		t.Errorf("report = %+v; want the one tied running run listed as failed, none stopped", report)
	}
	for _, failure := range report.Failed {
		if failure.Strand == "" || !strings.Contains(failure.Error, "reed down") {
			t.Errorf("failure = %+v; want a strand name and the removal error text", failure)
		}
	}

	// A failing holder lookup leaves a live holder unruled out, so an untracked run stays running and is listed as held.
	engine.holderErr = errors.New("registry entry unreadable")
	lookupFailedDir := seed("run-93", RunState{StrandGUID: "guid-lookup-failed", StrandName: "name-lookup-failed", SessionID: "session-free", Outcome: runOutcomeRunning, Step: &tie})
	report, err = fx.Runner.StopStepRuns(tie)
	if err != nil {
		t.Fatalf("StopStepRuns() with a failing holder lookup error = %v", err)
	}
	if !slices.Contains(report.Held, "name-lookup-failed") || slices.Contains(report.Stopped, "name-lookup-failed") {
		t.Errorf("report = %+v; want the run with a failing holder lookup listed as held and not stopped", report)
	}
	if record, _, err := loadRunState(lookupFailedDir); err != nil || record.Outcome != runOutcomeRunning {
		t.Errorf("lookup-failed run outcome = %q (err %v); want %q", record.Outcome, err, runOutcomeRunning)
	}
}

// TestRunner_StopOrphanedStepRuns_StopsOnlyRunsWhoseWaiterIsGone covers the steps-directory form.
// A running run naming any step under the steps directory is stopped when its waiting process is gone or never recorded.
// A run whose waiter lives, or whose relaunching mark is within its bound, is left alone and unlisted.
// So are a run of another steps directory, a run naming no step and a terminal run.
// A run whose record gains a live waiter after the scan is left alone and unlisted.
// A root with no qualifying run never probes reed.
func TestRunner_StopOrphanedStepRuns_StopsOnlyRunsWhoseWaiterIsGone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	oldTie := StepTie{StepsDir: "/steps", TraceID: "trace-old"}
	otherTie := StepTie{StepsDir: "/steps", TraceID: "trace-other"}
	foreignTie := StepTie{StepsDir: "/other-steps", TraceID: "trace-old"}
	strands := []reedengine.StrandStatus{
		{GUID: "guid-gone", PaneID: "%1", Live: true},
		{GUID: "guid-unrecorded", PaneID: "%2", Live: true},
		{GUID: "guid-live-waiter", PaneID: "%3", Live: true},
		{GUID: "guid-foreign", PaneID: "%4", Live: true},
		{GUID: "guid-untied", PaneID: "%5", Live: true},
		{GUID: "guid-terminal", PaneID: "%6", Live: true},
		{GUID: "guid-attached", PaneID: "%7", Live: true},
	}
	fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: strands}}}
	hooked := &statusHookReed{fakeReed: fake}
	fx := newFixture(t, hooked, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())
	seed := func(id string, record RunState) string {
		t.Helper()
		runDir := filepath.Join(fx.RunRoot, id)
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatalf("mkdir run dir: %v", err)
		}
		record.RunID = id
		// A run with no output file reads finished, which a stop never turns into a stopped record.
		record.OutputFiles = []string{filepath.Join(fx.RunRoot, "never-written.md")}
		if err := saveRunState(runDir, record); err != nil {
			t.Fatalf("saveRunState: %v", err)
		}
		return runDir
	}

	report, err := fx.Runner.StopOrphanedStepRuns("/steps")
	if err != nil || !reflect.DeepEqual(report, StepStopReport{}) || slices.Contains(fake.CallLog, "Status") {
		t.Fatalf("StopOrphanedStepRuns() over an empty root = %+v, %v with reed calls %v; want an empty report, no error and no probe", report, err, fake.CallLog)
	}

	dirs := map[string]string{
		"gone":        seed("run-1", RunState{StrandGUID: "guid-gone", StrandName: "name-gone", PID: deadPID, Outcome: runOutcomeRunning, Step: &oldTie}),
		"unrecorded":  seed("run-2", RunState{StrandGUID: "guid-unrecorded", StrandName: "name-unrecorded", Outcome: runOutcomeRunning, Step: &otherTie}),
		"live-waiter": seed("run-3", RunState{StrandGUID: "guid-live-waiter", StrandName: "name-live-waiter", PID: os.Getpid(), Outcome: runOutcomeRunning, Step: &oldTie}),
		"foreign":     seed("run-4", RunState{StrandGUID: "guid-foreign", StrandName: "name-foreign", PID: -1, Outcome: runOutcomeRunning, Step: &foreignTie}),
		"untied":      seed("run-5", RunState{StrandGUID: "guid-untied", StrandName: "name-untied", PID: -1, Outcome: runOutcomeRunning}),
		"terminal":    seed("run-6", RunState{StrandGUID: "guid-terminal", StrandName: "name-terminal", PID: -1, Outcome: "died", Step: &oldTie}),
		"attached":    seed("run-7", RunState{StrandGUID: "guid-attached", StrandName: "name-attached", PID: -1, Outcome: runOutcomeRunning, Step: &oldTie}),
		// Its waiter is gone, but its relaunching mark is a second old, so the relaunch is still in flight.
		"relaunching": seed("run-8", RunState{
			StrandGUID: "guid-relaunching", StrandName: "name-relaunching", PID: deadPID, Outcome: runOutcomeRunning, Step: &oldTie,
			RelaunchingAt: fx.Runner.clock.Now().Add(-time.Second).UTC().Format(time.RFC3339),
		}),
	}
	// A process attaches to the run after the scan selected it as gone and before the stop.
	hooked.onStatus = func() {
		record, _, err := loadRunState(dirs["attached"])
		if err != nil {
			t.Errorf("loadRunState attached: %v", err)
			return
		}
		record.PID = os.Getpid()
		if err := saveRunState(dirs["attached"], record); err != nil {
			t.Errorf("saveRunState attached: %v", err)
		}
	}

	report, err = fx.Runner.StopOrphanedStepRuns("/steps")
	if err != nil {
		t.Fatalf("StopOrphanedStepRuns() error = %v", err)
	}
	if want := (StepStopReport{Stopped: []string{"name-gone", "name-unrecorded"}}); !reflect.DeepEqual(report, want) {
		t.Errorf("StopOrphanedStepRuns() report = %+v; want %+v", report, want)
	}
	if len(fake.RemoveStrandCalls) != 2 || fake.RemoveStrandCalls[0].GUID != "guid-gone" || fake.RemoveStrandCalls[1].GUID != "guid-unrecorded" {
		t.Errorf("RemoveStrand calls = %v; want the removals of guid-gone and guid-unrecorded", fake.RemoveStrandCalls)
	}
	for name, wantOutcome := range map[string]string{"gone": runOutcomeStopped, "unrecorded": runOutcomeStopped, "live-waiter": runOutcomeRunning, "foreign": runOutcomeRunning, "untied": runOutcomeRunning, "terminal": "died", "attached": runOutcomeRunning, "relaunching": runOutcomeRunning} {
		record, _, err := loadRunState(dirs[name])
		if err != nil {
			t.Fatalf("loadRunState %s: %v", name, err)
		}
		if record.Outcome != wantOutcome {
			t.Errorf("%s run outcome = %q; want %q", name, record.Outcome, wantOutcome)
		}
		if wantInterrupted := wantOutcome == runOutcomeStopped; record.Interrupted != wantInterrupted {
			t.Errorf("%s run interrupted = %v; want %v, since an orphaned step's stop is recorded as interrupted", name, record.Interrupted, wantInterrupted)
		}
	}
}

// TestStop_WaitThatSeesTheStoppedStrandGoEndsDied covers a Wait on a handle whose own Stop removed the strand:
// with the run's files missing, the strand's absence is the stop;
// the run ends died and records stopped, never the not-tracked mechanism failure;
// with the files present the finished work stays done.
func TestStop_WaitThatSeesTheStoppedStrandGoEndsDied(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		writeOutput bool
		want        Outcome
	}{
		{"OutputMissing", false, OutcomeDied},
		{"OutputPresent", true, OutcomeDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeReed{StatusQueue: []reedengine.StatusResult{
				{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}},
				{},
			}}
			fx := newFixture(t, fake, &fakeEngine{}, withConfig(fastConfig))
			runDir := t.TempDir()
			outputFile := filepath.Join(runDir, "out.md")
			clock := newFakeClock(time.Now())
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, KeepPane: true, Timeout: time.Minute},
				withRunDir(runDir),
				withRunState(RunState{StrandGUID: "strand-1", SessionID: "session-1", EventsPath: filepath.Join(runDir, "events.jsonl"), Outcome: runOutcomeRunning}),
				withRunClock(clock, clock.Now().Add(time.Minute)))

			if err := run.Stop(); err != nil {
				t.Fatalf("Stop() error = %v; want nil", err)
			}
			if tt.writeOutput {
				if err := os.WriteFile(outputFile, []byte("done"), 0o600); err != nil {
					t.Fatalf("write output file: %v", err)
				}
			}
			result, err := run.Wait()
			if err != nil {
				t.Fatalf("Wait() error = %v; want nil", err)
			}
			if result.Outcome != tt.want {
				t.Errorf("Wait() outcome = %q; want %q", result.Outcome, tt.want)
			}
			if len(fake.RemoveStrandCalls) != 1 {
				t.Errorf("RemoveStrand calls = %v; want only the stop's one removal", fake.RemoveStrandCalls)
			}
			if tt.want != OutcomeDied {
				return
			}
			record, _, err := loadRunState(runDir)
			if err != nil {
				t.Fatalf("loadRunState: %v", err)
			}
			if record.Outcome != runOutcomeStopped {
				t.Errorf("recorded outcome = %q; want %q", record.Outcome, runOutcomeStopped)
			}
		})
	}
}

// TestStop_MarkedHandleFinalizesStoppedUnlessDone covers a Wait that sees the strand go after Stop.
func TestStop_MarkedHandleFinalizesStoppedUnlessDone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		classified  Outcome
		wantOutcome string
	}{
		{"died_is_recorded_stopped", OutcomeDied, runOutcomeStopped},
		{"timeout_is_recorded_stopped", OutcomeTimeout, runOutcomeStopped},
		{"done_through_the_file_contract_wins", OutcomeDone, string(OutcomeDone)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeReed{StatusQueue: []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}}}
			fx := newFixture(t, fake, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())
			outputFile := filepath.Join(fx.RunRoot, "out.md")
			runDir := seedAttachRun(t, fx.RunRoot, "run-1", seedAttachRunOpts{
				strandGUID: "strand-1", outputFiles: []string{outputFile}, outcome: runOutcomeRunning, includeOutcome: true,
			})
			record, _, err := loadRunState(runDir)
			if err != nil {
				t.Fatalf("loadRunState: %v", err)
			}
			run := fx.newRun(Spec{OutputFiles: []string{outputFile}, KeepPane: true}, withRunDir(runDir), withRunState(record))

			if err := run.Stop(); err != nil {
				t.Fatalf("Stop() error = %v; want nil", err)
			}
			result, err := run.finalize(tt.classified)
			if err != nil {
				t.Fatalf("finalize() error = %v; want nil", err)
			}

			if result.Outcome != tt.classified {
				t.Errorf("Result.Outcome = %q; want the classified %q", result.Outcome, tt.classified)
			}
			final, _, err := loadRunState(runDir)
			if err != nil {
				t.Fatalf("loadRunState: %v", err)
			}
			if final.Outcome != tt.wantOutcome {
				t.Errorf("recorded outcome = %q; want %q", final.Outcome, tt.wantOutcome)
			}
		})
	}
}

// TestRun_RecordWritesKeepFieldsAnotherProcessWrote pins that a waiter's own field write keeps the rest of run.json.
// Another process first records an interrupted stop, a set-aside and a usage-limit wait over the copy the writer holds.
func TestRun_RecordWritesKeepFieldsAnotherProcessWrote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		write func(t *testing.T, fx *fixture, run *Run)
		// written reports whether the record holds the writer's own field.
		written     func(rs RunState) bool
		wantOutcome string
	}{
		{
			name:        "MarkStarted",
			write:       func(_ *testing.T, _ *fixture, run *Run) { run.markStarted() },
			written:     func(rs RunState) bool { return rs.Started },
			wantOutcome: runOutcomeStopped,
		},
		{
			name: "APIContinued",
			write: func(t *testing.T, _ *fixture, run *Run) {
				if !run.setAPIContinued(true) {
					t.Fatal("setAPIContinued(true) = false; want the record to take it")
				}
			},
			written:     func(rs RunState) bool { return rs.APIContinued },
			wantOutcome: runOutcomeStopped,
		},
		{
			name: "OperatorHoldReminded",
			write: func(t *testing.T, _ *fixture, run *Run) {
				if !run.setOperatorHoldReminded(true) {
					t.Fatal("setOperatorHoldReminded(true) = false; want the record to take it")
				}
			},
			written:     func(rs RunState) bool { return rs.OperatorHoldReminded },
			wantOutcome: runOutcomeStopped,
		},
		{
			name:        "HoldNotice",
			write:       func(_ *testing.T, _ *fixture, run *Run) { run.notifyHeld(&heldTurnEnd{message: "held", offset: 40}) },
			written:     func(rs RunState) bool { return rs.NotifiedOffset == 40 },
			wantOutcome: runOutcomeStopped,
		},
		{
			name: "DialogNotice",
			write: func(t *testing.T, _ *fixture, run *Run) {
				if err := run.persistDialogNotifiedOffset(30); err != nil {
					t.Fatalf("persistDialogNotifiedOffset(30) error = %v", err)
				}
			},
			written:     func(rs RunState) bool { return rs.DialogNotifiedOffset == 30 },
			wantOutcome: runOutcomeStopped,
		},
		{
			name: "EditLoopNotice",
			write: func(t *testing.T, _ *fixture, run *Run) {
				if err := run.persistEditLoopNotifiedOffset(20); err != nil {
					t.Fatalf("persistEditLoopNotifiedOffset(20) error = %v", err)
				}
			},
			written:     func(rs RunState) bool { return rs.EditLoopNotifiedOffset == 20 },
			wantOutcome: runOutcomeStopped,
		},
		{
			name: "Finalize",
			write: func(t *testing.T, _ *fixture, run *Run) {
				if _, err := run.finalize(OutcomeDied); err != nil {
					t.Fatalf("finalize(died) error = %v", err)
				}
			},
			written:     func(rs RunState) bool { return rs.Outcome == string(OutcomeDied) },
			wantOutcome: string(OutcomeDied),
		},
		{
			name: "AttachPID",
			write: func(t *testing.T, fx *fixture, run *Run) {
				if _, err := fx.Runner.reconstruct(attachCandidate{runDir: run.runDir, state: run.state}, Spec{}, GateSpec{}); err != nil {
					t.Fatalf("reconstruct() error = %v", err)
				}
			},
			written:     func(rs RunState) bool { return rs.PID == os.Getpid() },
			wantOutcome: runOutcomeStopped,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fx := newFixture(t, &fakeReed{}, &fakeEngine{}, withConfig(fastConfig))
			fx.Runner.notifier = func(string) error { return nil }
			run := fx.newRun(Spec{KeepPane: true},
				withRunState(RunState{RunID: "run-1", StrandGUID: "strand-1", SessionID: "session-1", Outcome: runOutcomeRunning}))
			if err := saveRunState(run.runDir, run.state); err != nil {
				t.Fatalf("save the run record: %v", err)
			}
			start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
			wait := UsageLimitWait{Start: start, End: start.Add(time.Hour), Offset: 25}
			err := updateRunState(run.runDir, func(rs RunState, _ bool) (RunState, error) {
				rs.Outcome, rs.Interrupted, rs.NoResume = runOutcomeStopped, true, true
				rs.UsageLimitWaits = append(rs.UsageLimitWaits, wait)
				return rs, nil
			})
			if err != nil {
				t.Fatalf("write the other process's fields: %v", err)
			}

			tt.write(t, fx, run)

			record, found, err := loadRunState(run.runDir)
			if err != nil || !found {
				t.Fatalf("read the run record: found %v, error %v", found, err)
			}
			if !tt.written(record) {
				t.Errorf("record = %+v; want the writer's own field written", record)
			}
			if record.Outcome != tt.wantOutcome || !record.Interrupted || !record.NoResume {
				t.Errorf("record outcome = %q, Interrupted = %v, NoResume = %v; want %q, true, true",
					record.Outcome, record.Interrupted, record.NoResume, tt.wantOutcome)
			}
			if len(record.UsageLimitWaits) != 1 || !record.UsageLimitWaits[0].Start.Equal(start) || record.UsageLimitWaits[0].Offset != wait.Offset {
				t.Errorf("recorded waits = %+v; want the other process's one wait from %v at offset %d", record.UsageLimitWaits, start, wait.Offset)
			}
		})
	}
}
