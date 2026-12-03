// remove.go implements Remove and RemoveLocal, which tear down a warp and weft worktree pair and its artifacts.
// It reads the snapshot of the removal and runs the actions the removal rules list.
// The pushes of the weft tip and the tag, and every delete on origin, run last in the detached teardown child.

package fabricengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ErrPairSiblingDirty is the sentinel a no-force refusal wraps when the pair's other worktree is dirty.
// Changes inside the record pathspec never raise it: they are committed before the archive.
// The message names neither side of the pair.
// Callers outside this package can match it with errors.Is and offer their own remedy.
var ErrPairSiblingDirty = errors.New("the pair's sibling worktree has uncommitted changes")

// siblingDirtyRefusal carries the refusal text unchanged while unwrapping to ErrPairSiblingDirty.
type siblingDirtyRefusal struct{ msg string }

func (e siblingDirtyRefusal) Error() string { return e.msg }

func (e siblingDirtyRefusal) Unwrap() error { return ErrPairSiblingDirty }

// ErrPairNotFound is the sentinel an error wraps when no trace of the pair remains.
// No worktree stands on either side, and no branch exists locally or on origin.
// The message names neither side of the pair, so callers outside this package can match it with errors.Is.
var ErrPairNotFound = errors.New("pair not found")

// ErrStrayPathKept is the sentinel an error wraps when a non-worktree directory stays at a pair's task worktree path.
// Deleting it failed, after the pair's removal or when Add met a directory of git-ignored output there.
// The pair itself is gone, or never made; the directory blocks the slug's next pair until it is deleted.
var ErrStrayPathKept = errors.New("a directory that is no worktree stays at the pair's task worktree path")

// Remove removes a paired warp and weft worktree with all of its artifacts.
// Without force both worktrees must be clean; with force, uncommitted changes in them are discarded.
// The sibling's dirtiness inside the record pathspec is no refusal: it is committed first, with or without force,
// so the archive covers it.
// Remove refuses the hub's prime worktree outright, since the prime is the warp repository itself.
// It validates slug first, so hub geometry (the Bolt checkout, `_portals`, `_launchers`, `_lym`, `.lym`,
// and every weft sibling) is never torn down as a pair.
// The no-force dirtiness checks, status probes included, are refusals too;
// a refusal leaves the hub and the weft origin untouched, with no tag pushed and nothing torn down.
// After every refusal and before its first teardown mutation, Remove tags the pair's local weft tip.
// The tag, archive/<slug>/<tip>, is reported in ArchiveTag;
// it keeps the run's records alive after the branch is deleted.
// A failed tag returns an error wrapping ErrArchiveFailed, with everything still in place, so a plain re-run retries it.
// The tag is taken whatever remote says, and force does not skip it: force answers dirtiness only.
// A weft repo with no origin proceeds untagged, with ArchiveSkippedReason set on the result.
// The pair's branches are read from the pair before any teardown, through PairTaskBranch.
// A pair made under an earlier branch prefix is torn down by the branches it stands on.
// With no worktree or local branch of the pair left, origin names them.
// After both worktrees are removed, Remove deletes the local warp branch through the destructive gate.
// The gate refuses unless the work is on another ref or has landed on the parent in the pair's origin record.
// A refusal fills CodeBranchKeptReason and Remove still succeeds; force never answers that check.
// The remote steps run last, in a detached child that holds the pair's teardown lock.
// Remove returns without waiting on them and reports RemoteHandedOff.
// The child pushes the weft tip and the archive tag to origin, and with remote deletes the weft and task branches there.
// Each delete holds a lease on the origin tip it observed, so a branch that origin moved since is kept.
// A failed remote step is logged and mailed to the hub's orch with its way forward; a kept branch is no failure.
// In a test binary the remote steps run in process before Remove returns.
// They fill ArchiveTag, OriginArchiveTag, the RemoteBranch and RemoteCodeBranch fields and their steps;
// an archive failure is returned as the error.
// The recorded parent is read before any teardown, since the record lives in the weft worktree the teardown deletes.
// A pair whose task worktree is already gone is finished rather than refused.
// Remove performs whatever teardown remains, in the same order and through the same gates;
// it reports those steps in Steps and sets Finished.
// With nothing of the pair left it returns an error wrapping ErrPairNotFound.
// A sibling branch present only on origin is archived from there by the child and, with remote, deleted there;
// without remote it stays.
// A path at the task worktree's location that is not a registered linked worktree is reported in StrayPath;
// Remove never deletes it.
// A late writer, such as a build server or a session's exit hooks, may refill that path after its removal.
// Remove removes such a directory once more after the sibling's teardown.
// If it cannot, the directory is reported in StrayPath;
// Remove finishes the teardown and returns an error wrapping ErrStrayPathKept that names the directory.
// Before its first mutation, Remove has the teardown child take the pair's teardown lock exclusive.
// This happens after the refusals and the pair inspection.
// The wait for a push of the pair to let go of the lock lasts at most the topology's teardown wait.
// When the wait runs out, Remove returns an error wrapping ErrPairPushRunning before any mutation.
// The child holds the lock past the remote steps.
// A failure after taking it that leaves a worktree of the pair in place releases the lock and spawns no push:
// the pair's next synchronous push carries its commits.
// After a successful teardown, and before it returns, Remove disables auto gc in both hub stores.
// It then runs a best-effort foreground `git gc --auto` in each.
// A failure there is logged and never fails Remove, and a refused or failed Remove runs none of it.
// The rerun argument is the command that retries the removal, such as a cancel that removes the pair;
// a held teardown lock's refusal and the pending-teardown record name it.
// The record names it with no condition on origin,
// so that command must also finish the teardown once nothing of the pair remains.
// An empty rerun names `lym fabric remove <slug>`.
func (t *Topology) Remove(l *lymcwd.Location, slug string, force, remote bool, rerun string) (res fabriclayout.RemoveResult, err error) {
	return t.removePair(l, slug, force, remote, false, rerun)
}

