// step_test.go covers the generic step body's closed envelope key set and its six-kind closed vocabulary.
// It also covers the error envelopes' kinds and keys, and AfterStep's placement and friction key.
// It holds the flow over run, step, status, pause and goto,
// and the tables of the failed-step refusal and the loop child's judgement.

package shedverbs

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/spf13/cobra"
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
			name:             "AwaitingWithParentNotice",
			res:              shedengine.StepResult{State: shedengine.StateAwaiting, ParentNotice: "settle it"},
			wantState:        string(shedengine.StateAwaiting),
			wantContinue:     false,
			wantParentNotice: "settle it",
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

// TestStepCmd_AfterStep covers AfterStep's contract:
// on success it is called after PostStep and before the envelope, and on a producer failure it gets the error.
// It is never called when PreStep or BuildShed refuses, and its return is the envelope's friction key.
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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

// TestStepCmd_ResumeRecordsCaller asserts a step resuming a blocked run records the caller label on the entry it appends.
// An empty caller records none.
func TestStepCmd_ResumeRecordsCaller(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range []struct {
		name, caller, wantBy string
	}{
		{name: "ResumeRecordsCaller", caller: "orch", wantBy: "orch"},
		{name: "ResumeWithoutCallerRecordsNone"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			paths := newTestPaths(t)
			seedStatus(t, paths, "A", shedengine.StateBlocked)
			spec := &Spec{Caller: tt.caller, BuildShed: func() (*shedengine.Shed, error) {
				return newFakeShed(paths, []shedengine.ProducerDef{stubRow("A")}), nil
			}}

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
}

// TestVerbsFlow runs each generic verb's command over one two-row fake shed and a seeded status file.
func TestVerbsFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	running := func(t *testing.T, paths testPaths) { seedStatus(t, paths, "A") }
	blocked := func(t *testing.T, paths testPaths) { seedStatus(t, paths, "B", shedengine.StateBlocked) }
	step := func(next string, position float64) map[string]any {
		return map[string]any{"ok": true, "next": next, "state": "running", "continue": true,
			"progress": map[string]any{"step": position, "steps": 2.0, "name": next}}
	}
	tests := []struct {
		name string
		verb func(VerbTexts, *Spec) *cobra.Command
		args []string
		seed func(t *testing.T, paths testPaths)
		// held is whether another holder has the run lock.
		held bool
		// failure, when set, is the hard error the first row's producer returns.
		failure  error
		want     map[string]any
		wantCode int
		// wantState, wantRow and wantPause are the status file afterwards.
		wantState shedengine.State
		wantRow   string
		wantPause bool
	}{
		{name: "run to done", verb: runCmd, seed: running,
			want:      map[string]any{"ok": true, "outcome": string(shedengine.Done), "halted_producer": "B", "history_length": 2.0},
			wantState: shedengine.StateDone, wantRow: "B"},
		{name: "step to the next row", verb: stepCmd, seed: running,
			want:      step("B", 2),
			wantState: shedengine.StateRunning, wantRow: "B"},
		{name: "step on a held run lock", verb: stepCmd, seed: running, held: true, wantCode: 1,
			want:      map[string]any{"ok": false, "kind": KindBusy, "refusal": "", "transient": "", "error": "held elsewhere"},
			wantState: shedengine.StateRunning, wantRow: "A"},
		{name: "step over a transient producer error", verb: stepCmd, seed: running, wantCode: 1,
			failure:   shedengine.MarkTransient(shedengine.TransientGitTransport, errors.New("boom")),
			want:      map[string]any{"ok": false, "kind": KindProducer, "refusal": "", "transient": string(shedengine.TransientGitTransport), "error": "boom"},
			wantState: shedengine.StateFailed, wantRow: "A"},
		{name: "status of a running run", verb: statusCmd, seed: running,
			want: map[string]any{"ok": true, "state": "running", "current_producer": "A",
				"progress": map[string]any{"step": 1.0, "steps": 2.0, "name": "A", "remaining": []any{"B"}}},
			wantState: shedengine.StateRunning, wantRow: "A"},
		{name: "status of a halted run", verb: statusCmd, seed: blocked,
			want: map[string]any{"ok": true, "state": "blocked", "current_producer": "B", "error": "stuck",
				"progress": map[string]any{"step": 2.0, "steps": 2.0, "name": "B", "remaining": []any{}}},
			wantState: shedengine.StateBlocked, wantRow: "B"},
		{name: "pause of a running run", verb: pauseCmd, seed: running,
			want:      map[string]any{"ok": true},
			wantState: shedengine.StateRunning, wantRow: "A", wantPause: true},
		{name: "goto an earlier row of a blocked run", verb: gotoCmd, args: []string{"--to", "A"}, seed: blocked,
			want:      map[string]any{"ok": true, "current_producer": "A", "state": "paused"},
			wantState: shedengine.StatePaused, wantRow: "A"},
		{name: "goto an unknown row is refused", verb: gotoCmd, args: []string{"--to", "Z"}, seed: blocked, wantCode: 1,
			want:      map[string]any{"ok": false},
			wantState: shedengine.StateBlocked, wantRow: "B"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			paths := newTestPaths(t)
			tt.seed(t, paths)
			first := stubRow("A")
			if tt.failure != nil {
				first = erroringRow("A", tt.failure)
			}
			first.OnDone = "B"
			rows := []shedengine.ProducerDef{first, stubRow("B")}
			spec := &Spec{
				StatusPath:      paths.StatusPath,
				LockPath:        paths.LockPath,
				StatusLockPath:  paths.StatusLockPath,
				RunID:           "run-1",
				Routing:         shedengine.Routing{Entry: "A", Producers: rows},
				StepBusyKind:    KindBusy,
				StepBusyMessage: "held elsewhere",
				BuildShed:       func() (*shedengine.Shed, error) { return newFakeShed(paths, rows), nil },
			}
			if tt.held {
				held, locked, err := lock.TryAcquireWriteLock(paths.LockPath)
				if err != nil || !locked {
					t.Fatalf("hold the run lock = %v, locked %v; want held", err, locked)
				}
				t.Cleanup(func() { _ = held.Release() })
			}
			texts := VerbTexts{Run: VerbText{Use: "run"}, Step: VerbText{Use: "step"}, Status: VerbText{Use: "status"}, Pause: VerbText{Use: "pause"}, Goto: VerbText{Use: "goto"}}

			env, code := execEnvelope(t, tt.verb(texts, spec), tt.args)

			if code != tt.wantCode {
				t.Errorf("exit code = %d; want %d (%v)", code, tt.wantCode, env)
			}
			for key, want := range tt.want {
				if !reflect.DeepEqual(env[key], want) {
					t.Errorf("envelope %s = %v; want %v", key, env[key], want)
				}
			}
			st, _, err := state.ReadJSON[shedengine.Status](paths.StatusPath, paths.StatusLockPath)
			if err != nil || st.State != tt.wantState || st.CurrentProducer != tt.wantRow || st.PauseRequested != tt.wantPause {
				t.Errorf("status = %s at %s, pause requested %v, %v; want %s at %s, %v", st.State, st.CurrentProducer, st.PauseRequested, err, tt.wantState, tt.wantRow, tt.wantPause)
			}
		})
	}
}

