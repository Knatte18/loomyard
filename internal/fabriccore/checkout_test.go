// checkout_test.go tests the flow of a checkout, the verdict it ends in and the paths a checkout reports.

package fabriccore_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCheckoutFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("failed")
	allFields := []fabriccore.Field{
		fabriccore.FieldCheckoutGuards, fabriccore.FieldCheckoutTarget, fabriccore.FieldCheckoutBranches,
	}
	// upTo is the snapshot of a checkout that has made the first reads, as change leaves its facts.
	upTo := func(reads int, change func(*fabriccore.CheckoutFacts), outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		facts := fabriccore.CheckoutFacts{Branch: "next", CodeBranch: "trunk", RecordsBranch: "trunk-weft", Read: map[fabriccore.Field]bool{}}
		for _, field := range allFields[:reads] {
			facts.Read[field] = true
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{Checkout: facts, Outcomes: outcomes}
	}
	refusal := func(reason, wayForward string) fabriccore.Answer {
		return fabriccore.Answer{Refusal: &fabriccore.Refusal{Reason: reason, WayForward: wayForward}}
	}
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	done := fabriccore.Answer{}

	codeTo := fabriccore.Action{Kind: fabriccore.ActionCodeSwitch, Ref: "next"}
	recordsTo := fabriccore.Action{Kind: fabriccore.ActionRecordsSwitch, Ref: "next"}
	wire := fabriccore.Action{Kind: fabriccore.ActionJunctionWire}
	refresh := fabriccore.Action{Kind: fabriccore.ActionCorrespondenceRefresh}
	codeBack := fabriccore.Action{Kind: fabriccore.ActionCodeSwitch, Ref: "trunk", Undo: true}
	recordsBack := fabriccore.Action{Kind: fabriccore.ActionRecordsSwitch, Ref: "trunk-weft", Undo: true}
	drop := fabriccore.Action{
		Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreRecords, Ref: "next-weft",
		Owner: fabriccore.OwnedManaged, Dirt: fabriccore.DirtyCheckedOut, Undo: true,
	}

	recordsFailed := ranActions(true, codeTo, recordsTo)
	wireFailed := ranActions(true, codeTo, recordsTo, wire)
	// created marks the forward records switch of outcomes as one that forked or adopted its branch.
	created := func(outcomes ...fabriccore.Outcome) []fabriccore.Outcome {
		outcomes = append([]fabriccore.Outcome{}, outcomes...)
		outcomes[1].Produced.Created = true
		return outcomes
	}
	detached := func(facts *fabriccore.CheckoutFacts) { facts.RecordsBranch = "" }

	checkFlow(t, fabriccore.CheckoutRule, []flowRow{
		{"AsksTheGuards", upTo(0, nil), read(fabriccore.PhasePreLock, fabriccore.FieldCheckoutGuards)},
		{"EmptyMarkerFirst", upTo(1, func(f *fabriccore.CheckoutFacts) {
			f.EmptyMarker, f.MoveRecord = errors.New("empty marker"), errors.New("move record")
		}), refusal("empty marker", "")},
		{"MoveRecord", upTo(1, func(f *fabriccore.CheckoutFacts) {
			f.MoveRecord, f.MergeBlocked = errors.New("move record"), true
		}), refusal("move record", "")},
		{"MoveRecordReadFailed", upTo(1, func(f *fabriccore.CheckoutFacts) { f.MoveRecordErr = failure }), done},
		{"MergeReadFailed", upTo(1, func(f *fabriccore.CheckoutFacts) { f.MergeErr = failure }), done},
		{"MergeInProgress", upTo(1, func(f *fabriccore.CheckoutFacts) { f.MergeBlocked, f.RecordsDirty = true, true }),
			refusal("a merge is in progress", `run "lym fabric merge --continue" or "lym fabric merge --abort" first`)},
		{"DirtyReadFailed", upTo(1, func(f *fabriccore.CheckoutFacts) { f.DirtyErr = failure }), done},
		{"RecordsDirty", upTo(1, func(f *fabriccore.CheckoutFacts) { f.RecordsDirty = true }),
			refusal("weft worktree has uncommitted changes", "stash or commit before checkout")},
		{"AsksTheTarget", upTo(1, nil), read(fabriccore.PhasePreLock, fabriccore.FieldCheckoutTarget)},
		{"AnotherAnchor", upTo(2, func(f *fabriccore.CheckoutFacts) { f.AnchorRefusal = errors.New("another anchor") }),
			refusal("another anchor", "")},
		{"TargetReadFailed", upTo(2, func(f *fabriccore.CheckoutFacts) { f.TargetErr = failure }), done},
		{"AsksTheBranches", upTo(2, nil), read(fabriccore.PhasePreLock, fabriccore.FieldCheckoutBranches)},
		{"CodeBranchReadFailed", upTo(3, func(f *fabriccore.CheckoutFacts) { f.CodeBranchErr = failure }), done},

		{"Switches", upTo(3, nil), list(codeTo, recordsTo, wire, refresh)},
		{"Switched", upTo(3, nil, ranActions(false, codeTo, recordsTo, wire, refresh)...), done},
		{"CodeSwitchFailed", upTo(3, nil, ranActions(true, codeTo)...), done},
		{"RefreshFailedLeavesTheSwitch", upTo(3, nil, created(ranActions(true, codeTo, recordsTo, wire, refresh)...)...), done},
		{"RecordsSwitchFailed", upTo(3, nil, recordsFailed...), list(codeBack, recordsBack)},
		{"RecordsSwitchFailedAfterAdoption", upTo(3, nil, created(recordsFailed...)...), list(codeBack, recordsBack, drop)},
		{"WiringFailed", upTo(3, nil, wireFailed...), list(codeBack, recordsBack)},
		{"WiringFailedWithACreatedBranch", upTo(3, nil, created(wireFailed...)...), list(codeBack, recordsBack, drop)},
		{"DetachedRecordsWorktree", upTo(3, detached, wireFailed...), list(codeBack)},
		{"DetachedRecordsWorktreeWithACreatedBranch", upTo(3, detached, created(wireFailed...)...), list(codeBack, drop)},
		{"FailedSwitchBackIsReadPast", upTo(3, nil, created(append(ranActions(true, codeTo, recordsTo), ranActions(true, codeBack)...)...)...),
			list(recordsBack, drop)},
		{"RolledBack", upTo(3, nil, created(append(ranActions(true, codeTo, recordsTo), ranActions(false, codeBack, recordsBack, drop)...)...)...),
			done},
	})

	type verdict struct{ Regenerate, RefreshFailed bool }
	verdictOf := func(snapshot fabriccore.Snapshot) verdict {
		regenerate, refreshFailed := fabriccore.CheckoutVerdict(snapshot)
		return verdict{regenerate, refreshFailed}
	}
	checkVerdicts(t, "Verdict", verdictOf, []flowVerdictRow[verdict]{
		{"Refused", upTo(1, func(f *fabriccore.CheckoutFacts) { f.RecordsDirty = true }), verdict{}},
		{"CodeBranchReadFailed", upTo(3, func(f *fabriccore.CheckoutFacts) { f.CodeBranchErr = failure }), verdict{}},
		{"RolledBack", upTo(3, nil, recordsFailed...), verdict{Regenerate: true}},
		{"RefreshFailed", upTo(3, nil, ranActions(true, codeTo, recordsTo, wire, refresh)...), verdict{Regenerate: true, RefreshFailed: true}},
	})

	t.Run("PathsAreRelativeAndSorted", func(t *testing.T) {
		t.Parallel()
		changed, untracked := fabriccore.CheckoutPaths("/hub/pt", []string{"/hub/pt/z", "/hub/pt/a/b"}, []string{"y", "c"})
		if want := []string{"a/b", "z"}; !reflect.DeepEqual(changed, want) {
			t.Errorf("changed = %#v; want %#v", changed, want)
		}
		if want := []string{"c", "y"}; !reflect.DeepEqual(untracked, want) {
			t.Errorf("untracked = %#v; want %#v", untracked, want)
		}
		changed, untracked = fabriccore.CheckoutPaths("/hub/pt", nil, nil)
		if changed == nil || untracked == nil {
			t.Errorf("CheckoutPaths(no paths) = %#v, %#v; want two empty lists", changed, untracked)
		}
	})
}
