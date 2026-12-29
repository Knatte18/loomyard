// bolt.go defines Bolt, the handle over the unpaired weft:main area of a repo, and its commit, push and pull verbs.

package fabricengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// Bolt is a handle over a single weft:main-backed repo path with no paired warp side.
type Bolt struct {
	path string
	// squash holds the points a test reaches into a squash attempt; production leaves it zero.
	squash squashHooks
}

// NewBolt returns a Bolt over the repo at repoPath.
func NewBolt(repoPath string) *Bolt {
	return &Bolt{path: repoPath}
}

// Commit stages and commits every change in the Bolt's repo under message.
// It adds no warp trailer and records no correspondence.
// It seeds the repo's git excludes, so machine-local scratch under a .lym directory is never staged.
// It refuses while the files of an interrupted replay's unfinished move may still be uncommitted.
func (b *Bolt) Commit(message string, opts SyncOptions) (sha string, committed bool, err error) {
	repo := newSnapshotReader().repo(b.path)
	if !opts.SkipGit {
		if err := refuseHalfMovedBoard(repo, b.path, nil); err != nil {
			return "", false, err
		}
	}
	return commitWeftAt(repo, b.path, message, opts)
}

// RefuseHalfMove returns an error while the files of an interrupted replay's unfinished move may still be uncommitted.
// A caller that holds the board write lock calls it before it rewrites a file of the board.
func (b *Bolt) RefuseHalfMove() error {
	return refuseHalfMovedBoard(newSnapshotReader().repo(b.path), b.path, nil)
}

// CommitWritten runs write and commits exactly the repo-relative paths write returns,
// both under one hold of the board write lock, so no concurrent commit captures a half-written file.
// Unrelated dirty files in the repo stay for the next sync.
// A path that no longer exists stages its deletion, and one HEAD does not hold either is left out.
// With opts.SkipGit, write still runs under the lock but nothing is committed.
// It refuses, with write never run, while the files of an interrupted replay's unfinished move may still be uncommitted.
// It never pushes.
func (b *Bolt) CommitWritten(message string, write func() ([]string, error), opts SyncOptions) (sha string, committed bool, err error) {
	return b.commitBoard(nil, opts, boardCommit{message: message, write: func() ([]string, error) {
		paths, err := write()
		if err != nil || opts.SkipGit {
			return nil, err
		}
		verdict, err := judgeWrittenPaths(newSnapshotReader().repo(b.path), b.path, paths)
		return verdict.Stage, err
	}})
}

// boardCommit is one commit of a few named files to the board.
type boardCommit struct {
	message string
	// write writes the files and returns their paths relative to the board, which are all the commit takes.
	write func() ([]string, error)
	// own are the files the caller wrote before the commit, relative to the board, with forward slashes.
	own []string
	// failurePrefix opens the error of a commit git refuses, and may be empty.
	failurePrefix string
}

// commitBoard runs the write of commit and commits the paths it returns, both under one hold of the board write lock.
// It refuses while a file outside commit.own may still be uncommitted from an interrupted replay's unfinished move.
// The write never runs then.
// With opts.SkipGit, the write still runs under the lock but nothing is refused or committed.
// A landed commit is appended to rec.
// It never pushes.
func (b *Bolt) commitBoard(rec *Mutations, opts SyncOptions, commit boardCommit) (sha string, committed bool, err error) {
	l, err := b.acquireWriteLock()
	if err != nil {
		return "", false, err
	}
	defer func() { _ = l.Release() }()

	repo := newSnapshotReader().repo(b.path)
	// The write would read and rewrite the half-moved files, so the check runs before it.
	if !opts.SkipGit {
		if err := refuseHalfMovedBoard(repo, b.path, commit.own); err != nil {
			return "", false, err
		}
	}
	paths, err := commit.write()
	if err != nil || opts.SkipGit {
		return "", false, err
	}
	sha, committed, err = commitBoardPaths(repo, commit.message, paths)
	if err != nil {
		return "", false, fmt.Errorf("%s%w", commit.failurePrefix, err)
	}
	if committed {
		rec.Append(fabriclayout.KindCommitCreated, b.path, sha)
	}
	return sha, committed, nil
}

// commitBoardPaths commits exactly the repo-relative paths in repo under message, stages included.
func commitBoardPaths(repo *gitrepo.Repo, message string, paths []string) (sha string, committed bool, err error) {
	return repo.StageAndCommit(message, fabriclayout.ScopedPathspec(".", paths))
}