// TestStepRefusal covers the kind and message each failed step's error maps to.
func TestStepRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		err         error
		busyMessage string
		wantKind    string
		wantMsg     string
	}{
		{"a refused locked check keeps its own text", fmt.Errorf("cancelling: %w", shedengine.ErrLockedCheckRefused), "told", "held", "cancelling: refused under the run lock"},
		{"a busy run takes the told message", shedengine.ErrShedBusy, "told", "held", "told"},
		{"a busy run without a told message keeps its own text", shedengine.ErrShedBusy, "", "held", "shed is already running"},
		{"any other error is a producer failure", errors.New("boom"), "told", KindProducer, "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			kind, msg := stepRefusal(tt.err, "held", tt.busyMessage)
			if kind != tt.wantKind || msg != tt.wantMsg {
				t.Errorf("stepRefusal = %q, %q; want %q, %q", kind, msg, tt.wantKind, tt.wantMsg)
			}
		})
	}
}

// TestDecideChildStop covers what the loop does after each kind of finished child.
func TestDecideChildStop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	failed := childFacts{answered: true, kind: KindProducer, classChecked: true}
	transient := failed
	transient.transient = shedengine.TransientGitTransport
	restepped, leftToDriver, unchecked := transient, transient, transient
	restepped.restepped = true
	leftToDriver.leftToDriver = true
	unchecked.classChecked = false
	tests := []struct {
		name  string
		facts childFacts
		want  childStop
	}{
		{"a success that continues", childFacts{success: true, keepGoing: true, answered: true}, childContinue},
		{"a success that halts", childFacts{success: true, answered: true}, childHalted},
		{"a fired pause condition", childFacts{success: true, conditionPause: true, answered: true}, childCondition},
		{"a busy run", childFacts{answered: true, kind: KindBusy}, childBusy},
		{"an error whose class is unchecked", unchecked, childCheckClass},
		{"a first transient failure", transient, childRestep},
		{"a transient failure already re-stepped", restepped, childError},
		{"a class left to the driver", leftToDriver, childError},
		{"an error with no transient class", failed, childError},
		{"a child with no envelope", childFacts{}, childInterrupted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideChildStop(tt.facts); got != tt.want {
				t.Errorf("decideChildStop(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
