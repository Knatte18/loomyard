// taskbranchdiscard_test.go tests both halves of the discard flow, its job and what it returns.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDiscardFlows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// An archive tag names its tip by the first twelve characters, so these are that long.
	const (
		localSHA  = "local0000000"
		originSHA = "origin000000"
		localTag  = "archive/run/local0000000"
		originTag = "archive/run/origin000000"
	)
	facts := func(change func(*fabriccore.DiscardFacts)) fabriccore.DiscardFacts {
		f := fabriccore.DiscardFacts{
			Slug: "run", Rerun: "again", Worktree: "/prime", Branch: "task",
			LocalTip: localSHA, HasOrigin: true, OriginTip: originSHA,
		}
		if change != nil {
			change(&f)
		}
		return f
	}
	at := func(phase fabriccore.Phase, f fabriccore.DiscardFacts, outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		return fabriccore.Snapshot{Phases: []fabriccore.Phase{phase}, Discard: f, Outcomes: outcomes}
	}
	tag := func(name, sha string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionTag, Store: fabriccore.StoreCode, Ref: name, SHA: sha}
	}
	push := func(name, sha string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionTagPush, Store: fabriccore.StoreCode, Ref: name, SHA: sha}
	}
	deleteLocal := fabriccore.Action{
		Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreCode, Ref: "task",
		Owner: fabriccore.OwnedPairCode, Dirt: fabriccore.DirtyArchived, Tag: localTag,
	}
	// deleteOrigin is the delete on origin under the archive tag that covers origin's tip.
	deleteOrigin := func(covering string) fabriccore.Action {
		return fabriccore.Action{
			Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreCode, Origin: true, Ref: "task", Expect: originSHA,
			Owner: fabriccore.OwnedPairCode, Dirt: fabriccore.DirtyArchived, Tag: covering,
		}
	}
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }

	noLocal := facts(func(f *fabriccore.DiscardFacts) { f.LocalTip = "" })
	noLocalRead := facts(func(f *fabriccore.DiscardFacts) { f.LocalTip, f.OriginBranchRead = "", true })
	checkFlow(t, fabriccore.DiscardRule, []flowRow{
		{"TheBranchIsReadUnderTheLock", fabriccore.Snapshot{}, read(fabriccore.PhaseUnderLock, fabriccore.FieldDiscardBranch)},
		{"OriginsNameIsAskedWithNoLocalTip", at(fabriccore.PhaseUnderLock, noLocal), read(fabriccore.PhaseOrigin, fabriccore.FieldDiscardOriginBranch)},
		{"NoLocalTipListsNothing", at(fabriccore.PhaseUnderLock, noLocalRead), fabriccore.Answer{}},
		{"TheLocalTagComesBeforeTheDelete", at(fabriccore.PhaseUnderLock, facts(nil)), list(tag(localTag, localSHA), deleteLocal)},
		{"AFailedTagEndsTheFlow", at(fabriccore.PhaseUnderLock, facts(nil), ranActions(true, tag(localTag, localSHA))...), fabriccore.Answer{}},
		{"AfterTheDeleteTheHalfIsDone", at(fabriccore.PhaseUnderLock, facts(nil), ranActions(false, tag(localTag, localSHA), deleteLocal)...), fabriccore.Answer{}},
	})

	ancestry := read(fabriccore.PhaseOrigin, fabriccore.FieldDiscardAncestry)
	diverged := facts(func(f *fabriccore.DiscardFacts) { f.LocalInOriginRead, f.OriginInLocalRead = true, true })
	divergedActions := []fabriccore.Action{
		tag(localTag, localSHA), push(localTag, localSHA),
		tag(originTag, originSHA), push(originTag, originSHA),
		deleteOrigin(originTag),
	}
	atOrigin := func(f fabriccore.DiscardFacts, outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		return at(fabriccore.PhaseOrigin, f, outcomes...)
	}
	checkFlow(t, fabriccore.DiscardOriginRule, []flowRow{
		{"OriginIsReadFirst", fabriccore.Snapshot{}, read(fabriccore.PhaseOrigin, fabriccore.FieldDiscardOrigin)},
		{"NeitherTipDoesNothing", atOrigin(facts(func(f *fabriccore.DiscardFacts) { f.LocalTip, f.OriginTip = "", "" })), fabriccore.Answer{}},
		{"AnAbsentOriginTipTagsTheLocalOneWithNoDelete", atOrigin(facts(func(f *fabriccore.DiscardFacts) { f.OriginTip = "" })),
			list(tag(localTag, localSHA), push(localTag, localSHA))},
		{"AnAbsentLocalTipTagsOrigins", atOrigin(noLocal), list(tag(originTag, originSHA), push(originTag, originSHA), deleteOrigin(originTag))},
		{"WhetherOriginHoldsTheLocalTipIsAsked", atOrigin(facts(nil)), ancestry},
		{"ALocalTipInOriginsTagsOriginsAlone", atOrigin(facts(func(f *fabriccore.DiscardFacts) { f.LocalInOriginRead, f.LocalInOrigin = true, true })),
			list(tag(originTag, originSHA), push(originTag, originSHA), deleteOrigin(originTag))},
		{"TheOtherContainmentIsAskedNext", atOrigin(facts(func(f *fabriccore.DiscardFacts) { f.LocalInOriginRead = true })), ancestry},
		{"AnOriginTipInTheLocalOneTagsTheLocalAloneAndDeletesUnderIt", atOrigin(facts(func(f *fabriccore.DiscardFacts) {
			f.LocalInOriginRead, f.OriginInLocalRead, f.OriginInLocal = true, true, true
		})), list(tag(localTag, localSHA), push(localTag, localSHA), deleteOrigin(localTag))},
		{"DivergedTipsAreBothTaggedBeforeTheDelete", atOrigin(diverged), list(divergedActions...)},
		{"AFailedPushEndsTheFlowWithNoDelete", atOrigin(diverged, ranActions(true, divergedActions[:2]...)...), fabriccore.Answer{}},
	})

	t.Run("TheJobCarriesTheDiscardsFacts", func(t *testing.T) {
		t.Parallel()
		want := fabriccore.TeardownJob{
			Kind: fabriccore.TeardownKindDiscard, Slug: "run", Worktree: "/prime", WarpBranch: "task", TaskTip: localSHA, Rerun: "again",
		}
		if got := fabriccore.DiscardJob(at(fabriccore.PhaseUnderLock, facts(nil))); !reflect.DeepEqual(got, want) {
			t.Errorf("DiscardJob() = %+v; want %+v", got, want)
		}
		named := facts(func(f *fabriccore.DiscardFacts) { f.LocalTip, f.OriginBranch = "", "old-prefix/run" })
		if got := fabriccore.DiscardJob(at(fabriccore.PhaseOrigin, named)); got.WarpBranch != "old-prefix/run" || got.TaskTip != "" {
			t.Errorf("DiscardJob() = %+v; want the branch origin names and no task tip", got)
		}
	})

	verdicts := []struct {
		name     string
		outcomes []fabriccore.Outcome
		want     fabriccore.DiscardOutcome
	}{
		{"LocalHalf", ranActions(false, tag(localTag, localSHA), deleteLocal),
			fabriccore.DiscardOutcome{ArchiveTags: []string{localTag}, LocalDeleted: true}},
		{"BothTagsInOrderAndOriginDeleted", ranActions(false, divergedActions...),
			fabriccore.DiscardOutcome{ArchiveTags: []string{localTag, originTag}, OriginDeleted: true}},
		{"FailedLocalTag", ranActions(true, tag(localTag, localSHA)), fabriccore.DiscardOutcome{ArchiveFailed: true}},
		{"FailedPush", ranActions(true, tag(localTag, localSHA), push(localTag, localSHA)),
			fabriccore.DiscardOutcome{ArchiveTags: []string{localTag}, ArchiveFailed: true}},
		{"FailedOriginDelete", ranActions(true, tag(originTag, originSHA), push(originTag, originSHA), deleteOrigin(originTag)),
			fabriccore.DiscardOutcome{ArchiveTags: []string{originTag}}},
		{"NothingRun", nil, fabriccore.DiscardOutcome{}},
	}
	for _, tt := range verdicts {
		t.Run("Verdict_"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.DiscardVerdict(fabriccore.Snapshot{Outcomes: tt.outcomes}); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DiscardVerdict() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
