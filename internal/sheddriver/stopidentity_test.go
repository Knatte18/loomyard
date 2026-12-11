// stopidentity_test.go pins the driver's stop identities and halt facts over fake seams and a temp run directory:
// a restarted driver keeps or opens an identity as the stop record says.
// Every hand-back records its class, verdict, halt count and key on the stop record or the halt's entry.
// Every hand-back also stamps its notice.
// The third stop at a row is a knock-off whoever settled the first two.

package sheddriver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// haltRun is one driver run at the Build row of a run directory under root.
// steps is how many steps it scripts, each ending in envelope.
// A nil envelope is an error with no kind, which leaves no history entry.
// initial is the status before the first step, nil for none; after a step the run shows after, nil for haltFailedStatus.
// startRefusal, when set, refuses a blocked start, which hands back with no step.
// The other fields wire or break one seam each; stopPaths, when set, moves the stop record, which is then not read back.
type haltRun struct {
	steps        int
	initial      *shedengine.Status
	startRefusal string
	level        stopclass.Level
	// unread makes the level not read: the Autonomy seam answers level with read false.
	unread bool
	// overrides are the cell overrides the Autonomy seam reads with the level.
	overrides map[stopclass.Cell]stopclass.Override

	envelope []byte
	after    *shedengine.Status
	// envelopes, when set, is the envelope each step ends in, in order, in place of envelope.
	envelopes [][]byte
	// afters, when set, is the status after each step, the last repeating, in place of after.
	afters []shedengine.Status
	// boardSync, when set, is wired as the board sync seam.
	boardSync func() error
	// transientLandingHalt, when set, is wired as the check of a transient landing-halt kind.
	transientLandingHalt   func(kind string) bool
	arbiter                *ArbiterSeam
	handOver               *HandOverSeam
	completedWake          func(row string) (time.Time, bool, error)
	openAttemptsErr        error
	preconditionHasNoEntry bool
	stopPaths              *StopRecordPaths
	recordHaltErr          error
	unwiredHaltSeams       bool
	// stepErrs, when set, fails each step whose entry is not nil, in order, in place of its envelope.
	stepErrs []error
	// statusErrAfterStep, when set, fails every status read once the last scripted step has run.
	statusErrAfterStep error
	// onStartCheck, when set, runs as the start check refuses.
	onStartCheck func()
	// unreadableSettle skips reading the settle records back, which leaves the outcome without them.
	unreadableSettle bool
	// wantExit is how the driver must end; empty is a hand-back.
	wantExit Exit
}

// haltRecording is one RecordHalt call.
type haltRecording struct {
	index int
	row   string
	facts shedengine.HaltFacts
}

// haltOutcome is what one haltRun left.
// It holds the notices, the stop each was sent at, the RecordHalt calls, the stop record and the settle records.
type haltOutcome struct {
	lines      []string
	stops      []Stop
	recordings []haltRecording
	record     shedrun.StopRecord
	settle     []SettleRecord
	// recorded is every record the RecordSettlement seam received, in order.
	recorded []SettleRecord
}

// haltFailedStatus is the run after a step that failed at Build before it wrote a history entry.
var haltFailedStatus = shedengine.Status{
	State: shedengine.StateFailed, CurrentProducer: "Build", Error: "the agent never became ready",
	History: []shedengine.HistoryEntry{{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)}},
}

// haltBlockedStatus is the run halted at Build, its Stuck the last history entry.
var haltBlockedStatus = shedengine.Status{
	State: shedengine.StateBlocked, CurrentProducer: "Build",
	History: []shedengine.HistoryEntry{
		{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)},
		{Producer: "Build", Outcome: shedengine.Stuck, At: driveTestEpoch.Add(time.Second).Format(time.RFC3339)},
	},
}

// haltStopPaths returns the stop record paths of the run directory under root.
func haltStopPaths(root string) StopRecordPaths {
	return StopRecordPaths{Path: filepath.Join(root, "run", "go-stop.json"), LockPath: filepath.Join(root, "locks", "go-stop.json.lock")}
}

