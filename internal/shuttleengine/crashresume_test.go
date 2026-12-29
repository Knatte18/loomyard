// crashresume_test.go covers the resume of an interrupted run's session by a later start of its role.
// It also covers the set-aside of interrupted runs that a deliberate restart makes.

package shuttleengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// interruptedSession is the session id of a seeded earlier run.
const interruptedSession = "11111111-2222-3333-4444-555555555555"

func TestStart_ResumesAnInterruptedRunsSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	died := RunState{Outcome: string(OutcomeDied), SessionID: interruptedSession}
	const loadTurn = "PROMPT:skill load\n"
	const newIDTurn = "END@2026-11-23T08:10:00Z|66666666-7777-8888-9999-000000000000\n"
	tests := []struct {
		name        string
		predecessor RunState
		// otherOutputs makes the earlier run declare another output file than the start.
		otherOutputs bool
		// plainEngine starts on an engine without the SessionResumer capability.
		plainEngine bool
		checkErr    error
		// checkWarning is the resume check's warning.
		checkWarning string
		wantResumed  bool
		// carried seeds the earlier run's carried operator instructions.
		carried []string
		// events follow the earlier run's load turn, on an engine that reads session signals; empty for none.
		events string
		// loaded is the skills the earlier run's launch spec names.
		loaded []string
		// wantSession is the session a resuming start resumes, the recorded one when empty.
		wantSession string
		// heldSession is a session a live process holds.
		heldSession string
	}{
		{name: "a run that died is resumed", predecessor: died, wantResumed: true},
		{name: "a check that cannot rule out a holder still resumes", predecessor: died, checkWarning: "registry unreadable", wantResumed: true},
		{name: "a resumed run names the skills its session loaded", predecessor: died, wantResumed: true, loaded: []string{"own:rules"}},
		{name: "a session the provider gave a new id is resumed under it", predecessor: died, wantResumed: true, events: newIDTurn, wantSession: "66666666-7777-8888-9999-000000000000"},
		{name: "an id only a session start names is not resumed", predecessor: died, wantResumed: true, events: "SESSION@2026-11-23T08:10:00Z|66666666-7777-8888-9999-000000000000\n"},
		{name: "a process holding the run's newer id starts fresh", predecessor: died, events: "SESSION@2026-11-23T08:10:00Z|66666666-7777-8888-9999-000000000000\n", heldSession: "66666666-7777-8888-9999-000000000000"},
		{
			name:        "an id from before the latest launch is not resumed",
			predecessor: RunState{Outcome: string(OutcomeDied), SessionID: interruptedSession, LaunchOffset: int64(len(loadTurn + newIDTurn))},
			wantResumed: true, events: newIDTurn,
		},
		{name: "a resumed run keeps its carried instructions out of the prompt and tells no one", predecessor: died, wantResumed: true, carried: []string{"keep the branch"}},
		{name: "a run that itself resumed the session is resumed", predecessor: RunState{Outcome: string(OutcomeDied), SessionID: interruptedSession, SessionStartedAt: "2026-11-22T20:00:00Z"}, wantResumed: true},
		{name: "a run whose stop was recorded as interrupted is resumed", predecessor: RunState{Outcome: runOutcomeStopped, Interrupted: true, SessionID: interruptedSession}, wantResumed: true},
		{name: "a run reading running with its waiter gone is resumed", predecessor: RunState{Outcome: runOutcomeRunning, PID: deadPID, SessionID: interruptedSession}, wantResumed: true},
		{name: "a run stopped on purpose starts fresh", predecessor: RunState{Outcome: runOutcomeStopped, SessionID: interruptedSession}},
		{name: "a run that timed out starts fresh", predecessor: RunState{Outcome: string(OutcomeTimeout), SessionID: interruptedSession}},
		{name: "a run with a live waiter starts fresh", predecessor: RunState{Outcome: runOutcomeRunning, PID: os.Getpid(), SessionID: interruptedSession}},
		{name: "a run set aside starts fresh", predecessor: RunState{Outcome: string(OutcomeDied), SessionID: interruptedSession, NoResume: true}},
		{name: "a run with no session starts fresh", predecessor: RunState{Outcome: string(OutcomeDied)}},
		{name: "a run of other output files starts fresh and is not set aside", predecessor: died, otherOutputs: true},
		{name: "a session the resume check refuses starts fresh", predecessor: died, checkErr: fmt.Errorf("%w: none under the project", ErrNoTranscript)},
		{name: "an engine that cannot resume a session starts fresh", predecessor: died, plainEngine: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1", Name: "hub:task:darn"}}
			fake := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-new"}}
			readyStart(reed, fake)
			resumer := &resumeFakeEngine{fakeEngine: fake, Err: tt.checkErr, Warning: tt.checkWarning}
			var engine Engine = resumer
			if tt.plainEngine {
				engine = fake
			}
			if tt.events != "" {
				engine = &resumeSignalsEngine{resumer}
			}
			if tt.heldSession != "" {
				engine = &heldSessionEngine{resumeSignalsEngine: &resumeSignalsEngine{resumer}, held: tt.heldSession}
			}
			fx := newFixture(t, reed, engine, withConfig(fastConfig))
			var notices []string
			fx.Runner.SetNotifier(func(line string) error {
				notices = append(notices, line)
				return nil
			})
			var ends []SessionEnd
			fx.Runner.SetSessionEnd(func(end SessionEnd) { ends = append(ends, end) })
			outputFile := filepath.Join(t.TempDir(), "out.md")
			predecessor := tt.predecessor
			predecessor.CarriedInstructions = tt.carried
			predecessor.RunID, predecessor.RoleKey = "run-old", "darn"
			predecessor.CreatedAt = time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC).Format(time.RFC3339)
			predecessor.OutputFiles = []string{outputFile}
			if tt.otherOutputs {
				predecessor.OutputFiles = []string{filepath.Join(t.TempDir(), "other.md")}
			}
			seedPredecessor(t, fx, predecessor, loadTurn+tt.events)
			if err := saveLaunchSpec(filepath.Join(fx.RunRoot, "run-old"), Spec{Skills: tt.loaded}); err != nil {
				t.Fatal(err)
			}

			run, err := fx.Runner.Start(Spec{Prompt: "do the task", OutputFiles: []string{outputFile}, Role: "darn"})
			if err != nil {
				t.Fatalf("Start() error = %v; want nil", err)
			}

			wantSession, wantPrompt, wantSkip := "", "do the task", false
			if tt.wantResumed {
				wantSession, wantPrompt, wantSkip = interruptedSession, interruptedResumePreamble+"do the task", true
			}
			if tt.wantSession != "" {
				wantSession = tt.wantSession
			}
			if len(fake.PrepareCalls) != 1 {
				t.Fatalf("Prepare calls = %d; want 1", len(fake.PrepareCalls))
			}
			if got := fake.PrepareCalls[0].Spec; got.ResumeSessionID != wantSession || got.Prompt != wantPrompt || got.SkipSkillLoadTurn != wantSkip {
				t.Errorf("prepared ResumeSessionID, Prompt, SkipSkillLoadTurn = %q, %q, %v; want %q, %q, %v",
					got.ResumeSessionID, got.Prompt, got.SkipSkillLoadTurn, wantSession, wantPrompt, wantSkip)
			}
			wantResumeRunDir := ""
			if tt.wantResumed {
				wantResumeRunDir = filepath.Join(fx.RunRoot, "run-old")
			}
			if got := fake.PrepareCalls[0].Spec.ResumeRunDir; got != wantResumeRunDir {
				t.Errorf("prepared ResumeRunDir = %q; want %q", got, wantResumeRunDir)
			}
			record, _, err := loadRunState(filepath.Join(fx.RunRoot, "run-old"))
			if err != nil {
				t.Fatal(err)
			}
			if wantSetAside := !tt.otherOutputs; record.NoResume != wantSetAside {
				t.Errorf("earlier run NoResume = %v; want %v", record.NoResume, wantSetAside)
			}
			started, _, err := loadRunState(run.RunDir())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := run.finalize(OutcomeDied); err != nil {
				t.Fatalf("finalize(died) error = %v; want nil", err)
			}
			wantStart := started.CreatedAt
			if tt.wantResumed {
				wantStart = "2026-11-23T08:00:00Z"
				if tt.predecessor.SessionStartedAt != "" {
					wantStart = tt.predecessor.SessionStartedAt
				}
			}
			if len(ends) != 1 || ends[0].StartedAt.Format(time.RFC3339) != wantStart {
				t.Errorf("session ends = %+v; want one, started %s", ends, wantStart)
			}
			if !tt.wantResumed {
				return
			}
			if got := run.ResumeWarning(); got != tt.checkWarning {
				t.Errorf("ResumeWarning() = %q; want %q", got, tt.checkWarning)
			}
			if got := fake.PrepareCalls[0].Spec.Skills; !slices.Equal(got, tt.loaded) {
				t.Errorf("prepared Skills = %q; want %q", got, tt.loaded)
			}
			if !slices.Equal(started.CarriedInstructions, tt.carried) {
				t.Errorf("new record CarriedInstructions = %q; want %q", started.CarriedInstructions, tt.carried)
			}
			if len(notices) != 0 {
				t.Errorf("notices = %q; want none for a resumed start", notices)
			}
		})
	}
}

