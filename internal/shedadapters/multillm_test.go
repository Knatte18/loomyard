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

	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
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

	t.Run("a live chair is resumed and the outputs are left alone", func(t *testing.T) {
		t.Parallel()
		table := multiLLMTable(t.TempDir(), 1)
		paths := writeTableFiles(t, table)
		runner := &shedfake.SeatRunner{
			LiveTables:    []seatengine.LiveTable{{Chair: liveChair}},
			ResumeResults: []seatengine.Result{{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, ChairOutputs: table.Chair().Outputs}},
		}
		producer := NewMultiLLMProducer("multi", table, runner, multiLLMFixedNow)

		ptr := shedfake.RequireOutcome(t, producer, shedengine.Done)

		if ptr.Path != paths[0] {
			t.Errorf("pointer path = %q, want the chair's first output %q", ptr.Path, paths[0])
		}
		if runner.ProbeCalls != 1 || runner.ResumeCalls != 1 || runner.Calls != 0 {
			t.Errorf("probe/resume/run calls = %d/%d/%d, want 1/1/0", runner.ProbeCalls, runner.ResumeCalls, runner.Calls)
		}
		for _, path := range paths {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("output %s after resuming: %v, want it untouched", path, err)
			}
		}
	})

	t.Run("a fresh table archives every seat's stale outputs before it runs", func(t *testing.T) {
		t.Parallel()
		table := multiLLMTable(t.TempDir(), 2)
		paths := writeTableFiles(t, table)
		runner := &shedfake.SeatRunner{}
		runner.RunFn = func(seatengine.Table) (seatengine.Result, error) {
			for _, path := range paths {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("output %s when Run starts: %v, want it archived", path, err)
				}
			}
			return seatengine.Result{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, ChairOutputs: table.Chair().Outputs}, nil
		}
		producer := NewMultiLLMProducer("multi", table, runner, multiLLMFixedNow)

		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if runner.ProbeCalls != 1 || runner.Calls != 1 || runner.ResumeCalls != 0 {
			t.Errorf("probe/resume/run calls = %d/%d/%d, want 1/0/1", runner.ProbeCalls, runner.ResumeCalls, runner.Calls)
		}
		archived, err := filepath.Glob(filepath.Join(filepath.Dir(paths[0]), "*20260102T030405Z*"))
		if err != nil || len(archived) != len(paths) {
			t.Errorf("archived files = %v (%v), want one per seat output", archived, err)
		}
	})

	t.Run("a table source is evaluated once per call and its table is probed and run", func(t *testing.T) {
		t.Parallel()
		table := multiLLMTable(t.TempDir(), 1)
		evaluations := 0
		source := func() (seatengine.Table, error) {
			evaluations++
			return table, nil
		}
		runner := &shedfake.SeatRunner{Results: []seatengine.Result{{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, ChairOutputs: table.Chair().Outputs}}}
		producer := NewMultiLLMProducerSourced("multi", source, runner, multiLLMFixedNow, nil)

		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if evaluations != 1 {
			t.Errorf("table source evaluations = %d, want 1", evaluations)
		}
		want := table
		want.RowName = "multi"
		if !reflect.DeepEqual(runner.GotProbeTables, []seatengine.Table{want}) || !reflect.DeepEqual(runner.GotTables, []seatengine.Table{want}) {
			t.Errorf("probed tables = %+v, run tables = %+v, want the source's table named for the producer's row in both", runner.GotProbeTables, runner.GotTables)
		}
	})

	t.Run("the preparation runs after the probe and before the archive on the fresh path", func(t *testing.T) {
		t.Parallel()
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

		shedfake.RequireOutcome(t, producer, shedengine.Done)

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
	})

	t.Run("the preparation never runs when the probe finds a live chair", func(t *testing.T) {
		t.Parallel()
		table := multiLLMTable(t.TempDir(), 1)
		runner := &shedfake.SeatRunner{
			LiveTables:    []seatengine.LiveTable{{Chair: liveChair}},
			ResumeResults: []seatengine.Result{{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, ChairOutputs: table.Chair().Outputs}},
		}
		prepared := false
		producer := NewMultiLLMProducerSourced("multi", func() (seatengine.Table, error) { return table, nil }, runner, multiLLMFixedNow, func() (string, error) {
			prepared = true
			return "amendment", nil
		})

		shedfake.RequireOutcome(t, producer, shedengine.Done)

		if prepared || runner.ResumeCalls != 1 {
			t.Errorf("preparation ran = %v, resume calls = %d, want it unrun on a resume", prepared, runner.ResumeCalls)
		}
		if len(runner.GotResumeTables) != 1 || runner.GotResumeTables[0].Amendment != "" {
			t.Errorf("resumed tables = %+v, want one carrying no amendment", runner.GotResumeTables)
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

		if len(runner.GotTables) != 1 || runner.GotTables[0].Amendment != "\nFresh start.\n" {
			t.Errorf("run tables = %+v, want one carrying the preparation's amendment", runner.GotTables)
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
			name:         "done with a gate whose entries recorded no spans",
			result:       shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: true, Attempts: 1, Entries: []shuttleengine.GateEntryOutcome{{Name: "plan-parse"}}}},
			wantOutcome:  shedengine.Done,
			wantAttempts: &one,
		},
		{
			name: "done with a failing gate",
			result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 2, Reason: "the gate said no", Entries: []shuttleengine.GateEntryOutcome{
				{Name: "plan-parse", Spans: []shuttleengine.GateSpan{{Kind: shuttleengine.GateSpanGate, Start: at(0, 0), End: at(1, 0)}, {Kind: shuttleengine.GateSpanRework, Start: at(1, 0), End: at(9, 0)}}},
			}}},
			wantOutcome:  shedengine.Stuck,
			wantAttempts: &two,
			wantSpans: []shedengine.GateSpan{
				{Gate: "plan-parse", Kind: shedengine.GateSpanKindGate, Start: "2026-08-15T09:00:00Z", End: "2026-08-15T09:00:01Z"},
				{Gate: "plan-parse", Kind: shedengine.GateSpanKindRework, Start: "2026-08-15T09:00:01Z", End: "2026-08-15T09:00:09Z"},
			},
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
			name: "done with a gate that failed on another entry after the parent's entry passed",
			result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 3, Reason: "no description", Entries: []shuttleengine.GateEntryOutcome{
				{Name: parentGate, State: shuttleengine.GateEntryPassed},
				{Name: "description", State: shuttleengine.GateEntryFailed},
			}}},
			wantOutcome:  shedengine.Stuck,
			wantAttempts: &three,
			wantReason:   "no description",
			wantCause:    shedengine.StuckGateAttempts,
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
			name:               "a death in an API-error stall names the error",
			result:             shuttleengine.Result{Outcome: shuttleengine.OutcomeDied, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded"},
			wantErr:            "shuttle run outcome died: shuttle: the agent died before it wrote its outputs (shuttle: the agent's session stood stalled on an API error: overloaded)",
			wantDied:           true,
			wantDiedOnAPIError: true,
		},
		{
			name:               "an uncleared API-error stall maps as a death in one",
			result:             shuttleengine.Result{Outcome: shuttleengine.OutcomeAPIError, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded"},
			wantErr:            "shuttle run outcome api-error: shuttle: the agent died before it wrote its outputs (shuttle: the agent's session stood stalled on an API error: overloaded)",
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
			wantReason:    "multi (seats): the chair's session timed out and was stopped; elapsed 30m0s, limit 30m0s, last session state idle-stalled (cause interrupted); way forward: run lym loom resume, which starts the row over in a fresh session",
			wantCause:     shedengine.StuckSessionTimeout,
		},
		{
			name:          "a timeout with no times, no states and no limit reads unknown and none recorded",
			result:        shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout},
			wantOutcome:   shedengine.Stuck,
			wantEmptyPath: true,
			wantReason:    "multi (seats): the chair's session timed out and was stopped; elapsed unknown, limit unknown, last session state none recorded; way forward: run lym loom resume, which starts the row over in a fresh session",
			wantCause:     shedengine.StuckSessionTimeout,
		},
		{
			name:          "a timeout names the chair seat's own limit over the table's",
			result:        shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout, StartedAt: at(0, 0), EndedAt: at(0, 0).Add(45 * time.Minute), SessionStates: []shuttleengine.SessionState{{Name: shuttleengine.SessionBusy}}},
			tableTimeout:  30 * time.Minute,
			chairTimeout:  45 * time.Minute,
			wantOutcome:   shedengine.Stuck,
			wantEmptyPath: true,
			wantReason:    "multi (seats): the chair's session timed out and was stopped; elapsed 45m0s, limit 45m0s, last session state busy; way forward: run lym loom resume, which starts the row over in a fresh session",
			wantCause:     shedengine.StuckSessionTimeout,
		},
		{name: "a timeout of a chair that never started", result: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout, NotStarted: true}, wantErr: "shuttle run outcome timeout", wantNotStarted: true},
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
		{name: "an unrecognized outcome", result: shuttleengine.Result{Outcome: "vanished"}, wantErr: `unrecognized shuttle outcome "vanished"`},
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
			if outcome != tt.wantOutcome || !reflect.DeepEqual(pointer, want) {
				t.Errorf("Call() = %q, %+v, want %q, %+v", outcome, pointer, tt.wantOutcome, want)
			}
		})
	}
}

