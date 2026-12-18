// step_test.go covers the generic step body's closed envelope key set, the six-kind closed vocabulary, PreStep's kind threading, PostStep's success-only, before-the-envelope ordering, and AfterStep's every-Step-return placement and friction key.

package shedverbs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the step envelope's closed key set, which its covering tests do not
func TestStepEnvelope_KeySetIsClosed(t *testing.T) {
	tiergate.Require(t, 0)
	res := shedengine.StepResult{
		Producer: "P",
		Outcome:  shedengine.Done,
		Output:   "out",
		Next:     "Q",
		State:    shedengine.StateRunning,
		Reason:   "",
		History:  []shedengine.HistoryEntry{{Producer: "P", Outcome: shedengine.Done}},
	}
	env := StepEnvelope(res, "policy", "/status.json", "reflected", StepLocations{}, nil)

	wantKeys := map[string]bool{
		"producer": true, "outcome": true, "output": true, "next": true, "state": true,
		"reason": true, "continue": true, "history_length": true, "next_interrupt_policy": true,
		"status_file": true, "friction": true, "trace_file": true, "friction_dir": true, "scratch_dir": true,
		"trace_id": true, "run_id": true, "progress": true,
	}
	if len(env) != len(wantKeys) {
		t.Fatalf("StepEnvelope key count = %d; want %d (%v)", len(env), len(wantKeys), env)
	}
	for k := range env {
		if !wantKeys[k] {
			t.Errorf("StepEnvelope has unexpected key %q", k)
		}
	}
}

