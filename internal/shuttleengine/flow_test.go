// flow_test.go drives the Runner and Run through their exported calls, one broad flow per shape of use:
// a session, a gated run, a usage limit and a startup.

package shuttleengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// eventsSeeder returns a Prepare hook that creates the run's events file when missing and keeps its path in into.
// A relaunch prepares again over the same run directory, so an existing file stays as it is.
func eventsSeeder(t *testing.T, into *string) func(runDir string) {
	return func(runDir string) {
		*into = filepath.Join(runDir, eventsFileName)
		f, err := os.OpenFile(*into, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Errorf("create the events file: %v", err)
			return
		}
		if err := f.Close(); err != nil {
			t.Errorf("close the events file: %v", err)
		}
	}
}

func TestSessionFlow_StartSendWaitReadStop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("StartSendWaitReadStop", func(t *testing.T) {
		t.Parallel()
		reed := &fakeReed{
			AddStrandResult: reedengine.Strand{GUID: "strand-1"},
			StatusQueue:     liveStrandStatus(true),
			CaptureQueue:    []string{"❯ "},
		}
		var events string
		engine := &sessionFakeEngine{
			waitingEngine: waitingEngine{fakeEngine: fakeEngine{
				PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"},
				PrepareHook:   eventsSeeder(t, &events),
				StartupScript: []StartupState{StartupReady},
			}},
			liveness: LivenessAlive,
		}
		fx := newFixture(t, reed, engine, withConfig(fastConfig))
		output := filepath.Join(t.TempDir(), "out.md")

		run, err := fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{output}, Timeout: time.Hour, KeepPane: true})
		if err != nil {
			t.Fatalf("Start() error: %v", err)
		}
		if err := run.Send("next turn"); err != nil {
			t.Fatalf("Send() error: %v", err)
		}
		writeOutputFile(t, output)
		appendEventsLine(t, events, "START\nSTOP:done")
		result, err := run.Wait()
		if err != nil || result.Outcome != OutcomeDone {
			t.Fatalf("Wait() = outcome %q, error %v; want done", result.Outcome, err)
		}
		if result.ForkAudit != nil || len(engine.AuditForksCalls) != 0 {
			t.Errorf("ForkAudit = %+v, audit calls %v; want none for a run with no fork authorization", result.ForkAudit, engine.AuditForksCalls)
		}
		recorded, err := os.ReadFile(filepath.Join(run.RunDir(), sentTextsFileName))
		if err != nil || string(recorded) != "\"next turn\"\n" {
			t.Errorf("sent-texts file = %q, error %v; want the sent turn", recorded, err)
		}
		state, err := run.SessionState()
		if err != nil || state.StrandGUID != "strand-1" || state.SessionID != "session-1" || state.State.Name != SessionIdleDone {
			t.Errorf("SessionState() = %+v, error %v; want strand-1's session-1 idle and done", state, err)
		}
		if err := run.Stop(); err != nil {
			t.Fatalf("Stop() error: %v", err)
		}
		record, found, err := loadRunState(run.RunDir())
		if err != nil || !found || record.Outcome != string(OutcomeDone) {
			t.Errorf("record outcome after Stop() = %q, found %v, error %v; want done kept", record.Outcome, found, err)
		}
		if len(reed.AddStrandCalls) != 1 || len(reed.PasteSubmitCalls) != 1 || reed.PasteSubmitCalls[0].Text != "next turn" {
			t.Errorf("AddStrand calls = %d, sent = %+v; want one strand and the one sent turn", len(reed.AddStrandCalls), reed.PasteSubmitCalls)
		}
		if len(reed.RemoveStrandCalls) != 1 || reed.RemoveStrandCalls[0].GUID != "strand-1" {
			t.Errorf("RemoveStrand calls = %+v; want strand-1 removed by Stop", reed.RemoveStrandCalls)
		}
	})

	forks := []struct {
		name string
		// unauditable makes the engine meet the forks requirement with no fork audit.
		unauditable bool
		auditErr    error
		// wantErr is a text Wait's error holds; empty wants the audit attached.
		wantErr string
		// events is what the run's events name before its turn end.
		events []string
		// earlier is the ids the run's record kept from before a resuming relaunch.
		earlier []string
		// wantIDs is the ids the audit is asked to read, the launched one alone when nil.
		wantIDs []string
	}{
		{name: "ForkRunAttachesTheAudit"},
		{name: "ForkAuditLeavesOutANewestIDThatShowsNoTurn", events: []string{"END|session-2", "SESSION|session-3"}, wantIDs: []string{"session-1", "session-2"}},
		{name: "ForkAuditKeepsARecordedEarlierIDThatOnlyASessionStartNames", earlier: []string{"session-0"}, events: []string{"SESSION|session-0"}, wantIDs: []string{"session-1", "session-0"}},
		{name: "ForkRunWhoseAuditFailsKeepsItsOutcome", auditErr: errors.New("transcript gone"), wantErr: "audit forks for session"},
		{name: "ForkRunOnAnEngineWithNoAuditFails", unauditable: true, wantErr: `engine "fake" cannot audit the forks its ForkSubagents record authorizes`},
	}
	for _, tt := range forks {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)}
			var events string
			inner := &fakeEngine{
				PrepareLaunch:    Launch{Cmd: "cmd", SessionID: "session-1"},
				PrepareHook:      eventsSeeder(t, &events),
				StartupScript:    []StartupState{StartupReady},
				AuditForksResult: ForkAudit{SpawnCalls: 1},
				AuditForksErr:    tt.auditErr,
			}
			var engine Engine = signalingAuditEngine{supportingEngine{fakeEngine: inner, supported: []Requirement{RequirementForks}}}
			if tt.unauditable {
				engine = auditlessForkEngine{bareEngine{inner}}
			}
			// A pane directory apart from the anchor, so the audit shows which of the two it reads.
			paneDir := t.TempDir()
			fx := newFixture(t, reed, engine, withConfig(fastConfig), withDetachedPane(paneDir))
			output := filepath.Join(t.TempDir(), "out.md")

			run, err := fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{output}, Timeout: time.Hour, ForkSubagents: true})
			if err != nil {
				t.Fatalf("Start() error: %v", err)
			}
			writeOutputFile(t, output)
			run.state.EarlierSessionIDs = tt.earlier
			for _, line := range append(tt.events, "STOP:done") {
				appendEventsLine(t, events, line)
			}
			result, err := run.Wait()
			if result.Outcome != OutcomeDone {
				t.Fatalf("Wait() outcome = %q, error %v; want done", result.Outcome, err)
			}
			if tt.wantErr == "" {
				if err != nil || result.ForkAudit == nil || result.ForkAudit.SpawnCalls != 1 {
					t.Errorf("Wait() = audit %+v, error %v; want the engine's fork audit", result.ForkAudit, err)
				}
				wantIDs := tt.wantIDs
				if wantIDs == nil {
					wantIDs = []string{"session-1"}
				}
				if calls := inner.AuditForksCalls; len(calls) != 1 || !slices.Equal(calls[0].SessionIDs, wantIDs) || calls[0].Workdir != paneDir {
					t.Errorf("AuditForks calls = %+v; want one for %v in %q", calls, wantIDs, paneDir)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || result.ForkAudit != nil {
				t.Errorf("Wait() = audit %+v, error %v; want no audit and an error holding %q", result.ForkAudit, err, tt.wantErr)
			}
			if result.StrandGUID != "strand-1" || result.SessionID != "session-1" || result.RunDir != run.RunDir() {
				t.Errorf("identity = %q, %q, %q; want the run's", result.StrandGUID, result.SessionID, result.RunDir)
			}
			if _, statErr := os.Stat(run.RunDir()); statErr != nil || len(reed.RemoveStrandCalls) != 0 {
				t.Errorf("run dir stat = %v, RemoveStrand calls %+v; want the run left in place", statErr, reed.RemoveStrandCalls)
			}
		})
	}
}

