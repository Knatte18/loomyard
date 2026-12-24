// warplayout.go derives the Location of each warp worktree from the caller's already-resolved Location.

package fabricengine

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// warpLayoutFor returns the Location of the warp worktree at worktreeRoot, at that worktree's own anchor.
func warpLayoutFor(l *lymcwd.Location, worktreeRoot string) (*lymcwd.Location, error) {
	if filepath.Dir(worktreeRoot) != l.HubPath {
		return lymcwd.ResolveWorktree(worktreeRoot)
	}

	// A hub sibling gets its own anchor from its own marker, so the Location is named rather than copied from l.
	return lymcwd.NamedWorktree(l.HubPath, filepath.Base(filepath.Clean(worktreeRoot)))
}
