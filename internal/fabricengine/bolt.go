// bolt.go defines Bolt, the handle over the unpaired weft:main area of a repo.
// It exposes that area as a self-contained unit through Commit/CommitWritten/Push/Sync,
// so a caller outside this package never has to spell "weft" to reach it.

package fabricengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// Bolt is a handle over a single weft:main-backed repo path with no paired warp side.
// It never constructs any geometry token itself.
type Bolt struct {
	path string
}

// NewBolt returns a Bolt over the repo at repoPath.
func NewBolt(repoPath string) *Bolt {
	return &Bolt{path: repoPath}
}

// Commit stages and commits every change in the Bolt's repo under message.
// It adds no warp trailer and records no correspondence.
// Commit first seeds the repo's git excludes for the weft's never-tracked artifacts.
// Machine-local scratch under a .lym directory is then never staged, whichever command seeded the repo before.
func (b *Bolt) Commit(message string, opts SyncOptions) (sha string, committed bool, err error) {
	return commitWeftAt(b.path, message, opts)
}

// CommitWritten runs write under the board write lock and commits exactly the repo-relative paths write returns,
// so unrelated dirty files in the repo stay for the next sync.
// The lock is released only after the commit, so no concurrent commit captures a half-written file.
//
// A write error is returned unwrapped and nothing is committed.
// An empty path list commits nothing and returns committed == false.
// A path that no longer exists stages its deletion, and one HEAD does not hold either is left out.
// With opts.SkipGit, write still runs under the lock but nothing is committed.
// It never pushes; callers push with Push afterwards, outside the write lock.
func (b *Bolt) CommitWritten(message string, write func() ([]string, error), opts SyncOptions) (sha string, committed bool, err error) {
	l, err := b.acquireWriteLock()
	if err != nil {
		return "", false, err
	}
	defer func() { _ = l.Release() }()

	writtenPaths, err := write()
	if err != nil {
		return "", false, err
	}
	if opts.SkipGit {
		return "", false, nil
	}
	repo := gitrepo.New(b.path)
	stageable, err := stageablePaths(repo, b.path, writtenPaths)
	if err != nil {
		return "", false, err
	}
	return repo.StageAndCommit(message, fabriclayout.ScopedPathspec(".", stageable))
}

// acquireWriteLock takes the board write lock of the Bolt's checkout, waiting while another holder has it.
func (b *Bolt) acquireWriteLock() (*lock.FileLock, error) {
	path, err := BoltLockPath(b.path, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return nil, err
	}
	l, err := lock.AcquireWriteLock(path)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: acquire board write lock: %w", err)
	}
	return l, nil
}

// stageablePaths returns the paths, relative to the repo at root, that git can stage.
// A path on disk is stageable.
// A missing path is stageable only when HEAD's tree holds it, and then its deletion is staged.
// git add refuses a path that matches nothing, so a missing path that HEAD does not hold is left out.
// That covers a name a stale local manifest kept after a pull removed the file.
// An unborn HEAD holds no path.
// Paths are file paths: a path HEAD holds as a directory is not recognised as held.
func stageablePaths(repo *gitrepo.Repo, root string, paths []string) ([]string, error) {
	head, err := repo.CurrentSHA()
	if err != nil && !errors.Is(err, gitrepo.ErrNoCommits) {
		return nil, fmt.Errorf("fabricengine: resolve HEAD of %s: %w", root, err)
	}
	var stageable []string
	for _, path := range paths {
		if _, err := os.Lstat(filepath.Join(root, path)); !errors.Is(err, fs.ErrNotExist) {
			stageable = append(stageable, path)
			continue
		}
		if head == "" {
			continue
		}
		_, err := repo.FileAtRevision(head, filepath.ToSlash(path))
		switch {
		case err == nil:
			stageable = append(stageable, path)
		case errors.Is(err, gitrepo.ErrPathNotAtRevision):
		default:
			return nil, fmt.Errorf("fabricengine: read %s at %s: %w", path, head, err)
		}
	}
	return stageable, nil
}

