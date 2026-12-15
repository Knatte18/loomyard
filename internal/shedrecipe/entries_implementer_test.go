// entries_implementer_test.go pins the Implementer entry: the engine its setting names builds the row, and every unusable setting refuses with a way forward.
// It also pins the row's guards element: the request it hands the gate fixer seam, and its refusals.

package shedrecipe

import (
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newImplementerTestEnv returns newTestEnv with a setting lookup answering arras.implementer with webster.
func newImplementerTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.Setting = fakeSetting(map[string]any{"arras.implementer": "webster"})
	return env
}

// implementerTestConfig is the Config of an Implementer row naming arras.implementer.
func implementerTestConfig(*testing.T, Env) Config {
	return Config{implementerSettingKey: "arras.implementer"}
}

func TestImplementerEntry_WebsterBuildsTheWebsterProducer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	env := newImplementerTestEnv(t)
	producer, err := implementerEntry(RowIdentity{Name: "Webster"}, implementerTestConfig(t, env), env)
	if err != nil {
		t.Fatalf("implementerEntry() error = %v; want nil", err)
	}
	want := reflect.TypeOf(loomshed.NewWebsterProducer("", env.ConfigDirs, nil, env.WebsterDeps, nil, env.ImplementerSeam))
	if got := reflect.TypeOf(producer); got != want {
		t.Errorf("implementerEntry() producer type = %v; want %v", got, want)
	}
}

// withFormatStep fills env's format step and merge base reader.
// It returns the producer type of a row that runs the step once it reports Done.
func withFormatStep(env *Env) reflect.Type {
	env.VerifyMergeBase = func() (string, error) { return "base", nil }
	env.FormatStep = func(string) ([]string, error) { return nil, nil }
	return reflect.TypeOf(loomshed.WithFormatStepOnDone(nil, "", env.VerifyMergeBase, env.FormatStep, nil))
}

func TestImplementerEntry_AToldFormatStepRunsOnceTheRowIsDone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	env := newImplementerTestEnv(t)
	want := withFormatStep(&env)
	producer, err := implementerEntry(RowIdentity{Name: "Webster"}, implementerTestConfig(t, env), env)
	if err != nil {
		t.Fatalf("implementerEntry() error = %v; want nil", err)
	}
	if got := reflect.TypeOf(producer); got != want {
		t.Errorf("implementerEntry() producer type = %v; want %v", got, want)
	}
}

