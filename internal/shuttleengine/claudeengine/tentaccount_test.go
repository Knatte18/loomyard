// tentaccount_test.go tests the account a start inside tenter runs on, and the variables Claude Code gets there.
// It also tests the confined config directory such a start runs on: its stand-in login, seeded state and shared links.

package claudeengine

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tentTestLogin is a real login's content as Claude Code stores it, holding the fields a stand-in keeps.
const tentTestLogin = `{"claudeAiOauth": {"accessToken": "real-access", "refreshToken": "real-refresh", ` +
	`"expiresAt": 1000, "subscriptionType": "max"}, "other": {"kept": false}}`

// TestTentAccountReader pins the account a start inside tenter names.
// That is the account a launch record names or a fresh launch takes now, on its confined config directory.
// CLAUDE_CONFIG_DIR is set to that directory, and the account's real login file is named beside it.
// It pins the refusal of an account number the machine does not register, and of a login with no OAuth object.
// The confined directory holds a stand-in of the real login, the account's Claude Code state and the shared links.
// It also holds a directory for Claude Code's rm wrapper.
// Every start there runs with Claude Code's nonessential traffic off.
func TestTentAccountReader(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if got, want := (&Claude{}).TentEnv(), map[string]string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1"}; !maps.Equal(got, want) {
		t.Errorf("TentEnv() = %v; want %v", got, want)
	}
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// record is the launch record the account is read from; nil reads the account a fresh launch takes.
		record *launchedAccount
		// oneOnDefault makes account 1's directory a symlink to the default directory.
		oneOnDefault bool
		// login is the content of the real login of the account the start resolves to; empty takes tentTestLogin.
		login string
		// insideTent reads the account inside a tent, which makes no confined directory ready.
		insideTent bool
		// linkedRmGuard leaves a link where the confined directory's rm wrapper directory belongs, as a session could.
		linkedRmGuard bool
		// wantConfined is the confined directory's name, and wantLoginDir the directory of the real login;
		// HOME stands for the engine's home.
		wantConfined, wantLoginDir string
		// wantStateFrom is the Claude Code state file the confined directory is seeded from, under HOME.
		wantStateFrom string
		// wantNotFound wants a record that names no account.
		wantNotFound bool
		// wantErr is a text the refusal holds; empty means the account resolves.
		wantErr string
	}{
		{name: "ANumberedAccountRunsOnItsConfinedDirectory", record: &launchedAccount{Account: "2"}, wantConfined: "2", wantLoginDir: "HOME/.claude-account2", wantStateFrom: ".claude-account2/.claude.json"},
		{name: "ANumberedAccountOnTheDefaultDirectoryTakesTheHomesState", record: &launchedAccount{Account: "1"}, oneOnDefault: true, wantConfined: "1", wantLoginDir: "HOME/.claude", wantStateFrom: ".claude.json"},
		{name: "AnOlderBuildsDefaultIsTheDefaultAccount", record: &launchedAccount{Account: beamsetting.AccountLegacyDefault}, wantConfined: "default", wantLoginDir: "HOME/.claude", wantStateFrom: ".claude.json"},
		{name: "ALinkInPlaceOfTheRmWrapperDirectoryIsReplaced", record: &launchedAccount{Account: "2"}, linkedRmGuard: true, wantConfined: "2", wantLoginDir: "HOME/.claude-account2", wantStateFrom: ".claude-account2/.claude.json"},
		{name: "AnUnregisteredNumberRefusesNamingTheRegisterVerb", record: &launchedAccount{Account: "5"}, wantErr: "lym claude account register 5"},
		{name: "ARecordNamingNoAccountNamesNone", record: &launchedAccount{Account: "b"}, wantNotFound: true},
		{name: "AFreshLaunchTakesTheAccountItsPickTakesNow", wantConfined: "1", wantLoginDir: "HOME/.claude-account1", wantStateFrom: ".claude-account1/.claude.json"},
		{name: "ALoginWithNoOAuthObjectRefusesNamingTheLoginVerb", record: &launchedAccount{Account: "2"}, login: "{}", wantErr: "lym claude login 2"},
		// A login that would refuse outside a tent shows the real one is not read.
		{name: "InsideATentTheRealLoginIsNotRead", record: &launchedAccount{Account: "2"}, login: "{}", insideTent: true, wantConfined: "2", wantLoginDir: "HOME/.claude-account2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			engine, _ := engineWithAccounts(t, "", shuttleengine.Worktree{}, registeredOneTwo...)
			engine.now = func() time.Time { return now }
			engine.insideTentCheck = func() bool { return tt.insideTent }
			home := engine.home
			defaultDir := filepath.Join(home, claudeConfigDirName)
			if tt.oneOnDefault {
				if err := os.MkdirAll(defaultDir, 0o700); err != nil {
					t.Fatalf("create the default directory: %v", err)
				}
				if err := os.Symlink(defaultDir, numberedConfigDir(home, 1)); err != nil {
					t.Fatalf("link account 1 to the default directory: %v", err)
				}
			}
			login := tt.login
			if login == "" {
				login = tentTestLogin
			}
			writeClaudeLayer(t, filepath.Join(defaultDir, accountSettingsFileName), "{}")
			for _, dir := range []string{defaultDir, numberedConfigDir(home, 1), numberedConfigDir(home, 2)} {
				writeClaudeLayer(t, filepath.Join(dir, credentialsFileName), login)
				writeClaudeLayer(t, filepath.Join(dir, claudeStateFileName), `{"from": "`+dir+`"}`)
			}
			writeClaudeLayer(t, filepath.Join(home, claudeStateFileName), `{"from": "home"}`)

			confined := filepath.Join(engine.stateDir, "claude-tent", tt.wantConfined)
			rmGuard := filepath.Join(confined, "rm-guard")
			if tt.linkedRmGuard {
				if err := os.MkdirAll(confined, 0o700); err != nil {
					t.Fatalf("create the confined directory: %v", err)
				}
				if err := os.Symlink(home, rmGuard); err != nil {
					t.Fatalf("link the rm wrapper directory elsewhere: %v", err)
				}
			}

			var got shuttleengine.TentAccount
			found := true
			var err error
			if tt.record != nil {
				runDir := t.TempDir()
				if err := writeLaunchedAccount(runDir, *tt.record); err != nil {
					t.Fatalf("write account.json: %v", err)
				}
				got, found, err = engine.LaunchedTentAccount(runDir)
			} else {
				got, err = engine.NextTentAccount()
			}

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("account = %+v, %v; want a refusal holding %q", got, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("account error = %v", err)
			}
			if tt.wantNotFound {
				if found {
					t.Errorf("LaunchedTentAccount() = %+v, found; want no account", got)
				}
				return
			}
			loginFile := filepath.Join(strings.ReplaceAll(tt.wantLoginDir, "HOME", home), credentialsFileName)
			want := shuttleengine.TentAccount{Dir: confined, LoginFile: loginFile, Env: map[string]string{claudeConfigDirEnv: confined}}
			if !found || got.Dir != want.Dir || got.LoginFile != want.LoginFile || !maps.Equal(got.Env, want.Env) {
				t.Errorf("account = %+v, found %v; want %+v", got, found, want)
			}
			if tt.insideTent {
				if _, err := os.Lstat(confined); !os.IsNotExist(err) {
					t.Errorf("Lstat(%s) = %v; want nothing made inside a tent", confined, err)
				}
				return
			}
			checkStandIn(t, filepath.Join(confined, credentialsFileName), now.Add(standInLifetime).UnixMilli())
			wantState, err := os.ReadFile(filepath.Join(home, tt.wantStateFrom))
			if err != nil {
				t.Fatalf("read the seeding state: %v", err)
			}
			if gotState, err := os.ReadFile(filepath.Join(confined, claudeStateFileName)); err != nil || string(gotState) != string(wantState) {
				t.Errorf("%s = %q, %v; want %q, copied from %s", claudeStateFileName, gotState, err, wantState, tt.wantStateFrom)
			}
			settingsLink := filepath.Join(confined, accountSettingsFileName)
			if target, err := fslink.RawTarget(settingsLink); err != nil || target != filepath.Join(defaultDir, accountSettingsFileName) {
				t.Errorf("link %s = %q, %v; want a link to the default directory's settings", settingsLink, target, err)
			}
			if info, err := os.Lstat(rmGuard); err != nil || !info.IsDir() {
				t.Errorf("Lstat(%s) = %v, %v; want a directory", rmGuard, info, err)
			}
		})
	}
}

