// step_test.go covers (*Shed).Step's routing arms (one test per arm stepLocked's switch takes),
// its shared preamble (preflight's parent-dir creation and validate-before-lock ordering), and its
// per-call lock window (the ErrShedBusy refusal and the release-between-calls property that makes
// stepping possible at all). It reuses newTestShed, seedStatus, readStatus, commonSeed,
// fixedOutcomeProducer, funcProducer, and assertRFC3339UTC from testsupport_test.go rather than
// redeclaring any of them.

package shedengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStep_DoneWithNonEmptyOnDone(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	producer := fixedOutcomeProducer(Done, "out.md")
	shed.Producers = []ProducerDef{
		{Name: "A", Producer: producer, OnDone: "B"},
		{Name: "B", Producer: fixedOutcomeProducer(Done, "")},
	}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
	if res.Producer != "A" {
		t.Errorf("Producer = %q; want %q", res.Producer, "A")
	}
	if res.Outcome != Done {
		t.Errorf("Outcome = %q; want %q", res.Outcome, Done)
	}
	if res.Next != "B" {
		t.Errorf("Next = %q; want %q", res.Next, "B")
	}
	if res.State != StateRunning {
		t.Errorf("State = %q; want %q", res.State, StateRunning)
	}
	if len(res.History) != 1 {
		t.Fatalf("len(History) = %d; want 1", len(res.History))
	}
	if res.History[0].Producer != "A" || res.History[0].Outcome != Done || res.History[0].Output != "out.md" {
		t.Errorf("History[0] = %+v; want Producer A, Outcome done, Output out.md", res.History[0])
	}
	assertRFC3339UTC(t, res.History[0].At)
	assertCallTimed(t, res.History[0])

	got := readStatus(t, statusPath, statusLockPath)
	if got.CurrentProducer != "B" || got.State != StateRunning {
		t.Errorf("persisted CurrentProducer/State = %q/%q; want B/running", got.CurrentProducer, got.State)
	}
}

func TestStep_DoneWithEmptyOnDone(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	producer := fixedOutcomeProducer(Done, "")
	shed.Producers = []ProducerDef{{Name: "Finalize", Producer: producer}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("Finalize"))

	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
	if res.State != StateDone {
		t.Errorf("State = %q; want %q", res.State, StateDone)
	}
	if res.Next != "Finalize" {
		t.Errorf("Next = %q; want %q -- never empty", res.Next, "Finalize")
	}

	got := readStatus(t, statusPath, statusLockPath)
	if got.State != StateDone {
		t.Errorf("persisted State = %q; want %q", got.State, StateDone)
	}
}

func TestStep_StuckWithinBudget(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	a := fixedOutcomeProducer(Stuck, "")
	shed.Producers = []ProducerDef{
		{Name: "A", Producer: a, OnStuck: "B"},
		{Name: "B", Producer: fixedOutcomeProducer(Done, "")},
	}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
	if res.Next != "B" {
		t.Errorf("Next = %q; want %q", res.Next, "B")
	}
	if res.State != StateRunning {
		t.Errorf("State = %q; want %q", res.State, StateRunning)
	}
	if len(res.History) != 1 {
		t.Fatalf("len(History) = %d; want 1", len(res.History))
	}
	assertCallTimed(t, res.History[0])
}

// assertCallTimed checks that entry carries the RFC 3339 UTC start of its producer call, no later than its verdict time.
func assertCallTimed(t *testing.T, entry HistoryEntry) {
	t.Helper()
	assertRFC3339UTC(t, entry.StartedAt)
	if entry.StartedAt > entry.At {
		t.Errorf("entry StartedAt = %q, At = %q; want the call's start no later than its verdict", entry.StartedAt, entry.At)
	}
}

func TestStep_StuckWithNoOnStuck(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	producer := fixedOutcomeProducer(Stuck, "")
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
	if res.State != StateBlocked {
		t.Errorf("State = %q; want %q", res.State, StateBlocked)
	}
	const wantReason = ReasonNoOnStuckTarget
	if res.Reason != wantReason {
		t.Errorf("Reason = %q; want %q", res.Reason, wantReason)
	}
	if len(res.History) != 1 {
		t.Fatalf("len(History) = %d; want 1", len(res.History))
	}
	assertCallTimed(t, res.History[0])
}