// signalingAuditEngine is a supportingEngine that reads session signals the way readEngine does.
type signalingAuditEngine struct{ supportingEngine }

func (signalingAuditEngine) ParseSessionSignals(data []byte) ([]SessionSignal, int) {
	return (&readEngine{}).ParseSessionSignals(data)
}

func TestGatedRunFlow_RepromptPassAndAttach(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)}
	var events, findingsPath string
	seed := eventsSeeder(t, &events)
	reprompt := func(path string) string { return "custom line: open " + path }
	engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}, StartupScript: []StartupState{StartupReady}}
	engine.PrepareHook = func(runDir string) {
		seed(runDir)
		findingsPath = filepath.Join(runDir, gateFindingsFileName)
	}
	clock := &multiStepClock{fakeClock: newFakeClock(time.Now()), steps: []func(){
		func() { appendEventsLine(t, events, "STOP:turn2") },
	}}
	fx := newFixture(t, reed, engine, withConfig(gateConfig), withClock(clock), withSeparateRunDir())
	gateCalls := 0
	gate := GateSpec{{Name: "check", Attempts: 3, Reprompt: reprompt, Gate: func() (GateResult, error) {
		gateCalls++
		if gateCalls == 1 {
			return GateResult{Findings: "fix it"}, nil
		}
		if findings, err := os.ReadFile(findingsPath); err != nil || string(findings) != "fix it" {
			t.Errorf("findings file = %q, error %v; want the failed attempt's findings", findings, err)
		}
		return GateResult{Passed: true}, nil
	}}}
	output := filepath.Join(t.TempDir(), "out.md")

	run, err := fx.Runner.StartGated(Spec{Prompt: "x", OutputFiles: []string{output}, Timeout: time.Hour}, gate)
	if err != nil {
		t.Fatalf("StartGated() error: %v", err)
	}
	if done := reed.AddStrandCalls[0].DoneWhen; len(done) != 0 {
		t.Errorf("gated AddStrand DoneWhen = %v; want none, since output files do not mean the gate passed", done)
	}
	writeOutputFile(t, output)
	appendEventsLine(t, events, "STOP:turn1")
	result, err := run.Wait()
	if err != nil || result.Outcome != OutcomeDone || result.Gate == nil {
		t.Fatalf("Wait() = outcome %q, gate %+v, error %v; want done with a gate outcome", result.Outcome, result.Gate, err)
	}
	if len(reed.PasteSubmitCalls) != 1 || reed.PasteSubmitCalls[0].Text != reprompt(findingsPath) {
		t.Errorf("sent = %+v; want the entry's own re-prompt once, naming %q", reed.PasteSubmitCalls, findingsPath)
	}
	entry := result.Gate.Entries[0]
	if !result.Gate.Passed || result.Gate.Attempts != 1 || entry.State != GateEntryPassed || entry.Attempts != 1 || result.Gate.EndedEarly != "" {
		t.Errorf("gate outcome = %+v; want passed after one re-prompt, not ended early", result.Gate)
	}

	seedPresentReedState(t, fx.DotLym)
	reed.StatusQueue = []reedengine.StatusResult{{Strands: []reedengine.StrandStatus{
		{GUID: "strand-2", PaneID: "%2", Live: true},
		{GUID: "strand-3", PaneID: "%3", Live: true},
	}}}

	finished := filepath.Join(fx.RunRoot, "finished.md")
	finishedDir := seedAttachRun(t, fx.RunRoot, "run-finished", seedAttachRunOpts{
		strandGUID: "strand-2", sessionID: "session-2",
		outputFiles: []string{finished}, outcome: runOutcomeRunning, includeOutcome: true,
	})
	writeOutputFile(t, finished)
	if err := os.WriteFile(filepath.Join(finishedDir, eventsFileName), []byte("STOP:done\n"), 0o644); err != nil {
		t.Fatalf("seed events: %v", err)
	}
	attachCalls := 0
	passing := GateSpec{{Gate: func() (GateResult, error) {
		attachCalls++
		return GateResult{Passed: true}, nil
	}, Attempts: 3}}
	unrecorded := Spec{OutputFiles: []string{filepath.Join(fx.RunRoot, "unrecorded.md")}, Timeout: time.Minute}
	calls := len(reed.CallLog)
	if result, found, err := fx.Runner.AttachGated(unrecorded, passing); err != nil || found || !isZeroResult(result) || len(reed.CallLog) != calls {
		t.Errorf("AttachGated(unrecorded) = %+v, found %v, error %v; want no candidate and no reed call", result, found, err)
	}
	attached, found, err := fx.Runner.AttachGated(Spec{OutputFiles: []string{finished}, Timeout: time.Minute}, passing)
	if err != nil || !found || attached.Outcome != OutcomeDone || attached.Gate == nil || !attached.Gate.Passed || attachCalls != 1 {
		t.Errorf("AttachGated(finished) = %+v, found %v, error %v, %d gate calls; want done, gate passed once",
			attached, found, err, attachCalls)
	}

	missing := filepath.Join(fx.RunRoot, "missing.md")
	seedAttachRun(t, fx.RunRoot, "run-timed-out", seedAttachRunOpts{
		strandGUID: "strand-3", sessionID: "session-3",
		outputFiles: []string{missing}, outcome: string(OutcomeTimeout), includeOutcome: true,
	})
	before := len(reed.RemoveStrandCalls)
	_, found, err = fx.Runner.AttachGated(Spec{OutputFiles: []string{missing}, Timeout: time.Minute}, passing)
	if err != nil || found {
		t.Errorf("AttachGated(ended) = found %v, error %v; want nothing to attach to", found, err)
	}
	if removed := reed.RemoveStrandCalls[before:]; len(removed) != 1 || removed[0].GUID != "strand-3" {
		t.Errorf("RemoveStrand calls = %+v; want strand-3 removed for the respawn", removed)
	}
}

