// parenttips_test.go tests the fast-forward and parent-tips flows and the verdicts on their ends.

package fabriccore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFastForwardAndParentTips(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	ready := fabriccore.FastForwardFacts{
		WeftPath: "/weft", RecordRead: true, OriginRead: true, Upstream: "up", Head: "head", FastForward: true,
	}
	with := func(change func(*fabriccore.FastForwardFacts), outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		facts := ready
		change(&facts)
		return fabriccore.Snapshot{FastForward: facts, Outcomes: outcomes}
	}
	unchanged := func(*fabriccore.FastForwardFacts) {}
	pull := fabriccore.Action{Kind: fabriccore.ActionWeftPull, Path: "/weft", Guarded: true}
	forward := fabriccore.Action{Kind: fabriccore.ActionCodeFastForward, SHA: "up", Expect: "head"}

	checkFlowEnds(t, fabriccore.FastForwardRule, fabriccore.FastForwardVerdict, []flowEndRow[fabriclayout.FastForwardRefusal]{
		{"AMergeRecordRefuses", with(func(f *fabriccore.FastForwardFacts) { f.RecordExists, f.OriginRead = true, false }), fabriccore.Answer{},
			fabriclayout.FastForwardMergeInProgress},
		{"ADirtyWorktreeRefuses", with(func(f *fabriccore.FastForwardFacts) { f.Dirty = true }), fabriccore.Answer{}, fabriclayout.FastForwardDirty},
		{"AHeadThatIsNoAncestorRefuses", with(func(f *fabriccore.FastForwardFacts) { f.FastForward = false }), fabriccore.Answer{},
			fabriclayout.FastForwardNotFastForward},
		{"TheWeftPullThenTheFastForwardAreListed", with(unchanged), fabriccore.Answer{Actions: []fabriccore.Action{pull, forward}}, ""},
		{"SkipGitLeavesTheWeftPullOut", with(func(f *fabriccore.FastForwardFacts) { f.SkipGit = true }),
			fabriccore.Answer{Actions: []fabriccore.Action{forward}}, ""},
		{"TheFastForwardEndsTheFlow", with(unchanged, ranActions(false, pull, forward)...), fabriccore.Answer{}, ""},
	})

	t.Run("ParentTips", func(t *testing.T) {
		t.Parallel()
		tips := func(change func(*fabriccore.ParentTipFacts)) fabriccore.Snapshot {
			facts := fabriccore.ParentTipFacts{TipsRead: true, Local: "local", Upstream: "up", HasUpstream: true}
			change(&facts)
			return fabriccore.Snapshot{ParentTips: facts}
		}
		done := fabriccore.Answer{}

		checkFlowEnds(t, fabriccore.ParentTipsRule, fabriccore.ParentTipsVerdict, []flowEndRow[fabriclayout.ParentRelation]{
			{"NoUpstream", tips(func(f *fabriccore.ParentTipFacts) { f.HasUpstream, f.Upstream = false, "" }), done, fabriclayout.ParentNoUpstream},
			{"Equal", tips(func(f *fabriccore.ParentTipFacts) { f.Upstream = f.Local }), done, fabriclayout.ParentEqual},
			{"Behind", tips(func(f *fabriccore.ParentTipFacts) { f.BehindRead, f.Behind = true, true }), done, fabriclayout.ParentBehind},
			{"Ahead", tips(func(f *fabriccore.ParentTipFacts) { f.BehindRead, f.AheadRead, f.Ahead = true, true, true }), done,
				fabriclayout.ParentAhead},
			{"Diverged", tips(func(f *fabriccore.ParentTipFacts) { f.BehindRead, f.AheadRead = true, true }), done, fabriclayout.ParentDiverged},
			{"AheadIsAskedOfATipThatIsNotBehind", tips(func(f *fabriccore.ParentTipFacts) { f.BehindRead = true }),
				read(fabriccore.PhasePreLock, fabriccore.FieldParentTipAhead), ""},
		})
	})
}
