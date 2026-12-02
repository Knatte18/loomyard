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
	_, _, result, err := runTakeOver(prime, req)
	return result, err
}

// takeOverSteps is one run of the takeover flow: its facts, its result and what each landing read.
type takeOverSteps struct {
	prime    *lymcwd.Location
	parent   *lymcwd.Location
	req      TakeOverRequest
	lockWait time.Duration
	rec      *Mutations
	facts    fabriccore.TakeOverRunFacts
	result   fabriclayout.TakeOverResult
	lands    []fabriccore.Snapshot
	last     error
}

// runTakeOver runs the takeover flow and returns the snapshot it ended on and each landing's, beside its result.
func runTakeOver(prime *lymcwd.Location, req TakeOverRequest) (fabriccore.Snapshot, []fabriccore.Snapshot, fabriclayout.TakeOverResult, error) {
	run := &takeOverSteps{prime: prime, parent: req.Parent, req: req, lockWait: req.LockWait, rec: NewMutations(prime.HubPath)}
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
	snapshot, err := runRule(fabriccore.TakeOverRule, fabriccore.TakeOverRule(fabriccore.Snapshot{}), run.reader(), run.lock,
		keepingLastError(&run.last, run.runners()), nil)
	if err == nil && lastFailed(snapshot) {
		err = run.last
		if action := snapshot.Outcomes[len(snapshot.Outcomes)-1].Action; action.Kind == fabriccore.ActionOwnerArchive {
			err = fmt.Errorf("%w: pair %s: %w", ErrArchiveFailed, action.Ref, err)
		}
	}
	return snapshot, run.lands, run.result, err
}