func TestStep_StuckAtBudgetBoundary(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	a := fixedOutcomeProducer(Stuck, "")
	shed.Producers = []ProducerDef{
		{Name: "A", Producer: a, OnStuck: "A", MaxBounces: 3},
	}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	// Three bounces within budget.
	for i := 0; i < 3; i++ {
		res, err := shed.Step(context.Background())
		if err != nil {
			t.Fatalf("Step %d (...) = _, %v; want nil error", i, err)
		}
		if res.State != StateRunning {
			t.Fatalf("Step %d State = %q; want %q", i, res.State, StateRunning)
		}
		if res.Next != "A" {
			t.Fatalf("Step %d Next = %q; want %q", i, res.Next, "A")
		}
	}

	// The fourth Stuck exhausts the budget and blocks.
	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("fourth Step(...) = _, %v; want nil error", err)
	}
	if res.State != StateBlocked {
		t.Errorf("fourth Step State = %q; want %q", res.State, StateBlocked)
	}
	const wantReason = ReasonBounceBudgetExhausted
	if !strings.HasPrefix(res.Reason, wantReason) {
		t.Errorf("fourth Step Reason = %q; want prefix %q", res.Reason, wantReason)
	}
	if a.calls != 4 {
		t.Errorf("a.calls = %d; want 4", a.calls)
	}
}

func TestStep_PauseRequested(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range []struct {
		name       string
		by         string
		wantReason string
	}{
		{"without a label", "", "pause requested"},
		{"with a label", "orch", "pause requested by orch"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)

			producer := fixedOutcomeProducer(Done, "")
			shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
			seed := commonSeed("A")
			seed.PauseRequested = true
			seed.PauseRequestedBy = tt.by
			seedStatus(t, statusPath, statusLockPath, seed)

			res, err := shed.Step(context.Background())
			if err != nil {
				t.Fatalf("Step(...) = _, %v; want nil error", err)
			}
			if res.Producer != "" {
				t.Errorf("Producer = %q; want empty", res.Producer)
			}
			if res.State != StatePaused {
				t.Errorf("State = %q; want %q", res.State, StatePaused)
			}

			got := readStatus(t, statusPath, statusLockPath)
			if got.PauseRequested || got.PauseRequestedBy != "" {
				t.Errorf("persisted PauseRequested, PauseRequestedBy = %v, %q; want false, empty", got.PauseRequested, got.PauseRequestedBy)
			}
			if producer.calls != 0 {
				t.Errorf("producer.calls = %d; want 0", producer.calls)
			}
			if res.Reason != tt.wantReason || got.PauseReason != tt.wantReason {
				t.Errorf("Reason, persisted PauseReason = %q, %q; want %q for both", res.Reason, got.PauseReason, tt.wantReason)
			}
		})
	}

	// A context cancelled before Step, with no pause request, takes the same branch with its own reason.
	cancelledShed, cancelledStatusPath, _, cancelledStatusLockPath := newTestShed(t)
	cancelledProducer := fixedOutcomeProducer(Done, "")
	cancelledShed.Producers = []ProducerDef{{Name: "A", Producer: cancelledProducer}}
	seedStatus(t, cancelledStatusPath, cancelledStatusLockPath, commonSeed("A"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	res, err := cancelledShed.Step(ctx)
	if err != nil {
		t.Fatalf("Step(cancelled) = _, %v; want nil error", err)
	}
	if res.State != StatePaused {
		t.Errorf("cancelled State = %q; want %q", res.State, StatePaused)
	}
	if res.Reason != "cancelled" {
		t.Errorf("cancelled Reason = %q; want %q", res.Reason, "cancelled")
	}
	if got := readStatus(t, cancelledStatusPath, cancelledStatusLockPath); got.PauseReason != "cancelled" {
		t.Errorf("cancelled persisted PauseReason = %q; want %q", got.PauseReason, "cancelled")
	}
	if cancelledProducer.calls != 0 {
		t.Errorf("cancelled producer.calls = %d; want 0", cancelledProducer.calls)
	}
}

func TestStep_CancelledContextWithProducerError(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	ctx, cancel := context.WithCancel(context.Background())
	producer := &funcProducer{}
	producer.fn = func(innerCtx context.Context) (Outcome, OutputPointer, error) {
		cancel()
		return "", OutputPointer{}, ctx.Err()
	}
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	res, err := shed.Step(ctx)
	if err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
	if res.Producer != "A" {
		t.Errorf("Producer = %q; want %q", res.Producer, "A")
	}
	if res.Outcome != "" {
		t.Errorf("Outcome = %q; want empty", res.Outcome)
	}
	if res.State != StatePaused {
		t.Errorf("State = %q; want %q", res.State, StatePaused)
	}
	if res.Reason != "cancelled" {
		t.Errorf("Reason = %q; want %q", res.Reason, "cancelled")
	}
	if len(res.History) != 0 {
		t.Errorf("len(History) = %d; want 0 -- unchanged", len(res.History))
	}
}

func TestStep_ProducerHardErrorHealthyContext(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	wantMsg := "disk full"
	producer := &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
		return "", OutputPointer{}, errors.New(wantMsg)
	}}
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	res, err := shed.Step(context.Background())
	if err == nil {
		t.Fatalf("Step(...) = %+v, nil; want a non-nil error", res)
	}
	if !reflect.DeepEqual(res, StepResult{}) {
		t.Errorf("StepResult = %+v; want the zero value", res)
	}

	got := readStatus(t, statusPath, statusLockPath)
	if got.State != StateFailed {
		t.Errorf("persisted State = %q; want %q", got.State, StateFailed)
	}
	if got.Error != wantMsg {
		t.Errorf("persisted Error = %q; want %q", got.Error, wantMsg)
	}
}

