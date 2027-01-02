// check_test.go covers Check: a valid proposal passes with no finding.
// Each row breaks one rule of the spec and asserts exactly the findings it brings.

package raddleparser

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCheck starts from one valid proposal and breaks one rule per row.
// A row whose break also trips a neighbouring rule lists that finding too.
func TestCheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// mapped is a mapping of the first part's change onto the board's live entry.
	mapped := PatternCluster{SketchID: "PATTERN-a", Entry: "PATTERN-live", Text: "Live rule."}
	withText := func(text string) PatternCluster {
		cluster := mapped
		cluster.Text = text
		return cluster
	}

	tests := []struct {
		name   string
		mutate func(p *Proposal, b *BoardContext)
		want   []string
	}{
		{"ValidProposalPasses", func(*Proposal, *BoardContext) {}, nil},
		{"ChangeMappedOntoALiveEntryPasses", func(p *Proposal, _ *BoardContext) { p.Parts[0].PatternClusters = []PatternCluster{mapped} }, nil},
		{"ClusterOfAChangeThePartDoesNotCarry", func(p *Proposal, _ *BoardContext) { p.Parts[1].PatternClusters = []PatternCluster{mapped} }, []string{CheckPatternClusterInvalid}},
		{"ClusterWrittenTwice", func(p *Proposal, _ *BoardContext) { p.Parts[0].PatternClusters = []PatternCluster{mapped, mapped} }, []string{CheckPatternClusterInvalid}},
		{"ClusterWithNoText", func(p *Proposal, _ *BoardContext) { p.Parts[0].PatternClusters = []PatternCluster{withText(" ")} }, []string{CheckPatternClusterInvalid}},
		{"ClusterTextOfTwoLines", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].PatternClusters = []PatternCluster{withText("One.\nTwo.")}
		}, []string{CheckPatternClusterInvalid}},
		{"ClusterTextOverTheCap", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].PatternClusters = []PatternCluster{withText(strings.Repeat("x", 300))}
		}, []string{CheckPatternClusterInvalid}},
		{"ClusterOntoAnEntryPatternMdLacks", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].PatternClusters = []PatternCluster{{SketchID: "PATTERN-a", Entry: "PATTERN-ghost", Text: "Rule."}}
		}, []string{CheckPatternClusterUnknown}},
		{"TwoPartsMapOntoOneEntry", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].PatternClusters = []PatternCluster{mapped}
			p.Parts[1].PatternClusters = []PatternCluster{{SketchID: "PATTERN-b", Entry: "PATTERN-live", Text: "Rule."}}
		}, []string{CheckPatternClusterShared}},
		{"ClusterOntoAnotherDeclaredEntry", func(p *Proposal, b *BoardContext) {
			b.LivePattern = func(string) bool { return true }
			p.Parts[0].PatternClusters = []PatternCluster{{SketchID: "PATTERN-a", Entry: "PATTERN-b", Text: "Rule."}}
		}, []string{CheckPatternClusterShared}},
		{"DecisionUnbuilt", func(p *Proposal, _ *BoardContext) { p.Parts[1].Decisions = nil }, []string{CheckCarriedDecisionUnbuilt, CheckDecisionUnbuilt}},
		{"DecisionUnknown", func(p *Proposal, _ *BoardContext) { p.Parts[0].Decisions = append(p.Parts[0].Decisions, "D9") }, []string{CheckDecisionUnknown}},
		{"CriterionUncarried", func(p *Proposal, _ *BoardContext) { p.Parts[1].Criteria = nil }, []string{CheckCriteriaMissDecision, CheckCriterionUncarried}},
		{"CriterionUnknown", func(p *Proposal, _ *BoardContext) { p.Parts[0].Criteria = append(p.Parts[0].Criteria, "D1: invented.") }, []string{CheckCriterionUnknown}},
		{"CriterionCutShort", func(p *Proposal, _ *BoardContext) { p.Parts[0].Criteria = []string{"D1: first"} }, []string{CheckCriterionCut, CheckCriterionUncarried}},
		{"RiskUncarried", func(p *Proposal, _ *BoardContext) { p.Parts[1].OpenRisks = nil }, []string{CheckRiskUncarried}},
		{"RiskUnknown", func(p *Proposal, _ *BoardContext) { p.Parts[0].OpenRisks = append(p.Parts[0].OpenRisks, "Risk nine") }, []string{CheckRiskUnknown}},
		{"SettledRiskPasses", func(p *Proposal, _ *BoardContext) { settleRiskOnDoneTask(p) }, nil},
		{"SettledRiskOfATaskGoneFromTheBoardPasses", func(p *Proposal, b *BoardContext) {
			settleRiskOnDoneTask(p)
			b.Entries = slices.DeleteFunc(b.Entries, func(entry BoardEntry) bool { return entry.Slug == "done-task" })
		}, nil},
		{"SettledRiskCarriedByAPartAndListingATaskItDoesNotName", func(p *Proposal, _ *BoardContext) {
			settleRiskOnDoneTask(p)
			p.Parts[1].OpenRisks = []string{riskOnDoneTask}
			p.SettledRisks[0].Landed = append(p.SettledRisks[0].Landed, "other-open")
		}, []string{CheckRiskSettledInvalid, CheckRiskSettledInvalid}},
		{"SettledRiskWhoseTaskIsOpen", func(p *Proposal, b *BoardContext) {
			settleRiskOnDoneTask(p)
			b.Entries[slices.IndexFunc(b.Entries, func(entry BoardEntry) bool { return entry.Slug == "done-task" })].Open = true
			p.BoardChecked = append(p.BoardChecked, BoardCheck{Slug: "done-task", Revised: "2026-11-01T11:00:00Z"})
		}, []string{CheckRiskSettledInvalid}},
		{"PatternUncarried", func(p *Proposal, _ *BoardContext) { p.Parts[1].PatternChanges = nil }, []string{CheckPatternUncarried}},
		{"PatternSharedByTwoParts", func(p *Proposal, _ *BoardContext) {
			p.Parts[1].PatternChanges = append(p.Parts[1].PatternChanges, "PATTERN-a")
		}, []string{CheckPatternShared}},
		{"PatternUnknown", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].PatternChanges = append(p.Parts[0].PatternChanges, "PATTERN-z")
		}, []string{CheckPatternUnknown}},
		{"CriteriaMissADecisionThePartBuilds", func(p *Proposal, _ *BoardContext) { p.Parts[0].Decisions = []string{"D1", "D2"} }, []string{CheckCriteriaMissDecision}},
		{"CriterionNamesADecisionOffThePath", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].Criteria = append(p.Parts[0].Criteria, "D2: second holds.")
		}, []string{CheckCarriedDecisionUnbuilt}},
		{"OpenEntryOfTheSketchsModuleUnchecked", func(_ *Proposal, b *BoardContext) {
			b.Entries = append(b.Entries, BoardEntry{Slug: "new-task", Kind: KindTask, Labels: []string{"mod-a"}, Open: true})
		}, []string{CheckBoardUnchecked}},
		{"DependsOnCycle", func(p *Proposal, _ *BoardContext) { p.Parts[0].DependsOn = []string{"part-b"} }, []string{CheckDependsCycle}},
		{"DependsOnUnknown", func(p *Proposal, _ *BoardContext) { p.Parts[1].DependsOn = append(p.Parts[1].DependsOn, "ghost") }, []string{CheckDependsUnknown}},
		{"DependsOnAnEntryOfAListedHubPasses", func(p *Proposal, _ *BoardContext) { p.Parts[1].DependsOn = append(p.Parts[1].DependsOn, foreignEntry) }, nil},
		{"DependsOnAnEntryNoListedHubHolds", func(p *Proposal, _ *BoardContext) { p.Parts[1].DependsOn = append(p.Parts[1].DependsOn, "ten:ghost") }, []string{CheckDependsUnknown}},
		{"DependsOnANoteOnTheBoardPasses", func(p *Proposal, b *BoardContext) {
			b.Entries = append(b.Entries, BoardEntry{Slug: "idea", Kind: KindNote, Open: true})
			p.Parts[1].DependsOn = append(p.Parts[1].DependsOn, "idea")
		}, nil},
		{"DependsOnPartThatIsAlsoANoteIsASlugClash", func(_ *Proposal, b *BoardContext) {
			b.Entries = append(b.Entries, BoardEntry{Slug: "part-a", Kind: KindNote, Open: true})
		}, []string{CheckSlugTaken}},
		{"DependsOnCheckedEntryGoneFromTheBoardPasses", func(p *Proposal, _ *BoardContext) { dependOnGoneEntry(p) }, nil},
		{"DependsOnCheckedEntryGoneFromTheBoardPassesWhileFiling", func(p *Proposal, b *BoardContext) {
			dependOnGoneEntry(p)
			b.Filing = true
		}, nil},
		{"DependsOnALandedTask", func(p *Proposal, _ *BoardContext) { p.Parts[1].DependsOn = append(p.Parts[1].DependsOn, "done-task") }, []string{CheckDependsLanded}},
		{"OpenTaskChangesAPartsPackageWithNoEdge", func(_ *Proposal, b *BoardContext) {
			b.Entries = append(b.Entries, BoardEntry{Slug: "draft-elsewhere", Kind: KindTask, Labels: []string{"mod-z"}, Open: true, Paths: []string{"internal/b"}})
		}, []string{CheckDependsMissing}},
		{"RunInFlightChangesAPartsPackageWithNoEdge", func(_ *Proposal, b *BoardContext) {
			b.Entries[slices.IndexFunc(b.Entries, func(entry BoardEntry) bool { return entry.Slug == "peer-run" })].Paths = []string{"internal/a/a.go"}
		}, []string{CheckDependsMissing}},
		{"EdgeThroughAnEarlierPartPasses", func(p *Proposal, b *BoardContext) {
			b.Entries = append(b.Entries, BoardEntry{Slug: "draft-elsewhere", Kind: KindTask, Labels: []string{"mod-z"}, Open: true, Paths: []string{"internal/a", "internal/b"}})
			p.Parts[0].DependsOn = []string{"draft-elsewhere"}
		}, nil},
		{"EdgeThroughABoardTasksOwnEdgePasses", func(p *Proposal, b *BoardContext) {
			b.Entries = append(b.Entries,
				BoardEntry{Slug: "draft-elsewhere", Kind: KindTask, Labels: []string{"mod-z"}, Open: true, Paths: []string{"internal/a"}},
				BoardEntry{Slug: "gate-task", Kind: KindTask, Labels: []string{"mod-z"}, Open: true, DependsOn: []string{"draft-elsewhere"}})
			p.Parts[0].DependsOn = []string{"gate-task"}
		}, nil},
		{"OverlapNamedInTheCostLinePasses", func(p *Proposal, b *BoardContext) {
			b.Entries = append(b.Entries, BoardEntry{Slug: "draft-elsewhere", Kind: KindTask, Labels: []string{"mod-z"}, Open: true, Paths: []string{"internal/b/b.go"}})
			p.Parts[1].CostLine += "; draft-elsewhere's overlap is a few lines that merge by hand"
		}, nil},
		{"ApprovalChecksSkippedWhileFiling", func(p *Proposal, b *BoardContext) {
			addParts(p, 2)
			p.Cost.Line = "four arras parts"
			p.Parts[0].CostLine = "about 12 changed lines"
			p.Parts[1].Profile = "solid"
			b.Entries = append(b.Entries, BoardEntry{Slug: "draft-elsewhere", Kind: KindTask, Labels: []string{"mod-z"}, Open: true, Paths: []string{"internal/b"}})
			p.Parts[1].DependsOn = append(p.Parts[1].DependsOn, "done-task")
			b.Filing = true
		}, nil},
		{"PackagesSharedWithNoPathBetween", func(p *Proposal, _ *BoardContext) {
			p.Parts[1].DependsOn = nil
			p.Parts[1].Packages = p.Parts[0].Packages
		}, []string{CheckPackagesShared}},
		{"RecipeInvalid", func(p *Proposal, _ *BoardContext) { p.Parts[0].Recipe = "batten" }, []string{CheckRecipeInvalid}},
		{"TapestryPartIsRecipeInvalid", func(p *Proposal, _ *BoardContext) { p.Parts[0].Recipe = "tapestry" }, []string{CheckRecipeInvalid}},
		{"DarnPartPasses", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].Recipe = RecipeDarn
			p.Parts[0].CostLine = "10 changed lines"
		}, nil},
		{"DarnPartTakingTheSmallChangeProfilePasses", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].Recipe = RecipeDarn
			p.Parts[0].Profile = "speed"
			p.Parts[0].CostLine = "10 changed lines"
		}, nil},
		{"DarnPartTakingTheBoundaryProfile", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].Recipe = RecipeDarn
			p.Parts[0].Profile = "solid"
			p.Parts[0].CostLine = "10 changed lines; crosses the farm boundary"
		}, []string{CheckProfileNotAllowed}},
		{"ArrasPartTakingTheBoundaryProfileAcrossANamedBoundaryPasses", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].Profile = "solid"
			p.Parts[0].CostLine += "; crosses the release boundary"
		}, nil},
		{"ArrasPartTakingTheBoundaryProfileWithNoBoundary", func(p *Proposal, _ *BoardContext) { p.Parts[0].Profile = "solid" }, []string{CheckProfileBoundaryUnnamed}},
		{"ArrasPartTakingAThirdProfile", func(p *Proposal, _ *BoardContext) { p.Parts[0].Profile = "wide" }, []string{CheckProfileNotAllowed}},
		{"ArrasPartWithNoReasonItCannotRunAsDarns", func(p *Proposal, _ *BoardContext) { p.Parts[0].CostLine = "10 changed lines" }, []string{CheckArrasUnreasoned}},
		{"DarnPartPastTheSizeCut", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].Recipe = RecipeDarn
			p.Parts[0].Packages = []Package{{Path: "internal/a", Size: 1500}, {Path: "internal/a2", Size: 501}}
			p.Parts[0].CostLine = "2,001 changed lines"
		}, []string{CheckDarnOverSize}},
		{"ArrasPartPastTheDarnCutPasses", func(p *Proposal, _ *BoardContext) {
			p.Parts[0].Packages = []Package{{Path: "internal/a", Size: 3000}}
			p.Parts[0].CostLine = "3000 changed lines; " + arrasReason
		}, nil},
		{"CostLineStatesAnotherSum", func(p *Proposal, _ *BoardContext) { p.Parts[0].CostLine = "about 12 changed lines; " + arrasReason }, []string{CheckCostLineSum}},
		{"CostLineStatesNoLineCount", func(p *Proposal, _ *BoardContext) { p.Parts[0].CostLine = "0.1 hundred lines; " + arrasReason }, []string{CheckCostLineSum}},
		{"ProposalCostLineMisstatesTheRunCount", func(p *Proposal, _ *BoardContext) { p.Cost.Line = "3 runs of two arras parts" }, []string{CheckCostRuns}},
		{"ProposalCostLineMisstatesTheRunCountBeforeACellsSampleCount", func(p *Proposal, _ *BoardContext) {
			p.Cost.Line = "5 runs; the cell rests on 2 runs"
		}, []string{CheckCostRuns}},
		{"PartsPastTheBound", func(p *Proposal, _ *BoardContext) { addParts(p, 2) }, []string{CheckPartsOverBound}},
		{"PartsPastTheBoundWithAReasonPass", func(p *Proposal, _ *BoardContext) {
			addParts(p, 2)
			p.PartsReason = "each extra part changes a module of its own and runs beside the others"
		}, nil},
		{"ProfileUnknown", func(p *Proposal, _ *BoardContext) { p.Parts[0].Profile = "ghost" }, []string{CheckProfileNotAllowed, CheckProfileUnknown}},
		{"PartTypedSketch", func(p *Proposal, _ *BoardContext) { p.Parts[0].Type = TypeSketch }, []string{CheckTypeInvalid}},
		{"PartWithNoModuleLabel", func(p *Proposal, _ *BoardContext) { p.Parts[0].Labels = nil }, []string{CheckLabelsMissing}},
		{"PartLabelOutsideTheBoardsVocabulary", func(p *Proposal, _ *BoardContext) { p.Parts[0].Labels = []string{"mod-a", "ghost"} }, []string{CheckLabelUnknown}},
		{"PartLabelListedTwice", func(p *Proposal, _ *BoardContext) { p.Parts[0].Labels = []string{"mod-a", "mod-a"} }, []string{CheckLabelDuplicate}},
		{"PartLabelThatIsATypeLabel", func(p *Proposal, _ *BoardContext) { p.Parts[0].Labels = []string{"feature"} }, []string{CheckLabelUnknown}},
		{"ProjectWithNoValidType", func(p *Proposal, _ *BoardContext) {
			p.Shape = ShapeProject
			p.Project = &Project{Slug: "proj-new", Title: "Project"}
		}, []string{CheckTypeInvalid}},
		{"SlugOnTheBoard", func(p *Proposal, _ *BoardContext) { p.Parts[1].Slug = "other-open" }, []string{CheckSlugTaken}},
		{"SlugInTheStore", func(p *Proposal, b *BoardContext) {
			p.Parts[1].Slug = "stored"
			b.Store = []string{"stored"}
		}, []string{CheckSlugTaken}},
		{"SlugEqualToTheSketchs", func(p *Proposal, _ *BoardContext) { p.Parts[1].Slug = "sketch-x" }, []string{CheckSlugSketch}},
		{"SlugFiledTwice", func(p *Proposal, _ *BoardContext) {
			p.Parts = append(p.Parts, Part{Slug: "part-b", Type: "feature", Labels: []string{"mod-a"}, Recipe: RecipeArras, Profile: "light", Packages: []Package{{Path: "internal/c", Size: 1}}, CostLine: "1 changed lines; " + arrasReason})
			p.Cost.Line = "3 runs"
		}, []string{CheckSlugDuplicate}},
		{"SlugTheBoardRefuses", func(p *Proposal, _ *BoardContext) { p.Parts[1].Slug = refusedSlug }, []string{CheckSlugInvalid}},
		{"ProjectSlugTheBoardRefuses", func(p *Proposal, _ *BoardContext) {
			p.Shape = ShapeProject
			p.Project = &Project{Slug: refusedSlug, Title: "Project", Type: "feature"}
		}, []string{CheckSlugInvalid}},
		{"NoSlugRuleChecksNothing", func(p *Proposal, b *BoardContext) {
			p.Parts[1].Slug = refusedSlug
			b.ValidateSlug = nil
		}, nil},
		{"TapestryWithTwoParts", func(p *Proposal, _ *BoardContext) { p.Shape = ShapeTapestry }, []string{CheckShapeInvalid}},
		{"ProjectShapeWithNoProject", func(p *Proposal, _ *BoardContext) { p.Shape = ShapeProject }, []string{CheckShapeInvalid}},
		{"TasksShapeWithAProject", func(p *Proposal, _ *BoardContext) { p.Project = &Project{Slug: "proj-new", Type: "feature"} }, []string{CheckShapeInvalid}},
		{"ShapeOutsideTheFour", func(p *Proposal, _ *BoardContext) { p.Shape = "epic" }, []string{CheckShapeInvalid}},
		{"ProjectUnderTheRunsEntry", func(p *Proposal, _ *BoardContext) {
			p.Shape = ShapeProject
			p.Project = &Project{Slug: "sketch-x", Title: "Project", Type: "feature"}
		}, []string{CheckSlugSketch}},
		{"ProposalCostLineMissing", func(p *Proposal, _ *BoardContext) { p.Cost.Line = "" }, []string{CheckCostMissing}},
		{"NextBestCostLineMissing", func(p *Proposal, _ *BoardContext) { p.Cost.NextBest.Line = "" }, []string{CheckCostMissing}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			proposal, board := validProposal(), validBoard()
			tt.mutate(&proposal, &board)

			got := checkNames(Check(proposal, checkRecord, board))

			if !slices.Equal(got, tt.want) {
				t.Errorf("Check() findings = %v; want %v", got, tt.want)
			}
		})
	}
}

