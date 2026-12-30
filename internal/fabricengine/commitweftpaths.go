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
// It takes the weft write lock itself, so concurrent calls do not race on the git index lock.
// It never pushes.
// opts.SkipGit or an empty relPaths commits nothing, takes no lock and records nothing.
// A landed commit is appended to rec;
// pass a throwaway recorder when there is no verb outcome to record it in.
func CommitRecordsPaths(rec *Mutations, weftPath, anchorRel string, relPaths []string, msg string, opts SyncOptions) (sha string, committed bool, err error) {
	return commitRecordsPaths(rec, newSnapshotReader().repo(weftPath), weftPath, anchorRel, relPaths, msg, opts)
}

// commitRecordsPaths stages and commits exactly relPaths, scoped under anchorRel,
// through weft, the repository of the weft worktree at weftPath.
// It takes the weft write lock itself and never pushes.
// opts.SkipGit or an empty relPaths commits nothing, takes no lock and records nothing.
// A landed commit is appended to rec.
func commitRecordsPaths(rec *Mutations, weft *gitrepo.Repo, weftPath, anchorRel string, relPaths []string, msg string, opts SyncOptions) (sha string, committed bool, err error) {
	if opts.SkipGit {
		return "", false, nil
	}
	if len(relPaths) == 0 {
		return "", false, nil
	}

	return commitRecords(rec, weft, weftPath, writtenRecordsCommit(weft, anchorRel, relPaths, msg))
}

// commitRecordsPathsHeld stages and commits relPaths for a caller that already holds the weft write lock of weftPath.
// It expects non-empty relPaths and a caller that has already honoured opts.SkipGit; opts is not read here.
// It refuses while the worktree holds files of a replay's unfinished branch move.
func commitRecordsPathsHeld(rec *Mutations, weft *gitrepo.Repo, weftPath, anchorRel string, relPaths []string, msg string, opts SyncOptions) (sha string, committed bool, err error) {
	return commitRecordsHeld(rec, weft, weftPath, writtenRecordsCommit(weft, anchorRel, relPaths, msg))
}

// recordsCommit is one commit of a few named files to a weft worktree.
type recordsCommit struct {
	// anchorRel is the directory the written paths are relative to, itself relative to the worktree's root.
	anchorRel string
	message   string
	// write writes the files and returns their paths, which are all the commit takes.
	write func() ([]string, error)
	// commit commits paths, relative to the worktree's root, under message.
	commit func(message string, paths []string) (sha string, committed bool, err error)
}

// writtenRecordsCommit returns the commit under msg of relPaths, files already written and relative to anchorRel.
func writtenRecordsCommit(weft *gitrepo.Repo, anchorRel string, relPaths []string, msg string) recordsCommit {
	return recordsCommit{
		anchorRel: anchorRel,
		message:   msg,
		write:     func() ([]string, error) { return relPaths, nil },
		commit:    weft.StageAndCommit,
	}
}

// commitRecords runs the write of commit and commits the paths it returns, both under one hold of the weft write lock.
// weft is the repository of the weft worktree at weftPath.
// It refuses, with the write never run, while the worktree holds files of a replay's unfinished branch move.
// A landed commit is appended to rec.
// It never pushes.
func commitRecords(rec *Mutations, weft *gitrepo.Repo, weftPath string, commit recordsCommit) (sha string, committed bool, err error) {
	lockDir, err := ensureWeftLockDirAt(weft, weftPath)
	if err != nil {
		return "", false, err
	}
	l, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	defer func() { _ = l.Release() }()

	return commitRecordsHeld(rec, weft, weftPath, commit)
}

// commitRecordsHeld runs the write of commit and commits the paths it returns.
// The caller already holds the weft write lock of weftPath.
// It refuses, with the write never run, while the worktree holds files of a replay's unfinished branch move.
// A landed commit is appended to rec.
func commitRecordsHeld(rec *Mutations, weft *gitrepo.Repo, weftPath string, commit recordsCommit) (sha string, committed bool, err error) {
	if err := refuseHalfMoved(weft, weftPath, nil); err != nil {
		return "", false, err
	}
	paths, err := commit.write()
	if err != nil {
		return "", false, err
	}
	sha, committed, err = commit.commit(commit.message, fabriclayout.ScopedPathspec(commit.anchorRel, paths))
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

// UnstageAnchoredPaths puts the index entries of relPaths back to HEAD's in the run-records worktree of l.
// The paths are relative to the anchor, and the files stay as they are.
// It takes the weft write lock.
func UnstageAnchoredPaths(l *lymcwd.Location, relPaths []string) error {
	if len(relPaths) == 0 {
		return nil
	}
	weftPath := RecordsWorktree(l)
	weft := newSnapshotReader().repo(weftPath)
	lockDir, err := ensureWeftLockDirAt(weft, weftPath)
	if err != nil {
		return err
	}
	held, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	defer func() { _ = held.Release() }()
	return weft.UnstagePaths(fabriclayout.ScopedPathspec(l.AnchorRel, relPaths))
}

// AnchoredPathHasContent reports whether the anchor-relative relPath matches content in the run-records worktree.
// Matching content is either of two things:
// a path the worktree's index tracks, even when deleted from disk, or an untracked, non-ignored file.
// Git refuses a commit pathspec that matches nothing,
// so check this before committing a possibly empty directory.
func AnchoredPathHasContent(l *lymcwd.Location, relPath string) (bool, error) {
	weftPath := RecordsWorktree(l)
	return entryMatchesWeft(newSnapshotReader().repo(weftPath), weftPath, fabriclayout.ScopedPathspec(l.AnchorRel, []string{relPath})[0])
}
