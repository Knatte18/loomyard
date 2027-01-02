// finalize_mergedbeam.go lands a beam whose work its parent's upstream already holds, with no merge and no gate.
// A beam whose pull request the operator merged on GitHub is one.

package landingshed

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// landMergedBeam finishes the landing of a beam whose work the parent's upstream already holds.
// It brings the local parent level with its upstream and records the landing, both under the parent lock.
// When front is set, it waits for that lock at the front of the queue.
// It makes no merge, runs no gate and drops a spent pull request from the beam's landing record at Done.
// It returns nil, with nothing landed, for a run that is no beam's and for a beam whose work is not there yet.
// It also returns nil for a beam whose head moved meanwhile.
// So it does for a merged pull request whose merge the local parent lacks once it is level with its upstream.
// A beam that another run's batch landed before the lock was taken gives nil too.
func (fz *Finalize) landMergedBeam(ctx context.Context, front bool) *ending {
	if fz.deps.PullRequest.BeamRecord == nil {
		return nil
	}
	head, err := fz.deps.TaskHead()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err))
	}
	landed, recorded, mergeCommit, end := fz.beamOnUpstream(ctx, head)
	if end != nil || !landed {
		return end
	}

	lockReason, err := fz.landedAwareGuard().ensure(ctx, finalizeName, front)
	if errors.Is(err, parentlock.ErrNotNeeded) {
		return nil
	}
	if end := lockEnding(ctx, finalizeName, lockReason, err); end != nil {
		return end
	}
	fz.lockHeld = fz.guard.lock.Store != nil
	fz.landingMergedPullRequest = recorded
	defer func() {
		fz.lockHeld, fz.landingMergedPullRequest = false, false
		fz.guard.release(finalizeName)
	}()
	if err := fz.runQueueUpkeep(); err != nil {
		return fail(ctx, finalizeName, err)
	}
	if end := fz.syncForMergedBeam(ctx); end != nil {
		return end
	}
	// The owner checks can fast-forward the task branch onto commits the parent lacks.
	now, err := fz.deps.TaskHead()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err))
	}
	if now != head {
		return nil
	}
	if recorded {
		received, err := fz.parentReceivedMerge(mergeCommit)
		if err != nil {
			return halt(ctx, finalizeName, ownerHoldsReadReason(err))
		}
		if !received {
			return nil
		}
	}
	end = fz.landHeld(ctx, fz.configChangeNotice())
	if recorded && end.err == nil && end.outcome == shedengine.Done {
		fz.dropBeamRecord()
	}
	return end
}

// beamOnUpstream reports whether the parent's upstream already holds every commit of the beam at head.
// recorded reports that the beam's landing record names a pull request, whose state on GitHub then decides alone:
// it must be merged into the parent branch, and mergeCommit is then the commit that merge left there.
// With none recorded, an upstream tip whose tree equals the beam's holds the work.
// A failed read of the disk or of the parent's tips answers false.
// A non-nil ending is a failed GitHub call or a failed read of the commits a merged pull request lacks.
func (fz *Finalize) beamOnUpstream(ctx context.Context, head string) (landed, recorded bool, mergeCommit string, end *ending) {
	pr := fz.deps.PullRequest
	beam, recorded, err := pr.BeamRecord()
	if err != nil {
		return false, false, "", nil
	}
	if !recorded {
		return fz.upstreamEqualsBeam(head), false, "", nil
	}
	origin, err := pr.Origin()
	if err != nil || OriginMissing(origin) != "" {
		return false, true, "", nil
	}
	_, status, action, err := pullRequestStatus(ctx, pr, origin.URL, beam.Number)
	if err != nil {
		return false, true, "", fz.githubFailure(ctx, action, err)
	}
	if status.State != pullrequest.StateMerged || status.Base != fz.deps.ParentBranch {
		return false, true, "", nil
	}
	landed, err = fz.mergedHoldsTask(status.HeadSHA, head)
	if err != nil {
		return false, true, "", fail(ctx, finalizeName, err)
	}
	return landed, true, status.MergeCommit, nil
}

// parentReceivedMerge reports whether the local parent branch holds the work a merge on GitHub put into mergeCommit.
// A parent holding the task's work by its content does, and so does one that has mergeCommit as an ancestor.
// A failed ancestry read is only logged, and reads as false.
func (fz *Finalize) parentReceivedMerge(mergeCommit string) (bool, error) {
	held, err := fz.parentHoldsWork()
	if err != nil || held {
		return held, err
	}
	contains, err := fz.deps.IsAncestor(mergeCommit, "refs/heads/"+fz.deps.ParentBranch)
	if err != nil {
		logger.Warn("landingshed: read whether the parent has the pull request's merge failed, so the beam is merged as usual", "producer", finalizeName, "cause", err)
		return false, nil
	}
	return contains, nil
}

// upstreamEqualsBeam reports whether the parent's fetched upstream tip and head, the beam's, hold the same tree.
// It is false for a beam with no commit beyond its parent.
// It is false too for a local parent holding commits its upstream lacks.
func (fz *Finalize) upstreamEqualsBeam(head string) bool {
	if fz.deps.ChangedPaths == nil || fz.deps.PushSkipped || fz.deps.PullRequest.TaskHasCommits == nil {
		return false
	}
	hasCommits, err := fz.deps.PullRequest.TaskHasCommits()
	if err != nil || !hasCommits {
		return false
	}
	tips, err := fz.deps.ReadParentTips(true)
	if err != nil || (tips.Relation != fabriclayout.ParentBehind && tips.Relation != fabriclayout.ParentEqual) {
		return false
	}
	changed, err := fz.deps.ChangedPaths(tips.Upstream, head)
	if err != nil {
		logger.Warn("landingshed: compare the parent's upstream with the beam failed, so the beam is merged as usual", "producer", finalizeName, "cause", err)
		return false
	}
	return len(changed) == 0
}

// mergedHoldsTask reports whether a pull request merged at mergedHead holds every commit of the task at head.
func (fz *Finalize) mergedHoldsTask(mergedHead, head string) (bool, error) {
	if mergedHead == head {
		return true, nil
	}
	missing, err := fz.deps.PullRequest.CommitsMissing(mergedHead, head)
	if err != nil {
		return false, fmt.Errorf("landingshed: %s: list the task commits the merged pull request lacks: %w", finalizeName, err)
	}
	return len(missing) == 0, nil
}

// syncForMergedBeam runs the checks a landing makes before it touches the parent.
// It then brings the local parent level with its upstream.
// The caller holds the parent lock.
// It returns nil when the landing may go on.
func (fz *Finalize) syncForMergedBeam(ctx context.Context) *ending {
	if end := fz.parentPushBlocks(ctx); end != nil {
		return end
	}
	held, err := fz.parentHoldsWork()
	if err != nil {
		return halt(ctx, finalizeName, ownerHoldsReadReason(err))
	}
	if end := fz.ownerChecks(ctx, held); end != nil {
		return end
	}
	if end := fz.landCheck(ctx, held); end != nil {
		return end
	}
	parent, err := fz.parentOpener()
	if err != nil {
		return stuck(ctx, finalizeName, fmt.Sprintf("no live pair for parent branch %q: %v; way forward: re-create the parent pair, then run \"lym loom resume\"", fz.deps.ParentBranch, err), "error", err)
	}
	reason, err := fz.syncParent(parent, held)
	return gateEnding(ctx, finalizeName, reason, err)
}
