// config_test.go verifies that shuttle.yaml's template parses and that its defaults resolve through LoadConfig,
// and that environment overrides and the template fallback take effect.

package shuttleengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// seedLymConfig creates <tmpDir>/_lym/config/<module>.yaml with content.
// It writes the minimal on-disk shape that LoadConfig reads, with no git repository required.
func seedLymConfig(t *testing.T, tmpDir, module, content string) {
	t.Helper()
	lymDir := filepath.Join(tmpDir, lymdirs.LymDirName)
	if err := os.Mkdir(lymDir, 0o755); err != nil {
		t.Fatalf("mkdir _lym: %v", err)
	}
	configDir := configengine.ConfigDir(tmpDir)
	if err := os.Mkdir(configDir, 0o755); err != nil {
		t.Fatalf("mkdir _lym/config: %v", err)
	}
	configFile := configengine.ConfigFile(tmpDir, module)
	if err := os.WriteFile(configFile, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}
}

// TestLoadConfig_TemplateDefaultsResolve also pins that shuttle.yaml carries no Claude key.
//
//testtiming:keep pins every shipped template default, which the BackgroundShellWaitMin table does not assert
func TestLoadConfig_TemplateDefaultsResolve(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tmpDir := t.TempDir()
	// Seed the config file with the template itself.
	// It is the file "lym config reconcile" would produce, so LoadConfig must accept it verbatim,
	// and every default must resolve.
	seedLymConfig(t, tmpDir, "shuttle", shuttleengine.ConfigTemplate())

	cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: tmpDir}, "shuttle")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.RunDir != "" {
		t.Errorf("RunDir = %q, want empty default", cfg.RunDir)
	}
	if cfg.PollIntervalMS != 1000 {
		t.Errorf("PollIntervalMS = %d, want 1000", cfg.PollIntervalMS)
	}
	if cfg.LivenessEveryNPolls != 10 {
		t.Errorf("LivenessEveryNPolls = %d, want 10", cfg.LivenessEveryNPolls)
	}
	if cfg.RunTimeoutMin != 30 {
		t.Errorf("RunTimeoutMin = %d, want 30", cfg.RunTimeoutMin)
	}
	if cfg.StartupTimeoutS != 90 {
		t.Errorf("StartupTimeoutS = %d, want 90", cfg.StartupTimeoutS)
	}
	if cfg.BackgroundShellWaitMin != 10 {
		t.Errorf("BackgroundShellWaitMin = %d, want 10", cfg.BackgroundShellWaitMin)
	}
	if cfg.SubmitRedrawSettleMS != 300 {
		t.Errorf("SubmitRedrawSettleMS = %d, want 300", cfg.SubmitRedrawSettleMS)
	}
	if cfg.SubmitSettleMS != 300 {
		t.Errorf("SubmitSettleMS = %d, want 300", cfg.SubmitSettleMS)
	}
	if cfg.SendReadyTimeoutS != 60 {
		t.Errorf("SendReadyTimeoutS = %d, want 60", cfg.SendReadyTimeoutS)
	}
	if cfg.SubmitConfirmTimeoutS != 30 {
		t.Errorf("SubmitConfirmTimeoutS = %d, want 30", cfg.SubmitConfirmTimeoutS)
	}
	if cfg.KeepWarmMaxReruns != 10 {
		t.Errorf("KeepWarmMaxReruns = %d, want 10", cfg.KeepWarmMaxReruns)
	}
	if cfg.Engine != "claude" {
		t.Errorf("Engine = %q, want claude", cfg.Engine)
	}
	if !cfg.DenyPython {
		t.Error("DenyPython = false, want true")
	}
	if cfg.Tenting != shuttleengine.TentingSwitchOff {
		t.Errorf("Tenting = %q, want %q", cfg.Tenting, shuttleengine.TentingSwitchOff)
	}
	for _, line := range strings.Split(shuttleengine.ConfigTemplate(), "\n") {
		if strings.HasPrefix(line, "claude") {
			t.Errorf("template holds a top-level key starting with claude: %q", line)
		}
	}

	t.Run("RepoDefaultResolvesBeneathSparseWorktreeFile", func(t *testing.T) {
		board, anchor := t.TempDir(), t.TempDir()
		seedLymConfig(t, board, "shuttle", strings.Replace(shuttleengine.ConfigTemplate(), "run_timeout_min: 30", "run_timeout_min: 45", 1))
		seedLymConfig(t, anchor, "shuttle", "startup_timeout_s: 120\n")

		records := t.TempDir()
		cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: anchor, Board: board, Records: records}, "shuttle")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.RecordsDir != records {
			t.Errorf("RecordsDir = %q, want %q (the records checkout of the dirs)", cfg.RecordsDir, records)
		}
		if cfg.RunTimeoutMin != 45 {
			t.Errorf("RunTimeoutMin = %d, want 45 (repo default)", cfg.RunTimeoutMin)
		}
		if cfg.StartupTimeoutS != 120 {
			t.Errorf("StartupTimeoutS = %d, want 120 (worktree file)", cfg.StartupTimeoutS)
		}
	})

	t.Run("LocalGuardKeyIsRefused", func(t *testing.T) {
		anchor := t.TempDir()
		localFile := configengine.LocalFile(anchor, "shuttle")
		if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
			t.Fatalf("mkdir local dir: %v", err)
		}
		if err := os.WriteFile(localFile, []byte("deny_python: false\n"), 0o644); err != nil {
			t.Fatalf("write local file: %v", err)
		}

		_, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: anchor}, "shuttle")
		if !errors.Is(err, configengine.ErrInvalid) {
			t.Fatalf("err = %v, want ErrInvalid", err)
		}
		if !strings.Contains(err.Error(), localFile) || !strings.Contains(err.Error(), `"shuttle.deny_python"`) {
			t.Errorf("err = %q, want it to name %s and key shuttle.deny_python", err, localFile)
		}
	})
}

