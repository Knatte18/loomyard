// merge_test.go tables which merges a run accepts and which refusals the rest meet.

package webstercore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

// mergeWant is what a TestMergeRules row expects, the zero value meaning accepted, or nothing refused.
type mergeWant struct {
	read webstercore.ParentMergeRead
	step webstercore.WalkStep
	// names is a part of the rejection, refusal or warning, such as the verb its way forward names.
	names string
}

func TestMergeRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	yes := &webstercore.BoolRead{Yes: true}
	no := &webstercore.BoolRead{}
	failed := &webstercore.BoolRead{Error: "bad object"}
	merge := func(f webstercore.ParentMergeFacts) mergeWant {
		v := webstercore.JudgeParentMerge(f)
		return mergeWant{read: v.Read, names: v.Rejection}
	}
	twoParents := func(onTip, clean, same *webstercore.BoolRead) mergeWant {
		return merge(webstercore.ParentMergeFacts{Parents: 2, MergedParent: "side", OnParentTip: onTip, CleanMerge: clean, SameTree: same})
	}
	tips := func(f webstercore.ParentTipsFacts) mergeWant {
		return mergeWant{names: webstercore.ParentTipsRefusal(f)}
	}
	walk := func(parents int, rejection string) mergeWant {
		return mergeWant{step: webstercore.StepParentWalk(parents, rejection)}
	}
	text := func(s string) mergeWant { return mergeWant{names: s} }
	fix := func(parents int, tipsErr, rejection string) mergeWant {
		rejected, reason := webstercore.FixCommitVerdict(parents, tipsErr, rejection)
		if rejected != (reason != "") {
			return mergeWant{names: "a verdict and a reason that disagree"}
		}
		return mergeWant{names: reason}
	}

	none, one := 0, 1
	const resetStep = "lym webster reset --to report-head --batch 01"
	wording := webstercore.HeadWording{ResetStep: resetStep, Rerun: "re-run this verb", RedoMerge: "after the batch is recorded"}

	tests := []struct {
		name string
		got  mergeWant
		want mergeWant
	}{
		{"UnreadMergeAsksForItsParent", twoParents(nil, nil, nil), mergeWant{read: webstercore.ReadMergedParent}},
		{"ParentOnTipAsksForTheCleanMerge", twoParents(yes, nil, nil), mergeWant{read: webstercore.ReadCleanMerge}},
		{"CleanMergeAsksForTheTree", twoParents(yes, yes, nil), mergeWant{read: webstercore.ReadMergeTree}},
		{"CleanParentMerge", twoParents(yes, yes, yes), mergeWant{}},
		{"MergeOfANonParentBranch", twoParents(no, nil, nil), mergeWant{names: "not on the run's parent branch"}},
		{"ConflictingResolution", twoParents(yes, no, nil), mergeWant{names: "do not merge cleanly"}},
		{"EvilOrHandMadeMerge", twoParents(yes, yes, no), mergeWant{names: "beyond a clean merge"}},
		{"Octopus", merge(webstercore.ParentMergeFacts{Parents: 3}), mergeWant{names: "3 parents"}},
		{"ParentReadFails", twoParents(failed, nil, nil), mergeWant{names: "bad object"}},
		{"CleanMergeReadFails", twoParents(yes, failed, nil), mergeWant{names: "bad object"}},
		{"TreeReadFails", twoParents(yes, yes, failed), mergeWant{names: "bad object"}},

		{"NoParentBranch", tips(webstercore.ParentTipsFacts{}), mergeWant{names: "no known parent branch"}},
		{"EmptyParentBranch", tips(webstercore.ParentTipsFacts{Wired: true}), mergeWant{names: "no known parent branch"}},
		{"ParentBranchReadFails", tips(webstercore.ParentTipsFacts{Wired: true, BranchError: "detached"}), mergeWant{names: "detached"}},
		{"RefsUnread", tips(webstercore.ParentTipsFacts{Wired: true, Branch: "main"}), mergeWant{}},
		{"BranchOnOriginAlone", tips(webstercore.ParentTipsFacts{Wired: true, Branch: "main", Resolved: &one}), mergeWant{}},
		{"BranchResolvesNowhere", tips(webstercore.ParentTipsFacts{Wired: true, Branch: "main", Resolved: &none}), mergeWant{names: `"main"`}},

		{"NonMergeAfterTheReportHead", walk(1, ""), mergeWant{step: webstercore.WalkHeadMismatch}},
		{"RootCommit", walk(0, ""), mergeWant{step: webstercore.WalkHeadMismatch}},
		{"RejectedMergeEndsTheWalk", walk(2, "not on the parent"), mergeWant{step: webstercore.WalkRejectedMerge}},
		{"AcceptedMergeIsWalkedOver", walk(2, ""), mergeWant{step: webstercore.WalkOn}},

		{"HeadMismatchNamesTheReset", text(webstercore.HeadMismatchText("batch report x", "aaa", "bbb", wording)), mergeWant{names: "way forward: 1) " + resetStep}},
		{"ParentMergeRefusalNamesTheReset", text(webstercore.ParentMergeRefusalText("batch report x", "aaa", "bbb", "bbb", "why", wording)), mergeWant{names: "way forward: 1) " + resetStep}},
		// A report head that is itself a merge is reached before any commit is stepped over, as an equal head is.
		{"EqualHeadWarnsNothing", text(webstercore.ReconcileWarning("batch report x", "aaa", "aaa", nil)), mergeWant{}},
		{"AcceptedMergesOnTopAreNamed", text(webstercore.ReconcileWarning("batch report x", "aaa", "ccc", []string{"ccc", "bbb"})), mergeWant{names: "(ccc, bbb)"}},

		{"MidMerge", text(webstercore.MidMergeRefusal("/wt", true)), mergeWant{names: "lym fabric merge --abort"}},
		{"NoMergeInProgress", text(webstercore.MidMergeRefusal("/wt", false)), mergeWant{}},

		{"FixCommitThatIsNoMerge", fix(1, "", ""), mergeWant{}},
		{"FixCommitCleanParentMerge", fix(2, "", ""), mergeWant{}},
		{"FixCommitRejectedMerge", fix(2, "", "not on the run's parent branch"), mergeWant{names: "not on the run's parent branch"}},
		{"FixCommitMergeWithNoParentBranch", fix(2, "no known parent branch", ""), mergeWant{names: "no known parent branch"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, want := tt.got, tt.want
			sameText := got.names == want.names || (want.names != "" && strings.Contains(got.names, want.names))
			if got.read != want.read || got.step != want.step || !sameText {
				t.Errorf("row = %+v; want %+v", got, want)
			}
		})
	}
}
