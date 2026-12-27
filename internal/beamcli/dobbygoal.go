// dobbygoal.go fills the seams through which a dobby works on the approved goals of a hub's projects.

package beamcli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// hubGoalDeps fills the goal seams of the dobby of worktree over the hub of prime.
func hubGoalDeps(prime, worktree *lymcwd.Location) dobbyengine.GoalDeps {
	return dobbyengine.GoalDeps{
		FileEvaluation: func(slug string, now time.Time) (string, error) {
			board, err := boardengine.OpenHub(prime.HubPath)
			if err != nil {
				return "", err
			}
			return board.FileEvaluation(slug, now)
		},
		RecordIdle: func(slug string, now time.Time, idle bool, sleeps []pauserecord.Interval) error {
			board, err := boardengine.OpenHub(prime.HubPath)
			if err != nil {
				return err
			}
			return board.RecordGoalIdle(slug, now, idle, sleeps)
		},
		ParentMoved: func(slug string) (bool, error) { return hubLandDeps(prime).ParentUnmerged(slug) },
		RecordParentIn: func(slug, evaluation string) error {
			board, err := boardengine.OpenHub(prime.HubPath)
			if err != nil {
				return err
			}
			return board.RecordGoalParentIn(slug, evaluation)
		},
		ProjectOf:   hubGoalProject(prime),
		RestartOrch: func() error { return orchcli.RestartOrch(worktree) },
	}
}

// hubGoalProject returns a read of the nearest project above a run whose approved goal stands, over the hub of prime.
// The read gives "" for a run under none.
func hubGoalProject(prime *lymcwd.Location) func(run string) (string, error) {
	return func(run string) (string, error) {
		tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
		if err != nil {
			return "", err
		}
		project, _ := boardengine.NewGoals(tasks).Of(run)
		return project.Slug, nil
	}
}