// driveHaltRun runs the driver once over run, in the run directory under root, and returns what it left.
func driveHaltRun(t *testing.T, root string, run haltRun) haltOutcome {
	t.Helper()
	var outcome haltOutcome
	stepsTaken, reports := 0, 0
	failure := driveEnvelopeJSON(t, map[string]any{"ok": false, "error": "the agent never became ready"},
		map[string]any{"state": "failed", "current_producer": "Build", "history_length": 1})
	if run.envelope != nil {
		failure = run.envelope
	}
	after := haltFailedStatus
	if run.after != nil {
		after = *run.after
	}
	wantExit := run.wantExit
	if wantExit == "" {
		wantExit = ExitHandBack
	}
	stopPaths := haltStopPaths(root)
	if run.stopPaths != nil {
		stopPaths = *run.stopPaths
	}
	settlePath := filepath.Join(root, "run", "go-settle.jsonl")
	deps := Deps{
		RunID: "run-1",
		Step: func(context.Context, string) ([]byte, error) {
			if stepsTaken >= run.steps {
				t.Fatalf("Step called %d times; the run scripts %d", stepsTaken+1, run.steps)
			}
			stepsTaken++
			if len(run.stepErrs) > 0 && run.stepErrs[stepsTaken-1] != nil {
				return nil, run.stepErrs[stepsTaken-1]
			}
			if len(run.envelopes) > 0 {
				return run.envelopes[stepsTaken-1], nil
			}
			return failure, nil
		},
		ReadStatus: func() (shedengine.Status, bool, error) {
			if run.statusErrAfterStep != nil && stepsTaken > 0 && stepsTaken == run.steps {
				return shedengine.Status{}, false, run.statusErrAfterStep
			}
			if stepsTaken > 0 && len(run.afters) > 0 {
				return run.afters[min(stepsTaken, len(run.afters))-1], true, nil
			}
			if stepsTaken > 0 {
				return after, true, nil
			}
			if run.initial == nil {
				return shedengine.Status{}, false, nil
			}
			return *run.initial, true, nil
		},
		RunLockHeld: func() (bool, error) { return false, nil },
		SaveEnvelope: func(raw []byte) (string, error) {
			path := filepath.Join(root, "envelopes", fmt.Sprintf("envelope-%d.json", stepsTaken))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return "", err
			}
			return path, os.WriteFile(path, raw, 0o644)
		},
		SettlePath:       settlePath,
		RecordSettlement: func(record SettleRecord) { outcome.recorded = append(outcome.recorded, record) },
		Pause:            func(time.Time) (pauserecord.Coverage, error) { return pauserecord.Coverage{}, nil },
		PauseHold:        func(context.Context) error { return nil },
		NewReportPath: func() string {
			reports++
			return filepath.Join(root, "reports", fmt.Sprintf("report-%d.md", reports))
		},
		HandBack: HandBackDeps{
			Notify: func(stop Stop, line string) (bool, error) {
				outcome.stops = append(outcome.stops, stop)
				outcome.lines = append(outcome.lines, line)
				return true, nil
			},
			OrchRecorded: func() (bool, error) { return true, nil },
			Park:         func(string) error { return nil },
			Now:          func() time.Time { return driveTestEpoch },
		},
		Tackler: func(Stop, string) (TacklerEnvelope, error) {
			t.Fatal("the tackler was called; no stop of this test reaches it")
			return TacklerEnvelope{}, nil
		},
		ConsumeTackler: func(string) error { return nil },
		OpenAttempts:   func(StopKey) (string, string, bool, error) { return "", "", false, run.openAttemptsErr },
		Now:            func() time.Time { return driveTestEpoch },
		StopRecord:     stopPaths,
		Autonomy: func() stopclass.Reading {
			return stopclass.Reading{Level: run.level, Read: !run.unread, Overrides: run.overrides}
		},
		RecordHalt: func(index int, row string, facts shedengine.HaltFacts) error {
			outcome.recordings = append(outcome.recordings, haltRecording{index: index, row: row, facts: facts})
			return run.recordHaltErr
		},
		Arbiter:                       run.arbiter,
		HandOver:                      run.handOver,
		CompletedWake:                 run.completedWake,
		PreconditionHaltsLeaveNoEntry: run.preconditionHasNoEntry,
		BoardSync:                     run.boardSync,
		TransientLandingHalt:          run.transientLandingHalt,
	}
	if run.unwiredHaltSeams {
		deps.Autonomy, deps.RecordHalt = nil, nil
	}
	if run.startRefusal != "" {
		deps.StartCheck = func(string) (string, error) {
			if run.onStartCheck != nil {
				run.onStartCheck()
			}
			return run.startRefusal, nil
		}
	}
	if exit, err := Run(context.Background(), deps); err != nil || exit != wantExit {
		t.Fatalf("Run() = (%q, %v); want %q", exit, err, wantExit)
	}
	if stepsTaken != run.steps {
		t.Errorf("steps taken = %d; want %d", stepsTaken, run.steps)
	}
	if run.stopPaths == nil {
		record, found, err := state.ReadJSON[shedrun.StopRecord](stopPaths.Path, stopPaths.LockPath)
		if err != nil || !found {
			t.Fatalf("read the stop record = (found %t, %v); want it written", found, err)
		}
		outcome.record = record
	}
	if run.unreadableSettle {
		return outcome
	}
	var err error
	outcome.settle, err = ReadSettleRecords(settlePath)
	if err != nil {
		t.Fatalf("ReadSettleRecords: %v", err)
	}
	return outcome
}

// seedHaltRecords writes the stop record and the settle records an earlier driver left in the run directory under root.
func seedHaltRecords(t *testing.T, root string, record *shedrun.StopRecord, settle []SettleRecord) {
	t.Helper()
	if record != nil {
		paths := haltStopPaths(root)
		if err := state.WriteJSON(paths.Path, paths.LockPath, *record); err != nil {
			t.Fatalf("seed the stop record: %v", err)
		}
	}
	for _, r := range settle {
		if err := AppendSettleRecord(filepath.Join(root, "run", "go-settle.jsonl"), r); err != nil {
			t.Fatalf("seed a settle record: %v", err)
		}
	}
}

// checkHandBackStamp pins that the hand-back's one notice ends with the four facts the stop record holds.
// It also pins that the stop handed to the notify seam carries that stamp and the halt key.
func checkHandBackStamp(t *testing.T, outcome haltOutcome) {
	t.Helper()
	facts := outcome.record.Stop.Facts
	want := fmt.Sprintf("; class: %s; settle: %s; halts_at_row: %d; halt: %s", facts.Class, facts.Settle, facts.HaltsAtRow, facts.Halt)
	if len(outcome.lines) != 1 || !strings.HasSuffix(outcome.lines[0], want) {
		t.Errorf("hand-back notices = %q; want one ending in %q", outcome.lines, want)
	}
	if len(outcome.stops) != 1 || outcome.stops[0].HaltStamp != want || outcome.stops[0].HaltKey != facts.Halt {
		t.Errorf("notified stops = %+v; want one with halt stamp %q and halt key %q", outcome.stops, want, facts.Halt)
	}
}

