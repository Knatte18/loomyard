package loomrecipe

import (
	"context"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// funcProducer is a shedengine.ShedProducer fake.
// It counts its calls, runs an optional hook, and reports Done.
type funcProducer struct {
	calls int
	hook  func()
}

func (p *funcProducer) Call(context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	p.calls++
	if p.hook != nil {
		p.hook()
	}
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// buildFrictionShed builds loom's Shed over env, with the Finalize row's Producer replaced by finalize.
// The replacement keeps the real landing producer from running.
func buildFrictionShed(t *testing.T, env shedrecipe.Env, paths shedbuild.ShedPaths, finalize shedengine.ShedProducer) *shedengine.Shed {
	t.Helper()
	shed, err := New(shedrun.RecipeTapestry, env, paths)
	if err != nil {
		t.Fatalf("New() error = %v; want nil", err)
	}
	for i := range shed.Producers {
		if shed.Producers[i].Name == loomshed.NameFinalize {
			shed.Producers[i].Producer = finalize
			return shed
		}
	}
	t.Fatalf("New() producer list has no row named %q", loomshed.NameFinalize)
	return nil
}

func readStatus(t *testing.T, paths shedbuild.ShedPaths) shedengine.Status {
	t.Helper()
	st, found, err := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
	if err != nil || !found {
		t.Fatalf("ReadJSON(status) found = %v, error = %v; want found and nil", found, err)
	}
	return st
}

// TestFrictionReflect_StubEndsTheRun covers the two ways a run reaches the stub row:
// from a Finalize that reports Done, and resumed from a status whose current row is Friction-Reflect.
// Each ends the run done at Friction-Reflect, and no agent is spawned.
func TestFrictionReflect_StubEndsTheRun(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name          string
		startAt       string
		wantFinalized int
	}{
		{"FromFinalizeDone", loomshed.NameFinalize, 1},
		{"ResumeAtTheRow", loomshed.NameFrictionReflect, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, env, paths := buildSequenceFixture(t)
			finalize := &funcProducer{}
			shed := buildFrictionShed(t, env, paths, finalize)
			resetCurrentProducer(t, paths.StatusPath, paths.StatusLockPath, tt.startAt, false)

			result, err := shed.Run(context.Background())
			if err != nil {
				t.Fatalf("Run() error = %v; want nil", err)
			}
			if result.Outcome != shedengine.RunDone {
				t.Fatalf("Run() outcome = %q; want %q (reason: %s)", result.Outcome, shedengine.RunDone, result.Reason)
			}
			final := readStatus(t, paths)
			if final.State != shedengine.StateDone || final.CurrentProducer != loomshed.NameFrictionReflect {
				t.Errorf("final status = %q/%q; want %q/%q", final.CurrentProducer, final.State, loomshed.NameFrictionReflect, shedengine.StateDone)
			}
			if n := len(final.History); n == 0 || final.History[n-1].Producer != loomshed.NameFrictionReflect {
				t.Errorf("history = %+v; want it to end with %s", final.History, loomshed.NameFrictionReflect)
			}
			if finalize.calls != tt.wantFinalized {
				t.Errorf("Finalize fake calls = %d; want %d", finalize.calls, tt.wantFinalized)
			}
			if specs := env.Shuttle.(*shedfake.Shuttle).Specs; len(specs) != 0 {
				t.Errorf("shuttle ran %d agents; want none", len(specs))
			}
		})
	}
}

func TestFrictionReflect_PauseDuringFinalizeHaltsAtTheRow(t *testing.T) {
	tiergate.Require(t, 0)
	_, env, paths := buildSequenceFixture(t)
	finalize := &funcProducer{}
	finalize.hook = func() {
		err := state.UpdateJSON(paths.StatusPath, paths.StatusLockPath, func(cur shedengine.Status, _ bool) (shedengine.Status, error) {
			cur.PauseRequested = true
			return cur, nil
		})
		if err != nil {
			t.Errorf("state.UpdateJSON(pause) error = %v", err)
		}
	}
	shed := buildFrictionShed(t, env, paths, finalize)
	resetCurrentProducer(t, paths.StatusPath, paths.StatusLockPath, loomshed.NameFinalize, false)

	result, err := shed.Run(context.Background())
	if err != nil {
		t.Fatalf("first Run() error = %v; want nil", err)
	}
	if result.Outcome != shedengine.RunPaused || result.HaltedProducer != loomshed.NameFrictionReflect {
		t.Fatalf("first Run() = %q at %q; want %q at %q", result.Outcome, result.HaltedProducer, shedengine.RunPaused, loomshed.NameFrictionReflect)
	}
	st := readStatus(t, paths)
	if st.State != shedengine.StatePaused || st.CurrentProducer != loomshed.NameFrictionReflect {
		t.Errorf("status after pause = %q/%q; want %q/%q", st.CurrentProducer, st.State, loomshed.NameFrictionReflect, shedengine.StatePaused)
	}
	if last := st.History[len(st.History)-1].Producer; last != loomshed.NameFinalize {
		t.Errorf("history last producer = %q; want %q", last, loomshed.NameFinalize)
	}

	shed2 := buildFrictionShed(t, env, paths, finalize)
	result2, err := shed2.Run(context.Background())
	if err != nil {
		t.Fatalf("second Run() error = %v; want nil", err)
	}
	if result2.Outcome != shedengine.RunDone {
		t.Fatalf("second Run() outcome = %q; want %q (reason: %s)", result2.Outcome, shedengine.RunDone, result2.Reason)
	}
	if finalize.calls != 1 {
		t.Errorf("Finalize fake calls = %d; want 1 in total", finalize.calls)
	}
}

func TestFrictionReflect_PreChangeDoneAtFinalizeShortCircuits(t *testing.T) {
	tiergate.Require(t, 0)
	_, env, paths := buildSequenceFixture(t)
	finalize := &funcProducer{}
	shed := buildFrictionShed(t, env, paths, finalize)
	err := state.UpdateJSON(paths.StatusPath, paths.StatusLockPath, func(cur shedengine.Status, _ bool) (shedengine.Status, error) {
		cur.CurrentProducer = loomshed.NameFinalize
		cur.State = shedengine.StateDone
		return cur, nil
	})
	if err != nil {
		t.Fatalf("state.UpdateJSON: %v", err)
	}

	result, err := shed.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v; want nil", err)
	}
	if result.Outcome != shedengine.RunDone {
		t.Fatalf("Run() outcome = %q; want %q (reason: %s)", result.Outcome, shedengine.RunDone, result.Reason)
	}
	if finalize.calls != 0 {
		t.Errorf("Finalize calls = %d; want 0", finalize.calls)
	}
}
