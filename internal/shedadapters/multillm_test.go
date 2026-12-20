package shedadapters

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

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// Compile-time proof that *shedfake.SeatRunner satisfies SeatRunner.
var _ SeatRunner = (*shedfake.SeatRunner)(nil)

// liveChair is a non-nil Handle the fake seat runner hands back as a live chair; the producer never calls it.
var liveChair seatengine.Handle = (*shuttleengine.Run)(nil)

// multiLLMTable returns an unnamed lead with the given number of named advisors, whose files live under dir.
func multiLLMTable(dir string, advisors int) seatengine.Table {
	table := seatengine.Table{
		RolePrefix: "multi",
		Seats:      []seatengine.Seat{{Outputs: []string{filepath.Join(dir, "chair.md")}}},
	}
	for n := 1; n <= advisors; n++ {
		name := fmt.Sprintf("advisor-%d", n)
		output := filepath.Join(dir, name+".md")
		table.Seats[0].Inputs = append(table.Seats[0].Inputs, output)
		table.Seats = append(table.Seats, seatengine.Seat{Name: name, Outputs: []string{output}})
	}
	return table
}

// multiLLMFixedNow is the injected clock of the producer tests.
func multiLLMFixedNow() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

// writeTableFiles writes a placeholder at every output of table and returns the paths.
func writeTableFiles(t *testing.T, table seatengine.Table) []string {
	t.Helper()
	paths := table.Outputs()
	for _, path := range paths {
		writeRoundFile(t, path)
	}
	return paths
}

func TestMultiLLMProducer_ProbesBeforeArchiving(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a live chair is resumed with no preparation and the outputs are left alone", func(t *testing.T) {
		t.Parallel()
		table := multiLLMTable(t.TempDir(), 1)
		paths := writeTableFiles(t, table)
		runner := &shedfake.SeatRunner{
			LiveTables:    []seatengine.LiveTable{{Chair: liveChair}},
			ResumeResults: []seatengine.Result{{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, ChairOutputs: table.Chair().Outputs}},
		}
		prepared := false
		producer := NewMultiLLMProducerSourced("multi", func() (seatengine.Table, error) { return table, nil }, runner, multiLLMFixedNow, func() (string, error) {
			prepared = true
			return "amendment", nil
		})

		ptr := shedfake.RequireOutcome(t, producer, shedengine.Done)

		if ptr.Path != paths[0] {
			t.Errorf("pointer path = %q, want the chair's first output %q", ptr.Path, paths[0])
		}
		if prepared || runner.ResumeCalls != 1 || runner.Calls != 0 {
			t.Errorf("preparation ran = %v, resume/run calls = %d/%d, want false and 1/0", prepared, runner.ResumeCalls, runner.Calls)
		}
		if len(runner.GotResumeTables) != 1 || runner.GotResumeTables[0].Amendment != "" {
			t.Errorf("resumed tables = %+v, want one carrying no amendment", runner.GotResumeTables)
		}
		for _, path := range paths {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("output %s after resuming: %v, want it untouched", path, err)
			}
		}
	})

	t.Run("the preparation's amendment rides the run's table on a copy and not the probe's or the source's", func(t *testing.T) {
		t.Parallel()
		table := multiLLMTable(t.TempDir(), 1)
		runner := &shedfake.SeatRunner{Results: []seatengine.Result{{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, ChairOutputs: table.Chair().Outputs}}}
		producer := NewMultiLLMProducerSourced("multi", func() (seatengine.Table, error) { return table, nil }, runner, multiLLMFixedNow, func() (string, error) {
			return "\nFresh start.\n", nil
		})

		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if len(runner.GotTables) != 1 || runner.GotTables[0].Amendment != "\nFresh start.\n" || runner.GotTables[0].RowName != "multi" {
			t.Errorf("run tables = %+v, want one named for the row and carrying the preparation's amendment", runner.GotTables)
		}
		if len(runner.GotProbeTables) != 1 || runner.GotProbeTables[0].Amendment != "" || table.Amendment != "" {
			t.Errorf("probed table amendment = %+v and source table amendment = %q, want both empty", runner.GotProbeTables, table.Amendment)
		}
	})
}