func TestUsageLimitFlow_HoldSwitchOrDeclineThenSend(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// switches has the account switch move the worktree; otherwise it moves nothing.
		switches bool
	}{
		{name: "ASwitchRelaunchesTheSessionInTheRun", switches: true},
		{name: "ASwitchThatMovesNothingWaitsTheLimitOut"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var events string
			output := filepath.Join(t.TempDir(), "out.md")
			finish := func() {
				writeOutputFile(t, output)
				appendEventsLine(t, events, "START\nSTOP:done")
			}
			clock := &skipClock{fakeClock: newFakeClock(time.Now()), skip: time.Minute}
			clock.skipUntil = clock.Now().Add(10 * time.Minute)

			var engine Engine
			var reed ReedOps
			var calls *fakeReed
			var typed func() []string
			limited := "START\nSTOP:limit"
			if tt.switches {
				switcher := newSwitchFakeEngine(Launch{Cmd: "cmd", SessionID: "session-1"})
				switcher.originalLaunches = 1
				switcher.PrepareHook = eventsSeeder(t, &events)
				skills := &skillReed{fakeReed: &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}, Screen: "❯ "}
				relaunching := newRelaunchReed(skills)
				relaunching.onRelaunch = finish
				engine, reed, calls = switcher, relaunching, skills.fakeReed
				typed = func() []string { return typedTexts(skills) }
			} else {
				waiting := newLimitWaitEngine(func() time.Time { return clock.Now().Add(5 * time.Minute) })
				waiting.PrepareLaunch = Launch{Cmd: "cmd", SessionID: "session-1"}
				waiting.PrepareHook = eventsSeeder(t, &events)
				echo := &echoReed{
					fakeReed: &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}, StatusQueue: liveStrandStatus(true)},
					pane:     "❯ ",
				}
				reacting := &reactingReed{echoReed: echo, react: finish}
				engine, reed, calls = waiting, reacting, echo.fakeReed
				typed = func() []string { return echo.typed }
				limited = "START\n" + usageLimitLine
			}
			fx := newFixture(t, reed, engine, withConfig(fastConfig), withClock(clock))

			run, err := fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{output}, Timeout: time.Hour, KeepPane: true})
			if err != nil {
				t.Fatalf("Start() error: %v", err)
			}
			appendEventsLine(t, events, limited)
			result, err := run.Wait()
			if err != nil || result.Outcome != OutcomeDone {
				t.Fatalf("Wait() = outcome %q, error %v; want done", result.Outcome, err)
			}
			record, found, err := loadRunState(run.RunDir())
			if err != nil || !found {
				t.Fatalf("read the run record: found %v, error %v", found, err)
			}
			if tt.switches {
				if len(calls.RelaunchStrandCalls) != 1 || record.PromptOffset == 0 || record.RelaunchingAt != "" {
					t.Errorf("relaunches = %+v, record = %+v; want one relaunch recorded past the limited turn",
						calls.RelaunchStrandCalls, record)
				}
			} else if len(calls.RelaunchStrandCalls) != 0 || !slices.Equal(typed(), []string{usageLimitResumeLine}) {
				t.Errorf("relaunches = %+v, typed = %q; want no relaunch and the one re-send after the reset",
					calls.RelaunchStrandCalls, typed())
			}

			if err := run.Send("next turn"); err != nil {
				t.Fatalf("Send() error: %v", err)
			}
			if tt.switches {
				appendEventsLine(t, events, "START\nSTOP:done")
			}
			result, err = run.Wait()
			if err != nil || result.Outcome != OutcomeDone {
				t.Fatalf("second Wait() = outcome %q, error %v; want done", result.Outcome, err)
			}
			if sent := typed(); len(sent) == 0 || sent[len(sent)-1] != "next turn" {
				t.Errorf("typed = %q; want the sent turn last", sent)
			}
		})
	}
}

