// takeoverwrite.go writes the takeover entry that moves a run to this machine, the writer beside takeover.go's reader.
// It takes the locks, makes the reads and runs the actions of the takeover flow and of each branch's landing.

package fabricengine

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/state"
)

// primePairSlug names the prime's pair in owner archive tags and in the teardown lock of its records branch.
const primePairSlug = "root"

// takeoverBeforePushHook is nil in production.
// When set, it runs before each push attempt of a takeover entry, with the attempt's number counted from one.
var takeoverBeforePushHook func(attempt int)

// TakeOverRequest names the run a takeover moves and how it waits.
type TakeOverRequest struct {
	// Slug is the run moved, and the slug of its pair.
	Slug string
	// Subject is the adopt subject written into the entry.
	Subject string
	// Machine is this machine's current name, the machine the entry names.
	Machine string
	// Pair is the run's pair, which is already present here.
	Pair *lymcwd.Location
	// Parent is the parent pair, nil when the parent is the prime.
	Parent *lymcwd.Location
	// At is the time the entry is recorded.
	At time.Time
	// Delays are the waits between a rejected push and its retry, and nil means gitrepo.PushBackoffDelays.
	Delays []time.Duration
	// LockWait is the wait for each teardown lock, and zero means StatusPushLockWait.
	LockWait time.Duration
}

// takeoverStatusPatch declares the one key of a status file the takeover writes.
// A rewrite through internal/state keeps every other key of the file.
type takeoverStatusPatch struct {
	Takeover *fabriclayout.TakeoverEntry `json:"takeover"`
}

// TakeOverRun moves the run req names to this machine and leaves the takeover entry on origin.
// It passes the process's pause gate before it takes the first teardown lock and stays admitted until it returns,
// so a pause never holds it while it holds a teardown lock or a push lock.
// It takes the moved slug's teardown lock and then the parent slug's, `root` for the prime, each exclusive.
// It holds both until it returns, so no push of either pair runs meanwhile.
// A lock still held when its wait runs out refuses with an error wrapping ErrPairPushRunning, before anything is fetched.
// It then fetches the code and records branches of the pair and of the parent.
// It archives the local tips origin lacks of both pairs under owner archive tags pushed to origin.
// It moves the pair's local branches onto origin's tips, and an anchor change there refuses unwrapped.
// It writes the entry into the run's status file on the pair's records branch and on the parent's.
// It commits each and pushes the pair's before the parent's, with no code side.
// A push origin rejects is retried after each of Delays:
// the entry commit is dropped, this machine's other commits origin lacks are replayed onto origin's new tip,
// and the entry is written again on top.
// A replay that conflicts is undone and returned naming the run,
// and an exhausted retry returns the last push's error;
// either way the branch ends at its local commits without the entry commit.
// It last moves the local branches to origin's tips and drops this machine's hand-over mark of the slug.
// A fetch or fast-forward error is returned as it is.
// The entry stays once pushed, and a re-run finds the run's record on origin naming this machine.
// A process lacking the run-records paths or the run locks is refused before any lock or fetch.
func TakeOverRun(prime *lymcwd.Location, req TakeOverRequest) (fabriclayout.TakeOverResult, error) {
	_, result, err := runTakeOver(prime, req)
	return result, err
}

// takeOverRead reads what the takeover flow asks for.
type takeOverRead struct {
	prime    *lymcwd.Location
	parent   *lymcwd.Location
	req      TakeOverRequest
	lockWait time.Duration
	facts    fabriccore.TakeOverRunFacts
}

// runTakeOver runs the takeover flow and returns the snapshot it ended on beside its result.
// The landings take the parent's location from its slug, the prime's being `root`.
func runTakeOver(prime *lymcwd.Location, req TakeOverRequest) (fabriccore.Snapshot, fabriclayout.TakeOverResult, error) {
	run := &takeOverRead{prime: prime, parent: req.Parent, req: req, lockWait: req.LockWait}
	parentSlug := primePairSlug
	if run.parent == nil {
		run.parent = prime
	} else {
		parentSlug = run.parent.WorktreeName
	}
	if run.lockWait == 0 {
		run.lockWait = fabriclayout.StatusPushLockWait
	}
	run.facts = fabriccore.TakeOverRunFacts{Slug: req.Slug, ParentSlug: parentSlug, Machine: req.Machine, Subject: req.Subject, At: req.At}

	leaveGate := pauserecord.Admit(pushLockGateOp)
	defer leaveGate()
	reader := run.reader()
	env := newRunEnv(nil, prime, NewMutations(prime.HubPath), reader)
	env.backoff = req.Delays
	snapshot, err := runRule(fabriccore.TakeOverRule, fabriccore.TakeOverRule(fabriccore.Snapshot{}), reader, run.lock, env, nil)
	if failure, failed := fabriccore.LastFailure(snapshot); err == nil && failed {
		err = failure.Err
		if failure.Action.Kind == fabriccore.ActionOwnerArchive {
			err = fmt.Errorf("%w: pair %s: %w", ErrArchiveFailed, failure.Action.Ref, err)
		}
	}
	return snapshot, takeOverResult(snapshot), err
}

