// commitweftpaths.go holds the narrow weft commit helpers for explicit paths: a no-push commit and a content check.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// CommitRecordsPaths stages and commits exactly relPaths, scoped under anchorRel, in the weft worktree at weftPath.
// It takes the weft write lock itself, since independent callers would otherwise race on the git index lock.
// Inside a tent, the host makes the commit when weftPath is the records worktree of the session's own pair.
// It never pushes.
// opts.SkipGit or an empty relPaths commits nothing, takes no lock and records nothing.
// A landed commit is appended to rec; a caller with no verb outcome of its own passes a throwaway recorder.
func CommitRecordsPaths(rec *Mutations, weftPath, anchorRel string, relPaths []string, msg string, opts SyncOptions) (sha string, committed bool, err error) {
	return commitRecordsPaths(rec, newSnapshotReader("", nil).repo(weftPath), weftPath, anchorRel, relPaths, msg, opts)
}

func commitRecordsPaths(rec *Mutations, weft *gitrepo.Repo, weftPath, anchorRel string, relPaths []string, msg string, opts SyncOptions) (sha string, committed bool, err error) {
	if opts.SkipGit {
		return "", false, nil
	}
	if len(relPaths) == 0 {
		return "", false, nil
	}

	lockDir, err := ensureWeftLockDirAt(weft, weftPath)
	if err != nil {
		return "", false, err
	}
	l, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	defer func() { _ = l.Release() }()

	return commitRecordsPathsHeld(rec, weft, weftPath, anchorRel, relPaths, msg, opts)
}

// commitRecordsPathsHeld stages and commits relPaths for a caller that already holds the weft write lock of weftPath.
// It expects non-empty relPaths and a caller that has already honoured opts.SkipGit; opts is not read here.
func commitRecordsPathsHeld(rec *Mutations, weft *gitrepo.Repo, weftPath, anchorRel string, relPaths []string, msg string, opts SyncOptions) (sha string, committed bool, err error) {
	pathspecs := fabriclayout.ScopedPathspec(anchorRel, relPaths)
	sha, routed, err := commitOwnRecordsOnHost(weftPath, TentRecordsCommit{Pathspecs: pathspecs, Message: msg})
	committed = sha != ""
	if !routed {
		sha, committed, err = weft.StageAndCommit(msg, pathspecs)
	}
	if err != nil {
		return "", false, err
	}
	if committed {
		rec.Append(fabriclayout.KindCommitCreated, weftPath, sha)
	}
	return sha, committed, nil
}

// CommitAnchoredPaths stages and commits relPaths, relative to the anchor, in the run-records worktree of l.
// It never pushes.
func CommitAnchoredPaths(rec *Mutations, l *lymcwd.Location, relPaths []string, msg string, opts SyncOptions) (sha string, committed bool, err error) {
	return CommitRecordsPaths(rec, RecordsWorktree(l), l.AnchorRel, relPaths, msg, opts)
}

// AnchoredPathHasContent reports whether the anchor-relative relPath matches content in the run-records worktree.
// Matching content is either of two things:
// a path the worktree's index tracks, even when deleted from disk, or an untracked, non-ignored file.
// Git refuses a commit pathspec that matches nothing,
// so a caller checks this before committing a possibly empty directory.
func AnchoredPathHasContent(l *lymcwd.Location, relPath string) (bool, error) {
	weftPath := RecordsWorktree(l)
	return entryMatchesWeft(newSnapshotReader(l.HubPath, nil).repo(weftPath), weftPath, fabriclayout.ScopedPathspec(l.AnchorRel, []string{relPath})[0])
}
