// refusal_test.go pins the refusal mark, the refusal kind a failed step persists and the writes that clear it.

package shedengine

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMarkRefusal_KeepsTheTextAndIsFoundThroughWraps(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	inner := errors.New("a hub-wide pause holds this run")
	marked := MarkRefusal(RefusalPause, inner)
	wrapped := fmt.Errorf("spawn: %w", MarkTransient(TransientGitTransport, marked))

	if got := RefusalOf(wrapped); got != RefusalPause {
		t.Errorf("RefusalOf(wrapped) = %q; want %q", got, RefusalPause)
	}
	if marked.Error() != inner.Error() {
		t.Errorf("marked.Error() = %q; want %q", marked.Error(), inner.Error())
	}
	if !errors.Is(wrapped, inner) {
		t.Errorf("errors.Is(wrapped, inner) = false; want true")
	}
	if got := MarkRefusal("", inner); got != inner {
		t.Errorf("MarkRefusal(empty kind) = %v; want the error unchanged", got)
	}
	if got := MarkRefusal(RefusalPause, nil); got != nil {
		t.Errorf("MarkRefusal(nil err) = %v; want nil", got)
	}
	if got := RefusalOf(inner); got != "" {
		t.Errorf("RefusalOf(unmarked) = %q; want empty", got)
	}
}

func TestStatusWritesOutsideAStep_ClearTheRefusalKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name  string
		seed  State
		write func(shed *Shed) error
	}{
		{"Goto", StateFailed, func(shed *Shed) error {
			_, err := Goto(gotoRequest(shed, "A"))
			return err
		}},
		{"Relaunch", StateFailed, func(shed *Shed) error {
			_, err := Relaunch(RelaunchRequest{
				StatusPath:     shed.StatusPath,
				LockPath:       shed.LockPath,
				StatusLockPath: shed.StatusLockPath,
				Producers:      shed.Producers,
				Target:         "A",
				Admit:          func(Status) (bool, error) { return false, nil },
			})
			return err
		}},
		{"WriteFailedStop", StateRunning, func(shed *Shed) error {
			_, err := WriteFailedStop(FailedStopRequest{
				StatusPath:     shed.StatusPath,
				LockPath:       shed.LockPath,
				StatusLockPath: shed.StatusLockPath,
				Error:          "the driver died",
			})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, _, _ := gotoShed(t)
			seed := commonSeed("B")
			seed.State = tt.seed
			seed.Refusal = string(RefusalPause)
			seed.HaltKind = "budget-only"
			seedStatus(t, shed.StatusPath, shed.StatusLockPath, seed)

			if err := tt.write(shed); err != nil {
				t.Fatalf("%s = %v; want nil", tt.name, err)
			}

			got := readStatus(t, shed.StatusPath, shed.StatusLockPath)
			if got.Refusal != "" {
				t.Errorf("persisted Refusal = %q; want empty", got.Refusal)
			}
			if got.HaltKind != "" {
				t.Errorf("persisted HaltKind = %q; want empty", got.HaltKind)
			}
		})
	}
}

func TestStep_PersistsTheHaltKindUntilTheNextWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		halt bool
		want string
	}{
		{"AHaltStuckPersistsItsKind", true, "budget-only"},
		{"AStuckWithoutHaltPersistsNone", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, statusPath, _, statusLockPath := newTestShed(t)
			stuck := true
			shed.Producers = []ProducerDef{{Name: "A", Producer: &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
				if stuck {
					return Stuck, OutputPointer{Halt: tt.halt, HaltKind: "budget-only", Reason: "landing stop: x"}, nil
				}
				return Done, OutputPointer{}, nil
			}}}}
			seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

			if _, err := shed.Step(context.Background()); err != nil {
				t.Fatalf("first Step(...) = _, %v; want nil error", err)
			}
			got := readStatus(t, statusPath, statusLockPath)
			if got.State != StateBlocked || got.HaltKind != tt.want {
				t.Errorf("persisted (State, HaltKind) = (%q, %q); want (%q, %q)", got.State, got.HaltKind, StateBlocked, tt.want)
			}

			stuck = false
			got.State = StateRunning
			seedStatus(t, statusPath, statusLockPath, got)
			if _, err := shed.Step(context.Background()); err != nil {
				t.Fatalf("second Step(...) = _, %v; want nil error", err)
			}
			if got := readStatus(t, statusPath, statusLockPath); got.HaltKind != "" {
				t.Errorf("persisted HaltKind after the next step = %q; want empty", got.HaltKind)
			}
		})
	}
}

func TestStep_PersistsTheRefusalKindUntilTheNextWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want string
	}{
		{"AMarkedRefusalPersistsItsKind", MarkRefusal(RefusalPause, errors.New("a hub-wide pause holds this run")), "pause"},
		{"AnUnmarkedFailurePersistsNone", errors.New("push failed"), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shed, statusPath, _, statusLockPath := newTestShed(t)
			fail := true
			shed.Producers = []ProducerDef{{Name: "A", Producer: &funcProducer{fn: func(ctx context.Context) (Outcome, OutputPointer, error) {
				if fail {
					return "", OutputPointer{}, tt.err
				}
				return Done, OutputPointer{}, nil
			}}}}
			seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

			if _, err := shed.Step(context.Background()); err == nil {
				t.Fatalf("first Step(...) = nil error; want the producer error")
			}
			got := readStatus(t, statusPath, statusLockPath)
			if got.State != StateFailed || got.Refusal != tt.want {
				t.Errorf("persisted (State, Refusal) = (%q, %q); want (%q, %q)", got.State, got.Refusal, StateFailed, tt.want)
			}

			fail = false
			if _, err := shed.Step(context.Background()); err != nil {
				t.Fatalf("second Step(...) = _, %v; want nil error", err)
			}
			if got := readStatus(t, statusPath, statusLockPath); got.Refusal != "" {
				t.Errorf("persisted Refusal after the resumed step = %q; want empty", got.Refusal)
			}
		})
	}
}