func TestStartupFlow_TrustPromptReadyAndDeath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	status := func(guid string, live bool) reedengine.StatusResult {
		return reedengine.StatusResult{Strands: []reedengine.StrandStatus{{GUID: guid, PaneID: "%1", Live: live}}}
	}
	const gateCapture = "❯ No, exit\n  Yes, I trust this folder"
	tests := []struct {
		name         string
		script       []StartupState
		captures     []string
		statusQueue  []reedengine.StatusResult
		wantKeys     []string
		wantLaunches int
		wantStrand   string
		// wantDismissed lists the captures handed to the engine's trust dismissal.
		wantDismissed []string
	}{
		{
			name:   "ATrustPromptIsDismissedThenReady",
			script: []StartupState{StartupPending, StartupTrustPrompt, StartupReady}, captures: []string{"", gateCapture},
			statusQueue: []reedengine.StatusResult{status("strand-1", true)},
			wantKeys:    []string{"Enter"}, wantLaunches: 1, wantStrand: "strand-1", wantDismissed: []string{gateCapture},
		},
		{
			name:   "ReadyAtOnce",
			script: []StartupState{StartupReady}, statusQueue: []reedengine.StatusResult{status("strand-1", true)},
			wantLaunches: 1, wantStrand: "strand-1",
		},
		{
			name:         "ADiedStartIsLaunchedAgain",
			script:       []StartupState{StartupPending, StartupReady},
			statusQueue:  []reedengine.StatusResult{status("strand-1", true), status("strand-1", false), status("strand-2", true)},
			wantLaunches: 2, wantStrand: "strand-2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			reed := &fakeReed{
				AddStrandResults: []reedengine.Strand{{GUID: "strand-1"}, {GUID: "strand-2"}},
				StatusQueue:      tt.statusQueue,
				CaptureQueue:     tt.captures,
			}
			engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "cmd", SessionID: "session-1"}, StartupScript: tt.script}
			cfg := fastConfig
			cfg.StartRetries = 1
			fx := newFixture(t, reed, engine, withConfig(cfg))

			run, err := fx.Runner.Start(Spec{Prompt: "x", OutputFiles: []string{filepath.Join(t.TempDir(), "out.md")}})
			if err != nil {
				t.Fatalf("Start() error: %v", err)
			}
			var keys []string
			for _, call := range reed.SendKeyCalls {
				keys = append(keys, call.Key)
			}
			if !slices.Equal(keys, tt.wantKeys) {
				t.Errorf("keys sent = %q; want %q", keys, tt.wantKeys)
			}
			if got := engine.TrustDismissCaptures(); !slices.Equal(got, tt.wantDismissed) {
				t.Errorf("TrustDismissCaptures() = %q; want %q", got, tt.wantDismissed)
			}
			if got := len(reed.AddStrandCalls); got != tt.wantLaunches {
				t.Errorf("AddStrand calls = %d; want %d", got, tt.wantLaunches)
			}
			record, found, err := loadRunState(run.RunDir())
			if err != nil || !found || record.StrandGUID != tt.wantStrand || !record.Started || record.Outcome != runOutcomeRunning {
				t.Errorf("record = %+v, found %v, error %v; want a started, running run on %s", record, found, err, tt.wantStrand)
			}
		})
	}
}
