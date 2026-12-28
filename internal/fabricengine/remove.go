// remove.go implements Remove and RemoveLocal, which tear down a warp and weft worktree pair and its artifacts.

package fabricengine

import (
	"cmp"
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

// ErrPairSiblingDirty is the sentinel a no-force refusal wraps when the pair's other worktree is dirty
// or holds other work the removal would lose.
// Uncommitted changes inside the record pathspec never raise it.
// The message names neither side of the pair.
var ErrPairSiblingDirty = errors.New("the pair's sibling worktree has uncommitted changes")

// siblingDirtyRefusal is a refusal over work in the sibling worktree.
// Its text is msg, and it unwraps to ErrPairSiblingDirty.
type siblingDirtyRefusal struct{ msg string }

// Error implements error.
func (e siblingDirtyRefusal) Error() string { return e.msg }

// Unwrap returns ErrPairSiblingDirty.
func (e siblingDirtyRefusal) Unwrap() error { return ErrPairSiblingDirty }

// ErrPairNotFound is the sentinel an error wraps when no trace of the pair remains.
// No worktree stands on either side, and no branch exists locally or on origin.
// The message names neither side of the pair.
var ErrPairNotFound = errors.New("pair not found")

// ErrStrayPathKept is the sentinel an error wraps when a non-worktree directory stays at a pair's task worktree path.
// The pair itself is gone, or never made; the directory blocks the slug's next pair until it is deleted.
var ErrStrayPathKept = errors.New("a directory that is no worktree stays at the pair's task worktree path")

// Remove removes a paired warp and weft worktree with all of its artifacts.
// Without force both worktrees must be clean, and with force their uncommitted changes are discarded.
// Clean also means that no commit is held by a detached HEAD alone, and that no submodule holds unpushed work.
// A task worktree git itself refuses to remove is kept without force, and a locked one is refused before any change.
// The sibling's dirtiness inside the record pathspec is no refusal: it is committed first, so the archive covers it.
// Before its first teardown mutation, Remove tags the pair's local weft tip as archive/<slug>/<tip>.
// The tag is reported in ArchiveTag.
// Force does not skip the tag; a weft repo with no origin proceeds untagged, with ArchiveSkippedReason set.
// A pair made under an earlier branch prefix is found too;
// with no worktree or local branch left, origin names its branches.
// A refusal to delete the local warp branch fills CodeBranchKeptReason without failing Remove,
// and force never answers it.
// A pair a checkout left on another branch also loses the slug's own branches:
// its own records tip is archived, and its own local branches and, with remote, their copies on origin are deleted.
// The branch it stood on is deleted locally alone, so a colleague's branch it checked out stays on origin.
// With no pair name left locally, a branch ending in "/" and the slug can count as the pair's own.
// It does so only while origin holds no task or records branch under one of the slug's own names.
// The remote steps run last, in a detached child that holds the pair's teardown lock, and Remove reports RemoteHandedOff.
// A branch that origin moved after its tip was observed is kept.
// A failed remote step is logged and mailed to the hub's orch with its way forward.
// In a test binary the remote steps run in process, and an archive failure is returned as the error.
// A pair whose task worktree is already gone is finished rather than refused.
// The steps are then reported in Steps and Finished is set.
// A records worktree directory that an earlier removal left on disk after git dropped its registration is finished too:
// it is deleted with no dirtiness read and no records commit.
// A path at the task worktree's location that is not a registered linked worktree is reported in StrayPath.
// It is never deleted.
// A late writer may refill the task worktree's path after the removal,
// so a directory there is removed once more after the sibling's teardown.
// Before the first mutation, Remove waits at most the topology's teardown wait for a push of the pair to let go.
// After a successful teardown, Remove disables auto gc in both hub stores and compacts each, best-effort.
// A daily compaction drops expired local archive tags origin holds and repacks.
// Between those, it runs `git gc --auto` while no other pair is live.
// rerun is the command that retries the removal, named by a held teardown lock's refusal and the pending-teardown record;
// it must also finish the teardown once nothing of the pair remains.
// An empty rerun names `lym fabric remove <slug>`.
func (t *Topology) Remove(l *lymcwd.Location, slug string, force, remote bool, rerun string) (res fabriclayout.RemoveResult, err error) {
	return t.removePair(l, slug, force, remote, false, false, rerun)
}

// RemoveDiscardingTaskBranch removes the slug's paired warp and weft worktrees, with their origin steps.
// With force, uncommitted changes in them are discarded, and rerun is the command that retries the removal.
// The remote steps run in a detached child that holds the pair's teardown lock.
// After them it discards the slug's task branch, whether or not its work landed, but only when no remote step failed.
// The discard archives the branch and deletes it, locally and on origin.
// Before the discard, only a tip the recorded parent branch contains is deleted, and that tip gets no archive tag.
// The caller waits on neither, and a failed discard is mailed with the remote steps' notice.
func (t *Topology) RemoveDiscardingTaskBranch(l *lymcwd.Location, slug string, force bool, rerun string) (fabriclayout.RemoveResult, error) {
	return t.removePair(l, slug, force, true, false, true, rerun)
}

// RemoveLocal removes a paired warp and weft worktree without any origin step and without waiting on another writer.
// With force, uncommitted changes in the worktrees are discarded; force answers dirtiness only.
// The sibling's pending records are committed, and the weft tip gets a local set-aside/<slug>/<sha> tag.
// That tag stands in place of the pushed archive tag and is reported in SetAsideTag.
// It skips the store housekeeping.
// It regenerates the hub workspace file without waiting for its lock, and reports WorkspaceSkipped when the lock is held.
// The branch deletions keep their gates.
func (t *Topology) RemoveLocal(l *lymcwd.Location, slug string, force bool) (res fabriclayout.RemoveResult, err error) {
	return t.removePair(l, slug, force, false, true, false, "")
}

// removePair removes a worktree pair. In localMode it skips every origin step and every wait on another writer.
// With discardTask its remote job also discards the slug's task branch.
func (t *Topology) removePair(l *lymcwd.Location, slug string, force, remote, localMode, discardTask bool, rerun string) (res fabriclayout.RemoveResult, err error) {
	rec := NewMutations(l.HubPath)
	defer func() { res.Mutations = rec.Snapshot() }()

	// The probe RemoveRefusal makes the same read, so the two cannot drift.
	run, err := t.refuseRemoval(l, slug, force, remote, localMode)
	if err != nil {
		return fabriclayout.RemoveResult{}, err
	}
	run.facts.Rerun, run.facts.DiscardTask = rerun, discardTask
	// The task worktree's removal reads the pair's anchor, so an unreadable one is refused before any mutation.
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
	// The hand-over seam takes the hold, so every exit before it releases the lock here.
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
	own := handOver.RemoteThen
	if own.WeftRemoteDeleted {
		res.Steps = append(res.Steps, fabriclayout.RemoveStepOwnSiblingBranchOnOrigin)
	}
	if own.TaskDeleted {
		res.Steps = append(res.Steps, fabriclayout.RemoveStepOwnTaskBranchOnOrigin)
	}
	if handOver.RemoteErr != nil {
		return res, handOver.RemoteErr
	}
	return res, strayErr
}

// readError returns the error inside the *fieldReadError that err holds, or err itself when it holds none.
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

// job returns the teardown job that the facts read so far describe.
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
	field(fabriccore.FieldPairOwnOrigin, fabriccore.StoreCode, func(snapshot *fabriccore.Snapshot) error {
		own, err := r.topology.originOwnBranch(r.location, r.facts.Slug)
		if err == nil {
			r.facts.OwnOriginRead, r.facts.OwnOnOrigin = true, own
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
		if facts.DiscardTask {
			own := r.job()
			if own.Then != nil {
				own = *own.Then
			}
			facts.TaskTipInParent = parentContains(reader.repo(r.location.WorktreePath()), facts.ParentBranch, "refs/heads/"+own.WarpBranch)
		}
		return nil
	})
	return reader
}

// readPair reads the hub's prime name and what is left of the pair.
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

// readMerge reads whether a merge blocks the removal and whether another pair is mid-merge on this pair's branches.
func (r *removeRun) readMerge(reader *snapshotReader) error {
	l, slug := r.location, r.facts.Slug
	r.facts.MergeRead = true
	var err error
	// A gone task worktree makes the probe read false on its own, so the task side needs no skip.
	r.facts.MergeBlocked, err = mergeBlocksMutation(reader, WorktreePath(l, slug), RecordsWorktreePath(l, slug))
	if err != nil || r.facts.MergeBlocked {
		return err
	}
	// Another pair mid-merge on this pair's branches would lose the weft branch its merge resolves against.
	r.facts.MergeSourceInFlight, err = mergeSourceInFlight(l, r.facts.Pair.WarpBranch)
	return err
}

// readDirtiness reads the task worktree's dirtiness and the sibling's dirt outside the record pathspec.
// It also reads the work of either that no status shows, and whether the task worktree is locked.
// A task worktree with uncommitted or unsaved work refuses by itself, so the sibling is then not read.
// A sibling directory git no longer registers has no dirt git can read, so it is not read either.
func (r *removeRun) readDirtiness(reader *snapshotReader) error {
	l, slug := r.location, r.facts.Slug
	r.facts.DirtinessRead = true
	if r.facts.Pair.TaskWorktree {
		gitDir, err := reader.repo(WorktreePath(l, slug)).GitDir()
		if err != nil {
			return fmt.Errorf("check whether the warp worktree is locked: %w", err)
		}
		r.facts.TaskLocked = pathPresent(filepath.Join(gitDir, "locked"))

		dirty, _, err := worktreeDirty(scopeAll, reader.repo(WorktreePath(l, slug)), WorktreePath(l, slug))
		if err != nil {
			return fmt.Errorf("check warp worktree status: %w", err)
		}
		if dirty {
			r.facts.TaskDirty = true
			return nil
		}
		work, err := unsavedWork(reader.repo(WorktreePath(l, slug)), WorktreePath(l, slug))
		if err != nil {
			return fmt.Errorf("check warp worktree for unsaved work: %w", err)
		}
		if work != "" {
			r.facts.UnsavedWork = "in the warp worktree, " + work
			return nil
		}
	} else if !r.facts.Pair.StrayPath {
		work, locked, err := goneWorktreeWork(reader.repo(l.WorktreePath()), l.WorktreePath(), WorktreePath(l, slug))
		if err != nil {
			return fmt.Errorf("check the gone warp worktree for unsaved work: %w", err)
		}
		r.facts.TaskLocked = locked
		if work != "" {
			r.facts.UnsavedWork = "in the warp worktree, " + work
			return nil
		}
	}
	if weftDirDeregistered(l, slug) {
		return nil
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
	if err != nil || len(r.facts.SiblingDirtyPaths) > 0 {
		return err
	}
	work, err := siblingUnsavedWork(reader, l, weftTarget)
	if err != nil {
		return fmt.Errorf("check weft worktree for unsaved work: %w", err)
	}
	if work != "" {
		r.facts.SiblingUnsavedWork = "in the weft worktree, " + work
	}
	return nil
}

// siblingUnsavedWork returns the work that a removal of the records worktree at weftTarget would lose unseen.
// The worktree's directory may be gone.
func siblingUnsavedWork(reader *snapshotReader, l *lymcwd.Location, weftTarget string) (string, error) {
	if pathPresent(weftTarget) {
		return unsavedWork(reader.repo(weftTarget), weftTarget)
	}
	root, err := RecordsRepoRoot(l)
	if err != nil {
		return "", err
	}
	work, _, err := goneWorktreeWork(reader.repo(root), root, weftTarget)
	return work, err
}

// mayBeBeamMergeTask reports whether slug, whose origin record is origin, may name a merge task forked from a beam.
// A slug of a merge task may, unless its parent's record is read and marks no beam.
// A missing or unreadable record of the parent therefore leaves the answer true.
func mayBeBeamMergeTask(l *lymcwd.Location, slug string, origin fabriclayout.Origin) bool {
	if !fabriclayout.IsMergeTaskSlug(slug) || origin.ParentWorktree == "" {
		return false
	}
	parent, found, err := ReadOriginFor(l, origin.ParentWorktree)
	return err != nil || !found || parent.Beam
}

// readUnderLock reads what the removal acts on while it holds the teardown lock.
func (r *removeRun) readUnderLock(reader *snapshotReader, facts *fabriccore.RemoveFacts) error {
	l, slug := r.location, facts.Slug
	// The origin record lives in the weft worktree the teardown deletes, so it is read before any teardown.
	// A missing or unreadable one leaves the parent empty, which asks the gate for the stricter reachability check alone.
	if origin, found, err := ReadOriginFor(l, slug); err == nil && found {
		facts.ParentBranch = origin.ParentBranch
		facts.LandsByAncestry = mayBeBeamMergeTask(l, slug, origin)
	}
	// Carried on the teardown job, since the child runs after the hub dropped what it records of the pair.
	hold, _, err := recordsPushCeiling(reader, l.HubPath, slug)
	if err != nil {
		return err
	}
	facts.RecordsHold = hold
	_, facts.RecordPaths, err = presentRecordPaths(l, slug)
	return err
}

// readCommitted reads into facts the records tips as they stand after the commit of the pair's pending records,
// and outside local mode the held tip.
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

// readRecordsTip reads the local records tip, and outside local mode whether the records store has an origin.
// A records store with no origin reads no tip, since nothing is archived.
func (r *removeRun) readRecordsTip(reader *snapshotReader, facts *fabriccore.RemoveFacts) error {
	weftBranch := r.job().WeftBranch
	if facts.LocalMode {
		if !facts.Pair.SiblingBranch && !facts.Pair.OwnSiblingBranch {
			return nil
		}
		root, err := RecordsRepoRoot(r.location)
		if err != nil {
			return fmt.Errorf("resolve weft repo root: %w", err)
		}
		if err := readOwnRecordsTip(reader, root, facts); err != nil {
			return err
		}
		if !facts.Pair.SiblingBranch {
			return nil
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
	if err := readOwnRecordsTip(reader, root, facts); err != nil {
		return fmt.Errorf("%w: %w", ErrArchiveFailed, err)
	}
	return nil
}

// readOwnRecordsTip reads into facts the tip of the slug's own local records branch.
// It reads nothing unless the pair stood on another's branch.
// root is the records repository's root.
func readOwnRecordsTip(reader *snapshotReader, root string, facts *fabriccore.RemoveFacts) error {
	if !facts.Pair.OwnSiblingBranch {
		return nil
	}
	tip, err := reader.branchTip(root, fabriclayout.RecordsBranchName(facts.Pair.OwnBranch))
	if err != nil {
		return fmt.Errorf("read the tip of the slug's own records branch: %w", err)
	}
	facts.OwnRecordsTip = tip
	return nil
}

// dropPairRecords drops the failed-push records of the branches in job and in the jobs chained after it,
// and the slug's held records ref.
// A failed-push record that cannot be cleared is only logged.
func dropPairRecords(l *lymcwd.Location, job fabriccore.TeardownJob) {
	for part := &job; part != nil; part = part.Then {
		for _, side := range []struct{ repo, branch string }{{fabriclayout.RepoCode, part.WarpBranch}, {fabriclayout.RepoRecords, part.WeftBranch}} {
			if err := ClearPushFailure(l.HubPath, side.repo, side.branch); err != nil {
				logger.Warn("fabricengine: failed-push record of a removed pair not cleared", "slug", job.Slug, "side", side.repo, "error", err)
			}
		}
	}
	dropHeldRecordsRef(l, job.Slug)
}

// housekeepHook, nil in production, runs with the slug just before a Remove's store housekeeping.
var housekeepHook func(slug string)

// regenerateHubWorkspaceNow makes one attempt at the hub workspace lock and regenerates the file under it.
// It reports whether the lock was held, which leaves the file stale for the next regenerating verb.
// Any other failure is logged and reports false.
func regenerateHubWorkspaceNow(rec *Mutations, l *lymcwd.Location) (skipped bool) {
	_, err := regenerateHubWorkspace(rec, l, 0)
	if err == nil {
		return false
	}
	logger.Warn(`fabricengine: hub workspace regeneration skipped; run "lym fabric reconcile" once the cause is fixed`, "verb", "remove", "error", err)
	return errors.Is(err, errHubWorkspaceLockHeld)
}

// inspectPair reads what of slug's pair is on disk or in the local refs, without touching the network.
// The branch the pair stands on is the slug's own when it is one of the slug's pair names.
// With no pair name left locally, a branch naming the slug under another prefix is its own too.
// It is marked as own by suffix alone.
// A colleague's branch of that name reads the same until origin is asked for the slug's own names.
// A pair on any other branch has the slug's own branch read too:
// the first of its names with a local code or records branch, else the name under the current prefix.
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
	names := pairBranchNames(t.cfg, slug)
	if slices.Contains(names, warpBranch) {
		return s, nil
	}
	own, err := firstLocalPairName(reader, l, names)
	if err != nil {
		return fabriccore.PairFacts{}, err
	}
	// A colleague's branch may end in "/" and the slug too, so the suffix counts only with no pair name left.
	if own == "" && strings.HasSuffix(warpBranch, "/"+slug) {
		s.OwnBySuffix = true
		return s, nil
	}
	s.OwnBranch = cmp.Or(own, names[0])
	if s.OwnTaskBranch, err = localBranchExists(reader, l.WorktreePath(), s.OwnBranch); err != nil {
		return fabriccore.PairFacts{}, err
	}
	s.OwnSiblingBranch = weftBranchExists(reader, l, fabriclayout.RecordsBranchName(s.OwnBranch))
	return s, nil
}

// removeRefusalError returns the error a removal's refusal is reported as, matchable with errors.Is and errors.As.
func removeRefusalError(refusal *fabriccore.RemoveRefusal) error {
	switch refusal.Kind {
	case fabriccore.RemoveRefusalNotFound:
		return fmt.Errorf("%w: %s", ErrPairNotFound, refusal.Text)
	case fabriccore.RemoveRefusalMerge:
		return &ErrMergeInProgress{}
	case fabriccore.RemoveRefusalSiblingDirty, fabriccore.RemoveRefusalSiblingUnsavedWork:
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
// force and remote are those of the removal asked about.
// A gone task worktree skips only the checks that need it.
// It mutates nothing, takes no lock and pushes nothing.
func (t *Topology) RemoveRefusal(l *lymcwd.Location, slug string, force, remote bool) error {
	_, err := t.refuseRemoval(l, slug, force, remote, false)
	return err
}

// refuseRemoval returns the refusal of a removal of slug.
// With none it returns the run holding the facts read.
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

// refusals reads what a removal's refusal rests on.
// It returns the snapshot read, with the refusal as the error when one applies.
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

// commitPendingRecords commits the sibling worktree's uncommitted changes inside the record pathspec and pushes nothing.
// An absent sibling or an empty pathspec commits nothing; committed reports whether a commit landed.
// The message is DefaultCommitMessage plus a Warp-SHA trailer, which is left out when none can be found.
// With try set the commit does not wait for the weft write lock; otherwise it does.
func commitPendingRecords(rec *Mutations, reader *snapshotReader, l *lymcwd.Location, slug, warpBranch string, try bool) (committed bool, err error) {
	weftTarget := RecordsWorktreePath(l, slug)
	anchorRel, present, err := presentRecordPaths(l, slug)
	// The trailer's git lookups fail outright where the sibling location is not a checkout.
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
// git add refuses a pathspec that matches nothing, and a configured optional directory may not exist in a pair.
// A sibling directory git no longer registers is no checkout to commit in, so it has none.
func presentRecordPaths(l *lymcwd.Location, slug string) (anchorRel string, present []string, err error) {
	weftTarget := RecordsWorktreePath(l, slug)
	if _, statErr := os.Stat(weftTarget); os.IsNotExist(statErr) || weftDirDeregistered(l, slug) {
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

// recordTrailerSHA picks the Warp-SHA a record commit names, the first of these that exists:
// the task worktree's HEAD while that worktree is a present directory;
// the local task branch's tip;
// the last Warp-SHA trailer on the sibling branch at weftTarget.
// It returns an empty SHA when none of the three exists.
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

// localBranchExists reports whether refs/heads/<branch> exists in the repo at repoDir.
// A missing branch is false with a nil error.
func localBranchExists(reader *snapshotReader, repoDir, branch string) (bool, error) {
	exists, err := reader.branchExists(repoDir, branch)
	if err != nil {
		return false, fmt.Errorf("look up branch %s: %w", branch, err)
	}
	return exists, nil
}

// siblingDirtOutsideRecords returns the weft worktree's uncommitted paths that refuse a removal.
// An absent weft worktree has none, since there is no uncommitted work to lose.
func siblingDirtOutsideRecords(weft *gitrepo.Repo, weftTarget, anchorRel string, recordNames []string) ([]string, error) {
	if _, statErr := os.Stat(weftTarget); os.IsNotExist(statErr) {
		return nil, nil
	}

	pathspec := fabriccore.SiblingDirtPathspec(anchorRel, recordNames)
	entries, err := weft.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll, Pathspec: pathspec})
	if err != nil {
		// A git that fails to run must not make the weft side look clean.
		return nil, fmt.Errorf("check weft worktree status in %s: %w", weftTarget, err)
	}

	var paths []string
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	return paths, nil
}

// refusePrimeSlug returns an error when slug names the hub's prime warp worktree.
// Without this guard the removal reaches the directory-removal fallback and deletes the whole clone, gitdir included.
// A failure to resolve the prime name is not fatal here, since the directory removal has its own gate.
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
// When that command fails, a second gated removal applies only with force, to a registered linked worktree of this repo.
// Do not widen it: `git worktree remove` also refuses a main working tree, a path that is no worktree of this repo,
// and a worktree carrying state it will not discard,
// and deleting after those would turn a typo into the loss of a whole clone.
// Without force a worktree git refuses to remove stays on disk.
// A directory still on disk after git deleted the registration, or after git's clean exit, is finished too.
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
		// The gate refused before git ran, so report the missing registration rather than a gate-internal message.
		return fmt.Errorf(
			"refusing to remove worktree %s: %s; it is not a linked worktree of this repo, so fabric will not delete the directory itself",
			target, refusal.Reason)
	}

	var gitErr *gitexec.GitError
	if !errors.As(err, &gitErr) {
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

	if !force {
		return fmt.Errorf(
			"git refused to remove worktree %s (git exit %d): %s; the pair's links in it were already removed; clear what git names and run the removal again, or use --force to delete the directory anyway",
			target, gitErr.ExitCode, strings.TrimSpace(gitErr.Stderr))
	}
	if removeErr := removePath(rec, req); removeErr != nil {
		// A *destructiveRefusal propagates unwrapped so errors.As still works at the caller.
		var refusal *destructiveRefusal
		if errors.As(removeErr, &refusal) {
			return removeErr
		}
		return fmt.Errorf("fallback removal failed: %w", removeErr)
	}
	// A failed prune leaves a stale registration that the next reconcile re-reports, and must not fail a completed removal.
	_ = pruneWorktreeRegistrations(l.WorktreePath())
	return nil
}

// isRegisteredLinkedWorktree reports whether target is registered in this repo's worktree list as a linked worktree.
// A failure to enumerate answers false, the conservative direction.
func isRegisteredLinkedWorktree(l *lymcwd.Location, target string) bool {
	return isRegisteredLinkedWorktreeIn(l.WorktreePath(), target)
}

// PairWorktreeStands reports whether the task worktree of slug stands on disk as a linked worktree of l's repository.
// An unregistered directory at its path, an absent path, and a registration whose directory is gone report false.
// A present path while the repository's worktrees cannot be listed reports true, the conservative direction.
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
// A hub directory whose name merely ends in the weft suffix is not fabric's to delete.
// A failure to enumerate answers false, the conservative direction.
func isRegisteredLinkedWorktreeIn(repoDir, target string) bool {
	entries, err := List(repoDir)
	if err != nil {
		return false
	}
	return fabriccore.WorktreeListsLinked(entries, target)
}
