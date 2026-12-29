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
// runRecordRels are directories of run records, relative to l's anchor.
// Their entries stay tracked in the index but are never written to disk.
// Do not replace this with a full checkout and a removal afterwards: run records are read from disk.
// It returns those of runRecordRels that startPoint tracks anything under,
// so the caller's first commit has their deletions to stage.
func createWeftWorktreeDroppingRuns(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, branch, startPoint string, runRecordRels []string) (trackedRels []string, err error) {
	weftPath := RecordsWorktreePath(l, slug)
	weftRepoRoot, err := RecordsRepoRoot(l)
	if err != nil {
		return nil, fmt.Errorf("resolve weft repo root: %w", err)
	}
	if err := containedWorktreeAdd(reader.repo(weftRepoRoot), weftRepoRoot, l.HubPath, weftPath, gitrepo.WorktreeAdd{NewBranch: branch, Start: startPoint, NoCheckout: true}); err != nil {
		return nil, fmt.Errorf("create weft worktree %q for branch %q failed: %w", weftPath, branch, err)
	}
	rec.Append(fabriclayout.KindWorktreeCreated, weftPath, "")
	rec.AppendRef(fabriclayout.KindBranchCreated, branch, refDetail("records", weftRepoRoot, ""))

	if err := readHeadIntoIndex(weftPath, false); err != nil {
		return nil, fmt.Errorf("populate weft index in %q: %w", weftPath, err)
	}
	for _, rel := range runRecordRels {
		root := filepath.ToSlash(fabriclayout.ScopedPathspec(l.AnchorRel, []string{rel})[0])
		tracked, err := pathTracked(reader.repo(weftPath), weftPath, root)
		if err != nil {
			return nil, err
		}
		if !tracked {
			continue
		}
		if err := unstageTree(weftPath, root); err != nil {
			return nil, fmt.Errorf("drop run records from weft index in %q: %w", weftPath, err)
		}
		trackedRels = append(trackedRels, rel)
	}
	if err := writeIndexToWorktree(weftPath); err != nil {
		return nil, fmt.Errorf("write weft worktree %q: %w", weftPath, err)
	}
	if len(trackedRels) > 0 {
		if err := readHeadIntoIndex(weftPath, true); err != nil {
			return nil, fmt.Errorf("restore run records in weft index in %q: %w", weftPath, err)
		}
	}
	if _, err := ensureWeftLockDirAt(reader.repo(weftPath), weftPath); err != nil {
		return nil, fmt.Errorf("create weft lock dir in %q: %w", weftPath, err)
	}
	return trackedRels, nil
}