//testtiming:keep pins each state's field mapping and parent_notice presence in the step envelope, which its covering tests do not
func TestStepEnvelope_FieldMapping(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		res          shedengine.StepResult
		wantProducer string
		wantOutcome  string
		wantNext     string
		wantState    string
		wantContinue bool
		wantReason   string
		// wantParentNotice is the parent_notice the envelope carries; empty means the key is absent.
		wantParentNotice string
	}{
		{
			name: "DoneWithOnDone",
			res: shedengine.StepResult{
				Producer: "Discussion-Write",
				Outcome:  shedengine.Done,
				Next:     "Discussion-Bouncer",
				State:    shedengine.StateRunning,
				History:  []shedengine.HistoryEntry{{Producer: "Discussion-Write", Outcome: shedengine.Done}},
			},
			wantProducer: "Discussion-Write",
			wantOutcome:  string(shedengine.Done),
			wantNext:     "Discussion-Bouncer",
			wantState:    string(shedengine.StateRunning),
			wantContinue: true,
		},
		{
			name: "DoneTerminal",
			res: shedengine.StepResult{
				Producer: "Finalize",
				Outcome:  shedengine.Done,
				Next:     "Finalize",
				State:    shedengine.StateDone,
				History:  []shedengine.HistoryEntry{{Producer: "Finalize", Outcome: shedengine.Done}},
			},
			wantProducer: "Finalize",
			wantOutcome:  string(shedengine.Done),
			wantNext:     "Finalize",
			wantState:    string(shedengine.StateDone),
			wantContinue: false,
		},
		{
			name: "StuckWithinBudget",
			res: shedengine.StepResult{
				Producer: "Discussion-Bouncer",
				Outcome:  shedengine.Stuck,
				Next:     "Discussion-Burler",
				State:    shedengine.StateRunning,
				History:  []shedengine.HistoryEntry{{Producer: "Discussion-Bouncer", Outcome: shedengine.Stuck}},
			},
			wantProducer: "Discussion-Bouncer",
			wantOutcome:  string(shedengine.Stuck),
			wantNext:     "Discussion-Burler",
			wantState:    string(shedengine.StateRunning),
			wantContinue: true,
		},
		{
			name: "Yield",
			res: shedengine.StepResult{
				Producer: "Run-Shed",
				Outcome:  shedengine.Yield,
				Next:     "Run-Shed",
				State:    shedengine.StateRunning,
			},
			wantProducer: "Run-Shed",
			wantOutcome:  string(shedengine.Yield),
			wantNext:     "Run-Shed",
			wantState:    string(shedengine.StateRunning),
			wantContinue: false,
		},
		{
			name: "Blocked",
			res: shedengine.StepResult{
				Producer: "Discussion-Bouncer",
				Outcome:  shedengine.Stuck,
				Next:     "Discussion-Bouncer",
				State:    shedengine.StateBlocked,
				Reason:   shedengine.ReasonBounceBudgetExhausted,
				History:  []shedengine.HistoryEntry{{Producer: "Discussion-Bouncer", Outcome: shedengine.Stuck}},
			},
			wantProducer: "Discussion-Bouncer",
			wantOutcome:  string(shedengine.Stuck),
			wantNext:     "Discussion-Bouncer",
			wantState:    string(shedengine.StateBlocked),
			wantContinue: false,
			wantReason:   shedengine.ReasonBounceBudgetExhausted,
		},
		{
			name: "AlreadyDoneShortCircuit",
			res: shedengine.StepResult{
				Next:    "Finalize",
				State:   shedengine.StateDone,
				History: []shedengine.HistoryEntry{{Producer: "Finalize", Outcome: shedengine.Done}},
			},
			wantProducer: "",
			wantOutcome:  "",
			wantNext:     "Finalize",
			wantState:    string(shedengine.StateDone),
			wantContinue: false,
		},
		{
			name:         "Paused",
			res:          shedengine.StepResult{State: shedengine.StatePaused},
			wantState:    string(shedengine.StatePaused),
			wantContinue: false,
		},
		{
			name:         "Failed",
			res:          shedengine.StepResult{State: shedengine.StateFailed},
			wantState:    string(shedengine.StateFailed),
			wantContinue: false,
		},
		{
			name:             "AwaitingWithParentNotice",
			res:              shedengine.StepResult{State: shedengine.StateAwaiting, ParentNotice: "settle it"},
			wantState:        string(shedengine.StateAwaiting),
			wantContinue:     false,
			wantParentNotice: "settle it",
		},
		{
			name:         "AwaitingWithoutParentNotice",
			res:          shedengine.StepResult{State: shedengine.StateAwaiting},
			wantState:    string(shedengine.StateAwaiting),
			wantContinue: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := StepEnvelope(tt.res, "", "/some/status.json", "", StepLocations{}, nil)
			if notice, present := env["parent_notice"]; tt.wantParentNotice == "" && present {
				t.Errorf("parent_notice present without a notice: %v", notice)
			} else if tt.wantParentNotice != "" && notice != tt.wantParentNotice {
				t.Errorf("parent_notice = %v; want %q", notice, tt.wantParentNotice)
			}

			if got := env["producer"]; got != tt.wantProducer {
				t.Errorf("envelope[\"producer\"] = %v; want %v", got, tt.wantProducer)
			}
			if got := env["outcome"]; got != tt.wantOutcome {
				t.Errorf("envelope[\"outcome\"] = %v; want %v", got, tt.wantOutcome)
			}
			if got := env["next"]; got != tt.wantNext {
				t.Errorf("envelope[\"next\"] = %v; want %v", got, tt.wantNext)
			}
			if got := env["state"]; got != tt.wantState {
				t.Errorf("envelope[\"state\"] = %v; want %v", got, tt.wantState)
			}
			if got := env["continue"]; got != tt.wantContinue {
				t.Errorf("envelope[\"continue\"] = %v; want %v", got, tt.wantContinue)
			}
			if got := env["reason"]; got != tt.wantReason {
				t.Errorf("envelope[\"reason\"] = %v; want %v", got, tt.wantReason)
			}
			if got := env["history_length"]; got != len(tt.res.History) {
				t.Errorf("envelope[\"history_length\"] = %v; want %v", got, len(tt.res.History))
			}
			if got := env["status_file"]; got != "/some/status.json" {
				t.Errorf("envelope[\"status_file\"] = %v; want %v", got, "/some/status.json")
			}
			if got, present := env["progress"]; !present || got != nil {
				t.Errorf("envelope[\"progress\"] = %v (present=%v); want null for a nil progress", got, present)
			}
		})
	}
}

// TestStepKinds_IsExactlySix asserts the closed refusal-kind vocabulary is exactly the six declared constants and no larger, each non-empty and distinct.
//
//testtiming:keep pins the closed six-kind refusal vocabulary, a guard that fires when a kind is added or duplicated
func TestStepKinds_IsExactlySix(t *testing.T) {
	tiergate.Require(t, 0)
	want := []string{KindBusy, KindUnseeded, KindOwnership, KindBootstrap, KindProducer, KindInterrupted}
	if len(StepKinds) != len(want) {
		t.Fatalf("StepKinds = %v; want exactly %v", StepKinds, want)
	}
	seen := map[string]bool{}
	for _, k := range StepKinds {
		if k == "" {
			t.Error("StepKinds contains an empty entry")
		}
		if seen[k] {
			t.Errorf("StepKinds contains a duplicate entry %q", k)
		}
		seen[k] = true
	}
	for _, w := range want {
		if !seen[w] {
			t.Errorf("StepKinds missing %q", w)
		}
	}
}

