// runentry.go reads what the hub's board holds of a run's own entry: its labels and its follow-up note.

package loomcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// openFollowup returns the slug of the open follow-up note of the run of the worktree at l, "" when it has none.
func openFollowup(l *lymcwd.Location) (string, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(l.HubPath))
	if err != nil {
		return "", fmt.Errorf("read the run's follow-up note: %w", err)
	}
	return boardengine.OpenFollowup(tasks, seedSlug(l.WorktreeName)), nil
}

// unfilledFollowup returns a reader of the open follow-up note the run of the worktree at l has not written yet.
// The reader reads the board on each call, and answers "" when no such note waits.
func unfilledFollowup(l *lymcwd.Location) func() (string, error) {
	return func() (string, error) {
		tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(l.HubPath))
		if err != nil {
			return "", fmt.Errorf("read the run's follow-up note: %w", err)
		}
		return boardengine.UnfilledFollowup(tasks, seedSlug(l.WorktreeName)), nil
	}
}

// entryLabels returns a reader of the labels of the run's board entry for the worktree at l.
// It opens the board on each call, and an entry the board lacks reads as one with no label.
func entryLabels(l *lymcwd.Location) func() ([]string, error) {
	return func() ([]string, error) {
		board, err := boardengine.OpenHub(l.HubPath)
		if err != nil {
			return nil, fmt.Errorf("open the board: %w", err)
		}
		task, found, err := board.GetTask(seedSlug(l.WorktreeName))
		if err != nil {
			return nil, fmt.Errorf("read the run's board entry: %w", err)
		}
		if !found {
			return nil, nil
		}
		return task.Labels, nil
	}
}