func TestMultiLLMProducer_Cancellation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	done := seatengine.Result{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, ChairOutputs: []string{"/w/chair.md"}}
	died := seatengine.Result{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}, ChairOutputs: []string{"/w/chair.md"}}

	t.Run("a context cancelled at entry starts nothing", func(t *testing.T) {
		t.Parallel()
		runner := &shedfake.SeatRunner{}
		producer := NewMultiLLMProducer("multi", multiLLMTable(t.TempDir(), 1), runner, multiLLMFixedNow)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, _, err := producer.Call(ctx)

		if !errors.Is(err, context.Canceled) || runner.ProbeCalls != 0 || runner.Calls != 0 {
			t.Errorf("Call() = %v with probe/run calls %d/%d, want the context error and nothing started", err, runner.ProbeCalls, runner.Calls)
		}
	})

	tests := []struct {
		name        string
		result      seatengine.Result
		runErr      error
		wantOutcome shedengine.Outcome
		wantIs      error
	}{
		{name: "a cancelled run that died is the context error", result: died, wantIs: context.Canceled},
		{name: "a finished chair survives cancellation", result: done, wantOutcome: shedengine.Done},
		{name: "a cancelled run error is the context error", runErr: errors.New("boom"), wantIs: context.Canceled},
		{name: "a cancelled run that cannot stop a seat keeps its way forward", runErr: seatengine.ErrSeatNotStopped, wantIs: seatengine.ErrSeatNotStopped},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			runner := &shedfake.SeatRunner{RunFn: func(seatengine.Table) (seatengine.Result, error) {
				cancel()
				return tt.result, tt.runErr
			}}
			producer := NewMultiLLMProducer("multi", multiLLMTable(t.TempDir(), 1), runner, multiLLMFixedNow)

			outcome, _, err := producer.Call(ctx)

			if !errors.Is(err, tt.wantIs) || outcome != tt.wantOutcome {
				t.Errorf("Call() = %q, %v, want outcome %q and an error wrapping %v", outcome, err, tt.wantOutcome, tt.wantIs)
			}
		})
	}
}