// TestStepCmd_PreStepErrorReachesKindAndSkipsBuildShed covers a PreStep returning (kind, err):
// the envelope's kind field carries that exact kind, and BuildShed is never called.
func TestStepCmd_PreStepErrorReachesKindAndSkipsBuildShed(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "Only")

	build, calls := countingBuildShed(func() (*shedengine.Shed, error) {
		return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
	})

	wantErr := errors.New("not seeded")
	spec := &Spec{
		BuildShed: build,
		Hooks: Hooks{
			PreStep: func(ctx context.Context) (string, error) { return KindUnseeded, wantErr },
		},
	}

	env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
	if code != 1 {
		t.Fatalf("exit code = %d; want 1", code)
	}
	if env["kind"] != KindUnseeded {
		t.Errorf("kind = %v; want %q", env["kind"], KindUnseeded)
	}
	if env["error"] != wantErr.Error() {
		t.Errorf("error = %v; want %q", env["error"], wantErr.Error())
	}
	if *calls != 0 {
		t.Errorf("BuildShed call count = %d; want 0", *calls)
	}
}

// TestStepCmd_BusyTreatment covers step's own ErrShedBusy mapping onto spec.StepBusyKind, with
// both the passthrough and told-message forms.
func TestStepCmd_BusyTreatment(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedBlocked(t, paths, "Only")

	spec := &Spec{
		Caller:          "orch",
		StepBusyKind:    KindBusy,
		StepBusyMessage: "step: another driver already holds the run lock",
		BuildShed: func() (*shedengine.Shed, error) {
			return &shedengine.Shed{
				Producers:      []shedengine.ProducerDef{stubRow("Only")},
				StatusPath:     paths.StatusPath,
				LockPath:       paths.LockPath,
				StatusLockPath: paths.StatusLockPath,
			}, nil
		},
	}

	held, locked, err := lock.TryAcquireWriteLock(paths.LockPath)
	if err != nil {
		t.Fatalf("acquire run lock: %v", err)
	}
	if !locked {
		t.Fatal("run lock was not free at test start")
	}
	defer held.Release()

	env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
	if code != 1 {
		t.Fatalf("exit code = %d; want 1", code)
	}
	if env["kind"] != KindBusy {
		t.Errorf("kind = %v; want %q", env["kind"], KindBusy)
	}
	if env["error"] != spec.StepBusyMessage {
		t.Errorf("error = %v; want %q", env["error"], spec.StepBusyMessage)
	}
	st, _, err := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
	if err != nil || st.PendingBy != "" {
		t.Errorf("PendingBy, err = %q, %v; want empty after the busy refusal", st.PendingBy, err)
	}

	t.Run("LockedCheckRefusalCarriesItsOwnMessage", func(t *testing.T) {
		paths := newTestPaths(t)
		seedBlocked(t, paths, "Only")
		const wayForward = "way forward: end the run with the cancel verb"
		spec := &Spec{
			Caller:          "orch",
			StepBusyKind:    KindBusy,
			StepBusyMessage: "step: another driver already holds the run lock",
			BuildShed: func() (*shedengine.Shed, error) {
				return &shedengine.Shed{
					Producers:      []shedengine.ProducerDef{stubRow("Only")},
					StatusPath:     paths.StatusPath,
					LockPath:       paths.LockPath,
					StatusLockPath: paths.StatusLockPath,
					LockedCheck:    func() error { return errors.New("a cancel is ending this run; " + wayForward) },
				}, nil
			},
		}

		env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
		if code != 1 {
			t.Fatalf("exit code = %d; want 1", code)
		}
		if env["kind"] != KindBusy {
			t.Errorf("kind = %v; want %q", env["kind"], KindBusy)
		}
		message, _ := env["error"].(string)
		if message == spec.StepBusyMessage || !strings.Contains(message, "a cancel is ending this run") || !strings.HasSuffix(message, wayForward) {
			t.Errorf("error = %q; want the check's message ending in %q, not the told busy message", message, wayForward)
		}
	})
}

// TestStepCmd_ProducerHardErrorReachesKindProducer covers a Step producer hard error mapping onto
// KindProducer.
func TestStepCmd_ProducerHardErrorReachesKindProducer(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "Bad")

	wantErr := errors.New("boom")
	spec := &Spec{
		BuildShed: func() (*shedengine.Shed, error) {
			return newFakeShed(paths, []shedengine.ProducerDef{erroringRow("Bad", wantErr)}), nil
		},
	}

	env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
	if code != 1 {
		t.Fatalf("exit code = %d; want 1", code)
	}
	if env["kind"] != KindProducer {
		t.Errorf("kind = %v; want %q", env["kind"], KindProducer)
	}
	if env["error"] != wantErr.Error() {
		t.Errorf("error = %v; want %q", env["error"], wantErr.Error())
	}
}

