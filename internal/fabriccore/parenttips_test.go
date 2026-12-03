// parenttips_test.go tests the fast-forward flow, the parent-tips flow and the verdict on each flow's end.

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

	t.Run("FastForward", func(t *testing.T) {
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
		recorded := with(func(f *fabriccore.FastForwardFacts) { f.RecordExists, f.OriginRead = true, false })
		dirty := with(func(f *fabriccore.FastForwardFacts) { f.Dirty, f.FastForward = true, false })
		rewritten := with(func(f *fabriccore.FastForwardFacts) { f.FastForward = false })
		pull := fabriccore.Action{Kind: fabriccore.ActionWeftPull, Path: "/weft", Guarded: true}
		reset := fabriccore.Action{Kind: fabriccore.ActionResetHard, SHA: "up", Expect: "head"}

		checkFlow(t, fabriccore.FastForwardRule, []flowRow{
			{"TheMergeRecordIsAskedFirst", fabriccore.Snapshot{}, read(fabriccore.PhasePreLock, fabriccore.FieldFastForwardRecord)},
			{"AMergeRecordRefuses", recorded, fabriccore.Answer{}},
			{"OriginIsAskedNext", with(func(f *fabriccore.FastForwardFacts) { f.OriginRead = false }),
				read(fabriccore.PhaseOrigin, fabriccore.FieldFastForwardOrigin)},
			{"ADirtyWorktreeRefuses", dirty, fabriccore.Answer{}},
			{"AHeadThatIsNoAncestorRefuses", rewritten, fabriccore.Answer{}},
			{"TheWeftPullThenTheResetAreListed", with(unchanged), fabriccore.Answer{Actions: []fabriccore.Action{pull, reset}}},
			{"SkipGitLeavesTheWeftPullOut", with(func(f *fabriccore.FastForwardFacts) { f.SkipGit = true }),
				fabriccore.Answer{Actions: []fabriccore.Action{reset}}},
			{"AFailedResetEndsTheFlow", with(unchanged, ranActions(true, pull, reset)...), fabriccore.Answer{}},
		})

		checkVerdicts(t, "Verdict_", fabriccore.FastForwardVerdict, []flowVerdictRow[fabriclayout.FastForwardRefusal]{
			{"MergeRecord", recorded, fabriclayout.FastForwardMergeInProgress},
			{"Dirty", dirty, fabriclayout.FastForwardDirty},
			{"NotAFastForward", rewritten, fabriclayout.FastForwardNotFastForward},
			{"Moved", with(unchanged, ranActions(false, pull, reset)...), ""},
		})
	})

	t.Run("ParentTips", func(t *testing.T) {
		t.Parallel()

		apart := fabriccore.ParentTipFacts{TipsRead: true, Local: "local", Upstream: "up", HasUpstream: true}
		with := func(change func(*fabriccore.ParentTipFacts)) fabriccore.Snapshot {
			facts := apart
			change(&facts)
			return fabriccore.Snapshot{ParentTips: facts}
		}
		noUpstream := with(func(f *fabriccore.ParentTipFacts) { f.Upstream, f.HasUpstream = "", false })
		equal := with(func(f *fabriccore.ParentTipFacts) { f.Upstream = "local" })
		behind := with(func(f *fabriccore.ParentTipFacts) { f.BehindRead, f.Behind = true, true })
		ahead := with(func(f *fabriccore.ParentTipFacts) { f.BehindRead, f.AheadRead, f.Ahead = true, true, true })
		diverged := with(func(f *fabriccore.ParentTipFacts) { f.BehindRead, f.AheadRead = true, true })

		checkFlow(t, fabriccore.ParentTipsRule, []flowRow{
			{"TheTipsAreAskedFirstWithNoFetch", fabriccore.Snapshot{}, read(fabriccore.PhasePreLock, fabriccore.FieldParentTips)},
			{"AFetchingReadAsksOrigin", fabriccore.Snapshot{ParentTips: fabriccore.ParentTipFacts{Fetch: true}},
				read(fabriccore.PhaseOrigin, fabriccore.FieldParentTips)},
			{"NoUpstreamAsksNothingMore", noUpstream, fabriccore.Answer{}},
			{"EqualTipsAskNothingMore", equal, fabriccore.Answer{}},
			{"BehindIsAskedNext", with(func(*fabriccore.ParentTipFacts) {}), read(fabriccore.PhasePreLock, fabriccore.FieldParentTipBehind)},
			{"ABehindTipAsksNothingMore", behind, fabriccore.Answer{}},
			{"AheadIsAskedWhenLocalIsNoAncestor", with(func(f *fabriccore.ParentTipFacts) { f.BehindRead = true }),
				read(fabriccore.PhasePreLock, fabriccore.FieldParentTipAhead)},
			{"BothAncestryReadsEndTheFlow", diverged, fabriccore.Answer{}},
		})

		checkVerdicts(t, "Verdict_", fabriccore.ParentTipsVerdict, []flowVerdictRow[fabriclayout.ParentRelation]{
			{"NoUpstream", noUpstream, fabriclayout.ParentNoUpstream},
			{"Equal", equal, fabriclayout.ParentEqual},
			{"Behind", behind, fabriclayout.ParentBehind},
			{"Ahead", ahead, fabriclayout.ParentAhead},
			{"Diverged", diverged, fabriclayout.ParentDiverged},
		})
	})
}