//testtiming:keep pins each refusal's detail text, its reason and way forward, which TestCheck never asserts
func TestCheck_DetailNamesTheWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		check  string
		mutate func(p *Proposal, b *BoardContext)
		want   []string
	}{
		{"SlugInvalid", CheckSlugInvalid, func(p *Proposal, _ *BoardContext) { p.Parts[1].Slug = refusedSlug }, []string{
			`slug "refused-slug" is refused`, "pick a slug the board admits", "lym loom raddle-propose",
		}},
		{"TapestryPartNamesArras", CheckRecipeInvalid, func(p *Proposal, _ *BoardContext) { p.Parts[0].Recipe = "tapestry" }, []string{
			`recipe "tapestry" is neither arras nor darn`, "a part filed from a Sketch is filed with its decision record",
			"arras is the recipe that builds from it", "set the part's recipe to arras or darn", "lym loom raddle-propose",
		}},
		{"MappingOntoAnEntryWhoseBackgroundTheRecordEdits", CheckPatternClusterShared, func(p *Proposal, _ *BoardContext) {
			p.Parts[0].PatternClusters = []PatternCluster{{SketchID: "PATTERN-a", Entry: "PATTERN-bg", Text: "Rule."}}
		}, []string{"the record edits the background of that entry", "way forward: drop the mapping and keep the change under its own id"}},
		{"SketchIsNotTheRuns", CheckSketchMismatch, func(p *Proposal, _ *BoardContext) { p.Sketch = "../sketch-x" }, []string{
			`sketch is "../sketch-x"`, `set sketch to "sketch-x"`, "lym loom raddle-propose",
		}},
		{"PartTypeNamesTheTypesItMayTake", CheckTypeInvalid, func(p *Proposal, _ *BoardContext) { p.Parts[0].Type = "user" }, []string{
			`type "user" is no type a filed part may take`, "one of feature, fix,", "lym loom raddle-propose",
		}},
		{"DependencyOnAnIsolatedEntryWhileFiling", CheckDependsIsolated, func(p *Proposal, b *BoardContext) {
			b.Entries = append(b.Entries, BoardEntry{Slug: "alone", Kind: KindTask, Open: true, Isolated: true})
			p.Parts[1].DependsOn = append(p.Parts[1].DependsOn, "alone")
			b.Filing = true
		}, []string{`depends_on names "alone", an isolated entry`, `drop "alone" from depends_on`, "lym loom raddle-propose"}},
		{"ArrasPartGivesNoReason", CheckArrasUnreasoned, func(p *Proposal, _ *BoardContext) { p.Parts[0].CostLine = "10 changed lines" }, []string{
			"at most four chained darn parts", `"not four darns: <why>"`, "lym loom raddle-propose",
		}},
		{"BoundaryProfileNamesNoBoundary", CheckProfileBoundaryUnnamed, func(p *Proposal, _ *BoardContext) { p.Parts[0].Profile = "solid" }, []string{
			"takes the solid profile", `"crosses the <name> boundary"`, "set the part's profile to light", "lym loom raddle-propose",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			proposal, board := validProposal(), validBoard()
			tt.mutate(&proposal, &board)

			var details []string
			for _, finding := range Check(proposal, checkRecord, board) {
				if finding.Check == tt.check {
					details = append(details, finding.Detail)
				}
			}

			if len(details) != 1 {
				t.Fatalf("Check() %s details = %q; want exactly one", tt.check, details)
			}
			for _, want := range tt.want {
				if !strings.Contains(details[0], want) {
					t.Errorf("%s detail = %q; want it to contain %q", tt.check, details[0], want)
				}
			}
		})
	}
}