// TestLoadConfig_KeepWarmMaxReruns pins that a local layer sets the break-even.
// It also pins that 0 turns the long wait off, and that a negative value is refused with its way forward.
func TestLoadConfig_KeepWarmMaxReruns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		value   string
		want    int
		wantErr bool
	}{
		{name: "Zero", value: "0", want: 0},
		{name: "Three", value: "3", want: 3},
		{name: "Negative", value: "-1", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			anchor := t.TempDir()
			localFile := configengine.LocalFile(anchor, "shuttle")
			if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
				t.Fatalf("mkdir local dir: %v", err)
			}
			if err := os.WriteFile(localFile, []byte("keep_warm_max_reruns: "+tt.value+"\n"), 0o644); err != nil {
				t.Fatalf("write local file: %v", err)
			}

			cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: anchor}, "shuttle")
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "keep_warm_max_reruns") || !strings.Contains(err.Error(), "lym config shuttle") {
					t.Fatalf("LoadConfig err = %v, want it to name keep_warm_max_reruns and lym config shuttle", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			if cfg.KeepWarmMaxReruns != tt.want {
				t.Errorf("KeepWarmMaxReruns = %d, want %d", cfg.KeepWarmMaxReruns, tt.want)
			}
		})
	}
}

// TestLoadConfig_EditLoop pins the template's edit-loop count and window.
// It pins that a count of 0 turns the watch off whatever the window.
// It also pins that a negative count is refused with its way forward.
// So is a non-positive window while the count is above 0.
func TestLoadConfig_EditLoop(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// local is the local layer's content; empty writes no local layer.
		local       string
		wantEdits   int
		wantWindowS int
		// wantErr is the key the refusal names; empty wants no refusal.
		wantErr string
	}{
		{name: "TemplateValues", wantEdits: 3, wantWindowS: 300},
		{name: "ZeroCountTurnsTheWatchOffWhateverTheWindow", local: "edit_loop_edits: 0\nedit_loop_window_s: 0\n"},
		{name: "NegativeCountIsRefused", local: "edit_loop_edits: -1\n", wantErr: "edit_loop_edits"},
		{name: "NonPositiveWindowWhileOnIsRefused", local: "edit_loop_window_s: 0\n", wantErr: "edit_loop_window_s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			anchor := t.TempDir()
			if tt.local != "" {
				localFile := configengine.LocalFile(anchor, "shuttle")
				if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
					t.Fatalf("mkdir local dir: %v", err)
				}
				if err := os.WriteFile(localFile, []byte(tt.local), 0o644); err != nil {
					t.Fatalf("write local file: %v", err)
				}
			}

			cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: anchor}, "shuttle")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), "lym config shuttle") {
					t.Fatalf("LoadConfig err = %v, want it to name %s and lym config shuttle", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			if cfg.EditLoopEdits != tt.wantEdits || cfg.EditLoopWindowS != tt.wantWindowS {
				t.Errorf("EditLoopEdits, EditLoopWindowS = %d, %d, want %d, %d", cfg.EditLoopEdits, cfg.EditLoopWindowS, tt.wantEdits, tt.wantWindowS)
			}
		})
	}
}

