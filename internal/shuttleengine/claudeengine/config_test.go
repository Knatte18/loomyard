// config_test.go pins claude.yaml's load.
// It covers the template on an absent base, the stack of its layers, and the local-layer rule on its keys.

package claudeengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// writeClaudeLayer writes document to path, creating its directory.
func writeClaudeLayer(t testing.TB, path, document string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// TestLoadConfig pins claude.yaml's resolution.
// It covers the template on an absent base and a repo default under a worktree file.
// It also covers the local layer's admitted and refused keys and the binary marker's environment expansion.
// It does not run in parallel: every row clears or sets LYM_SHUTTLE_CLAUDE, which is process-global.
func TestLoadConfig(t *testing.T) {
	tiergate.Require(t, 0)
	clearMarker := func(t *testing.T) {
		t.Helper()
		t.Setenv("LYM_SHUTTLE_CLAUDE", "")
		os.Unsetenv("LYM_SHUTTLE_CLAUDE")
	}

	t.Run("an absent base resolves the template", func(t *testing.T) {
		clearMarker(t)
		cfg, err := LoadConfig(configengine.Dirs{Anchor: t.TempDir()})
		if err != nil {
			t.Fatalf("LoadConfig() = _, %v; want nil error", err)
		}
		want := Config{
			Binary:              "",
			DenyAskUserQuestion: true,
			PromptCacheTTL:      "5m",
			PromptCacheTTLRoles: map[string]string{"driver": "5m", "webster": "1h", "orch": "1h"},
			KeepWarmCap:         "250s",
			KeepWarmCapRoles:    map[string]string{},
			RegisteredAccounts:  map[string]RegisteredAccount{},
			BatchingNudge: BatchingNudgeConfig{
				Enabled:       true,
				LookupChain:   true,
				ReadSlice:     true,
				EditChain:     true,
				ContextTokens: 150000,
				LookupRun:     3,
				EditRun:       2,
				SliceLines:    2000,
				MaxNudges:     5,
			},
			SessionScope: ScopeConfig{
				Enabled: true,
				SkillsOff: []string{
					"anthropic-skills:built-in-browser",
					"anthropic-skills:chrome-browser",
					"anthropic-skills:computer-use",
					"anthropic-skills:deep-research",
					"anthropic-skills:docs",
					"anthropic-skills:docx",
					"anthropic-skills:google-workspace",
					"anthropic-skills:import-memory",
					"anthropic-skills:morning",
					"anthropic-skills:pdf",
					"anthropic-skills:pptx",
					"anthropic-skills:skill-creator",
					"anthropic-skills:xlsx",
				},
			},
		}
		if !reflect.DeepEqual(cfg, want) {
			t.Errorf("LoadConfig() = %+v; want %+v", cfg, want)
		}
	})

	t.Run("the worktree file wins over the repo default", func(t *testing.T) {
		clearMarker(t)
		board, anchor := t.TempDir(), t.TempDir()
		writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), strings.Replace(ConfigTemplate(), "deny_ask_user_question: true", "deny_ask_user_question: false", 1))
		writeClaudeLayer(t, configengine.ConfigFile(anchor, "claude"), "prompt_cache_ttl: 1h\n")
		cfg, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
		if err != nil {
			t.Fatalf("LoadConfig() = _, %v; want nil error", err)
		}
		if cfg.PromptCacheTTL != "1h" || cfg.DenyAskUserQuestion {
			t.Errorf("LoadConfig() = %+v; want prompt_cache_ttl 1h from the worktree file and deny_ask_user_question false from the repo default", cfg)
		}
	})

	t.Run("a local file holds the cache lifetimes", func(t *testing.T) {
		clearMarker(t)
		board, anchor := t.TempDir(), t.TempDir()
		writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), ConfigTemplate())
		writeClaudeLayer(t, configengine.ConfigFile(anchor, "claude"), "")
		writeClaudeLayer(t, configengine.LocalFile(anchor, "claude"), "prompt_cache_ttl: 1h\nprompt_cache_ttl_roles:\n  orch: 1h\n  reed: 5m\n")
		cfg, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
		if err != nil {
			t.Fatalf("LoadConfig() = _, %v; want nil error", err)
		}
		wantRoles := map[string]string{"orch": "1h", "reed": "5m"}
		if cfg.PromptCacheTTL != "1h" || !reflect.DeepEqual(cfg.PromptCacheTTLRoles, wantRoles) {
			t.Errorf("LoadConfig() = %+v; want prompt_cache_ttl 1h and roles %v", cfg, wantRoles)
		}
	})

	for _, key := range []string{"binary: x", "deny_agent_tool: false", "deny_ask_user_question: false"} {
		t.Run("a local "+strings.Split(key, ":")[0]+" is refused", func(t *testing.T) {
			clearMarker(t)
			board, anchor := t.TempDir(), t.TempDir()
			writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), ConfigTemplate())
			writeClaudeLayer(t, configengine.ConfigFile(anchor, "claude"), "")
			writeClaudeLayer(t, configengine.LocalFile(anchor, "claude"), key+"\n")
			_, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
			name := strings.Split(key, ":")[0]
			if err == nil || !strings.Contains(err.Error(), "claude.local.yaml") || !strings.Contains(err.Error(), name) {
				t.Errorf("LoadConfig() = _, %v; want a refusal naming claude.local.yaml and %q", err, name)
			}
		})
	}

	// accountRows load the layer files below.
	// Each refusal row reaches its own branch after every earlier check passes.
	accountRows := []struct {
		name      string
		machine   string
		hub       string
		worktree  string
		wantParts []string
	}{
		{"a number of 0", "registered_accounts:\n  0: {}\n", "", "", []string{"registered_accounts", `"0"`}},
		{"a negative number", "registered_accounts:\n  -1: {}\n", "", "", []string{"registered_accounts", `"-1"`}},
		{"a name", "registered_accounts:\n  work: {}\n", "", "", []string{"registered_accounts", `"work"`}},
		{"a leading zero", "registered_accounts:\n  '02': {}\n", "", "", []string{"registered_accounts", `"02"`}},
		{"an unknown window", "registered_accounts:\n  1: {windows: {hourly: 50}}\n", "", "", []string{"registered_accounts.1", "hourly"}},
		{"a threshold of 0", "registered_accounts:\n  1: {windows: {five_hour: 0}}\n", "", "", []string{"registered_accounts.1", "five_hour"}},
		{"a threshold of 101", "registered_accounts:\n  1: {windows: {seven_day: 101}}\n", "", "", []string{"registered_accounts.1", "seven_day"}},
		{"a registration in the hub file", "", "registered_accounts:\n  1: {}\n", "", []string{"registered_accounts", "claude.yaml", "--layer default"}},
		{"a registration in the worktree file while the machine file holds it too", "registered_accounts:\n  1: {}\n", "", "registered_accounts:\n  1: {}\n", []string{"registered_accounts", "--layer worktree"}},
	}
	loadAccountRow := func(t *testing.T, machine, hub, worktree string) (Config, string, error) {
		t.Helper()
		clearMarker(t)
		board, anchor := t.TempDir(), t.TempDir()
		hubDocument := ConfigTemplate()
		if hub != "" {
			hubDocument = strings.Replace(hubDocument, "registered_accounts: {}", strings.TrimSuffix(hub, "\n"), 1)
		}
		writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), hubDocument)
		writeClaudeLayer(t, configengine.ConfigFile(anchor, "claude"), worktree)
		if machine != "" {
			writeClaudeLayer(t, configengine.MachineFile(board, "claude"), machine)
		}
		cfg, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
		return cfg, board, err
	}

	t.Run("a machine-layer registration loads in ascending number with each directory derived", func(t *testing.T) {
		cfg, _, err := loadAccountRow(t, "registered_accounts:\n  2: {windows: {five_hour: 80}}\n  1: {}\n", "", "")
		if err != nil {
			t.Fatalf("LoadConfig() = _, %v; want nil error", err)
		}
		want := []numberedAccount{
			{number: 1, configDir: filepath.Join("/home/x", ".claude-account1")},
			{number: 2, configDir: filepath.Join("/home/x", ".claude-account2"), windows: map[string]int{"five_hour": 80}},
		}
		if got := registeredAccounts(cfg, "/home/x"); !reflect.DeepEqual(got, want) {
			t.Errorf("registeredAccounts(LoadConfig()) = %+v; want %+v", got, want)
		}
	})

	for _, row := range accountRows {
		t.Run("a refusal for "+row.name, func(t *testing.T) {
			_, _, err := loadAccountRow(t, row.machine, row.hub, row.worktree)
			if err == nil || !errors.Is(err, configengine.ErrInvalid) {
				t.Fatalf("LoadConfig() = _, %v; want an error marked configengine.ErrInvalid", err)
			}
			for _, part := range append(row.wantParts, "lym config claude --layer machine") {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("LoadConfig() error = %q; want it to contain %q", err, part)
				}
			}
		})
	}

	// retiredRows hold the retired account keys in the machine file beside a registration.
	// A load reads them as absent and warns once per process, naming one --unset per key the file holds.
	retiredRows := []struct {
		name        string
		retired     string
		wantCommand string
		wantAbsent  string
		// rewarns makes the row add the pins to the file after its first loads and want a new warning for the changed key set.
		rewarns bool
	}{
		{"the old list and the pins", "accounts:\n  - {name: a, config_dir: /x/a, weight: 1}\naccount_pins:\n  hub: a\n", "lym config claude --layer machine --unset accounts --unset account_pins", "", false},
		{"the old list alone", "accounts:\n  - {name: a, config_dir: /x/a, weight: 1}\n", "lym config claude --layer machine --unset accounts", "account_pins", true},
	}
	for _, row := range retiredRows {
		t.Run("the retired keys read as absent with a warning: "+row.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			cfg, board, err := loadAccountRow(t, row.retired+"registered_accounts:\n  1: {}\n", "", "")
			machineFile := configengine.MachineFile(board, "claude")
			if err != nil {
				t.Fatalf("LoadConfig() = _, %v; want nil error", err)
			}
			if want := map[string]RegisteredAccount{"1": {}}; !reflect.DeepEqual(cfg.RegisteredAccounts, want) {
				t.Errorf("LoadConfig().RegisteredAccounts = %+v; want %+v", cfg.RegisteredAccounts, want)
			}
			warning := logs.String()
			if !strings.Contains(warning, row.wantCommand) || !strings.Contains(warning, machineFile) {
				t.Errorf("log = %q; want a warning naming %q and the file %s", warning, row.wantCommand, machineFile)
			}
			if row.wantAbsent != "" && strings.Contains(warning, "--unset "+row.wantAbsent) {
				t.Errorf("log = %q; want no --unset of %s, which the file does not hold", warning, row.wantAbsent)
			}

			logs.Reset()
			if _, err := LoadConfig(configengine.Dirs{Anchor: t.TempDir(), Board: board}); err != nil {
				t.Fatalf("second LoadConfig() = _, %v; want nil error", err)
			}
			if strings.Contains(logs.String(), row.wantCommand) {
				t.Errorf("second load's log = %q; want the warning given once per process", logs.String())
			}

			if row.rewarns {
				// The same file with one more retired key holds a new key set, which warns again.
				writeClaudeLayer(t, machineFile, row.retired+"account_pins:\n  hub: a\nregistered_accounts:\n  1: {}\n")
				logs.Reset()
				if _, err := LoadConfig(configengine.Dirs{Anchor: t.TempDir(), Board: board}); err != nil {
					t.Fatalf("load after the key set changed = _, %v; want nil error", err)
				}
				if want := "lym config claude --layer machine --unset accounts --unset account_pins"; !strings.Contains(logs.String(), want) {
					t.Errorf("log after the key set changed = %q; want a new warning naming %q", logs.String(), want)
				}
			}

			pairs := []yamlengine.KV{{Key: "registered_accounts.2.windows.five_hour", Value: "90"}}
			if _, err := configengine.Set(configengine.Dirs{Anchor: t.TempDir(), Board: board}, ConfigSpec(), configengine.LayerMachine, pairs); err != nil {
				t.Fatalf("set registered_accounts.2.windows.five_hour beside the retired keys: %v", err)
			}
			cfg, err = LoadConfig(configengine.Dirs{Anchor: t.TempDir(), Board: board})
			if want := (RegisteredAccount{Windows: map[string]int{"five_hour": 90}}); err != nil || !reflect.DeepEqual(cfg.RegisteredAccounts["2"], want) {
				t.Errorf("LoadConfig() after the set = %+v, %v; want account 2 at %+v", cfg.RegisteredAccounts, err, want)
			}

			// The way forward CheckAccountNumber and the template name registers a number with an empty entry.
			register := []yamlengine.KV{{Key: "registered_accounts.3", Value: "{}"}}
			if _, err := configengine.Set(configengine.Dirs{Anchor: t.TempDir(), Board: board}, ConfigSpec(), configengine.LayerMachine, register); err != nil {
				t.Fatalf("set registered_accounts.3={}: %v", err)
			}
			cfg, err = LoadConfig(configengine.Dirs{Anchor: t.TempDir(), Board: board})
			if got, held := cfg.RegisteredAccounts["3"]; err != nil || !held || !reflect.DeepEqual(got, RegisteredAccount{}) {
				t.Errorf("LoadConfig() after registering 3 = %+v, %v; want account 3 held at its zero value", cfg.RegisteredAccounts, err)
			}
		})
	}

	t.Run("the environment marker resolves the binary", func(t *testing.T) {
		t.Setenv("LYM_SHUTTLE_CLAUDE", "/opt/claude/bin/claude")
		cfg, err := LoadConfig(configengine.Dirs{Anchor: t.TempDir()})
		if err != nil {
			t.Fatalf("LoadConfig() = _, %v; want nil error", err)
		}
		if cfg.Binary != "/opt/claude/bin/claude" {
			t.Errorf("LoadConfig().Binary = %q; want the environment value", cfg.Binary)
		}
	})
}