// CommitPathsHeld commits exactly the repo-relative paths under message, for a caller that holds the board write lock.
// It takes no lock of its own, so it never waits on its caller's hold, and unrelated dirty files stay for the next sync.
// A path that no longer exists stages its deletion, and one HEAD does not hold either is left out;
// with nothing left to stage it commits nothing.
// It refuses while a file outside paths may still be uncommitted from an interrupted replay's unfinished move.
// It never pushes.
func (b *Bolt) CommitPathsHeld(message string, paths []string) (sha string, committed bool, err error) {
	repo := newSnapshotReader().repo(b.path)
	if err := refuseHalfMovedBoard(repo, b.path, paths); err != nil {
		return "", false, err
	}
	verdict, err := judgeWrittenPaths(repo, b.path, paths)
	if err != nil {
		return "", false, err
	}
	if len(verdict.Stage) == 0 {
		return "", false, nil
	}
	return commitBoardPaths(repo, message, verdict.Stage)
}

// acquireWriteLock takes the board write lock and returns it for the caller to release.
func (b *Bolt) acquireWriteLock() (*lock.FileLock, error) {
	path, err := BoltLockPath(b.path, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return nil, err
	}
	l, err := AcquireBoardWriteLock(path)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: acquire board write lock: %w", err)
	}
	return l, nil
}

// boardLockQuietWait is how long a wait for the board write lock lasts before its holder is logged.
const boardLockQuietWait = 5 * time.Second

// AcquireBoardWriteLock takes the board write lock at lockPath, waiting without bound while another holder has it.
// A wait of more than some seconds is logged once, with the holder.
func AcquireBoardWriteLock(lockPath string) (*lock.FileLock, error) {
	l, acquired, err := lock.AcquireWriteLockWithin(lockPath, boardLockQuietWait)
	if err != nil || acquired {
		return l, err
	}
	logger.Warn("fabricengine: still waiting for the board write lock", "lock", lockPath, "waited", boardLockQuietWait, "holder", lock.HolderNote(lockPath))
	return lock.AcquireWriteLock(lockPath)
}

// judgeWrittenPaths returns which of paths, relative to the repo at root, are written files and which a commit stages.
// Paths are file paths: a path HEAD holds as a directory is not recognised as held.
func judgeWrittenPaths(repo *gitrepo.Repo, root string, paths []string) (fabriccore.BoltWrittenVerdict, error) {
	head, err := repo.CurrentSHA()
	if err != nil && !errors.Is(err, gitrepo.ErrNoCommits) {
		return fabriccore.BoltWrittenVerdict{}, fmt.Errorf("fabricengine: resolve HEAD of %s: %w", root, err)
	}
	facts := make([]fabriccore.BoltWrittenPath, 0, len(paths))
	for _, path := range paths {
		fact := fabriccore.BoltWrittenPath{Path: path}
		if _, err := os.Lstat(filepath.Join(root, path)); !errors.Is(err, fs.ErrNotExist) {
			fact.OnDisk = true
		} else if head != "" {
			_, err := repo.FileAtRevision(head, filepath.ToSlash(path))
			switch {
			case err == nil:
				fact.InHead = true
			case errors.Is(err, gitrepo.ErrPathNotAtRevision):
			default:
				return fabriccore.BoltWrittenVerdict{}, fmt.Errorf("fabricengine: read %s at %s: %w", path, head, err)
			}
		}
		facts = append(facts, fact)
	}
	return fabriccore.JudgeBoltWrittenPaths(facts), nil
}

// Push pushes any unpushed commits in the Bolt's repo, replaying them onto origin when origin rejects the push.
// It returns, beside the push's error, the local changes that every replay its retries ran lost or refused.
// Dropped seed commits are logged at Info.
func (b *Bolt) Push(opts SyncOptions) ([]ReplayLoss, error) {
	rec := NewMutations(filepath.Dir(b.path))
	err := b.PushRecorded(opts, rec)
	for _, entry := range rec.Snapshot().Entries() {
		if entry.Kind == fabriclayout.KindCommitsDropped {
			logger.Info("fabricengine: dropped seed commits from the board at push", "path", b.path, "commits", entry.Detail)
		}
	}
	return rec.TakeReplayLosses(), err
}

