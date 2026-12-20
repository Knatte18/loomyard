// run_routing_test.go covers outcome routing through Run and Step against a real status file:
// an unnamed current row, a failed or unrecognised call, the budget halt's reason and whole chains of rows.

package shedengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStep_EmptyCurrentProducerPausesBeforeTheFirstRow(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	first := fixedOutcomeProducer(Done, "")
	shed.Producers = linearChain(t, []string{"Start"}, []ShedProducer{first})
	seed := commonSeed("")
	seed.PauseBefore = "Start"
	seedStatus(t, statusPath, statusLockPath, seed)

	result, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
	if result.State != StatePaused || first.calls != 0 {
		t.Errorf("Step(...) state = %q with %d calls; want %q with 0 calls", result.State, first.calls, StatePaused)
	}
	if got := readStatus(t, statusPath, statusLockPath); got.CurrentProducer != "Start" {
		t.Errorf("persisted CurrentProducer = %q; want %q", got.CurrentProducer, "Start")
	}
}

func TestStep_NoOutcomeErrorKeepsEmptyHistoryAnArray(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	shed.Producers = []ProducerDef{{Name: "Preflight", Producer: &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
		return "", OutputPointer{}, errors.New("preflight: broken")
	}}}}
	seed := commonSeed("Preflight")
	seed.History = []HistoryEntry{}
	seedStatus(t, statusPath, statusLockPath, seed)

	if _, err := shed.Step(context.Background()); err == nil {
		t.Fatalf("Step(...) = _, nil; want the producer error")
	}

	raw, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("read status file: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode status file: %v", err)
	}
	if history, ok := doc["history"].([]any); !ok || len(history) != 0 {
		t.Errorf("persisted history = %#v; want an empty array, never null", doc["history"])
	}
}

func TestRun_UnrecognisedOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		// outcome is what the producer returns, and wantRecorded is whether history keeps an entry for that call.
		// A non-empty wrong value is recorded verbatim, since the value itself is the diagnosis;
		// the empty string is the absence of a verdict and is outside history[].outcome's vocabulary.
		outcome      Outcome
		wantRecorded bool
	}{
		{"plausible-looking wrong value", Outcome("approved"), true},
		{"empty string", Outcome(""), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)

			p1 := &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
				return tt.outcome, OutputPointer{}, nil
			}}
			p2 := fixedOutcomeProducer(Done, "")
			shed.Producers = linearChain(t, []string{"Plan-Write", "Finalize"}, []ShedProducer{p1, p2})
			seedStatus(t, statusPath, statusLockPath, commonSeed("Plan-Write"))

			result, err := shed.Run(context.Background())
			if err == nil {
				t.Fatalf("Run(...) = %+v, nil; want a non-nil error", result)
			}
			wantQuoted := fmt.Sprintf("%q", tt.outcome)
			if !strings.Contains(err.Error(), wantQuoted) {
				t.Errorf("Run(...) error = %q; want it to name the offending value %s", err.Error(), wantQuoted)
			}
			if !strings.Contains(err.Error(), "Plan-Write") {
				t.Errorf("Run(...) error = %q; want it to name the producer %q", err.Error(), "Plan-Write")
			}

			got := readStatus(t, statusPath, statusLockPath)
			if got.State != StateFailed {
				t.Errorf("persisted State = %q; want %q", got.State, StateFailed)
			}
			if p2.calls != 0 {
				t.Errorf("p2.calls = %d; want 0 -- no further producer is called after an unrecognised outcome", p2.calls)
			}

			if !tt.wantRecorded {
				if len(got.History) != 0 {
					t.Errorf("persisted History = %+v; want none for an outcome the producer never reached", got.History)
				}
				if got.Activity.Last != "" {
					t.Errorf("persisted activity.last = %q; want empty", got.Activity.Last)
				}
				return
			}
			if len(got.History) == 0 {
				t.Fatalf("persisted History is empty; want an entry recording the literal offending value")
			}
			last := got.History[len(got.History)-1]
			if last.Producer != "Plan-Write" || last.Outcome != tt.outcome {
				t.Errorf("last History entry = %+v; want Producer %q, Outcome %q (the literal value received)", last, "Plan-Write", tt.outcome)
			}
		})
	}
}