// TestStepCmd_InterruptPolicyThreading asserts next_interrupt_policy is empty when
// InterruptPolicyFor is nil, and threaded through when the hook is filled.
func TestStepCmd_InterruptPolicyThreading(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		fillPolicy bool
		want       string
	}{
		{name: "NilHook", fillPolicy: false, want: ""},
		{name: "FilledHook", fillPolicy: true, want: "auto-retry"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths := newTestPaths(t)
			seedStatus(t, paths, "Only")

			spec := &Spec{
				BuildShed: func() (*shedengine.Shed, error) {
					return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
				},
			}
			if tt.fillPolicy {
				spec.Hooks.InterruptPolicyFor = func(row string) string { return tt.want }
			}

			env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
			if code != 0 {
				t.Fatalf("exit code = %d; want 0", code)
			}
			if env["next_interrupt_policy"] != tt.want {
				t.Errorf("next_interrupt_policy = %v; want %q", env["next_interrupt_policy"], tt.want)
			}
		})
	}
}

// TestStepCmd_PostStepOrderingAndScope covers PostStep's own contract: called with the returned
// StepResult on the success path before the envelope is written, and never called on either the
// PreStep-error or the Step-error path.
func TestStepCmd_PostStepOrderingAndScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("SuccessPath_CalledBeforeEnvelope", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "Only")

		var postStepRes shedengine.StepResult
		var postStepCalled bool
		var out strings.Builder

		spec := &Spec{
			BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
			},
			Hooks: Hooks{
				// Writes into the SAME writer the envelope is written to, so ordering is provable
				// from the buffer's own contents rather than from a call counter alone.
				PostStep: func(res shedengine.StepResult) {
					postStepCalled = true
					postStepRes = res
					out.WriteString("POSTSTEP-MARKER\n")
				},
			},
		}

		code := clihelp.Execute(stepCmd(stepTexts(), spec), &out, nil)
		if code != 0 {
			t.Fatalf("exit code = %d; want 0", code)
		}
		if !postStepCalled {
			t.Fatal("PostStep was not called on the success path")
		}
		if postStepRes.Producer != "Only" {
			t.Errorf("PostStep's res.Producer = %q; want %q", postStepRes.Producer, "Only")
		}

		markerIdx := strings.Index(out.String(), "POSTSTEP-MARKER")
		envelopeIdx := strings.Index(out.String(), `"ok"`)
		if markerIdx < 0 || envelopeIdx < 0 || markerIdx > envelopeIdx {
			t.Fatalf("PostStep's marker did not precede the envelope in output: %q", out.String())
		}
	})

	t.Run("PreStepError_NeverCalled", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "Only")

		called := false
		spec := &Spec{
			BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
			},
			Hooks: Hooks{
				PreStep:  func(ctx context.Context) (string, error) { return KindBootstrap, errors.New("nope") },
				PostStep: func(res shedengine.StepResult) { called = true },
			},
		}

		_, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
		if code != 1 {
			t.Fatalf("exit code = %d; want 1", code)
		}
		if called {
			t.Error("PostStep was called on the PreStep-error path")
		}
	})

	t.Run("StepError_NeverCalled", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "Bad")

		called := false
		spec := &Spec{
			BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{erroringRow("Bad", errors.New("boom"))}), nil
			},
			Hooks: Hooks{
				PostStep: func(res shedengine.StepResult) { called = true },
			},
		}

		_, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
		if code != 1 {
			t.Fatalf("exit code = %d; want 1", code)
		}
		if called {
			t.Error("PostStep was called on the Step-error path")
		}
	})
}

