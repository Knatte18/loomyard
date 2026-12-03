// originreconcilemoves.go holds the origin reconcile's moving half.
// It fast-forwards or replays the local branches a judging pass found behind origin, and reads the ended set.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

const (
	busyPrimeLock       = "prime"
	busyPrimeParentLock = "prime parent"
	busyWeftWriteLock   = "weft write"
	busyWeftPushLock    = "weft push"
	busyBoardWriteLock  = "board write"
	busyBoardPushLock   = "board push"
)

const pushLockPoll = time.Second

// tryPrimeLock takes the hub's prime lock by one try-acquire, never waiting.
// A lock another holder has returns held false with no error.
func tryPrimeLock(l *lymcwd.Location) (release func(), held bool, err error) {
	path := installedRunLocks.Load().PrimeRunLock(l)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, false, fmt.Errorf("fabricengine: create the prime lock directory: %w", err)
	}
	prime, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		return nil, false, fmt.Errorf("fabricengine: acquire the prime lock: %w", err)
	}
	if !acquired {
		return nil, false, nil
	}
	return func() { _ = prime.Release() }, true, nil
}

// tryRecordsLocks takes a records branch's write lock and then its push lock, each by one try-acquire.
// A held lock returns its name in busy, with pushHeld set when it was the push lock, and nothing held.
func tryRecordsLocks(repo *gitrepo.Repo, worktree string, bolt bool) (release func(), busy string, pushHeld bool, err error) {
	writePath := ""
	pushPath := ""
	writeName := busyWeftWriteLock
	pushName := busyWeftPushLock
	weftLockDir := ""
	if bolt {
		writePath, err = BoltLockPath(worktree, fabriclayout.BoardWriteLockFile)
		if err != nil {
			return nil, "", false, err
		}
		pushPath, err = repo.PushLockPath()
		if err != nil {
			return nil, "", false, err
		}
		writeName = busyBoardWriteLock
		pushName = busyBoardPushLock
	} else {
		lockDir, err := ensureWeftLockDirAt(repo, worktree)
		if err != nil {
			return nil, "", false, err
		}
		weftLockDir = lockDir
		writePath = filepath.Join(lockDir, weftWriteLockFile)
		pushPath = filepath.Join(lockDir, weftPushLockFile)
	}

	writeLock, acquired, err := lock.TryAcquireWriteLock(writePath)
	if err != nil {
		return nil, "", false, fmt.Errorf("fabricengine: acquire the %s lock of %s: %w", writeName, worktree, err)
	}
	if !acquired {
		return nil, writeName, false, nil
	}
	pushLock, acquired, err := lock.TryAcquireWriteLock(pushPath)
	if err != nil {
		_ = writeLock.Release()
		return nil, "", false, fmt.Errorf("fabricengine: acquire the %s lock of %s: %w", pushName, worktree, err)
	}
	if !acquired {
		_ = writeLock.Release()
		return nil, pushName, true, nil
	}
	releasePush := pushLock.Release
	if weftLockDir != "" {
		releasePush = holdPushLock(pushLock, weftLockDir, time.Now())
	}
	return func() {
		_ = releasePush()
		_ = writeLock.Release()
	}, "", false, nil
}

// waitRecordsLocks takes a records branch's locks as tryRecordsLocks does.
// While the write lock is free and the push lock is held, it tries both again every pushLockPoll.
// It stops once opts' PushLockWait has passed in sleeps.
// It holds no lock between two tries, so the push holding the lock can take the write lock meanwhile.
func waitRecordsLocks(repo *gitrepo.Repo, worktree string, bolt bool, opts ReconcileOptions) (release func(), busy string, pushHeld bool, err error) {
	var waited time.Duration
	for {
		release, busy, pushHeld, err = tryRecordsLocks(repo, worktree, bolt)
		if err != nil || !fabriccore.WaitOnPushLockAgain(pushHeld, waited, opts.PushLockWait) {
			return release, busy, pushHeld, err
		}
		opts.sleepFor(pushLockPoll)
		waited += pushLockPoll
	}
}