func TestStep_UnrecognisedOutcome(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	producer := &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
		return Outcome("approved"), OutputPointer{}, nil
	}}
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	res, err := shed.Step(context.Background())
	if err == nil {
		t.Fatalf("Step(...) = %+v, nil; want a non-nil error", res)
	}

	got := readStatus(t, statusPath, statusLockPath)
	if got.State != StateFailed {
		t.Errorf("persisted State = %q; want %q", got.State, StateFailed)
	}
}

func TestStep_AlreadyDone(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	producer := fixedOutcomeProducer(Done, "")
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
	seed := commonSeed("A")
	seed.State = StateDone
	seed.History = []HistoryEntry{{Producer: "A", Outcome: Done, At: "2020-01-01T00:00:00Z"}}
	seedStatus(t, statusPath, statusLockPath, seed)

	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
	if res.Producer != "" {
		t.Errorf("Producer = %q; want empty", res.Producer)
	}
	if res.State != StateDone {
		t.Errorf("State = %q; want %q", res.State, StateDone)
	}
	if len(res.History) != len(seed.History) {
		t.Errorf("len(History) = %d; want %d -- unchanged", len(res.History), len(seed.History))
	}
	if producer.calls != 0 {
		t.Errorf("producer.calls = %d; want 0", producer.calls)
	}
}

