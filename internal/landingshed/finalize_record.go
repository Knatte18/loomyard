// finalize_record.go finishes a landing once the parent holds the run's work, whichever way it got there.
// It records the cost baselines the landing settles, the landing commit and its size, and hands the push on.

package landingshed

import (
	"cmp"
	"context"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// landedBatch is the batch a run's landing was part of, a run that landed alone being a batch of its own.
type landedBatch struct {
	// tip is the parent commit that holds the batch, whose tree the gate judged.
	tip string
	// slugs are the runs that landed in it, none for a run that landed alone.
	slugs []string
}

// landedWork is a run's work on the parent branch, whose landing is still to be recorded.
type landedWork struct {
	// made is the commit known to have landed the run, empty when the landing record or a search is to name it.
	made string
	// head is the parent commit handed on for the push.
	head string
	// judged is the parent commit the diff of made starts at, empty when none is known.
	judged string
	// onGitHub marks a run whose pull request this process merged, so the landed diff starts at judged whatever landed it.
	onGitHub bool
	batch    landedBatch
}

// finishLanding settles the landing commit of work, records the landing and hands its push on.
// notice is queued at Done.
// It returns how the call ends.
func (fz *Finalize) finishLanding(ctx context.Context, work landedWork, notice string) *ending {
	settled, noneReason, err := fz.settleLanding(work.made)
	if err != nil {
		what := "keep the landing commit"
		if len(work.batch.slugs) > 0 {
			what = "keep the run's own chain commit as the landing commit"
		}
		return fz.keptRecordFailure(ctx, what, err)
	}
	commit, base := work.commitAndBase(settled, noneReason)
	fz.recordLanding(commit, base, work.batch)
	return fz.pushParent(ctx, work.head, notice)
}

// commitAndBase returns the commit to record as the run's landing and the commit the landed diff starts at.
// settled is the settled landing commit, and noneReason says why a search found none.
// Both results are empty when the landing commit is unknown, and base alone when only the start of the diff is.
func (w landedWork) commitAndBase(settled, noneReason string) (commit, base string) {
	switch {
	case settled != "" && (w.made != "" || w.onGitHub):
		return settled, w.judged
	case settled != "":
		return settled, settled + "^1"
	// A run with no net change changed nothing on the parent, which the record says of the parent's head.
	// Without a gated parent commit that head may be another run's, so only that reason names it.
	case noneReason == fabricengine.LandingNoNetChange, w.judged != "" && noneReason != fabricengine.LandingNotFound:
		return w.head, cmp.Or(w.judged, w.head)
	}
	return "", ""
}

// recordLanding records commit, the commit that landed the run on the parent, with whether the landed diff is empty,
// and records the landed diff's size.
// An empty commit records that the landing commit is unknown.
// base is the commit the landed diff is read from, empty when none is known.
// It also settles the cost baselines of the run and of batch, with the batch's tip.
// A failure is only logged and leaves the verdict unchanged.
func (fz *Finalize) recordLanding(commit, base string, batch landedBatch) {
	if fz.deps.SettleBaselines != nil {
		if err := fz.deps.SettleBaselines(batch.tip, batch.slugs); err != nil {
			logger.Warn("landingshed: settle the test packages' cost baselines failed", "producer", finalizeName, "cause", err)
		}
	}
	if fz.deps.RecordLanding != nil {
		if err := fz.deps.RecordLanding(commit, fz.landedDiffEmpty(base, commit)); err != nil {
			logger.Warn("landingshed: record the landing commit failed", "producer", finalizeName, "cause", err)
		}
	}
	fz.recordLandedSize(base, commit)
}

// landedDiffEmpty reports whether the landing changed no code path against base.
// Such a landing put none of the run's work on the parent branch, which is logged at Warn.
// It reports false when base is empty or a read fails, which is logged too.
// The landing of a beam's merge task is not empty once it made a commit: its work is the history that commit brings.
func (fz *Finalize) landedDiffEmpty(base, landing string) bool {
	if base == "" || fz.deps.ChangedPaths == nil {
		return false
	}
	paths, err := fz.deps.ChangedPaths(base, landing)
	if err != nil {
		logger.Warn("landingshed: read the landed diff's paths failed, so the landing is recorded as not empty", "producer", finalizeName, "cause", err)
		return false
	}
	if len(paths) > 0 {
		return false
	}
	mergeIn, err := fz.landsMergeIn()
	if err != nil {
		logger.Warn("landingshed: read the pull request mode failed, so the landing is recorded as not empty", "producer", finalizeName, "cause", err)
		return false
	}
	if mergeIn && landing != base {
		return false
	}
	logger.Warn("landingshed: the landing changed no code path on the parent branch", "producer", finalizeName, "landing", landing)
	return true
}
