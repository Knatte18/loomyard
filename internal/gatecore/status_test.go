// status_test.go covers the JSON objects `lym gate status` shapes from slot holders and wait records.

package gatecore_test

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStatus(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	heldAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	waitingAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("plus2", 2*60*60))
	held := []map[string]any{{"slot": 1}}
	waits := []map[string]any{{"pid": 3}}
	farm := map[string]any{"up": false}
	tests := []struct {
		name string
		// render builds the rendered value the row checks.
		render func() any
		want   any
	}{
		{"NoHolderIsAnEmptyList", func() any { return gatecore.StatusHeld(nil, "box") }, []map[string]any{}},
		{
			"AHolderNamesItsSlotMachineWorktreeSiteTierPidAndStart",
			func() any {
				return gatecore.StatusHeld([]gatecore.StatusHolder{{Slot: 2, Worktree: "/w", Site: "lym gate test tier1", Tier: "tier1", PID: 42, Started: heldAt}}, "box")
			},
			[]map[string]any{{
				"slot": 2, "host": "box", "worktree": "/w", "site": "lym gate test tier1", "tier": "tier1", "pid": 42,
				"started": "2026-01-02T03:04:05Z",
			}},
		},
		{
			"AHolderWithNoTierKeepsAnEmptyTier",
			func() any {
				return gatecore.StatusHeld([]gatecore.StatusHolder{{Slot: 1, Worktree: "/o", Site: "holder one", PID: 7, Started: heldAt}}, "box")
			},
			[]map[string]any{{
				"slot": 1, "host": "box", "worktree": "/o", "site": "holder one", "tier": "", "pid": 7,
				"started": "2026-01-02T03:04:05Z",
			}},
		},
		{"NoWaitIsAnEmptyList", func() any { return gatecore.StatusWaits(nil, "box") }, []map[string]any{}},
		{
			"AWaitWithNoHostIsARunOnThisMachine",
			func() any {
				return gatecore.StatusWaits([]gatecore.StatusWait{{Site: "lym gate test tier0", PID: 9, Started: waitingAt}}, "box")
			},
			[]map[string]any{{"host": "box", "site": "lym gate test tier0", "pid": 9, "started": "2026-01-02T03:04:05+02:00"}},
		},
		{
			"AWaitOfARunQueuedOnTheFarmKeepsTheFarmsMachine",
			func() any {
				return gatecore.StatusWaits([]gatecore.StatusWait{{Host: "farm-1", Site: "lym gate test tier2", PID: 10, Started: waitingAt}}, "box")
			},
			[]map[string]any{{"host": "farm-1", "site": "lym gate test tier2", "pid": 10, "started": "2026-01-02T03:04:05+02:00"}},
		},
		{
			"ACallOutsideEveryHubAnswersInHubFalseWithNothingHeld",
			func() any { return gatecore.StatusOutsideHub() },
			map[string]any{
				"in_hub":  false,
				"held":    []map[string]any{},
				"message": "gate status: no hub contains this directory, so its tiers run unslotted",
			},
		},
		{
			"ACallInAHubAnswersItsSlotsDrainHoldersWaitsAndFarm",
			func() any { return gatecore.StatusInHub(2, true, held, waits, farm) },
			map[string]any{"in_hub": true, "slots": 2, "draining": true, "held": held, "waits": waits, "farm": farm},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(tt.want, tt.render()); diff != "" {
				t.Errorf("status rendering mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
