// planahead_test.go pins what an expanded recipe's rows tell a start ahead of unlanded dependencies:
// whether a run of it writes a Discussion, and its rows past the plan's approval.

package shedbuild

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// approvalRowYAML returns a producers-list item for a Stub row whose approve_seam is seam.
// Each key is a further "key: value" line of the row.
func approvalRowYAML(name, seam string, keys ...string) string {
	return stubRowYAML(name, append([]string{"config: {approve_seam: " + seam + "}"}, keys...)...)
}

// expandedFixture returns the recipe document source, parsed and expanded over the block recipes of sources.
func expandedFixture(t *testing.T, source string, sources map[string]string) Recipe {
	t.Helper()
	parsed, err := Parse([]byte(source))
	if err != nil {
		t.Fatalf("Parse() = %v; want nil", err)
	}
	expanded, err := Expand(parsed, mapResolver(sources))
	if err != nil {
		t.Fatalf("Expand() = %v; want nil", err)
	}
	return expanded
}

func TestWritesDiscussion(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	discussion := recipeYAML("Talk", approvalRowYAML("Talk", "discussion"))
	// gated is a recipe running the discussion recipe in its block Motif behind the check gate.
	gated := func(gate string) string {
		return recipeYAML("Pre",
			stubRowYAML("Pre", "on_done: Motif"),
			rowYAML("Motif", []string{"block: discussion", "block_gate: " + gate, "on_done: Post"}),
			stubRowYAML("Post"),
		)
	}

	// middle runs the discussion recipe in a block gated always, inside nested's undiscussed-gated block.
	middle := recipeYAML("Inner", blockRowForExpand("Inner", "discussion"))
	nested := recipeYAML("Pre",
		stubRowYAML("Pre", "on_done: Outer"),
		rowYAML("Outer", []string{"block: middle", "block_gate: undiscussed", "on_done: Post"}),
		stubRowYAML("Post"),
	)

	tests := []struct {
		name      string
		source    string
		discussed bool
		want      bool
	}{
		{"ADiscussedEntryPassesOverABlockNestedInAnUndiscussedGatedBlock", nested, true, false},
		{"ARecipeWithNoDiscussionApprovalWritesNone", recipeYAML("Pre", stubRowYAML("Pre")), false, false},
		{"AnUndiscussedEntryWritesTheDiscussionOfAnUndiscussedGatedBlock", gated("undiscussed"), false, true},
		{"ADiscussedEntryPassesOverAnUndiscussedGatedBlock", gated("undiscussed"), true, false},
		{"ADiscussedEntryStillWritesTheDiscussionOfAnAlwaysGatedBlock", gated("always"), true, true},
		{"ADiscussionApprovalOutsideEveryBlockIsWrittenForADiscussedEntry", discussion, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			recipe := expandedFixture(t, tt.source, map[string]string{"discussion": discussion, "middle": middle})
			if got := recipe.WritesDiscussion(tt.discussed); got != tt.want {
				t.Errorf("WritesDiscussion(%v) = %v; want %v", tt.discussed, got, tt.want)
			}
		})
	}
}

func TestPlannedRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	plan := recipeYAML("Write",
		stubRowYAML("Write", "on_done: Approve"),
		approvalRowYAML("Approve", "plan", "on_done: Await", "on_stuck: Fix"),
		stubRowYAML("Fix", "on_done: Approve"),
		stubRowYAML("Await", "on_done: Build"),
		stubRowYAML("Build"),
	)

	tests := []struct {
		name   string
		source string
		want   []string
	}{
		{"TheMainLineFollowsOnDoneFromTheApprovalAndNeverItsOnStuckRing", plan, []string{"Await", "Build"}},
		{
			"ABlockRunningThePlanRecipeCarriesTheLineOnToTheBlocksExit",
			recipeYAML("Pre", stubRowYAML("Pre", "on_done: Jacq"), blockRowForExpand("Jacq", "plan", "on_done: Post"), stubRowYAML("Post")),
			[]string{"Await", "Build", "Post"},
		},
		{"ARecipeWithNoPlanApprovalHasNoPlannedRows", recipeYAML("Pre", stubRowYAML("Pre")), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			recipe := expandedFixture(t, tt.source, map[string]string{"plan": plan})
			if got := recipe.PlannedRows(); !slices.Equal(got, tt.want) {
				t.Errorf("PlannedRows() = %q; want %q", got, tt.want)
			}
		})
	}
}
