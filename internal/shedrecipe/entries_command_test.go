// entries_command_test.go covers the Command entry:
// its build-time refusals and the timeout it hands the producer's runner.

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

// commandTestSettings returns the setting values of a Command test: a command with no {task_dir} placeholder.
func commandTestSettings() map[string]any {
	return map[string]any{
		"batten.open_window_command": "echo hi",
	}
}

func TestCommandEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const refWayForward = "way forward: set command to a module.key setting reference in the row's config"
	refusals := []struct {
		name string
		edit func(Config)
		want []string
	}{
		{"MissingCommand", func(c Config) { delete(c, "command") }, []string{commandTestRow, "command", refWayForward}},
		{"NonStringCommand", func(c Config) { c["command"] = 3 }, []string{commandTestRow, "command", "must be a string", refWayForward}},
		{"ReferenceWithNoDot", func(c Config) { c["command"] = "open_window_command" }, []string{commandTestRow, "command", "way forward:"}},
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

	t.Run("Call_TimesOutAfter30Seconds", func(t *testing.T) {
		t.Parallel()
		env, gotTimeout := newRecordedCommandTestEnv(t)
		env.ExecutableSetting = fakeSetting(commandTestSettings())
		producer, err := commandEntry(RowIdentity{Name: commandTestRow}, commandTestConfig(t, env), env)
		if err != nil {
			t.Fatalf("commandEntry() error = %v; want nil", err)
		}
		if _, _, err := producer.Call(context.Background()); err != nil {
			t.Fatalf("Call() error = %v; want nil", err)
		}
		if *gotTimeout != 30*time.Second {
			t.Errorf("Run timeout = %v; want %v", *gotTimeout, 30*time.Second)
		}
	})
}
