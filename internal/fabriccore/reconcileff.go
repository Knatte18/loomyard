// reconcileff.go holds the rule of a reconcile's fast-forward of a worktree.

package fabriccore

import "slices"

// DirtyPathsOnFastForward returns the tracked dirty paths that a fast-forward changes, in the order of dirty.
// touched holds the paths the move changes, and dirty the tracked paths with uncommitted changes.
// Any returned path means the branch is dirty and must not move; none means it fast-forwards.
func DirtyPathsOnFastForward(touched, dirty []string) []string {
	var blocking []string
	for _, path := range dirty {
		if slices.Contains(touched, path) {
			blocking = append(blocking, path)
		}
	}
	return blocking
}