// RemoveLocal removes a paired warp and weft worktree without any origin step and without waiting on another writer.
// It makes every refusal of removal, with force answering dirtiness only.
// A held teardown lock or weft write lock returns an error wrapping ErrPairBusy with nothing changed.
// It commits the sibling's pending records.
// It then puts a local set-aside/<slug>/<sha> tag on the weft tip, reported in SetAsideTag;
// it takes the place of the pushed archive tag.
// It runs no ls-remote.
// It skips the store housekeeping.
// It regenerates the hub workspace file with one attempt at its lock and reports WorkspaceSkipped when the lock is held.
// The commits the pushed archive tag would have carried stay under the local tag.
// The branch deletions keep their gates.
func (t *Topology) RemoveLocal(l *lymcwd.Location, slug string, force bool) (res fabriclayout.RemoveResult, err error) {
	return t.removePair(l, slug, force, false, true, "")
}

// removePair removes a worktree pair. In localMode it skips every origin step and every wait on another writer.
// A non-empty rerun is the command that retries the removal; empty, the retry is `lym fabric remove <slug>`.
func (t *Topology) removePair(l *lymcwd.Location, slug string, force, remote, localMode bool, rerun string) (res fabriclayout.RemoveResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	// Every refusal runs here, through the read the probe RemoveRefusal makes too, so the two cannot drift.
	run, err := t.refuseRemoval(l, slug, force, remote, localMode)
	if err != nil {
		return fabriclayout.RemoveResult{}, err
	}
	run.facts.Rerun = rerun
	// The task worktree's removal reads the pair's anchor, whose marker the records worktree holds.
	// Read here too, so a pair whose anchor cannot be read is refused before any mutation.
	if _, err := lymcwd.NamedWorktree(l.HubPath, slug); err != nil {
		return fabriclayout.RemoveResult{}, fmt.Errorf("read the anchor of %q: %w", slug, err)
	}

	// Registered before the teardown lock, so it runs after the lock's release on every exit past the refusals.
	if localMode {
		defer func() { res.WorkspaceSkipped = regenerateHubWorkspaceNow(rec, l) }()
	} else {
		defer regenerateAfterVerb(rec, l, "remove")
	}

	// The pair's detached pushes hold this lock shared, so no push runs against a worktree this call deletes.
	// A push child that exited on the held lock leaves its commits to the pair's next synchronous push.
	// That push carries them when a failure after this point leaves a worktree behind.
	lockRerun := fmt.Sprintf("re-run `lym fabric remove %s`", slug)
	if rerun != "" {
		lockRerun = "re-run `" + rerun + "`"
	}
	reader := run.reader()
	env := newRunEnv(t, l, rec, reader)
	env.hold, err = t.holdTeardown(rec, rec, l, slug, localMode, lockRerun, !localMode)
	if err != nil {
		return fabriclayout.RemoveResult{}, err
	}
	// The hand-over seam takes the hold; every exit before it releases the lock here.
	defer func() {
		if env.hold != nil {
			env.hold.finish(nil)
		}
	}()

	if removeAfterLockHook != nil {
		if err := removeAfterLockHook(); err != nil {
			return fabriclayout.RemoveResult{}, err
		}
	}

	snapshot, err := runRule(fabriccore.Removal, fabriccore.Removal(fabriccore.Snapshot{}), reader, nil, env, nil)
	// A list that ended on a failed action answers with that runner's error, ahead of any read after it.
	if failure, ended := fabriccore.RemovalFailure(snapshot); ended {
		return fabriclayout.RemoveResult{}, failure.Err
	}
	if err != nil {
		return fabriclayout.RemoveResult{}, readError(err)
	}
	if len(snapshot.ReadFailures) > 0 {
		return fabriclayout.RemoveResult{}, errors.New(snapshot.ReadFailures[0].Detail)
	}

	res = fabriccore.RemovalResult(snapshot)
	var strayErr error
	var handOver fabriccore.Produced
	for _, outcome := range snapshot.Outcomes {
		switch outcome.Action.Kind {
		case fabriccore.ActionLeftoverRemove:
			strayErr = outcome.Err
		case fabriccore.ActionSeamCall:
			handOver = outcome.Produced
		}
	}
	if localMode {
		dropPairRecords(l, fabriccore.RemovalJob(snapshot))
		return res, strayErr
	}
	res.RemoteHandedOff = handOver.RemoteHandedOff
	if !handOver.RemoteRan {
		return res, strayErr
	}
	teardown := handOver.Remote
	res.ArchiveTag, res.OriginArchiveTag = teardown.LocalTag, teardown.OriginTag
	// A sibling found only on origin had no local tip to tag, so its archive is the child's alone.
	if res.ArchiveTag != "" && !slices.Contains(res.Steps, fabriclayout.RemoveStepArchive) {
		res.Steps = append(res.Steps, fabriclayout.RemoveStepArchive)
	}
	res.RemoteBranchDeleted, res.RemoteBranchError, res.RemoteBranchKeptReason = teardown.WeftRemoteDeleted, teardown.WeftRemoteError, teardown.WeftRemoteKeptReason
	res.RemoteCodeBranchDeleted, res.RemoteCodeBranchKeptReason = teardown.TaskDeleted, teardown.TaskKept
	if res.RemoteSkippedReason == "" {
		res.RemoteSkippedReason = teardown.KeptOnOrigin
	}
	if teardown.WeftRemoteDeleted {
		res.Steps = append(res.Steps, fabriclayout.RemoveStepSiblingBranchOnOrigin)
	}
	if teardown.TaskDeleted {
		res.Steps = append(res.Steps, fabriclayout.RemoveStepTaskBranchOnOrigin)
	}
	if handOver.RemoteErr != nil {
		return res, handOver.RemoteErr
	}
	return res, strayErr
}

