// accountverbs_test.go tests the operator verbs of the account keeper: set, show and the status line reading.
// It runs on a temporary hub and a temporary home holding the account directories.

package claudeengine

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// verbsTwoAccounts registers the accounts 1 and 2, account 1 passed over at 80% of its five-hour window.
const verbsTwoAccounts = "registered_accounts:\n  1: {windows: {five_hour: 80}}\n  2: {}\n"

// verbsEngine returns an engine over a temp hub holding machineDocument, told worktree with a fresh account directory.
// The engine's clock reads now.
func verbsEngine(t *testing.T, machineDocument string, worktree shuttleengine.Worktree, now time.Time) (engine *Claude, accountDir string) {
	t.Helper()
	accountDir = t.TempDir()
	worktree.AccountDir = accountDir
	engine, _ = engineWithAccounts(t, machineDocument, worktree)
	engine.now = func() time.Time { return now }
	return engine, accountDir
}

// TestClaude_RecordStatusLine pins the status bar's line and the usage reading it records.
func TestClaude_RecordStatusLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	window := func(percentage float64, resetsIn time.Duration) string {
		return fmt.Sprintf(`{"used_percentage":%g,"resets_at":%d}`, percentage, now.Add(resetsIn).Unix())
	}
	limits := func(windows ...string) string {
		return `{"rate_limits":{` + strings.Join(windows, ",") + `}}`
	}
	stored := func(percentage float64, resetsIn time.Duration) usageWindow {
		return usageWindow{UsedPercentage: percentage, ResetsAt: now.Add(resetsIn).Unix()}
	}
	tests := []struct {
		name    string
		machine string
		account string
		input   string
		// blocked seeds the account's record with a block until an hour after now.
		blocked bool
		wantErr bool
		// wantWindows is the stored record's windows; nil means no record is written.
		wantWindows map[string]usageWindow
		wantLine    string
	}{
		{
			name: "ANumberedAccountShowsBothWindows", machine: verbsTwoAccounts, account: "2",
			input:       limits(`"five_hour":`+window(1, 2*time.Hour), `"seven_day":`+window(0, 72*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(1, 2*time.Hour), "seven_day": stored(0, 72*time.Hour)},
			wantLine:    "account2: [5h: 1%] [7d: 0%]",
		},
		{
			name: "TheDefaultAccountWithOneWindowShowsThatWindow", machine: verbsTwoAccounts, account: beamsetting.AccountDefault,
			input:       limits(`"five_hour":` + window(3, 2*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(3, 2*time.Hour)},
			wantLine:    "default: [5h: 3%]",
		},
		{
			name: "TheDefaultAccountIsRecordedInAHubRegisteringNone", machine: "", account: beamsetting.AccountDefault,
			input:       limits(`"seven_day":` + window(12.5, 72*time.Hour)),
			wantWindows: map[string]usageWindow{"seven_day": stored(12.5, 72*time.Hour)},
			wantLine:    "default: [7d: 12.5%]",
		},
		{name: "AReadingWithNoWindowShowsTheAccountAloneAndWritesNothing", machine: verbsTwoAccounts, account: "1", input: `{"model":{"id":"m"}}`, wantLine: "account1"},
		{name: "AnUnregisteredNumberIsRefusedAndWritesNothing", machine: verbsTwoAccounts, account: "3", input: limits(`"five_hour":` + window(1, time.Hour)), wantErr: true},
		{name: "ANameIsRefusedAndWritesNothing", machine: verbsTwoAccounts, account: "work", input: limits(`"five_hour":` + window(1, time.Hour)), wantErr: true},
		{
			name: "APercentageOf101IsDroppedAndTheOtherWindowWritten", machine: verbsTwoAccounts, account: "1",
			input:       limits(`"five_hour":`+window(101, 2*time.Hour), `"seven_day":`+window(10, 72*time.Hour)),
			wantWindows: map[string]usageWindow{"seven_day": stored(10, 72*time.Hour)}, wantLine: "account1: [7d: 10%]",
		},
		{
			name: "AResetEightDaysAheadIsDroppedAndTheOtherWindowWritten", machine: verbsTwoAccounts, account: "1",
			input:       limits(`"five_hour":`+window(40, 2*time.Hour), `"seven_day":`+window(10, 8*24*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(40, 2*time.Hour)}, wantLine: "account1: [5h: 40%]",
		},
		{
			name: "TheStoredBlockedUntilSurvivesAWrite", machine: verbsTwoAccounts, account: "1", blocked: true,
			input:       limits(`"five_hour":` + window(40, 2*time.Hour)),
			wantWindows: map[string]usageWindow{"five_hour": stored(40, 2*time.Hour)}, wantLine: "account1: [5h: 40%]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, accountDir := verbsEngine(t, tt.machine, shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}, now)
			blockedUntil := now.Add(time.Hour)
			if tt.blocked {
				if err := recordBlocked(accountDir, tt.account, blockedUntil); err != nil {
					t.Fatalf("seed the block: %v", err)
				}
			}

			line, err := engine.RecordStatusLine(tt.account, []byte(tt.input))
			if (err != nil) != tt.wantErr {
				t.Fatalf("RecordStatusLine(%q) error = %v; want error %v", tt.account, err, tt.wantErr)
			}
			if line != tt.wantLine {
				t.Errorf("RecordStatusLine(%q) = %q; want %q", tt.account, line, tt.wantLine)
			}
			path := usageFilePath(accountDir, tt.account)
			if tt.wantWindows == nil && !tt.blocked {
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Errorf("usage record stat error = %v; want no record written", statErr)
				}
				return
			}
			record, err := readCacheRecord[usageRecord](path)
			if err != nil {
				t.Fatalf("read the stored record: %v", err)
			}
			if !reflect.DeepEqual(record.Windows, tt.wantWindows) {
				t.Errorf("stored windows = %+v; want %+v", record.Windows, tt.wantWindows)
			}
			if tt.blocked && !record.BlockedUntil.Equal(blockedUntil) {
				t.Errorf("stored BlockedUntil = %v; want %v kept", record.BlockedUntil, blockedUntil)
			}
		})
	}
}