// Push pushes any unpushed commits in the Bolt's repo, replaying them onto origin when origin rejects the push.
// Dropped seed commits are logged at Info, since a caller without a mutation record has nowhere else to see them.
func (b *Bolt) Push(opts SyncOptions) error {
	rec := NewMutations(filepath.Dir(b.path))
	err := b.PushRecorded(opts, rec)
	for _, entry := range rec.Snapshot().Entries() {
		if entry.Kind == fabriclayout.KindCommitsDropped {
			logger.Info("fabricengine: dropped seed commits from the board at push", "path", b.path, "commits", entry.Detail)
		}
	}
	return err
}

// PushRecorded pushes any unpushed commits in the Bolt's repo rebase-free and records what a replay of them does in rec.
// When origin rejects the push, the board's local commits are replayed onto origin's.
// The replay fetches holding no lock, then runs under the push lock and then the board write lock,
// and it releases the board write lock before it pushes again.
// The replay retry runs again over the push backoff while it fails with a bare rejection or an error no class names,
// and a rejection that outlasts the backoff is recorded.
// The replay drops the seed commits, and an entry only one side changed never conflicts.
// A held board write lock defers the push to the next one and returns nil.
// The replay's fetch runs before that lock is tried,
// so a fetch that keeps failing over the push backoff is a failed push even while the lock is held.
// An uncommitted change on a path the replay touches does the same.
// A failed push is recorded as a failed push and returned as a *PushFailedError.
// A push honoring SkipGit or SkipPush does nothing.
func (b *Bolt) PushRecorded(opts SyncOptions, rec *Mutations) error {
	if opts.SkipGit || opts.SkipPush {
		return nil
	}
	retry := func() (bool, error) { return retryBoltPush(rec, b.path) }
	return pushClassified(rec, filepath.Dir(b.path), fabriclayout.RepoBolt, b.path, opts, retry)
}

// Sync drives step to completion under an absorbing push lock, looping while step reports progress.
func (b *Bolt) Sync(step func() (progressed bool, err error)) error {
	lockPath, err := BoltLockPath(b.path, fabriclayout.BoardPushLockFile)
	if err != nil {
		return err
	}
	return coalescePush(lockPath, step)
}

// HasUnpushed reports whether the Bolt's current branch is ahead of its upstream as last fetched.
// It reads local state and does not contact the remote.
// A branch with no upstream counts as ahead.
func (b *Bolt) HasUnpushed() (bool, error) {
	return gitrepo.New(b.path).HasUnpushed()
}

// HasUncommitted reports whether the Bolt's worktree holds a file with an uncommitted change, read from local state.
func (b *Bolt) HasUncommitted() (bool, error) {
	changed, err := gitrepo.New(b.path).WorktreeChangedFiles()
	return len(changed) > 0, err
}

// BoltWrite is one write and the commit message for its paths.
// Write returns the board-relative paths it wrote or deleted, and they are committed under Message.
type BoltWrite struct {
	Message string
	Write   func() ([]string, error)
}