// readError returns the error of a read that ended a verb, without the field it was read for.
func readError(err error) error {
	var fieldErr *fieldReadError
	if errors.As(err, &fieldErr) {
		return fieldErr.Err
	}
	return err
}

// removeRun reads the snapshot of one removal.
type removeRun struct {
	topology *Topology
	location *lymcwd.Location
	// facts are the facts read before the teardown lock.
	facts fabriccore.RemoveFacts
	// originErr is the error of the origin read, which a removal that cannot read origin returns.
	originErr error
}

func (r *removeRun) job() fabriccore.TeardownJob {
	return fabriccore.RemovalJob(fabriccore.Snapshot{Remove: r.facts})
}

// reader returns the reader of a removal's fields.
// A failed field returns a *fieldReadError, whose inner error is the one the verb reports.
func (r *removeRun) reader() *snapshotReader {
	reader := newSnapshotReader(r.location.HubPath, nil)
	field := func(field fabriccore.Field, store fabriccore.Store, read func(snapshot *fabriccore.Snapshot) error) {
		reader.field(field, func(snapshot *fabriccore.Snapshot) error {
			if err := read(snapshot); err != nil {
				return &fieldReadError{Field: field, Store: store, Err: err}
			}
			return nil
		})
	}
	field(fabriccore.FieldPair, fabriccore.StoreCode, func(snapshot *fabriccore.Snapshot) error {
		err := r.readPair(reader)
		snapshot.Remove = r.facts
		return err
	})
	field(fabriccore.FieldPairOrigin, fabriccore.StoreRecords, func(snapshot *fabriccore.Snapshot) error {
		onOrigin, err := r.topology.originPairBranch(r.location, r.facts.Slug)
		if err == nil {
			r.facts.OriginRead, r.facts.OnOrigin = true, onOrigin
		}
		r.originErr = err
		snapshot.Remove = r.facts
		return err
	})
	field(fabriccore.FieldPairMerge, fabriccore.StoreCode, func(snapshot *fabriccore.Snapshot) error {
		err := r.readMerge(reader)
		snapshot.Remove = r.facts
		return err
	})
	field(fabriccore.FieldRemoveDirtiness, fabriccore.StoreRecords, func(snapshot *fabriccore.Snapshot) error {
		err := r.readDirtiness(reader)
		snapshot.Remove = r.facts
		return err
	})
	// The first read of the refs is the one under the lock; the reread follows the commit, unless it failed.
	field(fabriccore.FieldLocalRefs, fabriccore.StoreRecords, func(snapshot *fabriccore.Snapshot) error {
		n := len(snapshot.Outcomes)
		switch {
		case n == 0:
			snapshot.Remove = r.facts
			return r.readUnderLock(reader, &snapshot.Remove)
		case snapshot.Outcomes[n-1].Class == fabriccore.OutcomeDone:
			return r.readCommitted(reader, &snapshot.Remove)
		}
		return nil
	})
	field(fabriccore.FieldRemovedPair, fabriccore.StoreRecords, func(snapshot *fabriccore.Snapshot) error {
		facts := &snapshot.Remove
		facts.SiblingPathLeft = pathPresent(RecordsWorktreePath(r.location, r.facts.Slug))
		facts.SiblingBranchLeft = weftBranchExists(reader, r.location, r.job().WeftBranch)
		return nil
	})
	return reader
}