func TestStart_FailedResumeRetriesAsAFreshSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	live := reedengine.StatusResult{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: true}}}
	dead := reedengine.StatusResult{Strands: []reedengine.StrandStatus{{GUID: "strand-1", PaneID: "%1", Live: false}}}
	reed := &fakeReed{StatusQueue: []reedengine.StatusResult{live, dead, live}, CaptureQueue: []string{"$ claude ...", "❯ "}}
	fake := &fakeEngine{StartupScript: []StartupState{StartupPending, StartupReady}}
	seedStartupFakes(reed, fake)
	cfg := fastConfig
	cfg.StartRetries = 1
	clock := &awaitClock{fakeClock: newFakeClock(time.Now())}
	fx := newFixture(t, reed, &resumeFakeEngine{fakeEngine: fake}, withConfig(cfg), withClock(clock))
	outputFile := filepath.Join(t.TempDir(), "out.md")
	seedPredecessor(t, fx, RunState{
		RunID: "run-old", RoleKey: "darn", Outcome: string(OutcomeDied), SessionID: interruptedSession,
		CreatedAt:   time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC).Format(time.RFC3339),
		OutputFiles: []string{outputFile},
	}, "PROMPT:skill load\n")

	run, err := fx.Runner.Start(Spec{Prompt: "do the task", OutputFiles: []string{outputFile}, Role: "darn"})

	if err != nil || run == nil {
		t.Fatalf("Start() = %v, %v; want the ready run", run, err)
	}
	if len(fake.PrepareCalls) != 2 {
		t.Fatalf("Prepare calls = %d; want 2, the resumed attempt that died and the retry", len(fake.PrepareCalls))
	}
	if got := fake.PrepareCalls[0].Spec; got.ResumeSessionID != interruptedSession || got.Prompt != interruptedResumePreamble+"do the task" {
		t.Errorf("first attempt ResumeSessionID, Prompt = %q, %q; want the resume of %q", got.ResumeSessionID, got.Prompt, interruptedSession)
	}
	if got := fake.PrepareCalls[1].Spec; got.ResumeSessionID != "" || got.Prompt != "do the task" || got.SkipSkillLoadTurn {
		t.Errorf("retry ResumeSessionID, Prompt, SkipSkillLoadTurn = %q, %q, %v; want a fresh session with the prompt as given",
			got.ResumeSessionID, got.Prompt, got.SkipSkillLoadTurn)
	}
	for _, runDir := range runDirsUnder(t, fx.RunRoot) {
		record, _, err := loadRunState(runDir)
		if err != nil {
			t.Fatal(err)
		}
		wantSetAside := runDir != run.RunDir()
		if record.NoResume != wantSetAside {
			t.Errorf("run %s NoResume = %v; want %v", record.RunID, record.NoResume, wantSetAside)
		}
	}
}

