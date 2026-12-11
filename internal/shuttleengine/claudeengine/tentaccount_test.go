// tentaccount_test.go tests the account a start inside tenter runs on, and the variables Claude Code gets there.

package claudeengine

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTentAccountReader pins the account a start inside tenter names:
// the account a launch record names or a fresh launch takes now, with CLAUDE_CONFIG_DIR set or removed for it,
// and the refusal of an account number the machine does not register.
// Every start there runs with Claude Code's nonessential traffic off.
func TestTentAccountReader(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if got, want := (&Claude{}).TentEnv(), map[string]string{"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1"}; !maps.Equal(got, want) {
		t.Errorf("TentEnv() = %v; want %v", got, want)
	}
	tests := []struct {
		name string
		// record is the launch record the account is read from; nil reads the account a fresh launch takes.
		record *launchedAccount
		// oneOnDefault makes account 1's directory a symlink to the default directory.
		oneOnDefault bool
		// inArea makes the engine run inside a closed area whose directory is AREA, a temp directory.
		inArea bool
		// wantDir is the account's directory and wantVar its CLAUDE_CONFIG_DIR, empty for a removal;
		// HOME and AREA stand for the engine's home and the area's directory.
		wantDir, wantVar string
		// wantNotFound wants a record that names no account.
		wantNotFound bool
		// wantErr is a text the refusal holds; empty means the account resolves.
		wantErr string
	}{
		{name: "ANumberedAccountSetsItsDirectory", record: &launchedAccount{Account: "2"}, wantDir: "HOME/.claude-account2", wantVar: "HOME/.claude-account2"},
		{name: "ANumberedAccountOnTheDefaultDirectoryRemovesTheVariable", record: &launchedAccount{Account: "1"}, oneOnDefault: true, wantDir: "HOME/.claude"},
		{name: "AnOlderBuildsDefaultIsTheDefaultAccount", record: &launchedAccount{Account: beamsetting.AccountLegacyDefault}, wantDir: "HOME/.claude"},
		{name: "InsideAnAreaTheAccountsAreaDirectoryIsSet", record: &launchedAccount{Account: "2"}, inArea: true, wantDir: "AREA/claude-2", wantVar: "AREA/claude-2"},
		{name: "AnUnregisteredNumberRefusesNamingTheRegisterVerb", record: &launchedAccount{Account: "5"}, wantErr: "lym claude account register 5"},
		{name: "ARecordNamingNoAccountNamesNone", record: &launchedAccount{Account: "b"}, wantNotFound: true},
		{name: "AFreshLaunchTakesTheAccountItsPickTakesNow", wantDir: "HOME/.claude-account1", wantVar: "HOME/.claude-account1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			engine, _ := engineWithAccounts(t, "", shuttleengine.Worktree{}, registeredOneTwo...)
			home, areaRoot := engine.home, t.TempDir()
			if tt.inArea {
				engine.areaDir = func(name string) (string, bool, error) { return filepath.Join(areaRoot, name), true, nil }
			}
			if tt.oneOnDefault {
				if err := os.MkdirAll(filepath.Join(home, claudeConfigDirName), 0o700); err != nil {
					t.Fatalf("create the default directory: %v", err)
				}
				if err := os.Symlink(filepath.Join(home, claudeConfigDirName), numberedConfigDir(home, 1)); err != nil {
					t.Fatalf("link account 1 to the default directory: %v", err)
				}
			}
			loginAccounts(t, home, 1, 2)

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
			under := strings.NewReplacer("HOME", home, "AREA", areaRoot)
			want := shuttleengine.TentAccount{Dir: under.Replace(tt.wantDir), Env: map[string]string{claudeConfigDirEnv: under.Replace(tt.wantVar)}}
			if !found || got.Dir != want.Dir || !maps.Equal(got.Env, want.Env) {
				t.Errorf("account = %+v, found %v; want %+v", got, found, want)
			}
		})
	}
}
