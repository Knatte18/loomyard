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
// It first seeds the repo's git excludes, so machine-local scratch under a .lym directory is never staged.
// Inside a tent, a commit of the hub's own Bolt checkout goes to the host as a board commit of every uncommitted file.
// That commit seeds no excludes.
func (b *Bolt) Commit(message string, opts SyncOptions) (sha string, committed bool, err error) {
	if opts.SkipGit {
		return "", false, nil
	}
	route, err := tentBoardRoute(b.path)
	if err != nil {
		return "", false, err
	}
	if route == nil {
		return commitWeftAt(newSnapshotReader("", nil).repo(b.path), b.path, message, opts)
	}
	changed, err := b.UncommittedFiles()
	if err != nil {
		return "", false, err
	}
	return commitBoardPaths(route, nil, message, changed)
}

// CommitWritten runs write under the board write lock and commits exactly the repo-relative paths write returns,
// so unrelated dirty files in the repo stay for the next sync.
// The lock is released only after the commit, so no concurrent commit captures a half-written file.
// A write error is returned unwrapped and nothing is committed.
// A path that no longer exists stages its deletion, and one HEAD does not hold either is left out.
// With opts.SkipGit, write still runs under the lock but nothing is committed.
// Inside a tent, the commit of the hub's own Bolt checkout goes to the host as a board commit, under this lock.
// It never pushes.
func (b *Bolt) CommitWritten(message string, write func() ([]string, error), opts SyncOptions) (sha string, committed bool, err error) {
	route, err := tentBoardRoute(b.path)
	if err != nil {
		return "", false, err
	}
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
	repo := newSnapshotReader("", nil).repo(b.path)
	verdict, err := judgeWrittenPaths(repo, b.path, writtenPaths)
	if err != nil {
		return "", false, err
	}
	return commitBoardPaths(route, repo, message, verdict.Stage)
}

// CommitPathsHeld commits exactly the repo-relative paths under message, for a caller that holds the board write lock.
// It takes no lock of its own, so it never waits on its caller's hold, and unrelated dirty files stay for the next sync.
// A path that no longer exists stages its deletion, and one HEAD does not hold either is left out;
// with nothing left to stage it commits nothing.
// Inside a tent, the commit of the hub's own Bolt checkout goes to the host as a board commit, which takes no lock.
// It never pushes.
func (b *Bolt) CommitPathsHeld(message string, paths []string) (sha string, committed bool, err error) {
	route, err := tentBoardRoute(b.path)
	if err != nil {
		return "", false, err
	}
	repo := newSnapshotReader("", nil).repo(b.path)
	verdict, err := judgeWrittenPaths(repo, b.path, paths)
	if err != nil {
		return "", false, err
	}
	if len(verdict.Stage) == 0 {
		return "", false, nil
	}
	return commitBoardPaths(route, repo, message, verdict.Stage)
}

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

// judgeWrittenPaths reads where each path, relative to the repo at root, lives and returns what the core decides of them.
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
// Dropped seed commits are logged at Info, since a caller without a mutation record has nowhere else to see them.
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
// The local changes every replay its retries ran lost or refused are recorded in rec, whether or not the push fails.
// The TakeReplayLosses method of rec hands them out.
// The replay fetches holding no lock, then runs under the push lock and then the board write lock,
// and it releases the board write lock before it pushes again.
// A held board write lock defers the push to the next one and returns nil,
// but the replay's fetch runs before that lock is tried, so a fetch that keeps failing is a failed push even then.
// Inside a tent, for the hub's own Bolt checkout, the host runs the fetch and the replay under its own locks,
// and a pull it skips defers the push to the next one.
// A failed push is recorded and returned as a *PushFailedError.
// A push honoring SkipGit or SkipPush does nothing.
// Before it pushes, it passes the pause gate opts.Context carries, else the process's.
// It stays admitted until it returns.
// A wait there that the carried gate's context ends returns that context's error, with nothing pushed.
func (b *Bolt) PushRecorded(opts SyncOptions, rec *Mutations) error {
	if opts.SkipGit || opts.SkipPush {
		return nil
	}
	leaveGate, err := pauserecord.AdmitContext(opts.callContext(), pushLockGateOp)
	if err != nil {
		return fmt.Errorf("fabricengine: push the board at %s: %w", b.path, err)
	}
	defer leaveGate()
	retry := func(reader *snapshotReader, path string) (bool, error) { return retryBoltPush(rec, reader, path) }
	return pushClassified(rec, filepath.Dir(b.path), fabriclayout.RepoBolt, b.path, opts, retry)
}