func TestMultiLLMProducer_MapsTheLeadResult(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	one, two, three := 1, 2, 3
	// parentGate is the entry every producer below is told only the run's parent settles.
	const parentGate = "drift"
	// The span times sit in a zone two hours east of UTC, so the wanted strings also pin the conversion to UTC.
	zone := time.FixedZone("east", 2*60*60)
	at := func(second, millisecond int) time.Time {
		return time.Date(2026, 8, 15, 11, 0, second, millisecond*int(time.Millisecond), zone)
	}
	tests := []struct {
		name string
		// result is the lead's result the fake seat runner reports.
		result       shuttleengine.Result
		wantOutcome  shedengine.Outcome
		wantAttempts *int
		wantSpans    []shedengine.GateSpan
		// wantReason may hold {path}, which stands for the findings path the producer is told.
		wantReason string
		// wantReasonHas, when set, holds the values the reason carries in place of wantReason's exact text.
		wantReasonHas []string
		// keepFindings tells the producer a findings path through KeepGateFindings.
		keepFindings bool
		// preWritten plants a file at the findings path before the call.
		preWritten bool
		// wantFindings is the findings file's wanted text, and "" means no file is left.
		wantFindings string
		// tableTimeout and chairTimeout are the limits the table and its chair seat carry.
		tableTimeout, chairTimeout time.Duration
		// wantEmptyPath says the Stuck pointer carries no path.
		wantEmptyPath bool
		// wantCause is the cause the Stuck pointer names.
		wantCause shedengine.StuckCause
		// wantErr is a substring of the error, and "" means no error.
		wantErr            string
		wantNotStarted     bool
		wantDied           bool
		wantDiedOnAPIError bool
	}{
		{name: "done", result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, wantOutcome: shedengine.Done},
		{
			name: "done with a passing gate",
			result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: true, Attempts: 1, Entries: []shuttleengine.GateEntryOutcome{
				{Name: "plan-parse", Spans: []shuttleengine.GateSpan{
					{Kind: shuttleengine.GateSpanGate, Start: at(0, 500), End: at(1, 0)},
					{Kind: shuttleengine.GateSpanHeld, Start: at(1, 0), End: at(5, 250)},
				}},
				{Name: "lint", Spans: []shuttleengine.GateSpan{{Kind: shuttleengine.GateSpanGate, Start: at(5, 250), End: at(6, 0)}}},
			}}},
			wantOutcome:  shedengine.Done,
			wantAttempts: &one,
			wantSpans: []shedengine.GateSpan{
				{Gate: "plan-parse", Kind: shedengine.GateSpanKindGate, Start: "2026-08-15T09:00:00.5Z", End: "2026-08-15T09:00:01Z"},
				{Gate: "plan-parse", Kind: shedengine.GateSpanKindHeld, Start: "2026-08-15T09:00:01Z", End: "2026-08-15T09:00:05.25Z"},
				{Gate: "lint", Kind: shedengine.GateSpanKindGate, Start: "2026-08-15T09:00:05.25Z", End: "2026-08-15T09:00:06Z"},
			},
		},
		{
			name:         "done with a failing gate",
			result:       shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 2, Reason: "the gate said no"}},
			wantOutcome:  shedengine.Stuck,
			wantAttempts: &two,
			wantReason:   "the gate said no",
			keepFindings: true,
			wantCause:    shedengine.StuckGateAttempts,
		},
		{
			name:         "done with a failing non-terminal gate keeps its findings in the told file",
			result:       shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 2, Findings: "the gate's findings"}},
			wantOutcome:  shedengine.Stuck,
			wantAttempts: &two,
			wantReason:   "gate did not pass after 2 attempts; findings: {path}",
			keepFindings: true,
			wantFindings: "the gate's findings",
			wantCause:    shedengine.StuckGateAttempts,
		},
		{
			name: "done with a gate that failed on an entry only the parent settles",
			result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 3, Reason: "a change nothing expects", Entries: []shuttleengine.GateEntryOutcome{
				{Name: "verify", State: shuttleengine.GateEntryPassed},
				{Name: parentGate, State: shuttleengine.GateEntryFailed},
			}}},
			wantOutcome:  shedengine.Stuck,
			wantAttempts: &three,
			wantReason:   "a change nothing expects",
			wantCause:    shedengine.StuckGateParent,
		},
		{
			name:         "done with a passing gate keeps the findings file an earlier halt names",
			result:       shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: true, Attempts: 1}},
			wantOutcome:  shedengine.Done,
			wantAttempts: &one,
			keepFindings: true,
			preWritten:   true,
			wantFindings: "an earlier call's findings",
		},
		{name: "died", result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDied}, wantErr: "shuttle run outcome died", wantDied: true},
		{
			name:               "an uncleared API-error stall maps as a death in one",
			result:             shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded"},
			wantErr:            "overloaded",
			wantDied:           true,
			wantDiedOnAPIError: true,
		},
		{name: "a rejected model stays unrecognized", result: shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, APIError: "model_not_found"}, wantErr: `unrecognized shuttle outcome "api-error"`},
		{
			name: "a timeout reads the elapsed time, the table's limit and the last session state",
			result: shuttleengine.Result{
				Outcome:       shuttleengine.OutcomeTimeout,
				StartedAt:     at(0, 0),
				EndedAt:       at(0, 0).Add(30*time.Minute + 400*time.Millisecond),
				SessionStates: []shuttleengine.SessionState{{Name: shuttleengine.SessionBusy, Cause: "turn"}, {Name: shuttleengine.SessionIdleStalled, Cause: "interrupted"}},
				Gate:          &shuttleengine.GateOutcome{Attempts: 2},
			},
			tableTimeout:  30 * time.Minute,
			wantAttempts:  &two,
			wantOutcome:   shedengine.Stuck,
			wantEmptyPath: true,
			wantReasonHas: []string{"multi (seats)", "elapsed 30m0s", "limit 30m0s", "idle-stalled (cause interrupted)"},
			wantCause:     shedengine.StuckSessionTimeout,
		},
		{
			name:          "a timeout names the chair seat's own limit over the table's",
			result:        shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout, StartedAt: at(0, 0), EndedAt: at(0, 0).Add(45 * time.Minute), SessionStates: []shuttleengine.SessionState{{Name: shuttleengine.SessionBusy}}},
			tableTimeout:  30 * time.Minute,
			chairTimeout:  45 * time.Minute,
			wantOutcome:   shedengine.Stuck,
			wantEmptyPath: true,
			wantReasonHas: []string{"elapsed 45m0s", "limit 45m0s"},
			wantCause:     shedengine.StuckSessionTimeout,
		},
		{
			name:           "a provider that never came up",
			result:         shuttleengine.Result{Outcome: shuttleengine.OutcomeDied, NotStarted: true},
			wantErr:        "shuttle run outcome died",
			wantNotStarted: true,
		},
		{
			name:           "a provider that never came up and reported why",
			result:         shuttleengine.Result{Outcome: shuttleengine.OutcomeDied, NotStarted: true, StartError: "no pane: tmux is gone"},
			wantErr:        "no pane: tmux is gone",
			wantNotStarted: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			table := multiLLMTable(t.TempDir(), 0)
			table.Timeout = tt.tableTimeout
			table.Seats[0].Timeout = tt.chairTimeout
			output := table.Chair().Outputs[0]
			producer := NewMultiLLMProducer("multi", table, &shedfake.SeatRunner{
				Results: []seatengine.Result{{Chair: tt.result, ChairOutputs: []string{output}}},
			}, multiLLMFixedNow).ParentSettlesGates(parentGate)
			findingsPath := filepath.Join(t.TempDir(), "gate-findings", "multi.md")
			if tt.keepFindings {
				producer.KeepGateFindings(findingsPath)
			}
			if tt.preWritten {
				if err := os.MkdirAll(filepath.Dir(findingsPath), 0o755); err != nil {
					t.Fatalf("MkdirAll() error = %v", err)
				}
				if err := os.WriteFile(findingsPath, []byte("an earlier call's findings"), 0o644); err != nil {
					t.Fatalf("WriteFile() error = %v", err)
				}
			}

			outcome, pointer, err := producer.Call(context.Background())

			got, readErr := os.ReadFile(findingsPath)
			switch {
			case tt.wantFindings == "" && readErr == nil:
				t.Errorf("findings file holds %q, want none", got)
			case tt.wantFindings != "" && string(got) != tt.wantFindings:
				t.Errorf("findings file = %q (%v), want %q", got, readErr, tt.wantFindings)
			}
			tt.wantReason = strings.ReplaceAll(tt.wantReason, "{path}", findingsPath)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Call() error = %v, want one containing %q", err, tt.wantErr)
				}
				if errors.Is(err, shuttleengine.ErrNotStarted) != tt.wantNotStarted {
					t.Errorf("Call() error = %v, want wrapping ErrNotStarted = %v", err, tt.wantNotStarted)
				}
				if errors.Is(err, shuttleengine.ErrAgentDied) != tt.wantDied {
					t.Errorf("Call() error = %v, want wrapping ErrAgentDied = %v", err, tt.wantDied)
				}
				if errors.Is(err, shuttleengine.ErrAgentDiedOnAPIError) != tt.wantDiedOnAPIError {
					t.Errorf("Call() error = %v, want wrapping ErrAgentDiedOnAPIError = %v", err, tt.wantDiedOnAPIError)
				}
				if outcome != "" || !reflect.DeepEqual(pointer, shedengine.OutputPointer{}) {
					t.Errorf("Call() = %q, %+v on error, want the zero outcome and pointer", outcome, pointer)
				}
				return
			}
			if err != nil {
				t.Fatalf("Call() error = %v, want nil", err)
			}
			want := shedengine.OutputPointer{Path: output, GateAttempts: tt.wantAttempts, GateSpans: tt.wantSpans, Reason: tt.wantReason, StuckCause: tt.wantCause}
			if tt.wantEmptyPath {
				want.Path = ""
			}
			if tt.wantReasonHas != nil {
				for _, part := range tt.wantReasonHas {
					if !strings.Contains(pointer.Reason, part) {
						t.Errorf("Call() reason = %q, want it to carry %q", pointer.Reason, part)
					}
				}
				want.Reason = pointer.Reason
			}
			if outcome != tt.wantOutcome || !reflect.DeepEqual(pointer, want) {
				t.Errorf("Call() = %q, %+v, want %q, %+v", outcome, pointer, tt.wantOutcome, want)
			}
		})
	}
}

