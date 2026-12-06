// starttree.go reads the tree a `lym gate test` call starts on, once per call:
// HEAD's tree and commit and the worktree's dirty paths, which the green record and the `lym` prebuild read.

package gatecli

import (
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// startTree is the tree a call starts on, read once before its first tier.
type startTree struct {
	// root is the worktree root it was read at.
	root string
	// tree and commit are HEAD's tree and commit.
	tree, commit string
	// dirty are the paths `git status` reports, empty for a clean worktree.
	dirty []string
}

// readStartTree reads the tree a call at root starts on.
// frontTree is the identity the front of a detached run read before it started the runner, nil for any other call.
// When its tree is HEAD's tree it gives the dirty paths, so the call runs no `git status` of its own.
// The boolean is false when HEAD or the dirty paths cannot be read; the failure is logged.
func readStartTree(root string, frontTree *treeRecord) (startTree, bool) {
	tree, commit, err := headIdentity(root)
	if err != nil {
		logger.Warn("gate test: could not read HEAD, so the call keeps no green record and builds lym afresh", "cause", err)
		return startTree{}, false
	}
	if frontTree != nil && frontTree.Tree == tree {
		return startTree{root: root, tree: tree, commit: commit, dirty: frontTree.Dirty}, true
	}
	dirty, err := verifytree.DirtyPaths(root)
	if err != nil {
		logger.Warn("gate test: could not check the worktree for changes, so the call keeps no green record and builds lym afresh", "cause", err)
		return startTree{}, false
	}
	return startTree{root: root, tree: tree, commit: commit, dirty: dirty}, true
}

// lymStamp returns the VCS identity a `lym` built from the tree carries, as gaterun.BuildStamp renders it:
// HEAD's commit, and whether `git status` reports a change, as the Go toolchain stamps them.
func (s startTree) lymStamp() string {
	return gaterun.BuildStamp(s.commit, len(s.dirty) > 0)
}

// lymBuild returns the build of `lym` a tier run of run makes for request, kept in the hub's store.
func lymBuild(run tierRun, request testRequest) gaterun.LymBuild {
	return gaterun.LymBuild{
		GoBinary: request.goBinary, Root: request.root, Parallel: run.tier.Parallel, StoreDir: request.prebuiltStore,
		PipeWait: request.pipeWaitDelay, Stamp: request.lymStamp,
	}
}
