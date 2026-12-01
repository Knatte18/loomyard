// planahead.go reads from an expanded recipe's own rows what a start ahead of unlanded dependencies needs:
// whether the recipe holds a row, whether a run of it writes a Discussion, and its rows past the plan's approval.

package shedbuild

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shedrecipe"
)

// HoldsRow reports whether r holds a row named name.
// Read on an expanded recipe, it finds the rows of every block too.
func (r Recipe) HoldsRow(name string) bool {
	return slices.ContainsFunc(r.Producers, func(row Row) bool { return row.Name == name })
}

// WritesDiscussion reports whether a run of the expanded recipe r writes a Discussion of its own:
// r holds a row whose approve_seam is discussion that the run does not pass over.
// discussed says the run's board entry is flagged discussed.
// Such a run passes over every row inside a block gated by shedrecipe.BlockGateUndiscussed.
func (r Recipe) WritesDiscussion(discussed bool) bool {
	gates := map[string]string{}
	for _, row := range r.Producers {
		if row.Engine == shedrecipe.EngineBlock {
			gates[row.Name] = row.BlockGate
		}
	}
	for _, row := range r.Producers {
		if seam, _ := row.Config[shedrecipe.ApproveSeamKey].(string); seam != shedrecipe.ApproveSeamDiscussion {
			continue
		}
		passedOver := discussed && row.BlockPath != "" && slices.ContainsFunc(strings.Split(row.BlockPath, "/"), func(block string) bool {
			return gates[block] == shedrecipe.BlockGateUndiscussed
		})
		if !passedOver {
			return true
		}
	}
	return false
}

// PlannedRows returns the rows at which a run of the expanded recipe r has its approved plan behind it, in run order.
// They are r's main line from the on_done of the row whose approve_seam is plan.
// The walk follows on_done alone, so a review ring an on_stuck edge enters is never on it.
// It returns nil when r holds no such row.
func (r Recipe) PlannedRows() []string {
	onDone := make(map[string]string, len(r.Producers))
	next := ""
	for _, row := range r.Producers {
		onDone[row.Name] = row.OnDone
		if seam, _ := row.Config[shedrecipe.ApproveSeamKey].(string); seam == shedrecipe.ApproveSeamPlan {
			next = row.OnDone
		}
	}
	var rows []string
	for next != "" && !slices.Contains(rows, next) {
		rows = append(rows, next)
		next = onDone[next]
	}
	return rows
}
