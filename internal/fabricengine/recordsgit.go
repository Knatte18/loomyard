// recordsgit.go holds the weft-git content-sync verbs: weft commits, the records write lock and PullWeft.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

const (
	// weftWriteLockFile names the write lock inside the records lock directory.
	weftWriteLockFile = "weft.write.lock"
	// weftPushLockFile names the push lock held for the whole loop-until-clean push window.
	weftPushLockFile = "fabric.push.lock"
)

func (f *Fabric) ensureWeftLockDir() (string, error) {
	return ensureWeftLockDirAt(f.records, f.weftPath)
}

// ensureWeftLockDirAt creates the .weft lock directory under weftPath.
// It also seeds the git-exclude entries for fabric's lock artifacts.
func ensureWeftLockDirAt(weft *gitrepo.Repo, weftPath string) (string, error) {
	dir := fabriclayout.RecordsLockDirPath(weftPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("fabricengine: mkdir weft lock dir: %w", err)
	}
	if err := seedWeftArtifactExcludes(weft, weftPath); err != nil {
		return "", err
	}
	return dir, nil
}

// HoldRecordsWriteLock takes the combined records write lock of the records worktree at recordsWorktreePath exclusively.
// Committers take the same lock, so a holder keeps a records commit from running while it works.
// It waits at most wait; when that runs out, it returns a nil release and held false.
// A wait of zero reports held false without trying.
func HoldRecordsWriteLock(recordsWorktreePath string, wait time.Duration) (release func() error, held bool, err error) {
	lockDir, err := ensureWeftLockDirAt(newSnapshotReader("", nil).repo(recordsWorktreePath), recordsWorktreePath)
	if err != nil {
		return nil, false, err
	}
	l, acquired, err := lock.AcquireWriteLockWithin(filepath.Join(lockDir, weftWriteLockFile), wait)
	if err != nil {
		return nil, false, fmt.Errorf("fabricengine: hold records write lock in %s: %w", recordsWorktreePath, err)
	}
	if !acquired {
		return nil, false, nil
	}
	return l.Release, true, nil
}

// seedWeftArtifactExcludes adds the weft repo's never-tracked operational artifacts to its .git/info/exclude.
// Without them a weft worktree reports the artifacts as untracked dirt.
// The temp-file line opens with **/ so it matches under every anchor, since _lym can sit below an anchor subdirectory.
// Each missing entry is appended idempotently.
// The exclude file lives in the common gitdir, so one seeding covers every linked weft worktree.
// It cannot untrack files that a prior sync already committed.
func seedWeftArtifactExcludes(weft *gitrepo.Repo, weftPath string) error {
	_, _, err := mutateGitExclude(weft, weftPath, func(content string) (string, error) {
		keptTempLine := "**/" + lymdirs.LymDirName + "/" + lymdirs.KeptDirName + "/**/.tmp-*"
		return fabriccore.WithExcludeLines(content, []string{fabriclayout.RecordsLockDirName + "/", lymdirs.DotLymDirName + "/", keptTempLine}), nil
	})
	if err != nil {
		return fmt.Errorf("fabricengine: seed weft artifact excludes in %s: %w", weftPath, err)
	}
	return nil
}

// warpHeadSHA returns the warp repo's HEAD SHA.
// On an unborn HEAD with zero commits, it reports unborn as true and returns no error.
func (f *Fabric) warpHeadSHA() (sha string, unborn bool, err error) {
	sha, err = f.code.CurrentSHA()
	if err == nil {
		return sha, false, nil
	}
	if errors.Is(err, gitrepo.ErrNoCommits) {
		return "", true, nil
	}
	return "", false, err
}

// weftPathspecFilter returns the pathspec entries to give git add, with whether at least one plain entry survived.
func weftPathspecFilter(weft *gitrepo.Repo, weftPath string, pathspec []string) (filtered []string, positive bool, err error) {
	matched := map[string]bool{}
	for _, entry := range fabriccore.PlainPathspecEntries(pathspec) {
		if matched[entry], err = entryMatchesWeft(weft, weftPath, entry); err != nil {
			return nil, false, err
		}
	}
	filtered, positive = fabriccore.FilterWeftPathspec(pathspec, matched)
	return filtered, positive, nil
}

// entryMatchesWeft reports whether pathspec entry matches a path in the weft repo's index or worktree.
// An ignored file matching the entry must not count as a match.
// git add then refuses the entry and fails the whole staging invocation.
func entryMatchesWeft(weft *gitrepo.Repo, weftPath, entry string) (bool, error) {
	matches, err := weft.Files(gitrepo.FileQuery{Tracked: true, Untracked: true, Pathspec: []string{entry}})
	if err != nil {
		return false, fmt.Errorf("fabricengine: match pathspec entry %s against the weft index and worktree in %s: %w", entry, weftPath, err)
	}
	return len(matches) > 0, nil
}

// commitEmptySnapshot lands an empty weft commit with commitMessage and records its correspondence to warpSHA.
func (f *Fabric) commitEmptySnapshot(commitMessage, warpSHA string) (sha string, committed bool, err error) {
	sha, err = f.records.CommitEmpty(commitMessage)
	if err != nil {
		return "", false, err
	}
	if err := f.RecordCorrespondence(warpSHA, sha); err != nil {
		return sha, true, err
	}
	return sha, true, nil
}