// readPair reads, through reader, the hub's prime name and what is left of the pair.
// The prime is refused on its name alone, so nothing else of it is read.
func (r *removeRun) readPair(reader *snapshotReader) error {
	l, slug := r.location, r.facts.Slug
	if primeName, err := PrimeName(l); err == nil {
		r.facts.PrimeName = primeName
	}
	r.facts.PairRead = true
	if slug == r.facts.PrimeName {
		return nil
	}
	var err error
	r.facts.Pair, err = r.topology.inspectPair(reader, l, slug)
	return err
}

// readMerge reads whether a merge is in progress in the pair, or elsewhere in the hub on the pair's branches.
// The pair's merge state is read through reader.
func (r *removeRun) readMerge(reader *snapshotReader) error {
	l, slug := r.location, r.facts.Slug
	r.facts.MergeRead = true
	var err error
	// A gone task worktree makes the probe read false on its own, so the task side needs no skip.
	r.facts.MergeBlocked, err = mergeBlocksMutation(reader, WorktreePath(l, slug), RecordsWorktreePath(l, slug))
	if err != nil || r.facts.MergeBlocked {
		return err
	}
	// This pair may be idle while another pair in the hub is mid-merge on its branches.
	// Removing it would delete the weft branch that merge resolves against.
	r.facts.MergeSourceInFlight, err = mergeSourceInFlight(l, r.facts.Pair.WarpBranch)
	return err
}

// readDirtiness reads the task worktree's dirtiness and the sibling's dirt outside the record pathspec.
// A dirty task worktree refuses by itself, so the sibling is then not read.
// Both worktrees are read through reader.
func (r *removeRun) readDirtiness(reader *snapshotReader) error {
	l, slug := r.location, r.facts.Slug
	r.facts.DirtinessRead = true
	if r.facts.Pair.TaskWorktree {
		dirty, _, err := worktreeDirty(scopeAll, reader.repo(WorktreePath(l, slug)), WorktreePath(l, slug))
		if err != nil {
			return fmt.Errorf("check warp worktree status: %w", err)
		}
		if dirty {
			r.facts.TaskDirty = true
			return nil
		}
	}

	names, err := PathspecNames(ConfigDirs(l))
	if err != nil {
		return fmt.Errorf("load the record pathspec: %w", err)
	}
	pairLoc, err := lymcwd.NamedWorktree(l.HubPath, slug)
	if err != nil {
		return fmt.Errorf("read the anchor of %q: %w", slug, err)
	}
	weftTarget := RecordsWorktreePath(l, slug)
	r.facts.SiblingDirtyPaths, err = siblingDirtOutsideRecords(reader.repo(weftTarget), weftTarget, pairLoc.AnchorRel, names)
	return err
}

// readUnderLock reads what the removal acts on while it holds the teardown lock.
// The pair's held records are read through reader.
func (r *removeRun) readUnderLock(reader *snapshotReader, facts *fabriccore.RemoveFacts) error {
	l, slug := r.location, facts.Slug
	// The record lives in the weft worktree the teardown deletes.
	// A missing or unreadable one leaves the parent empty, which asks the gate for the stricter reachability check alone.
	if origin, found, err := ReadOriginFor(l, slug); err == nil && found {
		facts.ParentBranch = origin.ParentBranch
	}
	// Carried on the teardown job, since the child runs after the removal's caller dropped what the hub records of the pair.
	hold, _, err := recordsPushCeiling(reader, l.HubPath, slug)
	if err != nil {
		return err
	}
	facts.RecordsHold = hold
	_, facts.RecordPaths, err = presentRecordPaths(l, slug)
	return err
}

// readCommitted reads the records tip once the pending records are committed, and the tip a held commit allows.
func (r *removeRun) readCommitted(reader *snapshotReader, facts *fabriccore.RemoveFacts) error {
	if err := r.readRecordsTip(reader, facts); err != nil {
		return err
	}
	if facts.LocalMode || facts.RecordsHold == "" || facts.RecordsTip == "" {
		return nil
	}
	root, err := RecordsRepoRoot(r.location)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrArchiveFailed, err)
	}
	if facts.HeldTip, err = reader.heldCeiling(root, facts.RecordsHold); err != nil {
		return fmt.Errorf("%w: %w", ErrArchiveFailed, err)
	}
	return nil
}

// readRecordsTip reads, through reader, the local records tip.
// Outside local mode it also reads whether the records store has an origin.
// A records store with no origin reads no tip, since nothing is archived.
func (r *removeRun) readRecordsTip(reader *snapshotReader, facts *fabriccore.RemoveFacts) error {
	weftBranch := r.job().WeftBranch
	if facts.LocalMode {
		if !facts.Pair.SiblingBranch {
			return nil
		}
		root, err := RecordsRepoRoot(r.location)
		if err != nil {
			return fmt.Errorf("resolve weft repo root: %w", err)
		}
		tip, err := reader.branchTip(root, weftBranch)
		if err == nil && tip == "" {
			err = fmt.Errorf("branch %q does not exist", weftBranch)
		}
		if err != nil {
			return fmt.Errorf("read the sibling branch tip: %w", err)
		}
		facts.RecordsTip = tip
		return nil
	}

	root, err := RecordsRepoRoot(r.location)
	if err != nil {
		return fmt.Errorf("%w: archive weft tip of %q: resolve weft repo: %w", ErrArchiveFailed, weftBranch, err)
	}
	if _, urlErr := reader.repo(root).RemoteURL(originRemoteName); urlErr != nil {
		facts.RecordsHasOrigin, facts.RecordsOriginError = false, urlErr.Error()
		return nil
	}
	facts.RecordsHasOrigin = true
	if facts.RecordsTip, err = reader.branchTip(root, weftBranch); err != nil {
		return fmt.Errorf("%w: %w", ErrArchiveFailed, err)
	}
	return nil
}