func relativeSlashPaths(dir string, paths []string) ([]string, error) {
	relative := make([]string, 0, len(paths))
	for _, path := range paths {
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return nil, err
		}
		relative = append(relative, filepath.ToSlash(rel))
	}
	sort.Strings(relative)
	return relative, nil
}

// dirtyTrackedPaths returns the tracked uncommitted paths of the checkout at dir, relative to it with slash separators.
func dirtyTrackedPaths(repo *gitrepo.Repo, dir string) ([]string, error) {
	absolute, err := trackedDirtyPaths(repo, dir)
	if err != nil {
		return nil, err
	}
	return relativeSlashPaths(dir, absolute)
}

// pathsChangedBetween returns the paths whose content differs between two commits; a rename is a delete and an add.
func pathsChangedBetween(repo *gitrepo.Repo, dir, from, to string) ([]string, error) {
	paths, err := repo.ChangedPaths(from, to, gitrepo.DiffQuery{})
	if err != nil {
		return nil, fmt.Errorf("list the paths that differ between %s and %s in %s: %w", from, to, dir, err)
	}
	return paths, nil
}

// ffWorktree fast-forwards the checkout at worktree to originHead, a descendant of its tip.
// A tracked change on a path the move touches returns BranchDirty naming those paths, with nothing moved.
func ffWorktree(rec *Mutations, repo *gitrepo.Repo, worktree, originHead string) (state fabriclayout.BranchState, dirty []string, err error) {
	touched, err := pathsChangedBetween(repo, worktree, "HEAD", originHead)
	if err != nil {
		return "", nil, err
	}
	changed, err := dirtyTrackedPaths(repo, worktree)
	if err != nil {
		return "", nil, err
	}
	if dirty = fabriccore.DirtyPathsOnFastForward(touched, changed); len(dirty) > 0 {
		return fabriclayout.BranchDirty, dirty, nil
	}
	if err := repo.MergeFFOnly(originHead); err != nil {
		return "", nil, err
	}
	rec.Append(fabriclayout.KindRepoAdvanced, worktree, originHead)
	return fabriclayout.BranchLevel, nil, nil
}

// reconcileRecordsBranch brings the records branch checked out at worktree up to originHead.
// bolt names the board checkout, replayed by entry; any other records branch is a weft, replayed by commit.
// A lock still held returns BranchBusy naming it, and nothing moves.
func reconcileRecordsBranch(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, worktree, originHead string, ended EndedSet, bolt bool, opts ReconcileOptions) (fabriclayout.BranchOutcome, error) {
	var outcome fabriclayout.BranchOutcome
	var facts fabriccore.RecordsMoveFacts
	repo := reader.repo(worktree)
	release, busy, pushHeld, err := waitRecordsLocks(repo, worktree, bolt, opts)
	if err != nil {
		return outcome, err
	}
	if busy != "" {
		facts.BusyLock, facts.PushLockHeld = busy, pushHeld
		return fabriccore.RecordsMoveState(facts), nil
	}
	defer release()

	head, err := repo.CurrentSHA()
	if err != nil {
		return outcome, err
	}
	facts.Level = head == originHead
	if !facts.Level {
		counts, err := repo.AheadBehind(head, originHead)
		if err != nil {
			return outcome, err
		}
		facts.Behind = counts.Ahead == 0
		facts.Ahead = !facts.Behind && counts.Behind == 0
	}
	switch verdict := fabriccore.RecordsMoveState(facts); verdict.State {
	case fabriclayout.BranchFastForward:
		state, dirty, err := ffWorktree(rec, repo, worktree, originHead)
		if err != nil {
			return outcome, err
		}
		outcome.State = state
		outcome.Paths = dirty
		outcome.Moved = state == fabriclayout.BranchLevel
		return outcome, nil
	case fabriclayout.BranchNeedsReplay:
	default:
		return verdict, nil
	}

	var replay ReplayOutcome
	if bolt {
		replay, err = replayBolt(rec, l, worktree, originHead, ended)
	} else {
		replay, err = replayWeft(rec, l, worktree, originHead, ended)
	}
	var refusal *destructiveRefusal
	switch {
	case err == nil:
		moved, err := repo.CurrentSHA()
		if err != nil {
			return outcome, err
		}
		facts.Replayed, facts.Level = true, moved == originHead
	case errors.Is(err, ErrReplayDirty):
		facts.ReplayDirty = true
		if facts.Paths, err = dirtyTrackedPaths(repo, worktree); err != nil {
			return outcome, err
		}
	case errors.Is(err, ErrReplayConflict), errors.As(err, &refusal):
		facts.ReplayConflict, facts.Paths = true, replay.Conflicts
		if facts.Commits, err = repo.CommitsNotIn(head, originHead); err != nil {
			return outcome, err
		}
	default:
		return outcome, err
	}
	return fabriccore.RecordsMoveState(facts), nil
}

