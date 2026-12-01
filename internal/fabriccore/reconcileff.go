// reconcileff.go holds the rules of a reconcile's fast-forward of a worktree and of its wait on a held push lock.

package fabriccore

import (
	"slices"
	"time"
)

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

// WaitOnPushLockAgain reports whether a reconcile tries a records branch's locks again.
// It does while the push lock is held and the wait so far is under bound.
func WaitOnPushLockAgain(pushLockHeld bool, waited, bound time.Duration) bool {
	return pushLockHeld && waited < bound
}