// TestClaude_SetAccount pins what a set writes into a worktree's row and what it refuses.
// Every worktree holds the row of account 1 beforehand, which a refusal leaves as it was.
func TestClaude_SetAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	seven := func(percentage float64) usageRecord {
		return usageRecord{Windows: map[string]usageWindow{"seven_day": {UsedPercentage: percentage, ResetsAt: now.Add(time.Hour).Unix()}}}
	}
	held := accountRow{Value: "1", Account: "1"}
	tests := []struct {
		name  string
		kind  shuttleengine.WorktreeKind
		value string
		// unnamed tells the engine a worktree with no name.
		unnamed bool
		usage   map[string]usageRecord
		// withoutLogin lists the numbers whose account directory holds no login.
		withoutLogin []int
		// wantErr lists the texts the refusal holds, {dir2} standing for account 2's directory; empty means the set succeeds.
		wantErr []string
		// wantRow is the row the worktree holds after a set that succeeds.
		wantRow accountRow
	}{
		{name: "ARegisteredNumberIsWritten", kind: shuttleengine.WorktreeTask, value: "2", wantRow: accountRow{Value: "2", Account: "2"}},
		{name: "DefaultIsWritten", kind: shuttleengine.WorktreeTask, value: "default", wantRow: accountRow{Value: "default", Account: "default"}},
		{
			name: "AutoIsWrittenWithTheAccountOfMostQuotaLeft", kind: shuttleengine.WorktreeTask, value: "auto",
			usage: map[string]usageRecord{"1": seven(50)}, wantRow: accountRow{Value: "auto", Account: "2"},
		},
		{
			name: "ANumberTheHubDoesNotListIsRefusedNamingTheRegisteredOnes", kind: shuttleengine.WorktreeTask, value: "3",
			wantErr: []string{"account 3", "the registered numbers are 1, 2", "lym config claude --layer machine"},
		},
		{name: "ANumberWithNoLoginIsRefusedNamingItsDirectory", kind: shuttleengine.WorktreeTask, value: "2", withoutLogin: []int{2}, wantErr: []string{"{dir2}"}},
		{name: "ANameIsRefused", kind: shuttleengine.WorktreeTask, value: "work", wantErr: []string{`"work"`, "an account number"}},
		{name: "ALeadingZeroIsRefused", kind: shuttleengine.WorktreeTask, value: "02", wantErr: []string{`"02"`}},
		{name: "ThePrimeIsRefusedNamingItsSetting", kind: shuttleengine.WorktreePrime, value: "2", wantErr: []string{"beam.account"}},
		{name: "ABeamIsRefusedNamingItsSetting", kind: shuttleengine.WorktreeBeam, value: "2", wantErr: []string{"beam.account"}},
		{name: "AnEngineToldNoWorktreeIsRefused", kind: shuttleengine.WorktreeTask, value: "2", unnamed: true, wantErr: []string{"no worktree is told"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			name := string(tt.kind)
			if tt.unnamed {
				name = ""
			}
			engine, accountDir := verbsEngine(t, verbsTwoAccounts, shuttleengine.Worktree{Name: name, Kind: tt.kind}, now)
			for _, number := range []int{1, 2} {
				if !containsNumber(tt.withoutLogin, number) {
					loginAccounts(t, engine.home, number)
				}
			}
			wantRows := map[string]accountRow{}
			if !tt.unnamed {
				wantRows[name] = held
				seedRows(t, accountDir, wantRows)
			}
			seedUsage(t, accountDir, tt.usage)

			err := engine.SetAccount(tt.value)
			for _, want := range tt.wantErr {
				want = strings.ReplaceAll(want, "{dir2}", numberedConfigDir(engine.home, 2))
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("SetAccount(%q) error = %v; want it to hold %q", tt.value, err, want)
				}
			}
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("SetAccount(%q) error: %v", tt.value, err)
				}
				wantRows[name] = tt.wantRow
			}
			if got := readRows(t, accountDir); !reflect.DeepEqual(got, wantRows) {
				t.Errorf("rows = %+v; want %+v", got, wantRows)
			}
		})
	}
}