func TestStep_ResumeFromHaltedStates(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		state     State
		resumedBy string
		// exemptStuck makes the producer return a budget-exempt Stuck that folds into the seeded last entry.
		exemptStuck bool
		wantBy      string
		wantPending string
	}{
		{name: "StateBlocked", state: StateBlocked, resumedBy: "orch", wantBy: "orch"},
		{name: "StateFailed", state: StateFailed, resumedBy: "orch", wantBy: "orch"},
		{name: "StateAwaiting", state: StateAwaiting, resumedBy: "orch", wantBy: "orch"},
		{name: "StatePaused", state: StatePaused, resumedBy: "orch"},
		{name: "EmptyResumedBy", state: StateBlocked},
		{name: "FoldKeepsLabelPending", state: StateBlocked, resumedBy: "orch", exemptStuck: true, wantPending: "orch"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)

			producer := fixedOutcomeProducer(Done, "")
			shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
			seed := commonSeed("A")
			seed.State = tt.state
			seed.Error = "seeded halt for resume test"
			if tt.exemptStuck {
				producer.fn = func(context.Context) (Outcome, OutputPointer, error) {
					return Stuck, OutputPointer{BudgetExempt: true}, nil
				}
				shed.Producers[0].OnStuck = "A"
				seed.History = []HistoryEntry{{Producer: "A", Outcome: Stuck, At: "2026-01-01T00:00:00Z", BudgetExempt: true, RoutedTo: "A"}}
			}
			shed.ResumedBy = tt.resumedBy
			seedStatus(t, statusPath, statusLockPath, seed)

			res, err := shed.Step(context.Background())
			if err != nil {
				t.Fatalf("Step(...) = _, %v; want nil error", err)
			}
			if !tt.exemptStuck && res.State != StateDone {
				t.Errorf("State = %q; want %q", res.State, StateDone)
			}
			if producer.calls != 1 {
				t.Errorf("producer.calls = %d; want 1 -- the producer must be called and the resume write must fire", producer.calls)
			}
			got := readStatus(t, statusPath, statusLockPath)
			last := got.History[len(got.History)-1]
			if last.By != tt.wantBy || got.PendingBy != tt.wantPending {
				t.Errorf("last entry By, PendingBy = %q, %q; want %q, %q", last.By, got.PendingBy, tt.wantBy, tt.wantPending)
			}
		})
	}
}

func TestStep_EmptyOutcomeWithError(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	producer := &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
		return "", OutputPointer{}, errors.New("boom")
	}}
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	if _, err := shed.Step(context.Background()); err == nil {
		t.Fatalf("Step(...) = _, nil; want a non-nil error")
	}

	got := readStatus(t, statusPath, statusLockPath)
	if len(got.History) != 0 {
		t.Errorf("persisted History = %+v; want none -- an outcome the producer never reached is no value to record", got.History)
	}
}

func TestStep_ErrShedBusy(t *testing.T) {
	tiergate.Require(t, 0)
	shed, _, lockPath, _ := newTestShed(t)
	shed.Producers = []ProducerDef{{Name: "A", Producer: fixedOutcomeProducer(Done, "")}}

	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("create lock parent dir: %v", err)
	}
	held, locked, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil {
		t.Fatalf("TryAcquireWriteLock(...) = _, _, %v", err)
	}
	if !locked {
		t.Fatalf("TryAcquireWriteLock(...) locked = false; want true")
	}

	_, err = shed.Step(context.Background())
	if !errors.Is(err, ErrShedBusy) {
		t.Fatalf("Step(...) error = %v; want errors.Is(err, ErrShedBusy)", err)
	}
	if !strings.Contains(err.Error(), "way forward:") || !strings.Contains(err.Error(), `"lym shed pause --after <current_producer>"`) || !strings.Contains(err.Error(), "lym shed status") {
		t.Errorf("Step(...) error = %q; want a way forward naming lym shed pause --after <current_producer> and lym shed status", err.Error())
	}
	if _, err := shed.Run(context.Background()); !errors.Is(err, ErrShedBusy) || !strings.Contains(err.Error(), "way forward: \"lym shed pause --after <current_producer>\"") {
		t.Errorf("Run(...) error = %v; want ErrShedBusy carrying the same way forward", err)
	}
	shed.RunID = "some-slug"
	if _, err := shed.Step(context.Background()); err == nil || !strings.Contains(err.Error(), `"lym shed pause some-slug --after <current_producer>"`) || !strings.Contains(err.Error(), `"lym shed status some-slug"`) {
		t.Errorf("Step(...) on a Shed told RunID error = %v; want the pause and status verbs addressing some-slug", err)
	}
	shed.PauseWayForward = "lym batten pause some-slug"
	if _, err := shed.Step(context.Background()); err == nil || !strings.Contains(err.Error(), `"lym batten pause some-slug"`) || strings.Contains(err.Error(), "lym shed pause") {
		t.Errorf("Step(...) on a Shed told PauseWayForward error = %v; want the told command in place of the shed default", err)
	}
	shed.RunID, shed.PauseWayForward = "", ""

	// The way forward taken: the holder releases, and the refused call succeeds.
	statusPath := shed.StatusPath
	held.Release()
	seedStatus(t, statusPath, shed.StatusLockPath, commonSeed("A"))
	if _, err := shed.Step(context.Background()); err != nil {
		t.Errorf("Step(...) after the lock was released = %v; want nil", err)
	}
}