// TestStepCmd_AfterStep covers AfterStep's contract:
// called after PostStep and before the envelope on success, called with the error on a producer or busy failure, never called when PreStep or BuildShed refuses, and its return is the envelope's friction key;
// a nil hook leaves it empty.
func TestStepCmd_AfterStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("Success_AfterPostStepBeforeEnvelope", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "Only")

		var out strings.Builder
		var afterRes shedengine.StepResult
		var afterErr error
		var afterCalls int
		spec := &Spec{
			BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
			},
			Hooks: Hooks{
				PostStep: func(res shedengine.StepResult) { out.WriteString("POSTSTEP-MARKER\n") },
				AfterStep: func(ctx context.Context, res shedengine.StepResult, stepErr error) string {
					afterCalls++
					afterRes = res
					afterErr = stepErr
					out.WriteString("AFTERSTEP-MARKER\n")
					return "reflected"
				},
			},
		}

		code := clihelp.Execute(stepCmd(stepTexts(), spec), &out, nil)
		if code != 0 {
			t.Fatalf("exit code = %d; want 0", code)
		}
		if afterCalls != 1 {
			t.Fatalf("AfterStep call count = %d; want 1", afterCalls)
		}
		if afterRes.Producer != "Only" || afterErr != nil {
			t.Errorf("AfterStep got res.Producer=%q err=%v; want Only and nil", afterRes.Producer, afterErr)
		}
		got := out.String()
		postIdx := strings.Index(got, "POSTSTEP-MARKER")
		afterIdx := strings.Index(got, "AFTERSTEP-MARKER")
		envelopeIdx := strings.Index(got, `"ok"`)
		if postIdx < 0 || afterIdx < postIdx || envelopeIdx < afterIdx {
			t.Fatalf("want PostStep, then AfterStep, then the envelope; output: %q", got)
		}
		if !strings.Contains(got, `"friction":"reflected"`) {
			t.Errorf("success envelope lacks friction=reflected: %q", got)
		}
	})

	t.Run("ProducerError_ReceivesErrorAndReportsFriction", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "Bad")

		wantErr := errors.New("boom")
		var afterErr error
		spec := &Spec{
			BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{erroringRow("Bad", wantErr)}), nil
			},
			Hooks: Hooks{AfterStep: func(ctx context.Context, res shedengine.StepResult, stepErr error) string {
				afterErr = stepErr
				return "failed-reflected"
			}},
		}

		env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
		if code != 1 {
			t.Fatalf("exit code = %d; want 1", code)
		}
		if afterErr == nil || afterErr.Error() != wantErr.Error() {
			t.Errorf("AfterStep's stepErr = %v; want %v", afterErr, wantErr)
		}
		if env["friction"] != "failed-reflected" {
			t.Errorf("friction = %v; want failed-reflected", env["friction"])
		}
	})

	t.Run("BusyError_ReceivesErrorAndReportsFriction", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "Only")

		var afterErr error
		spec := &Spec{
			StepBusyKind: KindBusy,
			BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
			},
			Hooks: Hooks{AfterStep: func(ctx context.Context, res shedengine.StepResult, stepErr error) string {
				afterErr = stepErr
				return "busy-skipped"
			}},
		}

		held, locked, err := lock.TryAcquireWriteLock(paths.LockPath)
		if err != nil || !locked {
			t.Fatalf("acquire run lock: locked=%v err=%v", locked, err)
		}
		defer held.Release()

		env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
		if code != 1 {
			t.Fatalf("exit code = %d; want 1", code)
		}
		if !errors.Is(afterErr, shedengine.ErrShedBusy) {
			t.Errorf("AfterStep's stepErr = %v; want ErrShedBusy", afterErr)
		}
		if env["friction"] != "busy-skipped" {
			t.Errorf("friction = %v; want busy-skipped", env["friction"])
		}
	})

	t.Run("PreStepAndBuildShedRefusals_NeverCalledAndFrictionEmpty", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "Only")

		called := false
		after := func(ctx context.Context, res shedengine.StepResult, stepErr error) string {
			called = true
			return "should-not-appear"
		}
		specs := map[string]*Spec{
			"PreStep": {Hooks: Hooks{
				PreStep:   func(ctx context.Context) (string, error) { return KindUnseeded, errors.New("nope") },
				AfterStep: after,
			}},
			"BuildShed": {
				BuildShed: func() (*shedengine.Shed, error) { return nil, errors.New("build") },
				Hooks:     Hooks{AfterStep: after},
			},
		}
		for name, spec := range specs {
			env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
			if code != 1 {
				t.Fatalf("%s: exit code = %d; want 1", name, code)
			}
			if v, ok := env["friction"]; !ok || v != "" {
				t.Errorf("%s: friction = %v (present=%v); want present and empty", name, v, ok)
			}
		}
		if called {
			t.Error("AfterStep was called on a PreStep or BuildShed refusal")
		}
	})

	t.Run("NilHook_FrictionEmpty", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "Only")
		ok := &Spec{BuildShed: func() (*shedengine.Shed, error) {
			return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
		}}
		env, code := execEnvelope(t, stepCmd(stepTexts(), ok), nil)
		if code != 0 {
			t.Fatalf("success: exit code = %d; want 0", code)
		}
		if v, present := env["friction"]; !present || v != "" {
			t.Errorf("success: friction = %v (present=%v); want present and empty", v, present)
		}

		paths2 := newTestPaths(t)
		seedStatus(t, paths2, "Bad")
		bad := &Spec{BuildShed: func() (*shedengine.Shed, error) {
			return newFakeShed(paths2, []shedengine.ProducerDef{erroringRow("Bad", errors.New("boom"))}), nil
		}}
		env, code = execEnvelope(t, stepCmd(stepTexts(), bad), nil)
		if code != 1 {
			t.Fatalf("error: exit code = %d; want 1", code)
		}
		if v, present := env["friction"]; !present || v != "" {
			t.Errorf("error: friction = %v (present=%v); want present and empty", v, present)
		}
	})
}

