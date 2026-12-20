// run_commitstatus_test.go covers Shed.CommitStatus, the injected persist-time seam:
// its errors, the start write it is told of, and that it runs outside the status write lock.

package shedengine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// commitStatusCall records one CommitStatus invocation's arguments, in call order.
type commitStatusCall struct {
	producer string
	state    string
}

// TestRun_CommitStatusErrorHaltsRunWithWriteAlreadyDurable asserts that a CommitStatus error propagates out of Run,
// and that the status file still carries the write made before the closure ran.
func TestRun_CommitStatusErrorHaltsRunWithWriteAlreadyDurable(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	wantErr := errors.New("commitstatus: push failed")
	shed.CommitStatus = func(producer, state string) error {
		return wantErr
	}

	producer := fixedOutcomeProducer(Done, "")
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	_, err := shed.Run(context.Background())
	if !errors.Is(err, wantErr) {
		t.Fatalf("Run(...) error = %v; want it to wrap %v", err, wantErr)
	}

	got := readStatus(t, statusPath, statusLockPath)
	if got.State != StateDone {
		t.Errorf("persisted State = %q; want %q -- the write must survive the seam's own failure", got.State, StateDone)
	}
	if got.CurrentProducer != "A" {
		t.Errorf("persisted CurrentProducer = %q; want %q", got.CurrentProducer, "A")
	}
}

// TestRun_PersistFailureOnAFailedTerminalSurfacesBothErrors guards against a swallowed halt failure.
// A persist fault must not hide what halted the run on either failed terminal:
// a producer error or an unrecognised outcome.
func TestRun_PersistFailureOnAFailedTerminalSurfacesBothErrors(t *testing.T) {
	tiergate.Require(t, 0)
	persistErr := errors.New("commitstatus: push failed")

	tests := []struct {
		name        string
		producer    ShedProducer
		wantHaltMsg string
	}{
		{
			name: "ProducerError",
			producer: &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
				return "", OutputPointer{}, errors.New("plan agent died")
			}},
			wantHaltMsg: "plan agent died",
		},
		{
			name: "UnrecognisedOutcome",
			producer: &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
				return Outcome("approved"), OutputPointer{}, nil
			}},
			wantHaltMsg: "unrecognised outcome",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)
			shed.CommitStatus = func(producer, state string) error { return persistErr }
			shed.Producers = []ProducerDef{{Name: "Plan-Write", Producer: tt.producer}}
			seedStatus(t, statusPath, statusLockPath, commonSeed("Plan-Write"))

			_, err := shed.Run(context.Background())
			if err == nil {
				t.Fatal("Run(...) error = nil; want non-nil")
			}
			if !errors.Is(err, persistErr) {
				t.Errorf("Run(...) error = %v; want it to carry the persist failure %v", err, persistErr)
			}
			if !strings.Contains(err.Error(), tt.wantHaltMsg) {
				t.Errorf("Run(...) error = %q; want it to still name the failure that halted the run (%q)", err.Error(), tt.wantHaltMsg)
			}
		})
	}
}

// TestStep_StartWriteWithAnEntryGatedFirstRow pins the start write over a first row that is entry-gated.
// A holding gate keeps the first row, and the start write names it once before its call.
// A skipping gate routes to the second row, whose call sees its own name, and the first row is never told to CommitStatus.
func TestStep_StartWriteWithAnEntryGatedFirstRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		holds bool
		// wantCalled is the one row whose producer is called by the step.
		wantCalled string
		wantCalls  []commitStatusCall
	}{
		{
			name: "HoldingGateNamesTheFirstRowOnce", holds: true, wantCalled: "A",
			wantCalls: []commitStatusCall{{producer: "A", state: string(StateRunning)}, {producer: "B", state: string(StateRunning)}},
		},
		{
			name: "SkippingGateNamesTheSecondRowOnly", holds: false, wantCalled: "B",
			wantCalls: []commitStatusCall{{producer: "B", state: string(StateRunning)}, {producer: "C", state: string(StateRunning)}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, statusPath, _, statusLockPath := newTestShed(t)
			var calls []commitStatusCall
			shed.CommitStatus = recordingCommitStatus(&calls)
			during := map[string]Status{}
			recording := func(name string) *funcProducer {
				return &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
					during[name] = readStatus(t, statusPath, statusLockPath)
					return Done, OutputPointer{}, nil
				}}
			}
			gate := &fakeGate{holds: tt.holds, reason: "gate is off"}
			shed.Producers = []ProducerDef{
				{Name: "A", Producer: recording("A"), OnDone: "B", EntryGate: gate.evaluate},
				{Name: "B", Producer: recording("B"), OnDone: "C"},
				{Name: "C", Producer: fixedOutcomeProducer(Done, "")},
			}
			seedStatus(t, statusPath, statusLockPath, commonSeed(""))

			if _, err := shed.Step(context.Background()); err != nil {
				t.Fatalf("Step(...) = _, %v; want nil error", err)
			}

			if len(during) != 1 {
				t.Fatalf("producers called = %v; want only %q", during, tt.wantCalled)
			}
			called, ok := during[tt.wantCalled]
			if !ok || called.CurrentProducer != tt.wantCalled || called.State != StateRunning {
				t.Errorf("status during %s's call = producer %q, state %q; want %s, running", tt.wantCalled, called.CurrentProducer, called.State, tt.wantCalled)
			}
			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("CommitStatus calls = %+v; want %+v", calls, tt.wantCalls)
			}
		})
	}
}

// TestRun_CommitStatusRunsOutsideTheStateWriteLock asserts that a closure taking a read lock on StatusLockPath completes.
// A closure called while the persist still held its own write lock would block against it forever.
// Run is therefore driven on a goroutine with a bounded wait.
func TestRun_CommitStatusRunsOutsideTheStateWriteLock(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)
	shed.CommitStatus = func(producer, state string) error {
		l, err := lock.AcquireReadLock(statusLockPath)
		if err != nil {
			return err
		}
		return l.Release()
	}

	producer := fixedOutcomeProducer(Done, "")
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	done := make(chan error, 1)
	go func() {
		_, err := shed.Run(context.Background())
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run(...) = _, %v; want nil error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run(...) did not return within 5s; CommitStatus is being called from inside the persist's mutate callback")
	}
}