func TestImplementerEntry_ForwardsTheRestOfTheRowConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		implementer string
		extra       Config
		wantErr     string
	}{
		{"WebsterGatesKeyBuilds", "webster", gatesCfg("plan", 4), ""},
		{"WebsterUnknownKeyIsRefusedByTheConstructor", "webster", Config{"bogus": true}, `"bogus"`},
		{"WeaverGatesKeyBuilds", "weaver", gatesCfg("plan", 4), ""},
		{"WeaverUnknownKeyIsRefusedByTheConstructor", "weaver", Config{"bogus": true}, `"bogus"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := reworkTestEnv(t)
			env.Setting = fakeSetting(map[string]any{"arras.implementer": tt.implementer})
			cfg := Config{implementerSettingKey: "arras.implementer"}
			for key, value := range tt.extra {
				cfg[key] = value
			}
			producer, err := implementerEntry(RowIdentity{Name: "Webster"}, cfg, env)
			if tt.wantErr != "" {
				assertErrContains(t, err, tt.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("implementerEntry() error = %v; want nil", err)
			}
			if producer == nil {
				t.Error("implementerEntry() producer = nil; want the webster producer")
			}
		})
	}
}

func TestImplementerEntry_GuardsElement(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	guardsElement := func(edit func(map[string]any)) Config {
		elem := map[string]any{"name": "guards", "attempts": 1, "fixer": "arras.gate_fixer", "guards": "darn-guards"}
		if edit != nil {
			edit(elem)
		}
		return Config{implementerSettingKey: "arras.implementer", "gates": []any{
			map[string]any{"name": "plan", "attempts": 4},
			elem,
		}}
	}
	const guardCall = "lym gate test --wait --gate darn-guards"
	tests := []struct {
		name string
		cfg  Config
		// fixer is what arras.gate_fixer holds.
		fixer string
		// guardCall is what env.GuardCommand answers.
		guardCall string
		// wantPass says whether the seam is handed the pass and the row runs it once it is Done.
		wantPass bool
		wantErr  []string
	}{
		{name: "AnElementWithADeclaredKeyHandsTheSeamOnePassingEntry", cfg: guardsElement(nil), fixer: "opus", guardCall: guardCall, wantPass: true},
		{name: "AnEmptyFixerSettingRunsNoPass", cfg: guardsElement(nil), fixer: "", guardCall: guardCall},
		{name: "AnUndeclaredGuardsKeyRunsNoPass", cfg: guardsElement(nil), fixer: "opus"},
		{name: "AnElementWithoutFixerIsRefused", cfg: guardsElement(func(elem map[string]any) { delete(elem, "fixer") }), fixer: "opus", wantErr: []string{`element 1 (guards)`, `carries no "fixer"`, "way forward:"}},
		{name: "AnElementWithoutGuardsIsRefused", cfg: guardsElement(func(elem map[string]any) { delete(elem, "guards") }), fixer: "opus", wantErr: []string{`carries no "guards"`, "way forward:"}},
		{name: "AnUnknownKeyIsRefused", cfg: guardsElement(func(elem map[string]any) { elem["pass_on_cap"] = true }), fixer: "opus", wantErr: []string{`"pass_on_cap"`, "way forward:"}},
		{name: "NegativeAttemptsAreRefused", cfg: guardsElement(func(elem map[string]any) { elem["attempts"] = -1 }), fixer: "opus", wantErr: []string{"must not be negative", "way forward:"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := reworkTestEnv(t)
			env.Setting = fakeSetting(map[string]any{"arras.implementer": "webster", "arras.gate_fixer": tt.fixer})
			env.GuardCommand = func(string) (string, error) { return tt.guardCall, nil }
			calls := recordGateFixer(&env)

			producer, err := implementerEntry(RowIdentity{Name: "Weave"}, tt.cfg, env)

			if len(tt.wantErr) > 0 {
				assertErrContains(t, err, `row "Weave"`)
				for _, want := range tt.wantErr {
					assertErrContains(t, err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("implementerEntry() error = %v; want nil", err)
			}
			want := reflect.TypeOf(loomshed.NewWebsterProducer("", env.ConfigDirs, nil, env.WebsterDeps, nil, env.ImplementerSeam))
			if tt.wantPass {
				want = reflect.TypeOf(loomshed.WithGuardPassOnDone(nil, "", nil, nil, nil))
			}
			if got := reflect.TypeOf(producer); got != want {
				t.Errorf("implementerEntry() producer type = %v; want %v", got, want)
			}
			if !tt.wantPass {
				if len(*calls) != 0 {
					t.Errorf("GateFixer called %d times; want none", len(*calls))
				}
				return
			}
			if len(*calls) != 1 {
				t.Fatalf("GateFixer called %d times; want 1", len(*calls))
			}
			call := (*calls)[0]
			if call.Row != "Weave" || call.Entry != "guards" || call.GuardsKey != "darn-guards" || call.Guards == nil {
				t.Errorf("request = row %q, entry %q, guards key %q, guard pass %v; want Weave, guards, darn-guards and a guard pass", call.Row, call.Entry, call.GuardsKey, call.Guards != nil)
			}
			if len(call.Spec) != 1 || call.Spec[0].Name != "guards" || call.Spec[0].Attempts != 1 {
				t.Fatalf("request spec = %+v; want one guards entry with 1 attempt", call.Spec)
			}
			if result, err := call.Spec[0].Gate(); err != nil || !result.Passed {
				t.Errorf("the guards entry's own gate = (%+v, %v); want a pass", result, err)
			}
		})
	}
}

// TestRecordGuardsFailure pins that only a failing guard result a fixer can act on reads as failed tests.
func TestRecordGuardsFailure(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		result shuttleengine.GateResult
		err    error
		want   bool
	}{
		{"AFailingResult", shuttleengine.GateResult{}, nil, true},
		{"APassingResult", shuttleengine.GateResult{Passed: true}, nil, false},
		{"APendingResult", shuttleengine.GateResult{Pending: true}, nil, false},
		{"ATerminalResult", shuttleengine.GateResult{Terminal: true}, nil, false},
		{"ACallError", shuttleengine.GateResult{}, errors.New("runner refused"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var failed atomic.Bool
			gate := recordGuardsFailure(func() (shuttleengine.GateResult, error) { return tt.result, tt.err }, &failed)

			result, err := gate()

			if !reflect.DeepEqual(result, tt.result) || err != tt.err {
				t.Errorf("recorded gate() = %+v, %v; want the gate's own %+v, %v", result, err, tt.result, tt.err)
			}
			if got := failed.Load(); got != tt.want {
				t.Errorf("failed after %+v, %v = %v; want %v", tt.result, tt.err, got, tt.want)
			}
		})
	}
}

func TestImplementerEntry_RefusesAnUnusableSetting(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		cfg     Config
		setting func(module, key string) (any, error)
		want    string
	}{
		{"AbsentKey", Config{}, fakeSetting(nil), `way forward: set implementer_setting to the module.key setting naming the implementer, such as "arras.implementer"`},
		{"EmptyKey", Config{implementerSettingKey: ""}, fakeSetting(nil), `config key "implementer_setting" is empty; way forward: set implementer_setting to the module.key setting`},
		{"NonStringKey", Config{implementerSettingKey: 3}, fakeSetting(nil), `holds 3, want a module.key string; way forward: set implementer_setting to a module.key string such as "arras.implementer"`},
		{"UnknownImplementer", Config{implementerSettingKey: "arras.implementer"}, fakeSetting(map[string]any{"arras.implementer": "other"}), `holds "other", want one of weaver, webster; way forward: run "lym config arras --set implementer=<implementer>" with one of weaver, webster`},
		{"EmptyImplementer", Config{implementerSettingKey: "arras.implementer"}, fakeSetting(map[string]any{"arras.implementer": ""}), `holds "", want one of weaver, webster; way forward`},
		{"NonStringImplementer", Config{implementerSettingKey: "arras.implementer"}, fakeSetting(map[string]any{"arras.implementer": 3}), `holds 3, want one of weaver, webster; way forward`},
		{"NullImplementer", Config{implementerSettingKey: "arras.implementer"}, fakeSetting(map[string]any{"arras.implementer": nil}), `holds <nil>, want one of weaver, webster; way forward`},
		{"LookupError", Config{implementerSettingKey: "arras.implementer"}, func(string, string) (any, error) { return nil, errors.New("loom.yaml unreadable") }, `setting "arras.implementer": loom.yaml unreadable`},
		{"NilLookup", Config{implementerSettingKey: "arras.implementer"}, nil, "way forward: fill Env.Setting in the caller that builds this recipe"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := newTestEnv(t)
			env.Setting = tt.setting
			producer, err := implementerEntry(RowIdentity{Name: "Webster"}, tt.cfg, env)
			assertErrContains(t, err, tt.want)
			if producer != nil {
				t.Errorf("implementerEntry() producer = %v; want nil", producer)
			}
		})
	}
}