// haltStatus is a run at Build in state, its history a done Plan followed by entries at Build of the given outcomes.
func haltStatus(state shedengine.State, outcomes ...shedengine.Outcome) *shedengine.Status {
	status := shedengine.Status{State: state, CurrentProducer: "Build", History: []shedengine.HistoryEntry{{Producer: "Plan", Outcome: shedengine.Done, At: driveTestEpoch.Format(time.RFC3339)}}}
	for i, outcome := range outcomes {
		status.History = append(status.History, shedengine.HistoryEntry{Producer: "Build", Outcome: outcome, At: driveTestEpoch.Add(time.Duration(i+1) * time.Second).Format(time.RFC3339)})
	}
	return &status
}

// handsOnArbiter is an arbiter that answers the eligibility and budget readings given and hands every stop it judges on.
func handsOnArbiter(pending, budget bool, budgetErr error) *ArbiterSeam {
	return &ArbiterSeam{
		EscalationPending: func(string) (bool, error) { return pending, nil },
		BudgetEscalation:  func(string) (bool, error) { return budget, budgetErr },
		Judge: func(ArbiterRequest) (ArbiterOutcome, error) {
			return ArbiterOutcome{Verdict: "hand-on", Role: arbiterTestRole, Reason: "because", Attempt: 1, AttemptDir: "arbiter/1", VerdictPath: "arbiter/1/verdict.yaml"}, nil
		},
	}
}

// awaitsOperatorArbiter is a hands-on arbiter at a budget escalation its Bouncer recorded as the operator's alone.
func awaitsOperatorArbiter() *ArbiterSeam {
	seam := handsOnArbiter(true, true, nil)
	seam.AwaitsOperator = func(string) (bool, error) { return true, nil }
	return seam
}

// newerBuildSeam is a hand-over seam that reads a changed build.
// readableOnce makes the on-disk build unreadable after its first reading.
func newerBuildSeam(readableOnce bool) *HandOverSeam {
	reads := 0
	return &HandOverSeam{
		OnDiskBuild: func() (buildvcs.Identity, error) {
			reads++
			if readableOnce && reads > 1 {
				return buildvcs.Identity{}, errors.New("the executable is gone")
			}
			return buildvcs.Identity{Revision: "abc123"}, nil
		},
		BuildChanged:   func(buildvcs.Identity) bool { return true },
		ReleaseLock:    func() error { return nil },
		SpawnSuccessor: func(string) error { return nil },
	}
}