// dropPairRecords clears the removed pair's failed-push records and its held-records ref.
func dropPairRecords(l *lymcwd.Location, job fabriccore.TeardownJob) {
	for _, side := range []struct{ repo, branch string }{{fabriclayout.RepoCode, job.WarpBranch}, {fabriclayout.RepoRecords, job.WeftBranch}} {
		if err := ClearPushFailure(l.HubPath, side.repo, side.branch); err != nil {
			logger.Warn("fabricengine: failed-push record of a removed pair not cleared", "slug", job.Slug, "side", side.repo, "error", err)
		}
	}
	dropHeldRecordsRef(l, job.Slug)
}

// housekeepHook, nil in production, runs with the slug just before a Remove's store housekeeping.
var housekeepHook func(slug string)

// regenerateHubWorkspaceNow makes one attempt at the hub workspace lock and regenerates the file under it.
// It reports whether the lock was held: a held lock leaves the file stale for the next regenerating verb,
// and a warning names the repair.
// Any other failure is logged the same way and reports false.
func regenerateHubWorkspaceNow(rec *Mutations, l *lymcwd.Location) (skipped bool) {
	_, err := regenerateHubWorkspace(rec, l, 0)
	if err == nil {
		return false
	}
	logger.Warn(`fabricengine: hub workspace regeneration skipped; run "lym fabric reconcile" once the cause is fixed`, "verb", "remove", "error", err)
	return errors.Is(err, errHubWorkspaceLockHeld)
}

// inspectPair reads, through reader, what of slug's pair is on disk or in the local refs, without touching the network.
// The warp branch is read locally from the pair itself.
func (t *Topology) inspectPair(reader *snapshotReader, l *lymcwd.Location, slug string) (fabriccore.PairFacts, error) {
	var s fabriccore.PairFacts
	target := WorktreePath(l, slug)
	present := pathPresent(target)
	kind := fabriccore.ClassifyTaskPath(present, present && isRegisteredLinkedWorktree(l, target))
	s.TaskWorktree, s.StrayPath = kind == fabriccore.TaskPathWorktree, kind == fabriccore.TaskPathStray
	s.SiblingWorktree = pathPresent(RecordsWorktreePath(l, slug))

	warpBranch, err := t.PairTaskBranch(l, slug)
	if err != nil {
		return fabriccore.PairFacts{}, err
	}
	s.WarpBranch = warpBranch
	taskBranch, err := localBranchExists(reader, l.WorktreePath(), warpBranch)
	if err != nil {
		return fabriccore.PairFacts{}, err
	}
	s.TaskBranch = taskBranch
	s.SiblingBranch = weftBranchExists(reader, l, fabriclayout.RecordsBranchName(warpBranch))
	return s, nil
}

// removeRefusalError returns the error a removal's refusal is reported as.
// Callers match it with errors.Is and errors.As.
func removeRefusalError(refusal *fabriccore.RemoveRefusal) error {
	switch refusal.Kind {
	case fabriccore.RemoveRefusalNotFound:
		return fmt.Errorf("%w: %s", ErrPairNotFound, refusal.Text)
	case fabriccore.RemoveRefusalMerge:
		return &ErrMergeInProgress{}
	case fabriccore.RemoveRefusalSiblingDirty:
		return siblingDirtyRefusal{refusal.Text}
	}
	return errors.New(refusal.Text)
}