// TestPrepare_AConfinedLaunchRunsOnTheConfinedConfigDirectory pins a launch Spec.Confined marks.
// Both lines export the account's confined config directory, which holds a stand-in of the account's login.
// account.json records that directory beside the account's own one.
// The launch guards the shared plugin tree and settings behind their links, and no credentials.
// Its links name no command, since the next confined start makes a missing one again.
func TestPrepare_AConfinedLaunchRunsOnTheConfinedConfigDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	c := engineWith(t, templateConfig(t))
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	accountDir := numberedConfigDir(c.home, 1)
	defaultDir := filepath.Join(c.home, claudeConfigDirName)
	writeClaudeLayer(t, filepath.Join(accountDir, credentialsFileName), tentTestLogin)
	writeClaudeLayer(t, filepath.Join(defaultDir, accountSettingsFileName), "{}")
	if err := os.MkdirAll(filepath.Join(defaultDir, pluginsDirName), 0o755); err != nil {
		t.Fatalf("create the shared plugin tree: %v", err)
	}
	runDir := t.TempDir()

	launch, err := c.Prepare(runDir, shuttleengine.Spec{Prompt: "do the thing", PromptEngine: engineName, Confined: true}, shuttleengine.Config{})

	if err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	confined := filepath.Join(c.stateDir, "claude-tent", "1")
	export := configDirAssignment(confined)
	if !strings.HasPrefix(launch.Cmd, export) || !strings.HasPrefix(launch.ResumeCmd, export) {
		t.Errorf("Launch.Cmd = %q, ResumeCmd = %q; want both to lead with %q", launch.Cmd, launch.ResumeCmd, export)
	}
	want := launchedAccount{ConfigDir: confined, LoginDir: accountDir, Account: "1"}
	if got, found, err := readLaunchedAccount(runDir); err != nil || !found || got != want {
		t.Errorf("account.json = %+v, found %v, err %v; want %+v", got, found, err, want)
	}
	checkStandIn(t, filepath.Join(confined, credentialsFileName), now.Add(standInLifetime).UnixMilli())
	wantHeld := heldLogin{TokenSHA256: loginTokenDigest("real-access")}
	if got, found := readHeldLogin(runDir); !found || got != wantHeld {
		t.Errorf("login-held.json = %+v, found %v; want the real token's digest %+v", got, found, wantHeld)
	}
	wantGuarded := []string{filepath.Join(confined, pluginsDirName), filepath.Join(confined, accountSettingsFileName)}
	if !slices.Equal(launch.GuardedPaths, wantGuarded) {
		t.Errorf("Launch.GuardedPaths = %q; want %q", launch.GuardedPaths, wantGuarded)
	}
	wantLinks := []shuttleengine.GuardedLink{
		{Link: filepath.Join(confined, accountSettingsFileName), Target: filepath.Join(defaultDir, accountSettingsFileName)},
		{Link: filepath.Join(confined, pluginsDirName), Target: filepath.Join(defaultDir, pluginsDirName)},
	}
	if !slices.Equal(launch.GuardedLinks, wantLinks) {
		t.Errorf("Launch.GuardedLinks = %+v; want %+v", launch.GuardedLinks, wantLinks)
	}
}

// checkStandIn fails t unless the file at path is a stand-in login of tentTestLogin expiring at wantExpiresAt.
// The stand-in holds the OAuth object alone, its tokens replaced and its other fields kept.
func checkStandIn(t *testing.T, path string, wantExpiresAt int64) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the stand-in login: %v", err)
	}
	var standIn map[string]map[string]any
	if err := json.Unmarshal(data, &standIn); err != nil {
		t.Fatalf("decode the stand-in login %s: %v", data, err)
	}
	want := map[string]any{"accessToken": "stand-in", "refreshToken": "stand-in", "expiresAt": float64(wantExpiresAt), "subscriptionType": "max"}
	if len(standIn) != 1 || !maps.Equal(standIn["claudeAiOauth"], want) {
		t.Errorf("stand-in login = %s; want only claudeAiOauth = %v", data, want)
	}
}