func TestStep_MissingStatusFileNamesSeeding(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	shed.Producers = []ProducerDef{{Name: "A", Producer: fixedOutcomeProducer(Done, "")}}

	_, err := shed.Step(context.Background())
	if err == nil {
		t.Fatal("Step(...) with no status file = nil; want a refusal")
	}
	if !strings.Contains(err.Error(), "way forward:") || !strings.Contains(err.Error(), "lym shed seed") {
		t.Errorf("Step(...) error = %q; want a way forward naming the bootstrap verb and lym shed seed", err.Error())
	}

	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))
	if _, err := shed.Step(context.Background()); err != nil {
		t.Errorf("Step(...) after seeding = %v; want nil", err)
	}
}

func TestStep_LockReleasedBetweenCalls(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	shed.Producers = []ProducerDef{
		{Name: "A", Producer: fixedOutcomeProducer(Done, ""), OnDone: "B"},
		{Name: "B", Producer: fixedOutcomeProducer(Done, "")},
	}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	if _, err := shed.Step(context.Background()); err != nil {
		t.Fatalf("first Step(...) = _, %v; want nil error", err)
	}
	if _, err := shed.Step(context.Background()); err != nil {
		t.Fatalf("second Step(...) = _, %v; want nil error -- the lock must be released between calls", err)
	}
}

func TestStep_PreamblePreparesLockDirs(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	shed.Producers = []ProducerDef{{Name: "A", Producer: fixedOutcomeProducer(Done, "")}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	// newTestShed deliberately leaves both lock paths' parent directories uncreated, so this
	// exercises preflight's own MkdirAll calls.
	if _, err := shed.Step(context.Background()); err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
}

func TestStep_ValidateFailsBeforeTouchingLock(t *testing.T) {
	tiergate.Require(t, 0)
	shed, _, lockPath, _ := newTestShed(t)
	// An empty Producers list is invalid, per validate's own rule.
	shed.Producers = nil

	if _, err := shed.Step(context.Background()); err == nil {
		t.Fatalf("Step(...) = _, nil; want a non-nil error")
	}

	if _, statErr := os.Stat(lockPath); !os.IsNotExist(statErr) {
		t.Errorf("os.Stat(lockPath) = _, %v; want a not-exist error -- validate must fail before the lock is ever touched", statErr)
	}
}

func TestStep_StuckReasonPersistence(t *testing.T) {
	tiergate.Require(t, 0)
	cases := []struct {
		name   string
		reason string
		want   string
		// wantReport is the HaltReport the result carries: the reason trimmed, line breaks kept.
		wantReport string
	}{
		{"supplied", "x", "x", "x"},
		{"empty", "", ReasonNoOnStuckTarget, ""},
		{"whitespace only", " \t\r\n ", ReasonNoOnStuckTarget, ""},
		{"multi-line", " line one\r\n\nline two\n", "line one line two", "line one\r\n\nline two"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)
			shed.Producers = []ProducerDef{{Name: "A", Producer: &funcProducer{
				fn: func(context.Context) (Outcome, OutputPointer, error) {
					return Stuck, OutputPointer{Reason: tc.reason}, nil
				},
			}}}
			seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

			res, err := shed.Step(context.Background())
			if err != nil {
				t.Fatalf("Step(...) = _, %v; want nil error", err)
			}
			if res.State != StateBlocked || res.Reason != tc.want {
				t.Errorf("State, Reason = %q, %q; want %q, %q", res.State, res.Reason, StateBlocked, tc.want)
			}
			if res.HaltReport != tc.wantReport {
				t.Errorf("HaltReport = %q; want %q", res.HaltReport, tc.wantReport)
			}
			got := readStatus(t, statusPath, statusLockPath)
			if got.State != StateBlocked || got.Error != tc.want || got.Activity.Wait != tc.want {
				t.Errorf("persisted state/error/wait = %q/%q/%q; want %q/%q/%q", got.State, got.Error, got.Activity.Wait, StateBlocked, tc.want, tc.want)
			}
		})
	}
}

