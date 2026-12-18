// config_test.go pins claude.yaml's load.
// It covers the template on an absent base, the stack of its layers, the local-layer rule on its keys,
// and the retired account keys of the machine layer.

package claudeengine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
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

	// templateConfig is the Config the shipped template resolves to.
	templateConfig := Config{
		Binary:              "",
		DenyAskUserQuestion: true,
		PromptCacheTTL:      "5m",
		PromptCacheTTLRoles: map[string]string{"driver": "5m", "webster": "1h", "orch": "1h"},
		KeepWarmCap:         "250s",
		KeepWarmCapRoles:    map[string]string{},
		AccountLetters:      []string{},
		AccountNumbers:      map[string]int{},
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
			AgentsOff: []string{"claude", "claude-code-guide", "Explore", "Plan", "statusline-setup"},
		},
		Pacing: PacingConfig{
			Enabled: true, FiveHourTarget: 95, OrchReserve: 85, RateSpan: "1h", MinimumActiveTime: "15m", FallbackCap: 2, FallbackFrom: 50, Horizon: "1h",
			Weights: map[string]float64{"weekly_spend": 1, "window_room": 1},
		},
	}

	t.Run("an absent base resolves the template", func(t *testing.T) {
		clearMarker(t)
		cfg, err := LoadConfig(configengine.Dirs{Anchor: t.TempDir()})
		if err != nil {
			t.Fatalf("LoadConfig() = _, %v; want nil error", err)
		}
		if !reflect.DeepEqual(cfg, templateConfig) {
			t.Errorf("LoadConfig() = %+v; want %+v", cfg, templateConfig)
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

	// loadMachineDocument loads claude.yaml over a hub whose machine layer holds machine.
	loadMachineDocument := func(t *testing.T, machine string) (Config, string, error) {
		t.Helper()
		clearMarker(t)
		board, anchor := t.TempDir(), t.TempDir()
		writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), ConfigTemplate())
		writeClaudeLayer(t, configengine.ConfigFile(anchor, "claude"), "")
		writeClaudeLayer(t, configengine.MachineFile(board, "claude"), machine)
		cfg, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
		return cfg, board, err
	}

	// retiredRows hold the retired account keys in the machine file.
	// A load reads them as absent and warns once per process, naming one --unset per key the file holds.
	retiredRows := []struct {
		name        string
		retired     string
		wantCommand string
		wantAbsent  string
		// rewarns makes the row add the pins to the file after its first loads and want a new warning for the changed key set.
		rewarns bool
	}{
		{"the old list and the pins", "accounts:\n  - {name: a, config_dir: /x/a, weight: 1}\naccount_pins:\n  hub: a\n", "lym config claude --layer machine --unset accounts --unset account_pins", "registered_accounts", false},
		{"the old list alone", "accounts:\n  - {name: a, config_dir: /x/a, weight: 1}\n", "lym config claude --layer machine --unset accounts", "account_pins", true},
		{"the per-hub registration with its thresholds", "registered_accounts:\n  1: {windows: {five_hour: 80}}\n", "lym config claude --layer machine --unset registered_accounts", "accounts", false},
	}
	for _, row := range retiredRows {
		t.Run("the retired keys read as absent with a warning: "+row.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			cfg, board, err := loadMachineDocument(t, row.retired)
			machineFile := configengine.MachineFile(board, "claude")
			if err != nil {
				t.Fatalf("LoadConfig() = _, %v; want nil error", err)
			}
			if !reflect.DeepEqual(cfg, templateConfig) {
				t.Errorf("LoadConfig() = %+v; want the template's %+v, the retired keys read as absent", cfg, templateConfig)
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
				writeClaudeLayer(t, machineFile, row.retired+"account_pins:\n  hub: a\n")
				logs.Reset()
				if _, err := LoadConfig(configengine.Dirs{Anchor: t.TempDir(), Board: board}); err != nil {
					t.Fatalf("load after the key set changed = _, %v; want nil error", err)
				}
				if want := "lym config claude --layer machine --unset accounts --unset account_pins"; !strings.Contains(logs.String(), want) {
					t.Errorf("log after the key set changed = %q; want a new warning naming %q", logs.String(), want)
				}
			}
		})
	}

	// The hub names its account letters once, in its default layer; a hub worktree's own file may not set them.
	letterLayers := []struct {
		name string
		// worktreeFile is the worktree's own file; empty sets the list in the hub's default layer instead.
		worktreeFile string
		wantErr      bool
	}{
		{name: "the hub's default layer sets the account letters", wantErr: false},
		{name: "a hub worktree's own file that sets the account letters is refused", worktreeFile: "account_letters: [A, B]\n", wantErr: true},
		{name: "a hub worktree's own file that sets an empty list is refused", worktreeFile: "account_letters: []\n", wantErr: true},
	}
	for _, row := range letterLayers {
		t.Run(row.name, func(t *testing.T) {
			clearMarker(t)
			board, anchor := t.TempDir(), t.TempDir()
			const letters = "account_letters: [A, B]"
			writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), ConfigTemplate())
			writeClaudeLayer(t, configengine.ConfigFile(anchor, "claude"), "")
			if row.worktreeFile != "" {
				writeClaudeLayer(t, configengine.ConfigFile(anchor, "claude"), row.worktreeFile)
			} else {
				writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), strings.Replace(ConfigTemplate(), "account_letters: []", letters, 1))
			}
			cfg, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board})
			if row.wantErr {
				if err == nil || !strings.Contains(err.Error(), "claude.account_letters") || !strings.Contains(err.Error(), configengine.ConfigFile(anchor, "claude")) {
					t.Errorf("LoadConfig() = _, %v; want a refusal naming claude.account_letters and the worktree file", err)
				}
				return
			}
			if want := []string{"A", "B"}; err != nil || !reflect.DeepEqual(cfg.AccountLetters, want) {
				t.Errorf("LoadConfig() account letters = %v, %v; want %v, nil", cfg.AccountLetters, err, want)
			}
		})
	}

	// claude.pacing is a machine key, and a rate span longer than the samples are kept is refused at load.
	pacingRows := []struct {
		name    string
		machine string
		// wantErr lists the texts the refusal holds; empty means the load succeeds with wantSpan.
		wantErr  []string
		wantSpan string
	}{
		{name: "the machine layer sets the rate span", machine: "pacing:\n  rate_span: 2h\n", wantSpan: "2h"},
		{name: "a rate span past the pruning age is refused naming the key and the limit", machine: "pacing:\n  rate_span: 25h\n", wantErr: []string{"claude.pacing.rate_span", "24h0m0s"}},
		{name: "an orch reserve outside 0 to 100 is refused naming the key", machine: "pacing:\n  orch_reserve: 0\n", wantErr: []string{"claude.pacing.orch_reserve", "outside 0 to 100"}},
		{name: "a fallback threshold of NaN is refused naming the key", machine: "pacing:\n  fallback_from: .nan\n", wantErr: []string{"claude.pacing.fallback_from", "outside 0 to 100"}},
	}
	for _, row := range pacingRows {
		t.Run(row.name, func(t *testing.T) {
			cfg, _, err := loadMachineDocument(t, row.machine)
			for _, want := range row.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("LoadConfig() = _, %v; want a refusal holding %q", err, want)
				}
			}
			if len(row.wantErr) == 0 && (err != nil || cfg.Pacing.RateSpan != row.wantSpan) {
				t.Errorf("LoadConfig() rate span = %q, %v; want %q, nil", cfg.Pacing.RateSpan, err, row.wantSpan)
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
