// drive_test.go — tier 0 tests for the shed driver's settle loop, over fake seams and a temp worktree.

package sheddriver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// driveTestEpoch is the time the scripted history is laid out from.
var driveTestEpoch = time.Date(2026, 10, 12, 10, 0, 0, 0, time.UTC)

// arbiterTestRole is the role name the scripted arbiter outcomes carry.
const arbiterTestRole = "arbiter"

// driveEnvelopeJSON renders the envelope a step prints for a stop with the given top-level fields and loop object.
func driveEnvelopeJSON(t *testing.T, fields map[string]any, loop map[string]any) []byte {
	t.Helper()
	if loop != nil {
		fields["loop"] = loop
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("encode envelope: %v", err)
	}
	return raw
}

// driveStatusFor derives the status an unmoved run shows at an envelope's stop.
func driveStatusFor(t *testing.T, raw []byte) shedengine.Status {
	t.Helper()
	stop, err := parseDriveStop(raw)
	if err != nil {
		t.Fatalf("parse envelope: %v", err)
	}
	status := shedengine.Status{State: shedengine.State(stop.Key().State), CurrentProducer: stop.CurrentProducer}
	for i := 0; i < stop.HistoryLength; i++ {
		status.History = append(status.History, shedengine.HistoryEntry{Producer: "Row", Outcome: shedengine.Done, At: driveTestEpoch.Add(time.Duration(i) * time.Second).Format(time.RFC3339)})
	}
	return status
}

// wiredExecutable is the lym path the settle tests resolve at wiring time; a hand-over must spawn its successor from it.
const wiredExecutable = "/wired/bin/lym"