// CommitEmptyWithTrailers commits the anchor-relative relPath alone on the weft, with msg and a trailer block.
// It always lands a commit, an empty one when relPath is unchanged, so the trailers have a commit to sit on.
// The block holds `Warp-SHA: <the warp checkout's HEAD>`, left out while the warp has no commit.
// The trailers follow in order.
// Any other path staged in the weft index stays out of the commit.
// It takes the weft write lock and never pushes.
// Inside a tent, the host makes the commit when l's records worktree is that of the session's own pair.
// A trailer with a key outside [A-Za-z][A-Za-z0-9-]*, or an empty value or one holding a line break, is refused first.
// git refuses a relPath that matches no tracked or present file.
// opts.SkipGit returns ("", false, nil).
func CommitEmptyWithTrailers(rec *Mutations, l *lymcwd.Location, relPath, msg string, trailers []fabriclayout.Trailer, opts SyncOptions) (sha string, committed bool, err error) {
	for _, trailer := range trailers {
		if err := fabriccore.ValidateTrailer(trailer); err != nil {
			return "", false, err
		}
	}
	if opts.SkipGit {
		return "", false, nil
	}

	message, err := messageWithTrailers(l, msg, trailers)
	if err != nil {
		return "", false, err
	}

	weftPath := RecordsWorktree(l)
	weft := newSnapshotReader(l.HubPath, nil).repo(weftPath)
	lockDir, err := ensureWeftLockDirAt(weft, weftPath)
	if err != nil {
		return "", false, err
	}
	writeLock, err := lock.AcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	defer func() { _ = writeLock.Release() }()

	scoped := fabriclayout.ScopedPathspec(l.AnchorRel, []string{relPath})
	sha, routed, err := commitOwnRecordsOnHost(weftPath, TentRecordsCommit{Pathspecs: scoped, Message: message, AllowEmpty: true})
	if !routed {
		sha, err = weft.CommitPathAllowEmpty(message, scoped[0])
	}
	if err != nil {
		return "", false, err
	}
	rec.Append(fabriclayout.KindCommitCreated, weftPath, sha)
	return sha, true, nil
}

// commitWeftLocked stages and commits pathspec-scoped changes in the weft worktree under message.
// The weft write lock must already be held.
// With allowEmpty, an empty commit lands when there is nothing to commit.
// Inside a tent, the host makes the commit when the weft worktree is the records worktree of the session's own pair.
func (f *Fabric) commitWeftLocked(pathspec []string, message string, allowEmpty bool) (sha string, committed bool, err error) {
	nothingStaged := func() (string, bool, error) {
		if !allowEmpty {
			return "", false, nil
		}
		sha, routed, err := commitOwnRecordsOnHost(f.weftPath, TentRecordsCommit{Message: message, AllowEmpty: true})
		if !routed {
			sha, err = f.records.CommitEmpty(message)
		}
		if err != nil {
			return "", false, err
		}
		return sha, true, nil
	}

	filteredPathspec, positive, err := weftPathspecFilter(f.records, f.weftPath, pathspec)
	if err != nil {
		return "", false, err
	}
	if !positive {
		return nothingStaged()
	}

	sha, routed, err := commitOwnRecordsOnHost(f.weftPath, TentRecordsCommit{Pathspecs: filteredPathspec, Message: message})
	committed = sha != ""
	if !routed {
		sha, committed, err = f.records.StageAndCommit(message, filteredPathspec)
	}
	if err != nil {
		if strings.Contains(err.Error(), "did not match any files") {
			return nothingStaged()
		}
		return "", false, err
	}
	if !committed {
		return nothingStaged()
	}
	return sha, true, nil
}

// recordPushIfAdvanced records KindBranchPushed for repo's current branch after a push call already made.
// It records only when the unpushed state went from true to false across that call.
// A nil return from the push is not enough evidence: a push with nothing to push also returns nil,
// and a detached push can leave a rejection unreported.
// If either HasUnpushed sample or CurrentBranch errors, nothing is recorded and the error is not propagated.
func recordPushIfAdvanced(rec *Mutations, repo *gitrepo.Repo, side, repoPath string, hasUnpushedBefore bool, hasUnpushedErr error) {
	if hasUnpushedErr != nil || !hasUnpushedBefore {
		return
	}
	stillUnpushed, err := repo.HasUnpushed()
	if err != nil || stillUnpushed {
		return
	}
	appendBranchPushed(rec, repo, side, repoPath)
}

// appendBranchPushed records on rec a push of the checked-out branch of repo.
// A branch that cannot be read records nothing.
func appendBranchPushed(rec *Mutations, repo *gitrepo.Repo, side, repoPath string) {
	branch, err := repo.CurrentBranch()
	if err != nil {
		return
	}
	// The configured remote is only trace evidence, so an unreadable one stays empty.
	remote, set, err := repo.LocalConfig("branch." + branch + ".remote")
	if err != nil || !set {
		remote = ""
	}
	rec.AppendRef(fabriclayout.KindBranchPushed, branch, refDetail(side, repoPath, remote))
}

// PullWeft fast-forwards the weft worktree from its upstream.
// It does nothing when opts.SkipGit is set.
// Inside a tent, the host runs the pull of the session's own pair's records worktree.
func (f *Fabric) PullWeft(opts SyncOptions) error {
	if opts.SkipGit {
		return nil
	}
	if routed, err := pullOwnRecordsOnHost(f.weftPath); routed {
		return err
	}
	return f.records.Pull()
}

// commitWeftAt stages everything at weftPath and commits it, with no warp branch or Warp-SHA trailer.
// It returns ("", false, nil) when opts.SkipGit is true.
// It does not acquire the weft write lock; the caller synchronizes.
// It seeds the weft artifact excludes first, so the stage-all never sweeps up machine-local scratch.
func commitWeftAt(weft *gitrepo.Repo, weftPath, message string, opts SyncOptions) (sha string, committed bool, err error) {
	if opts.SkipGit {
		return "", false, nil
	}
	if err := seedWeftArtifactExcludes(weft, weftPath); err != nil {
		return "", false, err
	}
	return weft.StageAllAndCommit(message)
}
