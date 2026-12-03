// forkrecords.go forks a new pair's weft branch without the parent's shed run records.
//
// A weft branch forked from its parent inherits every committed run directory the parent carries.
// That includes a run record for the child's own slug, which makes the child's seed refuse a disagreeing one.
// createWeftWorktreeDroppingRuns stops the inheritance at its source:
// it never writes the run-records root to the new worktree's disk,
// and Add's first weft commit records the root's deletion.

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
// It reports whether startPoint tracks anything under that root.
// That is what tells the caller its first commit has deletions to stage.
//
// The fork is `worktree add --no-checkout`, so nothing is written yet.
// The worktree and branch creations are recorded right after it succeeds.
// The working tree is then written from the index.
// When the root is untracked, `read-tree HEAD` and `checkout-index -a -u` write everything.
// When it is tracked, the root leaves the index (`rm -r --cached`) for the write-out.
// The root is then restored from HEAD (`read-tree -m HEAD`), so its entries stay tracked but absent on disk.
// The drop is an index manipulation on a worktree that never had the files, so it deletes nothing.
// Its index and write-out primitives run from destroy.go all the same, since elsewhere they could overwrite work.
// An index-only removal after a full checkout would not do: run records are read from disk.
// The weft repository is reached through reader.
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