// PushRecorded pushes any unpushed commits in the Bolt's repo rebase-free and records what a replay of them does in rec.
// The local changes that any replay lost or refused are recorded in rec, whether or not the push fails.
// The TakeReplayLosses method of rec hands them out.
// A board write lock still held after opts.WriteLockWait defers the push to the next one and returns nil,
// but a fetch that keeps failing during a replay is a failed push even while that lock is held.
// A failed push is recorded and returned as a *PushFailedError.
// A push honoring SkipGit or SkipPush does nothing.
// It first puts back the commits a dead process's replay left under a tag, and fails naming the tag when it cannot.
// It fails too while files of an unfinished branch move are uncommitted.
// With such a tag, or that of an unfinished move, a board write lock held at that point defers the push at once.
// Before it pushes, it passes the pause gate opts.Context carries, else the process's.
// It stays admitted until it returns.
// The end of the carried gate's context ends a wait there, with nothing pushed.
// The end of opts.Context also ends a remote git call that runs under it.
func (b *Bolt) PushRecorded(opts SyncOptions, rec *Mutations) error {
	if opts.SkipGit || opts.SkipPush {
		return nil
	}
	leaveGate, err := pauserecord.AdmitContext(opts.callContext(), pushLockGateOp)
	if err != nil {
		return fmt.Errorf("fabricengine: push the board at %s: %w", b.path, err)
	}
	defer leaveGate()
	if deferred, err := b.putBackBeforePush(opts.callContext(), rec); deferred || err != nil {
		return b.heldBackPush(rec, opts, err)
	}
	retry := func(reader *snapshotReader, path string) (bool, error) {
		return retryBoltPush(rec, reader, path, opts.WriteLockWait)
	}
	return pushClassified(rec, filepath.Dir(b.path), fabriclayout.RepoBolt, b.path, opts, retry)
}

// Sync drives step to completion under an absorbing push lock, looping while step reports progress.
// It waits at most lockWait for the lock, and fabriclayout.LockWaitUnbounded waits until the lock is free.
// A lock still held once the wait runs out returns an error wrapping ErrPushLockBusy, with step never run.
// Before it waits for the lock, it passes the pause gate ctx carries, else the process's.
// The end of the carried gate's context ends a wait there, with step never run.
// The end of ctx also ends an unbounded wait for the lock.
func (b *Bolt) Sync(ctx context.Context, lockWait time.Duration, step func() (progressed bool, err error)) error {
	lockPath, err := BoltLockPath(b.path, fabriclayout.BoardPushLockFile)
	if err != nil {
		return err
	}
	return coalescePush(ctx, lockPath, lockWait, step)
}

// HasUnpushed reports whether the Bolt's current branch is ahead of its upstream as last fetched.
// A branch with no upstream counts as ahead, and the remote is not contacted.
// Commits an interrupted replay left under a tag count as unpushed.
func (b *Bolt) HasUnpushed() (bool, error) {
	repo := newSnapshotReader().repo(b.path)
	interrupted, err := interruptedReplays(repo)
	if err != nil || len(interrupted) > 0 {
		return err == nil, err
	}
	return repo.HasUnpushed()
}

// OwedCommit returns the commit origin must still take before it holds what commit brought to the Bolt.
// It returns "" once the upstream, as last fetched or pushed, holds commit, whichever process pushed it.
// Newer commits origin lacks do not count, unless a replay or a realign wrote commit anew under another name:
// the Bolt's head then stands for it, since the head holds whatever is left of it.
// A caller that knows the tip such a replay ended on passes that tip as commit.
// An empty commit is owed nothing, and a branch with no upstream owes commit itself.
// The end of ctx ends a wait for the board write lock.
func (b *Bolt) OwedCommit(ctx context.Context, commit string) (string, error) {
	if commit == "" {
		return "", nil
	}
	repo := newSnapshotReader().repo(b.path)
	owed, onBranch, err := owedOnBranch(repo, commit)
	if err != nil || onBranch {
		return owed, err
	}

	lockPath, err := BoltLockPath(b.path, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return "", err
	}
	// A replay under way parks the branch on origin's tip, so its head holds the local commits only once the lock is free.
	l, err := lock.AcquireWriteLockContext(ctx, lockPath)
	if err != nil {
		return "", fmt.Errorf("fabricengine: acquire board write lock: %w", err)
	}
	defer func() { _ = l.Release() }()
	head, err := repo.CurrentSHA()
	if err != nil {
		return "", fmt.Errorf("fabricengine: read the board's head in %s: %w", b.path, err)
	}
	owed, _, err = owedOnBranch(repo, head)
	return owed, err
}