func TestRunner_RetireInterruptedRuns_SetsAsideOnlyResumableRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	fx := newFixture(t, &fakeReed{}, &fakeEngine{}, withConfig(fastConfig), withSeparateRunDir())

	if retired, err := fx.Runner.RetireInterruptedRuns(); retired != 0 || err != nil {
		t.Fatalf("RetireInterruptedRuns() over a missing root = %d, %v; want 0, nil", retired, err)
	}

	runs := map[string]struct {
		record      RunState
		wantRetired bool
	}{
		"died":        {RunState{Outcome: string(OutcomeDied), SessionID: interruptedSession}, true},
		"interrupted": {RunState{Outcome: runOutcomeStopped, Interrupted: true, SessionID: interruptedSession}, true},
		"waiterless":  {RunState{Outcome: runOutcomeRunning, PID: deadPID, SessionID: interruptedSession}, true},
		"live":        {RunState{Outcome: runOutcomeRunning, PID: os.Getpid(), SessionID: interruptedSession}, false},
		"stopped":     {RunState{Outcome: runOutcomeStopped, SessionID: interruptedSession}, false},
		"timed-out":   {RunState{Outcome: string(OutcomeTimeout), SessionID: interruptedSession}, false},
		"unwritable":  {RunState{Outcome: string(OutcomeDied), SessionID: interruptedSession}, false},
	}
	for id, run := range runs {
		runDir := filepath.Join(fx.RunRoot, id)
		if err := os.MkdirAll(runDir, 0o755); err != nil {
			t.Fatal(err)
		}
		run.record.RunID = id
		if err := saveRunState(runDir, run.record); err != nil {
			t.Fatal(err)
		}
	}
	unwritableDir := filepath.Join(fx.RunRoot, "unwritable")
	permkit.Chmod(t, unwritableDir, 0o555)

	retired, err := fx.Runner.RetireInterruptedRuns()
	if retired != 3 {
		t.Errorf("RetireInterruptedRuns() retired = %d; want 3", retired)
	}
	if err == nil || !strings.Contains(err.Error(), unwritableDir) {
		t.Errorf("RetireInterruptedRuns() error = %v; want one naming %s", err, unwritableDir)
	}
	for id, run := range runs {
		record, _, err := loadRunState(filepath.Join(fx.RunRoot, id))
		if err != nil {
			t.Fatal(err)
		}
		if record.NoResume != run.wantRetired {
			t.Errorf("%s run NoResume = %v; want %v", id, record.NoResume, run.wantRetired)
		}
	}
}