// pathPresent reports whether anything, a dangling link included, exists at path.
func pathPresent(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// RemoveRefusal reports the refusal a removal of slug raises before its first mutation, or nil when none applies.
// It covers slug validation, the prime refusal, a pair of which nothing remains (ErrPairNotFound), both merge-in-progress directions, task-side dirtiness without force, and sibling-side dirtiness outside the record pathspec without force.
// A gone task worktree skips only the checks that need it: task-side dirtiness and the task side of the merge probe.
// It mutates nothing, takes no lock and pushes nothing, and the removal calls it first, so the two cannot drift.
// Its name carries no fabric side, because callers outside the owner set call it.
func (t *Topology) RemoveRefusal(l *lymcwd.Location, slug string, force bool) error {
	_, err := t.refuseRemoval(l, slug, force, false, false)
	return err
}

// refuseRemoval reads what a removal of slug refuses on and returns the refusal.
// With none it returns the run holding the facts read, so a removal asks origin once.
func (t *Topology) refuseRemoval(l *lymcwd.Location, slug string, force, remote, localMode bool) (*removeRun, error) {
	if err := validateWorktreeSlug(slug, t.cfg.Dirs()); err != nil {
		return nil, err
	}
	run := &removeRun{topology: t, location: l, facts: fabriccore.RemoveFacts{
		Slug: slug, Force: force, Remote: remote, LocalMode: localMode,
		Worktree: l.WorktreePath(), TaskPath: WorktreePath(l, slug), OriginRemote: originRemoteName,
	}}
	if _, err := run.refusals(); err != nil {
		return nil, err
	}
	return run, nil
}

// refusals runs the refusal rule over what the run reads and returns the snapshot it ended on.
func (r *removeRun) refusals() (fabriccore.Snapshot, error) {
	var refusal *fabriccore.RemoveRefusal
	rule := func(snapshot fabriccore.Snapshot) fabriccore.Answer {
		var answer fabriccore.Answer
		if answer, refusal = fabriccore.RefuseRemoval(snapshot); refusal != nil {
			return fabriccore.Answer{Refusal: &fabriccore.Refusal{Reason: refusal.Text}}
		}
		return answer
	}
	snapshot, err := runRule(rule, rule(fabriccore.Snapshot{}), r.reader(), nil, nil, nil)
	switch {
	case refusal != nil && refusal.Kind == fabriccore.RemoveRefusalOriginUnread:
		// The read's own error keeps its chain, so a caller can still class it as a transport failure.
		return snapshot, r.originErr
	case refusal != nil:
		return snapshot, removeRefusalError(refusal)
	case err != nil:
		return snapshot, readError(err)
	}
	return snapshot, nil
}

// commitPendingRecords commits the sibling worktree's uncommitted changes inside the record pathspec.
// It stages the record pathspec entries present in the pair and pushes nothing.
// The message is DefaultCommitMessage, plus the Warp-SHA trailer described below.
// An absent sibling or an empty pathspec commits nothing; committed reports whether a commit landed.
// The trailer names the task worktree's HEAD while it is present.
// Otherwise it names the local task branch's tip, or else the last Warp-SHA trailer recorded on the sibling branch.
// With none of those the commit carries no trailer.
// With try set, a single attempt takes the weft write lock,
// and a held lock returns an error wrapping ErrPairBusy with nothing committed.
// Otherwise the commit waits for the lock.
// The pair's worktrees and branches are read through reader.
func commitPendingRecords(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, warpBranch string, try bool) (committed bool, err error) {
	weftTarget := RecordsWorktreePath(l, slug)
	anchorRel, present, err := presentRecordPaths(l, slug)
	// With nothing to commit the trailer's git lookups would be wasted,
	// and they fail outright where the sibling location is not a checkout.
	if err != nil || len(present) == 0 {
		return false, err
	}

	warpSHA, err := recordTrailerSHA(reader, l, slug, warpBranch, weftTarget)
	if err != nil {
		return false, err
	}
	msg := fabriclayout.DefaultCommitMessage
	if warpSHA != "" {
		msg = fabriccore.AppendWarpSHATrailer(msg, warpSHA)
	}
	weft := reader.repo(weftTarget)
	if try {
		committed, err = commitRecordsPathsTry(rec, weft, weftTarget, anchorRel, present, msg)
	} else {
		_, committed, err = commitRecordsPaths(rec, weft, weftTarget, anchorRel, present, msg, SyncOptions{})
	}
	if err != nil {
		return false, fmt.Errorf("commit the pair's pending records: %w", err)
	}
	return committed, nil
}

// presentRecordPaths returns the pair's anchor and the record pathspec entries present in its sibling worktree.
// An absent sibling has none.
// git add refuses a pathspec that matches nothing, and a configured optional directory may not exist in a pair.
func presentRecordPaths(l *lymcwd.Location, slug string) (anchorRel string, present []string, err error) {
	weftTarget := RecordsWorktreePath(l, slug)
	if _, statErr := os.Stat(weftTarget); os.IsNotExist(statErr) {
		return "", nil, nil
	}
	pairLoc, err := lymcwd.NamedWorktree(l.HubPath, slug)
	if err != nil {
		return "", nil, fmt.Errorf("read the anchor of %q: %w", slug, err)
	}
	names, err := PathspecNames(ConfigDirs(l))
	if err != nil {
		return "", nil, fmt.Errorf("load the record pathspec: %w", err)
	}
	existing := make(map[string]bool, len(names))
	for _, name := range names {
		_, err := os.Lstat(filepath.Join(weftTarget, pairLoc.AnchorRel, name))
		existing[name] = err == nil
	}
	return pairLoc.AnchorRel, fabriccore.RecordPathsPresent(names, existing), nil
}

// commitRecordsPathsTry commits relPaths in the weft worktree at weftPath under one try-acquire of the weft write lock.
// A held lock returns an error wrapping ErrPairBusy and commits nothing.
// weft is the handle on weftPath.
func commitRecordsPathsTry(rec *Mutations, weft *gitrepo.Repo, weftPath, anchorRel string, relPaths []string, msg string) (committed bool, err error) {
	lockDir, err := ensureWeftLockDirAt(weft, weftPath)
	if err != nil {
		return false, err
	}
	held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(lockDir, weftWriteLockFile))
	if err != nil {
		return false, fmt.Errorf("fabricengine: acquire weft write lock: %w", err)
	}
	if !acquired {
		return false, fmt.Errorf("the weft write lock of %s is held by another writer: %w", weftPath, ErrPairBusy)
	}
	defer func() { _ = held.Release() }()

	_, committed, err = commitRecordsPathsHeld(rec, weft, weftPath, anchorRel, relPaths, msg, SyncOptions{})
	return committed, err
}