func TestMultiLLMProducer_MapsAWriterThatEndedTheStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const label = "writer seat advisor-1 of part advisor-1"
	two := 2
	acceptErr := errors.New("handle-dangling")
	// parentGate is the entry the producer below is told only the run's parent settles.
	const parentGate = "drift"
	tests := []struct {
		name string
		// seat is the writer's result, whose Outputs the test fills in.
		seat      seatengine.SeatResult
		cancelled bool
		// tableTimeout and seatTimeout are the limits the table and the writer seat carry.
		tableTimeout, seatTimeout time.Duration
		// wantReason holds the values the reason carries; {path} stands for the seat's findings path.
		wantReason   []string
		wantAttempts *int
		wantFindings string
		// wantCause is the cause the Stuck pointer names.
		wantCause shedengine.StuckCause
		// wantErr is a substring of the error, and "" means a Stuck outcome.
		wantErr            string
		wantNotStarted     bool
		wantSetupScreen    bool
		wantDied           bool
		wantDiedOnAPIError bool
	}{
		{name: "a start failure", seat: seatengine.SeatResult{StartError: "no pane"}, wantErr: label + " did not start", wantNotStarted: true},
		{name: "a start failure on the setup screen", seat: seatengine.SeatResult{StartError: "setup screen", SetupScreen: true}, wantErr: label, wantNotStarted: true, wantSetupScreen: true},
		{name: "a died run", seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDied}, wantErr: label + " ended without finishing", wantDied: true},
		{
			name: "a run ended on an uncleared API-error stall names the error",
			seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeAPIError, Result: shuttleengine.Result{
				Outcome: shuttleengine.OutcomeAPIError, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded",
			}},
			wantErr:            "overloaded",
			wantDied:           true,
			wantDiedOnAPIError: true,
		},
		{name: "a wait error", seat: seatengine.SeatResult{StrandGUID: "guid", WaitErr: errors.New("wait failed")}, wantErr: "wait error wait failed", wantDied: true},
		{
			name: "a timeout reads the elapsed time, the table's limit and the last session state",
			seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeTimeout, Result: shuttleengine.Result{
				StartedAt:     time.Date(2026, 8, 15, 9, 0, 0, 0, time.UTC),
				EndedAt:       time.Date(2026, 8, 15, 9, 20, 0, 0, time.UTC),
				SessionStates: []shuttleengine.SessionState{{Name: shuttleengine.SessionAsking, Cause: "question"}},
			}},
			tableTimeout: 20 * time.Minute,
			wantReason:   []string{label, "elapsed 20m0s", "limit 20m0s", "asking (cause question)"},
			wantCause:    shedengine.StuckSessionTimeout,
		},
		{
			name:         "a timeout with no times or states and the seat's own limit",
			seat:         seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeTimeout},
			tableTimeout: 20 * time.Minute,
			seatTimeout:  10 * time.Minute,
			wantReason:   []string{label, "limit 10m0s"},
			wantCause:    shedengine.StuckSessionTimeout,
		},
		{
			name:         "a failed gate keeps its findings in the seat's file",
			seat:         seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDone, Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 2, Findings: "the part's findings"}}},
			wantReason:   []string{label, "after 2 attempts", "{path}"},
			wantAttempts: &two,
			wantFindings: "the part's findings",
			wantCause:    shedengine.StuckGateAttempts,
		},
		{
			name: "a gate that failed on an entry only the parent settles names the gate-parent cause",
			seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDone, Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 2, Findings: "the part's findings", Entries: []shuttleengine.GateEntryOutcome{
				{Name: parentGate, State: shuttleengine.GateEntryFailed},
			}}}},
			wantReason:   []string{label, "{path}"},
			wantAttempts: &two,
			wantFindings: "the part's findings",
			wantCause:    shedengine.StuckGateParent,
		},
		{name: "an accept error", seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDone, AcceptErr: acceptErr}, wantReason: []string{label, "handle-dangling"}},
		{name: "a writer lost at resume with outputs missing", seat: seatengine.SeatResult{}, wantReason: []string{label, "resume"}},
		{name: "an unrecognized outcome", seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: "vanished"}, wantErr: `"vanished"`},
		{name: "a cancelled context", seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeTimeout}, cancelled: true, wantErr: "context cancelled"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			table := multiLLMTable(t.TempDir(), 1)
			table.Timeout = tt.tableTimeout
			table.Seats[1].Timeout = tt.seatTimeout
			writerOutput := table.Seats[1].Outputs[0]
			findingsPath := filepath.Join(t.TempDir(), "findings", "writer.md")
			seat := tt.seat
			seat.Name, seat.Writer, seat.EndedStep, seat.Outputs, seat.GateFindingsPath = "advisor-1", true, true, []string{writerOutput}, findingsPath
			chair := shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}
			// An earlier advisor that did not end the step must not be mistaken for the writer.
			bystander := seatengine.SeatResult{Name: "bystander", Outcome: shuttleengine.OutcomeDied}
			producer := NewMultiLLMProducer("multi", table, &shedfake.SeatRunner{
				Results: []seatengine.Result{{Chair: chair, ChairOutputs: table.Chair().Outputs, Advisors: []seatengine.SeatResult{bystander, seat}}},
			}, multiLLMFixedNow).ParentSettlesGates(parentGate)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelled {
				cancel()
			}

			outcome, pointer, err := producer.Call(ctx)

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Call() error = %v, want one containing %q", err, tt.wantErr)
				}
				if errors.Is(err, shuttleengine.ErrNotStarted) != tt.wantNotStarted || errors.Is(err, shuttleengine.ErrAgentDied) != tt.wantDied {
					t.Errorf("Call() error = %v, want wrapping ErrNotStarted = %v and ErrAgentDied = %v", err, tt.wantNotStarted, tt.wantDied)
				}
				if errors.Is(err, shuttleengine.ErrSetupScreen) != tt.wantSetupScreen {
					t.Errorf("Call() error = %v, want wrapping ErrSetupScreen = %v", err, tt.wantSetupScreen)
				}
				if errors.Is(err, shuttleengine.ErrAgentDiedOnAPIError) != tt.wantDiedOnAPIError {
					t.Errorf("Call() error = %v, want wrapping ErrAgentDiedOnAPIError = %v", err, tt.wantDiedOnAPIError)
				}
				if outcome != "" || !reflect.DeepEqual(pointer, shedengine.OutputPointer{}) {
					t.Errorf("Call() = %q, %+v on error, want the zero outcome and pointer", outcome, pointer)
				}
				return
			}
			if err != nil {
				t.Fatalf("Call() error = %v, want nil", err)
			}
			for _, part := range tt.wantReason {
				if part = strings.ReplaceAll(part, "{path}", findingsPath); !strings.Contains(pointer.Reason, part) {
					t.Errorf("Call() reason = %q, want it to carry %q", pointer.Reason, part)
				}
			}
			want := shedengine.OutputPointer{Path: writerOutput, GateAttempts: tt.wantAttempts, Reason: pointer.Reason, StuckCause: tt.wantCause}
			if outcome != shedengine.Stuck || !reflect.DeepEqual(pointer, want) {
				t.Errorf("Call() = %q, %+v, want %q, %+v", outcome, pointer, shedengine.Stuck, want)
			}
			got, readErr := os.ReadFile(findingsPath)
			if tt.wantFindings == "" && readErr == nil {
				t.Errorf("findings file holds %q, want none", got)
			}
			if tt.wantFindings != "" && string(got) != tt.wantFindings {
				t.Errorf("findings file = %q (%v), want %q", got, readErr, tt.wantFindings)
			}
		})
	}
}

