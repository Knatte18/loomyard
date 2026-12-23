// watchpaths_test.go covers what a task gate's call runs of a tier that sets gate.tiers.<tier>.watch_paths.

package gatecore_test

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWatchPathsShares(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const key = "gate.tiers.<tier>.watch_paths"
	touched := []gatecore.WatchPathsTier{{Number: 5, Touched: "lymnet/farmserve/update.go"}}
	untouched := []gatecore.WatchPathsTier{{Number: 5}}
	uncarried := []gatecore.WatchPathsTier{{Number: 5, NoCarry: true}}
	tests := []struct {
		name      string
		facts     gatecore.WatchPathsFacts
		want      map[int]gatecore.TierShare
		wantLines []string
	}{
		{
			name:      "AChangeTouchingAWatchedFileRunsTheTierWhole",
			facts:     gatecore.WatchPathsFacts{Gate: "darn-write", KeyScope: "own", ChangeRead: true, Tiers: touched, KeyName: key},
			want:      map[int]gatecore.TierShare{5: {Whole: true}},
			wantLines: []string{"gate test: --gate darn-write runs tier5 whole, since the change touches lymnet/farmserve/update.go, which gate.tiers.<tier>.watch_paths matches"},
		},
		{
			name:      "AChangeTouchingNoWatchedFileRunsNoTestOfTheTier",
			facts:     gatecore.WatchPathsFacts{Gate: "code-burler-fix", KeyScope: "diff", ChangeRead: true, Tiers: untouched, KeyName: key},
			want:      map[int]gatecore.TierShare{5: {}},
			wantLines: []string{"gate test: --gate code-burler-fix runs no test of tier5, since the change touches no file gate.tiers.<tier>.watch_paths matches"},
		},
		{
			name:      "ATierThatKeepsNothingCarriedRunsWholeOnAnUntouchedChange",
			facts:     gatecore.WatchPathsFacts{Gate: "card", KeyScope: "card", ChangeRead: true, Tiers: uncarried, KeyName: key},
			want:      map[int]gatecore.TierShare{5: {Whole: true}},
			wantLines: []string{"gate test: --gate card runs tier5 whole, since the call or the tier keeps nothing carried"},
		},
		{
			name:      "AChangeThatCannotBeReadRunsTheTierWhole",
			facts:     gatecore.WatchPathsFacts{Gate: "darn-write", KeyScope: "own", Tiers: untouched, KeyName: key},
			want:      map[int]gatecore.TierShare{5: {Whole: true}},
			wantLines: []string{"gate test: --gate darn-write runs tier5 whole, since the task's change cannot be read to match against gate.tiers.<tier>.watch_paths"},
		},
		{
			name:  "AKeyOfScopeAllLeavesTheTierAsItIs",
			facts: gatecore.WatchPathsFacts{Gate: "release", KeyScope: "all", ChangeRead: true, Tiers: untouched, KeyName: key},
		},
		{
			name:  "ExplicitTargetsLeaveTheTierAsItIs",
			facts: gatecore.WatchPathsFacts{Gate: "darn-write", KeyScope: "own", HasTargets: true, ChangeRead: true, Tiers: untouched, KeyName: key},
		},
		{
			name:  "ACallWithoutAGateKeyLeavesTheTierAsItIs",
			facts: gatecore.WatchPathsFacts{KeyScope: "own", ChangeRead: true, Tiers: untouched, KeyName: key},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, lines := gatecore.WatchPathsShares(tt.facts)
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("WatchPathsShares() mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantLines, lines, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("WatchPathsShares() lines mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
