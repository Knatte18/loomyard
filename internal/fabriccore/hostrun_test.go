// hostrun_test.go tests the rules of the git runs made on the host for a confined session.

package fabriccore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHostRunRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		tip    = "aaa111"
		older  = "000999"
		source = "bbb222"
	)
	atStart := fabriccore.MergeRecord{WarpStart: tip, WarpSource: source}
	rewritten := fabriccore.MergeRecord{WarpStart: older, WarpSource: source}
	onParent := fabriccore.HostMergeFacts{OwnTip: tip, SourceOnParent: true}
	foreign := fabriccore.HostMergeFacts{OwnTip: tip}
	recovery := []string{"git reset --hard " + tip, "fabric-merge.json", "lym fabric merge-in"}

	floor := func(change func(*fabriccore.ResetFloorFacts)) string {
		facts := fabriccore.ResetFloorFacts{
			Target: "t1", Floor: "f1", OriginTip: "o1", TargetHoldsFloor: true, TargetHoldsOrigin: true,
		}
		change(&facts)
		return fabriccore.ResetFloorRefusal(facts)
	}

	// A row with no want expects no refusal; otherwise the refusal holds every wanted part.
	refusals := []struct {
		name string
		got  string
		want []string
	}{
		{"AbortAtTheOwnTip", fabriccore.HostMergeRecordRefusal(fabriccore.MergeVerbAbort, atStart, foreign), nil},
		{"AbortWithARewrittenOlderStart",
			fabriccore.HostMergeRecordRefusal(fabriccore.MergeVerbAbort, rewritten, onParent), append([]string{older}, recovery...)},
		{"ContinueWithTheSourceOnTheParent",
			fabriccore.HostMergeRecordRefusal(fabriccore.MergeVerbContinue, rewritten, onParent), nil},
		{"ContinueWithAForeignSource",
			fabriccore.HostMergeRecordRefusal(fabriccore.MergeVerbContinue, atStart, foreign), append([]string{source}, recovery...)},

		{"ConcludeWithTheSourceAsTheOneMergeHead", fabriccore.HostConcludeRefusal(atStart, []string{source}, tip), nil},
		{"ConcludeWithNoMergeHead", fabriccore.HostConcludeRefusal(atStart, nil, tip), recovery},
		{"ConcludeWithAnotherMergeHead", fabriccore.HostConcludeRefusal(atStart, []string{older}, tip), recovery},
		{"ConcludeWithTwoMergeHeads", fabriccore.HostConcludeRefusal(atStart, []string{source, older}, tip), recovery},

		{"NoFloorRefusesNothing", floor(func(f *fabriccore.ResetFloorFacts) {
			f.Floor, f.OriginReadErr, f.TargetHoldsOrigin = "", "timeout", false
		}), nil},
		{"FloorAndOriginHeld", floor(func(*fabriccore.ResetFloorFacts) {}), nil},
		{"NoOriginBranchLeavesTheFloor", floor(func(f *fabriccore.ResetFloorFacts) {
			f.OriginTip, f.TargetHoldsOrigin = "", false
		}), nil},
		{"FloorNotHeld", floor(func(f *fabriccore.ResetFloorFacts) { f.TargetHoldsFloor = false }), []string{"f1", "host shell"}},
		{"OriginNotHeld", floor(func(f *fabriccore.ResetFloorFacts) { f.TargetHoldsOrigin = false }), []string{"o1", "host shell"}},
		{"OriginReadFailed", floor(func(f *fabriccore.ResetFloorFacts) { f.OriginReadErr = "timeout" }),
			[]string{"timeout", "retry", "host shell"}},

		{"LinkedGitFile", fabriccore.HostLinkedGitFileRefusal([]string{"index", "HEAD"}), []string{"index, HEAD", "retry"}},
		{"NoLinkedGitFile", fabriccore.HostLinkedGitFileRefusal(nil), nil},
		{"StageReachingASubmodule", fabriccore.HostStageRefusal([]string{"vendor/a"}), []string{"vendor/a", "by name", "host shell"}},
		{"StageWithoutSubmodules", fabriccore.HostStageRefusal(nil), nil},
		{"NoBeamNamed", fabriccore.HostParentRefusal("", "main"), []string{"host shell"}},
		{"NoParentBranchNamed", fabriccore.HostParentRefusal("beam", ""), []string{"host shell"}},
		{"ParentBranchNamed", fabriccore.HostParentRefusal("beam", "main"), nil},
		{"HeadOnAnotherBranch", fabriccore.HostResetHeadRefusal("other", "me/pt"), []string{"git switch me/pt"}},
		{"HeadOnTheOwnBranch", fabriccore.HostResetHeadRefusal("me/pt", "me/pt"), nil},
		{"MergeWithAHeadBelowTheOwnTip", fabriccore.HostMergeHeadRefusal(older, tip, "me/pt"), []string{older, "git switch me/pt"}},
		{"MergeWithAHeadAtTheOwnTip", fabriccore.HostMergeHeadRefusal(tip, tip, "me/pt"), nil},
		{"TargetOffTheOwnBranch", fabriccore.HostResetRefusal(fabriccore.HostResetFacts{Target: "t1", OwnName: "me/pt"}),
			[]string{"t1", "lym webster reset --to report-head"}},
		{"OriginHoldingItsOwnCommits",
			fabriccore.HostResetRefusal(fabriccore.HostResetFacts{OwnName: "me/pt", TargetOnOwn: true, OriginOnly: []string{"c1", "c2"}}),
			[]string{"c1, c2", "git merge --strategy ours origin/me/pt", "lym webster reset --to report-head"}},
		{"TargetOnTheOwnBranch", fabriccore.HostResetRefusal(fabriccore.HostResetFacts{OwnName: "me/pt", TargetOnOwn: true}), nil},
		{"RecordsOnAnotherBranch", fabriccore.HostRecordsPushRefusal("other", "records"), []string{"other", "records", "host shell"}},
		{"RecordsDetached", fabriccore.HostRecordsPushRefusal("", "records"), []string{"detached", "records"}},
		{"RecordsOnItsBranch", fabriccore.HostRecordsPushRefusal("records", "records"), nil},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.want == nil && tt.got != "" {
				t.Fatalf("refusal = %q; want none", tt.got)
			}
			for _, part := range tt.want {
				if !strings.Contains(tt.got, part) {
					t.Errorf("refusal = %q; want it to hold %q", tt.got, part)
				}
			}
			// An in-process abort would reset to the recorded start, the value a refused record holds.
			if strings.Contains(tt.got, "merge --abort") {
				t.Errorf("refusal = %q; want no abort offered", tt.got)
			}
		})
	}

	choices := []struct {
		name      string
		got, want any
	}{
		{"ADescendingSourceFastForwards", fabriccore.HostMergeFastForwards(false, true), true},
		{"AMergeCommitAskedFor", fabriccore.HostMergeFastForwards(true, true), false},
		{"ADivergedSource", fabriccore.HostMergeFastForwards(false, false), false},
		{"TheToldMessageWins", fabriccore.HostMergeMessage("told", "recorded", "prepared", "main", "pt"), "told"},
		{"ThenTheRecordedOne", fabriccore.HostMergeMessage("", "recorded", "prepared", "main", "pt"), "recorded"},
		{"ThenThePreparedOne", fabriccore.HostMergeMessage("", "", "prepared", "main", "pt"), "prepared"},
		{"OtherwiseTheDefault", fabriccore.HostMergeMessage("", "", "", "main", "pt"), "Merge branch 'main' into pt"},
	}
	for _, tt := range choices {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("choice = %v; want %v", tt.got, tt.want)
			}
		})
	}
}
