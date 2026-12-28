// accountkeeper_test.go tests the check of a new worktree's account setting.
// It also tests the account a process beside a worktree's sessions gets, which follows the same setting.
// Further tests cover the read of a held row and the drop of a removed worktree's row.

package claudeengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestClaude_HeldAccount_NamesTheHubLettersOfItsNumberNow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name    string
		machine string
		list    string
		row     accountRow
		want    []string
	}{
		{"TheHubListGivesTheNumberAnotherLetterThanTheRowRecorded", "", "[A, B, C]",
			accountRow{Value: "auto", Letter: "C", Account: "2"}, []string{"B"}},
		{"TheMachineMapGivesTheNumberEachLetterMappedToIt", "account_numbers: {A: 3, C: 3}\n", "[A, B, C]",
			accountRow{Value: "A", Letter: "A", Account: "3"}, []string{"A", "C"}},
		{"NoHubLetterMapsToTheNumber", "", "[A, B]", accountRow{Value: "auto", Letter: "I", Account: "9"}, nil},
		{"WithNoHubListTheRegisteredNumbersGiveTheLetters", "", "", accountRow{Value: "auto", Letter: "A", Account: "2"}, []string{"B"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			accountDir := t.TempDir()
			worktree := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir}
			engine, board := engineWithAccounts(t, tt.machine, worktree, registeredOneTwo...)
			if tt.list != "" {
				writeClaudeLayer(t, configengine.ConfigFile(board, "claude"),
					strings.Replace(ConfigTemplate(), "account_letters: []", "account_letters: "+tt.list, 1))
			}
			seedRows(t, accountDir, map[string]accountRow{"t": tt.row})

			held, ok, err := engine.HeldAccount()
			if err != nil || !ok {
				t.Fatalf("HeldAccount() = %+v, %v, %v; want a held account", held, ok, err)
			}
			if !slices.Equal(held.Letters, tt.want) {
				t.Errorf("HeldAccount().Letters = %v; want %v", held.Letters, tt.want)
			}
		})
	}
}