func TestRun_BudgetHaltNamesTheStuckThatRoutedThere(t *testing.T) {
	tiergate.Require(t, 0)
	const (
		fixReason = "gate did not pass after 2 attempts;\nfindings: /run/gate.md"
		named     = "bounce budget exhausted for Bouncer; Fix routed here stuck: gate did not pass after 2 attempts; findings: /run/gate.md; way forward: resume the run"
		report    = "bounce budget exhausted for Bouncer; way forward: resume the run\n\nFix routed here stuck:\n\n" + fixReason
		at        = "2020-01-01T00:00:00Z"
	)
	// The bouncer's seed Stuck already spent its one bounce, so its next Stuck halts.
	spent := HistoryEntry{Producer: "Bouncer", Outcome: Stuck, At: at, RoutedTo: "Fix"}
	routedIn := HistoryEntry{Producer: "Fix", Outcome: Stuck, At: at, RoutedTo: "Bouncer", Reason: fixReason}
	tests := []struct {
		name       string
		current    string
		history    []HistoryEntry
		wantReason string
		wantReport string
		wantLen    int
	}{
		{"RoutedInByStuck", "Fix", []HistoryEntry{spent}, named, report, 3},
		{"GotoAfterTheStuck", "Bouncer", []HistoryEntry{spent, routedIn, {Producer: "Bouncer", Outcome: OutcomeGoto, At: at}}, "bounce budget exhausted for Bouncer; way forward: resume the run", "", 4},
		{"RowsOwnHaltAfterTheStuck", "Bouncer", []HistoryEntry{spent, routedIn, {Producer: "Bouncer", Outcome: Awaiting, At: at}}, named, report, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)
			shed.MaxBounces = 1
			shed.BudgetWayForward = "resume the run"
			fix := &funcProducer{fn: func(context.Context) (Outcome, OutputPointer, error) {
				return Stuck, OutputPointer{Reason: "  gate did not pass after 2 attempts;\nfindings: /run/gate.md\n"}, nil
			}}
			bouncer := &funcProducer{fn: func(context.Context) (Outcome, OutputPointer, error) {
				return Stuck, OutputPointer{Reason: "no round 1 report"}, nil
			}}
			shed.Producers = []ProducerDef{
				{Name: "Fix", Producer: fix, OnStuck: "Bouncer"},
				{Name: "Bouncer", Producer: bouncer, OnStuck: "Fix"},
			}
			seed := commonSeed(tt.current)
			seed.History = tt.history
			seedStatus(t, statusPath, statusLockPath, seed)

			result, err := shed.Run(context.Background())
			if err != nil {
				t.Fatalf("Run(...) = _, %v; want nil error", err)
			}
			if result.Outcome != RunBlocked || result.HaltedProducer != "Bouncer" || result.Reason != tt.wantReason {
				t.Errorf("Run(...) = %q at %q with reason %q; want %q at %q with reason %q", result.Outcome, result.HaltedProducer, result.Reason, RunBlocked, "Bouncer", tt.wantReason)
			}
			if result.HaltReport != tt.wantReport {
				t.Errorf("Run(...).HaltReport = %q; want %q", result.HaltReport, tt.wantReport)
			}
			got := readStatus(t, statusPath, statusLockPath)
			if got.Error != tt.wantReason {
				t.Errorf("persisted Error = %q; want %q", got.Error, tt.wantReason)
			}
			if len(got.History) != tt.wantLen {
				t.Fatalf("len(History) = %d; want %d", len(got.History), tt.wantLen)
			}
			if entry := got.History[1]; entry.Producer != "Fix" || entry.Reason != fixReason {
				t.Errorf("History[1] = %+v; want Fix's stuck entry with its trimmed reason, line breaks kept", entry)
			}
		})
	}
}