// originMover moves the branches one reconcile judged and reports each move on the outcome the branch was judged as.
type originMover struct {
	reads    *snapshotReader
	rec      *Mutations
	l        *lymcwd.Location
	scope    fabriclayout.ReconcileScope
	seams    OriginSeams
	opts     ReconcileOptions
	ended    EndedSet
	targets  []fabriccore.OriginTarget
	outcomes []fabriclayout.BranchOutcome
	live     map[string]bool
	// ownedByEnded holds the slugs of pairs the ended-entries step already judged, whose branches no move touches.
	ownedByEnded map[string]bool
	// owners maps the slug of each entry another machine owns to that owner.
	// Such an entry's records branch is never replayed.
	owners map[string]string
}

// moveAll moves every judged branch that is behind origin, in the order fabriccore.MoveOrder gives.
func (m *originMover) moveAll(pairs []string) error {
	targets := make([]fabriccore.MoveTarget, len(m.targets))
	for i, target := range m.targets {
		targets[i] = fabriccore.MoveTarget{Repo: target.Repo, Slug: target.Slug, Prime: target.Prime}
	}
	bolt, prime, pair := fabriccore.MoveOrder(targets, pairs)

	for _, i := range bolt {
		if err := m.move(i, ""); err != nil {
			return err
		}
	}
	if err := m.movePrime(prime); err != nil {
		return err
	}
	for _, i := range pair {
		if err := m.move(i, ""); err != nil {
			return err
		}
	}
	return nil
}

func (m *originMover) moveFacts(i int, busy string) fabriccore.MoveFacts {
	target := m.targets[i]
	_, elsewhere := m.owners[target.Slug]
	return fabriccore.MoveFacts{
		State:          m.outcomes[i].State,
		Run:            m.scope.Run,
		Repo:           target.Repo,
		Slug:           target.Slug,
		OwnedByEnded:   m.ownedByEnded[target.Slug],
		OwnedElsewhere: elsewhere,
		BusyLock:       busy,
	}
}

// movePrime moves the prime's branches under the prime lock, taking it only when one of them needs a move.
func (m *originMover) movePrime(indexes []int) error {
	pending := slices.ContainsFunc(indexes, func(i int) bool {
		return fabriccore.MoveVerdict(m.moveFacts(i, "")) != fabriccore.MoveNone
	})
	if !pending {
		return nil
	}

	busy := ""
	free := true
	if m.seams.PrimeParentLockFree != nil {
		var err error
		if free, err = m.seams.PrimeParentLockFree(); err != nil {
			return fmt.Errorf("fabricengine: read the prime branch's parent lock: %w", err)
		}
	}
	if !free {
		busy = busyPrimeParentLock
	} else {
		release, held, err := tryPrimeLock(m.l)
		if err != nil {
			return err
		}
		if held {
			defer release()
		} else {
			busy = busyPrimeLock
		}
	}
	for _, i := range indexes {
		if err := m.move(i, busy); err != nil {
			return err
		}
	}
	return nil
}