// TestGoDriver_Settle drives the loop over scripted envelopes and statuses and pins, per row, the seams it calls in order, the settle records it appends, how the run ended and what a hand-back leaves on disk.
// The no-group rows leave one optional seam group nil and pin that the stop meets the later rows unchanged.
func TestGoDriver_Settle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	blocked := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked"}, map[string]any{"state": "blocked", "current_producer": "Build", "history_length": 2})
	}
	done := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "done"}, map[string]any{"state": "done", "current_producer": "Build", "history_length": 3})
	}
	yielded := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": true, "outcome": "yield", "state": "running"}, map[string]any{"stop": "halted", "state": "running", "current_producer": "Build", "history_length": 2})
	}
	doneFrictionFailed := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "done", "friction": "failed"}, map[string]any{"state": "done", "current_producer": "Build", "history_length": 3})
	}
	paused := func(reason string) func(t *testing.T) []byte {
		return func(t *testing.T) []byte {
			return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "paused", "reason": reason}, map[string]any{"state": "paused", "current_producer": "Build", "history_length": 2})
		}
	}
	awaiting := func(notice string) func(t *testing.T) []byte {
		return func(t *testing.T) []byte {
			return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "awaiting", "parent_notice": notice}, map[string]any{"state": "awaiting", "current_producer": "Review", "history_length": 2})
		}
	}
	busy := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "busy", "error": "the run is held by pid 42"}, nil)
	}
	interrupted := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "interrupted", "error": "the step ended without an envelope"},
			map[string]any{"state": "running", "current_producer": "Build", "history_length": 2, "interrupt_policy": "reinvoke"})
	}
	transientFailure := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "producer", "transient": "api", "error": "the API timed out"},
			map[string]any{"state": "failed", "current_producer": "Build", "history_length": 2})
	}
	const fetchFailure = "battencli: origin reconcile: git fetch origin: exit 128: fatal: unable to access 'x': HTTP/2 stream 1 was closed cleanly, but before getting all response header fields"
	networkFailure := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "bootstrap", "transient": string(shedengine.TransientGitTransport), "error": fetchFailure},
			map[string]any{"state": "failed", "current_producer": "Run-Shed", "history_length": 2})
	}
	unseededFailure := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "unseeded", "error": "no seed"},
			map[string]any{"state": "failed", "current_producer": "Build", "history_length": 2})
	}
	budgetHalt := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked", "reason": shedengine.ReasonBounceBudgetExhausted + " for Build; way forward: the parent resumes"},
			map[string]any{"state": "blocked", "current_producer": "Build", "history_length": 2})
	}
	const startRefusal = `the parent's code checkout /hub/parent has uncommitted tracked paths: "a.go"`
	const guardRefusal = `goto target "Plan" refused: a settled review would re-run`
	guardRefusedStep := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "producer", "error": guardRefusal, "arbiter_attempt": "1"},
			map[string]any{"state": "failed", "current_producer": "Build", "history_length": 2})
	}
	blockedLater := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked"}, map[string]any{"state": "blocked", "current_producer": "Build", "history_length": 3})
	}
	escalateBlocked := func(t *testing.T) []byte {
		return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked", "reason": "escalate: the fixer needs a decision"},
			map[string]any{"state": "blocked", "current_producer": "Build", "history_length": 2})
	}
	blockedKey := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "blocked"}
	awaitingKey := StopKey{CurrentProducer: "Review", HistoryLength: 2, State: "awaiting"}
	blockedStatus := shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Build", History: []shedengine.HistoryEntry{
		{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)},
		{Producer: "Build", Outcome: shedengine.Stuck, At: driveTestEpoch.Add(time.Second).Format(time.RFC3339)},
	}}
	escalateStatus := blockedStatus
	escalateStatus.Error = "escalate: the fixer needs a decision"
	escalateStatus.History = append(slices.Clone(blockedStatus.History), shedengine.HistoryEntry{Producer: "Build", Outcome: shedengine.Stuck, At: driveTestEpoch.Add(2 * time.Second).Format(time.RFC3339)})
	awaitingStatus := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: "Review", History: blockedStatus.History}
	// reviewAwaitingStatus is an awaiting review escalation.
	// Its own Awaiting entry counts as a halt once a hand-back names it.
	reviewAwaitingStatus := shedengine.Status{State: shedengine.StateAwaiting, CurrentProducer: "Review", History: []shedengine.HistoryEntry{
		{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)},
		{Producer: "Review", Outcome: shedengine.Awaiting, At: driveTestEpoch.Add(time.Second).Format(time.RFC3339)},
	}}
	// newerCopy is a prompt render's refusal of a stencil board copy a newer build wrote, as an agent call returns it.
	newerCopy := fmt.Errorf("loom: arbiter prompt: read stencil %q: %w", "loom-template-arbiter",
		&stencilstore.NewerBoardCopyError{Stencil: "loom-template-arbiter", WrittenBy: "newbuild1234567", Running: "oldbuild"})
	tacklerOutcome := func(verdict string, attempt int) TacklerEnvelope {
		dir := fmt.Sprintf("tackler/%d", attempt)
		return TacklerEnvelope{Verdict: verdict, Reason: "because", Question: "what now?", Attempt: attempt, AttemptDir: dir, VerdictPath: dir + "/verdict.yaml", CaseBriefPath: dir + "/case-brief.md"}
	}
	arbiterOutcome := func(verdict string, attempt int) ArbiterOutcome {
		dir := fmt.Sprintf("arbiter/%d", attempt)
		return ArbiterOutcome{Resume: verdict == "resume", Verdict: verdict, Role: arbiterTestRole, Reason: "because", Question: "which way?", Attempt: attempt, AttemptDir: dir, VerdictPath: dir + "/verdict.yaml"}
	}
	budgetNote := ArbiterNote{Slug: "deferred-findings", Title: "Deferred findings at the review budget", Body: "Two BLOCKING findings stay open."}
	rulingNote := ArbiterNote{Slug: "follow-up-d2", Title: "Drop the retry from the client", Body: "The arbiter's ruling on finding D2 leaves this work.", Labels: []string{"shed"}, InTaskProject: true}
	withNote := func(outcome ArbiterOutcome) ArbiterOutcome {
		outcome.Notes = []ArbiterNote{budgetNote, rulingNote}
		return outcome
	}
	const arbiterCommit = "bbb1234 fix the gate"
	committed := func(outcome ArbiterOutcome) ArbiterOutcome {
		outcome.Commits = []string{arbiterCommit}
		return outcome
	}
	repairSeed := func(key StopKey) []SettleRecord {
		record := SettleRecord{StopKey: key, Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep}
		return []SettleRecord{record, record}
	}
	runningKey := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "running"}
	// lastRestep is when the seeded re-steps of the wake rows were made, an hour before the driver's own clock.
	lastRestep := driveTestEpoch.Add(-time.Hour)
	wakeSeed := func() []SettleRecord {
		record := SettleRecord{StopKey: runningKey, Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: lastRestep}
		return []SettleRecord{record, record}
	}
	// wakeReading is what the CompletedWake seam answers: the stamp at, none when at is zero, or err.
	type wakeReading struct {
		at  time.Time
		err error
	}
	gotoMoved := shedengine.Status{
		State:           shedengine.StatePaused,
		CurrentProducer: "Build",
		History: []shedengine.HistoryEntry{
			{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)},
			{Producer: "Build", Outcome: shedengine.Stuck, At: driveTestEpoch.Add(time.Second).Format(time.RFC3339)},
			{Producer: "Build", Outcome: shedengine.OutcomeGoto, At: driveTestEpoch.Add(2 * time.Second).Format(time.RFC3339)},
		},
	}

	finalizeCapStatus := shedengine.Status{
		State: shedengine.StateBlocked, CurrentProducer: "Finalize", Error: "landing stop: the fixer spent every attempt of Finalize; way forward: the orch resumes",
		History: append(slices.Clone(blockedStatus.History), shedengine.HistoryEntry{Producer: "Finalize", Outcome: shedengine.Stuck, At: driveTestEpoch.Add(2 * time.Second).Format(time.RFC3339)}),
	}

	tests := []struct {
		name  string
		steps []func(t *testing.T) []byte
		// handsBack wires Deps.HandsBack to mark a blocked Finalize landing-stop status.
		handsBack bool
		// statuses, when set, is the status the run shows after each step; otherwise the status the step's envelope describes.
		statuses []shedengine.Status
		// statusSeq, when set, is what the nth status read after the first step returns, the last entry repeating.
		statusSeq []shedengine.Status
		// initialStatus is what the status read before the first step returns; without it the run has no status file.
		initialStatus *shedengine.Status
		// settleSeed holds the settle records an earlier process left.
		settleSeed []SettleRecord
		// wake, when set, wires CompletedWake to answer with the reading.
		wake        *wakeReading
		runLockHeld bool
		// watched wires Watched to report a live batten watching the run.
		watched    bool
		escalation bool
		// judgesFirst, when set, is the one row the arbiter seam judges before the tackler.
		judgesFirst string
		// judgesFirstReason, when set, limits the judgesFirst row to a stop whose reason opens with it.
		judgesFirstReason string
		pauseCovered      []bool
		orchRecorded      bool
		// orchRecordedErr is the error OrchRecorded answers with, and notifyErr the one Notify answers with.
		orchRecordedErr error
		notifyErr       error

		// The agent seams: what Tackler and Arbiter return, and what ConsumeTackler refuses with.
		tacklerReturns TacklerEnvelope
		tacklerErr     error
		arbiterReturns ArbiterOutcome
		arbiterErr     error
		// fileNoteErr is what FileNote answers with, and wantFiledNotes the notes it must have been handed, in order.
		fileNoteErr    error
		wantFiledNotes []ArbiterNote
		consumeErr     error
		// currentSnap and attemptSnap are the worktree snapshot now and the one the tackler attempt recorded at spawn.
		currentSnap, attemptSnap WorktreeSnapshot
		// open names the attempts OpenAttempts lists for openKey; restartAttempt also writes the attempt record and stop envelope the tackler directory holds, and restartArbiter writes the stop envelope the arbiter seam's AttemptEnvelope returns.
		openKey        *StopKey
		openTackler    string
		openArbiter    string
		openApplied    bool
		restartAttempt bool
		restartArbiter bool

		// buildChanged is whether the last step ran another build than the on-disk one.
		// spawnErr is what the successor spawn fails with.
		buildChanged bool
		spawnErr     error
		// onDiskErr is what reading the on-disk build fails with; onDiskRunning reads it as the running build.
		onDiskErr     error
		onDiskRunning bool
		// deployedInPause makes a later build the on-disk one once a pause has held the driver.
		deployedInPause bool
		// onJudge, when set, runs inside the arbiter's judge call with the settle records' path.
		// The row seeds that file, which is made readable and writable again once the driver ends.
		onJudge func(t *testing.T, settlePath string)

		// Each no-group field leaves that optional group nil for the row.
		noArbiter, noHandOver, noTamper, noCommit bool
		// autonomy, when set, is the run's level the Autonomy seam reads; takesHandBack sets the arbiter seam's TakesHandBack.
		autonomy      stopclass.Level
		takesHandBack bool

		// startCheck wires the start check, which answers startRefusal and startErr.
		startCheck   bool
		startRefusal string
		startErr     error

		wantCalls    []string
		wantActions  []string
		wantSettlers []string
		// wantReportHas maps a stop report's number, from 1, to substrings it holds.
		wantReportHas map[int][]string
		wantReports   int
		// wantNoEnvelope asserts the driver saved no stop envelope.
		wantNoEnvelope bool
		wantParked     bool
		wantNotifies   int
		// wantNotice is a line Notify must have received, and wantNoNotice a substring none of its lines may hold.
		wantNotice   string
		wantNoNotice string
		// wantLinesHold, when set, holds one substring per line Notify received, in order.
		wantLinesHold []string
		wantHandBack  bool
		wantExit      Exit
		// wantOrder, when set, is the order of the parent notice, the lock release and the successor spawn.
		wantOrder []string
		// wantBuild, when set, is the build the last settle record names.
		wantBuild string
		// wantClass, when set, is the class the last settle record carries.
		wantClass stopclass.Class
		// wantHaltClass, when set, is the class of the last halt facts recorded on a history entry.
		// wantHaltsAtRow is the halt count those facts carry.
		wantHaltClass  stopclass.Class
		wantHaltsAtRow int
		// wantRestepCommits, when set, is the commits the last re-step settle record lists.
		wantRestepCommits []string
		// waitErr is what the Wait seam answers with once it has recorded its call.
		waitErr error
		// waitMovesTo, when set, is the status the run shows from the first Wait call on, as an orch goto made during the wait.
		waitMovesTo *shedengine.Status
		// wantRunErr is the error Run must return; nil wants none.
		wantRunErr error
		// seedWait leaves a wait record an earlier driver wrote.
		seedWait bool
		// wantStepWaits, when set, is whether a wait record stood at each step.
		wantStepWaits []bool
	}{
		{name: "done commits and exits with no park", steps: []func(*testing.T) []byte{done}, wantCalls: []string{"step", "commit-records"}, wantExit: ExitDone},
		{
			name: "a yielded step ends the pass with nothing decided: no saved envelope, settle record, report, park or hand-back", steps: []func(*testing.T) []byte{yielded}, escalation: true, buildChanged: true,
			wantCalls: []string{"step"}, wantExit: ExitYield, wantNoEnvelope: true,
		},
		{
			name: "done with friction failed writes its report, notifies, commits the report and parks nothing", steps: []func(*testing.T) []byte{doneFrictionFailed},
			orchRecorded: true, wantCalls: []string{"step", "commit-records", "commit-records"}, wantReports: 1, wantNotifies: 1, wantExit: ExitDone,
		},
		{
			name: "busy exits with a busy-exit record and parks nothing", steps: []func(*testing.T) []byte{busy}, runLockHeld: true,
			wantCalls: []string{"step"}, wantActions: []string{shedrun.SettleBusyExit}, wantExit: ExitBusy,
		},
		{
			name: "paused with an empty reason writes the friction note and parks", steps: []func(*testing.T) []byte{paused("")},
			wantCalls: []string{"step", "note"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{1: {"paused with no recorded reason"}},
		},
		{
			name:  "a budget halt past the table's bound hands back with no tackler, arbiter or hand-over call",
			steps: []func(*testing.T) []byte{budgetHalt}, buildChanged: true, escalation: true,
			settleSeed: []SettleRecord{{StopKey: blockedKey, StopID: "earlier-1", Class: string(stopclass.ClassBounceBudget), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep}},
			wantCalls:  []string{"step"}, wantActions: []string{shedrun.SettleRestep, shedrun.SettleHandBack}, wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{1: {"past the settlement table's bound"}},
		},
		{
			name:  "a tackler resume the consume refuses with a guard refusal on an unmoved run hands back quoting it",
			steps: []func(*testing.T) []byte{transientFailure}, tacklerReturns: tacklerOutcome(TacklerVerdictResume, 1), consumeErr: errors.New(guardRefusal),
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot", "consume:tackler/1"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{2: {guardRefusal}},
		},
		{
			name:  "a step that refused the arbiter's attempt with a guard refusal hands back quoting its error",
			steps: []func(*testing.T) []byte{transientFailure, guardRefusedStep}, tacklerReturns: tacklerOutcome(TacklerVerdictEscalate, 1), arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:    []string{"step", "tackler", "snapshot", "snapshot", "arbiter:tackler/1/case-brief.md", "step:1"},
			wantActions:  []string{shedrun.SettleSpawn, shedrun.SettleSpawn, shedrun.SettleRestep, shedrun.SettleHandBack},
			wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerArbiter, shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports:  3, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{3: {guardRefusal}},
		},
		{
			name: "paused with a reason writes no note", steps: []func(*testing.T) []byte{paused("pause requested")},
			wantCalls: []string{"step"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name: "awaiting with no notice parks", steps: []func(*testing.T) []byte{awaiting("")},
			wantCalls: []string{"step"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name: "awaiting with a notice relays it and parks", steps: []func(*testing.T) []byte{awaiting("review is ready")}, orchRecorded: true,
			wantCalls: []string{"step"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 1, wantParked: true, wantNotifies: 1, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a transient stop calls the tackler once, and its resume is consumed then re-stepped",
			steps: []func(*testing.T) []byte{transientFailure, done}, tacklerReturns: tacklerOutcome(TacklerVerdictResume, 1),
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot", "consume:tackler/1", "step", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerTackler}, wantReports: 1, wantExit: ExitDone,
		},
		{
			name:  "a network failure is re-stepped with doubling waits under one wait record until the run is done, with no hand-back",
			steps: []func(*testing.T) []byte{networkFailure, networkFailure, networkFailure, networkFailure, done}, orchRecorded: true,
			wantCalls:     []string{"step", "wait:15s", "step", "wait:30s", "step", "wait:1m0s", "step", "wait:2m0s", "step", "commit-records"},
			wantActions:   []string{shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleRestep},
			wantSettlers:  []string{shedrun.SettlerGoRule, shedrun.SettlerGoRule, shedrun.SettlerGoRule, shedrun.SettlerGoRule},
			wantStepWaits: []bool{false, true, true, true, true}, wantExit: ExitDone,
		},
		{
			name:  "a wait the context ends returns its error with no re-step, settle record or hand-back, and removes the wait record",
			steps: []func(*testing.T) []byte{networkFailure}, orchRecorded: true, waitErr: context.Canceled,
			wantCalls: []string{"step", "wait:15s"}, wantRunErr: context.Canceled,
		},
		{
			name:  "a wait record an earlier driver left is gone before the first step",
			steps: []func(*testing.T) []byte{done}, seedWait: true,
			wantCalls: []string{"step", "commit-records"}, wantStepWaits: []bool{false}, wantExit: ExitDone,
		},
		{
			name:  "an orch goto made during the network wait is honoured: a moved record and a re-step at the new row, none at the failed stop",
			steps: []func(*testing.T) []byte{networkFailure, done}, waitMovesTo: &gotoMoved,
			wantCalls:   []string{"step", "wait:15s", "step", "commit-records"},
			wantActions: []string{shedrun.SettleMoved}, wantSettlers: []string{shedrun.SettlerGoRule}, wantExit: ExitDone,
		},
		{
			name:  "a third reinvoke failure reaches the tackler, and a hand-back parks with its question",
			steps: []func(*testing.T) []byte{interrupted}, settleSeed: repairSeed(StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "running"}),
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:      []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions:    []string{shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers:   []string{shedrun.SettlerGoRule, shedrun.SettlerGoRule, shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:    2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{2: {"what now?"}},
		},
		{
			name:  "an interrupted stop at the repair cap whose wake seam reads no stamp reaches the tackler",
			steps: []func(*testing.T) []byte{interrupted}, settleSeed: wakeSeed(), wake: &wakeReading{},
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:      []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions:    []string{shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers:   []string{shedrun.SettlerGoRule, shedrun.SettlerGoRule, shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:    2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a wake stamp eleven minutes past the last re-step restarts the repair count and re-steps again",
			steps: []func(*testing.T) []byte{interrupted, done}, settleSeed: wakeSeed(), wake: &wakeReading{at: lastRestep.Add(11 * time.Minute)},
			wantCalls:   []string{"step", "step", "commit-records"},
			wantActions: []string{shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleRestep}, wantExit: ExitDone,
		},
		{
			name:  "a second crash right after that re-step, whose stamp is older than the new record, reaches the tackler",
			steps: []func(*testing.T) []byte{interrupted, interrupted}, settleSeed: wakeSeed(), wake: &wakeReading{at: lastRestep.Add(11 * time.Minute)},
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:      []string{"step", "step", "tackler", "snapshot", "snapshot"},
			wantActions:    []string{shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers:   []string{shedrun.SettlerGoRule, shedrun.SettlerGoRule, shedrun.SettlerGoRule, shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:    2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a wake stamp only five minutes past the last re-step leaves the count and reaches the tackler",
			steps: []func(*testing.T) []byte{interrupted}, settleSeed: wakeSeed(), wake: &wakeReading{at: lastRestep.Add(5 * time.Minute)},
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:      []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions:    []string{shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers:   []string{shedrun.SettlerGoRule, shedrun.SettlerGoRule, shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:    2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a failing wake read leaves the count as the records give it",
			steps: []func(*testing.T) []byte{interrupted}, settleSeed: wakeSeed(), wake: &wakeReading{err: errors.New("wake record unreadable")},
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:      []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions:    []string{shedrun.SettleRestep, shedrun.SettleRestep, shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers:   []string{shedrun.SettlerGoRule, shedrun.SettlerGoRule, shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:    2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a tackler escalate calls the arbiter with the case brief, and the arbiter's resume steps with its attempt number",
			steps: []func(*testing.T) []byte{transientFailure, done}, tacklerReturns: tacklerOutcome(TacklerVerdictEscalate, 1), arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:    []string{"step", "tackler", "snapshot", "snapshot", "arbiter:tackler/1/case-brief.md", "step:1", "commit-records"},
			wantActions:  []string{shedrun.SettleSpawn, shedrun.SettleSpawn, shedrun.SettleRestep},
			wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerArbiter, shedrun.SettlerArbiter}, wantReports: 2, wantExit: ExitDone,
		},
		{
			name:  "an escalate at an unseeded error hands back when the arbiter refuses it as not eligible",
			steps: []func(*testing.T) []byte{unseededFailure}, tacklerReturns: tacklerOutcome(TacklerVerdictEscalate, 1), arbiterErr: errors.New("arbiter: the stop is not eligible"),
			wantCalls:    []string{"step", "tackler", "snapshot", "snapshot", "arbiter:tackler/1/case-brief.md"},
			wantActions:  []string{shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent}, wantReports: 3, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{3: {"the arbiter refused the stop: arbiter: the stop is not eligible"}},
		},
		{
			name:  "at full a tackler's own hand-back goes to the arbiter with its verdict file, and the arbiter's resume steps with its attempt",
			steps: []func(*testing.T) []byte{blocked, done}, autonomy: stopclass.LevelFull, takesHandBack: true,
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1), arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:    []string{"step", "tackler", "snapshot", "snapshot", "arbiter: hand-back:tackler/1/verdict.yaml", "step:1", "commit-records"},
			wantActions:  []string{shedrun.SettleSpawn, shedrun.SettleSpawn, shedrun.SettleRestep},
			wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerArbiter, shedrun.SettlerArbiter}, wantReports: 2, wantExit: ExitDone,
		},
		{
			name:  "at full an arbiter's hand-on of a tackler's hand-back asks the parent its own question, then the tackler's",
			steps: []func(*testing.T) []byte{blocked}, autonomy: stopclass.LevelFull, takesHandBack: true,
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1), arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:    []string{"step", "tackler", "snapshot", "snapshot", "arbiter: hand-back:tackler/1/verdict.yaml"},
			wantActions:  []string{shedrun.SettleSpawn, shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports:  3, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{3: {"which way? The tackler's hand-back, which the arbiter did not settle, asked: what now?"}},
		},
		{
			name:  "at full an arbiter refusing a tackler's hand-back asks the parent the tackler's question after the refusal",
			steps: []func(*testing.T) []byte{blocked}, autonomy: stopclass.LevelFull, takesHandBack: true,
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1), arbiterErr: errors.New("arbiter: the stop is not eligible"),
			wantCalls:    []string{"step", "tackler", "snapshot", "snapshot", "arbiter: hand-back:tackler/1/verdict.yaml"},
			wantActions:  []string{shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:  3, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{3: {"The arbiter did not judge this stop (arbiter: the stop is not eligible)", "The tackler's hand-back, which the arbiter did not settle, asked: what now?"}},
		},
		{
			name:  "at full a hand-back the tackler call made itself goes to the parent with no arbiter call",
			steps: []func(*testing.T) []byte{blocked}, autonomy: stopclass.LevelFull, takesHandBack: true,
			tacklerReturns: func() TacklerEnvelope {
				envelope := tacklerOutcome(TacklerVerdictHandBack, 1)
				envelope.Cause = CauseTimeout
				return envelope
			}(),
			wantCalls:    []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions:  []string{shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:  2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "at halts a tackler's own hand-back goes to the parent with no arbiter call",
			steps: []func(*testing.T) []byte{blocked}, autonomy: stopclass.LevelHalts, takesHandBack: true,
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:      []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions:    []string{shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers:   []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:    2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{2: {"what now?"}},
		},
		{
			name:  "at full a seam that does not take hand-backs keeps a tackler's own hand-back with the parent and makes no arbiter call",
			steps: []func(*testing.T) []byte{blocked}, autonomy: stopclass.LevelFull, takesHandBack: false,
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:      []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions:    []string{shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers:   []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports:    2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "tackler_max_spawns 0 hands back with no agent started and no spawn record",
			steps: []func(*testing.T) []byte{transientFailure}, tacklerErr: fmt.Errorf("%w: tackler_max_spawns: 0 turns the tackler off", ErrTacklerUnavailable),
			wantCalls: []string{"step", "tackler"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{2: {"tackler_max_spawns: 0"}},
		},
		{
			name:  "an arbiter off refusal at an awaiting stop with a notice relays it and tells the parent the arbiter did not judge the stop",
			steps: []func(*testing.T) []byte{awaiting("review is ready")}, escalation: true, orchRecorded: true, arbiterErr: errors.New("arbiter: arbiter_max_spawns: 0 turns the arbiter off; way forward: report the stop to the run's parent in the stop report, and `lym loom status <run-id>` shows the stop; stopping its strand also failed"),
			wantCalls: []string{"step", "arbiter:"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 2, wantParked: true, wantNotifies: 2, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{2: {"The arbiter did not judge this stop (arbiter: arbiter_max_spawns: 0 turns the arbiter off; stopping its strand also failed)"}},
			wantLinesHold: []string{"review is ready", "The arbiter did not judge this stop (arbiter: arbiter_max_spawns: 0 turns the arbiter off; stopping its strand also failed); decide it yourself"},
		},
		{
			name:  "a resume whose consume is refused as moved is acted on as a new stop",
			steps: []func(*testing.T) []byte{transientFailure, done}, tacklerReturns: tacklerOutcome(TacklerVerdictResume, 1), consumeErr: errors.New("the run moved since the tackler spawned"),
			statusSeq:   []shedengine.Status{driveStatusFor(t, transientFailure(t)), driveStatusFor(t, transientFailure(t)), gotoMoved},
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot", "consume:tackler/1", "step", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleMoved}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerGoRule}, wantReports: 1, wantExit: ExitDone,
		},
		{
			name:  "an orch goto during the tackler wait discards the verdict, notes the change and re-steps",
			steps: []func(*testing.T) []byte{transientFailure, done}, tacklerReturns: tacklerOutcome(TacklerVerdictResume, 1),
			statusSeq:   []shedengine.Status{driveStatusFor(t, transientFailure(t)), gotoMoved},
			wantCalls:   []string{"step", "tackler", "step", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleMoved}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerGoRule}, wantReports: 1, wantExit: ExitDone,
			wantReportHas: map[int][]string{1: {"The run moved while the tackler worked"}},
		},
		{
			name:  "a changed worktree with the stop key unchanged hands back as tampered",
			steps: []func(*testing.T) []byte{transientFailure}, tacklerReturns: tacklerOutcome(TacklerVerdictResume, 1),
			currentSnap: WorktreeSnapshot{Head: "b"}, attemptSnap: WorktreeSnapshot{Head: "a"},
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{2: {"cause tampered"}},
		},
		{
			name:  "a stop key returning after an applied tackler resume goes to the arbiter",
			steps: []func(*testing.T) []byte{blocked}, openKey: &blockedKey, openTackler: "tackler/1", openApplied: true, arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{2: {"which way?", "arbiter attempt 1: verdict hand-on"}},
		},
		{
			name:  "a blocked stop at a row the arbiter judges first goes to the arbiter with no tackler call, and its hand-on asks the parent once",
			steps: []func(*testing.T) []byte{blocked}, judgesFirst: "Build", orchRecorded: true, arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantNotifies: 1, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{2: {"a row the arbiter judges first", "which way?"}},
		},
		{
			name:  "a watched blocked stop the arbiter hands on with no question tells the parent the run stopped",
			steps: []func(*testing.T) []byte{blocked}, judgesFirst: "Build", watched: true, orchRecorded: true,
			arbiterReturns: func() ArbiterOutcome {
				outcome := arbiterOutcome("hand-on", 1)
				outcome.Question = ""
				return outcome
			}(),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantNotifies: 1, wantNoNotice: "with a question", wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a watched blocked stop the arbiter refuses tells the parent the run stopped",
			steps: []func(*testing.T) []byte{blocked}, judgesFirst: "Build", watched: true, orchRecorded: true, arbiterErr: errors.New("arbiter: arbiter_max_spawns spent"),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantNotifies: 1, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name: "a watched blocked stop that hands back by rule after the arbiter judged an earlier stop tells the parent nothing",
			steps: []func(*testing.T) []byte{blocked, func(t *testing.T) []byte {
				return driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "blocked", "reason": shedengine.ReasonBounceBudgetExhausted + " for Build; way forward: the parent resumes"},
					map[string]any{"state": "blocked", "current_producer": "Build", "history_length": 3})
			}},
			judgesFirst: "Build", watched: true, orchRecorded: true, arbiterReturns: arbiterOutcome("resume", 1),
			// The row's one budget resume is already spent, so the budget halt is handed back by rule.
			settleSeed:   []SettleRecord{{StopKey: StopKey{CurrentProducer: "Build", HistoryLength: 1, State: "blocked"}, StopID: "earlier-1", Class: string(stopclass.ClassBounceBudget), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep}},
			wantCalls:    []string{"step", "arbiter:", "step:1"},
			wantActions:  []string{shedrun.SettleRestep, shedrun.SettleSpawn, shedrun.SettleRestep, shedrun.SettleHandBack},
			wantSettlers: []string{shedrun.SettlerGoRule, shedrun.SettlerArbiter, shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports:  2, wantParked: true, wantNotifies: 0, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "an arbiter hand-on after its own commits names them in the stop report's attempt line",
			steps: []func(*testing.T) []byte{blocked}, judgesFirst: "Build", arbiterReturns: committed(arbiterOutcome("hand-on", 1)),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{2: {"arbiter attempt 1: verdict hand-on, commits " + arbiterCommit + ", verdict file"}},
		},
		{
			name:  "an arbiter resume after its own commits lists them in its re-step settle record",
			steps: []func(*testing.T) []byte{blocked, done}, judgesFirst: "Build", arbiterReturns: committed(arbiterOutcome("resume", 1)),
			wantCalls:   []string{"step", "arbiter:", "step:1", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerArbiter},
			wantReports: 1, wantExit: ExitDone, wantRestepCommits: []string{arbiterCommit},
		},
		{
			name:  "a blocked stop at a row the arbiter judges first by its escalate reason goes to the arbiter with no tackler call",
			steps: []func(*testing.T) []byte{escalateBlocked}, judgesFirst: "Build", judgesFirstReason: "escalate: ", arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a blocked stop at the judged row with a plain reason goes to the tackler",
			steps: []func(*testing.T) []byte{blocked}, judgesFirst: "Build", judgesFirstReason: "escalate: ", tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a status moved to a blocked stop whose error is an escalate goes to the arbiter with no tackler call",
			steps: []func(*testing.T) []byte{blocked}, statusSeq: []shedengine.Status{escalateStatus}, judgesFirst: "Build", judgesFirstReason: "escalate: ", arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleMoved, shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerGoRule, shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a blocked stop at a row the arbiter does not judge first goes to the tackler",
			steps: []func(*testing.T) []byte{blocked}, judgesFirst: "Review", tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a status moved to an awaiting stop with a pending escalation calls the arbiter with a readable envelope",
			steps: []func(*testing.T) []byte{blocked}, statusSeq: []shedengine.Status{awaitingStatus}, escalation: true, arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleMoved, shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerGoRule, shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "an awaiting stop with a pending escalation calls the arbiter, and a hand-on parks with the notice relayed",
			steps: []func(*testing.T) []byte{awaiting("review is ready")}, escalation: true, orchRecorded: true, arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantNotifies: 2, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "an awaiting stop the arbiter settles with a resume tells the parent the outcome once and relays no notice",
			steps: []func(*testing.T) []byte{awaiting("review is ready"), done}, escalation: true, orchRecorded: true, arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:   []string{"step", "arbiter:", "step:1", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerArbiter},
			wantReports: 1, wantNotifies: 1, wantExit: ExitDone,
			wantNotice: "Run run-1: the arbiter settled the review escalation at Review and resumed the run; verdict arbiter/1/verdict.yaml. Nothing to answer.",
		},
		{
			name:  "an arbiter resume at an awaiting stop with no orch recorded sends no outcome line and the run finishes",
			steps: []func(*testing.T) []byte{awaiting("review is ready"), done}, escalation: true, arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:   []string{"step", "arbiter:", "step:1", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerArbiter},
			wantReports: 1, wantNotifies: 0, wantExit: ExitDone,
		},
		{
			name:  "an arbiter resume at an awaiting stop whose orch lookup fails sends no outcome line and the run finishes",
			steps: []func(*testing.T) []byte{awaiting("review is ready"), done}, escalation: true, orchRecorded: true, orchRecordedErr: errors.New("orch record unreadable"), arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:   []string{"step", "arbiter:", "step:1", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerArbiter},
			wantReports: 1, wantNotifies: 0, wantExit: ExitDone,
		},
		{
			name:  "an arbiter resume at an awaiting stop whose outcome send fails still finishes the run",
			steps: []func(*testing.T) []byte{awaiting("review is ready"), done}, escalation: true, orchRecorded: true, notifyErr: errors.New("creel unreachable"), arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:   []string{"step", "arbiter:", "step:1", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerArbiter},
			wantReports: 1, wantNotifies: 1, wantExit: ExitDone,
		},
		{
			name:  "an arbiter resume carrying a note files that note once before the run goes on",
			steps: []func(*testing.T) []byte{awaiting("review is ready"), done}, escalation: true,
			arbiterReturns: withNote(arbiterOutcome("resume", 1)),
			wantCalls:      []string{"step", "arbiter:", "file-note:deferred-findings", "file-note:follow-up-d2", "step:1", "commit-records"},
			wantActions:    []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerArbiter},
			wantFiledNotes: []ArbiterNote{budgetNote, rulingNote},
			wantReports:    1, wantExit: ExitDone,
		},
		{
			name:  "an arbiter resume whose note cannot be filed hands back naming the note and does not resume the run",
			steps: []func(*testing.T) []byte{awaiting("review is ready"), done}, escalation: true,
			arbiterReturns: withNote(arbiterOutcome("resume", 1)), fileNoteErr: errors.New("board locked"),
			wantCalls:   []string{"step", "arbiter:", "file-note:deferred-findings"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantFiledNotes: []ArbiterNote{budgetNote},
			wantReports:    2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{2: {
				"the board note deferred-findings of the arbiter's settle could not be filed: board locked",
				"file it with `lym board upsert`, kind note and one type label, then run `lym loom resume`",
				"the note's title: Deferred findings at the review budget",
				"Two BLOCKING findings stay open.",
			}},
		},
		{
			name:  "an arbiter resume at a blocked stop sends no outcome line",
			steps: []func(*testing.T) []byte{blocked, done}, judgesFirst: "Build", orchRecorded: true, arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:   []string{"step", "arbiter:", "step:1", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerArbiter},
			wantReports: 1, wantNotifies: 0, wantExit: ExitDone,
		},
		{
			name:  "an arbiter resume the step refuses hands back and sends no outcome line",
			steps: []func(*testing.T) []byte{awaiting("review is ready"), guardRefusedStep}, escalation: true, orchRecorded: true, arbiterReturns: arbiterOutcome("resume", 1),
			wantCalls:    []string{"step", "arbiter:", "step:1"},
			wantActions:  []string{shedrun.SettleSpawn, shedrun.SettleRestep, shedrun.SettleHandBack},
			wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports:  2, wantParked: true, wantNotifies: 1, wantNoNotice: "Nothing to answer.", wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{2: {guardRefusal}},
		},
		{
			name:  "a halted run with an open tackler attempt calls the tackler before any step and writes no spawn record for it",
			steps: []func(*testing.T) []byte{}, initialStatus: &blockedStatus, restartAttempt: true, openKey: &blockedKey, openTackler: "tackler/1",
			tacklerReturns: func() TacklerEnvelope {
				envelope := tacklerOutcome(TacklerVerdictHandBack, 1)
				envelope.AttemptDir = "reuse"
				return envelope
			}(),
			wantCalls: []string{"tackler", "snapshot", "snapshot"}, wantActions: []string{shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerParent}, wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a halted run with an open applied tackler attempt goes to the arbiter, never consumes it, and writes no spawn record for a reused arbiter attempt",
			steps: []func(*testing.T) []byte{}, initialStatus: &blockedStatus, restartAttempt: true, openKey: &blockedKey, openTackler: "tackler/1", openArbiter: "arbiter/1", openApplied: true,
			arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:      []string{"arbiter:"}, wantActions: []string{shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerParent}, wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a halted run with an open arbiter attempt and no tackler attempt reads the arbiter's stop envelope and calls the arbiter before any step",
			steps: []func(*testing.T) []byte{}, initialStatus: &awaitingStatus, restartArbiter: true, openKey: &awaitingKey, openArbiter: "arbiter/1", escalation: true,
			arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:      []string{"attempt-envelope", "arbiter:"}, wantActions: []string{shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerParent}, wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "an attempt a later hand-back closed steps first, and the tackler judges only the next stop",
			steps: []func(*testing.T) []byte{blockedLater}, initialStatus: &blockedStatus, restartAttempt: true, openKey: &blockedKey, openTackler: "tackler/1",
			settleSeed: []SettleRecord{
				{StopKey: blockedKey, Settler: shedrun.SettlerTackler, Action: shedrun.SettleSpawn, At: driveTestEpoch},
				{StopKey: blockedKey, Settler: shedrun.SettlerParent, Action: shedrun.SettleHandBack, At: driveTestEpoch.Add(time.Minute)},
			},
			tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 2),
			wantCalls:      []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions:    []string{shedrun.SettleSpawn, shedrun.SettleHandBack, shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantSettlers:   []string{shedrun.SettlerTackler, shedrun.SettlerParent, shedrun.SettlerTackler, shedrun.SettlerParent}, wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name: "a pause covering the slug starts no tackler until the hold returns", steps: []func(*testing.T) []byte{transientFailure},
			pauseCovered: []bool{true}, tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:   []string{"step", "hold", "tackler", "snapshot", "snapshot"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name: "a pause covering the slug starts no arbiter until the hold returns", steps: []func(*testing.T) []byte{awaiting("")}, escalation: true,
			pauseCovered: []bool{true}, arbiterReturns: arbiterOutcome("hand-on", 1),
			wantCalls:   []string{"step", "hold", "arbiter:"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerArbiter, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a changed build records the hand-over, parks, notifies before releasing the lock, spawns and exits",
			steps: []func(*testing.T) []byte{blocked}, buildChanged: true, orchRecorded: true,
			wantCalls: []string{"step", "release", "spawn:" + wiredExecutable}, wantOrder: []string{"notify", "release", "spawn"},
			wantActions: []string{shedrun.SettleHandOver}, wantSettlers: []string{shedrun.SettlerGoRule}, wantBuild: "newbuild1234",
			wantReports: 1, wantParked: true, wantNotifies: 1, wantExit: ExitHandOver,
		},
		{
			name:  "the same stop key and build a second time does not hand over again and goes to the tackler",
			steps: []func(*testing.T) []byte{blocked}, buildChanged: true, tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			settleSeed:  []SettleRecord{{StopKey: blockedKey, Settler: shedrun.SettlerGoRule, Action: shedrun.SettleHandOver, Build: "newbuild1234"}},
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions: []string{shedrun.SettleHandOver, shedrun.SettleSpawn, shedrun.SettleHandBack},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name: "a failing successor spawn leaves the report and the park marker on disk", steps: []func(*testing.T) []byte{blocked}, buildChanged: true, spawnErr: errors.New("no such binary"),
			wantCalls: []string{"step", "release", "spawn:" + wiredExecutable}, wantActions: []string{shedrun.SettleHandOver}, wantBuild: "newbuild1234", wantReports: 1, wantParked: true, wantExit: ExitHandOver,
		},
		{
			name: "an awaiting stop is not binary-eligible and takes its usual hand-back", steps: []func(*testing.T) []byte{awaiting("")}, buildChanged: true,
			wantCalls: []string{"step"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name: "a pause covering the slug holds the hand-over until the hold returns", steps: []func(*testing.T) []byte{blocked}, buildChanged: true, pauseCovered: []bool{true},
			wantCalls: []string{"step", "hold", "release", "spawn:" + wiredExecutable}, wantActions: []string{shedrun.SettleHandOver}, wantBuild: "newbuild1234", wantReports: 1, wantParked: true, wantExit: ExitHandOver,
		},
		{
			name:  "an arbiter refusing a newer build's board copy at an awaiting review escalation hands over as a stale build counting no halt",
			steps: []func(*testing.T) []byte{awaiting("review is ready")}, statuses: []shedengine.Status{reviewAwaitingStatus}, escalation: true, arbiterErr: newerCopy,
			wantCalls:   []string{"step", "arbiter:", "release", "spawn:" + wiredExecutable},
			wantActions: []string{shedrun.SettleHandOver}, wantSettlers: []string{shedrun.SettlerGoRule}, wantBuild: "newbuild1234",
			wantClass: stopclass.ClassStaleBuild, wantHaltClass: stopclass.ClassStaleBuild, wantHaltsAtRow: 0,
			wantReports: 2, wantParked: true, wantExit: ExitHandOver,
			wantReportHas: map[int][]string{2: {"the arbiter's prompt refused a stencil board copy a newer build wrote"}},
		},
		{
			name:  "a tackler refusing a newer build's board copy hands over as a stale build",
			steps: []func(*testing.T) []byte{blocked}, tacklerErr: newerCopy,
			wantCalls:   []string{"step", "tackler", "release", "spawn:" + wiredExecutable},
			wantActions: []string{shedrun.SettleHandOver}, wantSettlers: []string{shedrun.SettlerGoRule}, wantBuild: "newbuild1234",
			wantClass: stopclass.ClassStaleBuild, wantHaltClass: stopclass.ClassStaleBuild, wantHaltsAtRow: 0,
			wantReports: 2, wantParked: true, wantExit: ExitHandOver,
			wantReportHas: map[int][]string{2: {"the tackler's prompt refused a stencil board copy a newer build wrote"}},
		},
		{
			name:  "a pause covering the slug holds a newer board copy hand-over, which then names the build deployed meanwhile",
			steps: []func(*testing.T) []byte{awaiting("review is ready")}, statuses: []shedengine.Status{reviewAwaitingStatus}, escalation: true, arbiterErr: newerCopy,
			// The first two answers cover the holds before the arbiter call, the third the hold after it.
			pauseCovered: []bool{false, false, true}, deployedInPause: true,
			wantCalls:   []string{"step", "arbiter:", "hold", "release", "spawn:" + wiredExecutable},
			wantActions: []string{shedrun.SettleHandOver}, wantBuild: "laterbuild12",
			wantReports: 2, wantParked: true, wantExit: ExitHandOver,
		},
		{
			name:  "a newer board copy hand-over that cannot be recorded hands back as the review escalation it was",
			steps: []func(*testing.T) []byte{awaiting("")}, statuses: []shedengine.Status{reviewAwaitingStatus}, escalation: true, arbiterErr: newerCopy,
			settleSeed: []SettleRecord{{StopKey: blockedKey, Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep}},
			onJudge:    func(t *testing.T, settlePath string) { permkit.Chmod(t, settlePath, 0o444) },
			// Neither the hand-over nor the hand-back can be appended, so only the seeded record remains,
			// and the halt facts count no hand-back at the row.
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleRestep}, wantHaltClass: stopclass.ClassReviewEscalation, wantHaltsAtRow: 0,
			wantReports: 2, wantParked: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{2: {"recording the hand-over: "}},
		},
		{
			name:  "a newer board copy refusal hands back when the settle records cannot be read",
			steps: []func(*testing.T) []byte{awaiting("")}, statuses: []shedengine.Status{reviewAwaitingStatus}, escalation: true, arbiterErr: newerCopy,
			settleSeed:  []SettleRecord{{StopKey: blockedKey, Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep}},
			onJudge:     func(t *testing.T, settlePath string) { permkit.Chmod(t, settlePath, 0) },
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleRestep},
			wantReports: 2, wantParked: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{2: {"the arbiter refused the stop: "}},
		},
		{
			name:  "a newer board copy refusal at a stop already handed over under the on-disk build hands back",
			steps: []func(*testing.T) []byte{awaiting("")}, statuses: []shedengine.Status{reviewAwaitingStatus}, escalation: true, arbiterErr: newerCopy,
			settleSeed:  []SettleRecord{{StopKey: awaitingKey, Settler: shedrun.SettlerGoRule, Action: shedrun.SettleHandOver, Build: "newbuild1234"}},
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleHandOver, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerGoRule, shedrun.SettlerParent},
			wantClass: stopclass.ClassReviewEscalation, wantHaltClass: stopclass.ClassReviewEscalation, wantHaltsAtRow: 1,
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "no hand-over seam: a newer board copy refusal hands back",
			steps: []func(*testing.T) []byte{awaiting("")}, escalation: true, arbiterErr: newerCopy, noHandOver: true,
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleHandBack}, wantClass: stopclass.ClassReviewEscalation,
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a newer board copy refusal hands back when the on-disk build is the running build",
			steps: []func(*testing.T) []byte{awaiting("")}, escalation: true, arbiterErr: newerCopy, onDiskRunning: true,
			wantCalls:   []string{"step", "arbiter:"},
			wantActions: []string{shedrun.SettleHandBack}, wantClass: stopclass.ClassReviewEscalation,
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a newer board copy refusal hands back when the on-disk build cannot be read",
			steps: []func(*testing.T) []byte{blocked}, tacklerErr: newerCopy, onDiskErr: errors.New("no such file"),
			wantCalls:   []string{"step", "tackler"},
			wantActions: []string{shedrun.SettleHandBack}, wantClass: stopclass.ClassUnnamed,
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name: "interrupted under reinvoke re-steps and writes restep records", steps: []func(*testing.T) []byte{interrupted, interrupted, done},
			wantCalls: []string{"step", "step", "step", "commit-records"}, wantActions: []string{shedrun.SettleRestep, shedrun.SettleRestep}, wantExit: ExitDone,
		},
		{
			name: "a status showing a goto entry re-steps with no note and no park", steps: []func(*testing.T) []byte{blocked, done},
			statuses:  []shedengine.Status{gotoMoved, driveStatusFor(t, done(t))},
			wantCalls: []string{"step", "step", "commit-records"}, wantActions: []string{shedrun.SettleMoved}, wantExit: ExitDone,
		},
		{
			name: "a status showing running exits with a running-exit record", steps: []func(*testing.T) []byte{blocked},
			statuses:  []shedengine.Status{{State: shedengine.StateRunning, CurrentProducer: "Build"}},
			wantCalls: []string{"step"}, wantActions: []string{shedrun.SettleRunningExit}, wantExit: ExitRunningElsewhere,
		},
		{
			name: "a run lock held by another process exits with a running-exit record", steps: []func(*testing.T) []byte{blocked}, runLockHeld: true,
			wantCalls: []string{"step"}, wantActions: []string{shedrun.SettleRunningExit}, wantExit: ExitRunningElsewhere,
		},
		{
			name: "a pause covering the slug holds the re-step until it lifts", steps: []func(*testing.T) []byte{interrupted, done}, pauseCovered: []bool{true},
			wantCalls: []string{"step", "hold", "step", "commit-records"}, wantActions: []string{shedrun.SettleRestep}, wantExit: ExitDone,
		},
		{
			name:  "no arbiter: a returned tackler resume hands back with no arbiter call",
			steps: []func(*testing.T) []byte{blocked}, openKey: &blockedKey, openTackler: "tackler/1", openApplied: true, noArbiter: true,
			wantCalls:   []string{"step"},
			wantActions: []string{shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerParent},
			wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{1: {"no arbiter is wired: hand back"}},
		},
		{
			name:  "no arbiter: a tackler escalate hands back and the stop report's question names the case brief",
			steps: []func(*testing.T) []byte{transientFailure}, tacklerReturns: tacklerOutcome(TacklerVerdictEscalate, 1), noArbiter: true,
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{2: {"no stronger agent is wired; read its case brief at tackler/1/case-brief.md"}},
		},
		{
			name:  "no hand-over seam: a blocked stop whose last step ran another build goes to the tackler with no successor spawned",
			steps: []func(*testing.T) []byte{blocked}, buildChanged: true, noHandOver: true, tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "no tamper seam: a tackler resume is consumed with no snapshot taken and no tampered cause",
			steps: []func(*testing.T) []byte{transientFailure, done}, tacklerReturns: tacklerOutcome(TacklerVerdictResume, 1), noTamper: true,
			currentSnap: WorktreeSnapshot{Head: "b"}, attemptSnap: WorktreeSnapshot{Head: "a"},
			wantCalls:   []string{"step", "tackler", "consume:tackler/1", "step", "commit-records"},
			wantActions: []string{shedrun.SettleSpawn, shedrun.SettleRestep}, wantSettlers: []string{shedrun.SettlerTackler, shedrun.SettlerTackler}, wantReports: 1, wantExit: ExitDone,
		},
		{
			name:      "no commit seam: a done run exits with no commit",
			steps:     []func(*testing.T) []byte{done},
			noCommit:  true,
			wantCalls: []string{"step"}, wantExit: ExitDone,
		},
		{
			name:  "a status moved to a blocked landing halt hands back with no tackler, arbiter or hand-over call",
			steps: []func(*testing.T) []byte{blocked}, statusSeq: []shedengine.Status{finalizeCapStatus}, handsBack: true, buildChanged: true, escalation: true,
			wantCalls: []string{"step"}, wantActions: []string{shedrun.SettleMoved, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerGoRule, shedrun.SettlerParent},
			wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{1: {"only the orch's resume lifts it"}},
		},
		{
			name:  "no hand-back check: a status moved to a blocked landing halt goes to the tackler",
			steps: []func(*testing.T) []byte{blocked}, statusSeq: []shedengine.Status{finalizeCapStatus}, tacklerReturns: tacklerOutcome(TacklerVerdictHandBack, 1),
			wantCalls:   []string{"step", "tackler", "snapshot", "snapshot"},
			wantActions: []string{shedrun.SettleMoved, shedrun.SettleSpawn, shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerGoRule, shedrun.SettlerTackler, shedrun.SettlerParent},
			wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
		{
			name:  "a blocked start the check refuses hands back quoting the refusal and steps nothing",
			steps: []func(*testing.T) []byte{}, initialStatus: &blockedStatus, startCheck: true, startRefusal: startRefusal,
			wantCalls: []string{"start-check:Build"}, wantActions: []string{shedrun.SettleHandBack}, wantSettlers: []string{shedrun.SettlerParent},
			wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack, wantReportHas: map[int][]string{1: {startRefusal}},
		},
		{
			name:  "a blocked start the check admits steps as usual",
			steps: []func(*testing.T) []byte{done}, initialStatus: &blockedStatus, startCheck: true,
			wantCalls: []string{"start-check:Build", "step", "commit-records"}, wantExit: ExitDone,
		},
		{
			name:  "a blocked start whose check fails hands back quoting the error and steps nothing",
			steps: []func(*testing.T) []byte{}, initialStatus: &blockedStatus, startCheck: true, startErr: errors.New("parent unreadable"),
			wantCalls: []string{"start-check:Build"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 1, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
			wantReportHas: map[int][]string{1: {"parent unreadable"}},
		},
		{
			name:  "an awaiting start runs no start check",
			steps: []func(*testing.T) []byte{done}, initialStatus: &awaitingStatus, startCheck: true, startRefusal: startRefusal,
			wantCalls: []string{"step", "commit-records"}, wantExit: ExitDone,
		},
		{
			name:  "a start with no status file runs no start check",
			steps: []func(*testing.T) []byte{done}, startCheck: true, startRefusal: startRefusal,
			wantCalls: []string{"step", "commit-records"}, wantExit: ExitDone,
		},
		{
			name:  "a restart with an open attempt resumes it and runs no start check",
			steps: []func(*testing.T) []byte{}, initialStatus: &blockedStatus, restartAttempt: true, openKey: &blockedKey, openTackler: "tackler/1",
			startCheck: true, startRefusal: startRefusal,
			tacklerReturns: func() TacklerEnvelope {
				envelope := tacklerOutcome(TacklerVerdictHandBack, 1)
				envelope.AttemptDir = "reuse"
				return envelope
			}(),
			wantCalls: []string{"tackler", "snapshot", "snapshot"}, wantActions: []string{shedrun.SettleHandBack}, wantReports: 2, wantParked: true, wantHandBack: true, wantExit: ExitHandBack,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.onJudge != nil && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("permission bits do not stop a read or an append on Windows or as root")
			}
			root := t.TempDir()
			settlePath := filepath.Join(root, "run", "settle-records.jsonl")
			for _, record := range tt.settleSeed {
				if err := AppendSettleRecord(settlePath, record); err != nil {
					t.Fatalf("seed settle record: %v", err)
				}
			}
			markerPath := filepath.Join(root, "scratch", "driver-parked")
			var calls, order, lines []string
			var notified int
			var filedNotes []ArbiterNote
			var recordedHalts []shedengine.HaltFacts
			stepsTaken := 0
			statusReads := 0
			pauseAnswers := slices.Clone(tt.pauseCovered)
			reports := 0
			envelopes := 0

			openTackler := tt.openTackler
			if tt.restartAttempt {
				openTackler = filepath.Join(root, "tackler", "1")
				envelopePath := filepath.Join(root, "restart-envelope.json")
				if err := os.WriteFile(envelopePath, blocked(t), 0o644); err != nil {
					t.Fatalf("write the open attempt's stop envelope: %v", err)
				}
				attempt := TacklerAttempt{Number: 1, StopKey: blockedKey, EnvelopePath: envelopePath}
				if err := WriteTacklerAttempt(openTackler, attempt); err != nil {
					t.Fatalf("write the open attempt: %v", err)
				}
			}
			arbiterEnvelopePath := ""
			if tt.restartArbiter {
				arbiterEnvelopePath = filepath.Join(root, "restart-arbiter-envelope.json")
				if err := os.WriteFile(arbiterEnvelopePath, awaiting("")(t), 0o644); err != nil {
					t.Fatalf("write the open arbiter attempt's stop envelope: %v", err)
				}
			}

			waitPath := filepath.Join(root, "scratch", "drive-wait.json")
			if tt.seedWait {
				if err := state.WriteJSON(waitPath, driveWaitLock(waitPath), DriveWait{Producer: "Old"}); err != nil {
					t.Fatalf("seed the wait record: %v", err)
				}
			}
			// The clock advances by each wait, so a record that restarted its start time would differ.
			var waited time.Duration
			var stepWaits []bool
			checkWait := func() bool {
				record, found, err := state.ReadJSON[DriveWait](waitPath, driveWaitLock(waitPath))
				if err != nil {
					t.Errorf("read the wait record: %v", err)
				}
				want := DriveWait{Producer: "Run-Shed", Class: string(shedengine.TransientGitTransport), Since: driveTestEpoch}
				if found && !tt.seedWait && record != want {
					t.Errorf("wait record = %+v; want %+v", record, want)
				}
				return found
			}

			deps := Deps{
				RunID:              "run-1",
				WaitRecordPath:     waitPath,
				NetworkWaitCeiling: 5 * time.Minute,
				Step: func(ctx context.Context, attempt string) ([]byte, error) {
					stepWaits = append(stepWaits, checkWait())
					if stepsTaken >= len(tt.steps) {
						t.Fatalf("Step called %d times; the row scripts %d", stepsTaken+1, len(tt.steps))
					}
					label := "step"
					if attempt != "" {
						label += ":" + attempt
					}
					calls = append(calls, label)
					raw := tt.steps[stepsTaken](t)
					stepsTaken++
					return raw, nil
				},
				Goto: func(ctx context.Context, target string) error {
					calls = append(calls, "goto:"+target)
					return nil
				},
				ReadStatus: func() (shedengine.Status, bool, error) {
					if stepsTaken == 0 {
						if tt.initialStatus == nil {
							return shedengine.Status{}, false, nil
						}
						return *tt.initialStatus, true, nil
					}
					if len(tt.statusSeq) > 0 {
						statusReads++
						return tt.statusSeq[min(statusReads, len(tt.statusSeq))-1], true, nil
					}
					if tt.waitMovesTo != nil && slices.ContainsFunc(calls, func(call string) bool { return strings.HasPrefix(call, "wait:") }) {
						return *tt.waitMovesTo, true, nil
					}
					if len(tt.statuses) > 0 {
						return tt.statuses[min(stepsTaken, len(tt.statuses))-1], true, nil
					}
					return driveStatusFor(t, tt.steps[stepsTaken-1](t)), true, nil
				},
				RunLockHeld: func() (bool, error) { return tt.runLockHeld, nil },
				SaveEnvelope: func(raw []byte) (string, error) {
					envelopes++
					path := filepath.Join(root, "drive-reports", fmt.Sprintf("envelope-%d.json", len(raw)))
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						return "", err
					}
					return path, os.WriteFile(path, raw, 0o644)
				},
				SettlePath:  settlePath,
				FrictionDir: "/loom-friction",
				Pause: func(time.Time) (pauserecord.Coverage, error) {
					if len(pauseAnswers) == 0 {
						return pauserecord.Coverage{}, nil
					}
					covered := pauseAnswers[0]
					pauseAnswers = pauseAnswers[1:]
					return pauserecord.Coverage{Covered: covered}, nil
				},
				PauseHold: func(context.Context) error {
					calls = append(calls, "hold")
					return nil
				},
				NewReportPath: func() string {
					reports++
					return filepath.Join(root, "drive-reports", fmt.Sprintf("report-%d.md", reports))
				},
				HandBack: HandBackDeps{
					Notify: func(_ Stop, line string) (bool, error) {
						notified++
						lines = append(lines, line)
						order = append(order, "notify")
						return tt.notifyErr == nil, tt.notifyErr
					},
					OrchRecorded: func() (bool, error) { return tt.orchRecorded, tt.orchRecordedErr },
					Park: func(reportPath string) error {
						if err := os.MkdirAll(filepath.Dir(markerPath), 0o755); err != nil {
							return err
						}
						return os.WriteFile(markerPath, []byte(reportPath), 0o644)
					},
					Now: func() time.Time { return driveTestEpoch },
				},
				Tackler: func(stop Stop, reportPath string) (TacklerEnvelope, error) {
					calls = append(calls, "tackler")
					envelope := tt.tacklerReturns
					if envelope.AttemptDir == "reuse" {
						envelope.AttemptDir = openTackler
					}
					return envelope, tt.tacklerErr
				},
				ConsumeTackler: func(attemptDir string) error {
					calls = append(calls, "consume:"+attemptDir)
					return tt.consumeErr
				},
				OpenAttempts: func(key StopKey) (string, string, bool, error) {
					if tt.openKey == nil || key != *tt.openKey {
						return "", "", false, nil
					}
					return openTackler, tt.openArbiter, tt.openApplied, nil
				},
				Now: func() time.Time { return driveTestEpoch.Add(waited) },
				Wait: func(_ context.Context, delay time.Duration) error {
					calls = append(calls, "wait:"+delay.String())
					if !checkWait() {
						t.Error("no wait record stands during a network wait")
					}
					waited += delay
					return tt.waitErr
				},
				CommitRecords: func() error {
					calls = append(calls, "commit-records")
					return nil
				},
				WriteFrictionNote: func(Stop) error {
					calls = append(calls, "note")
					return nil
				},
				Arbiter: &ArbiterSeam{
					EscalationPending: func(string) (bool, error) { return tt.escalation, nil },
					Judge: func(request ArbiterRequest) (ArbiterOutcome, error) {
						label := "arbiter:" + request.CaseBriefPath
						if request.HandBackPath != "" {
							label += " hand-back:" + request.HandBackPath
						}
						calls = append(calls, label)
						if _, err := os.ReadFile(request.EnvelopePath); err != nil {
							t.Errorf("the arbiter was handed an unreadable stop envelope: %v", err)
						}
						if tt.onJudge != nil {
							tt.onJudge(t, settlePath)
						}
						return tt.arbiterReturns, tt.arbiterErr
					},
					AttemptEnvelope: func(string) (string, error) {
						calls = append(calls, "attempt-envelope")
						return arbiterEnvelopePath, nil
					},
					FileNote: func(note ArbiterNote) error {
						calls = append(calls, "file-note:"+note.Slug)
						filedNotes = append(filedNotes, note)
						return tt.fileNoteErr
					},
				},
				RecordHalt: func(_ int, _ string, facts shedengine.HaltFacts) error {
					recordedHalts = append(recordedHalts, facts)
					return nil
				},
				HandOver: &HandOverSeam{
					OnDiskBuild: func() (buildvcs.Identity, error) {
						if tt.onDiskRunning {
							return buildvcs.Running(), nil
						}
						if tt.deployedInPause && slices.Contains(calls, "hold") {
							return buildvcs.Identity{Revision: "laterbuild1234567"}, nil
						}
						return buildvcs.Identity{Revision: "newbuild1234567"}, tt.onDiskErr
					},
					BuildChanged: func(buildvcs.Identity) bool { return tt.buildChanged },
					ReleaseLock: func() error {
						calls = append(calls, "release")
						order = append(order, "release")
						return nil
					},
					Executable: wiredExecutable,
					SpawnSuccessor: func(executable string) error {
						calls = append(calls, "spawn:"+executable)
						order = append(order, "spawn")
						return tt.spawnErr
					},
				},
				Tamper: &TamperSeam{
					Snapshot: func() (WorktreeSnapshot, error) {
						calls = append(calls, "snapshot")
						return tt.currentSnap, nil
					},
					AttemptSnapshot: func(string) (WorktreeSnapshot, error) {
						calls = append(calls, "snapshot")
						return tt.attemptSnap, nil
					},
				},
			}
			if tt.judgesFirst != "" {
				deps.Arbiter.JudgesFirst = func(producer, reason string) bool {
					return producer == tt.judgesFirst && strings.HasPrefix(reason, tt.judgesFirstReason)
				}
			}
			deps.Arbiter.TakesHandBack = tt.takesHandBack
			if tt.autonomy != "" {
				deps.Autonomy = func() (stopclass.Level, bool) { return tt.autonomy, true }
			}
			if tt.watched {
				deps.Watched = func() bool { return true }
			}
			if tt.noArbiter {
				deps.Arbiter = nil
			}
			if tt.noHandOver {
				deps.HandOver = nil
			}
			if tt.noTamper {
				deps.Tamper = nil
			}
			if tt.noCommit {
				deps.CommitRecords = nil
			}
			if tt.handsBack {
				deps.HandsBack = func(producer, reason string) bool {
					return producer == "Finalize" && strings.HasPrefix(reason, "landing stop: ")
				}
			}
			if tt.wake != nil {
				deps.CompletedWake = func(row string) (time.Time, bool, error) {
					if row != "Build" {
						t.Errorf("CompletedWake(%q); want the stop key's row, Build", row)
					}
					return tt.wake.at, !tt.wake.at.IsZero(), tt.wake.err
				}
			}
			if tt.startCheck {
				deps.StartCheck = func(row string) (string, error) {
					calls = append(calls, "start-check:"+row)
					return tt.startRefusal, tt.startErr
				}
			}

			exit, err := Run(context.Background(), deps)
			if !errors.Is(err, tt.wantRunErr) {
				t.Fatalf("Run() = %v; want %v", err, tt.wantRunErr)
			}

			if exit != tt.wantExit {
				t.Errorf("Run() exit = %q; want %q", exit, tt.wantExit)
			}
			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("seam calls = %q; want %q", calls, tt.wantCalls)
			}
			if tt.wantStepWaits != nil && !slices.Equal(stepWaits, tt.wantStepWaits) {
				t.Errorf("wait record standing at each step = %v; want %v", stepWaits, tt.wantStepWaits)
			}
			if _, err := os.Stat(waitPath); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("stat the wait record after Run = %v; want it removed", err)
			}
			if tt.onJudge != nil {
				permkit.Chmod(t, settlePath, 0o644)
			}
			records, err := ReadSettleRecords(settlePath)
			if err != nil {
				t.Fatalf("ReadSettleRecords: %v", err)
			}
			var gotActions []string
			for _, record := range records {
				gotActions = append(gotActions, record.Action)
			}
			if !slices.Equal(gotActions, tt.wantActions) {
				t.Errorf("settle actions = %q; want %q", gotActions, tt.wantActions)
			}
			if tt.wantSettlers != nil {
				var gotSettlers []string
				for _, record := range records {
					gotSettlers = append(gotSettlers, record.Settler)
				}
				if !slices.Equal(gotSettlers, tt.wantSettlers) {
					t.Errorf("settle settlers = %q; want %q", gotSettlers, tt.wantSettlers)
				}
			}
			for number, substrings := range tt.wantReportHas {
				report, err := os.ReadFile(filepath.Join(root, "drive-reports", fmt.Sprintf("report-%d.md", number)))
				if err != nil {
					t.Errorf("stop report %d: %v", number, err)
					continue
				}
				for _, substring := range substrings {
					if !strings.Contains(string(report), substring) {
						t.Errorf("stop report %d = %q; want it to hold %q", number, report, substring)
					}
				}
			}
			if tt.wantOrder != nil && !slices.Equal(order, tt.wantOrder) {
				t.Errorf("notice, release and spawn order = %q; want %q", order, tt.wantOrder)
			}
			if tt.wantBuild != "" {
				if last := records[len(records)-1]; last.Build != tt.wantBuild {
					t.Errorf("last settle record build = %q; want %q", last.Build, tt.wantBuild)
				}
			}
			if tt.wantClass != "" {
				if last := records[len(records)-1]; last.Class != string(tt.wantClass) {
					t.Errorf("last settle record class = %q; want %q", last.Class, tt.wantClass)
				}
			}
			if tt.wantHaltClass != "" {
				if len(recordedHalts) == 0 {
					t.Fatalf("no halt facts recorded on a history entry; want class %q", tt.wantHaltClass)
				}
				if last := recordedHalts[len(recordedHalts)-1]; last.Class != string(tt.wantHaltClass) || last.HaltsAtRow != tt.wantHaltsAtRow {
					t.Errorf("last halt facts class, halts at row = %q, %d; want %q, %d", last.Class, last.HaltsAtRow, tt.wantHaltClass, tt.wantHaltsAtRow)
				}
			}
			if !reflect.DeepEqual(filedNotes, tt.wantFiledNotes) {
				t.Errorf("board notes filed = %+v; want %+v", filedNotes, tt.wantFiledNotes)
			}
			if tt.wantRestepCommits != nil {
				var got []string
				for _, record := range records {
					if record.Action == shedrun.SettleRestep {
						got = record.Commits
					}
				}
				if !slices.Equal(got, tt.wantRestepCommits) {
					t.Errorf("re-step settle record commits = %q; want %q", got, tt.wantRestepCommits)
				}
			}
			if tt.wantHandBack {
				last := records[len(records)-1]
				if last.Action != shedrun.SettleHandBack || last.Settler != shedrun.SettlerParent {
					t.Errorf("last settle record = %+v; want a hand-back with settler %q", last, shedrun.SettlerParent)
				}
			}
			if reports != tt.wantReports {
				t.Errorf("stop reports taken = %d; want %d", reports, tt.wantReports)
			}
			if tt.wantNoEnvelope && envelopes != 0 {
				t.Errorf("stop envelopes saved = %d; want none", envelopes)
			}
			for i := 1; i <= tt.wantReports; i++ {
				if _, err := os.Stat(filepath.Join(root, "drive-reports", fmt.Sprintf("report-%d.md", i))); err != nil {
					t.Errorf("stop report %d is not on disk: %v", i, err)
				}
			}
			_, markerErr := os.Stat(markerPath)
			if parked := markerErr == nil; parked != tt.wantParked {
				t.Errorf("park marker present = %t; want %t (%v)", parked, tt.wantParked, markerErr)
			}
			if tt.wantParked {
				marker, err := os.ReadFile(markerPath)
				if err != nil || string(marker) != filepath.Join(root, "drive-reports", fmt.Sprintf("report-%d.md", reports)) {
					t.Errorf("park marker = %q (%v); want the last stop report's path", marker, err)
				}
			}
			if notified != tt.wantNotifies {
				t.Errorf("Notify reached %d times; want %d", notified, tt.wantNotifies)
			}
			if tt.wantLinesHold != nil && !slices.EqualFunc(lines, tt.wantLinesHold, strings.Contains) {
				t.Errorf("Notify lines = %q; want them to hold %q in order", lines, tt.wantLinesHold)
			}
			if tt.wantNotice != "" && !slices.Contains(lines, tt.wantNotice) {
				t.Errorf("Notify lines = %q; want one equal to %q", lines, tt.wantNotice)
			}
			if tt.wantNoNotice != "" {
				for _, line := range lines {
					if strings.Contains(line, tt.wantNoNotice) {
						t.Errorf("Notify line %q holds %q; want no such line", line, tt.wantNoNotice)
					}
				}
			}
		})
	}
}

func TestReadDriveWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	record := DriveWait{Producer: "Finalize", Class: string(shedengine.TransientGitTransport), Since: driveTestEpoch}
	tests := []struct {
		name string
		// content is written verbatim as the record when set, else record is written when seeded.
		content      string
		seeded       bool
		held         bool
		want         DriveWait
		wantStanding bool
		wantGone     bool
		wantErr      error
	}{
		{name: "NoRecordIsNotStanding"},
		{name: "ARecordUnderAHeldLockStands", seeded: true, held: true, want: record, wantStanding: true},
		{name: "ARecordWithTheLockFreeNamesADeadDriver", seeded: true, want: record, wantStanding: true, wantGone: true},
		{name: "AnUndecodableRecordReturnsItsError", content: "{", wantErr: state.ErrDecode},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			recordPath, lockPath := filepath.Join(dir, "drive-wait.json"), filepath.Join(dir, "driver.lock")
			if tt.seeded {
				if err := state.WriteJSON(recordPath, driveWaitLock(recordPath), record); err != nil {
					t.Fatalf("seed the wait record: %v", err)
				}
			}
			if tt.content != "" {
				if err := os.WriteFile(recordPath, []byte(tt.content), 0o644); err != nil {
					t.Fatalf("seed the wait record: %v", err)
				}
			}
			if tt.held {
				held, acquired, err := lock.TryAcquireWriteLock(lockPath)
				if err != nil || !acquired {
					t.Fatalf("take the driver lock: acquired %t, %v", acquired, err)
				}
				t.Cleanup(func() { _ = held.Release() })
			}

			got, standing, gone, err := ReadDriveWait(recordPath, lockPath)

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("ReadDriveWait() error = %v; want %v", err, tt.wantErr)
			}
			if got != tt.want || standing != tt.wantStanding || gone != tt.wantGone {
				t.Errorf("ReadDriveWait() = %+v, standing %t, gone %t; want %+v, %t, %t", got, standing, gone, tt.want, tt.wantStanding, tt.wantGone)
			}
		})
	}
}

// TestGoDriver_Wait pins the real-clock branch of the wait before a re-step.
// Every production driver takes that branch, since none wires Deps.Wait.
func TestGoDriver_Wait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	ended, end := context.WithCancel(context.Background())
	end()
	tests := []struct {
		name  string
		ctx   context.Context
		delay time.Duration
		want  error
	}{
		{"a context that has ended returns its error without waiting the delay", ended, time.Hour, context.Canceled},
		{"a delay that elapses returns nil", context.Background(), time.Nanosecond, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := &goDriver{deps: Deps{RunID: "run-1"}}
			if err := d.wait(tt.ctx, tt.delay); !errors.Is(err, tt.want) {
				t.Errorf("wait(%v) = %v; want %v", tt.delay, err, tt.want)
			}
		})
	}
}

// TestDriveVerb pins the driver lock around a driver: a lock held past the grace refuses with the recipe's refusal and touches nothing, a lock released within the grace is taken, a lock directory that cannot be created ends the recipe's retry clause, a free lock clears the stale files, runs once and prints the run's fields, and a run that released the lock early for a hand-over leaves it free with no double release.
func TestDriveVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const refusal = "test: a driver already drives this run; way forward: transient, the live driver settles it"
	const retryClause = "re-run the test verb"

	tests := []struct {
		name     string
		holdLock bool
		// holdBriefly releases the held lock shortly after the verb starts, as a momentary probe does.
		holdBriefly  bool
		blockLockDir bool
		releaseEarly bool
		wantCode     int
		wantRuns     int
		// wantStale is true when the stale files must still exist afterwards.
		wantStale bool
		wantText  string
	}{
		{name: "a held lock refuses with the recipe's refusal, never runs and leaves the stale files", holdLock: true, wantCode: 1, wantRuns: 0, wantStale: true, wantText: refusal},
		{name: "a lock released within the grace is taken and the driver runs", holdLock: true, holdBriefly: true, wantCode: 0, wantRuns: 1, wantText: `"drove":true`},
		{name: "a lock directory that cannot be created ends in the retry clause", blockLockDir: true, wantCode: 1, wantRuns: 0, wantStale: true, wantText: "way forward: transient, " + retryClause},
		{name: "a free lock removes the stale files, runs once, prints the run's fields and leaves the lock free", wantCode: 0, wantRuns: 1, wantText: `"drove":true`},
		{name: "a run that released early for a hand-over leaves the lock free with no double release", releaseEarly: true, wantCode: 0, wantRuns: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			lockPath := filepath.Join(root, "scratch", "driver.lock")
			stale := []string{filepath.Join(root, "driver-parked"), filepath.Join(root, "resume-report")}
			for _, path := range stale {
				if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
					t.Fatalf("seed stale file: %v", err)
				}
			}
			if tt.blockLockDir {
				blocker := filepath.Join(root, "blocker")
				if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
					t.Fatalf("seed the blocking file: %v", err)
				}
				lockPath = filepath.Join(blocker, "driver.lock")
			}
			if tt.holdLock {
				if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
					t.Fatalf("create lock directory: %v", err)
				}
				held, acquired, err := lock.TryAcquireWriteLock(lockPath)
				if err != nil || !acquired {
					t.Fatalf("test could not take the driver lock: acquired %t, %v", acquired, err)
				}
				t.Cleanup(func() { _ = held.Release() })
				if tt.holdBriefly {
					go func() {
						time.Sleep(20 * time.Millisecond)
						_ = held.Release()
					}()
				}
			}

			runs := 0
			var out strings.Builder
			code := DriveVerb(&out, DriveLock{Path: lockPath, Stale: stale, Refusal: refusal, RetryClause: retryClause}, func(release func() error) (map[string]any, error) {
				runs++
				if tt.releaseEarly {
					if err := release(); err != nil {
						t.Errorf("early release = %v; want nil", err)
					}
				}
				return map[string]any{"drove": true}, nil
			})

			if code != tt.wantCode {
				t.Errorf("DriveVerb() = %d; want %d (%s)", code, tt.wantCode, out.String())
			}
			if runs != tt.wantRuns {
				t.Errorf("run called %d times; want %d", runs, tt.wantRuns)
			}
			if tt.wantText != "" && !strings.Contains(out.String(), tt.wantText) {
				t.Errorf("output = %q; want it to hold %q", out.String(), tt.wantText)
			}
			for _, path := range stale {
				_, err := os.Stat(path)
				if exists := err == nil; exists != tt.wantStale {
					t.Errorf("stale file %s exists = %t; want %t", path, exists, tt.wantStale)
				}
			}
			if !tt.holdLock && !tt.blockLockDir {
				probe, acquired, err := lock.TryAcquireWriteLock(lockPath)
				if err != nil || !acquired {
					t.Fatalf("driver lock is still held after the verb: acquired %t, %v", acquired, err)
				}
				_ = probe.Release()
			}
		})
	}
}
