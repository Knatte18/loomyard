// Package mergekit builds the landing deps a test merges a parent branch over, on a real task pair.
// The merge it serves is the production one: every seam of the deps reads the pair through its real code.
package mergekit

import (
	"context"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
)

// CleanMerge returns the conflict-free merge of parentBranch into a task pair, for the row producer.
// task is the pair's code worktree.
// A conflicting merge is aborted, so no conflict session runs.
func CleanMerge(t testing.TB, task, taskBranch, parentBranch, producer string) func(context.Context) (string, string, error) {
	t.Helper()
	deps := LandingDeps(t, task, taskBranch, parentBranch)
	return func(ctx context.Context) (string, string, error) {
		return landingshed.MergeParentCleanIntoWork(ctx, deps, producer)
	}
}

// LandingDeps returns the landing deps a parent merge reads, over the task pair whose code worktree is task.
// No lock store is wired, so a merge waits on no other run.
func LandingDeps(t testing.TB, task, taskBranch, parentBranch string) landingshed.Deps {
	t.Helper()
	open := func() (*fabricengine.Fabric, error) {
		location, err := lymcwd.ResolveWorktree(task)
		if err != nil {
			return nil, err
		}
		return fabricengine.Open(location)
	}
	scratch := t.TempDir()
	return landingshed.Deps{
		WorktreeRoot:    task,
		TaskBranch:      taskBranch,
		ParentBranch:    parentBranch,
		ScratchDir:      scratch,
		StencilsDir:     scratch,
		OpenFabric:      open,
		Shuttle:         &shedfake.MergeShuttle{},
		MergeRecordPath: landingshed.MergeRecordPath(scratch),
		TaskHead:        func() (string, error) { return gitrepo.New(task).CurrentSHA() },
		ReadParentTips: func(fetch bool) (fabriclayout.ParentTips, error) {
			fabric, err := open()
			if err != nil {
				return fabriclayout.ParentTips{}, err
			}
			return fabric.ReadParentTips(parentBranch, fetch)
		},
	}
}