// TestLoadConfig_AgentsYAML pins that LoadConfig fills Config.Agents from the hub's agents.yaml.
// It also pins that an unusable agents.yaml fails the call.
func TestLoadConfig_AgentsYAML(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		agents  string
		wantErr bool
		// wantDarn is the skill list Agents must give the darn role; nil only requires that it gives one.
		wantDarn []string
	}{
		{name: "absent file resolves the template", agents: ""},
		{name: "hub file overrides a role", agents: "skills:\n  darn: [scribe:x]\n", wantDarn: []string{"scribe:x"}},
		{name: "unusable file fails the load", agents: "efforts:\n  haiku: low\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			board := t.TempDir()
			if tt.agents != "" {
				seedLymConfig(t, board, agentconfig.ModuleName, tt.agents)
			}
			cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: t.TempDir(), Board: board}, "shuttle")
			if tt.wantErr {
				if !errors.Is(err, agentconfig.ErrUnusable) {
					t.Fatalf("LoadConfig err = %v, want one wrapping agentconfig.ErrUnusable", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			got, err := cfg.Agents.Skills(agentconfig.RoleDarn, nil)
			if err != nil {
				t.Fatalf("Agents.Skills(%q) error = %v", agentconfig.RoleDarn, err)
			}
			if tt.wantDarn != nil && !slices.Equal(got, tt.wantDarn) {
				t.Errorf("Agents.Skills(%q) = %v, want %v", agentconfig.RoleDarn, got, tt.wantDarn)
			}
		})
	}
}