// owedOnBranch returns commit when the checked-out branch holds it and its upstream does not, and "" otherwise.
// onBranch is false when neither the branch nor its upstream holds commit.
func owedOnBranch(repo *gitrepo.Repo, commit string) (owed string, onBranch bool, err error) {
	upstream, err := repo.UpstreamSHA()
	switch {
	case errors.Is(err, gitrepo.ErrNoUpstream):
	case err != nil:
		return "", false, fmt.Errorf("fabricengine: read the board's upstream: %w", err)
	default:
		if held, err := repo.IsAncestor(commit, upstream); err != nil || held {
			return "", held, err
		}
	}
	head, err := repo.CurrentSHA()
	if err != nil {
		return "", false, fmt.Errorf("fabricengine: read the board's head: %w", err)
	}
	if held, err := repo.IsAncestor(commit, head); err != nil || !held {
		return "", false, err
	}
	return commit, true, nil
}

// HasUncommitted reports whether the Bolt's worktree holds a file with an uncommitted change, read from local state.
func (b *Bolt) HasUncommitted() (bool, error) {
	changed, err := newSnapshotReader().repo(b.path).WorktreeChangedFiles()
	return len(changed) > 0, err
}

// UncommittedFiles returns the files of the Bolt's worktree with an uncommitted change, untracked included.
// It reads them from local state.
// Each is a slash-separated path relative to the checkout root, and they are sorted.
func (b *Bolt) UncommittedFiles() ([]string, error) {
	changed, err := newSnapshotReader().repo(b.path).WorktreeChangedFiles()
	if err != nil {
		return nil, fmt.Errorf("fabricengine: board checkout worktree changes: %w", err)
	}
	slices.Sort(changed)
	return changed, nil
}

// FileUncommitted reports whether the Bolt's worktree holds an uncommitted change to file, untracked included.
// file is relative to the checkout root.
func (b *Bolt) FileUncommitted(file string) (bool, error) {
	changed, err := gitrepo.New(b.path).WorktreeChangedFiles()
	if err != nil {
		return false, fmt.Errorf("fabricengine: board checkout worktree changes: %w", err)
	}
	return slices.Contains(changed, filepath.ToSlash(file)), nil
}

// BoltWrite is one write and the commit message for its paths.
// Write returns the board-relative paths it wrote or deleted, and they are committed under Message.
type BoltWrite struct {
	Message string
	Write   func() ([]string, error)
}

// PullThenCommitWritten brings Bolt up to date with its upstream.
// It then runs each write in order and commits each one's paths as its own commit.
// When Bolt cannot be brought up to date, nothing is written and the result's Skipped says why.
// With no upstream there is nothing to pull, and the writes run.
// Before the pull moves the board, it commits each uncommitted file that a registered Bolt replayer claims.
// A board write that ended before its commit then never keeps the board from being brought up to date.
// It first puts back the commits a dead process's replay left under a tag.
// An error names the tag when it cannot, with nothing written.
// It also fails, with nothing written, while files of an unfinished branch move are uncommitted.
//
// It passes the pause gate ctx carries, else the process's, before it fetches and stays admitted until it returns.
// The end of the carried gate's context ends a wait there, with nothing fetched or written.
// The end of ctx ends the fetch and the wait for the pull's locks, with nothing written.
// Every write runs under the board write lock.
// The result keeps the commits already landed, on a write or commit error too.
// A path that no longer exists stages its deletion and is not recorded as a written file;
// a path HEAD does not hold either is left out of the commit.
// It never pushes.
func (b *Bolt) PullThenCommitWritten(ctx context.Context, writes []BoltWrite, rec *Mutations) (res fabriclayout.BoltWriteResult, err error) {
	leaveGate, err := pauserecord.AdmitContext(ctx, pushLockGateOp)
	if err != nil {
		return fabriclayout.BoltWriteResult{}, fmt.Errorf("fabricengine: pull the board at %s: %w", b.path, err)
	}
	defer leaveGate()
	defer func() { res.Mutations = rec.Snapshot() }()

	if err := b.putBackBeforePull(ctx, rec); err != nil {
		return fabriclayout.BoltWriteResult{}, err
	}
	reader := newSnapshotReader()
	reader.network = ctx
	fetchErr, err := b.fetchForPull(reader)
	if err != nil {
		return fabriclayout.BoltWriteResult{}, err
	}
	_, l, skip, detail, err := b.runPull(rec, reader, fetchErr)
	if err != nil {
		return fabriclayout.BoltWriteResult{}, err
	}
	defer func() { _ = l.Release() }()
	if skip != "" {
		return fabriclayout.BoltWriteResult{Skipped: skip, SkipDetail: detail}, nil
	}
	repo := reader.repo(b.path)
	if res, err = b.commitWrites(repo, writes, rec); err != nil {
		return res, err
	}
	res.Head, err = repo.CurrentSHA()
	if err != nil && !errors.Is(err, gitrepo.ErrNoCommits) {
		return res, fmt.Errorf("fabricengine: read the board's head in %s: %w", b.path, err)
	}
	return res, nil
}