func TestMultiLLMProducer_MapsAWriterThatEndedTheStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		label      = "writer seat advisor-1 of part advisor-1"
		wayForward = "way forward: re-run the row with lym loom resume, which starts every part over unless the chair is still live"
	)
	two := 2
	acceptErr := errors.New("handle-dangling")
	// parentGate is the entry the producer below is told only the run's parent settles.
	const parentGate = "drift"
	tests := []struct {
		name string
		// seat is the writer's result, whose Outputs the test fills in.
		seat seatengine.SeatResult
		// chair is the chair's result, a done one when zero.
		chair     shuttleengine.Result
		cancelled bool
		// tableTimeout and seatTimeout are the limits the table and the writer seat carry.
		tableTimeout, seatTimeout time.Duration
		// wantReason may hold {path}, which stands for the seat's findings path.
		wantReason   string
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
		{name: "a start failure on the setup screen", seat: seatengine.SeatResult{StartError: "setup screen", SetupScreen: true}, wantErr: label + " did not start", wantNotStarted: true, wantSetupScreen: true},
		{name: "a died run", seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDied}, wantErr: label + " ended without finishing", wantDied: true},
		{
			name: "a died run in an API-error stall names the error",
			seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDied, Result: shuttleengine.Result{
				Outcome: shuttleengine.OutcomeDied, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded",
			}},
			wantErr:            "(shuttle: the agent's session stood stalled on an API error: overloaded)",
			wantDied:           true,
			wantDiedOnAPIError: true,
		},
		{
			name: "a run ended on an uncleared API-error stall names the error",
			seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeAPIError, Result: shuttleengine.Result{
				Outcome: shuttleengine.OutcomeAPIError, DeathCause: shuttleengine.SessionCauseAPIError, APIError: "overloaded",
			}},
			wantErr:            "(shuttle: the agent's session stood stalled on an API error: overloaded)",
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
			wantReason:   label + " timed out; elapsed 20m0s, limit 20m0s, last session state asking (cause question); " + wayForward,
			wantCause:    shedengine.StuckSessionTimeout,
		},
		{
			name:         "a timeout with no times or states and the seat's own limit",
			seat:         seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeTimeout},
			tableTimeout: 20 * time.Minute,
			seatTimeout:  10 * time.Minute,
			wantReason:   label + " timed out; elapsed unknown, limit 10m0s, last session state none recorded; " + wayForward,
			wantCause:    shedengine.StuckSessionTimeout,
		},
		{
			name:         "a failed gate keeps its findings in the seat's file",
			seat:         seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDone, Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 2, Findings: "the part's findings"}}},
			wantReason:   label + ": gate did not pass after 2 attempts; findings: {path}; " + wayForward,
			wantAttempts: &two,
			wantFindings: "the part's findings",
			wantCause:    shedengine.StuckGateAttempts,
		},
		{
			name: "a gate that failed on an entry only the parent settles names the gate-parent cause",
			seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDone, Result: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: false, Attempts: 2, Findings: "the part's findings", Entries: []shuttleengine.GateEntryOutcome{
				{Name: parentGate, State: shuttleengine.GateEntryFailed},
			}}}},
			wantReason:   label + ": gate did not pass after 2 attempts; findings: {path}; " + wayForward,
			wantAttempts: &two,
			wantFindings: "the part's findings",
			wantCause:    shedengine.StuckGateParent,
		},
		{name: "an accept error", seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDone, AcceptErr: acceptErr}, wantReason: label + ": its part did not pass the part check: handle-dangling; " + wayForward},
		{name: "a writer lost at resume with outputs missing", seat: seatengine.SeatResult{}, wantReason: label + ": its outputs were missing at resume; " + wayForward},
		{name: "an unrecognized outcome", seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: "vanished"}, wantErr: `ended with the unrecognized outcome "vanished"`},
		{name: "the writer decides over a chair that also timed out", seat: seatengine.SeatResult{StrandGUID: "guid", Outcome: shuttleengine.OutcomeDone, AcceptErr: acceptErr}, chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeTimeout}, wantReason: label + ": its part did not pass the part check: handle-dangling; " + wayForward},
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
			chair := tt.chair
			if chair.Outcome == "" {
				chair.Outcome = shuttleengine.OutcomeDone
			}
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
				if tt.wantErr != "context cancelled" && !strings.Contains(err.Error(), wayForward) {
					t.Errorf("Call() error = %v, want it to end with the way forward", err)
				}
				if outcome != "" || !reflect.DeepEqual(pointer, shedengine.OutputPointer{}) {
					t.Errorf("Call() = %q, %+v on error, want the zero outcome and pointer", outcome, pointer)
				}
				return
			}
			if err != nil {
				t.Fatalf("Call() error = %v, want nil", err)
			}
			want := shedengine.OutputPointer{Path: writerOutput, GateAttempts: tt.wantAttempts, Reason: strings.ReplaceAll(tt.wantReason, "{path}", findingsPath), StuckCause: tt.wantCause}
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
	stuck := seatengine.ErrSeatNotStopped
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
		{name: "a probe that cannot stop a seat", runner: func() *shedfake.SeatRunner { return &shedfake.SeatRunner{ProbeErrs: []error{stuck}} }, wantIs: stuck, wantProbe: 1},
		{name: "a resume error", runner: func() *shedfake.SeatRunner {
			return &shedfake.SeatRunner{LiveTables: []seatengine.LiveTable{{Chair: liveChair}}, ResumeErrs: []error{boom}}
		}, wantIs: boom, wantProbe: 1},
		{name: "a run error", runner: func() *shedfake.SeatRunner { return &shedfake.SeatRunner{Errs: []error{boom}} }, wantIs: boom, wantArchived: true, wantRun: 1, wantProbe: 1},
		{name: "a run that cannot stop a seat", runner: func() *shedfake.SeatRunner { return &shedfake.SeatRunner{Errs: []error{stuck}} }, wantIs: stuck, wantArchived: true, wantRun: 1, wantProbe: 1},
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