// Sync drives step to completion under an absorbing push lock, looping while step reports progress.
// It waits at most lockWait for the lock, and fabriclayout.LockWaitUnbounded waits until the lock is free.
// A lock still held once the wait runs out returns an error wrapping ErrPushLockBusy, with step never run.
// Before it waits for the lock, it passes the pause gate ctx carries, else the process's.
// A wait there that the carried gate's context ends returns that context's error, with step never run.
func (b *Bolt) Sync(ctx context.Context, lockWait time.Duration, step func() (progressed bool, err error)) error {
	lockPath, err := BoltLockPath(b.path, fabriclayout.BoardPushLockFile)
	if err != nil {
		return err
	}
	return coalescePush(ctx, lockPath, lockWait, step)
}

// HasUnpushed reports whether the Bolt's current branch is ahead of its upstream as last fetched.
// A branch with no upstream counts as ahead, and the remote is not contacted.
func (b *Bolt) HasUnpushed() (bool, error) {
	return newSnapshotReader("", nil).repo(b.path).HasUnpushed()
}

// HasUncommitted reports whether the Bolt's worktree holds a file with an uncommitted change, read from local state.
func (b *Bolt) HasUncommitted() (bool, error) {
	changed, err := newSnapshotReader("", nil).repo(b.path).WorktreeChangedFiles()
	return len(changed) > 0, err
}