// PullThenCommitWritten brings Bolt up to date with its upstream.
// It then runs each write in order and commits each one's paths as its own commit.
// Callers that must not write over a stale copy use it.
// When Bolt cannot be brought up to date, nothing is written and the result's Skipped says why.
// With no upstream there is nothing to pull, and the writes run.
//
// It passes the process's pause gate before it fetches and stays admitted until it returns.
// It fetches holding no lock, and it never holds the board write lock while it waits on the push lock,
// so no board write waits on a fetch or a push through it.
// The board write lock is held across the replay and every write.
// A write or commit error stops the sequence and is returned with the commits already landed kept in the result.
// An empty path list commits nothing.
// A path that no longer exists stages its deletion and is not recorded as a written file.
// A path HEAD does not hold either is left out of the commit.
// It never pushes.
func (b *Bolt) PullThenCommitWritten(writes []BoltWrite, rec *Mutations) (res fabriclayout.BoltWriteResult, err error) {
	leaveGate := pauserecord.Admit(pushLockGateOp)
	defer leaveGate()
	defer func() { res.Mutations = rec.Snapshot() }()

	fetchErr, err := b.fetchForPull()
	if err != nil {
		return fabriclayout.BoltWriteResult{}, err
	}
	l, skip, detail, err := b.pullLocked(rec, fetchErr)
	if err != nil {
		return fabriclayout.BoltWriteResult{}, err
	}
	defer func() { _ = l.Release() }()
	if skip != "" {
		return fabriclayout.BoltWriteResult{Skipped: skip, SkipDetail: detail}, nil
	}

	repo := gitrepo.New(b.path)
	for _, write := range writes {
		paths, err := write.Write()
		if err != nil {
			return res, err
		}
		for _, path := range paths {
			abs := filepath.Join(b.path, path)
			if _, err := os.Lstat(abs); errors.Is(err, fs.ErrNotExist) {
				continue
			}
			rec.Append(fabriclayout.KindFileWritten, abs, "")
		}
		stageable, err := stageablePaths(repo, b.path, paths)
		if err != nil {
			return res, err
		}
		if len(stageable) == 0 {
			continue
		}
		sha, committed, err := repo.StageAndCommit(write.Message, fabriclayout.ScopedPathspec(".", stageable))
		if err != nil {
			return res, err
		}
		if committed {
			rec.Append(fabriclayout.KindCommitCreated, b.path, sha)
			res.SHAs = append(res.SHAs, sha)
			res.Committed = true
		}
	}
	return res, nil
}

// Pull brings Bolt up to date with its upstream, replaying under the board write lock.
// It records in rec what moved and writes nothing.
// A dirty or diverged Bolt cannot be brought up to date:
// it returns a non-empty skip with a detail naming the way forward.
// A Bolt with no upstream, and a pull honoring SkipGit, does nothing.
// It passes the process's pause gate before it fetches and stays admitted until it returns.
// It fetches holding no lock, and it never holds the board write lock while it waits on the push lock,
// so no board write waits on a fetch or a push through it.
func (b *Bolt) Pull(opts SyncOptions, rec *Mutations) (fabriclayout.BoltSkip, string, error) {
	if opts.SkipGit {
		return "", "", nil
	}
	leaveGate := pauserecord.Admit(pushLockGateOp)
	defer leaveGate()
	fetchErr, err := b.fetchForPull()
	if err != nil {
		return "", "", err
	}
	l, skip, detail, err := b.pullLocked(rec, fetchErr)
	if err != nil {
		return "", "", err
	}
	_ = l.Release()
	return skip, detail, nil
}

// fetchForPull fetches origin into the Bolt's checkout for a pull, holding no lock.
// A fetch writes only refs and objects, never the worktree or the index, so a board write can run beside it.
// fetchErr is a failed fetch, which the pull judges once it holds its locks.
// One that failed in the local repository wraps ErrFetchFailedLocally.
// err is a records store whose origin layout cannot be read, naming the refspecs to restore, with nothing fetched.
func (b *Bolt) fetchForPull() (fetchErr, err error) {
	// A one-repository store that lost its fetch refspecs fetches nothing and still exits clean,
	// and its upstream then fails to resolve with no way forward; the layout read names one.
	if _, err := originNamespaceAt(b.path); err != nil {
		return nil, err
	}
	fetchErr = gitrepo.New(b.path).Fetch()
	if fetchErr != nil {
		// A failed fetch is classed here, since asking origin under the pull's locks would make board writes wait on it.
		fetchErr = fetchFailure(b.path, fetchErr)
	}
	return fetchErr, nil
}