// TestRunFlow walks a linear and a branching chain through Step, Goto and Run, checking the status file after each move.
func TestRunFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type move struct {
		// call is the verb driven: "step", "goto" onto wantNext, or "run".
		call string
		// pause requests a pause before the call.
		pause     bool
		wantState State
		wantNext  string
		// adds are the outcomes the move appends to the history.
		adds []Outcome
	}
	done := func() *funcProducer { return fixedOutcomeProducer(Done, "") }
	tests := []struct {
		name      string
		producers []ProducerDef
		moves     []move
	}{
		{
			name:      "LinearChainRunsEveryRowToDone",
			producers: linearChain(t, []string{"A", "B", "C"}, []ShedProducer{done(), done(), done()}),
			moves: []move{
				{call: "step", wantState: StateRunning, wantNext: "B", adds: []Outcome{Done}},
				{call: "step", wantState: StateRunning, wantNext: "C", adds: []Outcome{Done}},
				{call: "step", wantState: StateDone, wantNext: "C", adds: []Outcome{Done}},
			},
		},
		{
			name: "BranchingChain",
			producers: []ProducerDef{
				{Name: "Plan", Producer: done(), OnDone: "Review"},
				{Name: "Review", Producer: outcomeSequence(Stuck, Stuck, Done), OnDone: "Land", OnStuck: "Fix", MaxBounces: 1},
				{Name: "Fix", Producer: done(), OnDone: "Review"},
				{Name: "Land", Producer: scriptedRerouteProducer([]rerouteOutcome{callReroute, callDone}), OnReroute: "Fix"},
			},
			moves: []move{
				{call: "step", wantState: StateRunning, wantNext: "Review", adds: []Outcome{Done}},
				{call: "step", wantState: StateRunning, wantNext: "Fix", adds: []Outcome{Stuck}},
				{call: "step", wantState: StateRunning, wantNext: "Review", adds: []Outcome{Done}},
				{call: "step", wantState: StateBlocked, wantNext: "Review", adds: []Outcome{Stuck}},
				{call: "step", wantState: StateRunning, wantNext: "Land", adds: []Outcome{Done}},
				{call: "step", pause: true, wantState: StatePaused, wantNext: "Land"},
				{call: "step", wantState: StateRunning, wantNext: "Fix", adds: []Outcome{OutcomeReroute}},
				{call: "step", pause: true, wantState: StatePaused, wantNext: "Fix"},
				{call: "goto", wantState: StatePaused, wantNext: "Review", adds: []Outcome{OutcomeGoto}},
				{call: "run", wantState: StateDone, wantNext: "Land", adds: []Outcome{Done, Done}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, statusPath, _, statusLockPath := newTestShed(t)
			shed.Producers = tt.producers
			seedStatus(t, statusPath, statusLockPath, commonSeed(tt.producers[0].Name))

			var wantOutcomes []Outcome
			for i, m := range tt.moves {
				if m.pause {
					externalUpdate(t, statusPath, statusLockPath, func(cur map[string]any) { cur["pause_requested"] = true })
				}
				var state State
				var next string
				switch m.call {
				case "goto":
					moved, err := Goto(gotoRequest(shed, m.wantNext))
					if err != nil {
						t.Fatalf("move %d: Goto(%q) = _, %v; want nil", i, m.wantNext, err)
					}
					state, next = moved.State, moved.CurrentProducer
				case "run":
					res, err := shed.Run(context.Background())
					if err != nil {
						t.Fatalf("move %d: Run = _, %v; want nil", i, err)
					}
					state, next = State(res.Outcome), res.HaltedProducer
				default:
					res := mustStep(t, shed)
					state, next = res.State, res.Next
				}
				if state != m.wantState || next != m.wantNext {
					t.Errorf("move %d: %s = %q, next %q; want %q, next %q", i, m.call, state, next, m.wantState, m.wantNext)
				}

				wantOutcomes = append(wantOutcomes, m.adds...)
				got := readStatus(t, statusPath, statusLockPath)
				var outcomes []Outcome
				for _, entry := range got.History {
					outcomes = append(outcomes, entry.Outcome)
				}
				if got.State != m.wantState || got.CurrentProducer != m.wantNext || !reflect.DeepEqual(outcomes, wantOutcomes) {
					t.Fatalf("move %d: status = %q at %q with %v; want %q at %q with %v", i, got.State, got.CurrentProducer, outcomes, m.wantState, m.wantNext, wantOutcomes)
				}
			}
		})
	}
}
