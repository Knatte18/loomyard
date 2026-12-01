// accountenv_test.go tests the account a launch resolves.
// It covers the CLAUDE_CONFIG_DIR export or unset, the account record and the status line.

package claudeengine

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// engineWithAccounts returns an engine told worktree, and the hub's board directory.
// The hub is a temp one whose machine-layer claude.yaml is machineDocument.
// The engine's home is a temp directory, so the default and numbered config directories sit under it.
func engineWithAccounts(t testing.TB, machineDocument string, worktree shuttleengine.Worktree) (*Claude, string) {
	t.Helper()
	shuttleCfg, err := shuttleengine.LoadConfig(configengine.Dirs{Anchor: t.TempDir()}, "shuttle")
	if err != nil {
		t.Fatalf("load the shipped shuttle template: %v", err)
	}
	board, anchor := t.TempDir(), t.TempDir()
	writeClaudeLayer(t, configengine.ConfigFile(board, "claude"), ConfigTemplate())
	writeClaudeLayer(t, configengine.MachineFile(board, "claude"), machineDocument)
	engine := NewForWorktree(shuttleCfg, configengine.Dirs{Board: board, Anchor: anchor}, worktree)
	engine.claudeDir = t.TempDir()
	engine.home = t.TempDir()
	return engine, board
}

// configDirAssignment returns the pane shell's rendering of CLAUDE_CONFIG_DIR assigned to dir.
func configDirAssignment(dir string) string {
	const marker = "|"
	return strings.TrimSuffix(shell.ForGOOS().WithEnv(claudeConfigDirEnv, dir, marker), marker)
}

