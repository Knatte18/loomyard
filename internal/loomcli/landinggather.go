// landinggather.go reads the hub's in-flight runs that Finalize's batch wait estimates arrivals from.

package loomcli

import (
	"errors"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// gatherRuns returns the reader of the in-flight runs on this machine of the hub at l.
// A run is a board task whose run holds its entry and whose worktree is on this machine.
// Its parent branch comes from its origin record and its rows from its recipe.
// Its state and history come from its status file, and whether an action holds its landing from the board.
// A run with no origin record or status file is left out, and so, with a Warn, is one whose records cannot be read.
func gatherRuns(l *lymcwd.Location) func() ([]landingshed.GatherRun, error) {
	return func() ([]landingshed.GatherRun, error) {
		board, err := boardengine.OpenHub(l.HubPath)
		if err != nil {
			return nil, err
		}
		tasks, err := board.ListTasksFull()
		if err != nil {
			return nil, err
		}
		var runs []landingshed.GatherRun
		for _, task := range runStatusTasks(tasks) {
			task.Recipe = board.RecipeOf(task)
			run, found, err := readGatherRun(l, task)
			if err != nil {
				logger.Warn("loom: read an in-flight run for the landing batch wait failed, so the wait leaves it out", "slug", task.Slug, "cause", err)
				continue
			}
			if found {
				run.Held = len(boardengine.HoldingActions(tasks, task.Slug)) > 0
				runs = append(runs, run)
			}
		}
		return runs, nil
	}
}

// readGatherRun reads the run of task from its worktree under the hub at l.
// found is false for a task whose worktree, origin record or status file is not on this machine.
func readGatherRun(l *lymcwd.Location, task boardengine.Task) (run landingshed.GatherRun, found bool, err error) {
	root := fabricengine.WorktreePath(l, task.Slug)
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		return run, false, nil
	}
	peer, err := lymcwd.ResolveWorktree(root)
	if err != nil {
		return run, false, err
	}
	origin, found, err := fabricengine.ReadOriginFor(l, task.Slug)
	if err != nil || !found {
		return run, false, err
	}
	statusPath := shedrun.StatusFile(peer, shedrun.SelfRunID)
	if _, err := os.Stat(statusPath); errors.Is(err, fs.ErrNotExist) {
		return run, false, nil
	}
	status, found, err := state.ReadJSON[shedengine.Status](statusPath, shedrun.StatusLock(peer, shedrun.SelfRunID))
	if err != nil || !found {
		return run, false, err
	}
	// A recipe that names no embedded recipe gives no rows, so the wait makes no estimate for the run.
	recipe := peerRecipe(peer, task)
	rows, _ := loomrecipe.RowNames(recipe)
	lastReview, _ := loomrecipe.LastReviewRow(recipe)
	return landingshed.GatherRun{
		Slug:          seedSlug(peer.WorktreeName),
		ParentBranch:  origin.ParentBranch,
		Rows:          rows,
		Current:       status.CurrentProducer,
		LastReviewRow: lastReview,
		Running:       status.State == shedengine.StateRunning,
		History:       status.History,
	}, true, nil
}