// TestGoDriver_HandBackClassOfAStop pins the class a stop takes for each kind of stop the driver tells apart.
// It also pins what that class records and counts at the row.
// A stop outside the settlement table records and stamps nothing.
func TestGoDriver_HandBackClassOfAStop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	envelope := func(top, loop map[string]any) []byte {
		loop["current_producer"] = "Build"
		return driveEnvelopeJSON(t, top, loop)
	}
	awaitingEnvelope := envelope(map[string]any{"ok": true, "state": "awaiting"}, map[string]any{"state": "awaiting", "history_length": 2})
	awaiting := haltStatus(shedengine.StateAwaiting, shedengine.Awaiting)
	failedProducer := envelope(map[string]any{"ok": false, "kind": "producer", "error": "boom"}, map[string]any{"state": "failed", "history_length": 1})
	blocked := haltStatus(shedengine.StateBlocked, shedengine.Stuck)

	tests := []struct {
		name         string
		level        stopclass.Level
		unread       bool
		overrides    map[stopclass.Cell]stopclass.Override
		envelope     []byte
		status       *shedengine.Status
		arbiter      *ArbiterSeam
		readableOnce bool
		handOver     bool
		wantExit     Exit
		wantClass    stopclass.Class
		// wantSettle is empty for a stop that records no facts.
		wantSettle string
		wantHalts  int
		wantIndex  *int
	}{
		{name: "a review escalation the arbiter hands on", envelope: awaitingEnvelope, status: awaiting, arbiter: handsOnArbiter(true, false, nil),
			wantClass: stopclass.ClassReviewEscalation, wantSettle: "orch", wantHalts: 1, wantIndex: historyIndex(1)},
		{name: "a budget escalation", envelope: awaitingEnvelope, status: awaiting, arbiter: handsOnArbiter(false, true, nil),
			wantClass: stopclass.ClassBudgetEscalation, wantSettle: "orch", wantHalts: 1, wantIndex: historyIndex(1)},
		{name: "a budget escalation the arbiter admits keeps its cause's class", envelope: awaitingEnvelope, status: awaiting, arbiter: handsOnArbiter(true, true, nil),
			wantClass: stopclass.ClassBudgetEscalation, wantSettle: "orch", wantHalts: 1, wantIndex: historyIndex(1)},
		{name: "an escalation only the operator settles reaches the operator at full autonomy", level: stopclass.LevelFull,
			overrides: map[stopclass.Cell]stopclass.Override{{Action: stopclass.ActionAcceptHeld, Level: stopclass.LevelFull}: {Verdict: stopclass.VerdictHeld}},
			envelope:  awaitingEnvelope, status: awaiting, arbiter: awaitsOperatorArbiter(),
			wantClass: stopclass.ClassOperatorStep, wantSettle: "operator", wantHalts: 1, wantIndex: historyIndex(1)},
		{name: "an escalation only the operator settles takes the operator-step class at a level that does not read", unread: true, envelope: awaitingEnvelope, status: awaiting, arbiter: awaitsOperatorArbiter(),
			wantClass: stopclass.ClassOperatorStep, wantSettle: "orch", wantHalts: 1, wantIndex: historyIndex(1)},
		{name: "below full autonomy such an escalation keeps its cause's class", level: stopclass.LevelHalts, envelope: awaitingEnvelope, status: awaiting, arbiter: awaitsOperatorArbiter(),
			wantClass: stopclass.ClassBudgetEscalation, wantSettle: "orch", wantHalts: 1, wantIndex: historyIndex(1)},
		{name: "an awaiting stop that is no escalation is a wait by design", envelope: awaitingEnvelope, status: awaiting, arbiter: handsOnArbiter(false, false, nil), wantIndex: historyIndex(1)},
		{name: "an unreadable escalation cause reads as no budget escalation", envelope: awaitingEnvelope, status: awaiting, arbiter: handsOnArbiter(false, true, errors.New("unreadable")), wantIndex: historyIndex(1)},
		{name: "an awaiting stop whose facts cannot be read is unnamed and counts", envelope: awaitingEnvelope, status: awaiting,
			arbiter:   &ArbiterSeam{EscalationPending: func(string) (bool, error) { return false, errors.New("eligibility unreadable") }},
			wantClass: stopclass.ClassUnnamed, wantSettle: "orch", wantHalts: 1, wantIndex: historyIndex(1)},
		{name: "an ownership error", level: stopclass.LevelHalts,
			envelope: envelope(map[string]any{"ok": false, "kind": "ownership", "error": "owned elsewhere"}, map[string]any{"state": "failed", "history_length": 1}),
			status:   &haltFailedStatus, wantClass: stopclass.ClassOwnerHalt, wantSettle: "operator", wantHalts: 1},
		{name: "a paused run", envelope: envelope(map[string]any{"ok": true, "state": "paused", "reason": "pause requested"}, map[string]any{"state": "paused", "history_length": 1}),
			status: haltStatus(shedengine.StatePaused), wantClass: stopclass.ClassPause, wantSettle: "orch"},
		{name: "a landing halt", envelope: envelope(map[string]any{"ok": true, "state": "blocked"}, map[string]any{"state": "blocked", "history_length": 2, "hand_back": true}),
			status: blocked, wantClass: stopclass.ClassLanding, wantSettle: "orch", wantHalts: 1, wantIndex: historyIndex(1)},
		{name: "a hand-over to a newer build counts no halt", envelope: failedProducer, status: &haltFailedStatus, handOver: true, wantExit: ExitHandOver,
			wantClass: stopclass.ClassStaleBuild, wantSettle: "orch"},
		{name: "a hand-over of a network failure is a stale build too", status: &haltFailedStatus, handOver: true, wantExit: ExitHandOver,
			envelope:  envelope(map[string]any{"ok": false, "kind": "bootstrap", "transient": string(shedengine.TransientGitTransport), "error": "fetch failed"}, map[string]any{"state": "failed", "history_length": 1}),
			wantClass: stopclass.ClassStaleBuild, wantSettle: "orch"},
		{name: "a hand-over that cannot read the build counts the stop", envelope: failedProducer, status: &haltFailedStatus, handOver: true, readableOnce: true,
			wantClass: stopclass.ClassUnnamed, wantSettle: "orch", wantHalts: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			level := tt.level
			if level == "" {
				level = stopclass.LevelOff
			}
			run := haltRun{steps: 1, level: level, unread: tt.unread, overrides: tt.overrides, envelope: tt.envelope, after: tt.status, arbiter: tt.arbiter, wantExit: tt.wantExit}
			if tt.handOver {
				run.handOver = newerBuildSeam(tt.readableOnce)
			}
			outcome := driveHaltRun(t, t.TempDir(), run)

			stop := outcome.record.Stop
			if stop.Class != string(tt.wantClass) {
				t.Errorf("stop record class = %q; want %q", stop.Class, tt.wantClass)
			}
			last := outcome.settle[len(outcome.settle)-1]
			if last.Class != string(tt.wantClass) || !reflect.DeepEqual(last.HistoryIndex, tt.wantIndex) {
				t.Errorf("last settle record = %+v; want class %q and history index %v", last, tt.wantClass, tt.wantIndex)
			}
			if halts, _ := CountAtRow(tt.status.History, outcome.settle, "Build", tt.wantClass); halts != tt.wantHalts {
				t.Errorf("halts at the row = %d; want %d", halts, tt.wantHalts)
			}
			var wantFacts shedengine.HaltFacts
			if tt.wantSettle != "" {
				wantFacts = shedengine.HaltFacts{Class: string(tt.wantClass), Settle: tt.wantSettle, HaltsAtRow: tt.wantHalts, Halt: "Build/" + stop.ID}
			}
			if stop.Facts != wantFacts {
				t.Errorf("facts on the stop record = %+v; want %+v", stop.Facts, wantFacts)
			}
			var wantRecordings []haltRecording
			if tt.wantSettle != "" && tt.wantIndex != nil {
				wantRecordings = []haltRecording{{index: *tt.wantIndex, row: "Build", facts: wantFacts}}
			}
			if !slices.Equal(outcome.recordings, wantRecordings) {
				t.Errorf("RecordHalt calls = %+v; want %+v", outcome.recordings, wantRecordings)
			}
			if tt.wantSettle != "" {
				checkHandBackStamp(t, outcome)
			} else if slices.ContainsFunc(outcome.lines, func(line string) bool { return strings.Contains(line, "; class:") }) {
				t.Errorf("hand-back notices = %q; want no stamp", outcome.lines)
			}
		})
	}
}

