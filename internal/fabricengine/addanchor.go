// addanchor.go places a new pair at a requested anchor.
// A new pair's weft is forked at the fork point's anchor and moved to the requested anchor under a move record.
// `Add` removes that record once the pair is wired there.

package fabricengine

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// newPairAnchor returns the anchor that a new pair forked at fork moves to, or "" when no move is asked for.
// An empty request and one equal to the fork point's own anchor ask for none.
// A request that is invalid, untracked in the fork point's warp checkout, or reaches it through a link returns an error.
// It reads the warp checkout through reader and changes nothing.
func newPairAnchor(reader *snapshotReader, fork *lymcwd.Location, requested string) (string, error) {
	if requested == "" {
		return "", nil
	}
	names, err := RepoWiredNames(fork)
	if err != nil {
		return "", fmt.Errorf("load the wired names to place the new pair at %s: %w", requested, err)
	}
	if err := validateAnchorTarget(reader, fork, requested, names); err != nil {
		return "", err
	}
	anchor, err := lymcwd.ValidateAnchorRel(requested)
	if err != nil {
		return "", err
	}
	return fabriccore.NewPairAnchor(anchor, fork.AnchorRel), nil
}

// moveForkedWeftToAnchor moves the content of the new pair's forked weft from the anchor of fork to the anchor to.
// It takes the move lock and writes the move record first.
// The move is one weft commit, which also writes the marker when the branch records none.
// It leaves the record standing for the caller to remove once the pair is wired at to.
// Both locks are released on return, since only the record outlives this step.
// When the fork point tracked run records, which the fork left off the disk, their deletion is staged first.
// The move commit carries that deletion.
// runsRootRel is the run-records root, relative to an anchor.
// The weft is reached through reader.
func moveForkedWeftToAnchor(rec *Mutations, reader *snapshotReader, fork *lymcwd.Location, slug, to, runsRootRel string, runRecordsTracked bool) error {
	weftPath := RecordsWorktreePath(fork, slug)
	weft := reader.repo(weftPath)
	names, err := RepoWiredNames(fork)
	if err != nil {
		return fmt.Errorf("load the wired names to move the weft of %s to %s: %w", slug, to, err)
	}
	moveLock, acquired, err := lock.TryAcquireWriteLock(moveLockPath(weftPath))
	if err != nil {
		return fmt.Errorf("take the move lock of %s: %w", weftPath, err)
	}
	if !acquired {
		return fmt.Errorf("the move lock of the new pair %s is held by another process", slug)
	}
	defer func() { _ = moveLock.Release() }()

	record := fabriclayout.MoveRecord{A: fork.AnchorRel, B: to, Kind: fabriclayout.MoveKindMove, PID: os.Getpid(), StartTime: ownStartTime()}
	if err := writeMoveRecordFile(weftPath, record); err != nil {
		return err
	}
	lockDir, err := ensureWeftLockDirAt(weft, weftPath)
	if err != nil {
		return err
	}
	writeLock, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return fmt.Errorf("acquire the weft write lock: %w", err)
	}
	defer func() { _ = writeLock.Release() }()

	if runRecordsTracked {
		root := filepath.ToSlash(fabriclayout.ScopedPathspec(fork.AnchorRel, []string{runsRootRel})[0])
		if err := unstageTree(weftPath, root); err != nil {
			return fmt.Errorf("stage the deletion of the run records in %s: %w", weftPath, err)
		}
	}
	if _, found, err := committedMarker(weft, weftPath, "HEAD"); err != nil {
		return err
	} else if !found {
		if err := stageNewMarker(weft, weftPath, to); err != nil {
			return err
		}
	}
	_, err = moveWeftContent(rec, weft, weftPath, fork.AnchorRel, to, names, anchorSeams{})
	return err
}

// stageNewMarker writes anchor into the marker file of the weft worktree at weftPath and stages it.
// It is for a branch that records no marker.
// The move commit names the marker by pathspec, which git matches only for a path it knows.
// weft is the handle on weftPath.
func stageNewMarker(weft *gitrepo.Repo, weftPath, anchor string) error {
	root, err := os.OpenRoot(weftPath)
	if err != nil {
		return fmt.Errorf("open the weft root %s: %w", weftPath, err)
	}
	defer func() { _ = root.Close() }()
	if err := root.WriteFile(lymcwd.AnchorFileName, []byte(anchor+"\n"), 0o644); err != nil {
		return fmt.Errorf("write %s in %s: %w", lymcwd.AnchorFileName, weftPath, err)
	}
	if err := weft.StageResolved([]string{lymcwd.AnchorFileName}); err != nil {
		return fmt.Errorf("stage %s in %s: %w", lymcwd.AnchorFileName, weftPath, err)
	}
	return nil
}