// TestLoadConfig_RetiredClaudeKeys pins the local layer's handling of a retired Claude key.
// The key is refused there when its category guards it, and admitted otherwise.
func TestLoadConfig_RetiredClaudeKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		localBody string
		wantErr   string
	}{
		{name: "retired TTL roles map in the local layer loads", localBody: "claude_prompt_cache_ttl_roles:\n  a: 1h\n  b: 5m\n"},
		{name: "retired TTL map in the local layer loads", localBody: "claude_prompt_cache_ttl: {a: 1}\n"},
		{name: "retired executable key in the local layer is refused", localBody: "claude: /opt/claude\n", wantErr: `"shuttle.claude"`},
		{name: "retired guard key in the local layer is refused", localBody: "claude_deny_agent_tool: false\n", wantErr: `"shuttle.claude_deny_agent_tool"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			anchor := t.TempDir()
			localFile := configengine.LocalFile(anchor, "shuttle")
			if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
				t.Fatalf("mkdir local dir: %v", err)
			}
			if err := os.WriteFile(localFile, []byte(tt.localBody), 0o644); err != nil {
				t.Fatalf("write local file: %v", err)
			}
			dirs := configengine.Dirs{Anchor: anchor}

			_, err := shuttleengine.LoadConfig(dirs, "shuttle")
			if tt.wantErr != "" {
				if !errors.Is(err, configengine.ErrInvalid) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("LoadConfig err = %v, want ErrInvalid naming %s", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
		})
	}
}

// TestLoadConfig_TentingOnlyFromTheHubDefault pins that only the hub's default layer sets shuttle.tenting:
// a hub worktree's tracked file or local file that sets it fails the load, naming the key and the default-layer set.
func TestLoadConfig_TentingOnlyFromTheHubDefault(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                      string
		defaultBody, worktreeBody string
		localBody                 string
		wantTenting               shuttleengine.TentingSwitch
		// wantErr is set for a layer the key is refused in; wantErrText holds the texts of any other refusal.
		wantErr     bool
		wantErrText []string
	}{
		{name: "the default layer turns it on", defaultBody: "tenting: true\n", worktreeBody: "# none\n", wantTenting: shuttleengine.TentingSwitchOn},
		{name: "the default layer sets the shim alone", defaultBody: "tenting: shim\n", worktreeBody: "# none\n", wantTenting: shuttleengine.TentingSwitchShim},
		{name: "another spelling of true turns it on", defaultBody: "tenting: on\n", worktreeBody: "# none\n", wantTenting: shuttleengine.TentingSwitchOn},
		{
			name:         "a value other than a boolean or shim is refused",
			defaultBody:  "tenting: tent\n",
			worktreeBody: "# none\n",
			wantErrText:  []string{`shuttle.tenting must be true, false or shim, got "tent"`, "--set tenting=<value>"},
		},
		{name: "a worktree file turning it off is refused", defaultBody: "tenting: true\n", worktreeBody: "tenting: false\n", wantErr: true},
		{name: "a local file turning it on is refused", defaultBody: "# none\n", worktreeBody: "# none\n", localBody: "tenting: true\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			board, anchor := t.TempDir(), t.TempDir()
			seedLymConfig(t, board, "shuttle", tt.defaultBody)
			seedLymConfig(t, anchor, "shuttle", tt.worktreeBody)
			if tt.localBody != "" {
				localFile := configengine.LocalFile(anchor, "shuttle")
				if err := os.MkdirAll(filepath.Dir(localFile), 0o755); err != nil {
					t.Fatalf("mkdir local dir: %v", err)
				}
				if err := os.WriteFile(localFile, []byte(tt.localBody), 0o644); err != nil {
					t.Fatalf("write local file: %v", err)
				}
			}

			cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "shuttle")
			if tt.wantErr {
				for _, want := range []string{`"shuttle.tenting"`, `"lym config shuttle --layer default --set tenting=<value>"`} {
					if !errors.Is(err, configengine.ErrInvalid) || !strings.Contains(err.Error(), want) {
						t.Errorf("LoadConfig err = %v; want ErrInvalid holding %s", err, want)
					}
				}
				return
			}
			if len(tt.wantErrText) > 0 {
				for _, want := range tt.wantErrText {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("LoadConfig err = %v; want it to hold %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			if cfg.Tenting != tt.wantTenting {
				t.Errorf("LoadConfig Tenting = %q; want %q", cfg.Tenting, tt.wantTenting)
			}
		})
	}
}

func TestLoadConfig_EngineKey(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const templateLine = "engine: claude"
	tests := []struct {
		name       string
		engineLine string
		want       string
		wantErr    string
	}{
		{name: "override loads", engineLine: "engine: other", want: "other"},
		{name: "absent key resolves the template engine", engineLine: "", want: "claude"},
		{name: "empty value refused", engineLine: `engine: ""`, wantErr: "engine"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tmpDir := t.TempDir()
			// The template line carries a trailing comment, so the row replaces the whole line.
			var seeded []string
			for _, line := range strings.Split(shuttleengine.ConfigTemplate(), "\n") {
				if !strings.HasPrefix(line, templateLine) {
					seeded = append(seeded, line)
					continue
				}
				if tt.engineLine != "" {
					seeded = append(seeded, tt.engineLine)
				}
			}
			seedLymConfig(t, tmpDir, "shuttle", strings.Join(seeded, "\n"))

			cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: tmpDir}, "shuttle")
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("LoadConfig accepted %q", tt.engineLine)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error %q does not name the %s key", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.Engine != tt.want {
				t.Errorf("Engine = %q, want %q", cfg.Engine, tt.want)
			}
		})
	}
}

func TestLoadConfig_BackgroundShellWaitMin(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		value   string
		want    int
		wantErr bool
	}{
		{name: "positive override loads", value: "25", want: 25},
		{name: "zero refused", value: "0", wantErr: true},
		{name: "negative refused", value: "-5", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			seeded := strings.Replace(shuttleengine.ConfigTemplate(), "background_shell_wait_min: 10", "background_shell_wait_min: "+tt.value, 1)
			seedLymConfig(t, tmpDir, "shuttle", seeded)

			cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: tmpDir}, "shuttle")
			if tt.wantErr {
				if err == nil {
					t.Fatalf("LoadConfig accepted background_shell_wait_min: %s", tt.value)
				}
				if !strings.Contains(err.Error(), "background_shell_wait_min") || !strings.Contains(err.Error(), tt.value) {
					t.Errorf("error %q does not name the key and value %s", err, tt.value)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.BackgroundShellWaitMin != tt.want {
				t.Errorf("BackgroundShellWaitMin = %d, want %d", cfg.BackgroundShellWaitMin, tt.want)
			}
		})
	}
}

func TestLoadConfig_SubmitSettleKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		key     string
		def     string
		value   string
		want    int
		wantErr bool
		got     func(shuttleengine.Config) int
	}{
		{name: "submit settle positive override loads", key: "submit_settle_ms", value: "150", want: 150, got: func(c shuttleengine.Config) int { return c.SubmitSettleMS }},
		{name: "submit settle zero loads", key: "submit_settle_ms", value: "0", want: 0, got: func(c shuttleengine.Config) int { return c.SubmitSettleMS }},
		{name: "submit settle negative refused", key: "submit_settle_ms", value: "-1", wantErr: true},
		{name: "redraw settle positive override loads", key: "submit_redraw_settle_ms", value: "150", want: 150, got: func(c shuttleengine.Config) int { return c.SubmitRedrawSettleMS }},
		{name: "redraw settle zero loads", key: "submit_redraw_settle_ms", value: "0", want: 0, got: func(c shuttleengine.Config) int { return c.SubmitRedrawSettleMS }},
		{name: "redraw settle negative refused", key: "submit_redraw_settle_ms", value: "-1", wantErr: true},
		{name: "send ready timeout positive override loads", key: "send_ready_timeout_s", def: "60", value: "5", want: 5, got: func(c shuttleengine.Config) int { return c.SendReadyTimeoutS }},
		{name: "send ready timeout zero refused", key: "send_ready_timeout_s", def: "60", value: "0", wantErr: true},
		{name: "send ready timeout negative refused", key: "send_ready_timeout_s", def: "60", value: "-1", wantErr: true},
		{name: "submit confirm timeout positive override loads", key: "submit_confirm_timeout_s", def: "30", value: "5", want: 5, got: func(c shuttleengine.Config) int { return c.SubmitConfirmTimeoutS }},
		{name: "submit confirm timeout zero refused", key: "submit_confirm_timeout_s", def: "30", value: "0", wantErr: true},
		{name: "submit confirm timeout negative refused", key: "submit_confirm_timeout_s", def: "30", value: "-1", wantErr: true},
		{name: "start retries template default loads", key: "start_retries", def: "1", value: "1", want: 1, got: func(c shuttleengine.Config) int { return c.StartRetries }},
		{name: "start retries zero loads", key: "start_retries", def: "1", value: "0", want: 0, got: func(c shuttleengine.Config) int { return c.StartRetries }},
		{name: "start retries negative refused", key: "start_retries", def: "1", value: "-1", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			def := tt.def
			if def == "" {
				def = "300"
			}
			tmpDir := t.TempDir()
			seeded := strings.Replace(shuttleengine.ConfigTemplate(), tt.key+": "+def, tt.key+": "+tt.value, 1)
			seedLymConfig(t, tmpDir, "shuttle", seeded)

			cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: tmpDir}, "shuttle")
			if tt.wantErr {
				if err == nil {
					t.Fatalf("LoadConfig accepted %s: %s", tt.key, tt.value)
				}
				if !strings.Contains(err.Error(), tt.key) || !strings.Contains(err.Error(), tt.value) {
					t.Errorf("error %q does not name the key and value %s", err, tt.value)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := tt.got(cfg); got != tt.want {
				t.Errorf("%s = %d, want %d", tt.key, got, tt.want)
			}
		})
	}
}

func TestLoadConfig_ModuleArgIsThreadedThrough(t *testing.T) {
	tiergate.Require(t, 0)
	tmpDir := t.TempDir()
	// Seed under a module name other than "shuttle", with a config whose
	// shuttle.poll_interval_ms differs from the template default.
	// A hardcoded module name would be caught either way:
	// this module reads back its seeded value, and the never-seeded "shuttle" module reads back the template default.
	seeded := strings.Replace(shuttleengine.ConfigTemplate(), "poll_interval_ms: 1000", "poll_interval_ms: 1500", 1)
	seedLymConfig(t, tmpDir, "othershuttle", seeded)

	logs := logcapture.Capture(t)
	cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: tmpDir}, "othershuttle")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.PollIntervalMS != 1500 {
		t.Errorf("PollIntervalMS = %d, want 1500 (seeded value)", cfg.PollIntervalMS)
	}
	if strings.Contains(logs.String(), "poll_interval_ms") {
		t.Errorf("a poll interval at or above the floor warned: %q", logs.String())
	}

	// A module seeded below the floor loads, logging the one warning that names the key and the floor.
	below := strings.Replace(shuttleengine.ConfigTemplate(), "poll_interval_ms: 1000", "poll_interval_ms: 250", 1)
	if err := os.WriteFile(configengine.ConfigFile(tmpDir, "belowshuttle"), []byte(below), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	logs.Reset()
	if _, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: tmpDir}, "belowshuttle"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.Count(logs.String(), "level=WARN"); got != 1 || !strings.Contains(logs.String(), "key=poll_interval_ms") || !strings.Contains(logs.String(), "floor_ms=1000") {
		t.Errorf("below-floor load logged %q, want one warning naming poll_interval_ms and the floor", logs.String())
	}

	// The never-seeded "shuttle" module must fall back to the template
	// default, not the "othershuttle" module's seeded value.
	defaultCfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: tmpDir}, "shuttle")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if defaultCfg.PollIntervalMS != 1000 {
		t.Errorf("PollIntervalMS = %d, want 1000 (template default)", defaultCfg.PollIntervalMS)
	}
}

// TestConfig_StartAllowance verifies the start allowance, which covers shuttle.startup_timeout_s for every launch.
// The first launch and each retry count, and the retry delay is added once per retry.
func TestConfig_StartAllowance(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// retryDelay is the wait the engine takes between two launch attempts.
	const retryDelay = 5 * time.Second
	tests := []struct {
		name     string
		retries  int
		startupS int
		want     time.Duration
	}{
		{name: "no retries is one launch", retries: 0, startupS: 90, want: 90 * time.Second},
		{name: "one retry adds a launch and a delay", retries: 1, startupS: 90, want: 2*90*time.Second + retryDelay},
		{name: "three retries add three launches and three delays", retries: 3, startupS: 60, want: 4*60*time.Second + 3*retryDelay},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := shuttleengine.Config{StartRetries: tt.retries, StartupTimeoutS: tt.startupS}
			if got := cfg.StartAllowance(); got != tt.want {
				t.Errorf("Config{StartRetries: %d, StartupTimeoutS: %d}.StartAllowance() = %s; want %s", tt.retries, tt.startupS, got, tt.want)
			}
		})
	}
}

func TestLoadConfig_UninitializedFallsBackToTemplate(t *testing.T) {
	tiergate.Require(t, 0)
	tmpDir := t.TempDir()
	// Leave _lym/ uncreated, so LoadConfig degrades to the embedded template.

	cfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: tmpDir}, "shuttle")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if cfg.PollIntervalMS != 1000 {
		t.Errorf("PollIntervalMS = %d, want 1000", cfg.PollIntervalMS)
	}
	if cfg.LivenessEveryNPolls != 10 {
		t.Errorf("LivenessEveryNPolls = %d, want 10", cfg.LivenessEveryNPolls)
	}
	if cfg.RunTimeoutMin != 30 {
		t.Errorf("RunTimeoutMin = %d, want 30", cfg.RunTimeoutMin)
	}
	if cfg.StartupTimeoutS != 90 {
		t.Errorf("StartupTimeoutS = %d, want 90", cfg.StartupTimeoutS)
	}
	if !cfg.DenyPython {
		t.Error("DenyPython = false, want true")
	}
}