// settleRiskOnDoneTask moves the second part's open risk, which names the landed done-task, into settled_risks.
func settleRiskOnDoneTask(p *Proposal) {
	p.Parts[1].OpenRisks = nil
	p.SettledRisks = []SettledRisk{{Risk: riskOnDoneTask, Landed: []string{"done-task"}}}
}

// addParts appends count parts that each change a package of their own and build no decision.
// It states the new run count in the proposal's cost line.
func addParts(p *Proposal, count int) {
	for i := range count {
		slug := fmt.Sprintf("part-extra-%d", i)
		p.Parts = append(p.Parts, Part{Slug: slug, Title: "Extra", Type: "feature", Labels: []string{"mod-a"}, Recipe: RecipeArras, Profile: "light", Packages: []Package{{Path: "internal/" + slug, Size: 1}}, CostLine: "1 changed lines; " + arrasReason})
	}
	p.Cost.Line = fmt.Sprintf("%d runs", len(p.Parts))
}

// dependOnGoneEntry makes the second part depend on an entry the proposal weighed that is not on the board.
func dependOnGoneEntry(p *Proposal) {
	p.BoardChecked = append(p.BoardChecked, BoardCheck{Slug: "landed-thing", Revised: "2026-11-01T08:00:00Z"})
	p.Parts[1].DependsOn = append(p.Parts[1].DependsOn, "landed-thing")
}
