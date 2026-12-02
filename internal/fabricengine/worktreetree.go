// worktreetree.go — the read-only tree-id reads a caller uses to tell whether the code checkout changed:
// the tree a `git add -A` would stage, and the paths that differ between two trees.

package fabricengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// WorktreeTreeID returns the id of the git tree that `git add -A` would stage from the code checkout's working tree.
// Uncommitted edits count, so a committed change and the same bytes left uncommitted give the same id.
// The checkout's exclude and ignore files apply to untracked paths, and every tracked file stays in the tree.
// The real index, HEAD and every ref are left untouched.
func (f *Fabric) WorktreeTreeID() (string, error) {
	tree, err := f.code.WorktreeTree()
	if err != nil {
		return "", fmt.Errorf("fabricengine: worktree tree id: %w", err)
	}
	return tree, nil
}

// ChangedPathsBetween returns the paths that differ between the git trees fromTree and toTree.
// The paths are checkout-relative with forward slashes, sorted, and a rename counts as a delete and an add.
// A tree id git no longer holds is an error.
func (f *Fabric) ChangedPathsBetween(fromTree, toTree string) ([]string, error) {
	paths, err := f.code.ChangedPaths(fromTree, toTree, gitrepo.DiffQuery{})
	if err != nil {
		return nil, fmt.Errorf("fabricengine: changed paths between %s and %s: %w", fromTree, toTree, err)
	}
	slices.Sort(paths)
	return paths, nil
}