// takeOverResult returns the owner archive tags the takeover of snapshot pushed, and the pushes its landings repeated.
func takeOverResult(snapshot fabriccore.Snapshot) fabriclayout.TakeOverResult {
	var result fabriclayout.TakeOverResult
	for _, outcome := range snapshot.Outcomes {
		switch {
		case outcome.Action.Kind == fabriccore.ActionOwnerArchive && outcome.Produced.Tag != "":
			result.Tags = append(result.Tags, outcome.Produced.Tag)
		case outcome.Action.Kind == fabriccore.ActionTakeoverLand && outcome.Produced.Landing != nil:
			for _, landed := range outcome.Produced.Landing.Outcomes {
				if landed.Action.Kind == fabriccore.ActionWait {
					result.Retries++
				}
			}
		}
	}
	return result
}

// lock takes both teardown locks for the phase under lock, the moved slug's first.
func (s *takeOverRead) lock(phase fabriccore.Phase) (func(), error) {
	var held []*lock.FileLock
	release := func() {
		for _, fileLock := range slices.Backward(held) {
			_ = fileLock.Release()
		}
	}
	if phase != fabriccore.PhaseUnderLock {
		return release, nil
	}
	for _, slug := range []string{s.facts.Slug, s.facts.ParentSlug} {
		if err := ensureTeardownLockDir(s.prime.HubPath, slug); err != nil {
			release()
			return nil, err
		}
		lockPath := fabriclayout.TeardownLockPath(s.prime.HubPath, slug)
		signalLockWait(lockPath)
		fileLock, acquired, err := lock.AcquireWriteLockWithin(lockPath, s.lockWait)
		if err != nil {
			release()
			return nil, fmt.Errorf("take the teardown lock of the pair %q for the takeover of run %q: %w", slug, s.facts.Slug, err)
		}
		if !acquired {
			release()
			return nil, fmt.Errorf("%s: %w", fabriccore.TakeoverLockRefusal(slug, s.facts.Slug), ErrPairPushRunning)
		}
		held = append(held, fileLock)
	}
	return release, nil
}

// reader returns the reader of the takeover flow's fields, which copies the facts into the snapshot after every read.
// Before any lock it reads the seams and the directories the flow covers, and under the locks it fetches them.
func (s *takeOverRead) reader() *snapshotReader {
	reader := newSnapshotReader(s.prime.HubPath, nil)
	reader.field(fabriccore.FieldSeams, func(snapshot *fabriccore.Snapshot) error {
		snapshot.Seams = suppliedSeams()
		pairRecords, parentRecords := RecordsWorktree(s.req.Pair), RecordsWorktree(s.parent)
		s.facts.Dirs = []string{s.req.Pair.WorktreePath(), pairRecords, s.parent.WorktreePath(), parentRecords}
		s.facts.Sides = []fabriccore.TakeoverSide{
			{Slug: s.facts.Slug, Name: "code", Dir: s.facts.Dirs[0]},
			{Slug: s.facts.Slug, Name: "records", Dir: pairRecords},
			{Slug: s.facts.ParentSlug, Name: "code", Dir: s.facts.Dirs[2]},
			{Slug: s.facts.ParentSlug, Name: "records", Dir: parentRecords},
		}
		return nil
	})
	reader.field(fabriccore.FieldTakeoverFetch, func(*fabriccore.Snapshot) error {
		for _, dir := range s.facts.Dirs {
			if err := reader.repo(dir).Fetch(); err != nil {
				return fmt.Errorf("fetch %s for the takeover of run %q: %w", dir, s.facts.Slug, err)
			}
		}
		s.facts.Fetched = true
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.TakeOver = s.facts })
	return reader
}

