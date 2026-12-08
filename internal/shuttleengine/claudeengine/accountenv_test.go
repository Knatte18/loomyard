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
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymtemp"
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
	engine.areaDir = nil
	engine.lymStateHome = ""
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
		// inArea makes the engine run inside a closed area whose directory is AREA, a temp directory.
		// The area's directories claude, claude-1 and claude-2 then hold a login.
		inArea bool
		// noStateBase makes the area's environment name no lym state base, so the lines set no state home.
		noStateBase bool
		// areaWithoutLogin lists the area directories that hold no login.
		areaWithoutLogin []string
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
		{
			name: "InsideAnAreaTheDefaultAccountExportsTheAreasDirectoryEvenWhenTheEnvModuleSetsAnother", registered: registeredOneTwo, worktree: &task, held: &accountRow{Value: "A", Letter: "A", Account: "1"}, oneOnDefault: true, env: envVars, inArea: true,
			wantDir: "AREA/claude", wantRecord: launchedAccount{ConfigDir: "AREA/claude", Account: "1"}, wantStatusLine: "1",
		},
		{
			name: "InsideAnAreaANumberedAccountExportsItsOwnAreaDirectory", registered: registeredOneTwo, worktree: &task, held: &accountRow{Value: "B", Letter: "B", Account: "2", Pinned: true}, inArea: true,
			wantDir: "AREA/claude-2", wantRecord: launchedAccount{ConfigDir: "AREA/claude-2", Account: "2"}, wantStatusLine: "2",
		},
		{
			name: "InsideAnAreaThatNamesNoLymStateBaseTheLinesLeaveTheStateHomeAlone", registered: registeredOneTwo, worktree: &task, held: &accountRow{Value: "B", Letter: "B", Account: "2", Pinned: true}, inArea: true, noStateBase: true,
			wantDir: "AREA/claude-2", wantRecord: launchedAccount{ConfigDir: "AREA/claude-2", Account: "2"}, wantStatusLine: "2",
		},
		{
			// The account's home directory holds a login, which no session inside the area reads.
			name: "InsideAnAreaALetterWhoseAreaDirectoryHoldsNoLoginIsRefusedNamingTheLoginStepInTheArea", registered: registeredOneTwo, worktree: &task, setting: "B", inArea: true, areaWithoutLogin: []string{"claude-2"},
			wantErr: []string{"account B, number 2 on this machine, has no login in", "`lym claude login B` in a shell of the hub's area, which `lym reed attach` opens from a host shell in the worktree"},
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
			areaRoot := t.TempDir()
			if tt.inArea {
				engine.areaDir = func(name string) (string, bool, error) { return filepath.Join(areaRoot, name), true, nil }
				if !tt.noStateBase {
					engine.lymStateHome = t.TempDir()
				}
				for _, name := range []string{"claude", "claude-1", "claude-2"} {
					if !slices.Contains(tt.areaWithoutLogin, name) {
						writeClaudeLayer(t, filepath.Join(areaRoot, name, credentialsFileName), "{}")
					}
				}
			}
			home := engine.home
			underHome := func(text string) string { return strings.NewReplacer("HOME", home, "AREA", areaRoot).Replace(text) }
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
			wants := []string{want}
			if tt.inArea {
				root, err := lymtemp.ProcessRoot()
				if err != nil {
					t.Fatalf("open the temp root: %v", err)
				}
				wants = append(wants, envAssignment("CLAUDE_CODE_TMPDIR", root.Path()))
			}
			setsStateHome := tt.inArea && !tt.noStateBase
			if setsStateHome {
				stateHome := filepath.Join(areaRoot, "claude-state")
				wants = append(wants, envAssignment("XDG_STATE_HOME", stateHome))
				// The shipped grant list must grant write on the very directory the lines name.
				grants, err := areaengine.ParseGrants(nil, "the shipped grant list")
				if err != nil {
					t.Fatalf("load the shipped grant list: %v", err)
				}
				if granted := areaengine.AreaWriteDirs(grants, areaRoot); !slices.Contains(granted, stateHome) {
					t.Errorf("AreaWriteDirs() = %v; want it to hold the state home %s", granted, stateHome)
				}
			}
			for label, line := range map[string]string{"Launch.Cmd": launch.Cmd, "Launch.ResumeCmd": launch.ResumeCmd} {
				for _, want := range wants {
					if !strings.Contains(line, want) {
						t.Errorf("%s = %q; want it to hold %q", label, line, want)
					}
				}
				if !tt.inArea && strings.Contains(line, "CLAUDE_CODE_TMPDIR") {
					t.Errorf("%s = %q; want no CLAUDE_CODE_TMPDIR outside an area", label, line)
				}
				if !setsStateHome && strings.Contains(line, "XDG_STATE_HOME") {
					t.Errorf("%s = %q; want no XDG_STATE_HOME", label, line)
				}
				if tt.inArea && strings.Contains(line, "elsewhere") {
					t.Errorf("%s = %q; want the env module's directory ignored", label, line)
				}
			}
			got, found, err := readLaunchedAccount(runDir)
			wantRecord := launchedAccount{ConfigDir: underHome(tt.wantRecord.ConfigDir), Account: tt.wantRecord.Account}
			if err != nil || !found || got != wantRecord {
				t.Errorf("account.json = %+v, found %v, err %v; want %+v", got, found, err, wantRecord)
			}
			if tt.inArea {
				stateFile := filepath.Join(underHome(tt.wantDir), claudeStateFileName)
				data, err := os.ReadFile(stateFile)
				var fields map[string]any
				if err != nil || json.Unmarshal(data, &fields) != nil || fields[onboardingDoneKey] != true {
					t.Errorf("%s = %q, err %v; want %s set to true", stateFile, data, err, onboardingDoneKey)
				}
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
			wantCommand := fmt.Sprintf(`if { read -r due && read -r line; } 2>/dev/null <'%s' && [ "$(date +%%s)" -lt "$due" ] 2>/dev/null`+
				`; then while read -r payload; do :; done; printf '%%s\n' "$line"; else exec %s; fi`,
				filepath.Join(machineDirOf(t, engine), "statusline", launch.SessionID), wantLym)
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

// TestMarkOnboardingDone pins the seed of Claude Code's state file:
// the onboarding key is set to true beside every key the file holds, and a file that already sets it is left as it is.
func TestMarkOnboardingDone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		existing string
		want     map[string]any
		// untouched asserts the file's bytes stay existing's.
		untouched bool
		// wantErr asserts the seed refuses with a way forward and leaves the file's bytes as existing.
		wantErr bool
	}{
		{name: "AFileWithOtherKeysKeepsThem", existing: `{"userID":"u","projects":{"/p":{}}}`,
			want: map[string]any{"hasCompletedOnboarding": true, "userID": "u", "projects": map[string]any{"/p": map[string]any{}}}},
		{name: "AFileThatSetsTheKeyFalseGetsItSetTrue", existing: `{"hasCompletedOnboarding":false,"theme":"dark"}`,
			want: map[string]any{"hasCompletedOnboarding": true, "theme": "dark"}},
		{name: "AFileThatAlreadySetsTheKeyIsLeftAsItIs", existing: "{\"theme\": \"dark\", \"hasCompletedOnboarding\": true}\n",
			want: map[string]any{"hasCompletedOnboarding": true, "theme": "dark"}, untouched: true},
		{name: "AMalformedFileIsRefusedWithAWayForwardAndLeftAsItIs", existing: `{not json`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, claudeStateFileName)
			writeClaudeLayer(t, path, tt.existing)

			err := markOnboardingDone(dir)
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "way forward: repair or remove "+path) {
					t.Errorf("markOnboardingDone() = %v; want a refusal holding a way forward naming %s", err, path)
				}
				if data, readErr := os.ReadFile(path); readErr != nil || string(data) != tt.existing {
					t.Errorf("state file = %q, err %v; want it untouched, %q", data, readErr, tt.existing)
				}
				return
			}
			if err != nil {
				t.Fatalf("markOnboardingDone() = %v; want nil", err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read the state file: %v", err)
			}
			var got map[string]any
			if err := json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("state file = %s, err %v; want %v", data, err, tt.want)
			}
			if tt.untouched && string(data) != tt.existing {
				t.Errorf("state file = %q; want it untouched, %q", data, tt.existing)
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
		{name: "OutsideAnAreaItNamesTheLoginVerbForTheRunsAccount", record: &launchedAccount{ConfigDir: "/c", Account: "2"},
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