func TestClaude_CheckAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	task := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}
	withSetting := func(worktree shuttleengine.Worktree, value string) shuttleengine.Worktree {
		worktree.Account = toldAccountSetting(value)
		return worktree
	}

	tests := []struct {
		name string
		// registered is the registry's numbers.
		registered []int
		worktree   shuttleengine.Worktree
		// held is the row the worktree holds before the check; nil holds none.
		held *accountRow
		// noLogin leaves the accounts without a login.
		noLogin bool
		wantErr bool
		// wantDir names the account directory a process beside the sessions gets, and wantLetter that account's letter.
		// An empty wantDir wants no account settled, and an error when wantEnvErr is set.
		wantDir, wantLetter string
		wantEnvErr          bool
	}{
		{name: "AMachineRegisteringNoNumberRefusesTheSetting", worktree: withSetting(task, "auto"), wantErr: true},
		{name: "AnUnnamedWorktreeChecksNothing", registered: registeredOneTwo, worktree: withSetting(shuttleengine.Worktree{Kind: shuttleengine.WorktreeTask}, "C")},
		{
			name: "AnAutoSettingWithALoggedInAccountPasses", registered: registeredOne, worktree: withSetting(task, "auto"),
			wantDir: ".claude-account1", wantLetter: "A",
		},
		{
			name: "ALetterOnARegisteredLoggedInNumberPasses", registered: registeredOneTwo,
			worktree: withSetting(shuttleengine.Worktree{Name: "prime", Kind: shuttleengine.WorktreePrime}, "B"),
			wantDir:  ".claude-account2", wantLetter: "B",
		},
		{name: "ALetterOnAnUnregisteredNumberIsRefused", registered: registeredOneTwo, worktree: withSetting(task, "C"), wantErr: true, wantEnvErr: true},
		{name: "ALetterOnANumberWithNoLoginIsRefused", registered: registeredOneTwo, worktree: withSetting(task, "B"), noLogin: true, wantErr: true, wantEnvErr: true},
		{name: "AnAutoSettingWithNoLoggedInAccountIsRefused", registered: registeredOneTwo, worktree: withSetting(task, "auto"), noLogin: true, wantErr: true, wantEnvErr: true},
		{
			name: "AHeldRowIsNeitherCheckedNorChanged", registered: registeredOneTwo, worktree: withSetting(task, "B"),
			held: &accountRow{Value: "C", Letter: "C", Account: "3"}, wantDir: ".claude-account2", wantLetter: "B",
		},
		{
			name: "AHeldAccountStandsWhenTheSettingNamesAnother", registered: registeredOneTwo, worktree: withSetting(task, "A"),
			held: &accountRow{Value: "auto", Letter: "B", Account: "2"}, wantDir: ".claude-account2", wantLetter: "B",
		},
		{
			name: "APinDecidesOverTheSetting", registered: registeredOneTwo, worktree: withSetting(task, "A"),
			held: &accountRow{Value: "B", Letter: "B", Account: "3", Pinned: true}, wantDir: ".claude-account2", wantLetter: "B",
		},
		{
			name: "ASettingThatDoesNotResolveIsRefused", registered: registeredOneTwo, wantErr: true, wantEnvErr: true,
			worktree: shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, Account: func(string) (shuttleengine.WorktreeAccount, error) {
				return shuttleengine.WorktreeAccount{}, errors.New("beam.yaml does not parse")
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accountDir := t.TempDir()
			worktree := tt.worktree
			worktree.AccountDir = accountDir
			engine, _ := engineWithAccounts(t, "", worktree, tt.registered...)
			if !tt.noLogin {
				loginAccounts(t, engine.home, 1, 2)
			}
			wantRows := map[string]accountRow{}
			if tt.held != nil {
				wantRows[worktree.Name] = *tt.held
				seedRows(t, accountDir, wantRows)
			}

			err := engine.CheckAccount()
			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckAccount() = %v; want error %v", err, tt.wantErr)
			}
			env, settled, err := engine.AccountEnv()
			if (err != nil) != tt.wantEnvErr || settled != (tt.wantDir != "") {
				t.Fatalf("AccountEnv() = %v, %v, %v; want settled %v and error %v", env, settled, err, tt.wantDir != "", tt.wantEnvErr)
			}
			if settled {
				dir := filepath.Join(engine.home, tt.wantDir)
				if want := map[string]string{"CLAUDE_CONFIG_DIR": dir}; !reflect.DeepEqual(env, want) {
					t.Errorf("AccountEnv() = %v; want %v", env, want)
				}
				letter, err := engine.AccountLetterOf([]string{"CLAUDE_CONFIG_DIR=/elsewhere", "CLAUDE_CONFIG_DIR=" + dir})
				if err != nil || letter != tt.wantLetter {
					t.Errorf("AccountLetterOf() = %q, %v; want %q", letter, err, tt.wantLetter)
				}
			}
			if got := readRows(t, accountDir); !reflect.DeepEqual(got, wantRows) {
				t.Errorf("rows = %+v; want %+v", got, wantRows)
			}
			if _, statErr := os.Stat(accountFilePath(accountDir)); len(wantRows) == 0 && !os.IsNotExist(statErr) {
				t.Errorf("account file stat error = %v; want no file written", statErr)
			}
			if _, statErr := os.Stat(ledgerPath(machineDirOf(t, engine))); !os.IsNotExist(statErr) {
				t.Errorf("session ledger stat error = %v; want no pick recorded", statErr)
			}
		})
	}
}

func TestClaude_DropAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("ItRemovesTheWorktreesRowAndKeepsTheOthers", func(t *testing.T) {
		t.Parallel()

		accountDir := t.TempDir()
		engine, _ := engineWithAccounts(t, "", shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask, AccountDir: accountDir}, registeredOneTwo...)
		other := accountRow{Value: "2", Account: "2"}
		seedRows(t, accountDir, map[string]accountRow{"t": {Value: "1", Account: "1"}, "other": other})

		if err := engine.DropAccount(); err != nil {
			t.Fatalf("DropAccount() error: %v", err)
		}
		if got, want := readRows(t, accountDir), map[string]accountRow{"other": other}; !reflect.DeepEqual(got, want) {
			t.Errorf("rows = %+v; want %+v", got, want)
		}
	})

	t.Run("AnUnnamedWorktreeWritesNothing", func(t *testing.T) {
		t.Parallel()

		accountDir := t.TempDir()
		engine, _ := engineWithAccounts(t, "", shuttleengine.Worktree{AccountDir: accountDir}, registeredOneTwo...)

		if err := engine.DropAccount(); err != nil {
			t.Fatalf("DropAccount() error: %v", err)
		}
		if _, err := os.Stat(accountFilePath(accountDir)); !os.IsNotExist(err) {
			t.Errorf("account file stat error = %v; want no file written", err)
		}
	})
}