// runTakeoverLand lands the action's takeover entry of the run Ref on the records worktree at Path of the pair Slug:
// it writes the entry, commits it and pushes it under the branch's records push lock.
// The verb has passed the process's pause gate, so a pause never holds it while it holds the lock.
// It produces the snapshot the landing ended on, whatever it ended in.
func runTakeoverLand(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	loc := env.location
	if action.Slug != primePairSlug {
		pair, err := env.namedPair(action.Slug)
		if err != nil {
			return fabriccore.Produced{}, err
		}
		loc = pair
	}
	landing := &takeoverLanding{
		loc:    loc,
		delays: env.backoff,
		facts:  fabriccore.TakeoverLandFacts{Slug: action.Ref, Entry: *action.Entry, Weft: action.Path},
	}
	if landing.delays == nil {
		landing.delays = gitrepo.PushBackoffDelays()
	}
	reader := landing.reader()
	snapshot, err := runRule(fabriccore.TakeoverLandRule, fabriccore.TakeoverLandRule(fabriccore.Snapshot{}), reader, landing.lock,
		newRunEnv(env.topology, loc, env.rec, reader), nil)
	if err == nil {
		err = landing.result(snapshot)
	}
	return fabriccore.Produced{Landing: &snapshot}, err
}

// runTakeoverEntryCommit writes the action's takeover entry into a status record and commits it.
// The record is Paths[0] of the records worktree at Path, and the write takes the lock Lock.
func runTakeoverEntryCommit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	statusPath := filepath.Join(action.Path, filepath.FromSlash(action.Paths[0]))
	if err := state.WriteJSON(statusPath, action.Lock, takeoverStatusPatch{Takeover: action.Entry}); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("write the takeover entry into %s: %w", statusPath, err)
	}
	sha, committed, err := env.reader.repo(action.Path).StageAndCommit(action.Message, action.Paths)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	if committed {
		env.rec.Append(fabriclayout.KindCommitCreated, action.Path, sha)
	}
	return fabriccore.Produced{}, nil
}

// runTakeoverPush pushes the takeover entry's commit of the records worktree at the action's Path, rebasing nothing.
func runTakeoverPush(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	env.pushes++
	if takeoverBeforePushHook != nil {
		takeoverBeforePushHook(env.pushes)
	}
	weft := env.reader.repo(action.Path)
	ns, err := originNamespaceAt(weft, action.Path)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	return fabriccore.Produced{}, weft.PushRebaseFree(ns)
}

// runHandOverMarkDrop removes this machine's hand-over mark of the run Ref.
func runHandOverMarkDrop(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	return fabriccore.Produced{}, DropHandOverMark(env.location.HubPath, action.Ref)
}

// takeoverLanding reads what the landing of the takeover entry on the records branch of loc asks for.
type takeoverLanding struct {
	loc    *lymcwd.Location
	delays []time.Duration
	facts  fabriccore.TakeoverLandFacts
	// retryErr is the error of the last retry read.
	retryErr error
	// reads is the reader of the landing's fields, whose handles its lock shares.
	reads *snapshotReader
}

// result returns the error the landing of snapshot ended in.
// A give-up joins its error with the error of the entry's drop.
func (l *takeoverLanding) result(snapshot fabriccore.Snapshot) error {
	stop := string(fabriccore.TakeoverLandVerdict(snapshot))
	if n := len(snapshot.Outcomes); n > 0 {
		last := snapshot.Outcomes[n-1]
		switch {
		case last.Action.Kind == fabriccore.ActionTakeoverEntryDrop:
			if l.retryErr != nil {
				return errors.Join(l.retryErr, last.Err)
			}
			push, _ := lastTakeoverPush(snapshot)
			return errors.Join(fmt.Errorf("%s: %w", stop, push.Err), last.Err)
		case last.Class != fabriccore.OutcomeDone:
			return last.Err
		}
	}
	if stop != "" {
		return errors.New(stop)
	}
	return nil
}

// lastTakeoverPush returns the outcome of the last push of the entry in snapshot, and how many pushes ran.
func lastTakeoverPush(snapshot fabriccore.Snapshot) (fabriccore.Outcome, int) {
	var last fabriccore.Outcome
	attempts := 0
	for _, outcome := range snapshot.Outcomes {
		if outcome.Action.Kind == fabriccore.ActionTakeoverPush {
			last, attempts = outcome, attempts+1
		}
	}
	return last, attempts
}

