// checkout_test.go tests the flow of a checkout, the verdict it ends in and the paths a checkout reports.

package fabriccore_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCheckoutFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// at is the snapshot of a checkout that has made every read, as change leaves its facts.
	at := func(change func(*fabriccore.CheckoutFacts), outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		facts := fabriccore.CheckoutFacts{Branch: "next", CodeBranch: "trunk", RecordsBranch: "trunk-weft", Read: map[fabriccore.Field]bool{
			fabriccore.FieldCheckoutGuards: true, fabriccore.FieldCheckoutTarget: true, fabriccore.FieldCheckoutBranches: true,
		}}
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
	codeBack := fabriccore.Action{Kind: fabriccore.ActionCodeSwitch, Ref: "trunk", Undo: true}
	recordsBack := fabriccore.Action{Kind: fabriccore.ActionRecordsSwitch, Ref: "trunk-weft", Undo: true}
	drop := fabriccore.Action{
		Kind: fabriccore.ActionRefDelete, Store: fabriccore.StoreRecords, Ref: "next-weft",
		Owner: fabriccore.OwnedManaged, Dirt: fabriccore.DirtyCheckedOut, Undo: true,
	}

	wireFailed := ranActions(true, codeTo, recordsTo, wire)
	// createdFailed is a records switch that failed after it forked or adopted its branch.
	createdFailed := ranActions(true, codeTo, recordsTo)
	createdFailed[1].Produced.Created = true

	// The verdict of a row is whether the hub workspace file is regenerated.
	checkFlowEnds(t, fabriccore.CheckoutRule, fabriccore.CheckoutVerdict, []flowEndRow[bool]{
		{"EmptyMarker", at(func(f *fabriccore.CheckoutFacts) { f.EmptyMarker = errors.New("empty marker") }), refusal("empty marker", ""), false},
		{"MoveRecord", at(func(f *fabriccore.CheckoutFacts) { f.MoveRecord = errors.New("move record") }), refusal("move record", ""), false},
		{"MergeInProgress", at(func(f *fabriccore.CheckoutFacts) { f.MergeBlocked = true }),
			refusal("a merge is in progress", `run "lym fabric merge --continue" or "lym fabric merge --abort" first`), false},
		{"RecordsDirty", at(func(f *fabriccore.CheckoutFacts) { f.RecordsDirty = true }),
			refusal("weft worktree has uncommitted changes", "stash or commit before checkout"), false},
		{"AnotherAnchor", at(func(f *fabriccore.CheckoutFacts) { f.AnchorRefusal = errors.New("another anchor") }),
			refusal("another anchor", ""), false},
		{"AFailedReadSwitchesNothing", at(func(f *fabriccore.CheckoutFacts) { f.CodeBranchErr = errors.New("failed") }), done, false},

		{"Switches", at(nil), list(codeTo, recordsTo, wire), false},
		{"Switched", at(nil, ranActions(false, codeTo, recordsTo, wire)...), done, true},
		{"CodeSwitchFailed", at(nil, ranActions(true, codeTo)...), done, true},
		{"RecordsSwitchFailedWithACreatedBranch", at(nil, createdFailed...), list(codeBack, recordsBack, drop), false},
		{"WiringFailedKeepsABranchThatStood", at(nil, wireFailed...), list(codeBack, recordsBack), false},
		{"DetachedRecordsWorktree", at(func(f *fabriccore.CheckoutFacts) { f.RecordsBranch = "" }, wireFailed...), list(codeBack), false},
		{"FailedSwitchBackIsReadPast", at(nil, slices.Concat(createdFailed, ranActions(true, codeBack))...), list(recordsBack, drop), false},
		{"RolledBack", at(nil, slices.Concat(createdFailed, ranActions(false, codeBack, recordsBack, drop))...), done, true},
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
	})
}