// TestGoDriver_RestartKeepsARecordedEscalationClass pins the class of an escalation a restarted driver cannot read.
// The driver hands the open escalation back under the class the stop record holds, an operator step among them.
func TestGoDriver_RestartKeepsARecordedEscalationClass(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		class stopclass.Class
	}{
		{name: "a review escalation", class: stopclass.ClassReviewEscalation},
		{name: "an operator step", class: stopclass.ClassOperatorStep},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			key := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "awaiting"}
			seedHaltRecords(t, root, &shedrun.StopRecord{Stop: shedrun.RecordedStop{ID: "seeded-1", StopKey: key, HistoryIndex: historyIndex(1), Class: string(tt.class)}, Open: true, Opened: 1}, nil)

			outcome := driveHaltRun(t, root, haltRun{initial: haltStatus(shedengine.StateAwaiting, shedengine.Awaiting), openAttemptsErr: errors.New("attempts unreadable"), level: stopclass.LevelOff})

			last := outcome.settle[len(outcome.settle)-1]
			if last.Action != shedrun.SettleHandBack || last.Class != string(tt.class) {
				t.Errorf("last settle record = %+v; want a hand-back of class %s", last, tt.class)
			}
			want := shedengine.HaltFacts{Class: string(tt.class), Settle: "orch", HaltsAtRow: 1, Halt: "Build/seeded-1"}
			if outcome.record.Stop.Facts != want {
				t.Errorf("facts on the stop record = %+v; want %+v", outcome.record.Stop.Facts, want)
			}
			checkHandBackStamp(t, outcome)
		})
	}
}

// TestGoDriver_FailedArbiterAttemptKeepsTheEscalation pins the hand-back when the arbiter's attempt is refused.
// It also pins the hand-back when the step handed the attempt fails to run.
// The run stays at the review escalation the arbiter resumed, so the hand-back keeps that stop's identity and class.
// It records the facts on the stop record and the Awaiting entry, stamps its notice, and the entry counts once.
// With the status unreadable the hand-back counts without the history.
func TestGoDriver_FailedArbiterAttemptKeepsTheEscalation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	awaiting := haltStatus(shedengine.StateAwaiting, shedengine.Awaiting)
	escalation := driveEnvelopeJSON(t, map[string]any{"ok": true, "state": "awaiting"}, map[string]any{"state": "awaiting", "current_producer": "Build", "history_length": 2})
	refusal := driveEnvelopeJSON(t, map[string]any{"ok": false, "kind": "bootstrap", "error": "the attempt is not this run's", "arbiter_attempt": "1"}, nil)
	arbiter := &ArbiterSeam{
		EscalationPending: func(string) (bool, error) { return true, nil },
		Judge: func(ArbiterRequest) (ArbiterOutcome, error) {
			return ArbiterOutcome{Resume: true, Verdict: "resume", Role: arbiterTestRole, Attempt: 1, AttemptDir: "arbiter/1", VerdictPath: "arbiter/1/verdict.yaml"}, nil
		},
	}

	tests := []struct {
		name      string
		stepErrs  []error
		statusErr error
		wantHalts int
	}{
		{name: "a refused attempt", wantHalts: 1},
		{name: "a refused attempt with the status unreadable", statusErr: errors.New("status unreadable")},
		{name: "a step that fails to run", stepErrs: []error{nil, errors.New("the step died")}, wantHalts: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			outcome := driveHaltRun(t, t.TempDir(), haltRun{
				steps: 2, level: stopclass.LevelOff, envelopes: [][]byte{escalation, refusal}, after: awaiting, arbiter: arbiter,
				stepErrs: tt.stepErrs, statusErrAfterStep: tt.statusErr,
			})

			id := outcome.record.Stop.ID
			var actions []string
			for _, record := range outcome.settle {
				actions = append(actions, record.Action)
			}
			if want := []string{shedrun.SettleSpawn, shedrun.SettleRestep, shedrun.SettleHandBack}; !slices.Equal(actions, want) {
				t.Errorf("settle actions = %q; want %q", actions, want)
			}
			last := outcome.settle[len(outcome.settle)-1]
			wantKey := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "awaiting"}
			if last.StopKey != wantKey || last.StopID != id || last.Class != string(stopclass.ClassReviewEscalation) || !reflect.DeepEqual(last.HistoryIndex, historyIndex(1)) {
				t.Errorf("hand-back settle record = %+v; want stop key %+v, stop %q, class review-escalation and history index 1", last, wantKey, id)
			}
			wantFacts := shedengine.HaltFacts{Class: string(stopclass.ClassReviewEscalation), Settle: "orch", HaltsAtRow: tt.wantHalts, Halt: "Build/" + id}
			if outcome.record.Stop.Facts != wantFacts {
				t.Errorf("facts on the stop record = %+v; want %+v", outcome.record.Stop.Facts, wantFacts)
			}
			if want := []haltRecording{{index: 1, row: "Build", facts: wantFacts}}; !slices.Equal(outcome.recordings, want) {
				t.Errorf("RecordHalt calls = %+v; want %+v", outcome.recordings, want)
			}
			if halts, _ := CountAtRow(awaiting.History, outcome.settle, "Build", stopclass.ClassReviewEscalation); halts != 1 {
				t.Errorf("halts at the row = %d; want 1", halts)
			}
			checkHandBackStamp(t, outcome)
		})
	}
}