// TestStepCmd_ErrorEnvelopesCarryLocations covers every error path: each envelope carries the three
// location keys, scratch_dir and friction_dir echo the Spec, and kind is unchanged.
func TestStepCmd_ErrorEnvelopesCarryLocations(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "Bad")

	tests := []struct {
		name     string
		spec     func() *Spec
		wantKind string
	}{
		{"PreStepError", func() *Spec {
			return &Spec{Hooks: Hooks{PreStep: func(ctx context.Context) (string, error) { return KindUnseeded, errors.New("x") }}}
		}, KindUnseeded},
		{"NilBuildShed", func() *Spec { return &Spec{} }, KindBootstrap},
		{"BuildShedError", func() *Spec {
			return &Spec{BuildShed: func() (*shedengine.Shed, error) { return nil, errors.New("build") }}
		}, KindBootstrap},
		{"Busy", func() *Spec {
			return &Spec{StepBusyKind: KindBusy, BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Bad")}), nil
			}}
		}, KindBusy},
		{"ProducerError", func() *Spec {
			return &Spec{BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{erroringRow("Bad", errors.New("boom"))}), nil
			}}
		}, KindProducer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "Busy" {
				held, locked, err := lock.TryAcquireWriteLock(paths.LockPath)
				if err != nil || !locked {
					t.Fatalf("acquire run lock: locked=%v err=%v", locked, err)
				}
				defer held.Release()
			}
			spec := tt.spec()
			spec.ScratchDir = "/scratch"
			spec.FrictionDir = "/friction"
			spec.RunID = "my-slug"

			env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
			if code != 1 {
				t.Fatalf("exit code = %d; want 1", code)
			}
			if env["kind"] != tt.wantKind {
				t.Errorf("kind = %v; want %q", env["kind"], tt.wantKind)
			}
			if env["scratch_dir"] != "/scratch" {
				t.Errorf("scratch_dir = %v; want /scratch", env["scratch_dir"])
			}
			if env["friction_dir"] != "/friction" {
				t.Errorf("friction_dir = %v; want /friction", env["friction_dir"])
			}
			if _, ok := env["trace_file"]; !ok {
				t.Errorf("envelope missing trace_file: %v", env)
			}
			if env["run_id"] != "my-slug" {
				t.Errorf("run_id = %v; want my-slug", env["run_id"])
			}
			if env["trace_id"] != logger.TraceID() {
				t.Errorf("trace_id = %v; want %q", env["trace_id"], logger.TraceID())
			}
			if v, ok := env["transient"]; !ok || v != "" {
				t.Errorf("transient = %v (present=%v); want present and empty", v, ok)
			}
			wantKeys := map[string]bool{
				"ok": true, "error": true, "kind": true, "transient": true, "refusal": true, "friction": true, "trace_file": true,
				"friction_dir": true, "scratch_dir": true, "trace_id": true, "run_id": true,
			}
			if len(env) != len(wantKeys) {
				t.Errorf("error envelope key count = %d; want %d (%v)", len(env), len(wantKeys), env)
			}
			for k := range env {
				if !wantKeys[k] {
					t.Errorf("error envelope has unexpected key %q", k)
				}
			}
		})
	}
}