func TestMultiLLMProducer_ErrorExits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boom := errors.New("boom")
	tests := []struct {
		name         string
		runner       func() *shedfake.SeatRunner
		build        func(table seatengine.Table, runner *shedfake.SeatRunner) *MultiLLMProducer
		wantIs       error
		wantArchived bool
		wantRun      int
		wantProbe    int
	}{
		{name: "a table source error", runner: func() *shedfake.SeatRunner { return &shedfake.SeatRunner{} }, build: func(_ seatengine.Table, runner *shedfake.SeatRunner) *MultiLLMProducer {
			return NewMultiLLMProducerSourced("multi", func() (seatengine.Table, error) { return seatengine.Table{}, boom }, runner, multiLLMFixedNow, nil)
		}, wantIs: boom},
		{name: "a preparation error", runner: func() *shedfake.SeatRunner { return &shedfake.SeatRunner{} }, build: func(table seatengine.Table, runner *shedfake.SeatRunner) *MultiLLMProducer {
			return NewMultiLLMProducerSourced("multi", func() (seatengine.Table, error) { return table, nil }, runner, multiLLMFixedNow, func() (string, error) { return "", boom })
		}, wantIs: boom, wantProbe: 1},
		{name: "a probe error", runner: func() *shedfake.SeatRunner { return &shedfake.SeatRunner{ProbeErrs: []error{boom}} }, wantIs: boom, wantProbe: 1},
		{name: "a resume error", runner: func() *shedfake.SeatRunner {
			return &shedfake.SeatRunner{LiveTables: []seatengine.LiveTable{{Chair: liveChair}}, ResumeErrs: []error{boom}}
		}, wantIs: boom, wantProbe: 1},
		{name: "a run error", runner: func() *shedfake.SeatRunner { return &shedfake.SeatRunner{Errs: []error{boom}} }, wantIs: boom, wantArchived: true, wantRun: 1, wantProbe: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			table := multiLLMTable(t.TempDir(), 1)
			paths := writeTableFiles(t, table)
			runner := tt.runner()
			producer := NewMultiLLMProducer("multi", table, runner, multiLLMFixedNow)
			if tt.build != nil {
				producer = tt.build(table, runner)
			}

			_, _, err := producer.Call(context.Background())

			if !errors.Is(err, tt.wantIs) || !strings.Contains(err.Error(), "multi (seats)") {
				t.Errorf("Call() error = %v, want it to wrap %v and name the producer and engine", err, tt.wantIs)
			}
			if runner.Calls != tt.wantRun || runner.ProbeCalls != tt.wantProbe {
				t.Errorf("Run/Probe calls = %d/%d, want %d/%d", runner.Calls, runner.ProbeCalls, tt.wantRun, tt.wantProbe)
			}
			for _, path := range paths {
				_, statErr := os.Stat(path)
				if archived := errors.Is(statErr, os.ErrNotExist); archived != tt.wantArchived {
					t.Errorf("output %s archived = %v, want %v", path, archived, tt.wantArchived)
				}
			}
		})
	}
}