// TestGoDriver_PreconditionHalt pins where a precondition-unmet halt records its facts.
// A halt that leaves no entry counts once through its identity and leaves the earlier verdict's entry alone.
// Otherwise the newest entry is the halt's own.
func TestGoDriver_PreconditionHalt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name           string
		newest         shedengine.Outcome
		leavesNoEntry  bool
		wantRecordings int
	}{
		{name: "a halt that leaves no entry", newest: shedengine.Awaiting, leavesNoEntry: true},
		{name: "a halt whose own entry is the newest", newest: shedengine.Stuck, wantRecordings: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			status := haltStatus(shedengine.StateBlocked, tt.newest)
			status.Error = shedengine.ReasonPreconditionUnmet + ": the checkout is dirty"

			outcome := driveHaltRun(t, t.TempDir(), haltRun{initial: status, startRefusal: "refused", level: stopclass.LevelOff, preconditionHasNoEntry: tt.leavesNoEntry})

			want := shedengine.HaltFacts{Class: string(stopclass.ClassUnnamed), Settle: "orch", HaltsAtRow: 1, Halt: "Build/" + outcome.record.Stop.ID}
			if outcome.record.Stop.Facts != want {
				t.Errorf("facts on the stop record = %+v; want %+v", outcome.record.Stop.Facts, want)
			}
			if len(outcome.recordings) != tt.wantRecordings {
				t.Errorf("RecordHalt calls = %+v; want %d", outcome.recordings, tt.wantRecordings)
			}
		})
	}
}

// TestGoDriver_BrokenHaltStores pins that a stop record or a halt seam that fails or is unwired never stops a hand-back.
// The notice still carries the facts.
func TestGoDriver_BrokenHaltStores(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	thirdHalt := haltStatus(shedengine.StateBlocked, shedengine.Stuck)
	thirdHalt.History[1].Repeats = 2
	entryless := haltStatus(shedengine.StateBlocked, shedengine.Awaiting)
	entryless.Error = shedengine.ReasonPreconditionUnmet + ": the checkout is dirty"
	entrylessKey := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "blocked"}

	tests := []struct {
		name string
		run  haltRun
		// corruptRecord seeds a stop record that does not decode; blockRecord puts a file where its directory would be.
		corruptRecord bool
		blockRecord   bool
		// blockSettle puts a directory where the settle records would be.
		// The corrupt record must then still stand when the start check runs, and no settle action is read back.
		blockSettle bool
		// settle seeds the settle records an earlier driver left.
		settle      []SettleRecord
		wantStamp   string
		wantActions []string
	}{
		{
			name: "an unreadable record no settle record names opens an identity at the stop it finds", corruptRecord: true,
			run:       haltRun{steps: 1, initial: &haltFailedStatus},
			wantStamp: "; class: unnamed; settle: orch; halts_at_row: 2; halt: Build/", wantActions: []string{shedrun.SettleOpened, shedrun.SettleHandBack},
		},
		{
			name: "an unreadable record gives the found stop the identity its settle records name", corruptRecord: true,
			run: haltRun{initial: entryless, startRefusal: "refused", preconditionHasNoEntry: true},
			settle: []SettleRecord{
				{StopKey: entrylessKey, StopID: "earlier-1", Class: string(stopclass.ClassUnnamed), Settler: shedrun.SettlerParent, Action: shedrun.SettleHandBack, At: driveTestEpoch},
			},
			wantStamp: "; class: unnamed; settle: orch; halts_at_row: 1; halt: Build/earlier-1", wantActions: []string{shedrun.SettleHandBack, shedrun.SettleHandBack},
		},
		{
			name: "the newest settle record that names a stop gives the identity", corruptRecord: true,
			run: haltRun{initial: entryless, startRefusal: "refused", preconditionHasNoEntry: true},
			settle: []SettleRecord{
				{StopKey: entrylessKey, StopID: "earlier-0", Class: string(stopclass.ClassUnnamed), Settler: shedrun.SettlerParent, Action: shedrun.SettleHandBack, At: driveTestEpoch},
				{StopKey: entrylessKey, StopID: "earlier-1", Class: string(stopclass.ClassUnnamed), Settler: shedrun.SettlerParent, Action: shedrun.SettleHandBack, At: driveTestEpoch},
				{StopKey: entrylessKey, Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: driveTestEpoch},
			},
			wantStamp:   "; class: unnamed; settle: orch; halts_at_row: 2; halt: Build/earlier-1",
			wantActions: []string{shedrun.SettleHandBack, shedrun.SettleHandBack, shedrun.SettleRestep, shedrun.SettleHandBack},
		},
		{
			name: "an unreadable record and unreadable settle records open no identity before the hand-back", corruptRecord: true, blockSettle: true,
			run:       haltRun{initial: &haltBlockedStatus, startRefusal: "refused", unreadableSettle: true},
			wantStamp: "; class: unnamed; settle: orch; halts_at_row: 1; halt: Build/",
		},
		{
			name: "a record that cannot be read or written", blockRecord: true,
			run:       haltRun{steps: 1},
			wantStamp: "; class: unnamed; settle: orch; halts_at_row: 1; halt: Build/", wantActions: []string{shedrun.SettleHandBack},
		},
		{
			name:      "a failing write of the facts on the history entry",
			run:       haltRun{initial: &haltBlockedStatus, startRefusal: "refused", recordHaltErr: errors.New("status locked")},
			wantStamp: "; class: unnamed; settle: orch; halts_at_row: 1; halt: Build/", wantActions: []string{shedrun.SettleOpened, shedrun.SettleHandBack},
		},
		{
			name:      "unwired autonomy and history writes read the level off",
			run:       haltRun{initial: thirdHalt, startRefusal: "refused", unwiredHaltSeams: true},
			wantStamp: "; class: unnamed; settle: orch; halts_at_row: 3; halt: Build/", wantActions: []string{shedrun.SettleOpened, shedrun.SettleHandBack},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			run := tt.run
			run.level = stopclass.LevelOff
			if tt.corruptRecord {
				path := haltStopPaths(root).Path
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("create the run directory: %v", err)
				}
				if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
					t.Fatalf("seed the corrupt stop record: %v", err)
				}
			}
			if tt.blockRecord {
				blocker := filepath.Join(root, "blocker")
				if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
					t.Fatalf("seed the blocking file: %v", err)
				}
				run.stopPaths = &StopRecordPaths{Path: filepath.Join(blocker, "go-stop.json"), LockPath: filepath.Join(blocker, "go-stop.json.lock")}
			}
			if tt.blockSettle {
				if err := os.MkdirAll(filepath.Join(root, "run", "go-settle.jsonl"), 0o755); err != nil {
					t.Fatalf("seed the unreadable settle records: %v", err)
				}
				run.onStartCheck = func() {
					if data, err := os.ReadFile(haltStopPaths(root).Path); err != nil || string(data) != "not json" {
						t.Errorf("stop record at the start check = (%q, %v); want it still corrupt", data, err)
					}
				}
			}
			seedHaltRecords(t, root, nil, tt.settle)

			outcome := driveHaltRun(t, root, run)

			if len(outcome.lines) != 1 || !strings.Contains(outcome.lines[0], tt.wantStamp) {
				t.Errorf("hand-back notices = %q; want one holding %q", outcome.lines, tt.wantStamp)
			}
			var actions []string
			for _, record := range outcome.settle {
				actions = append(actions, record.Action)
			}
			if !slices.Equal(actions, tt.wantActions) {
				t.Errorf("settle actions = %q; want %q", actions, tt.wantActions)
			}
			if !tt.blockRecord && (outcome.record.Stop.Facts.Settle != "orch" || outcome.record.Stop.Facts.Class != string(stopclass.ClassUnnamed)) {
				t.Errorf("facts on the stop record = %+v; want class unnamed and settle orch", outcome.record.Stop.Facts)
			}
		})
	}
}