// TestStepCmd_ErrorEnvelopesCarryTransientClassAndRefusalKind covers a PreStep, a BuildShed and a producer failure.
// Each carries its transient class and refusal kind on the envelope while the kind is unchanged.
// It also covers the busy refusal reporting an empty class even when the classifier would mark its error.
func TestStepCmd_ErrorEnvelopesCarryTransientClassAndRefusalKind(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "Bad")

	tests := []struct {
		name          string
		spec          func() *Spec
		wantKind      string
		wantTransient string
		wantRefusal   string
	}{
		{"PreStep", func() *Spec {
			return &Spec{Hooks: Hooks{PreStep: func(ctx context.Context) (string, error) {
				return KindUnseeded, shedengine.MarkTransient(shedengine.TransientGitTransport, errors.New("push"))
			}}}
		}, KindUnseeded, string(shedengine.TransientGitTransport), ""},
		{"BuildShed", func() *Spec {
			return &Spec{BuildShed: func() (*shedengine.Shed, error) {
				return nil, shedengine.MarkTransient(shedengine.TransientAgentStart, errors.New("start"))
			}}
		}, KindBootstrap, string(shedengine.TransientAgentStart), ""},
		{"ProducerRefusedForApproval", func() *Spec {
			return &Spec{BuildShed: func() (*shedengine.Shed, error) {
				refused := shedengine.MarkRefusal(shedengine.RefusalOperatorApproval, errors.New("not approved"))
				return newFakeShed(paths, []shedengine.ProducerDef{erroringRow("Bad", refused)}), nil
			}}
		}, KindProducer, "", "operator-approval"},
		{"Producer", func() *Spec {
			return &Spec{BuildShed: func() (*shedengine.Shed, error) {
				shed := newFakeShed(paths, []shedengine.ProducerDef{erroringRow("Bad", errors.New("api"))})
				shed.Transient = func(error) shedengine.TransientClass { return shedengine.TransientGitHubAPI }
				return shed, nil
			}}
		}, KindProducer, string(shedengine.TransientGitHubAPI), ""},
		{"Busy", func() *Spec {
			return &Spec{StepBusyKind: KindBusy, BuildShed: func() (*shedengine.Shed, error) {
				shed := newFakeShed(paths, []shedengine.ProducerDef{stubRow("Bad")})
				shed.Transient = func(error) shedengine.TransientClass { return shedengine.TransientGitHubAPI }
				return shed, nil
			}}
		}, KindBusy, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "Busy" {
				held, locked, err := lock.TryAcquireWriteLock(paths.LockPath)
				if err != nil || !locked {
					t.Fatalf("acquire run lock: locked=%v err=%v", locked, err)
				}
				defer held.Release()
			}
			env, code := execEnvelope(t, stepCmd(stepTexts(), tt.spec()), nil)
			if code != 1 {
				t.Fatalf("exit code = %d; want 1", code)
			}
			if env["kind"] != tt.wantKind {
				t.Errorf("kind = %v; want %q", env["kind"], tt.wantKind)
			}
			if env["transient"] != tt.wantTransient {
				t.Errorf("transient = %v; want %q", env["transient"], tt.wantTransient)
			}
			if env["refusal"] != tt.wantRefusal {
				t.Errorf("refusal = %v; want %q", env["refusal"], tt.wantRefusal)
			}
		})
	}
}

// TestStepCmd_SuccessEnvelopeEchoesLocations asserts the success envelope echoes the Spec's two
// told locations and reports an empty trace_file with no sink armed.
func TestStepCmd_SuccessEnvelopeEchoesLocations(t *testing.T) {
	tiergate.Require(t, 0)
	paths := newTestPaths(t)
	seedStatus(t, paths, "Only")
	spec := &Spec{
		ScratchDir:  "/scratch",
		FrictionDir: "/friction",
		BuildShed: func() (*shedengine.Shed, error) {
			return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
		},
	}

	env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
	if code != 0 {
		t.Fatalf("exit code = %d; want 0 (%v)", code, env)
	}
	if env["scratch_dir"] != "/scratch" || env["friction_dir"] != "/friction" {
		t.Errorf("scratch_dir/friction_dir = %v/%v; want /scratch and /friction", env["scratch_dir"], env["friction_dir"])
	}
	if env["trace_file"] != "" {
		t.Errorf("trace_file = %v; want empty with no sink armed", env["trace_file"])
	}
}

