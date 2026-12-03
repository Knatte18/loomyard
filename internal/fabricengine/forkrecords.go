// forkrecords.go forks a new pair's weft branch without the parent's committed run records.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// createWeftWorktreeDroppingRuns creates a weft worktree on branch, forked from startPoint.
// The run-records root, runsRootRel under l's anchor, stays out of the working tree.
// It reports whether startPoint tracks anything under that root, so the caller's first commit has deletions to stage.
// The root's entries stay tracked in the index but are never written to disk.
// Run records are read from disk, so a removal after a full checkout would not do.
func createWeftWorktreeDroppingRuns(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, branch, startPoint, runsRootRel string) (rootTracked bool, err error) {
	weftPath := RecordsWorktreePath(l, slug)
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return false, fmt.Errorf("resolve weft repo root: %w", err)
	}
	if err := containedWorktreeAdd(reader.repo(weftRepoRoot), weftRepoRoot, l.HubPath, weftPath, gitrepo.WorktreeAdd{NewBranch: branch, Start: startPoint, NoCheckout: true}); err != nil {
		return false, fmt.Errorf("create weft worktree %q for branch %q failed: %w", weftPath, branch, err)
	}
	rec.Append(fabriclayout.KindWorktreeCreated, weftPath, "")
	rec.AppendRef(fabriclayout.KindBranchCreated, branch, refDetail("records", weftRepoRoot, ""))

	root := fabriclayout.ScopedPathspec(l.AnchorRel, []string{runsRootRel})[0]
	root = filepath.ToSlash(root)

	if err := readHeadIntoIndex(weftPath, false); err != nil {
		return false, fmt.Errorf("populate weft index in %q: %w", weftPath, err)
	}
	rootTracked, err = pathTracked(reader.repo(weftPath), weftPath, root)
	if err != nil {
		return false, err
	}
	if rootTracked {
		if err := unstageTree(weftPath, root); err != nil {
			return false, fmt.Errorf("drop run records from weft index in %q: %w", weftPath, err)
		}
	}
	if err := writeIndexToWorktree(weftPath); err != nil {
		return false, fmt.Errorf("write weft worktree %q: %w", weftPath, err)
	}
	if rootTracked {
		if err := readHeadIntoIndex(weftPath, true); err != nil {
			return false, fmt.Errorf("restore run records in weft index in %q: %w", weftPath, err)
		}
	}
	if _, err := ensureWeftLockDirAt(reader.repo(weftPath), weftPath); err != nil {
		return false, fmt.Errorf("create weft lock dir in %q: %w", weftPath, err)
	}
	return rootTracked, nil
}