// pullLocked brings Bolt up to date with the upstream fetchForPull fetched.
// It takes the board checkout's push lock and the board write lock.
// It never waits on either while it holds the other, so a board write never queues behind a push.
// A coalesced push rebases the board under the push lock and never takes the write lock.
// Without the push lock, a push could therefore rebase the board mid-drop.
// It releases the push lock before it returns and hands the caller the held board write lock to release.
// An error releases both and returns no lock.
// The caller has passed the process's pause gate before the fetch, so a pause never holds this call.
//
// fetchErr is the fetch's failure, and it does nothing when Bolt has no upstream.
// Otherwise it skips as fetch_failed_locally when it wraps ErrFetchFailedLocally, and as fetch_failed when not.
// A Bolt with no upstream is left alone.
// Commits ahead of a moved upstream are replayed onto it by entry;
// commits of an entry that origin has ended are set aside, and seed commits are dropped;
// a Bolt only behind is fast-forwarded.
// A replay that stops on a conflict skips as diverged, and one an uncommitted change blocks skips as dirty.
// Each skip is logged at Warn here, once, so no caller repeats the text.
func (b *Bolt) pullLocked(rec *Mutations, fetchErr error) (writeLock *lock.FileLock, skip fabriclayout.BoltSkip, detail string, err error) {
	repo := gitrepo.New(b.path)
	pushLockPath, err := repo.PushLockPath()
	if err != nil {
		return nil, "", "", err
	}
	writeLockPath, err := BoltLockPath(b.path, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return nil, "", "", err
	}
	pushLock, writeLock, err := acquirePushAndWriteLocks(pushLockPath, writeLockPath)
	if err != nil {
		return nil, "", "", err
	}
	defer func() { _ = pushLock.Release() }()

	skip, detail, err = b.pullFetched(repo, fetchErr, rec)
	if err != nil {
		_ = writeLock.Release()
		return nil, "", "", err
	}
	return writeLock, skip, detail, nil
}

// pullFetched brings Bolt up to date with its fetched upstream, for a caller that holds the push and board write locks.
// It judges fetchErr, the fetch's failure, first.
func (b *Bolt) pullFetched(repo *gitrepo.Repo, fetchErr error, rec *Mutations) (fabriclayout.BoltSkip, string, error) {
	if fetchErr != nil {
		if _, upstreamErr := repo.UpstreamSHA(); errors.Is(upstreamErr, gitrepo.ErrNoUpstream) {
			return "", "", nil
		}
		if errors.Is(fetchErr, ErrFetchFailedLocally) {
			return b.skip(fabriclayout.BoltSkipFetchFailedLocally, fetchErr.Error())
		}
		return b.skip(fabriclayout.BoltSkipFetchFailed, fmt.Sprintf("fetching %s for the board at %s failed (%v); re-run the command once the remote is reachable", originRemoteName, b.path, fetchErr))
	}
	upstream, err := repo.UpstreamSHA()
	if errors.Is(err, gitrepo.ErrNoUpstream) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	head, err := repo.CurrentSHA()
	if err != nil {
		return "", "", err
	}
	ahead, err := repo.CommitsNotIn(head, upstream)
	if err != nil {
		return "", "", err
	}
	behind, err := repo.CommitsNotIn(upstream, head)
	if err != nil {
		return "", "", err
	}
	if len(behind) == 0 {
		return "", "", nil
	}

	if len(ahead) == 0 {
		if err := repo.MergeFFOnly(upstream); err != nil {
			return b.skip(fabriclayout.BoltSkipDirty, b.dirtyDetail(err))
		}
		rec.Append(fabriclayout.KindRepoAdvanced, b.path, upstream)
		return "", "", nil
	}

	location, ended, err := b.endedByOrigin(repo, head, upstream, ahead)
	if err != nil {
		return "", "", err
	}
	outcome, err := replayBolt(rec, location, b.path, upstream, ended)
	var refusal *destructiveRefusal
	switch {
	case err == nil:
		b.logReplay(outcome)
		return "", "", nil
	case errors.Is(err, ErrReplayDirty):
		return b.skip(fabriclayout.BoltSkipDirty, b.dirtyDetail(err))
	case errors.Is(err, ErrReplayConflict), errors.As(err, &refusal):
		return b.skip(fabriclayout.BoltSkipDiverged, b.divergedDetail(repo, outcome.Conflicts, ahead))
	default:
		return "", "", err
	}
}

