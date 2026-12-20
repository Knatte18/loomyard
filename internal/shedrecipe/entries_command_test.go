// entries_command_test.go covers the Command entry: its build-time refusals, its defaults and the timeout it hands the producer's runner.

package shedrecipe

import (
	"context"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const commandTestRow = "Open-Window"

// commandTestConfig returns the valid Config of a Command row.
func commandTestConfig(*testing.T, Env) Config {
	return Config{"command": "batten.open_window_command"}
}

// commandTestSettings returns the setting values the helper's lookups answer: a command with no {task_dir} placeholder.
func commandTestSettings() map[string]any {
	return map[string]any{
		"batten.open_window_command": "echo hi",
	}
}

func TestCommandEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const refWayForward = "way forward: set command to a module.key setting reference in the row's config"
	const timeoutWayForward = "way forward: set timeout_s to a positive integer of seconds or remove it"
	refusals := []struct {
		name string
		edit func(Config)
		want []string
	}{
		{"MissingCommand", func(c Config) { delete(c, "command") }, []string{commandTestRow, "command", refWayForward}},
		{"NonStringCommand", func(c Config) { c["command"] = 3 }, []string{commandTestRow, "command", "must be a string", refWayForward}},
		{"ReferenceWithNoDot", func(c Config) { c["command"] = "open_window_command" }, []string{commandTestRow, "command", "way forward:"}},
		{"ZeroTimeout", func(c Config) { c["timeout_s"] = 0 }, []string{commandTestRow, "timeout_s", timeoutWayForward}},
		{"NonIntTimeout", func(c Config) { c["timeout_s"] = "5" }, []string{commandTestRow, "timeout_s", timeoutWayForward}},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := newCommandTestEnv(t)
			cfg := commandTestConfig(t, env)
			tt.edit(cfg)
			_, err := commandEntry(RowIdentity{Name: commandTestRow}, cfg, env)
			for _, want := range tt.want {
				assertErrContains(t, err, want)
			}
		})
	}

	timeouts := []struct {
		name string
		cfg  func(Config)
		want time.Duration
	}{
		{"DefaultsTo30Seconds", func(Config) {}, 30 * time.Second},
		{"HonoursTimeoutS", func(c Config) { c["timeout_s"] = 5 }, 5 * time.Second},
	}
	for _, tt := range timeouts {
		t.Run("Call_"+tt.name, func(t *testing.T) {
			t.Parallel()
			env, gotTimeout := newRecordedCommandTestEnv(t)
			env.ExecutableSetting = fakeSetting(commandTestSettings())
			cfg := commandTestConfig(t, env)
			tt.cfg(cfg)
			producer, err := commandEntry(RowIdentity{Name: commandTestRow}, cfg, env)
			if err != nil {
				t.Fatalf("commandEntry() error = %v; want nil", err)
			}
			if _, _, err := producer.Call(context.Background()); err != nil {
				t.Fatalf("Call() error = %v; want nil", err)
			}
			if *gotTimeout != tt.want {
				t.Errorf("Run timeout = %v; want %v", *gotTimeout, tt.want)
			}
		})
	}
}
