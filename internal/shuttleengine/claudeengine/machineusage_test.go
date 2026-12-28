// machineusage_test.go tests that usage readings and usage-limit blocks are the machine's, shared by every hub.

package claudeengine

import (
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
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

func TestClaude_UsageIsMachineWide(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Unix(3_000_000, 0)
	reset := now.Add(2 * time.Hour).Unix()
	reading := func(percentage float64) []byte {
		return fmt.Appendf(nil, `{"rate_limits":{"five_hour":{"used_percentage":%g,"resets_at":%d}}}`, percentage, reset)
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
		if overview, err := other.AccountOverview(); err != nil || overview.Next != "A [1]" {
			t.Fatalf("AccountOverview().Next before the limit = %q, %v; want account 1, the tie's lower number", overview.Next, err)
		}
		if _, err := rig.engine.SwitchAccount(rig.runDir, rig.turnEnd); err != nil {
			t.Fatalf("SwitchAccount() error: %v", err)
		}
		if overview, err := other.AccountOverview(); err != nil || overview.Next != "B [2]" {
			t.Errorf("AccountOverview().Next in the other hub = %q, %v; want account 2", overview.Next, err)
		}
	})
}
