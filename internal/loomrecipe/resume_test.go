package loomrecipe

import (
	"context"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// countingProducer is a shedengine.ShedProducer fake that always reports Done and counts every call.
// It proves the crash-recovery re-call is unconditional:
// a producer whose output already exists must still be called again, never skipped.
type countingProducer struct {
	calls int
}

func (p *countingProducer) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	p.calls++
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// resetCurrentProducer patches the status file at statusPath and statusLockPath.
// It sets CurrentProducer to currentProducer and State to running.
// It writes through state.UpdateJSON, never hand-written JSON.
// The result simulates the on-disk snapshot a crash or a bounce leaves behind.
func resetCurrentProducer(t *testing.T, statusPath, statusLockPath, currentProducer string) {
	t.Helper()
	err := state.UpdateJSON(statusPath, statusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
		cur.CurrentProducer = currentProducer
		cur.State = shedengine.StateRunning
		return cur, nil
	})
	if err != nil {
		t.Fatalf("resetCurrentProducer: state.UpdateJSON: %v", err)
	}
}

// TestResumeFlow resumes a run over the status file an earlier one left.
func TestResumeFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		name  string
		check func(t *testing.T)
	}{
		{"a resumed run re-calls Weave instead of restarting at Preflight", resumedRunRecallsWeave},
		{"a crash resume recalls the planted row", crashResumeRecallsThePlantedRow},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			row.check(t)
		})
	}
}

// resumedRunRecallsWeave drives a run to shedengine.RunBlocked at Weave.
// The real Webster producer fails on a malformed batcher config, so its OnStuck is empty.
// Once that on-disk cause is fixed, a freshly constructed Shed over the same status file re-calls Weave directly.
// The second run blocks again at PR-Review, where the fixture's verdict is Stuck.
func resumedRunRecallsWeave(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	writeBatcherConfig(t, env.AnchorPath, "profiles: [not valid yaml\n")

	shed1, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed1, loomshed.NamePreflight, fakeAlwaysDoneProducer{})
	result1, err := shed1.Run(context.Background())
	if err != nil {
		t.Fatalf("first Run() error = %v; want nil", err)
	}
	if result1.Outcome != shedengine.RunBlocked {
		t.Fatalf("first Run() outcome = %q; want %q (reason: %s)", result1.Outcome, shedengine.RunBlocked, result1.Reason)
	}
	if result1.HaltedProducer != loomshed.NameWeave {
		t.Fatalf("first Run() HaltedProducer = %q; want %q", result1.HaltedProducer, loomshed.NameWeave)
	}

	writeBatcherConfig(t, env.AnchorPath, "profiles: {}\n")

	shed2, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed2, loomshed.NamePreflight, fakeAlwaysDoneProducer{})
	haltAtPRReview(t, shed2)
	result2, err := shed2.Run(context.Background())
	if err != nil {
		t.Fatalf("second Run() error = %v; want nil", err)
	}
	if result2.Outcome != shedengine.RunBlocked {
		t.Fatalf("second Run() outcome = %q; want %q (reason: %s)", result2.Outcome, shedengine.RunBlocked, result2.Reason)
	}
	if result2.HaltedProducer != loomshed.NamePRReview {
		t.Fatalf("second Run() HaltedProducer = %q; want %q", result2.HaltedProducer, loomshed.NamePRReview)
	}

	// result2.History is the full persisted history: it includes the first run's own entries.
	// So the proof is Preflight appearing exactly once across both runs, not History[0] naming Weave.
	preflightCount := 0
	for _, e := range result2.History {
		if e.Producer == loomshed.NamePreflight {
			preflightCount++
		}
	}
	if preflightCount != 1 {
		t.Errorf("Preflight appears %d time(s) across both runs' History; want 1 -- a restart at row 1 would call it again", preflightCount)
	}
}

// crashResumeRecallsThePlantedRow checks that the re-call is unconditional.
// After a run reaches its terminal row, CurrentProducer is reset to Preflight,
// which mimics Preflight's output already existing from the first pass.
// A fresh Shed still calls Preflight again rather than skipping it.
//
// One counting producer spans both builds: a fresh one at the second site would leave the count at 1.
func crashResumeRecallsThePlantedRow(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	counting := &countingProducer{}

	shed1, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed1, loomshed.NamePreflight, counting)
	haltAtPRReview(t, shed1)
	result1, err := shed1.Run(context.Background())
	if err != nil {
		t.Fatalf("first Run() error = %v; want nil", err)
	}
	if result1.Outcome != shedengine.RunBlocked {
		t.Fatalf("first Run() outcome = %q; want %q", result1.Outcome, shedengine.RunBlocked)
	}
	if counting.calls != 1 {
		t.Fatalf("counting.calls after first Run() = %d; want 1", counting.calls)
	}

	resetCurrentProducer(t, paths.StatusPath, paths.StatusLockPath, loomshed.NamePreflight)

	shed2, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed2, loomshed.NamePreflight, counting)
	haltAtPRReview(t, shed2)
	result2, err := shed2.Run(context.Background())
	if err != nil {
		t.Fatalf("second Run() error = %v; want nil", err)
	}
	if result2.Outcome != shedengine.RunBlocked {
		t.Fatalf("second Run() outcome = %q; want %q", result2.Outcome, shedengine.RunBlocked)
	}
	if counting.calls != 2 {
		t.Errorf("counting.calls after second Run() = %d; want 2 -- Preflight must be re-called even though its output already exists from the first pass", counting.calls)
	}
}
