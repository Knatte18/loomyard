// entries_aheadcheck_test.go covers how aheadCheckEntry validates its setting keys when built.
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
		"arras.plan_ahead.check_model":       "",
		"arras.plan.reviewer_model":          []any{"opus[medium]", "sonnet[high]"},
		"arras.plan_ahead.snapshot_wait_min": 60,
	}
}

// aheadCheckTestConfig is the AheadCheck row's Config as the arras recipe writes it.
func aheadCheckTestConfig() Config {
	return Config{
		aheadModelSettingKey:         "arras.plan_ahead.check_model",
		aheadFallbackModelSettingKey: "arras.plan.reviewer_model",
		aheadWaitSettingKey:          "arras.plan_ahead.snapshot_wait_min",
	}
}

// TestAheadCheckEntry covers the refusal of a Config naming no snapshot wait setting.
func TestAheadCheckEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cfg := aheadCheckTestConfig()
	delete(cfg, aheadWaitSettingKey)
	_, err := aheadCheckEntry(RowIdentity{Name: "Ahead-Check"}, cfg, aheadCheckTestEnv(t))
	assertErrContains(t, err, "way forward: set snapshot_wait_setting")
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
		{name: "a set check model", settings: map[string]any{"arras.plan_ahead.check_model": "haiku[low]"}, want: "haiku[low]", wantKey: "plan_ahead.check_model"},
		{name: "an empty check model takes the first reviewer model", want: "opus[medium]", wantKey: "plan.reviewer_model"},
		{name: "an empty check model takes a one-model reviewer setting", settings: map[string]any{"arras.plan.reviewer_model": "sonnet[high]"}, want: "sonnet[high]", wantKey: "plan.reviewer_model"},
		{name: "both empty", settings: map[string]any{"arras.plan.reviewer_model": ""}, wantErr: []string{"arras.plan_ahead.check_model is empty and arras.plan.reviewer_model holds no model-spec", "way forward"}},
		{name: "a check model of another shape", settings: map[string]any{"arras.plan_ahead.check_model": 3}, wantErr: []string{"arras.plan_ahead.check_model holds a int", "or \"\" to take arras.plan.reviewer_model"}},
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
		{name: "zero", value: 0, wantErr: []string{"arras.plan_ahead.snapshot_wait_min holds 0, below 1", `way forward: run "lym config arras --set plan_ahead.snapshot_wait_min=<minutes>"`}},
		{name: "not a number", value: "soon", wantErr: []string{"arras.plan_ahead.snapshot_wait_min holds soon, want a whole number of minutes", "way forward"}},
	} {
		t.Run("snapshot wait "+tt.name, func(t *testing.T) {
			t.Parallel()
			env := aheadCheckTestEnv(t)
			settings := aheadCheckTestSettings()
			settings["arras.plan_ahead.snapshot_wait_min"] = tt.value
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
