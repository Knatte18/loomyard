// machineusage_test.go tests that usage readings and usage-limit blocks are the machine's, shared by every hub.

package claudeengine

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// otherHubEngine returns an engine over another hub of engine's machine, told the task worktree u:
// it shares engine's home and per-user state directory, and has a board and an account directory of its own.
func otherHubEngine(t *testing.T, engine *Claude, now time.Time) *Claude {
	t.Helper()
	other, _ := verbsEngine(t, "", shuttleengine.Worktree{Name: "u", Kind: shuttleengine.WorktreeTask}, now)
	other.home, other.stateDir = engine.home, engine.stateDir
	return other
}

// TestClaude_UsageIsMachineWide pins that every hub of a machine reads and writes one usage record per account.
// It also pins that a block in an older build's per-hub record still counts,
// and that a record with no reading takes the newest per-hub reading once.
func TestClaude_UsageIsMachineWide(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	reset := now.Add(2 * time.Hour).Unix()
	reading := func(percentage float64) []byte {
		return fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%g,"resets_at":%d}}}`, percentage, reset)
	}
	hubReading := func(percentage float64, readAt time.Time) usageRecord {
		return usageRecord{Windows: map[string]usageWindow{"five_hour": {UsedPercentage: percentage, ResetsAt: reset, ReadAt: readAt.Unix()}}}
	}
	seedHubRecord := func(t *testing.T, hubDir, id string, record usageRecord) {
		t.Helper()
		if err := updateCacheRecord(usageFilePath(hubDir, id), func(usageRecord) (usageRecord, error) { return record, nil }); err != nil {
			t.Fatalf("seed the per-hub record of account %s in %s: %v", id, hubDir, err)
		}
	}

	// recordHubs records one hub per name in the machine's hub record under engine's state directory.
	// Each hub holds the shortname record that keeps the hub live, and the account directories returned are theirs.
	recordHubs := func(t *testing.T, engine *Claude, names ...string) []string {
		t.Helper()
		records, err := hubregistry.Open(engine.stateDir)
		if err != nil {
			t.Fatalf("hubregistry.Open() error: %v", err)
		}
		accountDirs := make([]string, len(names))
		for i, name := range names {
			hub := t.TempDir()
			boltDir := fabriclayout.BoltDir(hub)
			if err := os.MkdirAll(boltDir, 0o755); err != nil {
				t.Fatalf("create the Bolt directory of hub %s: %v", name, err)
			}
			if err := os.WriteFile(filepath.Join(boltDir, fabriclayout.ShortnameFileName), []byte(name+"\n"), 0o644); err != nil {
				t.Fatalf("record the shortname of hub %s: %v", name, err)
			}
			if err := records.Record(hubregistry.Entry{HubPath: hub, Shortname: name, RecordedAt: now}); err != nil {
				t.Fatalf("record hub %s: %v", name, err)
			}
			accountDirs[i] = fabriclayout.ClaudeAccountsDir(hub)
		}
		return accountDirs
	}

	t.Run("TwoHubsStatusLinesForOneAccountMergeIntoOneRecord", func(t *testing.T) {
		t.Parallel()

		first, firstAccountDir := verbsEngine(t, "", shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}, now, registeredOneTwo...)
		second := otherHubEngine(t, first, now)
		for engine, percentage := range map[*Claude]float64{first: 30, second: 45} {
			if _, err := engine.RecordStatusLine(shuttleengine.StatusLineCall{Account: "1", Input: reading(percentage)}); err != nil {
				t.Fatalf("RecordStatusLine() error: %v", err)
			}
		}
		got, err := readCacheRecord[usageRecord](usageFilePath(machineDirOf(t, first), "1"))
		want := usageRecord{Windows: map[string]usageWindow{"five_hour": {UsedPercentage: 45, ResetsAt: reset, ReadAt: now.Unix()}}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("machine-wide record = %+v, %v; want %+v", got, err, want)
		}
		for _, dir := range []string{firstAccountDir, second.worktree.AccountDir} {
			if _, err := os.Stat(usageFilePath(dir, "1")); !os.IsNotExist(err) {
				t.Errorf("per-hub record in %s stat error = %v; want none written", dir, err)
			}
		}
	})

	t.Run("ABlockTheUsageLimitSwitchRecordsInOneHubKeepsThePickInAnotherOffThatAccount", func(t *testing.T) {
		t.Parallel()

		rig := newSwitchRig(t, switchRow{registered: registeredOneTwo, launched: "1", row: &accountRow{Value: beamsetting.AccountAuto, Letter: "A", Account: "1"}})
		other := otherHubEngine(t, rig.engine, rig.now)
		if pick, err := other.ResolveAccount(beamsetting.AccountAuto); err != nil || pick.Number != 1 {
			t.Fatalf("ResolveAccount(auto) before the limit = %+v, %v; want account 1, the tie's lower number", pick, err)
		}
		if _, err := rig.engine.SwitchAccount(rig.runDir, rig.turnEnd); err != nil {
			t.Fatalf("SwitchAccount() error: %v", err)
		}
		if pick, err := other.ResolveAccount(beamsetting.AccountAuto); err != nil || pick.Number != 2 {
			t.Errorf("ResolveAccount(auto) in the other hub = %+v, %v; want account 2", pick, err)
		}
	})

	t.Run("ABlockStillAheadInAnyHubsPerHubRecordReadsAsABlock", func(t *testing.T) {
		t.Parallel()

		engine, _ := verbsEngine(t, "", shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}, now, registeredOneTwo...)
		loginAccounts(t, engine.home, 1, 2)
		hubDirs := recordHubs(t, engine, "passed", "block")
		passedHub, blockingHub := hubDirs[0], hubDirs[1]
		blockedUntil := now.Add(time.Hour)
		seedHubRecord(t, passedHub, "2", usageRecord{BlockedUntil: now.Add(-time.Hour)})
		seedHubRecord(t, blockingHub, "1", usageRecord{BlockedUntil: blockedUntil})

		usage, err := engine.accountUsage([]numberedAccount{{number: 1}, {number: 2}})
		if err != nil {
			t.Fatalf("accountUsage() error: %v", err)
		}
		if got := usage["1"].BlockedUntil; !got.Equal(blockedUntil) {
			t.Errorf("account 1 blocked until %v; want %v from the per-hub record", got, blockedUntil)
		}
		if pick, err := engine.ResolveAccount(beamsetting.AccountAuto); err != nil || pick.Number != 2 {
			t.Errorf("ResolveAccount(auto) = %+v, %v; want account 2", pick, err)
		}
	})

	t.Run("InsideAnAreaOnlyTheOwnHubsPerHubRecordIsRead", func(t *testing.T) {
		t.Parallel()

		engine, ownAccountDir := verbsEngine(t, "", shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}, now, registeredOneTwo...)
		engine.areaDir = func(name string) (string, bool, error) { return filepath.Join(engine.home, name), true, nil }
		otherHub := recordHubs(t, engine, "other")[0]
		blockedUntil := now.Add(time.Hour)
		seedHubRecord(t, otherHub, "1", usageRecord{BlockedUntil: blockedUntil})
		seedHubRecord(t, ownAccountDir, "2", usageRecord{BlockedUntil: blockedUntil})

		usage, err := engine.accountUsage([]numberedAccount{{number: 1}, {number: 2}})
		if err != nil {
			t.Fatalf("accountUsage() error: %v", err)
		}
		if got := usage["1"].BlockedUntil; !got.IsZero() {
			t.Errorf("account 1 blocked until %v; want no block, since the other hub's record stays unread", got)
		}
		if got := usage["2"].BlockedUntil; !got.Equal(blockedUntil) {
			t.Errorf("account 2 blocked until %v; want %v from the own hub's record", got, blockedUntil)
		}
	})

	t.Run("TheFirstReadTakesTheNewestPerHubReadingOnce", func(t *testing.T) {
		t.Parallel()

		engine, _ := verbsEngine(t, "", shuttleengine.Worktree{Name: "t", Kind: shuttleengine.WorktreeTask}, now, registeredOneTwo...)
		hubDirs := recordHubs(t, engine, "older", "newer")
		olderHub, newerHub := hubDirs[0], hubDirs[1]
		seedHubRecord(t, olderHub, "1", hubReading(70, now.Add(-2*time.Hour)))
		seedHubRecord(t, newerHub, "1", hubReading(50, now.Add(-time.Hour)))
		accounts := []numberedAccount{{number: 1}, {number: 2}}

		usage, err := engine.accountUsage(accounts)
		if err != nil {
			t.Fatalf("accountUsage() error: %v", err)
		}
		if want := hubReading(50, now.Add(-time.Hour)).Windows; !reflect.DeepEqual(usage["1"].Windows, want) {
			t.Errorf("account 1's windows = %+v; want the newer hub's %+v", usage["1"].Windows, want)
		}
		seedHubRecord(t, olderHub, "1", hubReading(90, now))
		seedHubRecord(t, olderHub, "2", hubReading(90, now))
		usage, err = engine.accountUsage(accounts)
		if err != nil {
			t.Fatalf("accountUsage() a second time error: %v", err)
		}
		if want := hubReading(50, now.Add(-time.Hour)).Windows; !reflect.DeepEqual(usage["1"].Windows, want) {
			t.Errorf("account 1's windows after a later per-hub reading = %+v; want the taken %+v", usage["1"].Windows, want)
		}
		if len(usage["2"].Windows) != 0 {
			t.Errorf("account 2's windows = %+v; want none, since its first read found no per-hub reading and took none", usage["2"].Windows)
		}
	})
}