func TestStep_BouncingStuckKeepsItsReasonOutOfTheError(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	shed.Producers = []ProducerDef{{Name: "A", OnStuck: "A", Producer: &funcProducer{
		fn: func(context.Context) (Outcome, OutputPointer, error) {
			return Stuck, OutputPointer{Reason: "gate failed"}, nil
		},
	}}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	res, err := shed.Step(context.Background())
	if err != nil {
		t.Fatalf("Step(...) = _, %v; want nil error", err)
	}
	if res.State != StateRunning || res.Reason != "gate failed" {
		t.Errorf("State, Reason = %q, %q; want running, %q", res.State, res.Reason, "gate failed")
	}
	got := readStatus(t, statusPath, statusLockPath)
	if got.Error != "" {
		t.Errorf("persisted Error = %q; want empty", got.Error)
	}
	if len(got.History) != 1 || got.History[0].Reason != "gate failed" {
		t.Errorf("persisted History = %+v; want one entry with reason %q", got.History, "gate failed")
	}
}

func TestStep_BudgetArmIgnoresProducerReason(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	shed.Producers = []ProducerDef{{Name: "A", OnStuck: "A", MaxBounces: 1, Producer: &funcProducer{
		fn: func(context.Context) (Outcome, OutputPointer, error) {
			return Stuck, OutputPointer{Reason: "producer reason"}, nil
		},
	}}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	var res StepResult
	for i := 0; i < 2; i++ {
		var err error
		if res, err = shed.Step(context.Background()); err != nil {
			t.Fatalf("Step %d = _, %v; want nil error", i, err)
		}
	}
	if res.State != StateBlocked || !strings.HasPrefix(res.Reason, ReasonBounceBudgetExhausted) {
		t.Errorf("State, Reason = %q, %q; want blocked, prefix %q", res.State, res.Reason, ReasonBounceBudgetExhausted)
	}
	if got := readStatus(t, statusPath, statusLockPath); !strings.HasPrefix(got.Error, ReasonBounceBudgetExhausted) {
		t.Errorf("persisted Error = %q; want prefix %q", got.Error, ReasonBounceBudgetExhausted)
	}
}

// TestStep_ToldRunIDNamesGotoWithRunID pins that the missing-producer refusal addresses the told run-id in its goto way forward.
func TestStep_ToldRunIDNamesGotoWithRunID(t *testing.T) {
	tiergate.Require(t, 0)
	const want = "lym shed goto some-slug --to"

	shed, _, _ := gotoShed(t)
	shed.RunID = "some-slug"
	seed := commonSeed("Renamed")
	seed.State = StateBlocked
	seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)
	_, err := shed.Step(context.Background())
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("missing-producer error = %v; want it to contain %q", err, want)
	}
}

// TestStep_ToldMissingStatusWayForward pins that a told clause replaces the generic seed advice.
func TestStep_ToldMissingStatusWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	shed, _, _, _ := newTestShed(t)
	shed.Producers = []ProducerDef{{Name: "A", Producer: fixedOutcomeProducer(Done, "")}}
	shed.MissingStatusWayForward = "way forward: told clause"

	_, err := shed.Step(context.Background())
	if err == nil {
		t.Fatal("Step(...) with no status file = nil; want a refusal")
	}
	if !strings.Contains(err.Error(), "way forward: told clause") || strings.Contains(err.Error(), "lym shed seed") {
		t.Errorf("Step(...) error = %q; want the told clause and not lym shed seed", err.Error())
	}
}