// TestGoDriver_RepeatedFailedHandBacks pins that each failed stop at a row gets its own identity and key.
// Each such stop is handed back and resumed, and the halt count counts it once.
// The third is a knock-off under autonomy but not with autonomy off.
func TestGoDriver_RepeatedFailedHandBacks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		level       stopclass.Level
		wantSettles []string
	}{
		{name: "level halts", level: stopclass.LevelHalts, wantSettles: []string{"orch", "orch", "operator"}},
		{name: "level full", level: stopclass.LevelFull, wantSettles: []string{"orch", "orch", "operator"}},
		{name: "level off", level: stopclass.LevelOff, wantSettles: []string{"orch", "orch", "orch"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			var keys []string
			for i, wantSettle := range tt.wantSettles {
				run := haltRun{steps: 1, level: tt.level}
				if i > 0 {
					run.initial = &haltFailedStatus
				}
				outcome := driveHaltRun(t, root, run)
				facts := outcome.record.Stop.Facts
				wantFacts := shedengine.HaltFacts{Class: string(stopclass.ClassUnnamed), Settle: wantSettle, HaltsAtRow: i + 1, Halt: "Build/" + outcome.record.Stop.ID}
				if facts != wantFacts {
					t.Errorf("hand-back %d facts on the stop record = %+v; want %+v", i+1, facts, wantFacts)
				}
				if slices.Contains(keys, facts.Halt) {
					t.Errorf("hand-back %d halt key %q repeats an earlier one in %q", i+1, facts.Halt, keys)
				}
				keys = append(keys, facts.Halt)
				if len(outcome.recordings) != 0 {
					t.Errorf("hand-back %d RecordHalt calls = %+v; want none for a stop with no history entry", i+1, outcome.recordings)
				}
				last := outcome.settle[len(outcome.settle)-1]
				if last.Action != shedrun.SettleHandBack || last.StopID != outcome.record.Stop.ID || last.Class != string(stopclass.ClassUnnamed) || last.HistoryIndex != nil {
					t.Errorf("hand-back %d settle record = %+v; want a hand-back carrying stop %q, class unnamed and no history index", i+1, last, outcome.record.Stop.ID)
				}
				checkHandBackStamp(t, outcome)
			}
		})
	}
}

