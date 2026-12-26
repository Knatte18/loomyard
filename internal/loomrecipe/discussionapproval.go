// discussionapproval.go — a recipe's discussion approval row and the test of whether a run stands past it.

package loomrecipe

import "github.com/Knatte18/loomyard/internal/shedbuild"

// discussionWriteEngine is the engine of the row that writes a recipe's discussion.
const discussionWriteEngine = "DiscussionWrite"

// goalApprovalEngine is the engine of the row where the operator approves a goal interview's record.
const goalApprovalEngine = "GoalApproval"

// discussionApprovalRow returns the name of the row that approves parsed's discussion:
// the row its DiscussionWrite row's on_done names, when that row's engine is the Bouncer.
// It reports false for a recipe with no DiscussionWrite row.
// It also reports false when the DiscussionWrite row's on_done names no Bouncer row.
func discussionApprovalRow(parsed shedbuild.Recipe) (string, bool) {
	for _, row := range parsed.Producers {
		if row.Engine != discussionWriteEngine {
			continue
		}
		for _, next := range parsed.Producers {
			if next.Name == row.OnDone && next.Engine == bouncerEngine {
				return next.Name, true
			}
		}
		return "", false
	}
	return "", false
}

// DiscussionApprovalRow returns the name of the row that approves the named recipe's discussion.
// The bool reports whether the recipe has such a row.
// An empty recipe name reads as the tapestry recipe.
func DiscussionApprovalRow(recipe string) (string, bool, error) {
	parsed, err := parseEmbeddedRecipe(recipe)
	if err != nil {
		return "", false, err
	}
	row, hasRow := discussionApprovalRow(parsed)
	return row, hasRow, nil
}

// PastDiscussionApproval reports whether a run of the named recipe at currentRow is past its discussion approval.
// hasRow reports whether the recipe has an approval row at all, and past is false when it has none.
// Otherwise a run is past when currentRow is a row after the approval row's segment and after the goal approval row.
// An empty currentRow, a row before or inside that segment, the goal approval row,
// and a row the recipe does not hold are not past.
// An approval row inside a block counts where the run meets it.
// An empty recipe name reads as the tapestry recipe.
func PastDiscussionApproval(recipe, currentRow string) (past, hasRow bool, err error) {
	parsed, err := parseEmbeddedRecipe(recipe)
	if err != nil {
		return false, false, err
	}
	approvalRow, hasRow := discussionApprovalRow(parsed)
	if !hasRow {
		return false, false, nil
	}

	segment := ""
	for _, row := range parsed.Producers {
		if row.Name == approvalRow {
			segment = row.Segment
		}
	}
	lastApprovalIndex, currentIndex := -1, -1
	for i, row := range parsed.Producers {
		if row.Name == approvalRow || (segment != "" && row.Segment == segment) || row.Engine == goalApprovalEngine {
			lastApprovalIndex = i
		}
		if currentRow != "" && row.Name == currentRow {
			currentIndex = i
		}
	}
	return currentIndex > lastApprovalIndex, true, nil
}