// move does with the judged branch at index i what the move verdict says, and records the result on the outcome.
// busy names the held lock that keeps the branch from moving.
// The live-pair seam, the move record and the anchor marker are read just before the move they guard.
func (m *originMover) move(i int, busy string) error {
	outcome := &m.outcomes[i]
	target := m.targets[i]
	facts := m.moveFacts(i, busy)
	step := fabriccore.MoveVerdict(facts)
	if step == fabriccore.MoveProbeLive {
		live, err := m.pairLive(target.Slug)
		if err != nil {
			return err
		}
		facts.LiveProbed, facts.Live = true, live
		step = fabriccore.MoveVerdict(facts)
	}
	var moveWayForward, anchor string
	if step == fabriccore.MoveRecords && target.Repo == fabriclayout.RepoRecords {
		var err error
		moveWayForward, facts.MoveStanding, err = MoveInProgress(filepath.Base(target.CodeWorktree), target.Worktree)
		if err != nil {
			return err
		}
		if !facts.MoveStanding {
			if facts.AnchorStopped, anchor, err = m.weftAnchorStopped(target, outcome.OriginHead); err != nil {
				return err
			}
		}
		step = fabriccore.MoveVerdict(facts)
	}

	switch step {
	case fabriccore.MoveNone:
		return nil
	case fabriccore.MoveBusy:
		outcome.State = fabriclayout.BranchBusy
		outcome.BusyLock = busy
	case fabriccore.MoveLive:
		outcome.State = fabriclayout.BranchLive
	case fabriccore.MoveAnchorStopped:
		outcome.State = fabriclayout.BranchAnchorStopped
		if facts.MoveStanding {
			outcome.MoveWayForward = moveWayForward
		} else {
			outcome.Anchor = anchor
		}
	case fabriccore.MoveFastForward:
		// A fast-forward acts on HEAD, which a detached code worktree holds off the judged branch.
		if target.Detached {
			return nil
		}
		repo := m.reads.repo(target.Worktree)
		headBefore, err := repo.CurrentSHA()
		if err != nil {
			return err
		}
		state, dirty, err := ffWorktree(m.rec, repo, target.Worktree, outcome.OriginHead)
		if err != nil {
			return err
		}
		outcome.State = state
		outcome.Paths = dirty
		outcome.Moved = state == fabriclayout.BranchLevel
		outcome.WayForward = branchStopWayForward(m.reads, *outcome)
		if outcome.Moved {
			outcome.Warning = fireTookInAt(repo, target.Worktree, headBefore, outcome.OriginHead)
		}
		return nil
	case fabriccore.MoveRecords:
		location := m.l
		if target.Slug != "" && target.Slug != m.scope.Run {
			var err error
			if location, err = lymcwd.ResolveWorktree(target.CodeWorktree); err != nil {
				return err
			}
		}
		moved, err := reconcileRecordsBranch(m.rec, m.reads, location, target.Worktree, outcome.OriginHead, m.ended, target.Repo == fabriclayout.RepoBolt, m.opts)
		if err != nil {
			return err
		}
		outcome.State = moved.State
		outcome.Paths = moved.Paths
		outcome.Commits = moved.Commits
		outcome.BusyLock = moved.BusyLock
		outcome.PushLockHeld = moved.PushLockHeld
		outcome.Moved = moved.Moved
	}
	outcome.WayForward = branchStopWayForward(m.reads, *outcome)
	return nil
}

// weftAnchorStopped reports whether moving the weft target to originHead is held back,
// and the anchor the way forward sets.
func (m *originMover) weftAnchorStopped(target fabriccore.OriginTarget, originHead string) (stopped bool, anchor string, err error) {
	weft := m.reads.repo(target.Worktree)
	if emptyMarkerStop(weft, target.Worktree) != nil {
		return true, "", nil
	}
	own, err := lymcwd.NamedWorktree(m.l.HubPath, filepath.Base(target.CodeWorktree))
	if err != nil {
		return false, "", err
	}
	names, err := RepoWiredNames(own)
	if err != nil {
		return false, "", fmt.Errorf("fabricengine: load the wired names to compare anchor markers: %w", err)
	}
	anchor, stopped, err = weftAnchorStop(weft, target.Worktree, "HEAD", originHead, names, own.AnchorRel, false)
	return stopped, anchor, err
}