func TestStep_PauseBeforeCondition(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name           string
		current        string
		pauseRequested bool
		wantPaused     bool
		by             string
	}{
		{"fires at the target and clears the condition", "B", false, true, ""},
		{"fires at the target and consumes a set pause_requested", "B", true, true, ""},
		{"fires with the condition's label and clears both labels", "B", false, true, "orch"},
		{"does not fire at another row", "A", false, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)
			b := fixedOutcomeProducer(Done, "")
			shed.Producers = []ProducerDef{
				{Name: "A", Producer: fixedOutcomeProducer(Done, ""), OnDone: "B"},
				{Name: "B", Producer: b},
			}
			seed := commonSeed(tt.current)
			seed.PauseBefore = "B"
			seed.PauseBeforeBy = tt.by
			seed.PauseAfterBy = tt.by
			seed.PauseRequested = tt.pauseRequested
			seedStatus(t, statusPath, statusLockPath, seed)

			res, err := shed.Step(context.Background())
			if err != nil {
				t.Fatalf("Step(...) = _, %v; want nil error", err)
			}
			got := readStatus(t, statusPath, statusLockPath)
			if !tt.wantPaused {
				if res.State != StateRunning || got.PauseBefore != "B" {
					t.Errorf("State, persisted PauseBefore = %q, %q; want running with the condition still recorded", res.State, got.PauseBefore)
				}
				return
			}
			wantReason := "paused before B, as requested"
			if tt.by != "" {
				wantReason += " by " + tt.by
			}
			if res.State != StatePaused || res.Next != "B" || res.Reason != wantReason {
				t.Errorf("State, Next, Reason = %q, %q, %q; want paused, B, %q", res.State, res.Next, res.Reason, wantReason)
			}
			if got.State != StatePaused || got.PauseBefore != "" || got.PauseAfter != "" || got.PauseRequested {
				t.Errorf("persisted State, PauseBefore, PauseAfter, PauseRequested = %q, %q, %q, %v; want paused with both conditions and the flag cleared", got.State, got.PauseBefore, got.PauseAfter, got.PauseRequested)
			}
			if got.PauseReason != wantReason || got.PauseBeforeBy != "" || got.PauseAfterBy != "" {
				t.Errorf("persisted PauseReason, PauseBeforeBy, PauseAfterBy = %q, %q, %q; want %q with both labels cleared", got.PauseReason, got.PauseBeforeBy, got.PauseAfterBy, wantReason)
			}
			if b.calls != 0 {
				t.Errorf("producer B calls = %d; want 0", b.calls)
			}
		})
	}
}

