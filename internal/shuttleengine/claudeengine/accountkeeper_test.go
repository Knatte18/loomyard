// accountkeeper_test.go tests the Claude engine's pick of a new worktree's row.
// It also tests the read of a held row and the drop of a removed worktree's row.

package claudeengine

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestClaude_HeldAccount_NamesTheHubLettersOfItsNumberNow pins the letters a held row's account number maps to.
// They are the hub's letters as the hub and the machine map them now, whatever letter the row recorded at its pick.
// Without a hub list the hub's letters are those whose number the machine registers.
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

// TestClaude_PickAccount pins when a pick writes the worktree's row, what it writes and what it leaves alone.
func TestClaude_PickAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	clock := time.Unix(2_000_000, 0)
	sevenDay := func(percentage float64) usageRecord {
		return usageRecord{Windows: map[string]usageWindow{"seven_day": {UsedPercentage: percentage, ResetsAt: clock.Add(time.Hour).Unix()}}}
	}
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
		// held is the row the worktree holds before the pick; nil holds none.
		held      *accountRow
		usage     map[string]usageRecord
		keepEntry bool
		// noLogin leaves the accounts without a login.
		noLogin bool
		wantErr bool
		// wantRow is the worktree's row after the pick; nil demands it as it was seeded.
		wantRow *accountRow
	}{
		{name: "AMachineRegisteringNoNumberRefusesTheSettingAndWritesNothing", worktree: withSetting(task, "default"), wantErr: true},
		{name: "AnUnnamedWorktreeWritesNothing", registered: registeredOneTwo, worktree: withSetting(shuttleengine.Worktree{Kind: shuttleengine.WorktreeTask}, "2")},
		{
			name: "AnAutoSettingTakesTheAccountWithTheMostQuotaLeft", registered: registeredOneTwo, worktree: withSetting(task, "auto"),
			usage:   map[string]usageRecord{"1": sevenDay(60), "2": sevenDay(10)},
			wantRow: &accountRow{Value: "auto", Letter: "B", Account: "2"},
		},
		{name: "AFixedSettingResolvesToItsLetterAndNumber", registered: registeredOneTwo, worktree: withSetting(shuttleengine.Worktree{Name: "prime", Kind: shuttleengine.WorktreePrime}, "B"), wantRow: &accountRow{Value: "B", Letter: "B", Account: "2"}},
		{
			name: "WithoutKeepEntryAFreshRowReplacesAUsableOne", registered: registeredOneTwo, worktree: withSetting(task, "auto"),
			held: &accountRow{Value: "auto", Letter: "A", Account: "1"}, usage: map[string]usageRecord{"1": sevenDay(95)},
			wantRow: &accountRow{Value: "auto", Letter: "B", Account: "2"},
		},
		{
			name: "WithKeepEntryAUsableRowStaysUnchecked", registered: registeredOneTwo, worktree: withSetting(task, "auto"), keepEntry: true,
			held: &accountRow{Value: "C", Letter: "C", Account: "3"},
		},
		{
			name: "WithKeepEntryAWorktreeWithoutARowResolvesItsSetting", registered: registeredOneTwo, worktree: withSetting(task, "auto"), keepEntry: true,
			usage:   map[string]usageRecord{"1": sevenDay(95)},
			wantRow: &accountRow{Value: "auto", Letter: "B", Account: "2"},
		},
		{
			name: "WithKeepEntryAnUnusableRowCountsAsNone", registered: registeredOneTwo, worktree: withSetting(task, "B"), keepEntry: true,
			held: &accountRow{Value: "B", Letter: "A", Account: "1"}, wantRow: &accountRow{Value: "B", Letter: "B", Account: "2"},
		},
		{name: "ALetterOnAnUnregisteredNumberIsRefusedAndWritesNothing", registered: registeredOneTwo, worktree: withSetting(task, "C"), wantErr: true},
		{
			name: "NoLoggedInAccountIsRefusedAndKeepsTheHeldRow", registered: registeredOneTwo, worktree: withSetting(task, "auto"), noLogin: true,
			held: &accountRow{Value: "auto", Letter: "A", Account: "1"}, wantErr: true,
		},
		{
			name: "ASettingThatDoesNotResolveIsRefusedAndWritesNothing", registered: registeredOneTwo, wantErr: true,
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
			engine.now = func() time.Time { return clock }
			if !tt.noLogin {
				loginAccounts(t, engine.home, 1, 2)
			}
			wantRows := map[string]accountRow{}
			if tt.held != nil {
				wantRows[worktree.Name] = *tt.held
				seedRows(t, accountDir, wantRows)
			}
			seedUsage(t, engine, tt.usage)

			err := engine.PickAccount(tt.keepEntry)
			if (err != nil) != tt.wantErr {
				t.Fatalf("PickAccount(%v) = %v; want error %v", tt.keepEntry, err, tt.wantErr)
			}
			if tt.wantRow != nil {
				wantRows[worktree.Name] = *tt.wantRow
			}
			if got := readRows(t, accountDir); !reflect.DeepEqual(got, wantRows) {
				t.Errorf("rows = %+v; want %+v", got, wantRows)
			}
			if _, statErr := os.Stat(accountFilePath(accountDir)); len(wantRows) == 0 && !os.IsNotExist(statErr) {
				t.Errorf("account file stat error = %v; want no file written", statErr)
			}
		})
	}
}

// TestClaude_DropAccount pins that dropping removes the told worktree's row alone.
// It also pins that dropping writes nothing for an unnamed worktree.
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