// lock takes the branch's records push lock for the phase under lock.
func (l *takeoverLanding) lock(phase fabriccore.Phase) (func(), error) {
	if phase != fabriccore.PhaseUnderLock {
		return func() {}, nil
	}
	lockDir, err := ensureWeftLockDirAt(l.reads.repo(l.facts.Weft), l.facts.Weft)
	if err != nil {
		return nil, err
	}
	held, acquired, err := lock.AcquireWriteLockWithin(filepath.Join(lockDir, weftPushLockFile), fabriclayout.StatusPushLockWait)
	if err != nil {
		return nil, fmt.Errorf("take the push lock of %s for the takeover of run %q: %w", l.facts.Weft, l.facts.Slug, err)
	}
	if !acquired {
		return nil, fmt.Errorf("the push lock of %s stayed held, so the takeover entry of run %q is not written: %w", l.facts.Weft, l.facts.Slug, ErrPushLockBusy)
	}
	return func() { _ = held.Release() }, nil
}

// reader returns the reader of the landing's fields, which copies the facts into the snapshot after every read.
// The branch and the retry are cursors, since each retry of a rejected push reads both afresh.
func (l *takeoverLanding) reader() *snapshotReader {
	reader := newSnapshotReader(l.loc.HubPath, nil)
	l.reads = reader
	reader.cursorField(fabriccore.FieldTakeoverBranch, func(*fabriccore.Snapshot) error { return l.readBranch(reader) })
	reader.field(fabriccore.FieldTakeoverPush, func(snapshot *fabriccore.Snapshot) error {
		var push fabriccore.Outcome
		push, l.facts.Attempts = lastTakeoverPush(*snapshot)
		l.facts.Rejected = errors.Is(push.Err, gitrepo.ErrPushRejected)
		return nil
	})
	reader.cursorField(fabriccore.FieldTakeoverRetry, func(*fabriccore.Snapshot) error {
		l.facts.RetryReads++
		if l.retryErr = l.readRetry(reader); l.retryErr != nil {
			l.facts.RetryError = l.retryErr.Error()
		}
		return nil
	})
	reader.publishing(func(snapshot *fabriccore.Snapshot) {
		snapshot.Land = l.facts
		snapshot.Backoff = l.delays
	})
	return reader
}

// readBranch reads, through reader, the tip the entry is committed onto and the run's status file.
// The status file is read under the anchor the branch records.
// The first read also reads the namespace of the branch's origin, which the push takes from the same answer.
func (l *takeoverLanding) readBranch(reader *snapshotReader) error {
	weft, slug := l.facts.Weft, l.facts.Slug
	if l.facts.BranchReads == 0 {
		if _, err := originNamespaceAt(reader.repo(weft), weft); err != nil {
			return err
		}
	}
	base, err := reader.headCommit(weft)
	if err != nil {
		return err
	}
	l.facts.Base = base
	names, err := RepoWiredNames(l.loc)
	if err != nil {
		return fmt.Errorf("load the wired names to find the status file of run %q: %w", slug, err)
	}
	anchor, err := treeAnchor(reader.repo(weft), weft, "HEAD", names, l.loc.AnchorRel)
	if err != nil {
		return err
	}
	statusRel, err := installedRunRecordPaths.Load().TreeStatusRel(slug)
	if err != nil {
		return err
	}
	l.facts.StatusRel = path.Join(filepath.ToSlash(anchor), statusRel)
	l.facts.HasRecord = pathPresent(filepath.Join(weft, filepath.FromSlash(l.facts.StatusRel)))
	if l.facts.HasRecord {
		l.facts.StatusLock = installedRunLocks.Load().StatusLock(l.loc, slug)
	}
	l.facts.BranchReads++
	return nil
}

// readRetry fetches the branch through reader.
// It then reads origin's tip, this machine's other commits and the paths that differ.
func (l *takeoverLanding) readRetry(reader *snapshotReader) error {
	weft, slug := l.facts.Weft, l.facts.Slug
	repo := reader.repo(weft)
	if err := repo.Fetch(); err != nil {
		return fmt.Errorf("fetch %s to retry the takeover entry of run %q: %w", weft, slug, err)
	}
	upstream, hasUpstream, err := upstreamSHAAt(repo, weft)
	if err != nil {
		return fmt.Errorf("read the upstream of %s to retry the takeover entry of run %q: %w", weft, slug, err)
	}
	if !hasUpstream {
		return fmt.Errorf("%s has no upstream to retry the takeover entry of run %q over", weft, slug)
	}
	ahead, err := repo.CommitsNotIn(l.facts.Base, upstream)
	if err != nil {
		return err
	}
	slices.Reverse(ahead)
	touched, err := diffNames(repo, "HEAD", upstream, nil)
	if err != nil {
		return err
	}
	l.facts.Upstream, l.facts.Ahead, l.facts.Touched = upstream, ahead, touched
	return nil
}
