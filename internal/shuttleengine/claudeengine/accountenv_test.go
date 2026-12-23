// accountenv_test.go tests the account a launch resolves.
// It covers the CLAUDE_CONFIG_DIR export or unset, the account record and the status line.

package claudeengine

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// engineWithAccounts returns an engine told worktree, and the hub's board directory.
// The hub is a temp one whose machine-layer claude.yaml is machineDocument.
// The engine's home is a temp directory, so the default and numbered config directories sit under it.
// Its registry is a temp one holding exactly numbers, so no account directory under the home registers itself.
func engineWithAccounts(t testing.TB, machineDocument string, worktree shuttleengine.Worktree, numbers ...int) (*Claude, string) {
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
	engine.stateDir = t.TempDir()
	registerNumbers(t, engine, numbers...)
	return engine, board
}

// configDirAssignment returns the pane shell's rendering of CLAUDE_CONFIG_DIR assigned to dir.
func configDirAssignment(dir string) string {
	return envAssignment(claudeConfigDirEnv, dir)
}

// envAssignment returns the pane shell's rendering of the variable name assigned to value.
func envAssignment(name, value string) string {
	const marker = "|"
	return strings.TrimSuffix(shell.ForGOOS().WithEnv(name, value, marker), marker)
}

// TestPrepare_ExportsTheResolvedAccount pins what a launch does with CLAUDE_CONFIG_DIR for the account its row names.
// It also pins what the launch's two lines, account.json and the status line say of it.
func TestPrepare_ExportsTheResolvedAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		retired = "accounts:\n  - {name: b, config_dir: HOME/b, weight: 1}\naccount_pins:\n  hub: b\n"
		envVars = "vars:\n  CLAUDE_CONFIG_DIR: HOME/elsewhere\n"
	)
	task := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}

	tests := []struct {
		name string
		// machine is the machine-layer claude.yaml; HOME stands for the engine's home directory.
		machine string
		// registered is the registry's numbers.
		registered []int
		// worktree is the told worktree; a nil one makes the engine told no worktree.
		worktree *shuttleengine.Worktree
		// setting is the worktree's beam.account; empty tells the worktree none.
		setting string
		// held is the row the worktree holds before the launch; nil holds none.
		held *accountRow
		// env is the hub's env.yaml; empty writes none.
		env string
		// oneOnDefault makes account 1's directory a symlink to the default directory.
		oneOnDefault bool
		// withoutLogin lists the numbers whose account directory holds no login.
		withoutLogin []int
		// accountPlugins gives account 2's directory a plugins file and a global CLAUDE.md.
		// The engine then has no config directory of its own.
		accountPlugins bool
		// wantDir is the directory both lines export, under HOME; empty means both lines unset the variable.
		wantDir string
		// wantRecord is the account.json the launch writes; HOME stands for the engine's home directory.
		wantRecord launchedAccount
		// wantStatusLine is the account the status line records under.
		wantStatusLine string
		// rowName and role are the launch spec's row name and role.
		rowName, role string
		// wantKind is the kind the status line records; empty means session.
		wantKind string
		// wantErr lists the texts the refusal holds; empty means the launch resolves.
		wantErr []string
	}{
		{
			name: "ARowNamingALetterExportsItsAccountsDirectory", registered: registeredOneTwo, worktree: &task, held: &accountRow{Value: "B", Letter: "B", Account: "2", Pinned: true}, wantDir: "HOME/.claude-account2",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "ARowNameIsTheStatusLineKindAheadOfTheRole", registered: registeredOneTwo, worktree: &task, held: &accountRow{Value: "B", Letter: "B", Account: "2", Pinned: true}, wantDir: "HOME/.claude-account2",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
			rowName: "Darn-Write", role: "darn", wantKind: "Darn-Write",
		},
		{
			name: "ANumberedDirectoryOnTheDefaultDirectoryUnsetsIt", registered: registeredOneTwo, worktree: &task, held: &accountRow{Value: "A", Letter: "A", Account: "1"}, oneOnDefault: true,
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude", Account: "1"}, wantStatusLine: "1",
		},
		{
			name: "TheLegacyDefaultSettingReadsAsAutoAndExportsANumberedAccountEvenWhenTheEnvModuleSetsAnother", registered: registeredOneTwo, worktree: &task, setting: "default", env: envVars,
			wantDir: "HOME/.claude-account1", wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account1", Account: "1"}, wantStatusLine: "1",
		},
		{
			name: "ALetterSettingExportsItsAccountsDirectoryEvenWhenTheEnvModuleSetsAnother", registered: registeredOneTwo, worktree: &task, setting: "B", env: envVars, wantDir: "HOME/.claude-account2",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "AnEngineToldNoWorktreeResolvesAutoOverTheRegistry", registered: registeredOneTwo, wantDir: "HOME/.claude-account1",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account1", Account: "1"}, wantStatusLine: "1",
		},
		{
			name: "AnEngineToldNoWorktreeTakesTheRegisteredAccountThatHoldsALogin", registered: registeredOneTwo, withoutLogin: []int{1}, wantDir: "HOME/.claude-account2",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "AnEngineToldNoWorktreeWithNoLoggedInAccountIsRefusedNamingTheVerbsThatFixIt", registered: registeredOneTwo, withoutLogin: []int{1, 2},
			wantErr: []string{"lym claude account register", "lym claude login"},
		},
		{
			name: "TheRetiredAccountKeysReadAsAbsentSoNoAccountIsRegisteredAndTheLaunchIsRefused", machine: retired, worktree: &task, setting: "default",
			wantErr: []string{"lym claude account register", "lym claude login"},
		},
		{
			name: "TheRetiredAccountKeysBesideTheRegistryLeaveTheRegistry", machine: retired, registered: registeredOneTwo, worktree: &task, setting: "B", wantDir: "HOME/.claude-account2",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "PluginsAndUserSetupComeFromTheExportedAccountsDirectory", registered: registeredOneTwo, worktree: &task, setting: "B", accountPlugins: true,
			wantDir: "HOME/.claude-account2", wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "AMappedLetterExportsTheDirectoryOfItsMappedAccount", machine: "account_numbers:\n  C: 2\n", registered: registeredOneTwo, worktree: &task, setting: "C", wantDir: "HOME/.claude-account2",
			wantRecord: launchedAccount{ConfigDir: "HOME/.claude-account2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "ALetterMappedToAnUnregisteredNumberRefusesNamingTheRegisterVerbAndTheMap", machine: "account_numbers:\n  C: 5\n", registered: registeredOneTwo, worktree: &task, setting: "C",
			wantErr: []string{"lym claude account register 5", "claude.account_numbers"},
		},
		{
			name: "ALetterOnAnUnregisteredNumberRefusesBeforeAnyArtifactNamingTheRegisterVerbAndTheMap", registered: registeredOneTwo, worktree: &task, setting: "C",
			wantErr: []string{"lym claude account register 3", "claude.account_numbers"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accountDir := t.TempDir()
			worktree := shuttleengine.Worktree{}
			if tt.worktree != nil {
				worktree = *tt.worktree
				worktree.AccountDir = accountDir
				if tt.setting != "" {
					worktree.Account = toldAccountSetting(tt.setting)
				}
			}
			engine, board := engineWithAccounts(t, tt.machine, worktree, tt.registered...)
			home := engine.home
			underHome := func(text string) string { return strings.NewReplacer("HOME", home).Replace(text) }
			writeClaudeLayer(t, configengine.MachineFile(board, "claude"), underHome(tt.machine))
			if tt.env != "" {
				writeClaudeLayer(t, configengine.ConfigFile(board, "env"), underHome(tt.env))
			}
			if tt.oneOnDefault {
				writeClaudeLayer(t, filepath.Join(home, claudeConfigDirName, credentialsFileName), "{}")
				if err := os.Symlink(filepath.Join(home, claudeConfigDirName), numberedConfigDir(home, 1)); err != nil {
					t.Fatalf("link account 1 to the default directory: %v", err)
				}
				loginAccounts(t, home, 2)
			} else {
				for _, number := range []int{1, 2} {
					if !containsNumber(tt.withoutLogin, number) {
						loginAccounts(t, home, number)
					}
				}
			}
			if tt.accountPlugins {
				engine.claudeDir = ""
				writeClaudeLayer(t, filepath.Join(numberedConfigDir(home, 2), installedPluginsPath), `{"plugins":{"demo@market":[{"scope":"user"}]}}`)
				writeClaudeLayer(t, filepath.Join(numberedConfigDir(home, 2), instructionFileName), "the account's rules\n")
			}
			if tt.held != nil {
				seedRows(t, accountDir, map[string]accountRow{"t": *tt.held})
			}

			runDir := t.TempDir()
			launch, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName, RowName: tt.rowName, Role: tt.role}, shuttleengine.Config{})
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("Prepare() = nil error; want a refusal holding %q", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("Prepare() error = %v; want it to hold %q", err, want)
					}
				}
				if _, statErr := os.Stat(filepath.Join(runDir, "prompt.md")); !os.IsNotExist(statErr) {
					t.Errorf("prompt.md exists after a refused Prepare (stat err=%v); want no artifacts written", statErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Prepare() error: %v; want nil", err)
			}

			want := shell.ForGOOS().UnsetEnv(claudeConfigDirEnv)
			if tt.wantDir != "" {
				want = configDirAssignment(underHome(tt.wantDir))
			}
			for label, line := range map[string]string{"Launch.Cmd": launch.Cmd, "Launch.ResumeCmd": launch.ResumeCmd} {
				if !strings.Contains(line, want) {
					t.Errorf("%s = %q; want it to hold %q", label, line, want)
				}
				if strings.Contains(line, "CLAUDE_CODE_TMPDIR") {
					t.Errorf("%s = %q; want no CLAUDE_CODE_TMPDIR", label, line)
				}
				if strings.Contains(line, "XDG_STATE_HOME") {
					t.Errorf("%s = %q; want no XDG_STATE_HOME", label, line)
				}
			}
			got, found, err := readLaunchedAccount(runDir)
			wantRecord := launchedAccount{ConfigDir: underHome(tt.wantRecord.ConfigDir), Account: tt.wantRecord.Account}
			if err != nil || !found || got != wantRecord {
				t.Errorf("account.json = %+v, found %v, err %v; want %+v", got, found, err, wantRecord)
			}
			settings, err := os.ReadFile(filepath.Join(runDir, settingsFileName))
			if err != nil {
				t.Fatalf("read settings.json: %v", err)
			}
			var document struct {
				StatusLine *struct {
					Type            string `json:"type"`
					Command         string `json:"command"`
					RefreshInterval int    `json:"refreshInterval"`
				} `json:"statusLine"`
				Hooks map[string]json.RawMessage `json:"hooks"`
			}
			if err := json.Unmarshal(settings, &document); err != nil {
				t.Fatalf("parse settings.json %q: %v", settings, err)
			}
			wantKind := cmp.Or(tt.wantKind, "session")
			wantLym := fmt.Sprintf("'%s' claude statusline '%s' --kind '%s' --model 'default' --launch '%s' --activity '%s'",
				testLymPath, tt.wantStatusLine, wantKind, launch.SessionID, filepath.Join(runDir, shuttleengine.ActivityStampFileName))
			wantCommand := fmt.Sprintf(`touch '%s' 2>/dev/null; if { read -r due && read -r line; } 2>/dev/null <'%s' && [ "$(date +%%s)" -lt "$due" ] 2>/dev/null`+
				`; then while read -r payload; do :; done; printf '%%s\n' "$line"; else exec %s; fi`,
				filepath.Join(runDir, shuttleengine.SessionBeatFileName), filepath.Join(machineDirOf(t, engine), "statusline", launch.SessionID), wantLym)
			if document.StatusLine == nil || document.StatusLine.Type != "command" || document.StatusLine.Command != wantCommand || document.StatusLine.RefreshInterval != 60 {
				t.Errorf("settings.json statusLine = %+v; want a command entry running %q every 60 seconds", document.StatusLine, wantCommand)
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

// TestSetupWayForward pins the step a setup screen's error names:
// the login verb for the account the run launched under, and a placeholder for a run with no record.
func TestSetupWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const lead = "finish Claude's first-run setup and `/login` on the run's account with "
	tests := []struct {
		name string
		// record is the run directory's account.json; nil writes none.
		record *launchedAccount
		want   string
	}{
		{name: "ItNamesTheLoginVerbForTheRunsAccount", record: &launchedAccount{ConfigDir: "/c", Account: "2"},
			want: lead + "`lym claude login 2`"},
		{name: "ARunWithNoRecordNamesAPlaceholderAccount", want: lead + "`lym claude login <account>`"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runDir := t.TempDir()
			if tt.record != nil {
				if err := writeLaunchedAccount(runDir, *tt.record); err != nil {
					t.Fatalf("write account.json: %v", err)
				}
			}
			if got := (&Claude{}).SetupWayForward(runDir); got != tt.want {
				t.Errorf("SetupWayForward() = %q; want %q", got, tt.want)
			}
		})
	}
}