// UncommittedFiles returns the files of the Bolt's worktree with an uncommitted change, untracked included.
// It reads them from local state.
// Each is a slash-separated path relative to the checkout root, and they are sorted.
func (b *Bolt) UncommittedFiles() ([]string, error) {
	changed, err := newSnapshotReader("", nil).repo(b.path).WorktreeChangedFiles()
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
//
// It passes the pause gate ctx carries, else the process's, before it fetches and stays admitted until it returns.
// A wait there that the carried gate's context ends returns that context's error, with nothing fetched or written.
// It fetches holding no lock and never holds the board write lock while it waits on the push lock.
// The board write lock is held across the replay and every write.
// A write or commit error stops the sequence and is returned with the commits already landed kept in the result.
// A path that no longer exists stages its deletion and is not recorded as a written file;
// a path HEAD does not hold either is left out of the commit.
//
// Inside a tent, for the hub's own Bolt checkout, the host runs the pull holding the board's locks itself,
// so the process asks for it holding neither and records nothing of what the pull moved.
// The board write lock is then taken and held across every write, and each commit goes to the host as a board commit.
// A write can then follow a commit that another writer landed after the pull.
// It never pushes.
func (b *Bolt) PullThenCommitWritten(ctx context.Context, writes []BoltWrite, rec *Mutations) (res fabriclayout.BoltWriteResult, err error) {
	leaveGate, err := pauserecord.AdmitContext(ctx, pushLockGateOp)
	if err != nil {
		return fabriclayout.BoltWriteResult{}, fmt.Errorf("fabricengine: pull the board at %s: %w", b.path, err)
	}
	defer leaveGate()
	defer func() { res.Mutations = rec.Snapshot() }()

	route, err := tentBoardRoute(b.path)
	if err != nil {
		return fabriclayout.BoltWriteResult{}, err
	}
	if route != nil {
		return b.pullOnHostThenCommitWritten(route, writes, rec)
	}
	reader := newSnapshotReader("", nil)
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
	return b.commitWrites(nil, reader.repo(b.path), writes, rec)
}

// pullOnHostThenCommitWritten has the host pull the board through route.
// It then runs and commits writes under the board write lock.
func (b *Bolt) pullOnHostThenCommitWritten(route *tentBoard, writes []BoltWrite, rec *Mutations) (fabriclayout.BoltWriteResult, error) {
	skip, detail, err := route.pull()
	if err != nil {
		return fabriclayout.BoltWriteResult{}, err
	}
	if skip != "" {
		return fabriclayout.BoltWriteResult{Skipped: skip, SkipDetail: detail}, nil
	}
	l, err := b.acquireWriteLock()
	if err != nil {
		return fabriclayout.BoltWriteResult{}, err
	}
	defer func() { _ = l.Release() }()
	return b.commitWrites(route, newSnapshotReader("", nil).repo(b.path), writes, rec)
}

// commitWrites runs each write in order and commits its paths as its own commit.
// It commits through route, or in repo when route is nil.
// The caller holds the board write lock.
// A write or commit error stops the sequence and is returned with the commits already landed kept in the result.
func (b *Bolt) commitWrites(route *tentBoard, repo *gitrepo.Repo, writes []BoltWrite, rec *Mutations) (res fabriclayout.BoltWriteResult, err error) {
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
		sha, committed, err := commitBoardPaths(route, repo, write.Message, verdict.Stage)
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
// It records in rec what moved.
// It first commits each file with an uncommitted change that a registered Bolt replayer claims.
// A Bolt dirty with any other file, or diverged, cannot be brought up to date:
// it returns a non-empty skip with a detail naming the way forward.
// A Bolt with no upstream, and a pull honoring SkipGit, does nothing.
// Before it fetches, it passes the pause gate opts.Context carries, else the process's.
// It stays admitted until it returns.
// A wait there that the carried gate's context ends returns that context's error, with nothing fetched.
// It fetches holding no lock and never holds the board write lock while it waits on the push lock.
// Inside a tent, the host runs the pull of the hub's own Bolt checkout and takes those locks itself.
// rec then records nothing of what the pull moved.
func (b *Bolt) Pull(opts SyncOptions, rec *Mutations) (fabriclayout.BoltSkip, string, error) {
	if opts.SkipGit {
		return "", "", nil
	}
	leaveGate, err := pauserecord.AdmitContext(opts.callContext(), pushLockGateOp)
	if err != nil {
		return "", "", fmt.Errorf("fabricengine: pull the board at %s: %w", b.path, err)
	}
	defer leaveGate()
	route, err := tentBoardRoute(b.path)
	if err != nil {
		return "", "", err
	}
	if route != nil {
		return route.pull()
	}
	reader := newSnapshotReader("", nil)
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

// fetchForPull fetches origin into the Bolt's checkout for a pull, holding no lock.
// A fetch writes only refs and objects, so a board write can run beside it.
// fetchErr is a failed fetch, which the pull judges once it holds its locks.
// err is a records store whose origin layout cannot be read, naming the refspecs to restore, with nothing fetched.
func (b *Bolt) fetchForPull(reader *snapshotReader) (fetchErr, err error) {
	// A store that lost its fetch refspecs fetches nothing and still exits clean, so the layout is read first.
	if _, err := originNamespaceAt(reader.repo(b.path), b.path); err != nil {
		return nil, err
	}
	repo := reader.repo(b.path)
	fetchErr = repo.Fetch()
	if fetchErr != nil {
		// A failed fetch is classed here, since asking origin under the pull's locks would make board writes wait on it.
		fetchErr = fetchFailure(repo, b.path, fetchErr)
	}
	return fetchErr, nil
}

// runPull brings Bolt up to date with the upstream fetchForPull fetched, recording its effects on rec.
// fetchErr is the fetch's failure, and the pull does nothing when Bolt has no upstream.
// It takes the board checkout's push lock and the board write lock, and never waits on either while it holds the other,
// so a board write never queues behind a push.
// The push lock is needed because a coalesced push rebases the board under it without the write lock,
// and could otherwise rebase the board mid-drop.
// It releases the push lock before it returns and hands the caller the held board write lock to release.
// An error releases both and returns no lock.
// It judges which runs origin ended ahead of both locks.
// When the board or its upstream moved before it held them, it releases them and starts again, up to boltPullAttempts times;
// on the last attempt a run that judgment missed is read as not ended, and logged at Warn.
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

// boltPullRead reads what the Bolt pull flow asks for, and takes its locks.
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
	pushLock, writeLock, err := acquirePushAndWriteLocks(pushLockPath, writeLockPath)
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
// It reads the board's upstream, sides and realign verdict for itself, as the pull reads them under its locks,
// and walks the run ledger's whole history when a run calls for it.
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

func (b *Bolt) skip(skip fabriclayout.BoltSkip, detail string) (fabriclayout.BoltSkip, string) {
	logger.Warn("fabricengine: board not brought up to date, nothing written", "skip", string(skip), "detail", detail)
	return skip, detail
}

// divergedDetail words the way forward for a board whose own commits cannot be replayed onto its moved upstream.
func (b *Bolt) divergedDetail(branch string, conflicts, localCommits []string) string {
	return fmt.Sprintf("the board at %s holds commits its upstream lacks and could not replay them onto the moved upstream: %s; re-run the command afterwards",
		b.path, fabriccore.RecordsConflictWayForward(b.path, branch, conflicts, localCommits, fabriccore.PushStep(fabriclayout.FailedPush{Repo: fabriclayout.RepoBolt}, nil)))
}
