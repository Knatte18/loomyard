// createtargets_test.go covers how a dropped Create target is matched against the plan cards' own spellings.
// Tier 0: plans built in memory.

package runplan_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUnmatchedDropReasons(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	createCard := func(number int, slug string, refs ...string) planparser.Card {
		return planparser.Card{Number: number, Slug: slug, TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeCreate, Refs: refs}}}
	}
	plan := &planparser.Plan{Cards: []planparser.Card{
		createCard(1, "mapper", "plan:NORCE.Models.Tests#WellboreConfigurationMapperTests.Maps()"),
		createCard(2, "other", "internal/other/other.go"),
		{Number: 3, Slug: "edit", TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeEdit, Refs: []string{"NORCE.Models.Tests#WellboreConfigurationMapperTests.Maps()"}}}},
	}}
	tests := []struct {
		name    string
		plan    *planparser.Plan
		dropped map[string]string
		want    []string
	}{
		{
			name:    "DropSpelledAsTheCardSpellsIt",
			plan:    plan,
			dropped: map[string]string{"internal/other/other.go": "Drop other"},
			want:    []string{},
		},
		{
			name:    "DropWithoutThePlanPrefix",
			plan:    plan,
			dropped: map[string]string{"NORCE.Models.Tests#WellboreConfigurationMapperTests.Maps()": "Drop the test"},
			want: []string{`the decision "Drop the test" drops Create target "NORCE.Models.Tests#WellboreConfigurationMapperTests.Maps()", which no card spells, so no done-check skipped it; ` +
				`the closest Create target is "plan:NORCE.Models.Tests#WellboreConfigurationMapperTests.Maps()" on card 1-mapper`},
		},
		{
			name:    "DropsSortedByTarget",
			plan:    plan,
			dropped: map[string]string{"internal/other/othr.go": "Drop B", "internal/other/a.go": "Drop A"},
			want: []string{
				`the decision "Drop A" drops Create target "internal/other/a.go", which no card spells, so no done-check skipped it; the closest Create target is "internal/other/other.go" on card 2-other`,
				`the decision "Drop B" drops Create target "internal/other/othr.go", which no card spells, so no done-check skipped it; the closest Create target is "internal/other/other.go" on card 2-other`,
			},
		},
		{
			name:    "PlanWithNoCreateTarget",
			plan:    &planparser.Plan{Cards: []planparser.Card{plan.Cards[2]}},
			dropped: map[string]string{"a.go": "Drop a"},
			want:    []string{`the decision "Drop a" drops Create target "a.go", which no card spells, so no done-check skipped it; no card of the plan names a Create target`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := runplan.UnmatchedDropReasons(tt.plan, tt.dropped); !slices.Equal(got, tt.want) {
				t.Errorf("UnmatchedDropReasons() = %q; want %q", got, tt.want)
			}
		})
	}
}