// TestClaude_ShowAccounts pins the report's first facts and each account's line.
// The first facts are the worktree's row and its beam.account.
func TestClaude_ShowAccounts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	task := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}

	t.Run("ItNamesTheRowTheSettingAndEachRegisteredAccount", func(t *testing.T) {
		t.Parallel()

		worktree := task
		worktree.Account = func() (shuttleengine.WorktreeAccount, error) {
			return shuttleengine.WorktreeAccount{Value: "auto", Place: "/hub/beam.yaml"}, nil
		}
		engine, accountDir := verbsEngine(t, verbsTwoAccounts, worktree, now)
		loginAccounts(t, engine.home, 1, 2)
		if err := engine.SetAccount("1"); err != nil {
			t.Fatalf("SetAccount: %v", err)
		}
		reset := now.Add(time.Hour)
		if err := writeUsage(accountDir, "1", usageRecord{Windows: map[string]usageWindow{"five_hour": {UsedPercentage: 90, ResetsAt: reset.Unix()}}}); err != nil {
			t.Fatalf("seed usage: %v", err)
		}
		blocked := now.Add(2 * time.Hour)
		if err := recordBlocked(accountDir, "2", blocked); err != nil {
			t.Fatalf("seed the block: %v", err)
		}

		got, err := engine.ShowAccounts()
		if err != nil {
			t.Fatalf("ShowAccounts() error: %v", err)
		}
		want := strings.Join([]string{
			"worktree t (task): row 1, running on account 1",
			"beam.account auto, set in /hub/beam.yaml",
			"account1 (" + numberedConfigDir(engine.home, 1) + "): no headroom, 90% used, blocked until none",
			"  five_hour: 90% used, threshold 80%, resets " + reset.UTC().Format(time.RFC3339),
			"account2 (" + numberedConfigDir(engine.home, 2) + "): no headroom, 0% used, blocked until " + blocked.UTC().Format(time.RFC3339),
		}, "\n")
		if got != want {
			t.Errorf("ShowAccounts() =\n%s\nwant\n%s", got, want)
		}
	})

	t.Run("ASettingThatDoesNotResolveIsNamedWithItsError", func(t *testing.T) {
		t.Parallel()

		worktree := task
		worktree.Account = func() (shuttleengine.WorktreeAccount, error) {
			return shuttleengine.WorktreeAccount{}, errors.New("the prime does not read")
		}
		engine, _ := verbsEngine(t, verbsTwoAccounts, worktree, now)

		got, err := engine.ShowAccounts()
		if err != nil {
			t.Fatalf("ShowAccounts() error: %v", err)
		}
		lines := strings.Split(got, "\n")
		if want := "beam.account does not resolve: the prime does not read"; len(lines) < 2 || lines[1] != want {
			t.Errorf("ShowAccounts() =\n%s\nwant its second line %q", got, want)
		}
	})

	t.Run("AWorktreeWithNoRowAndNoSettingShowsNoRow", func(t *testing.T) {
		t.Parallel()

		engine, _ := verbsEngine(t, verbsTwoAccounts, task, now)

		got, err := engine.ShowAccounts()
		if err != nil {
			t.Fatalf("ShowAccounts() error: %v", err)
		}
		want := strings.Join([]string{
			"worktree t (task): no row",
			"account1 (" + numberedConfigDir(engine.home, 1) + "): headroom, 0% used, blocked until none",
			"account2 (" + numberedConfigDir(engine.home, 2) + "): headroom, 0% used, blocked until none",
		}, "\n")
		if got != want {
			t.Errorf("ShowAccounts() =\n%s\nwant\n%s", got, want)
		}
	})
}