// lock takes both teardown locks for the phase under lock, the moved slug's first.
func (s *takeOverSteps) lock(phase fabriccore.Phase) (func(), error) {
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
func (s *takeOverSteps) reader() *snapshotReader {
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

// runners returns the runners of the takeover flow's actions.
func (s *takeOverSteps) runners() map[fabriccore.ActionKind]actionRunner {
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionOwnerArchive: func(action fabriccore.Action) error {
			tag, err := archiveOwnerTip(s.rec, action.Path, action.Ref, action.Message, action.CommitUncommitted)
			if err != nil {
				return fmt.Errorf("archive the %s tip: %w", action.Message, err)
			}
			if tag != "" {
				s.result.Tags = append(s.result.Tags, tag)
			}
			return nil
		},
		fabriccore.ActionDropLocal: func(action fabriccore.Action) error {
			_, err := DropLocal(s.rec, s.prime, action.Ref)
			return err
		},
		fabriccore.ActionTakeoverLand: func(action fabriccore.Action) error {
			loc := s.parent
			if action.Path == s.facts.Dirs[1] {
				loc = s.req.Pair
			}
			snapshot, err := s.land(loc, action.Path)
			s.lands = append(s.lands, snapshot)
			for _, outcome := range snapshot.Outcomes {
				if outcome.Action.Kind == fabriccore.ActionWait {
					s.result.Retries++
				}
			}
			return err
		},
		fabriccore.ActionUpstreamFastForward: func(action fabriccore.Action) error {
			upstream, hasUpstream, err := upstreamSHAAt(action.Path)
			if err != nil || !hasUpstream {
				return err
			}
			return gitrepo.New(action.Path).MergeFFOnly(upstream)
		},
		fabriccore.ActionHandOverMarkDrop: func(action fabriccore.Action) error {
			return DropHandOverMark(s.prime.HubPath, action.Ref)
		},
	}
}

// takeoverLanding is one run of the landing of the takeover entry on the records branch of loc.
type takeoverLanding struct {
	rec    *Mutations
	loc    *lymcwd.Location
	entry  fabriclayout.TakeoverEntry
	delays []time.Duration
	facts  fabriccore.TakeoverLandFacts
	// pushErr and retryErr are the errors of the last push and of the last retry read.
	pushErr  error
	retryErr error
	attempts int
	last     error
}

// land writes the takeover entry on the records worktree weft of loc, commits it and pushes it.
// It does so under the records push lock.
// The caller has passed the process's pause gate, so a pause never holds it while it holds the lock.
// It returns the snapshot the landing ended on.
func (s *takeOverSteps) land(loc *lymcwd.Location, weft string) (fabriccore.Snapshot, error) {
	landing := &takeoverLanding{
		rec:    s.rec,
		loc:    loc,
		entry:  fabriclayout.TakeoverEntry{Machine: s.req.Machine, Subject: s.req.Subject, At: s.req.At.UTC().Format(time.RFC3339)},
		delays: s.req.Delays,
		facts:  fabriccore.TakeoverLandFacts{Slug: s.req.Slug, Machine: s.req.Machine, Weft: weft},
	}
	if landing.delays == nil {
		landing.delays = gitrepo.PushBackoffDelays()
	}
	snapshot, err := runRule(fabriccore.TakeoverLandRule, fabriccore.TakeoverLandRule(fabriccore.Snapshot{}), landing.reader(), landing.lock,
		keepingLastError(&landing.last, landing.runners()), nil)
	if err != nil {
		return snapshot, err
	}
	return snapshot, landing.result(snapshot)
}

// result returns the error the landing of snapshot ended in.
// A give-up joins its error with the error of the entry's drop.
func (l *takeoverLanding) result(snapshot fabriccore.Snapshot) error {
	stop := string(fabriccore.TakeoverLandVerdict(snapshot))
	if n := len(snapshot.Outcomes); n > 0 {
		switch {
		case snapshot.Outcomes[n-1].Action.Kind == fabriccore.ActionTakeoverEntryDrop:
			if l.retryErr != nil {
				return errors.Join(l.retryErr, l.last)
			}
			return errors.Join(fmt.Errorf("%s: %w", stop, l.pushErr), l.last)
		case lastFailed(snapshot):
			return l.last
		}
	}
	if stop != "" {
		return errors.New(stop)
	}
	return nil
}

// lock takes the branch's records push lock for the phase under lock.
func (l *takeoverLanding) lock(phase fabriccore.Phase) (func(), error) {
	if phase != fabriccore.PhaseUnderLock {
		return func() {}, nil
	}
	lockDir, err := ensureWeftLockDirAt(l.facts.Weft)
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
	reader.cursorField(fabriccore.FieldTakeoverBranch, func(*fabriccore.Snapshot) error { return l.readBranch(reader) })
	reader.field(fabriccore.FieldTakeoverPush, func(*fabriccore.Snapshot) error {
		l.facts.Attempts = l.attempts
		l.facts.Rejected = errors.Is(l.pushErr, gitrepo.ErrPushRejected)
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
// The first read also reads the namespace of the branch's origin.
func (l *takeoverLanding) readBranch(reader *snapshotReader) error {
	weft, slug := l.facts.Weft, l.facts.Slug
	if l.facts.BranchReads == 0 {
		ns, err := originNamespaceAt(weft)
		if err != nil {
			return err
		}
		l.facts.Heads, l.facts.Tags = ns.Heads, ns.Tags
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
	anchor, err := treeAnchor(weft, "HEAD", names, l.loc.AnchorRel)
	if err != nil {
		return err
	}
	statusRel, err := installedRunRecordPaths.Load().TreeStatusRel(slug)
	if err != nil {
		return err
	}
	l.facts.StatusRel = path.Join(filepath.ToSlash(anchor), statusRel)
	l.facts.StatusPath = filepath.Join(weft, filepath.FromSlash(l.facts.StatusRel))
	l.facts.HasRecord = pathPresent(l.facts.StatusPath)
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
	upstream, hasUpstream, err := upstreamSHAAt(weft)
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
	touched, err := diffNames(weft, "HEAD", upstream, nil)
	if err != nil {
		return err
	}
	l.facts.Upstream, l.facts.Ahead, l.facts.Touched = upstream, ahead, touched
	return nil
}

// runners returns the runners of the landing's actions.
func (l *takeoverLanding) runners() map[fabriccore.ActionKind]actionRunner {
	return map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionTakeoverEntryCommit: func(action fabriccore.Action) error {
			if err := state.WriteJSON(l.facts.StatusPath, l.facts.StatusLock, takeoverStatusPatch{Takeover: &l.entry}); err != nil {
				return fmt.Errorf("write the takeover entry of run %q into %s: %w", l.facts.Slug, l.facts.StatusPath, err)
			}
			sha, committed, err := gitrepo.New(action.Path).StageAndCommit(action.Message, action.Paths)
			if err != nil {
				return err
			}
			if committed {
				l.rec.Append(fabriclayout.KindCommitCreated, action.Path, sha)
			}
			return nil
		},
		fabriccore.ActionTakeoverPush: func(action fabriccore.Action) error {
			l.attempts++
			if takeoverBeforePushHook != nil {
				takeoverBeforePushHook(l.attempts)
			}
			l.pushErr = gitrepo.New(action.Path).PushRebaseFree(gitrepo.RefNamespace{Heads: l.facts.Heads, Tags: l.facts.Tags})
			return l.pushErr
		},
		fabriccore.ActionTakeoverReplay: func(action fabriccore.Action) error {
			req := replayRequest(action.Path, ownedWarpCheckout(action.Path), l.facts.Touched)
			if err := dropTakeoverEntryAndReplayOnto(l.rec, req, gitrepo.New(action.Path), action.SHA, action.Ref, l.facts.Ahead); err != nil {
				return fmt.Errorf("replay this machine's other commits of %s onto origin's tip for the takeover of run %q: %w", action.Path, l.facts.Slug, err)
			}
			return nil
		},
		fabriccore.ActionTakeoverEntryDrop: func(action fabriccore.Action) error {
			req := replayRequest(action.Path, ownedWarpCheckout(action.Path), nil)
			return dropTakeoverEntryAndReplayOnto(l.rec, req, gitrepo.New(action.Path), action.SHA, action.SHA, nil)
		},
	}
}
