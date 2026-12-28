// resume_test.go tests resuming a tapestry run over an existing status file.

package loomrecipe

import (
	"context"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// countingProducer is a shedengine.ShedProducer fake that always reports Done and counts every call.
type countingProducer struct {
	calls int
}

func (p *countingProducer) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	p.calls++
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// resetCurrentProducer patches the status file at statusPath and statusLockPath.
// It sets CurrentProducer to currentProducer and State to running.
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

// resumedRunRecallsWeave drives a run until it blocks at Weave with a malformed batcher config.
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
	result1, err := shedfake.StepToStop(context.Background(), shed1)
	if err != nil {
		t.Fatalf("first StepToStop() error = %v; want nil", err)
	}
	if result1.State != shedengine.StateBlocked {
		t.Fatalf("first StepToStop() state = %q; want %q (reason: %s)", result1.State, shedengine.StateBlocked, result1.Reason)
	}
	if result1.Next != loomshed.NameWeave {
		t.Fatalf("first StepToStop() Next = %q; want %q", result1.Next, loomshed.NameWeave)
	}

	writeBatcherConfig(t, env.AnchorPath, "profiles: {}\n")

	shed2, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed2, loomshed.NamePreflight, fakeAlwaysDoneProducer{})
	haltAtPRReview(t, shed2)
	result2, err := shedfake.StepToStop(context.Background(), shed2)
	if err != nil {
		t.Fatalf("second StepToStop() error = %v; want nil", err)
	}
	if result2.State != shedengine.StateBlocked {
		t.Fatalf("second StepToStop() state = %q; want %q (reason: %s)", result2.State, shedengine.StateBlocked, result2.Reason)
	}
	if result2.Next != loomshed.NamePRReview {
		t.Fatalf("second StepToStop() Next = %q; want %q", result2.Next, loomshed.NamePRReview)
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

// crashResumeRecallsThePlantedRow checks that the re-call is unconditional:
// with CurrentProducer reset to Preflight after a run reaches its terminal row,
// a fresh Shed calls Preflight again, though the reset mimics its output already existing from the first pass.
// One counting producer must span both builds: a fresh one at the second site would leave the count at 1.
func crashResumeRecallsThePlantedRow(t *testing.T) {
	_, env, paths := buildSequenceFixture(t)
	counting := &countingProducer{}

	shed1, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed1, loomshed.NamePreflight, counting)
	haltAtPRReview(t, shed1)
	result1, err := shedfake.StepToStop(context.Background(), shed1)
	if err != nil {
		t.Fatalf("first StepToStop() error = %v; want nil", err)
	}
	if result1.State != shedengine.StateBlocked {
		t.Fatalf("first StepToStop() state = %q; want %q", result1.State, shedengine.StateBlocked)
	}
	if counting.calls != 1 {
		t.Fatalf("counting.calls after first StepToStop() = %d; want 1", counting.calls)
	}

	resetCurrentProducer(t, paths.StatusPath, paths.StatusLockPath, loomshed.NamePreflight)

	shed2, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	setRowProducer(t, shed2, loomshed.NamePreflight, counting)
	haltAtPRReview(t, shed2)
	result2, err := shedfake.StepToStop(context.Background(), shed2)
	if err != nil {
		t.Fatalf("second StepToStop() error = %v; want nil", err)
	}
	if result2.State != shedengine.StateBlocked {
		t.Fatalf("second StepToStop() state = %q; want %q", result2.State, shedengine.StateBlocked)
	}
	if counting.calls != 2 {
		t.Errorf("counting.calls after second StepToStop() = %d; want 2 -- Preflight must be re-called even though its output already exists from the first pass", counting.calls)
	}
}
