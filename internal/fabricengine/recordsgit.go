// recordsgit.go holds the weft-git content-sync verbs on Fabric: commitWeftLocked and PullWeft.
// It also holds commitWeftAt, which makes board's commit on weft:main without a warp tether, via Bolt.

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
	// weftWriteLockFile names the write lock inside the records lock directory,
	// so every concurrent committer contends on the same file rather than racing past the others.
	weftWriteLockFile = "weft.write.lock"
	// weftPushLockFile names the push lock that coalescePush holds for the whole loop-until-clean push window.
	// It sits in .weft/ with weftWriteLockFile, so the .weft/ git exclude already covers it.
	weftPushLockFile = "fabric.push.lock"
)

// ensureWeftLockDir creates the .weft lock directory and seeds git-exclude
// entries for fabric's lock artifacts.
func (f *Fabric) ensureWeftLockDir() (string, error) {
	return ensureWeftLockDirAt(f.records, f.weftPath)
}

// ensureWeftLockDirAt creates the .weft lock directory under weftPath.
// It also seeds the git-exclude entries for fabric's lock artifacts, so callers need no Fabric instance.
// weft is the handle on weftPath.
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
// It waits at most wait for the lock.
// Committers take the same lock, so a holder keeps a records commit from running while it works.
// On success it returns the release function and held true.
// When wait runs out first, it returns a nil release and held false.
// A wait of zero reports held false without trying.
// An error reports a failed lock directory creation or lock call.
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
// They are the .weft/ lock directory, the lymdirs.DotLymDirName directory and the kept directory's .tmp-* temp files.
// The temp-file line opens with **/ so it matches under every anchor, since _lym can sit below an anchor subdirectory.
// Each missing entry is appended line-exact and idempotently.
// Exclude is used instead of a committed .gitignore: it needs no commit and no new file in the weft root.
// Without these excludes, a weft worktree reports the artifacts as untracked dirt, which makes it look dirty.
// The exclude file lives in the repo's common gitdir, so one seeding covers every linked weft worktree.
// Excludes are evaluated at status time, so the seeding also clears artifacts already shown as untracked.
// It cannot untrack files that a prior sync already committed.
// weft is the handle on weftPath.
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

// weftPathspecFilter reads which plain pathspec entries match a path of the weft worktree.
// It returns the entries fabriccore keeps for git add, with whether at least one plain entry survived.
// weft is the handle on weftPath.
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
// It lists the tracked files and the untracked files git does not ignore, the same matching git add uses.
// An ignored file matching the entry must not count as a match:
// git add then refuses the entry and fails the whole staging invocation.
// weft is the handle on weftPath.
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
// One `Key: Value` line per trailer follows, in order.
// Any other path staged in the weft index stays staged and stays out of the commit.
// It takes the weft write lock and never pushes.
//
// A trailer with a key outside [A-Za-z][A-Za-z0-9-]*, or a value that is empty or holds a line break, is refused first.
// git refuses a relPath that matches no tracked or present file, and the error is returned.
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

	sha, err = weft.CommitPathAllowEmpty(message, fabriclayout.ScopedPathspec(l.AnchorRel, []string{relPath})[0])
	if err != nil {
		return "", false, err
	}
	rec.Append(fabriclayout.KindCommitCreated, weftPath, sha)
	return sha, true, nil
}

// commitWeftLocked stages and commits pathspec-scoped changes in the weft worktree under message.
// The weft write lock must already be held.
// With allowEmpty, an empty commit lands when there is nothing to commit.
func (f *Fabric) commitWeftLocked(pathspec []string, message string, allowEmpty bool) (sha string, committed bool, err error) {
	nothingStaged := func() (string, bool, error) {
		if !allowEmpty {
			return "", false, nil
		}
		sha, err := f.records.CommitEmpty(message)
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

	sha, committed, err = f.records.StageAndCommit(message, filteredPathspec)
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

// recordPushIfAdvanced records KindBranchPushed for repo's current branch.
// It does so only when the unpushed state proves a real true -> false transition across the push call already made.
// hasUnpushedErr must be nil, hasUnpushedBefore must be true, and repo.HasUnpushed() sampled now must report false.
// A nil return from the push is not enough evidence: a push with nothing to push also returns nil,
// and a detached push can leave a rejection unreported to its caller.
// The entry's detail names side, repoPath and the branch's configured remote.
// If either HasUnpushed sample or CurrentBranch errors, nothing is recorded and the error is not
// propagated: a failure to observe is not a failure to push.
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

// appendBranchPushed records on rec a push of the checked-out branch of repo, of side at repoPath.
// A branch that cannot be read records nothing.
func appendBranchPushed(rec *Mutations, repo *gitrepo.Repo, side, repoPath string) {
	branch, err := repo.CurrentBranch()
	if err != nil {
		return
	}
	// The configured remote is only trace evidence.
	// When it cannot be read, the remote stays empty and the record is still written.
	remote, set, err := repo.LocalConfig("branch." + branch + ".remote")
	if err != nil || !set {
		remote = ""
	}
	rec.AppendRef(fabriclayout.KindBranchPushed, branch, refDetail(side, repoPath, remote))
}

// PullWeft fast-forwards the weft worktree from its upstream.
// It does nothing when opts.SkipGit is set.
func (f *Fabric) PullWeft(opts SyncOptions) error {
	if opts.SkipGit {
		return nil
	}
	return f.records.Pull()
}

// commitWeftAt stages everything at weftPath and commits it, with no warp branch or Warp-SHA trailer.
// Returns ("", false, nil) when opts.SkipGit is true.
// It does not acquire the weft write lock; the caller is responsible for synchronization.
// It seeds the weft artifact excludes before staging,
// so the stage-all never sweeps up machine-local scratch, even in a repo no other verb has seeded.
// weft is the handle on weftPath.
func commitWeftAt(weft *gitrepo.Repo, weftPath, message string, opts SyncOptions) (sha string, committed bool, err error) {
	if opts.SkipGit {
		return "", false, nil
	}
	if err := seedWeftArtifactExcludes(weft, weftPath); err != nil {
		return "", false, err
	}
	return weft.StageAllAndCommit(message)
}
