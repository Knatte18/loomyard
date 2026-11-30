// entries_aheadcheck_test.go covers how aheadCheckEntry validates its Config keys and Env.AheadCheck when built.
// It also covers the model-spec and snapshot wait read from the settings the Config names.

package shedrecipe

import (
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// aheadCheckTestSettings are the setting values the AheadCheck tests answer by default.
func aheadCheckTestSettings() map[string]any {
	return map[string]any{
		"tapestry.plan_ahead.check_model":       "",
		"tapestry.plan.reviewer_model":          []any{"opus[medium]", "sonnet[high]"},
		"tapestry.plan_ahead.snapshot_wait_min": 60,
	}
}

// aheadCheckTestConfig is the AheadCheck row's Config as the jacquard recipe writes it.
func aheadCheckTestConfig() Config {
	return Config{
		aheadModelSettingKey:         "tapestry.plan_ahead.check_model",
		aheadFallbackModelSettingKey: "tapestry.plan.reviewer_model",
		aheadWaitSettingKey:          "tapestry.plan_ahead.snapshot_wait_min",
	}
}

// aheadCheckTestEnv returns a filled Env whose setting lookup answers aheadCheckTestSettings.
func aheadCheckTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.Setting = fakeSetting(aheadCheckTestSettings())
	return env
}

// TestAheadCheckEntry covers the refusal of each relative path, nil seam and Config key that names no setting,
// and the build over a filled Env.
func TestAheadCheckEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name string
		want string
		edit func(*Env, Config)
	}{
		{"RelativeRecordPath", "AheadCheck.RecordPath", func(e *Env, _ Config) { e.AheadCheck.RecordPath = "plan-ahead.json" }},
		{"RelativeRecordLockPath", "AheadCheck.RecordLockPath", func(e *Env, _ Config) { e.AheadCheck.RecordLockPath = "plan-ahead.json.lock" }},
		{"RelativeSnapshotsDir", "AheadCheck.SnapshotsDir", func(e *Env, _ Config) { e.AheadCheck.SnapshotsDir = "ahead" }},
		{"RelativeVerdictPath", "AheadCheck.VerdictPath", func(e *Env, _ Config) { e.AheadCheck.VerdictPath = "ahead-verdict.yaml" }},
		{"EmptyDecisionRecordPath", "DecisionRecordPath", func(e *Env, _ Config) { e.DecisionRecordPath = "" }},
		{"NilDependencies", "AheadCheck.Dependencies", func(e *Env, _ Config) { e.AheadCheck.Dependencies = nil }},
		{"NilSnapshot", "AheadCheck.Snapshot", func(e *Env, _ Config) { e.AheadCheck.Snapshot = nil }},
		{"NilSetAheadOf", "AheadCheck.SetAheadOf", func(e *Env, _ Config) { e.AheadCheck.SetAheadOf = nil }},
		{"NilSeats", "Seats", func(e *Env, _ Config) { e.Seats = nil }},
		{"NoWaitSetting", "way forward: set snapshot_wait_setting", func(_ *Env, c Config) { delete(c, aheadWaitSettingKey) }},
		{"UnknownKey", "extra", func(_ *Env, c Config) { c["extra"] = "x" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env, cfg := aheadCheckTestEnv(t), aheadCheckTestConfig()
			tt.edit(&env, cfg)
			_, err := aheadCheckEntry(RowIdentity{Name: "Ahead-Check"}, cfg, env)
			assertErrContains(t, err, tt.want)
		})
	}

	t.Run("BuildsWithAFilledEnv", func(t *testing.T) {
		t.Parallel()
		producer, err := aheadCheckEntry(RowIdentity{Name: "Ahead-Check"}, aheadCheckTestConfig(), aheadCheckTestEnv(t))
		if err != nil || producer == nil {
			t.Fatalf("aheadCheckEntry() = %v, %v; want a producer and nil", producer, err)
		}
	})
}

// TestAheadCheckSettings covers the model-spec and the snapshot wait the row reads at call time.
// It covers their defaults and every refusal, each naming the setting in full.
func TestAheadCheckSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	row := RowIdentity{Name: "Ahead-Check"}

	for _, tt := range []struct {
		name     string
		settings map[string]any
		want     string
		wantKey  string
		wantErr  []string
	}{
		{name: "a set check model", settings: map[string]any{"tapestry.plan_ahead.check_model": "haiku[low]"}, want: "haiku[low]", wantKey: "plan_ahead.check_model"},
		{name: "an empty check model takes the first reviewer model", want: "opus[medium]", wantKey: "plan.reviewer_model"},
		{name: "an empty check model takes a one-model reviewer setting", settings: map[string]any{"tapestry.plan.reviewer_model": "sonnet[high]"}, want: "sonnet[high]", wantKey: "plan.reviewer_model"},
		{name: "both empty", settings: map[string]any{"tapestry.plan.reviewer_model": ""}, wantErr: []string{"tapestry.plan_ahead.check_model is empty and tapestry.plan.reviewer_model holds no model-spec", "way forward"}},
		{name: "a check model of another shape", settings: map[string]any{"tapestry.plan_ahead.check_model": 3}, wantErr: []string{"tapestry.plan_ahead.check_model holds a int", "or \"\" to take tapestry.plan.reviewer_model"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := aheadCheckTestEnv(t)
			settings := aheadCheckTestSettings()
			for key, value := range tt.settings {
				settings[key] = value
			}
			env.Setting = fakeSetting(settings)
			got, ref, err := aheadCheckModel("AheadCheck", row, aheadCheckTestConfig(), env)
			if len(tt.wantErr) == 0 {
				if err != nil || got != tt.want || ref.Key != tt.wantKey {
					t.Errorf("aheadCheckModel() = %q from %q, %v; want %q from %q", got, ref.Key, err, tt.want, tt.wantKey)
				}
				return
			}
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("aheadCheckModel() error = %v; want it to hold %q", err, want)
				}
			}
		})
	}

	for _, tt := range []struct {
		name    string
		value   any
		want    time.Duration
		wantErr []string
	}{
		{name: "the default", value: 60, want: time.Hour},
		{name: "one minute", value: 1, want: time.Minute},
		{name: "zero", value: 0, wantErr: []string{"tapestry.plan_ahead.snapshot_wait_min holds 0, below 1", `way forward: run "lym config tapestry --set plan_ahead.snapshot_wait_min=<minutes>"`}},
		{name: "not a number", value: "soon", wantErr: []string{"tapestry.plan_ahead.snapshot_wait_min holds soon, want a whole number of minutes", "way forward"}},
	} {
		t.Run("snapshot wait "+tt.name, func(t *testing.T) {
			t.Parallel()
			env := aheadCheckTestEnv(t)
			settings := aheadCheckTestSettings()
			settings["tapestry.plan_ahead.snapshot_wait_min"] = tt.value
			env.Setting = fakeSetting(settings)
			got, err := aheadSnapshotWait("AheadCheck", row, aheadCheckTestConfig(), env)
			if len(tt.wantErr) == 0 {
				if err != nil || got != tt.want {
					t.Errorf("aheadSnapshotWait() = %v, %v; want %v", got, err, tt.want)
				}
				return
			}
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("aheadSnapshotWait() error = %v; want it to hold %q", err, want)
				}
			}
		})
	}
}
