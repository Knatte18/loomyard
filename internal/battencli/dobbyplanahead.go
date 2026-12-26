// dobbyplanahead.go judges whether a released task may start ahead of its pending dependencies.

package battencli

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedbuild"
)

// unreadablePlanAhead keeps one failure episode per released task whose plan-ahead start does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby tick.
var unreadablePlanAhead logger.EpisodeSet

// endPlanAheadEpisode ends the failure episode of slug, whose plan-ahead start is no longer judged:
// no dependency is pending, the task is not released, or its entry left the board.
// A later failure for the same slug then warns again.
func endPlanAheadEpisode(slug string) {
	unreadablePlanAhead.Recover(slug, "battencli: whether a task starts ahead of its dependencies is no longer judged", "slug", slug)
}

// planAheadReader judges from one board reading whether a released task may start ahead of its pending dependencies.
type planAheadReader struct {
	prime *lymcwd.Location
	// tasks is the board reading, which each task's settings chain is built from.
	tasks   []boardengine.Task
	entryOf map[string]boardengine.Task
	board   *boardengine.Board
}

// admits reports whether task may start ahead of its pending dependencies.
// A judgment that does not read admits nothing, with one Warn per episode.
func (r *planAheadReader) admits(task boardengine.Task, pending []string) bool {
	admitted, err := r.judge(task, pending)
	if err != nil {
		unreadablePlanAhead.Fail(task.Slug, "battencli: whether a released task starts ahead of its dependencies is unreadable, so they hold its start", "slug", task.Slug, "error", err)
		return false
	}
	unreadablePlanAhead.Recover(task.Slug, "battencli: whether a released task starts ahead of its dependencies reads again", "slug", task.Slug)
	return admitted
}

// judge reports whether task may start ahead of its pending dependencies.
// For that, its recipe's rows must hold a Dependency-Await row and need no Discussion for the entry as it stands.
// Each pending dependency must also count as planned, and its beam.plan_ahead must be on.
func (r *planAheadReader) judge(task boardengine.Task, pending []string) (bool, error) {
	recipe, err := r.rows(task)
	if err != nil || !recipe.HoldsRow(loomshed.NameDependencyAwait) || recipe.WritesDiscussion(task.Discussed) {
		return false, err
	}
	for _, slug := range pending {
		if planned, err := r.planned(slug); err != nil || !planned {
			return false, err
		}
	}
	chain, err := hubgeom.TaskSettingChainFromBoard(r.prime, r.tasks, task.Slug)
	if err != nil {
		return false, err
	}
	return dobbyengine.LookupPlanAhead(chain)
}

// planned reports whether the dependency slug counts as planned.
// Such a dependency is a task entry with no plan-ahead mark, and its recipe's rows hold a Plan-Write row.
// Its run status also names a row on that recipe's main line past the plan's approval.
func (r *planAheadReader) planned(slug string) (bool, error) {
	entry := r.entryOf[slug]
	producer, running := boardengine.RunStatusProducer(entry.Status)
	if entry.Kind != boardengine.KindTask || len(entry.AheadOf) > 0 || !running {
		return false, nil
	}
	recipe, err := r.rows(entry)
	if err != nil {
		return false, err
	}
	return recipe.HoldsRow(loomshed.NamePlanWrite) && slices.Contains(recipe.PlannedRows(), producer), nil
}

// rows returns the expanded rows of the recipe entry runs, as the hub's board resolves it.
func (r *planAheadReader) rows(entry boardengine.Task) (shedbuild.Recipe, error) {
	if r.board == nil {
		board, err := boardengine.OpenHub(r.prime.HubPath)
		if err != nil {
			return shedbuild.Recipe{}, err
		}
		r.board = board
	}
	return loomrecipe.Expanded(boardRecipe(r.board, entry))
}
