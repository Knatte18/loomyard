// entries_format_test.go covers which rows run the told format step, and that it runs after every other step of a row.

package shedrecipe

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// withFormatStep fills env's format step and merge base reader.
// It returns the type of a producer the step is put behind.
func withFormatStep(env *Env) reflect.Type {
	env.VerifyMergeBase = func() (string, error) { return "base", nil }
	env.FormatStep = func(context.Context, string) ([]string, error) { return nil, nil }
	return reflect.TypeOf(loomshed.WithFormatStepOnDone(nil, "", env.VerifyMergeBase, env.FormatStep, nil))
}

func TestFormatStep_BuildRowsRunItLast(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		build func(t *testing.T) (Env, Constructor, Config)
	}{
		{"Implementer", func(t *testing.T) (Env, Constructor, Config) {
			return newImplementerTestEnv(t), implementerEntry, Config{implementerSettingKey: "arras.implementer"}
		}},
		{"ImplementerWithAGuardPass", func(t *testing.T) (Env, Constructor, Config) {
			env := newImplementerTestEnv(t)
			env.Setting = fakeSetting(map[string]any{"arras.implementer": "webster", "arras.gate_fixer": "opus"})
			env.GuardCommand = func(string) (string, error) { return "lym gate test --wait --gate darn-guards", nil }
			recordGateFixer(&env)
			guards := map[string]any{"name": "guards", "attempts": 1, "fixer": "arras.gate_fixer", "guards": "darn-guards"}
			return env, implementerEntry, Config{implementerSettingKey: "arras.implementer", "gates": []any{guards}}
		}},
		{"DarnWrite", func(t *testing.T) (Env, Constructor, Config) {
			return darnTestEnv(t), darnWriteEntry, gatesCfg("verify", 2)
		}},
		{"SamplerSession", func(t *testing.T) (Env, Constructor, Config) {
			return newTestEnv(t), samplerSessionEntry, Config{}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env, entry, cfg := tt.build(t)
			want := withFormatStep(&env)

			producer, err := entry(RowIdentity{Name: "Row"}, cfg, env)
			if err != nil {
				t.Fatalf("%s entry error = %v; want nil", tt.name, err)
			}
			if got := reflect.TypeOf(producer); got != want {
				t.Errorf("%s entry producer type = %v; want %v as the outermost producer", tt.name, got, want)
			}
		})
	}
}

// TestFormatStep_FixRows drives one call of a fix row whose fixer finished.
func TestFormatStep_FixRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	passed := burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{Passed: true}}
	failed := burlerengine.FixResult{Outcome: shuttleengine.OutcomeDone, Gate: &shuttleengine.GateOutcome{}}
	tests := []struct {
		name      string
		gate      string
		result    burlerengine.FixResult
		wantBases []string
	}{
		{"ACodeFixWhoseGatesPassed_Formats", "verify", passed, []string{"base"}},
		{"ACodeFixWhoseGatesFailed_IsLeftAsTheFixerWroteIt", "verify", failed, nil},
		{"AFixOfNoCode_FormatsNothing", "description", passed, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := newTestEnv(t)
			env.DescriptionPath = filepath.Join(t.TempDir(), "summary.md")
			env.Burler = &shedfake.BurlerHalfRunner{FixResults: []burlerengine.FixResult{tt.result}}
			env.VerifyMergeBase = func() (string, error) { return "base", nil }
			var bases []string
			env.FormatStep = func(_ context.Context, base string) ([]string, error) {
				bases = append(bases, base)
				return nil, nil
			}
			cfg := minimalFixConfig()
			cfg["gates"] = gatesCfg(tt.gate, 2)["gates"]
			producer, err := burlerFixEntry(reviewRow("Fix"), cfg, env)
			if err != nil {
				t.Fatalf("burlerFixEntry() error = %v; want nil", err)
			}
			writeFixRound(t, filepath.Join(env.RunRoot, cfg["run_subdir"].(string)))

			outcome, _, err := producer.Call(context.Background())

			if err != nil || outcome != shedengine.Stuck {
				t.Errorf("Call() = (%q, %v); want the fix row's hand-off %q and no error", outcome, err, shedengine.Stuck)
			}
			if !slices.Equal(bases, tt.wantBases) {
				t.Errorf("format ran over %q; want %q", bases, tt.wantBases)
			}
		})
	}
}
