// mergepaths.go maps conflicted paths of a merge onto the single visible worktree.
// It resolves the geometry a merge call needs and hands the mapping this host's path separator.

package fabricengine

import (
	"os"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// resolveMergeGeometry resolves the anchor-relative path and the repo-wide wired junction names.
// A merge call needs both to map conflicted paths onto the visible worktree.
// It takes the caller's already-resolved location, so a merge resolves the worktree once.
// It runs once per merge call, before any mutation, and is not cached on the Fabric handle:
// a merge is rare, so one extra config read is cheap, and a reconcile may have changed the config since.
// The config base is not l's WorktreePath(); RepoWiredNames derives the repo-wide `weft:main` base itself.
func resolveMergeGeometry(l *lymcwd.Location) (anchorRel string, wiredNames []string, err error) {
	wiredNames, err = RepoWiredNames(l)
	if err != nil {
		return "", nil, err
	}
	return l.AnchorRel, wiredNames, nil
}

// unifyConflictPaths maps warpConflicts and weftConflicts onto one lexically sorted, worktree-relative path list.
// A warp path is already repo-root-relative and passes through unchanged.
// A weft path maps by identity when it lies under a wired name below anchorRel.
// A weft path outside the wired set, or a path produced by both sides, sets unmappable,
// and the list then lacks a path that is still unmerged.
// Paths use forward-slash git-style form, the form git itself reports.
// anchorRel is the one OS-separator argument.
// The result is never nil and holds no duplicates.
func unifyConflictPaths(warpConflicts, weftConflicts []string, anchorRel string, wiredNames []string) (unified []string, unmappable bool) {
	return fabriccore.UnifyConflictPaths(warpConflicts, weftConflicts, anchorRel, wiredNames, os.PathSeparator)
}