// TestStepCmd_SuccessEnvelopeCarriesIdentityAndProgress asserts the success envelope carries the
// told run_id, the process trace id, and progress matching ProgressAt(res.Next), and reports a null
// progress for an unarmed Routing.
func TestStepCmd_SuccessEnvelopeCarriesIdentityAndProgress(t *testing.T) {
	tiergate.Require(t, 0)
	routing := shedengine.Routing{
		Entry: "A",
		Producers: []shedengine.ProducerDef{
			{Name: "A", OnDone: "B"},
			{Name: "B"},
		},
	}
	build := func(paths testPaths) func() (*shedengine.Shed, error) {
		return func() (*shedengine.Shed, error) {
			return newFakeShed(paths, []shedengine.ProducerDef{
				{Name: "A", Producer: stubRow("A").Producer, OnDone: "B"},
				stubRow("B"),
			}), nil
		}
	}

	t.Run("Armed", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "A")
		spec := &Spec{RunID: "my-slug", Routing: routing, BuildShed: build(paths)}

		env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
		if code != 0 {
			t.Fatalf("exit code = %d; want 0 (%v)", code, env)
		}
		if env["run_id"] != "my-slug" {
			t.Errorf("run_id = %v; want my-slug", env["run_id"])
		}
		if env["trace_id"] != logger.TraceID() {
			t.Errorf("trace_id = %v; want %q", env["trace_id"], logger.TraceID())
		}
		want := routing.ProgressAt("B")
		got, ok := env["progress"].(map[string]any)
		if !ok {
			t.Fatalf("progress = %v; want an object", env["progress"])
		}
		wantCompact := map[string]any{"step": float64(want.Step), "steps": float64(want.Steps), "name": want.Name}
		if !reflect.DeepEqual(got, wantCompact) {
			t.Errorf("progress = %v; want the compact %v without remaining", got, wantCompact)
		}
	})

	// A step resuming a blocked run records the caller label on the entry it appends, and none when the caller is empty.
	for _, tt := range []struct {
		name, caller, wantBy string
	}{
		{name: "ResumeRecordsCaller", caller: "orch", wantBy: "orch"},
		{name: "ResumeWithoutCallerRecordsNone"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			paths := newTestPaths(t)
			seedBlocked(t, paths, "A")
			spec := &Spec{Routing: routing, BuildShed: build(paths), Caller: tt.caller}

			if env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil); code != 0 {
				t.Fatalf("exit code = %d; want 0 (%v)", code, env)
			}
			st, _, err := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
			if err != nil {
				t.Fatalf("re-read status: %v", err)
			}
			if len(st.History) != 1 || st.History[0].By != tt.wantBy || st.PendingBy != "" {
				t.Errorf("History, PendingBy = %+v, %q; want one entry with By %q and nothing pending", st.History, st.PendingBy, tt.wantBy)
			}
		})
	}

	t.Run("Unarmed", func(t *testing.T) {
		paths := newTestPaths(t)
		seedStatus(t, paths, "A")
		spec := &Spec{BuildShed: build(paths)}

		env, code := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
		if code != 0 {
			t.Fatalf("exit code = %d; want 0 (%v)", code, env)
		}
		if v, ok := env["progress"]; !ok || v != nil {
			t.Errorf("progress = %v (present=%v); want null", v, ok)
		}
	})
}

// TestStepCmd_TraceFileHoldsBoundaryRecords arms the durable sink and asserts trace_file names a
// file holding the step boundary records. It never runs in parallel: the sink override is
// package-level state.
func TestStepCmd_TraceFileHoldsBoundaryRecords(t *testing.T) {
	tiergate.Require(t, 0)
	logger.SetDurableSinkDir(t.TempDir())
	t.Cleanup(func() { logger.SetDurableSinkDir("") })

	paths := newTestPaths(t)
	seedStatus(t, paths, "Only")
	spec := &Spec{BuildShed: func() (*shedengine.Shed, error) {
		return newFakeShed(paths, []shedengine.ProducerDef{stubRow("Only")}), nil
	}}

	env, _ := execEnvelope(t, stepCmd(stepTexts(), spec), nil)
	traceFile, _ := env["trace_file"].(string)
	body := readTrace(t, traceFile)
	for _, want := range []string{`msg="shed: step"`, `msg="shed: step done"`, "producer="} {
		if !strings.Contains(body, want) {
			t.Errorf("trace file lacks %s:\n%s", want, body)
		}
	}

	refused := &Spec{Hooks: Hooks{PreStep: func(ctx context.Context) (string, error) { return KindUnseeded, errors.New("nope") }}}
	env, _ = execEnvelope(t, stepCmd(stepTexts(), refused), nil)
	traceFile, _ = env["trace_file"].(string)
	body = readTrace(t, traceFile)
	if !strings.Contains(body, `msg="shed: step refused"`) || !strings.Contains(body, "kind="+KindUnseeded) {
		t.Errorf("trace file lacks the refusal record with its kind:\n%s", body)
	}
}

// readTrace reads the trace file at path, failing the test when the path is empty or unreadable.
func readTrace(t *testing.T, path string) string {
	t.Helper()
	if path == "" || !filepath.IsAbs(path) {
		t.Fatalf("trace_file = %q; want an absolute path", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read trace file: %v", err)
	}
	return string(data)
}