// TestPrepare_ExportsTheResolvedAccount pins the account a launch resolves.
// It also pins what the launch's two lines, account.json and the status line say of it.
func TestPrepare_ExportsTheResolvedAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	const (
		two     = "registered_accounts:\n  1: {}\n  2: {}\n"
		retired = "accounts:\n  - {name: b, config_dir: HOME/b, weight: 1}\naccount_pins:\n  hub: b\n"
	)
	task := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}
	entry := func(account string) accountFile {
		return accountFile{Worktrees: map[string]string{"t": account}, Picked: map[string]time.Time{"t": now}}
	}

	tests := []struct {
		name string
		// machine is the machine-layer claude.yaml; HOME stands for the engine's home directory.
		machine string
		// worktree is the told worktree; a nil one makes the engine told no worktree.
		worktree *shuttleengine.Worktree
		file     accountFile
		// env is the hub's env.yaml; empty writes none.
		env string
		// oneOnDefault makes account 1's directory a symlink to the default directory.
		oneOnDefault bool
		// accountPlugins gives account 2's directory a plugins file and a global CLAUDE.md.
		// The engine then has no config directory of its own.
		accountPlugins bool
		// wantDir is the directory both lines export, under HOME; empty means no export.
		wantDir   string
		wantUnset bool
		// wantRecord is the account.json the launch writes; HOME stands for the engine's home directory.
		wantRecord launchedAccount
		// wantStatusLine is the account the status line records under.
		wantStatusLine string
		wantErr        bool
	}{
		{
			name: "AnEntryNamingARegisteredNumberIsExported", machine: two, worktree: &task, file: entry("2"), wantDir: "HOME/.claude-account2",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "ANumberedDirectoryOnTheDefaultDirectoryUnsetsIt", machine: two, worktree: &task, file: entry("1"), oneOnDefault: true, wantUnset: true,
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude", Account: "1"}, wantStatusLine: "1",
		},
		{name: "NoEntryLeavesBothLinesAloneAndShowsDefault", machine: two, worktree: &task, wantRecord: launchedAccount{ConfigDir: "HOME/.claude", Account: "default"}, wantStatusLine: "default"},
		{name: "AHubRegisteringNoNumberShowsDefault", machine: "", worktree: &task, file: entry("2"), wantRecord: launchedAccount{ConfigDir: "HOME/.claude", Account: "default"}, wantStatusLine: "default"},
		{name: "AnEntryNamingAnUnregisteredNumberLaunchesWithNeither", machine: two, worktree: &task, file: entry("3"), wantRecord: launchedAccount{ConfigDir: "HOME/.claude", Account: "default"}, wantStatusLine: "default"},
		{name: "AnEntryNamingAnOldAccountNameLaunchesWithNeither", machine: two, worktree: &task, file: entry("b"), wantRecord: launchedAccount{ConfigDir: "HOME/.claude", Account: "default"}, wantStatusLine: "default"},
		{
			name: "TheRetiredAccountKeysReadAsAbsent", machine: retired, worktree: &task, file: entry("b"),
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude", Account: "default"}, wantStatusLine: "default",
		},
		{
			name: "TheRetiredAccountKeysBesideARegistrationLeaveTheRegistration", machine: retired + two, worktree: &task, file: entry("2"), wantDir: "HOME/.claude-account2",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{name: "AnEngineToldNoWorktreeExportsNothing", machine: two, wantRecord: launchedAccount{ConfigDir: "HOME/.claude", Account: "default"}, wantStatusLine: "default"},
		{
			name: "PluginsAndUserSetupComeFromTheExportedAccountsDirectory", machine: two, worktree: &task, file: entry("2"), accountPlugins: true,
			wantDir: "HOME/.claude-account2", wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "TheRecordNamesTheRegisteredNumberOfTheEnvModulesDirectory", machine: two, worktree: &task, env: "vars:\n  CLAUDE_CONFIG_DIR: HOME/.claude-account2\n",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "AnEnvModuleDirectoryNoAccountNamesShowsDefault", machine: two, worktree: &task, env: "vars:\n  CLAUDE_CONFIG_DIR: HOME/elsewhere\n",
			wantRecord: launchedAccount{ConfigDir: "HOME/elsewhere"}, wantStatusLine: "default",
		},
		{
			name: "AnAccountsExportWinsOverTheEnvModulesDirectory", machine: two, worktree: &task, file: entry("1"), env: "vars:\n  CLAUDE_CONFIG_DIR: HOME/elsewhere\n",
			wantDir: "HOME/.claude-account1", wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account1", Account: "1"}, wantStatusLine: "1",
		},
		{name: "AnInvalidRegistrationRefusesBeforeAnyArtifact", machine: "registered_accounts:\n  0: {}\n", worktree: &task, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accountDir := t.TempDir()
			worktree := shuttleengine.Worktree{}
			if tt.worktree != nil {
				worktree = *tt.worktree
				worktree.AccountDir = accountDir
			}
			engine, board := engineWithAccounts(t, tt.machine, worktree)
			home := engine.home
			underHome := func(text string) string { return strings.ReplaceAll(text, "HOME", home) }
			writeClaudeLayer(t, configengine.MachineFile(board, "claude"), underHome(tt.machine))
			engine.now = func() time.Time { return now }
			if tt.env != "" {
				writeClaudeLayer(t, configengine.ConfigFile(board, "env"), underHome(tt.env))
			}
			if tt.oneOnDefault {
				if err := os.MkdirAll(filepath.Join(home, claudeConfigDirName), 0o755); err != nil {
					t.Fatalf("create the default directory: %v", err)
				}
				if err := os.Symlink(filepath.Join(home, claudeConfigDirName), numberedConfigDir(home, 1)); err != nil {
					t.Fatalf("link account 1 to the default directory: %v", err)
				}
			}
			if tt.accountPlugins {
				engine.claudeDir = ""
				writeClaudeLayer(t, filepath.Join(numberedConfigDir(home, 2), installedPluginsPath), `{"plugins":{"demo@market":[{"scope":"user"}]}}`)
				writeClaudeLayer(t, filepath.Join(numberedConfigDir(home, 2), instructionFileName), "the account's rules\n")
			}
			if err := updateAccountFile(accountDir, func(accountFile) (accountFile, error) { return tt.file, nil }); err != nil {
				t.Fatalf("seed the account file: %v", err)
			}

			runDir := t.TempDir()
			launch, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName}, shuttleengine.Config{})
			if tt.wantErr {
				if err == nil {
					t.Fatal("Prepare() = nil error; want the invalid registration refused")
				}
				if _, statErr := os.Stat(filepath.Join(runDir, "prompt.md")); !os.IsNotExist(statErr) {
					t.Errorf("prompt.md exists after a refused Prepare (stat err=%v); want no artifacts written", statErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Prepare() error: %v; want nil", err)
			}

			sh := shell.ForGOOS()
			for label, line := range map[string]string{"Launch.Cmd": launch.Cmd, "Launch.ResumeCmd": launch.ResumeCmd} {
				switch {
				case tt.wantDir != "":
					if want := configDirAssignment(underHome(tt.wantDir)); !strings.Contains(line, want) {
						t.Errorf("%s = %q; want it to hold %q", label, line, want)
					}
				case tt.wantUnset:
					if want := sh.UnsetEnv(claudeConfigDirEnv); !strings.Contains(line, want) {
						t.Errorf("%s = %q; want it to hold %q", label, line, want)
					}
				default:
					if strings.Contains(line, claudeConfigDirEnv) {
						t.Errorf("%s = %q; want no %s", label, line, claudeConfigDirEnv)
					}
				}
			}
			got, found, err := readLaunchedAccount(runDir)
			want := launchedAccount{ConfigDir: underHome(tt.wantRecord.ConfigDir), Account: tt.wantRecord.Account}
			if err != nil || !found || got != want {
				t.Errorf("account.json = %+v, found %v, err %v; want %+v", got, found, err, want)
			}
			settings, err := os.ReadFile(filepath.Join(runDir, settingsFileName))
			if err != nil {
				t.Fatalf("read settings.json: %v", err)
			}
			var document struct {
				StatusLine *struct {
					Type    string `json:"type"`
					Command string `json:"command"`
				} `json:"statusLine"`
				Hooks map[string]json.RawMessage `json:"hooks"`
			}
			if err := json.Unmarshal(settings, &document); err != nil {
				t.Fatalf("parse settings.json %q: %v", settings, err)
			}
			wantCommand := fmt.Sprintf("'%s' claude statusline '%s'", testLymPath, tt.wantStatusLine)
			if document.StatusLine == nil || document.StatusLine.Type != "command" || document.StatusLine.Command != wantCommand {
				t.Errorf("settings.json statusLine = %+v; want a command entry running %q", document.StatusLine, wantCommand)
			}
			for _, hook := range []string{"PostToolUse", "Stop"} {
				if _, ok := document.Hooks[hook]; !ok {
					t.Errorf("settings.json hooks = %v; want the %s hooks kept beside the status line", slices.Collect(maps.Keys(document.Hooks)), hook)
				}
			}
			if tt.accountPlugins {
				if !strings.Contains(string(settings), "demo@market") {
					t.Errorf("settings.json = %q; want the plugin the exported account's directory installs", settings)
				}
				manifest, err := os.ReadFile(filepath.Join(runDir, shuttleengine.ManifestFileName))
				if wantFile := filepath.Join(numberedConfigDir(home, 2), instructionFileName); err != nil || !strings.Contains(string(manifest), wantFile) {
					t.Errorf("manifest = %q, err %v; want it to list the exported account's %s", manifest, err, wantFile)
				}
			}
		})
	}
}