// recordTrailerSHA picks the Warp-SHA a record commit names.
// It uses the task worktree's HEAD while that worktree is a present directory.
// Otherwise it uses the local task branch's tip.
// When that branch is absent, it uses the last Warp-SHA trailer on the sibling branch at weftTarget.
// It returns an empty SHA when none of the three exists.
// Each is read through reader.
func recordTrailerSHA(reader *snapshotReader, l *lymcwd.Location, slug, warpBranch, weftTarget string) (string, error) {
	if _, err := os.Stat(WorktreePath(l, slug)); err == nil && isRegisteredLinkedWorktree(l, WorktreePath(l, slug)) {
		sha, err := reader.repo(WorktreePath(l, slug)).CurrentSHA()
		if err != nil {
			return "", fmt.Errorf("read the task worktree's HEAD: %w", err)
		}
		return sha, nil
	}

	sha, err := reader.branchTip(l.WorktreePath(), warpBranch)
	if err != nil {
		return "", fmt.Errorf("read the task branch tip: %w", err)
	}
	if sha != "" {
		return sha, nil
	}

	messages, err := reader.repo(weftTarget).RecentMessages("HEAD", 200)
	if err != nil {
		return "", fmt.Errorf("read the sibling branch's log: %w", err)
	}
	for _, message := range messages {
		if sha, ok := fabriccore.TrailerValue(message, fabriclayout.WarpSHATrailerKey); ok {
			return sha, nil
		}
	}
	return "", nil
}

// localBranchExists reports, reading through reader, whether refs/heads/<branch> exists in the repo at repoDir.
// A missing branch is false with a nil error; a failed read is returned.
func localBranchExists(reader *snapshotReader, repoDir, branch string) (bool, error) {
	exists, err := reader.branchExists(repoDir, branch)
	if err != nil {
		return false, fmt.Errorf("look up branch %s: %w", branch, err)
	}
	return exists, nil
}

// siblingDirtOutsideRecords returns the weft worktree's uncommitted paths that refuse a removal.
// fabriccore scopes which paths refuse it.
// An absent weft worktree has no status to read, and so none:
// there is no uncommitted work to lose, and a half-present pair is what removal tears down.
// An unreadable one is an error, so a git that fails to run cannot make the weft side look clean.
// weft is the handle on weftTarget.
func siblingDirtOutsideRecords(weft *gitrepo.Repo, weftTarget, anchorRel string, recordNames []string) ([]string, error) {
	if _, statErr := os.Stat(weftTarget); os.IsNotExist(statErr) {
		return nil, nil
	}

	pathspec := fabriccore.SiblingDirtPathspec(anchorRel, recordNames)
	entries, err := weft.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll, Pathspec: pathspec})
	if err != nil {
		return nil, fmt.Errorf("check weft worktree status in %s: %w", weftTarget, err)
	}

	var paths []string
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	return paths, nil
}

// refusePrimeSlug returns an error when slug names the hub's prime (main) warp worktree.
// The prime is the warp repository itself, not a pair that can be torn down.
// Git refuses to remove a main working tree.
// Without this guard the removal reaches the directory-removal fallback and deletes the whole clone, gitdir included.
// A failure to resolve the prime name is not fatal here: the hub geometry is already broken,
// and the directory removal still refuses to delete anything git declined to remove.
func refusePrimeSlug(l *lymcwd.Location, slug string) error {
	primeName, err := PrimeName(l)
	if err != nil {
		return nil
	}
	_, refusal := fabriccore.RefuseRemoval(fabriccore.Snapshot{Remove: fabriccore.RemoveFacts{Slug: slug, PrimeName: primeName, PairRead: true}})
	if refusal == nil {
		return nil
	}
	return removeRefusalError(refusal)
}

