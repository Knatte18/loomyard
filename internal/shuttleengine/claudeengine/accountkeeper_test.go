// accountkeeper_test.go tests the Claude engine's pick of a new worktree's account.

package claudeengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// keeperTwoAccounts registers the accounts 1 and 2 with no thresholds.
const keeperTwoAccounts = "registered_accounts:\n  1: {}\n  2: {}\n"

// TestClaude_PickAccount pins when a pick writes, what it writes and what it leaves alone.
func TestClaude_PickAccount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	clock := time.Unix(2_000_000, 0)
	earlier, later := clock.Add(-time.Hour), clock.Add(time.Hour)
	task := shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}
	entryOn := func(account string, at time.Time) accountFile {
		return accountFile{Worktrees: map[string]string{"t": account}, Picked: map[string]time.Time{"t": at}}
	}
	sevenDay := func(percentage float64) usageRecord {
		return usageRecord{Windows: map[string]usageWindow{"seven_day": {UsedPercentage: percentage, ResetsAt: later.Unix()}}}
	}

	tests := []struct {
		name     string
		machine  string
		worktree shuttleengine.Worktree
		// namesErr is what the hub's worktree names call fails with.
		namesErr  error
		file      accountFile
		usage     map[string]usageRecord
		keepEntry bool
		// namesUnderLock makes the names call fail the test unless the account file's lock is held while it runs.
		namesUnderLock bool
		// noLogin leaves the accounts without config directories.
		noLogin bool
		wantErr bool
		// want is the account file after the pick; nil demands the file as it was seeded.
		want *accountFile
	}{
		{name: "AHubRegisteringNoNumberWritesNothing", machine: "", worktree: task},
		{name: "AnUnnamedWorktreeWritesNothing", machine: keeperTwoAccounts, worktree: shuttleengine.Worktree{Kind: shuttleengine.WorktreeTask}},
		{
			name: "ATaskWorktreeGetsTheAccountWithTheMostQuotaLeft", machine: keeperTwoAccounts, worktree: task,
			usage: map[string]usageRecord{"1": sevenDay(60), "2": sevenDay(10)},
			want:  &accountFile{Worktrees: map[string]string{"t": "2"}, Picked: map[string]time.Time{"t": clock}},
		},
		{
			name: "ThePrimeIsPickedLikeAnyWorktree", machine: keeperTwoAccounts, worktree: shuttleengine.Worktree{Name: "prime", Kind: shuttleengine.WorktreePrime},
			want: &accountFile{Worktrees: map[string]string{"prime": "1"}, Picked: map[string]time.Time{"prime": clock}},
		},
		{
			name: "EveryAccountBlockedTakesTheEarliestBlockEnd", machine: keeperTwoAccounts, worktree: task,
			usage: map[string]usageRecord{"1": {BlockedUntil: clock.Add(2 * time.Hour)}, "2": {BlockedUntil: later}},
			want:  &accountFile{Worktrees: map[string]string{"t": "2"}, Picked: map[string]time.Time{"t": clock}},
		},
		{
			name: "AnEntryOfAWorktreeTheHubLacksIsDroppedAndOneItHoldsIsKept", machine: keeperTwoAccounts, worktree: task,
			file: accountFile{Worktrees: map[string]string{"gone": "1", "other": "2"}, Picked: map[string]time.Time{"gone": earlier, "other": earlier}},
			want: &accountFile{Worktrees: map[string]string{"other": "2", "t": "1"}, Picked: map[string]time.Time{"other": earlier, "t": clock}},
		},
		{
			name: "APickOverAnExistingEntryReplacesIt", machine: keeperTwoAccounts, worktree: task, file: entryOn("1", earlier),
			usage: map[string]usageRecord{"1": sevenDay(50)},
			want:  &accountFile{Worktrees: map[string]string{"t": "2"}, Picked: map[string]time.Time{"t": clock}},
		},
		{name: "APickNotedBeforeAnEarlierPicksWriteKeepsItsEntry", machine: keeperTwoAccounts, worktree: task, file: entryOn("2", later)},
		{name: "AFailedNamesCallWritesNothing", machine: keeperTwoAccounts, worktree: task, namesErr: errors.New("git worktree list failed"), wantErr: true},
		{
			name: "TheHubsWorktreeNamesAreReadUnderTheAccountFilesLock", machine: keeperTwoAccounts, worktree: task, namesUnderLock: true,
			want: &accountFile{Worktrees: map[string]string{"t": "1"}, Picked: map[string]time.Time{"t": clock}},
		},
		{name: "WithKeepEntryAnEntryStays", machine: keeperTwoAccounts, worktree: task, keepEntry: true, file: entryOn("2", earlier)},
		{
			name: "WithKeepEntryAWorktreeWithoutAnEntryIsPicked", machine: keeperTwoAccounts, worktree: task, keepEntry: true,
			usage: map[string]usageRecord{"1": sevenDay(20)},
			want:  &accountFile{Worktrees: map[string]string{"t": "2"}, Picked: map[string]time.Time{"t": clock}},
		},
		{
			name: "NoLoggedInCandidateRemovesTheEntry", machine: keeperTwoAccounts, worktree: task, noLogin: true, file: entryOn("1", earlier),
			want: &accountFile{Worktrees: map[string]string{}, Picked: map[string]time.Time{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			accountDir := t.TempDir()
			worktree := tt.worktree
			worktree.AccountDir = accountDir
			worktree.Names = func() ([]string, error) {
				if tt.namesUnderLock {
					probe, acquired, err := lock.TryAcquireWriteLock(lockPathOf(accountFilePath(accountDir)))
					switch {
					case err != nil:
						t.Errorf("probe the account file's lock: %v", err)
					case acquired:
						_ = probe.Release()
						t.Error("the account file's lock was free while the hub's worktree names were read; want it held")
					}
				}
				return []string{"prime", "t", "other"}, tt.namesErr
			}
			engine, _ := engineWithAccounts(t, tt.machine, worktree)
			engine.now = func() time.Time { return clock }
			if !tt.noLogin {
				for _, number := range []int{1, 2} {
					writeClaudeLayer(t, filepath.Join(numberedConfigDir(engine.home, number), credentialsFileName), "{}")
				}
			}
			if !reflect.DeepEqual(tt.file, accountFile{}) {
				if err := updateAccountFile(accountDir, func(accountFile) (accountFile, error) { return tt.file, nil }); err != nil {
					t.Fatalf("seed the account file: %v", err)
				}
			}
			for id, record := range tt.usage {
				if err := updateCacheRecord(usageFilePath(accountDir, id), func(usageRecord) (usageRecord, error) { return record, nil }); err != nil {
					t.Fatalf("seed the usage of account %s: %v", id, err)
				}
			}

			err := engine.PickAccount(tt.keepEntry)
			if (err != nil) != tt.wantErr {
				t.Fatalf("PickAccount(%v) = %v; want error %v", tt.keepEntry, err, tt.wantErr)
			}
			file, readErr := readAccountFile(accountDir)
			if readErr != nil {
				t.Fatalf("read the account file: %v", readErr)
			}
			want := tt.file
			if tt.want != nil {
				want = *tt.want
			}
			if !reflect.DeepEqual(file, want) {
				t.Errorf("account file = %+v; want %+v", file, want)
			}
			if _, statErr := os.Stat(accountFilePath(accountDir)); tt.want == nil && reflect.DeepEqual(tt.file, accountFile{}) && !os.IsNotExist(statErr) {
				t.Errorf("account file stat error = %v; want no file written", statErr)
			}
		})
	}
}
