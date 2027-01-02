// fixture_test.go holds the valid proposal, board and decision record.

package raddleparser

import (
	"fmt"
	"slices"
	"strings"
)

// checkRecord is the fixture decision record: its decisions, risks, criteria and PATTERN changes.
// § stands for a backtick, which a raw string cannot hold.
var checkRecord = []byte(strings.NewReplacer("§", "`").Replace(`## Decisions

### D1 — First

The first decision.

### D2 — Second

The second decision.

## Open risks

- Risk one
- Risk two waits on §done-task§.

## Acceptance criteria

- D1: first holds.
- D2: second holds.

## PATTERN changes

- §PATTERN-a§ — adds: Rule a.
- §PATTERN-b§ — adds: Rule b.
- §PATTERN-bg§ — background: "Old." → "New."
`))

// validProposal returns a proposal of parts that passes every check against the fixture decision record and board.
// The second part's label mod-b is one the Sketch does not carry.
func validProposal() Proposal {
	return Proposal{
		Sketch:       "sketch-x",
		Shape:        ShapeTasks,
		BoardChecked: []BoardCheck{{Slug: "other-open", Revised: "2026-11-01T10:00:00Z"}},
		Parts: []Part{
			{
				Slug: "part-a", Title: "Part A", Type: "feature", Labels: []string{"mod-a"}, Recipe: RecipeArras, Profile: "light",
				Decisions: []string{"D1"}, Packages: []Package{{Path: "internal/a", Size: 10}},
				OpenRisks: []string{"Risk one"}, Criteria: []string{"D1: first holds."}, PatternChanges: []string{"PATTERN-a", "PATTERN-bg"},
				CostLine: "about 10 changed lines in one package; " + arrasReason,
			},
			{
				Slug: "part-b", Title: "Part B", Type: "feature", Labels: []string{"mod-b"}, Recipe: RecipeArras, Profile: "light",
				Decisions: []string{"D2"}, Packages: []Package{{Path: "internal/b", Size: 10}}, DependsOn: []string{"part-a"},
				OpenRisks: []string{riskOnDoneTask}, Criteria: []string{"D2: second holds."}, PatternChanges: []string{"PATTERN-b"},
				CostLine: "about 10 changed lines in one package; " + arrasReason,
			},
		},
		Cost: Cost{Line: "2 runs of two arras parts", NextBest: NextBest{Split: "one part", Line: "one tapestry part"}},
	}
}

// arrasReason is the reason an arras part's cost line gives for needing a plan.
const arrasReason = "not four darns: both packages read one record shape a single plan fixes"

// riskOnDoneTask is the fixture record's Open risks bullet that names the landed task done-task.
const riskOnDoneTask = "Risk two waits on `done-task`."

// validBoard returns a board context in which the fixture proposal passes.
// The Sketch is the run's own entry, the other open entry is weighed, and done-task has landed.
// The run in flight peer-run changes a package no part lists.
// Of the entries other hubs' boards hold, only foreignEntry checks.
func validBoard() BoardContext {
	return BoardContext{
		Sketch:       "sketch-x",
		Entry:        "sketch-x",
		ModuleLabels: []string{"mod-a"},
		Entries: []BoardEntry{
			{Slug: "sketch-x", Kind: KindTask, Labels: []string{"mod-a", "sketch"}, Open: true, Revised: "2026-11-01T09:00:00Z"},
			{Slug: "other-open", Kind: KindTask, Labels: []string{"mod-z"}, Open: true, Revised: "2026-11-01T10:00:00Z"},
			{Slug: "done-task", Kind: KindTask, Labels: []string{"mod-a"}, Open: false, Revised: "2026-11-01T11:00:00Z"},
			{Slug: "peer-run", Kind: KindTask, Labels: []string{"mod-z"}, Open: true, Paths: []string{"internal/z/z.go", "internal/a/sub/x.go"}},
		},
		TypeLabels:         []string{"feature", "fix", "sketch"},
		LabelVocabulary:    []string{"mod-a", "mod-b", "mod-z"},
		Profiles:           map[string][]string{RecipeArras: {"light", "solid", "wide"}, RecipeDarn: {"light", "solid", "speed"}},
		SketchProfile:      "light",
		SmallChangeProfile: "speed",
		BoundaryProfile:    "solid",
		LivePattern:        func(id string) bool { return id == "PATTERN-live" },
		ValidateSlug: func(slug string) error {
			if slug == refusedSlug {
				return fmt.Errorf("slug %q is refused", slug)
			}
			return nil
		},
		ForeignDependency: func(dependency string) (bool, error) {
			if !strings.Contains(dependency, ":") {
				return false, nil
			}
			if dependency != foreignEntry {
				return true, fmt.Errorf("no listed hub's board holds %q", dependency)
			}
			return true, nil
		},
	}
}

// refusedSlug is the one slug the board context of validBoard refuses.
const refusedSlug = "refused-slug"

// foreignEntry is the one entry of another hub's board that the board context of validBoard finds.
const foreignEntry = "ten:release-v1"

// checkNames returns the sorted check names of findings.
func checkNames(findings []Finding) []string {
	names := make([]string, len(findings))
	for i, finding := range findings {
		names[i] = finding.Check
	}
	slices.Sort(names)
	return names
}
