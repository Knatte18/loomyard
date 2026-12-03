// overviewaccounts_test.go pins the account block of a beam's window and of `lym beam status`.

package battencli

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAccountLines pins the block.
// It shows each account by its letters and number on its first line, aligned, and a line per window.
// It names an absent window and an active block, and marks a reading older than its window stale.
func TestAccountLines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	overview := shuttleengine.AccountOverview{
		Accounts: []shuttleengine.AccountUsage{
			{Name: "A, B [1]", Number: 1, Letters: []string{"A", "B"}, Windows: []shuttleengine.UsageWindow{
				{Label: "5h", Read: true, UsedPercentage: 50, ResetsAt: now.Add(4*time.Hour + 30*time.Minute), ReadAt: now.Add(-2 * time.Minute), Forecast: 82},
				{Label: "7d", Absent: true},
			}},
			{Name: "[3]", Number: 3, BlockedUntil: now.Add(time.Hour), Windows: []shuttleengine.UsageWindow{
				{Label: "5h", Read: true, Stale: true, UsedPercentage: 20, ResetsAt: now.Add(time.Hour), ReadAt: now.Add(-6 * time.Hour), Forecast: 20},
				{Label: "7d"},
			}},
		},
		Next:       "A, B [1]",
		NextReason: "admits the session",
		Warnings:   []string{"a fault"},
	}

	want := []string{
		"accounts",
		"  A, B [1]  5h  50% · read 2m ago · forecast 82% · resets in 4h 30m (Dec 2 16:30 UTC)",
		"            7d  absent",
		"  [3]       blocked until Dec 2 13:00 UTC",
		"            5h  20% · read 6h ago · stale · forecast 20% · resets in 1h (Dec 2 13:00 UTC)",
		"            7d  not reported",
		"  next auto: A, B [1]: admits the session",
		"  warning: a fault",
	}
	if diff := cmp.Diff(want, AccountLines(overview, now)); diff != "" {
		t.Errorf("AccountLines() mismatch (-want +got):\n%s", diff)
	}
}
