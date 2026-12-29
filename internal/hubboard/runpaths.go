// runpaths.go reads the paths a started run is expected to change.
// It reads its branch, its plan, and its task's touches where the plan does not give every path.

package hubboard

import (
	"errors"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// RunPathsReader returns the reader of the paths a started run of the hub at location is expected to change.
// They are the paths its branch changed since its merge base with its parent branch,
// and the paths its plan's cards target.
// The task's touches are added while no plan that reads names a target.
// They are also added when some target names no path, such as a member of a C# namespace.
// A run whose worktree is not on this machine gives none, so the caller falls back to the task's touches.
// A read that fails for any reason but a missing worktree or a missing origin record is logged with the task's slug.
// It returns nil when location is nil, where no hub resolves.
func RunPathsReader(location *lymcwd.Location) func(boardengine.Task) []string {
	if location == nil {
		return nil
	}
	return func(task boardengine.Task) []string {
		root := fabricengine.WorktreePath(location, task.Slug)
		if _, err := os.Stat(root); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				warnRunPathsUnread(task.Slug, "the run's worktree", err)
			}
			return nil
		}
		peer, err := lymcwd.ResolveWorktree(root)
		if err != nil {
			warnRunPathsUnread(task.Slug, "the run's worktree location", err)
			return nil
		}
		expected, complete := planTargetPaths(peer, task.Slug)
		if !complete {
			expected = append(expected, task.Touches...)
		}
		return append(branchChangedPaths(location, peer, task.Slug), expected...)
	}
}

// warnRunPathsUnread logs that the read of what for the run of slug failed,
// so the run is judged without the paths it would give.
func warnRunPathsUnread(slug, what string, err error) {
	logger.Warn("hubboard: a read of a started run's paths failed, so the run is judged without the paths it would give", "task", slug, "read", what, "error", err)
}

// branchChangedPaths returns the paths the branch of the pair slug at peer changed since its merge base with its parent.
// It returns none when the pair has no origin record or its git history does not read.
func branchChangedPaths(location, peer *lymcwd.Location, slug string) []string {
	origin, found, err := fabricengine.ReadOriginFor(location, slug)
	if err != nil {
		warnRunPathsUnread(slug, "the pair's origin record", err)
		return nil
	}
	if !found {
		return nil
	}
	pair, err := fabricengine.Open(peer)
	if err != nil {
		warnRunPathsUnread(slug, "the pair", err)
		return nil
	}
	base, err := pair.MergeBase(origin.ParentBranch)
	if err != nil {
		warnRunPathsUnread(slug, "the merge base with the parent branch", err)
		return nil
	}
	head, err := pair.HeadSHA()
	if err != nil {
		warnRunPathsUnread(slug, "the branch head", err)
		return nil
	}
	paths, err := pair.ChangedPaths(base, head)
	if err != nil {
		warnRunPathsUnread(slug, "the branch's changed paths", err)
		return nil
	}
	return paths
}

// planTargetPaths returns the paths the cards of the plan of the run of slug at peer target.
// complete reports whether the plan names a target and paths holds the path of every one.
// It returns none when peer holds no plan that parses or the hub's gate config does not read.
// The repository root is left out: a target there names no path another path could lie under.
func planTargetPaths(peer *lymcwd.Location, slug string) (paths []string, complete bool) {
	planDefault, err := hubgeom.PlanDefault(peer)
	if err != nil {
		warnRunPathsUnread(slug, "the hub's gate config", err)
		return nil, false
	}
	plan, err := planparser.ParsePlan(planDefault, planparser.PlanDir(peer.AnchorPath()))
	if err != nil {
		return nil, false
	}
	complete = true
	for _, card := range plan.Cards {
		targets, cardComplete := planparser.CardTargetPaths(plan, card)
		complete = complete && cardComplete
		for _, target := range targets {
			if target == "." {
				complete = false
				continue
			}
			paths = append(paths, target)
		}
	}
	return paths, complete && len(paths) > 0
}
