// classify_test.go tables how severe an audit finding is and what a rebaseline makes of a begun card.

package webstercore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

func TestClassifyRebaselineRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	yes, no := true, false
	parent := func(under, other, inside, ignored *bool) webstercore.ViolationFacts {
		return webstercore.ViolationFacts{Class: "parent-write", UnderRunDir: under, InOtherWorktree: other, InWorktree: inside, Ignored: ignored}
	}
	violations := []struct {
		name string
		f    webstercore.ViolationFacts
		want webstercore.ViolationStep
	}{
		{"ForkContractWrite", webstercore.ViolationFacts{Class: "fork-contract-write"}, webstercore.ViolationCorrectness},
		{"ForkPlanWrite", webstercore.ViolationFacts{Class: "fork-plan-write"}, webstercore.ViolationCorrectness},
		{"ForkStateWrite", webstercore.ViolationFacts{Class: "fork-state-write"}, webstercore.ViolationCorrectness},
		{"ReadOnlyFabricReference", webstercore.ViolationFacts{Class: "fabric-reference", ReadOnly: true}, webstercore.ViolationPolicy},
		{"WritingFabricReference", webstercore.ViolationFacts{Class: "fabric-reference"}, webstercore.ViolationCorrectness},
		{"NamedSpawn", webstercore.ViolationFacts{Class: "named-spawn"}, webstercore.ViolationPolicy},
		{"NestedAgent", webstercore.ViolationFacts{Class: "nested-agent"}, webstercore.ViolationPolicy},
		{"ParentWriteUnread", parent(nil, nil, nil, nil), webstercore.ReadViolationRunDirs},
		{"ParentWriteUnderRunDir", parent(&yes, nil, nil, nil), webstercore.ViolationCorrectness},
		{"ParentWriteOutsideRunDirs", parent(&no, nil, nil, nil), webstercore.ReadViolationOtherWorktrees},
		{"ParentWriteInOtherWorktree", parent(&no, &yes, nil, nil), webstercore.ViolationCorrectness},
		{"ParentWriteInNoOtherWorktree", parent(&no, &no, nil, nil), webstercore.ReadViolationInWorktree},
		{"ParentWriteOutsideEveryWorktree", parent(&no, &no, &no, nil), webstercore.ViolationPolicy},
		{"ParentWriteInsideThisWorktree", parent(&no, &no, &yes, nil), webstercore.ReadViolationIgnored},
		{"ParentWriteTracked", parent(&no, &no, &yes, &no), webstercore.ViolationCorrectness},
		{"ParentWriteIgnored", parent(&no, &no, &yes, &yes), webstercore.ViolationPolicy},
	}
	for _, tt := range violations {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := webstercore.StepClassifyViolation(tt.f); got != tt.want {
				t.Errorf("StepClassifyViolation(%+v) = %d; want %d", tt.f, got, tt.want)
			}
		})
	}

	edited := webstercore.BegunCardFacts{BatchHashed: true, CardHashed: true, Recorded: "begun", Current: "edited"}
	done, failed, uncheckable, named := edited, edited, edited, edited
	done.Terminal, done.Named = true, true
	failed.Terminal, failed.Editable, failed.Named = true, true, true
	uncheckable.Terminal, uncheckable.Editable, uncheckable.Uncheckable, uncheckable.Named = true, true, true, true
	named.Named = true
	cards := []struct {
		name string
		f    webstercore.BegunCardFacts
		want webstercore.BegunCardVerdict
	}{
		{"Unchanged", webstercore.BegunCardFacts{BatchHashed: true, CardHashed: true, Recorded: "begun", Current: "begun"}, webstercore.BegunCardUnchanged},
		{"UnhashedBatch", webstercore.BegunCardFacts{Current: "edited"}, webstercore.BegunCardUnchanged},
		{"UnhashedCard", webstercore.BegunCardFacts{BatchHashed: true, Current: "edited"}, webstercore.BegunCardUnchanged},
		// A record-batch binding moved the recorded hash to the bound card's content.
		{"BoundSinceBegin", webstercore.BegunCardFacts{BatchHashed: true, CardHashed: true, Recorded: "bound", Current: "bound", Terminal: true}, webstercore.BegunCardUnchanged},
		{"EditedInDoneBatch", done, webstercore.BegunCardDoneChanged},
		{"EditedInFailedBatch", failed, webstercore.BegunCardRestamp},
		{"EditedInUncheckableBatch", uncheckable, webstercore.BegunCardUncheckableChanged},
		{"EditedUnnamed", edited, webstercore.BegunCardUnnamed},
		{"EditedAndNamed", named, webstercore.BegunCardRestamp},
	}
	for _, tt := range cards {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := webstercore.JudgeBegunCard(tt.f); got != tt.want {
				t.Errorf("JudgeBegunCard(%+v) = %d; want %d", tt.f, got, tt.want)
			}
		})
	}
}