// removeWarpWorktreeDir removes the warp worktree at target through a gated `git worktree remove`.
// It falls back to a second gated removal only when target is a registered linked worktree of this repo.
//
// The narrow fallback is the whole point of this helper.
// `git worktree remove` refuses a main working tree, a path that is not a worktree of this repo at all,
// and a worktree carrying state it will not discard.
// Treating each of those refusals as licence to delete would turn an ordinary typo into the loss of a whole git clone.
// A registered linked worktree is fabric's own pair member and nothing else.
// Deleting it after a git refusal is recoverable bookkeeping rather than data loss.
//
// The fallback is itself gated because it fires on any nonzero exit from `git worktree remove`,
// and `git worktree remove` without `--force` refuses on untracked files.
// An ungated fallback would therefore delete the untracked files git had just declined to discard.
//
// After git exits nonzero having deleted the registration, the leftover seam finishes a directory still on disk.
// A directory on disk after git's clean exit, refilled by a late writer once git deleted it, is finished the same way.
// The dirtiness probe reads target through reader.
func removeWarpWorktreeDir(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, target string, force bool, leftover leftoverSeam) error {
	req := pathRequest{
		what:      "remove warp worktree",
		container: l.HubPath,
		target:    target,
		slug:      nil,
		ownership: ownedRegisteredLinkedWorktree(l.WorktreePath()),
		dirtiness: dirtyScopeAll(reader.repo(target)),
		force:     force,
	}

	err := removeGitWorktree(rec, req, l.WorktreePath())
	if err == nil {
		return finishGitWorktreeRemoval(rec, l.WorktreePath(), l.HubPath, target, nil, leftover)
	}

	var refusal *destructiveRefusal
	if errors.As(err, &refusal) && !isRegisteredLinkedWorktree(l, target) {
		// The gate refused before git ran, so there is no git exit code or stderr to report.
		// The target is not a linked worktree of this repo, so report that rather than a gate-internal message.
		return fmt.Errorf(
			"refusing to remove worktree %s: %s; it is not a linked worktree of this repo, so fabric will not delete the directory itself",
			target, refusal.Reason)
	}

	var gitErr *gitexec.GitError
	if !errors.As(err, &gitErr) {
		// git never ran, or the gate refused before it could: destroy nothing.
		return fmt.Errorf("run git worktree remove for %s: %w", target, err)
	}

	if !isRegisteredLinkedWorktree(l, target) {
		if !pathPresent(target) {
			return fmt.Errorf(
				"git refused to remove worktree %s (git exit %d): %s; it is not a linked worktree of this repo, so fabric will not delete the directory itself",
				target, gitErr.ExitCode, strings.TrimSpace(gitErr.Stderr))
		}
		// git deleted the registration and failed on the directory: its run is the ownership proof.
		if leftoverErr := removeWorktreeLeftover(rec, l.HubPath, target, leftover); leftoverErr != nil {
			return fmt.Errorf(
				"git refused to remove worktree %s (git exit %d): %s; it is not a linked worktree of this repo and finishing its removal failed: %w",
				target, gitErr.ExitCode, strings.TrimSpace(gitErr.Stderr), leftoverErr)
		}
		return nil
	}

	// The fallback must carry force from the primary request.
	// Without force, git refused because of untracked files,
	// and the fallback must not delete what git just declined to discard.
	// With force, git ran with --force, so untracked files cannot have been the reason it refused.
	// Reusing the primary request carries force over.
	if removeErr := removePath(rec, req); removeErr != nil {
		// A *destructiveRefusal propagates unwrapped so errors.As still works at the caller; only an
		// operational failure gets the "fallback removal failed" wrapper.
		var refusal *destructiveRefusal
		if errors.As(removeErr, &refusal) {
			return removeErr
		}
		return fmt.Errorf("fallback removal failed: %w", removeErr)
	}
	// Best-effort: a failed prune leaves a stale registration that the next reconcile or prune re-reports,
	// and it must not turn a completed removal into an error.
	_ = pruneWorktreeRegistrations(l.WorktreePath())
	return nil
}

// isRegisteredLinkedWorktree reports whether target is registered in this repo's worktree list as a linked worktree.
// A failure to enumerate answers false, the conservative direction:
// an unenumerable repo is where a blind directory removal is least defensible.
func isRegisteredLinkedWorktree(l *lymcwd.Location, target string) bool {
	return isRegisteredLinkedWorktreeIn(l.WorktreePath(), target)
}

// PairWorktreeStands reports whether the task worktree of slug stands on disk as a linked worktree of l's repository.
// A directory at its path that git does not register, such as one a removal left holding build output, reports false.
// An absent path, and a registration whose directory is gone, also report false.
// A path that is present while the repository's worktrees cannot be listed reports true;
// the answer guards refusals, and an unlistable repository must keep refusing.
func PairWorktreeStands(l *lymcwd.Location, slug string) bool {
	target := WorktreePath(l, slug)
	present := pathPresent(target)
	registered := false
	if present {
		entries, err := List(l.WorktreePath())
		registered = err != nil || fabriccore.WorktreeListsLinked(entries, target)
	}
	return fabriccore.ClassifyTaskPath(present, registered) == fabriccore.TaskPathWorktree
}

// isRegisteredLinkedWorktreeIn reports whether target is one of the registered linked worktrees of the repo at repoDir.
//
// The warp and weft repos of a pair both need the same answer.
// A hub directory whose name merely ends in the weft suffix is not fabric's to delete;
// git refusing to remove it as a worktree does not change that.
// A failure to enumerate answers false, the conservative direction.
func isRegisteredLinkedWorktreeIn(repoDir, target string) bool {
	entries, err := List(repoDir)
	if err != nil {
		return false
	}
	return fabriccore.WorktreeListsLinked(entries, target)
}
