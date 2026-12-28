// filing.go resolves the hub an audit verb runs in, and files and releases its task on that hub's board.

package audittask

import (
	"context"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubboard"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// Verb is the name of a verb that files an audit, such as `retro`; its errors open with it.
type Verb string

// Prime returns the location of the hub's prime worktree, which the context's cwd must be.
func (v Verb) Prime(ctx context.Context) (*lymcwd.Location, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, err
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, err
	}
	if err := fabricengine.RequireDrivableWorktree(location); err != nil {
		return nil, fmt.Errorf("%[1]s: lym %[1]s runs from the hub's prime worktree only: %[2]w", v, err)
	}
	primeName, err := fabricengine.PrimeName(location)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot verify this is the hub's prime worktree: %w", v, err)
	}
	if location.WorktreeName != primeName {
		return nil, fmt.Errorf("%[1]s: lym %[1]s runs from the hub's prime worktree only; %[2]q is not the prime worktree (%[3]q is): re-run it from there",
			v, location.WorktreeName, primeName)
	}
	return location, nil
}

// File files task on the board of location's hub and releases it.
// The board judges the write as one of the calling session.
// freeSlug says how the caller gets another slug when the board already holds an entry of task's.
func (v Verb) File(location *lymcwd.Location, task Task, freeSlug string) error {
	held, err := boardengine.ReadTasks(fabriclayout.BoardDir(location.HubPath))
	if err != nil {
		return err
	}
	if slices.ContainsFunc(held, func(entry boardengine.Task) bool { return entry.Slug == task.Slug }) {
		return fmt.Errorf("%s: the board already holds an entry %s: %s", v, task.Slug, freeSlug)
	}
	config, err := hubboard.SessionConfig(location)
	if err != nil {
		return err
	}
	board := boardengine.New(config)
	if _, err := board.UpsertTask(task.Fields()); err != nil {
		return fmt.Errorf("%s: file the task %s: %w", v, task.Slug, err)
	}
	// A new task starts with the draft status, so releasing it takes a second write.
	if err := board.SetStatus(task.Slug, nil); err != nil {
		return fmt.Errorf("%s: the task %s was filed but not released and stands as a draft with no run: release it with `lym board set-status` and a null status: %w", v, task.Slug, err)
	}
	return nil
}
