// finalize_moved.go sends a run whose landing gate failed back to merge a parent branch that has moved since.
// A failure the parent has already fixed then costs one more gate and no fixer.

package landingshed

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// movedMergesBeforeFixer is how often in a row a failing gate merges a moved parent again before a fixer works on it.
// It keeps a parent that moves during every gate from holding a real failure back from its fixer.
const movedMergesBeforeFixer = 2

// fixFailure takes a failed landing gate to the merge fixer on the attempts rec has left.
// When the parent has moved since the merge that was gated, the run merges it and gates again first.
// failed is the gate's result when its failed tests have not run on the parent yet, and zero when they have.
// firstRun is what the gate's first run failed when failed is a later run's result, and is zero otherwise.
// A failure the parent has too halts the row, with no fixer turn.
// So does one whose run on the parent got no verdict.
// It returns nil when the pass ends for a moved parent, or when the fixer's change was let through.
// It returns nil too, with nothing changed, when a batch took the run in meanwhile.
func (fz *Finalize) fixFailure(ctx context.Context, rec FixerAttempts, failed verifytree.Result, firstRun gateFailures) *ending {
	if fz.takesMovedParent() {
		return fz.endPassForParent(ctx)
	}
	if end := fz.gatedParentFailure(ctx, failed, firstRun); end != nil {
		return end
	}
	return fz.runFixer(ctx, rec)
}

// takesMovedParent reports whether a failing gate is answered by merging the parent again rather than by a fixer turn.
// It is while the parent has moved and few enough such merges have been made in a row,
// and each true answer counts as one.
func (fz *Finalize) takesMovedParent() bool {
	if fz.movedMerges >= movedMergesBeforeFixer || !fz.parentMoved() {
		return false
	}
	fz.movedMerges++
	return true
}

// carryFixerChange ends the pass for a merge of the moved parent with the fixer's change not yet judged.
// The record drops the pending review findings and keeps the change's range,
// so a later judging measures it without the parent's commits.
// It returns nil when the pass ends, and the landing's ending otherwise.
func (fz *Finalize) carryFixerChange(ctx context.Context, rec FixerAttempts) *ending {
	head, err := fz.deps.TaskHead()
	if err != nil {
		return fail(ctx, finalizeName, fmt.Errorf("landingshed: %s: read the task head: %w", finalizeName, err))
	}
	rec.FixReview = ""
	rec.carryUpTo(head)
	if err := WriteFixerAttempts(FixerAttemptsPath(fz.deps.RecordsDir, finalizeName), rec); err != nil {
		return fail(ctx, finalizeName, err)
	}
	return fz.endPassForParent(ctx)
}

// endPassForParent ends the pass so the run starts over from the lock-free merge, freeing the parent lock if it holds it.
// The run's queue entry is first kept out of every batch until the run joins again, since the merge moves its head.
// It returns nil when the pass ends, and the landing's ending otherwise.
// A run a batch took in meanwhile is left as it is and its merge is not counted, which returns nil too.
// The caller must have counted the merge.
func (fz *Finalize) endPassForParent(ctx context.Context) *ending {
	if fz.leavesFailureToBatch() {
		fz.movedMerges--
		return nil
	}
	if end := fz.keepOutUntilRejoin(ctx); end != nil {
		return end
	}
	if end := fz.freeLeaderLock(ctx); end != nil {
		return end
	}
	fz.lockFreed = true
	return nil
}

// parentMoved reports whether the parent's tip is another than the one the latest merge brought into the gated tree.
// It fetches first, unless pushes are skipped.
// A failed read is logged and answers false.
func (fz *Finalize) parentMoved() bool {
	record, found, err := ReadMergeRecord(fz.deps.MergeRecordPath)
	if err != nil {
		logger.Warn("landingshed: could not read the merge record, so the fixer works on the tree as it stands", "producer", finalizeName, "cause", err)
		return false
	}
	if !found || record.MergedTip == "" {
		return false
	}
	tips, err := fz.deps.ReadParentTips(!fz.deps.PushSkipped)
	if err != nil {
		logger.Warn("landingshed: could not read the parent's tips, so the fixer works on the tree as it stands", "producer", finalizeName, "cause", err)
		return false
	}
	// The local tip of a parent ahead of its upstream holds the upstream tip too.
	if tips.Relation == fabriclayout.ParentAhead && tips.Local == record.MergedTip {
		return false
	}
	tip, err := fz.parentTipToMerge(tips)
	if err != nil {
		logger.Warn("landingshed: could not read the parent's tip, so the fixer works on the tree as it stands", "producer", finalizeName, "cause", err)
		return false
	}
	if tip == record.MergedTip {
		return false
	}
	logger.Info("landingshed: the landing gate failed and the parent has moved since the merge it judged, so the run merges the parent and gates again before any fixer turn",
		"producer", finalizeName, "branch", fz.deps.ParentBranch, "merged", record.MergedTip, "tip", tip, "earlier", fz.movedMerges)
	return true
}

// parentTipToMerge returns the one of the parent's tips a lock-free merge would bring in now.
// That is the upstream tip.
// With pushes skipped or no upstream it is the local tip.
// So it is for a parent ahead by owed landings alone, when the landing needs no GitHub.
func (fz *Finalize) parentTipToMerge(tips fabriclayout.ParentTips) (string, error) {
	if fz.deps.PushSkipped || tips.Relation == fabriclayout.ParentNoUpstream {
		return tips.Local, nil
	}
	if tips.Relation != fabriclayout.ParentAhead || fz.deps.ParentAheadByOwed == nil {
		return tips.Upstream, nil
	}
	needsGitHub, err := fz.needsGitHubOnDisk()
	if err != nil {
		return "", err
	}
	owed, err := fz.deps.ParentAheadByOwed()
	if err != nil {
		return "", fmt.Errorf("landingshed: %s: read whether parent branch %q is ahead by owed landings alone: %w", finalizeName, fz.deps.ParentBranch, err)
	}
	if owed && !needsGitHub {
		return tips.Local, nil
	}
	return tips.Upstream, nil
}
