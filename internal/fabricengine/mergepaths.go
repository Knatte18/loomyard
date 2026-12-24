// mergepaths.go resolves the geometry a merge call needs to map conflicted paths onto the single visible worktree.

package fabricengine

import "github.com/Knatte18/loomyard/internal/lymcwd"

// resolveMergeGeometry resolves the anchor-relative path and the repo-wide wired junction names.
// Do not cache them on the Fabric handle, since a reconcile may have changed the config since the last merge.
func resolveMergeGeometry(l *lymcwd.Location) (anchorRel string, wiredNames []string, err error) {
	wiredNames, err = RepoWiredNames(l)
	if err != nil {
		return "", nil, err
	}
	return l.AnchorRel, wiredNames, nil
}