// commitWrites runs each write in order and commits its paths in repo as its own commit.
// The caller holds the board write lock.
// The result keeps the commits already landed, on a write or commit error too.
func (b *Bolt) commitWrites(repo *gitrepo.Repo, writes []BoltWrite, rec *Mutations) (res fabriclayout.BoltWriteResult, err error) {
	for _, write := range writes {
		paths, err := write.Write()
		if err != nil {
			return res, err
		}
		verdict, err := judgeWrittenPaths(repo, b.path, paths)
		if err != nil {
			return res, err
		}
		for _, path := range verdict.Written {
			rec.Append(fabriclayout.KindFileWritten, filepath.Join(b.path, path), "")
		}
		if len(verdict.Stage) == 0 {
			continue
		}
		sha, committed, err := commitBoardPaths(repo, write.Message, verdict.Stage)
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

// Pull brings Bolt up to date with its upstream.
// It records in rec what moved.
// It first puts back the commits a dead process's replay left under a tag.
// It returns an error naming the tag when it cannot.
// It also fails while files of an unfinished branch move are uncommitted.
// It then commits each file with an uncommitted change that a registered Bolt replayer claims.
// A Bolt dirty with any other file, or diverged, cannot be brought up to date:
// it returns a non-empty skip with a detail naming the way forward.
// A Bolt with no upstream, and a pull honoring SkipGit, does nothing.
// Before it fetches, it passes the pause gate opts.Context carries, else the process's.
// It stays admitted until it returns.
// The end of the carried gate's context ends a wait there, with nothing fetched.
// The end of opts.Context ends the fetch and the wait for the pull's locks.
func (b *Bolt) Pull(opts SyncOptions, rec *Mutations) (fabriclayout.BoltSkip, string, error) {
	if opts.SkipGit {
		return "", "", nil
	}
	leaveGate, err := pauserecord.AdmitContext(opts.callContext(), pushLockGateOp)
	if err != nil {
		return "", "", fmt.Errorf("fabricengine: pull the board at %s: %w", b.path, err)
	}
	defer leaveGate()
	if err := b.putBackBeforePull(opts.callContext(), rec); err != nil {
		return "", "", err
	}
	reader := newSnapshotReader()
	reader.network = opts.Context
	fetchErr, err := b.fetchForPull(reader)
	if err != nil {
		return "", "", err
	}
	_, l, skip, detail, err := b.runPull(rec, reader, fetchErr)
	if err != nil {
		return "", "", err
	}
	_ = l.Release()
	return skip, detail, nil
}

// fetchForPull fetches origin into the Bolt's checkout for a pull, holding no lock, so a board write can run beside it.
// fetchErr is a failed fetch, other than one the end of the reader's context stopped.
func (b *Bolt) fetchForPull(reader *snapshotReader) (fetchErr, err error) {
	// A store that lost its fetch refspecs fetches nothing and still exits clean, so the layout is read first.
	if _, err := originNamespaceAt(reader.repo(b.path), b.path); err != nil {
		return nil, err
	}
	repo := reader.repo(b.path)
	fetchErr = repo.Fetch()
	if callEnded(fetchErr) {
		return nil, fmt.Errorf("fabricengine: fetch the board in %s: %w", b.path, fetchErr)
	}
	if fetchErr != nil {
		// A failed fetch is classed here, since asking origin under the pull's locks would make board writes wait on it.
		fetchErr = fetchFailure(repo, b.path, fetchErr)
	}
	return fetchErr, nil
}

// runPull brings Bolt up to date with its already fetched upstream, recording its effects on rec.
// fetchErr is the fetch's failure, and the pull does nothing when Bolt has no upstream.
// It returns the held board write lock for the caller to release, and holds no push lock once it returns.
// With an error it returns no lock.
// Each skip is logged at Warn here, once.
func (b *Bolt) runPull(rec *Mutations, reader *snapshotReader, fetchErr error) (fabriccore.Snapshot, *lock.FileLock, fabriclayout.BoltSkip, string, error) {
	var snapshot fabriccore.Snapshot
	var read *boltPullRead
	var outcome fabriccore.BoltPullOutcome
	for attempt := 1; ; attempt++ {
		facts := fabriccore.BoltPullFacts{Path: b.path, LastAttempt: attempt == boltPullAttempts}
		read = &boltPullRead{b: b, fetchErr: fetchErr, facts: facts}
		read.register(reader)
		var err error
		// The pull takes the board checkout's push lock and the board write lock,
		// and never waits on either while it holds the other, so a board write never queues behind a push.
		// The push lock is needed because a push that replayed the board's commits sends them without the write lock,
		// and the drop could otherwise move the board mid-push.
		snapshot, err = runRule(fabriccore.BoltPullRule, fabriccore.BoltPullRule(fabriccore.Snapshot{}), reader, read.lock, newRunEnv(nil, nil, rec, reader), nil)
		if err == nil {
			outcome = fabriccore.BoltPullVerdict(snapshot)
			err = outcome.Err
		}
		if err != nil {
			if read.writeLock != nil {
				_ = read.writeLock.Release()
			}
			return snapshot, nil, "", "", err
		}
		if !outcome.Stale {
			break
		}
		_ = read.writeLock.Release()
	}
	if _, unjudged := fabriccore.BoltEndedRuns(snapshot.BoltPull); len(unjudged) > 0 {
		logger.Warn("fabricengine: the board moved while the runs origin ended were judged, so these runs read as not ended",
			"path", b.path, "runs", strings.Join(unjudged, " "))
	}

	skipKind, detail := outcome.Skip, ""
	switch outcome.Skip {
	case "":
		return snapshot, read.writeLock, "", "", nil
	case fabriclayout.BoltSkipFetchFailed:
		if errors.Is(outcome.Cause, ErrFetchFailedLocally) {
			skipKind, detail = fabriclayout.BoltSkipFetchFailedLocally, outcome.Cause.Error()
		} else {
			detail = fabriccore.BoltFetchFailedDetail(originRemoteName, b.path, outcome.Cause.Error())
		}
	case fabriclayout.BoltSkipDirty:
		detail = fabriccore.BoltDirtyDetail(b.path, outcome.Cause.Error())
	case fabriclayout.BoltSkipDiverged:
		detail = b.divergedDetail(snapshot.BoltPull.Branch, outcome.Conflicts, fabriccore.BoltLocalCommits(snapshot.BoltPull))
	}
	skip, detail := b.skip(skipKind, detail)
	return snapshot, read.writeLock, skip, detail, nil
}

// boltPullAttempts is how many times a Bolt pull starts, when the board or its upstream keeps moving
// between the judgment of the runs origin ended and the pull's locks.
const boltPullAttempts = 3

// boltPullRead is what one attempt of a Bolt pull reads, with the locks it takes.
type boltPullRead struct {
	b        *Bolt
	fetchErr error
	facts    fabriccore.BoltPullFacts
	reads    *snapshotReader
	// writeLock is the held board write lock, which outlives the flow.
	writeLock *lock.FileLock
}

// lock takes the board checkout's push lock and the board write lock for the reads under lock.
// Its release lets go of the push lock alone.
func (s *boltPullRead) lock(phase fabriccore.Phase) (func(), error) {
	if phase != fabriccore.PhaseUnderLock {
		return func() {}, nil
	}
	pushLockPath, err := s.reads.repo(s.b.path).PushLockPath()
	if err != nil {
		return nil, err
	}
	writeLockPath, err := BoltLockPath(s.b.path, fabriclayout.BoardWriteLockFile)
	if err != nil {
		return nil, err
	}
	pushLock, writeLock, err := acquirePushAndWriteLocks(s.reads.callContext(), pushLockPath, writeLockPath)
	if err != nil {
		return nil, err
	}
	s.writeLock = writeLock
	return func() { _ = pushLock.Release() }, nil
}

// register registers the pull's fields on reader, which then copies the facts into the snapshot after every read.
// A failed read is kept in the facts, so it never ends the rule here.
func (s *boltPullRead) register(reader *snapshotReader) {
	s.reads = reader
	reader.field(fabriccore.FieldBoltNamespace, func(*fabriccore.Snapshot) error {
		s.facts.NamespaceRead = true
		_, s.facts.NamespaceErr = originNamespaceAt(reader.repo(s.b.path), s.b.path)
		return nil
	})
	reader.field(fabriccore.FieldBoltFetch, func(*fabriccore.Snapshot) error {
		s.facts.FetchRead, s.facts.FetchErr = true, s.fetchErr
		return nil
	})
	reader.field(fabriccore.FieldBoltEarly, func(*fabriccore.Snapshot) error {
		s.facts.EarlyRead = true
		s.facts.Early, s.facts.EarlyErr = s.judgeEndedEarly(reader)
		return nil
	})
	reader.field(fabriccore.FieldBoltUpstream, func(*fabriccore.Snapshot) error {
		s.readUpstream(reader)
		return nil
	})
	reader.field(fabriccore.FieldBoltLeftover, func(*fabriccore.Snapshot) error {
		s.facts.LeftoverRead = true
		s.facts.Leftover, s.facts.LeftoverErr = claimedUncommitted(reader.repo(s.b.path))
		return nil
	})
	reader.field(fabriccore.FieldBoltSides, func(*fabriccore.Snapshot) error {
		s.facts.SidesRead = true
		s.facts.SidesErr = s.readSides(reader)
		return nil
	})
	reader.field(fabriccore.FieldBoltRealign, func(*fabriccore.Snapshot) error {
		s.facts.RealignRead = true
		s.facts.Realign, s.facts.RealignErr = judgeBoltRealign(reader.repo(s.b.path), s.b.path, s.facts.Head, s.facts.Upstream)
		return nil
	})
	reader.field(fabriccore.FieldBoltEnded, func(*fabriccore.Snapshot) error {
		s.facts.EndedRead = true
		s.facts.EndedErr = s.readEndedCandidates(reader)
		return nil
	})
	reader.field(fabriccore.FieldBoltBranch, func(*fabriccore.Snapshot) error {
		s.facts.BranchRead = true
		branch, detached, err := reader.headRef(s.b.path)
		if err != nil || detached {
			branch = "<branch>"
		}
		s.facts.Branch = branch
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) {
		snapshot.BoltPull = s.facts
	})
}

// readUpstream reads the board branch's upstream; a branch with none is no error, but a gone tracking ref is.
func (s *boltPullRead) readUpstream(reader *snapshotReader) {
	s.facts.UpstreamRead = true
	upstream, err := reader.repo(s.b.path).UpstreamSHA()
	switch {
	case errors.Is(err, gitrepo.ErrNoUpstream):
	case err != nil:
		s.facts.UpstreamErr = err
	default:
		s.facts.HasUpstream, s.facts.Upstream = true, upstream
	}
}

// claimedUncommitted returns the uncommitted files of the board checkout repo that a registered Bolt replayer claims.
// They are sorted, and nil when there are none.
func claimedUncommitted(repo *gitrepo.Repo) ([]string, error) {
	changed, err := repo.WorktreeChangedFiles()
	if err != nil {
		return nil, fmt.Errorf("read the uncommitted files of the board checkout: %w", err)
	}
	var claimed []string
	for _, path := range changed {
		if _, held := claimantOf(path); held {
			claimed = append(claimed, path)
		}
	}
	slices.Sort(claimed)
	return claimed, nil
}

// readSides reads the board's head commit and the commits that the head and the upstream each lack of the other.
// The upstream must have been read first.
func (s *boltPullRead) readSides(reader *snapshotReader) (err error) {
	if s.facts.Head, err = reader.headCommit(s.b.path); err != nil {
		return err
	}
	repo := reader.repo(s.b.path)
	if s.facts.Ahead, err = repo.CommitsNotIn(s.facts.Head, s.facts.Upstream); err != nil {
		return err
	}
	s.facts.Behind, err = repo.CommitsNotIn(s.facts.Upstream, s.facts.Head)
	return err
}

// readEndedCandidates reads the runs the board's local commits change, with their created stamps.
func (s *boltPullRead) readEndedCandidates(reader *snapshotReader) error {
	slugs, created, err := localLedgerRuns(reader.repo(s.b.path), s.facts.Head, fabriccore.BoltLocalCommits(s.facts))
	if err != nil {
		return err
	}
	s.facts.Candidates = make(map[string]string, len(slugs))
	for _, slug := range slugs {
		s.facts.Candidates[slug] = created[slug]
	}
	return nil
}

// judgeEndedEarly judges, holding no lock, which runs the board's local commits change origin ended.
// It judges no run when the board has no upstream, or when the board and its upstream do not each hold commits the other lacks.
func (s *boltPullRead) judgeEndedEarly(reader *snapshotReader) (fabriccore.EndedVerdicts, error) {
	early := &boltPullRead{b: s.b, facts: fabriccore.BoltPullFacts{Path: s.b.path}}
	early.readUpstream(reader)
	if early.facts.UpstreamErr != nil || !early.facts.HasUpstream {
		return fabriccore.EndedVerdicts{}, early.facts.UpstreamErr
	}
	if err := early.readSides(reader); err != nil || len(early.facts.Ahead) == 0 || len(early.facts.Behind) == 0 {
		return fabriccore.EndedVerdicts{}, err
	}
	repo := reader.repo(s.b.path)
	realign, err := judgeBoltRealign(repo, s.b.path, early.facts.Head, early.facts.Upstream)
	if err != nil {
		return fabriccore.EndedVerdicts{}, err
	}
	early.facts.Realign = realign
	slugs, created, err := localLedgerRuns(repo, early.facts.Head, fabriccore.BoltLocalCommits(early.facts))
	if err != nil || len(slugs) == 0 {
		return fabriccore.EndedVerdicts{}, err
	}
	ended, err := readEndedSet(repo, early.facts.Upstream, slugs, created, "")
	if err != nil {
		return fabriccore.EndedVerdicts{}, err
	}
	asked := make(map[string]string, len(slugs))
	for _, slug := range slugs {
		asked[slug] = created[slug]
	}
	return fabriccore.EndedVerdicts{Tip: early.facts.Upstream, Asked: asked, Ended: ended}, nil
}

// endedByOrigin reads which of the runs that local, the board's own commits the replay carries, change origin has ended.
// twin, when set, is origin's twin of the tip local was realigned from.
// It also returns the hub location the replay reads this machine's landing state through.
// It returns no location and an empty set when none is ended, and when the hub's location cannot be resolved,
// so a doubt never sets aside this machine's own commits.
func (b *Bolt) endedByOrigin(repo *gitrepo.Repo, head, upstream string, local []string, twin string) (*lymcwd.Location, EndedSet, error) {
	slugs, created, err := localLedgerRuns(repo, head, local)
	if err != nil || len(slugs) == 0 {
		return nil, nil, err
	}
	floor, err := endedWalkFloor(repo, local, twin)
	if err != nil {
		return nil, nil, fmt.Errorf("read the ended set: %w", err)
	}
	ended, err := readEndedSet(repo, upstream, slugs, created, floor)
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

// reportReplay logs what a replay of the Bolt did and records its lost and refused changes in rec.
func (b *Bolt) reportReplay(rec *Mutations, outcome ReplayOutcome) {
	rec.recordReplayLosses(outcome)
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

// skip logs at Warn that the board was not brought up to date, and returns skip and detail unchanged.
func (b *Bolt) skip(skip fabriclayout.BoltSkip, detail string) (fabriclayout.BoltSkip, string) {
	logger.Warn("fabricengine: board not brought up to date, nothing written", "skip", string(skip), "detail", detail)
	return skip, detail
}

// divergedDetail words the way forward for a board whose own commits cannot be replayed onto its moved upstream.
func (b *Bolt) divergedDetail(branch string, conflicts, localCommits []string) string {
	return fmt.Sprintf("the board at %s holds commits its upstream lacks and could not replay them onto the moved upstream: %s; re-run the command afterwards",
		b.path, fabriccore.RecordsConflictWayForward(b.path, branch, conflicts, localCommits, fabriccore.PushStep(fabriclayout.FailedPush{Repo: fabriclayout.RepoBolt}, nil)))
}