// TestGoDriver_HaltCountCountsEarlierStops pins the halt count a hand-back records after earlier stops at the row.
// Those stops were settled by lym alone, or left unrecorded by a driver that died before it opened their identity.
func TestGoDriver_HaltCountCountsEarlierStops(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	failedKey := StopKey{CurrentProducer: "Build", HistoryLength: 1, State: "failed"}
	tests := []struct {
		name       string
		record     *shedrun.StopRecord
		settle     []SettleRecord
		initial    *shedengine.Status
		wake       func(row string) (time.Time, bool, error)
		wantHalts  int
		wantSettle string
		wantOpened int
	}{
		{
			name: "a wake past the restart gap restores no bound",
			settle: []SettleRecord{
				{StopKey: failedKey, StopID: "earlier-1", Class: string(stopclass.ClassAgentFailure), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: driveTestEpoch},
				{StopKey: failedKey, StopID: "earlier-2", Class: string(stopclass.ClassAgentFailure), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: driveTestEpoch},
			},
			wake:      func(string) (time.Time, bool, error) { return driveTestEpoch.Add(time.Hour), true, nil },
			wantHalts: 3, wantSettle: "operator", wantOpened: 1,
		},
		{
			name: "two earlier stops lym re-stepped make the third a knock-off",
			settle: []SettleRecord{
				{StopKey: failedKey, StopID: "earlier-1", Class: string(stopclass.ClassAgentFailure), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: driveTestEpoch},
				{StopKey: failedKey, StopID: "earlier-2", Class: string(stopclass.ClassAgentFailure), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleRestep, At: driveTestEpoch},
			},
			wantHalts: 3, wantSettle: "operator", wantOpened: 1,
		},
		{
			name:   "a stop a dead driver persisted with the record closed opens an identity of its own before the step",
			record: &shedrun.StopRecord{Stop: shedrun.RecordedStop{ID: "first-1", StopKey: failedKey, Class: string(stopclass.ClassUnnamed)}, Opened: 1},
			settle: []SettleRecord{
				{StopKey: failedKey, StopID: "first-1", Class: string(stopclass.ClassUnnamed), Settler: shedrun.SettlerParent, Action: shedrun.SettleHandBack, At: driveTestEpoch},
			},
			initial:   &haltFailedStatus,
			wantHalts: 3, wantSettle: "operator", wantOpened: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			seedHaltRecords(t, root, tt.record, tt.settle)
			outcome := driveHaltRun(t, root, haltRun{steps: 1, initial: tt.initial, level: stopclass.LevelHalts, completedWake: tt.wake})
			facts := outcome.record.Stop.Facts
			if facts.HaltsAtRow != tt.wantHalts || facts.Settle != tt.wantSettle {
				t.Errorf("hand-back facts = %+v; want halts_at_row %d and settle %s", facts, tt.wantHalts, tt.wantSettle)
			}
			if outcome.record.Opened != tt.wantOpened {
				t.Errorf("stop record opened = %d; want %d", outcome.record.Opened, tt.wantOpened)
			}
			checkHandBackStamp(t, outcome)
		})
	}
}

// TestGoDriver_RestartAtABlockedStop pins what a driver restarted at a blocked stop does.
// It keeps the identity the record holds open, and it opens a new one when the record holds it closed.
// It records the hand-back's facts on the halt's history entry as well as on the stop record.
func TestGoDriver_RestartAtABlockedStop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	blockedKey := StopKey{CurrentProducer: "Build", HistoryLength: 2, State: "blocked"}
	tests := []struct {
		name        string
		open        bool
		wantID      string
		wantOpened  int
		wantActions []string
		// wantStamp, when set, is the literal the notice ends with.
		wantStamp string
	}{
		{name: "an open stop at the run's key keeps its identity", open: true, wantID: "seeded-1", wantOpened: 1, wantActions: []string{shedrun.SettleHandBack},
			wantStamp: "; class: unnamed; settle: orch; halts_at_row: 1; halt: Build/seeded-1"},
		{name: "a closed stop at the run's key opens a new identity", wantID: driveTestEpoch.UTC().Format(stopIDTimeLayout) + "-2", wantOpened: 2, wantActions: []string{shedrun.SettleOpened, shedrun.SettleHandBack}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			seedHaltRecords(t, root, &shedrun.StopRecord{Stop: shedrun.RecordedStop{ID: "seeded-1", StopKey: blockedKey, HistoryIndex: historyIndex(1)}, Open: tt.open, Opened: 1}, nil)
			outcome := driveHaltRun(t, root, haltRun{initial: &haltBlockedStatus, startRefusal: "the parent's checkout is dirty", level: stopclass.LevelHalts})
			if outcome.record.Stop.ID != tt.wantID || outcome.record.Opened != tt.wantOpened || !outcome.record.Open {
				t.Errorf("stop record = %+v; want stop %q open, %d opened", outcome.record, tt.wantID, tt.wantOpened)
			}
			var actions []string
			for _, record := range outcome.settle {
				actions = append(actions, record.Action)
				if record.StopID != tt.wantID || record.HistoryIndex == nil || *record.HistoryIndex != 1 || record.Class != string(stopclass.ClassUnnamed) {
					t.Errorf("settle record = %+v; want stop %q, history index 1 and class unnamed", record, tt.wantID)
				}
			}
			if !slices.Equal(actions, tt.wantActions) {
				t.Errorf("settle actions = %q; want %q", actions, tt.wantActions)
			}
			if tt.wantStamp != "" && (len(outcome.lines) != 1 || !strings.HasSuffix(outcome.lines[0], tt.wantStamp)) {
				t.Errorf("hand-back notices = %q; want one ending in %q", outcome.lines, tt.wantStamp)
			}
			wantFacts := shedengine.HaltFacts{Class: string(stopclass.ClassUnnamed), Settle: "orch", HaltsAtRow: 1, Halt: "Build/" + tt.wantID}
			if outcome.record.Stop.Facts != wantFacts {
				t.Errorf("facts on the stop record = %+v; want %+v", outcome.record.Stop.Facts, wantFacts)
			}
			if want := []haltRecording{{index: 1, row: "Build", facts: wantFacts}}; !slices.Equal(outcome.recordings, want) {
				t.Errorf("RecordHalt calls = %+v; want %+v", outcome.recordings, want)
			}
			checkHandBackStamp(t, outcome)
		})
	}
}
