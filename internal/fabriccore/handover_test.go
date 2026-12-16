// handover_test.go tests the hand-over flow and what it returns.

package fabriccore_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHandOverFlows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// An archived tip names its tag by its first twelve characters, so these are that long.
	const (
		owedSHA  = "tip000000000"
		mergeSHA = "merge0000000"
	)

	// The owed tip's facts of an origin that lags the tip.
	lagging := fabriccore.OwedTipFacts{
		Read: true, HasUpstream: true, Tip: owedSHA, CodeBranch: "task", OriginTip: "old", Held: true,
		HoldsRead: true, LagsRead: true, OriginLags: true,
	}
	owed := func(change func(*fabriccore.OwedTipFacts)) fabriccore.OwedTipFacts {
		facts := lagging
		change(&facts)
		return facts
	}
	absent := owed(func(o *fabriccore.OwedTipFacts) { o.OriginTip, o.HoldsRead, o.LagsRead = "", false, false })
	named := func(from fabriccore.OwedTipFacts, hasUpstream bool, tip string) fabriccore.OwedTipFacts {
		from.NamedRead, from.NamedHasUpstream, from.Named = true, hasUpstream, tip
		return from
	}
	nothingOwed := fabriccore.OwedTipFacts{Read: true}

	pairOnly := fabriccore.HandOverFacts{
		Slug: "run", Machine: "oslo", At: "then", PairDir: "/pair", PairRecordsDir: "/pair-weft", Owed: nothingOwed,
	}
	at := func(facts fabriccore.HandOverFacts, outcomes []fabriccore.Outcome) fabriccore.Snapshot {
		return fabriccore.Snapshot{Phases: []fabriccore.Phase{fabriccore.PhaseUnderLock}, HandOver: facts, Outcomes: outcomes}
	}
	withOwed := func(o fabriccore.OwedTipFacts) fabriccore.HandOverFacts {
		facts := pairOnly
		facts.Owed = o
		return facts
	}

	move := func(sha, expect string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionRefMove, Store: fabriccore.StoreCode, Origin: true, Ref: "task", SHA: sha, Expect: expect}
	}
	create := fabriccore.Action{Kind: fabriccore.ActionRefCreate, Store: fabriccore.StoreCode, Origin: true, Ref: "task", SHA: owedSHA}
	givenUpTag := fabriccore.Action{Kind: fabriccore.ActionOwnerTag, Path: "/pair", Ref: "archive-owner/run/tip000000000", SHA: owedSHA, Message: "code"}
	deleteBranch := fabriccore.Action{
		Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreCode, Origin: true, Ref: "task", Expect: owedSHA,
		Owner: fabriccore.OwnedPairCode, Dirt: fabriccore.DirtyArchived, Tag: "archive-owner/run/tip000000000",
	}
	archive := func(dir, side string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionOwnerArchive, Path: dir, Ref: "run", Message: side, CommitUncommitted: true}
	}
	pairArchives := []fabriccore.Action{archive("/pair", "code"), archive("/pair-weft", "records")}
	primeArchive := fabriccore.Action{Kind: fabriccore.ActionOwnerArchive, Path: "/prime-weft", Ref: "run", Message: "records"}
	parentTag := fabriccore.Action{Kind: fabriccore.ActionOwnerTag, Path: "/parent", Ref: "archive-owner/run/merge0000000", SHA: mergeSHA, Message: "parent"}
	parentReset := fabriccore.Action{Kind: fabriccore.ActionParentReset, Path: "/parent", SHA: "up", Ref: "archive-owner/run/merge0000000"}
	mark := fabriccore.Action{Kind: fabriccore.ActionHandOverMarkWrite, Slug: "run", Ref: "oslo", Message: "then"}
	notice := func(line string) fabriccore.Answer {
		return fabriccore.Answer{Actions: []fabriccore.Action{{Kind: fabriccore.ActionNoticePost, Message: line, Ref: "hand-over/run", Slug: "run"}, mark}}
	}
	const handedOver = "the run run was handed over to machine oslo: its processes ended here and its local tips are archived"
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }

	archived := ranActions(false, pairArchives...)
	parent := func(change func(*fabriccore.ParentAheadFacts)) fabriccore.HandOverFacts {
		facts := pairOnly
		facts.ParentDir = "/parent"
		facts.Parent = fabriccore.ParentAheadFacts{
			Read: true, Branch: "main", Tip: mergeSHA, HasUpstream: true, Upstream: "up",
			Ahead: []string{mergeSHA, "own"}, Own: []string{"own"}, ParentsRead: true, Parents: 2,
		}
		if change != nil {
			change(&facts.Parent)
		}
		return facts
	}
	ownMerge := list(parentTag, parentReset)
	ancestry := read(fabriccore.PhaseOrigin, fabriccore.FieldOwedTipAncestry)
	archiving := list(pairArchives...)
	reread := read(fabriccore.PhaseOrigin, fabriccore.FieldOwedTipNamed)
	readParent := read(fabriccore.PhaseUnderLock, fabriccore.FieldParentAhead)
	primeOnly := fabriccore.HandOverFacts{Slug: "run", Machine: "oslo", At: "then", PrimeRecordsDir: "/prime-weft"}
	// taggedArchives are the pair's archives, which pushed the tags t1 and t2.
	taggedArchives := ranActions(false, pairArchives...)
	taggedArchives[0].Produced.Tag, taggedArchives[1].Produced.Tag = "t1", "t2"
	dropped := pairOnly
	dropped.DroppedIntents = []string{"pause intent", "cancel intent"}
	review := pairOnly
	review.Review = true
	noticePosted := fabriccore.Action{Kind: fabriccore.ActionNoticePost}
	unread := pairOnly
	unread.Owed = fabriccore.OwedTipFacts{}
	unreadParent := parent(nil)
	unreadParent.Parent = fabriccore.ParentAheadFacts{}
	parentWithoutPair := primeOnly
	parentWithoutPair.ParentDir = "/parent"

	checkFlow(t, fabriccore.HandOverRule, []flowRow{
		{"TheTeardownLockComesFirst", fabriccore.Snapshot{}, fabriccore.Answer{Phase: fabriccore.PhaseUnderLock}},
		{"TheOwedTipIsRead", at(unread, nil), read(fabriccore.PhaseUnderLock, fabriccore.FieldOwedTip)},
		{"NoUpstreamPushesNothing", at(withOwed(nothingOwed), nil), archiving},
		{"NoNamedTipPushesNothing", at(withOwed(owed(func(o *fabriccore.OwedTipFacts) { o.Tip = "" })), nil), archiving},
		{"OriginAtTheTipPushesNothing", at(withOwed(owed(func(o *fabriccore.OwedTipFacts) { o.OriginTip = owedSHA })), nil), archiving},
		{"ATipThisRepositoryLacksPushesNothing", at(withOwed(owed(func(o *fabriccore.OwedTipFacts) { o.Held = false })), nil), archiving},
		{"AnAbsentOriginBranchIsCreated", at(withOwed(absent), nil), list(create)},
		{"WhetherOriginHoldsTheTipIsRead", at(withOwed(owed(func(o *fabriccore.OwedTipFacts) { o.HoldsRead, o.LagsRead = false, false })), nil), ancestry},
		{"OriginHoldingTheTipPushesNothing", at(withOwed(owed(func(o *fabriccore.OwedTipFacts) { o.OriginHolds, o.LagsRead = true, false })), nil), archiving},
		{"WhetherOriginLagsIsReadNext", at(withOwed(owed(func(o *fabriccore.OwedTipFacts) { o.LagsRead = false })), nil), ancestry},
		{"ADivergedOriginPushesNothing", at(withOwed(owed(func(o *fabriccore.OwedTipFacts) { o.OriginLags = false })), nil), archiving},
		{"ALaggingOriginIsMovedUnderTheLease", at(withOwed(lagging), nil), list(move(owedSHA, "old"))},
		{"AfterThePushTheRecordsAreReadAgain", at(withOwed(lagging), ranActions(false, move(owedSHA, "old"))), reread},
		{"NoUpstreamAfterThePushLeavesOrigin", at(withOwed(named(lagging, false, "")), ranActions(false, move(owedSHA, "old"))), archiving},
		{"ATipStillNamedStands", at(withOwed(named(lagging, true, owedSHA)), ranActions(false, move(owedSHA, "old"))), archiving},
		{"AGivenUpCreatedBranchIsTaggedBeforeItsDelete", at(withOwed(named(absent, true, "old")), ranActions(false, create)), list(givenUpTag, deleteBranch)},
		{"ADeletedBranchIsFollowedByTheArchives", at(withOwed(named(absent, true, "old")), ranActions(false, create, givenUpTag, deleteBranch)), archiving},
		{"AGivenUpMoveIsMovedBack", at(withOwed(named(lagging, true, "old")), ranActions(false, move(owedSHA, "old"))), list(move("old", owedSHA))},
		{"AMovedBackBranchIsFollowedByTheArchives", at(withOwed(named(lagging, true, "old")), ranActions(false, move(owedSHA, "old"), move("old", owedSHA))), archiving},
		{"ThePairsSidesAreArchivedWithTheirUncommittedFiles", at(pairOnly, nil), archiving},
		{"AReviewPairsSidesAreNotArchived", at(review, nil),
			notice("the run run was handed over to machine oslo: its processes ended here and its local tips stay on this machine")},
		{"TheParentIsReadAfterThePairsArchives", at(unreadParent, archived), readParent},
		{"NoParentTipIsLeftAlone", at(parent(func(p *fabriccore.ParentAheadFacts) { p.Tip = "" }), archived), notice(handedOver)},
		{"NoParentUpstreamIsLeftAlone", at(parent(func(p *fabriccore.ParentAheadFacts) { p.HasUpstream = false }), archived), notice(handedOver)},
		{"AParentAtItsUpstreamIsLeftAlone", at(parent(func(p *fabriccore.ParentAheadFacts) { p.Upstream = mergeSHA }), archived), notice(handedOver)},
		{"NothingBeyondTheUpstreamIsLeftAlone", at(parent(func(p *fabriccore.ParentAheadFacts) { p.Ahead = nil }), archived), notice(handedOver)},
		{"OnlyThePairsCommitsAreTaggedThenReset", at(parent(func(p *fabriccore.ParentAheadFacts) { p.Own = []string{mergeSHA, "own"} }), archived), ownMerge},
		{"OneForeignCommitsParentsAreRead", at(parent(func(p *fabriccore.ParentAheadFacts) { p.ParentsRead = false }), archived), readParent},
		{"OneMergeTipIsReset", at(parent(nil), archived), ownMerge},
		{"OneNonMergeTipIsLeftAlone", at(parent(func(p *fabriccore.ParentAheadFacts) { p.Parents = 1 }), archived), notice(handedOver)},
		{"AForeignMergeThatIsNotTheTipIsLeftAlone", at(parent(func(p *fabriccore.ParentAheadFacts) { p.Tip = "later" }), archived), notice(handedOver)},
		{"TwoForeignCommitsAreLeftAlone", at(parent(func(p *fabriccore.ParentAheadFacts) { p.Own = nil }), archived), notice(handedOver)},
		{"AnotherRunsLandingThePairMergedInIsLeftAlone", at(parent(func(p *fabriccore.ParentAheadFacts) {
			p.Own, p.OtherLandings = []string{mergeSHA, "own"}, []string{mergeSHA}
		}), archived), notice(handedOver)},
		{"AParentWithNoPairReadsNoParentFact", at(parentWithoutPair, nil), list(primeArchive)},
		{"ThePrimesRecordsAreArchivedWithNoPair", at(primeOnly, nil), list(primeArchive)},
		{"TheNoticeIsPostedBeforeTheMark", at(pairOnly, archived), notice(handedOver)},
		{"TheNoticeNamesTheTags", at(pairOnly, taggedArchives), notice(handedOver + " under t1, t2")},
		{"TheNoticeNamesTheDroppedIntents", at(dropped, taggedArchives),
			notice(handedOver + " under t1, t2; its pause intent and cancel intent never reached origin, so repeat each on machine oslo")},
		{"AfterTheMarkTheFlowIsDone", at(pairOnly, append(slices.Clone(archived), ranActions(false, noticePosted, mark)...)), fabriccore.Answer{}},
	})

	failures := []struct {
		name    string
		facts   fabriccore.HandOverFacts
		actions []fabriccore.Action
		want    fabriccore.HandOverOutcome
	}{
		{"Create", withOwed(absent), []fabriccore.Action{create}, fabriccore.HandOverOutcome{
			Stop:       "create origin's code branch task at the owed tip tip000000000",
			WayForward: "way forward: the next rejected push of the run hands it over again",
		}},
		{"Move", withOwed(lagging), []fabriccore.Action{move(owedSHA, "old")}, fabriccore.HandOverOutcome{
			Stop:          "origin's code branch task moved during the hand-over, so the owed tip tip000000000 was not pushed",
			WayForward:    "way forward: the next rejected push of the run hands it over again",
			LostLeaseOnly: true,
		}},
		{"GivenUpTag", withOwed(named(absent, true, "old")), []fabriccore.Action{create, givenUpTag},
			fabriccore.HandOverOutcome{Stop: "delete origin's code branch task the given-up tip tip000000000 created"}},
		{"Delete", withOwed(named(absent, true, "old")), []fabriccore.Action{create, givenUpTag, deleteBranch},
			fabriccore.HandOverOutcome{Stop: "delete origin's code branch task the given-up tip tip000000000 created"}},
		{"MoveBack", withOwed(named(lagging, true, "old")), []fabriccore.Action{move(owedSHA, "old"), move("old", owedSHA)},
			fabriccore.HandOverOutcome{Stop: "move origin's code branch task back off the given-up tip tip000000000"}},
		{"PairArchive", pairOnly, pairArchives[:1], fabriccore.HandOverOutcome{Stop: "pair run", ArchiveFailed: true}},
		{"ParentTag", parent(nil), []fabriccore.Action{parentTag}, fabriccore.HandOverOutcome{Stop: "parent of run", ArchiveFailed: true}},
		{"ParentReset", parent(nil), []fabriccore.Action{parentTag, parentReset}, fabriccore.HandOverOutcome{Stop: "parent of run", ArchiveFailed: true}},
		{"PrimeArchive", primeOnly, []fabriccore.Action{primeArchive}, fabriccore.HandOverOutcome{Stop: "prime records of run", ArchiveFailed: true}},
		{"MarkWrite", pairOnly, []fabriccore.Action{noticePosted, mark}, fabriccore.HandOverOutcome{}},
	}
	for _, tt := range failures {
		t.Run("Failed_"+tt.name, func(t *testing.T) {
			t.Parallel()
			snapshot := at(tt.facts, ranActions(true, tt.actions...))
			if got := fabriccore.HandOverRule(snapshot); !reflect.DeepEqual(got, fabriccore.Answer{}) {
				t.Errorf("HandOverRule() = %+v; want the flow ended with no mark", got)
			}
			if got := fabriccore.HandOverVerdict(snapshot); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("HandOverVerdict() = %+v; want %+v", got, tt.want)
			}
		})
	}

	t.Run("AStandingTipIsReportedPushedBesideTheTags", func(t *testing.T) {
		t.Parallel()
		facts := withOwed(named(lagging, true, owedSHA))
		want := fabriccore.HandOverOutcome{Tags: []string{"t1", "t2"}, TipPushed: true}
		if got := fabriccore.HandOverVerdict(at(facts, taggedArchives)); !reflect.DeepEqual(got, want) {
			t.Errorf("HandOverVerdict() = %+v; want %+v", got, want)
		}
	})
}
