// parent_decide_test.go pins the parent step's decisions over hand-built facts, with no git, board or ledger file.

package runpusher

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const decideStep = "`git push` in /hub/main"

func TestDecideParentPush(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	owned := ownerBlocker(pushledger.Landing{Run: "moved", Tip: "tip-moved"}, "elsewhere", "moved", decideStep)
	const ownedReason = `the landed run moved is owned by machine "elsewhere"`
	const ownedWay = "run `lym adopt moved` on this machine, then run " + decideStep + ", or leave the run to its owner"
	dropped := blocker{commit: "tip-dropped", reason: "dropped reason", wayForward: "dropped way"}
	tests := []struct {
		name        string
		kind        TargetKind
		candidates  []pushCandidate
		wantTip     string
		wantReasons []string
		wantWays    []string
	}{
		{
			name: "TheNewestUnblockedTipIsPushed",
			candidates: []pushCandidate{
				{run: "one", tip: "tip-one", carried: true},
				{run: "two", tip: "tip-two", carried: true},
			},
			wantTip: "tip-two",
		},
		{
			name: "ALandingOriginHoldsIsLeftToItsSettle",
			candidates: []pushCandidate{
				{run: "one", tip: "tip-one", onOrigin: true},
				{run: "two", tip: "tip-two", carried: true},
			},
			wantTip: "tip-two",
		},
		{
			name:       "NothingIsPushedWhenOriginHoldsEveryTip",
			candidates: []pushCandidate{{run: "one", tip: "tip-one", onOrigin: true}},
		},
		{
			name: "AnOlderTipIsPushedWhileANewerRunOwnedElsewhereIsHeldBackOnThePrime",
			kind: KindLanding,
			candidates: []pushCandidate{
				{run: "one", tip: "tip-one", carried: true},
				{run: "moved", tip: "tip-moved", carried: true, blockedBy: []blocker{owned}},
			},
			wantTip:     "tip-one",
			wantReasons: []string{ownedReason},
			wantWays:    []string{ownedWay},
		},
		{
			name: "ABeamParentIsHeldBackWholeByARunOwnedElsewhere",
			candidates: []pushCandidate{
				{run: "member", tip: "tip-member", carried: true},
				{run: "moved", tip: "tip-moved", carried: true, blockedBy: []blocker{owned}},
			},
			wantReasons: []string{ownedReason},
			wantWays:    []string{ownedWay},
		},
		{
			name: "ABeamParentHoldsBackNoMoreThanADroppedLandingsCommit",
			candidates: []pushCandidate{
				{run: "member", tip: "tip-member", carried: true},
				{run: "later", tip: "tip-later", carried: true, blockedBy: []blocker{dropped}},
			},
			wantTip:     "tip-member",
			wantReasons: []string{dropped.reason},
			wantWays:    []string{dropped.wayForward},
		},
		{
			name: "ALandingCommitRemovedFromTheParentIsNotPushedAndNamesAMerge",
			candidates: []pushCandidate{
				{run: "one", tip: "tip-one"},
			},
			wantReasons: []string{"landing commit tip-one of run one was removed from the parent"},
			wantWays:    []string{"run `git merge --no-ff tip-one` in the parent's worktree, then run " + decideStep},
		},
		{
			name: "TwoCandidatesBlockedByOneCauseRecordItOnce",
			candidates: []pushCandidate{
				{run: "one", tip: "tip-one", carried: true, blockedBy: []blocker{dropped}},
				{run: "two", tip: "tip-two", carried: true, blockedBy: []blocker{dropped}},
			},
			wantReasons: []string{dropped.reason},
			wantWays:    []string{dropped.wayForward},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			held, tip := decideParentPush(tt.kind, decideStep, tt.candidates)

			if tip != tt.wantTip {
				t.Errorf("decideParentPush() tip = %q; want %q", tip, tt.wantTip)
			}
			if !slices.Equal(held.reasons, tt.wantReasons) || !slices.Equal(held.waysForward, tt.wantWays) {
				t.Errorf("decideParentPush() held = %q, %q; want %q, %q", held.reasons, held.waysForward, tt.wantReasons, tt.wantWays)
			}
		})
	}
}

func TestHoldWholeParentPush(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	unrecorded := []blocker{{commit: "tip-gap", reason: "gap reason", wayForward: "gap way"}}
	const ownedReason = `the parent is owned by machine "elsewhere"`
	const adoptRoot = "run `lym adopt root` on this machine, then run " + decideStep
	tests := []struct {
		name        string
		target      Target
		parentOwner string
		anyLanding  bool
		wantStop    bool
		wantReasons []string
		wantWays    []string
	}{
		{
			name:        "APrimeOwnedElsewhereHoldsEveryLandingAndAdoptsTheRoot",
			target:      Target{Kind: KindLanding},
			parentOwner: "elsewhere",
			anyLanding:  true,
			wantStop:    true,
			wantReasons: []string{ownedReason},
			wantWays:    []string{adoptRoot},
		},
		{
			name:        "ABeamPairOwnedElsewhereHoldsEveryLandingAndAdoptsItsSlug",
			target:      Target{Slug: "beam", Pair: true},
			parentOwner: "elsewhere",
			anyLanding:  true,
			wantStop:    true,
			wantReasons: []string{ownedReason},
			wantWays:    []string{"run `lym adopt beam` on this machine, then run " + decideStep},
		},
		{
			name:        "AParentOwnedElsewhereWithNoLandingRecordsTheOwnerAlone",
			target:      Target{Kind: KindLanding},
			parentOwner: "elsewhere",
			wantStop:    true,
			wantReasons: []string{ownedReason},
			wantWays:    []string{adoptRoot},
		},
		{
			name:        "WithNoLandingTheUnrecordedCommitsHoldThePush",
			target:      Target{Kind: KindLanding},
			wantStop:    true,
			wantReasons: []string{"gap reason"},
			wantWays:    []string{"gap way"},
		},
		{
			name:       "AStandingLandingOfAParentOwnedHereIsLeftToBeJudged",
			target:     Target{Kind: KindLanding},
			anyLanding: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			held, stop := holdWholeParentPush(tt.target, tt.parentOwner, decideStep, tt.anyLanding, unrecorded)

			if stop != tt.wantStop {
				t.Errorf("holdWholeParentPush() stop = %v; want %v", stop, tt.wantStop)
			}
			if !slices.Equal(held.reasons, tt.wantReasons) || !slices.Equal(held.waysForward, tt.wantWays) {
				t.Errorf("holdWholeParentPush() held = %q, %q; want %q, %q", held.reasons, held.waysForward, tt.wantReasons, tt.wantWays)
			}
		})
	}
}

func TestLandingAccounted(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entry := pushledger.Entry{
		Landings: []pushledger.Landing{{Run: "standing", Tip: "tip-standing"}},
		Dropped:  map[string]string{"dropped": "tip-dropped"},
	}
	tests := []struct {
		name string
		run  string
		want bool
	}{
		{"ARecordedRunIsAccountedFor", "standing", true},
		{"ADroppedRunIsAccountedFor", "dropped", true},
		{"ARunNeitherRecordedNorDroppedIsNot", "lost", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := landingAccounted(entry, tt.run); got != tt.want {
				t.Errorf("landingAccounted(%q) = %v; want %v", tt.run, got, tt.want)
			}
		})
	}
}