// TestProducers_Flow drives each adapter kind through one call to the outcome, pointer and effects it wires together.
func TestProducers_Flow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// build returns the producer and the check of what its call left behind.
		build func(t *testing.T) (shedengine.ShedProducer, func(t *testing.T, ptr shedengine.OutputPointer))
		want  shedengine.Outcome
	}{
		{
			name: "burler review half accepts and records",
			want: shedengine.Stuck,
			build: func(t *testing.T) (shedengine.ShedProducer, func(*testing.T, shedengine.OutputPointer)) {
				runDir := t.TempDir()
				runner := &shedfake.BurlerHalfRunner{ReviewResults: []burlerengine.ReviewResult{reviewDone("d1")}}
				return newReviewProducer(t, runDir, runner, newHalfSpec()), func(t *testing.T, ptr shedengine.OutputPointer) {
					if digest, found, err := readAcceptance(runDir, 1); err != nil || !found || digest != "d1" {
						t.Errorf("acceptance record = %q, %v, %v; want d1", digest, found, err)
					}
					if ptr.Path != roundReviewPath(runDir, 1) || !ptr.BudgetExempt {
						t.Errorf("pointer = %+v; want round 1's review, BudgetExempt", ptr)
					}
				}
			},
		},
		{
			name: "burler fix half with a failed gate archives the round",
			want: shedengine.Stuck,
			build: func(t *testing.T) (shedengine.ShedProducer, func(*testing.T, shedengine.OutputPointer)) {
				runDir := t.TempDir()
				writeAcceptedRound(t, runDir, 1, "d1")
				gated := burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Attempts: 3}}
				runner := &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{gated}}
				return newFixProducer(t, runDir, runner, newHalfSpec()), func(t *testing.T, ptr shedengine.OutputPointer) {
					requireArchived(t, runDir, "round-1-review.md", 1)
					requireArchived(t, runDir, "round-1-acceptance.md", 1)
					if ptr.Path != "" || ptr.StuckCause != shedengine.StuckGateAttempts {
						t.Errorf("pointer = %+v; want no path and the gate-attempts cause", ptr)
					}
				}
			},
		},
		{
			name: "webster done points at its summary",
			want: shedengine.Done,
			build: func(t *testing.T) (shedengine.ShedProducer, func(*testing.T, shedengine.OutputPointer)) {
				deps := websterDepsWithScratch(t)
				fake := &fakeWebsterRunner{result: websterengine.RunResult{Outcome: "done"}}
				return NewWebsterProducer("loom", fake.run, deps), func(t *testing.T, ptr shedengine.OutputPointer) {
					if want := summaryparser.Path(deps.Geom.WebsterDir); ptr.Path != want {
						t.Errorf("pointer path = %q; want %q", ptr.Path, want)
					}
				}
			},
		},
		{
			name: "webster stuck carries its reason",
			want: shedengine.Stuck,
			build: func(t *testing.T) (shedengine.ShedProducer, func(*testing.T, shedengine.OutputPointer)) {
				fake := &fakeWebsterRunner{result: websterengine.RunResult{Outcome: "stuck", StuckReason: "batch 2 refused"}}
				return NewWebsterProducer("loom", fake.run, websterDepsWithScratch(t)), func(t *testing.T, ptr shedengine.OutputPointer) {
					if ptr.Reason != "batch 2 refused" {
						t.Errorf("reason = %q; want the run's stuck reason", ptr.Reason)
					}
				}
			},
		},
		{
			name: "weaver done points at its summary",
			want: shedengine.Done,
			build: func(t *testing.T) (shedengine.ShedProducer, func(*testing.T, shedengine.OutputPointer)) {
				deps := weaverDeps(t)
				calls := new(int)
				return NewWeaverProducer("loom", weaverRunner(weaverengine.RunResult{Outcome: "done"}, nil, calls), deps), func(t *testing.T, ptr shedengine.OutputPointer) {
					if want := summaryparser.Path(deps.Geom.RunDir); ptr.Path != want || *calls != 1 {
						t.Errorf("pointer path = %q after %d runs; want %q after one", ptr.Path, *calls, want)
					}
				}
			},
		},
		{
			name: "multiLLM probes before it archives and runs to done",
			want: shedengine.Done,
			build: func(t *testing.T) (shedengine.ShedProducer, func(*testing.T, shedengine.OutputPointer)) {
				table := multiLLMTable(t.TempDir(), 1)
				paths := writeTableFiles(t, table)
				runner := &shedfake.SeatRunner{Results: []seatengine.Result{{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, ChairOutputs: table.Chair().Outputs}}}
				var probesWhenPrepared int
				var staleWhenPrepared []bool
				prepare := func() (string, error) {
					probesWhenPrepared = runner.ProbeCalls
					for _, path := range paths {
						_, err := os.Stat(path)
						staleWhenPrepared = append(staleWhenPrepared, err == nil)
					}
					return "", nil
				}
				producer := NewMultiLLMProducerSourced("multi", func() (seatengine.Table, error) { return table, nil }, runner, multiLLMFixedNow, prepare)
				return producer, func(t *testing.T, ptr shedengine.OutputPointer) {
					if probesWhenPrepared != 1 {
						t.Errorf("probe calls when the preparation ran = %d, want 1", probesWhenPrepared)
					}
					if len(staleWhenPrepared) != len(paths) || slices.Contains(staleWhenPrepared, false) {
						t.Errorf("stale outputs present when the preparation ran = %v, want every output still in place", staleWhenPrepared)
					}
					for _, path := range paths {
						if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
							t.Errorf("output %s after the call: %v, want it archived", path, err)
						}
					}
					if ptr.Path != paths[0] {
						t.Errorf("pointer path = %q, want the chair's first output %q", ptr.Path, paths[0])
					}
				}
			},
		},
		{
			name: "command runs its command once",
			want: shedengine.Done,
			build: func(t *testing.T) (shedengine.ShedProducer, func(*testing.T, shedengine.OutputPointer)) {
				var ran []string
				setting := func(string, string) (any, error) { return "echo hi", nil }
				deps := CommandDeps{
					Setting:           setting,
					ExecutableSetting: setting,
					Lym:               "/bin/lym",
					Slug:              "slug-one",
					TaskDir:           func() (string, error) { return "", nil },
					Title:             func() string { return "T4: slug-one" },
					Dir:               "/hub/prime",
					LogPath:           func(string) string { return "/hub/logs/Open-Window.log" },
					Run: func(_ context.Context, _, command, _ string, _ time.Duration) (CommandResult, error) {
						ran = append(ran, command)
						return CommandResult{}, nil
					},
					Rerun: "lym batten run slug-one",
				}
				row := CommandRow{CommandModule: "batten", CommandKey: "open_command", Timeout: time.Second}
				return NewCommandProducer("Open-Window", row, deps), func(t *testing.T, _ shedengine.OutputPointer) {
					if want := []string{"echo hi"}; !slices.Equal(ran, want) {
						t.Errorf("ran %q; want %q", ran, want)
					}
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			producer, check := tt.build(t)
			check(t, shedfake.RequireOutcome(t, producer, tt.want))
		})
	}
}