// endedByOrigin reads which of the runs the local commits ahead of upstream change origin has ended.
// It also returns the hub location the replay reads this machine's landing state through.
// It returns no location and an empty set when none is ended, and when the hub's location cannot be resolved:
// a doubt never sets aside this machine's own commits.
func (b *Bolt) endedByOrigin(repo *gitrepo.Repo, head, upstream string, ahead []string) (*lymcwd.Location, EndedSet, error) {
	slugs, created, err := localLedgerRuns(repo, head, ahead)
	if err != nil || len(slugs) == 0 {
		return nil, nil, err
	}
	ended, err := readEndedSet(b.path, upstream, slugs, created)
	if err != nil || len(ended) == 0 {
		return nil, nil, err
	}
	location, err := hubLocationOfBolt(b.path)
	if err != nil {
		logger.Warn("fabricengine: the hub of the Bolt checkout could not be resolved, so no run origin ended is set aside", "path", b.path, "error", err)
		return nil, nil, nil
	}
	return location, ended, nil
}

// logReplay logs what a replay dropped, set aside or lost, naming each set-aside tag, so no caller repeats the text.
func (b *Bolt) logReplay(outcome ReplayOutcome) {
	if len(outcome.Dropped) > 0 {
		logger.Info("fabricengine: dropped commits from the Bolt checkout", "path", b.path, "commits", strings.Join(outcome.Dropped, " "))
	}
	for _, aside := range outcome.SetAside {
		logger.Warn("fabricengine: a local Bolt commit was set aside under a tag", "path", b.path, "commit", aside.Commit, "tag", aside.Tag)
	}
	for _, lost := range outcome.Lost {
		logger.Warn("fabricengine: a local Bolt value lost to origin's", "path", b.path, "entry", lost.Entry, "field", lost.Field, "value", lost.Local, "reason", lost.Reason)
	}
	for _, refused := range outcome.Refused {
		logger.Warn("fabricengine: a local Bolt change was refused", "path", b.path, "entry", refused.Entry, "field", refused.Field, "reason", refused.Reason)
	}
}

// skip logs a pull-first skip at Warn and returns it.
func (b *Bolt) skip(skip fabriclayout.BoltSkip, detail string) (fabriclayout.BoltSkip, string, error) {
	logger.Warn("fabricengine: board not brought up to date, nothing written", "skip", string(skip), "detail", detail)
	return skip, detail, nil
}

// dirtyDetail words the way forward for a board an uncommitted change keeps from being brought up to date.
func (b *Bolt) dirtyDetail(cause error) string {
	return fmt.Sprintf("an uncommitted change in the board at %s blocks bringing it up to date (%v); run `lym board sync` to commit it, then re-run the command", b.path, cause)
}

// divergedDetail words the way forward for a board whose own commits cannot be replayed onto its moved upstream:
// the conflicting paths, and the two ways to settle them, each followed by `lym board sync`.
func (b *Bolt) divergedDetail(repo *gitrepo.Repo, conflicts, localCommits []string) string {
	branch, err := repo.CurrentBranch()
	if err != nil {
		branch = "<branch>"
	}
	return fmt.Sprintf("the board at %s holds commits its upstream lacks and could not replay them onto the moved upstream: %s; re-run the command afterwards",
		b.path, recordsConflictWayForward(b.path, branch, conflicts, localCommits, pushStep(fabriclayout.FailedPush{Repo: fabriclayout.RepoBolt})))
}
