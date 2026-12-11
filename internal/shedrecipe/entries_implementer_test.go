// entries_implementer_test.go pins the Implementer entry: the engine its setting names builds the row, and every unusable setting refuses with a way forward.

package shedrecipe

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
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
