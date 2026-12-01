// accountverbs_test.go tests the operator verbs of the account keeper: set, show and the status line reading.
// It runs on a temporary hub and a temporary home holding the account directories.

package claudeengine

import (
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

// TestClaude_SetAccount pins the set of a worktree's account and the report of the accounts.
func TestClaude_SetAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	task := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}
	tests := []struct {
		name    string
		account string
		// wantErr lists the texts the refusal holds; empty means the set succeeds.
		wantErr []string
		// wantEntry is the account the worktree's entry names afterwards, empty for none.
		wantEntry string
	}{
		{name: "ARegisteredNumberIsWrittenAndResolved", account: "2", wantEntry: "2"},
		{name: "AnUnregisteredNumberIsRefusedNamingTheRegisteredOnes", account: "3", wantErr: []string{`"3"`, "the registered numbers are 1, 2", "lym config claude --layer machine"}},
		{name: "ANameIsRefused", account: "work", wantErr: []string{`"work"`, "claude.registered_accounts"}},
		{name: "ALeadingZeroIsRefused", account: "02", wantErr: []string{`"02"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			engine, accountDir := verbsEngine(t, verbsTwoAccounts, task, now)
			err := engine.SetAccount(tt.account)
			for _, want := range tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("SetAccount(%q) error = %v; want it to hold %q", tt.account, err, want)
				}
			}
			if len(tt.wantErr) == 0 && err != nil {
				t.Fatalf("SetAccount(%q) error: %v", tt.account, err)
			}

			file, readErr := readAccountFile(accountDir)
			if readErr != nil {
				t.Fatalf("read the account file: %v", readErr)
			}
			if got := file.Worktrees[task.Name]; got != tt.wantEntry {
				t.Errorf("the worktree's entry = %q; want %q", got, tt.wantEntry)
			}
			if tt.wantEntry == "" {
				return
			}
			if !file.Picked[task.Name].Equal(now) {
				t.Errorf("the entry's time = %v; want %v", file.Picked[task.Name], now)
			}
			claude, loadErr := LoadConfig(engine.dirs)
			if loadErr != nil {
				t.Fatalf("load claude.yaml: %v", loadErr)
			}
			if resolved, ok := resolveAccount(registeredAccounts(claude, engine.home), engine.worktree, file); !ok || resolved.id() != tt.wantEntry {
				t.Errorf("resolveAccount() = %q, %v; want %q", resolved.id(), ok, tt.wantEntry)
			}
		})
	}

	t.Run("ShowAccountsNamesTheResolvedAccountAndEachRegisteredAccount", func(t *testing.T) {
		t.Parallel()

		engine, accountDir := verbsEngine(t, verbsTwoAccounts, task, now)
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
			"worktree t (task): resolved account account1",
			"account1 (" + numberedConfigDir(engine.home, 1) + "): no headroom, 90% used, blocked until none",
			"  five_hour: 90% used, threshold 80%, resets " + reset.UTC().Format(time.RFC3339),
			"account2 (" + numberedConfigDir(engine.home, 2) + "): no headroom, 0% used, blocked until " + blocked.UTC().Format(time.RFC3339),
		}, "\n")
		if got != want {
			t.Errorf("ShowAccounts() =\n%s\nwant\n%s", got, want)
		}
	})
}