func TestStep_PauseAfterCondition(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name          string
		outcome       Outcome
		pauseAfter    string
		wantState     State
		wantNext      string
		wantCondition string
		by            string
	}{
		{"a Done routed on fires", Done, "A", StatePaused, "B", "", ""},
		{"a Done routed on fires with the condition's label", Done, "A", StatePaused, "B", "", "orch"},
		{"a bounced Stuck fires at its OnStuck row", Stuck, "A", StatePaused, "C", "", ""},
		{"a halting outcome leaves the condition recorded", Awaiting, "A", StateAwaiting, "A", "A", ""},
		{"a target the run has not reached fires on the pass that reaches it", Done, "B", StateRunning, "B", "B", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)
			shed.Producers = []ProducerDef{
				{Name: "A", Producer: fixedOutcomeProducer(tt.outcome, ""), OnDone: "B", OnStuck: "C"},
				{Name: "B", Producer: fixedOutcomeProducer(Done, ""), OnDone: "C"},
				{Name: "C", Producer: fixedOutcomeProducer(Done, "")},
			}
			seed := commonSeed("A")
			seed.PauseAfter = tt.pauseAfter
			seed.PauseAfterBy = tt.by
			seed.PauseBeforeBy = tt.by
			seedStatus(t, statusPath, statusLockPath, seed)

			res, err := shed.Step(context.Background())
			if err != nil {
				t.Fatalf("Step(...) = _, %v; want nil error", err)
			}
			if res.State != tt.wantState || res.Next != tt.wantNext {
				t.Errorf("State, Next = %q, %q; want %q, %q", res.State, res.Next, tt.wantState, tt.wantNext)
			}
			if got := readStatus(t, statusPath, statusLockPath); got.PauseAfter != tt.wantCondition || got.PauseBefore != "" {
				t.Errorf("persisted PauseAfter = %q; want %q", got.PauseAfter, tt.wantCondition)
			}
			if tt.wantState == StatePaused {
				wantReason := "paused after A, as requested"
				if tt.by != "" {
					wantReason += " by " + tt.by
				}
				got := readStatus(t, statusPath, statusLockPath)
				if res.Reason != wantReason || got.PauseReason != wantReason {
					t.Errorf("Reason, persisted PauseReason = %q, %q; want %q for both", res.Reason, got.PauseReason, wantReason)
				}
				if got.PauseAfterBy != "" || got.PauseBeforeBy != "" {
					t.Errorf("persisted PauseAfterBy, PauseBeforeBy = %q, %q; want both cleared", got.PauseAfterBy, got.PauseBeforeBy)
				}
			}
			if tt.wantCondition == "B" {
				// The target B has not run yet: the next pass runs it and fires the condition.
				next, err := shed.Step(context.Background())
				if err != nil {
					t.Fatalf("second Step(...) = _, %v; want nil error", err)
				}
				if next.State != StatePaused || next.Reason != "paused after B, as requested" {
					t.Errorf("second Step State, Reason = %q, %q; want paused after B", next.State, next.Reason)
				}
			}
		})
	}
}

func TestStep_StampsTheToldMachine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		machine string
		rows    func() []ProducerDef
		// wantMachines is the Machine of each history entry after one step, in order.
		wantMachines []string
		// wantNoKey is true when the raw status file must hold no "machine" key.
		wantNoKey bool
	}{
		{
			name:    "ProducerCallEntry",
			machine: "neve",
			rows: func() []ProducerDef {
				return []ProducerDef{{Name: "A", Producer: fixedOutcomeProducer(Done, "")}}
			},
			wantMachines: []string{"neve"},
		},
		{
			name: "UntoldShedStampsNothing",
			rows: func() []ProducerDef {
				return []ProducerDef{{Name: "A", Producer: fixedOutcomeProducer(Done, "")}}
			},
			wantMachines: []string{""},
			wantNoKey:    true,
		},
		{
			name:    "SkippedEntry",
			machine: "neve",
			rows: func() []ProducerDef {
				off := &fakeGate{holds: false, reason: "off"}
				return []ProducerDef{{Name: "A", Producer: fixedOutcomeProducer(Done, ""), EntryGate: off.evaluate}}
			},
			wantMachines: []string{"neve"},
		},
		{
			name:    "RerouteEntry",
			machine: "neve",
			rows: func() []ProducerDef {
				return []ProducerDef{
					{Name: "A", Producer: scriptedRerouteProducer([]rerouteOutcome{callReroute}), OnReroute: "B"},
					{Name: "B", Producer: fixedOutcomeProducer(Done, "")},
				}
			},
			wantMachines: []string{"neve"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, statusPath, _, statusLockPath := newTestShed(t)
			shed.Machine = tt.machine
			shed.Producers = tt.rows()
			seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

			if _, err := shed.Step(context.Background()); err != nil {
				t.Fatalf("Step() = %v", err)
			}

			var got []string
			for _, entry := range readStatus(t, statusPath, statusLockPath).History {
				got = append(got, entry.Machine)
			}
			if !reflect.DeepEqual(got, tt.wantMachines) {
				t.Errorf("history machines = %q; want %q", got, tt.wantMachines)
			}
			raw, err := os.ReadFile(statusPath)
			if err != nil {
				t.Fatalf("os.ReadFile(%q) = %v", statusPath, err)
			}
			if tt.wantNoKey && strings.Contains(string(raw), `"machine"`) {
				t.Errorf("status file = %s; want no machine key", raw)
			}
		})
	}
}
