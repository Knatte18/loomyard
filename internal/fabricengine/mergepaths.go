// mergepaths.go resolves the geometry a merge call needs to map conflicted paths onto the single visible worktree.

package fabricengine

import "github.com/Knatte18/loomyard/internal/lymcwd"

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