// pairLive reports whether the pair slug is live, asking the seam once per pair.
// With no live-pair seam every pair reads as not live.
func (m *originMover) pairLive(slug string) (bool, error) {
	if live, asked := m.live[slug]; asked {
		return live, nil
	}
	live := false
	if m.seams.LivePair != nil {
		var err error
		if live, err = m.seams.LivePair(slug); err != nil {
			return false, fmt.Errorf("fabricengine: read whether pair %s is live: %w", slug, err)
		}
	}
	m.live[slug] = live
	return live, nil
}

func recordedPairs(l *lymcwd.Location, pairs []string) ([]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	prime, err := resolvePrime(l)
	if err != nil {
		return nil, err
	}
	return recordedAmong(prime, pairs)
}

// readOriginEnded reads which runs origin has ended, from origin's Bolt tip and its history, before any replay.
// A run this machine's own landing has reached is dropped from the set, so no replay sets aside what it is landing.
// A hub with no Bolt branch to read, or one origin no longer has, has an empty set.
func readOriginEnded(reader *snapshotReader, l *lymcwd.Location, targets []fabriccore.OriginTarget, outcomes []fabriclayout.BranchOutcome, runs []string) (EndedSet, error) {
	boltIndex := slices.IndexFunc(targets, func(target fabriccore.OriginTarget) bool { return target.Repo == fabriclayout.RepoBolt })
	if boltIndex < 0 || outcomes[boltIndex].OriginHead == "" {
		return nil, nil
	}
	board := reader.repo(targets[boltIndex].Worktree)

	candidates := map[string]bool{}
	created := map[string]string{}
	for _, slug := range runs {
		candidates[slug] = true
	}
	for i, target := range targets {
		if outcomes[i].State != fabriclayout.BranchNeedsReplay {
			continue
		}
		repo := reader.repo(target.Worktree)
		head, err := repo.CurrentSHA()
		if err != nil {
			return nil, err
		}
		ahead, err := repo.CommitsNotIn(head, outcomes[i].OriginHead)
		if err != nil {
			return nil, err
		}
		if target.Repo == fabriclayout.RepoBolt {
			slugs, stamps, err := localLedgerRuns(repo, head, ahead)
			if err != nil {
				return nil, err
			}
			for _, slug := range slugs {
				candidates[slug] = true
			}
			for slug, stamp := range stamps {
				created[slug] = stamp
			}
			continue
		}
		for _, sha := range ahead {
			detail, err := repo.CommitDetail(sha)
			if err != nil {
				return nil, err
			}
			for _, path := range detail.Paths {
				if slug, found := weftRunSlug(l, path); found {
					candidates[slug] = true
				}
			}
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	slugs := make([]string, 0, len(candidates))
	for slug := range candidates {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	if err := addLocalCreatedStamps(board, slugs, created); err != nil {
		return nil, err
	}
	ended, err := readEndedSet(board, outcomes[boltIndex].OriginHead, slugs, created)
	if err != nil {
		return nil, err
	}
	return withoutFinalizeEntered(reader, l, ended)
}

// addLocalCreatedStamps adds to created the stamp the local run ledger holds for each of slugs that has none yet.
func addLocalCreatedStamps(board *gitrepo.Repo, slugs []string, created map[string]string) error {
	ledger, _, err := runLedger()
	if err != nil {
		return err
	}
	head, err := board.CurrentSHA()
	if err != nil {
		return err
	}
	return addLedgerCreatedStamps(board, ledger, head, created, false, func(slug string) bool { return slices.Contains(slugs, slug) })
}
