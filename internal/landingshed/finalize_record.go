// finalize_record.go records a landing Finalize made: the cost baselines it settles, the landing commit and its size.

package landingshed

import (
	"cmp"

	"github.com/Knatte18/loomyard/internal/logger"
)

// landedBatch is the batch a run's landing was part of.
// Its zero value is a run that landed alone.
type landedBatch struct {
	// tip is the batch's last landing commit, whose tree the gate judged.
	tip string
	// slugs are the runs that landed in it.
	slugs []string
}

// recordLanding records commit, the landing commit on the parent, with whether the landed diff is empty,
// and records the landed diff's size.
// base is the commit the landed diff is read from, empty when none is known.
// It also settles the cost baselines of the run and of batch, with the batch's tip, or commit for a run alone.
// A non-nil headErr is the failed read of commit:
// then no landing or size is recorded, and the baselines are settled with "" for the commit.
// A failure is only logged and leaves the verdict unchanged.
func (fz *Finalize) recordLanding(commit, base string, headErr error, batch landedBatch) {
	if fz.deps.SettleBaselines != nil {
		settled := cmp.Or(batch.tip, commit)
		if headErr != nil {
			settled = ""
		}
		if err := fz.deps.SettleBaselines(settled, batch.slugs); err != nil {
			logger.Warn("landingshed: settle the test packages' cost baselines failed", "producer", finalizeName, "cause", err)
		}
	}
	if fz.deps.RecordLanding == nil && fz.deps.RecordLandedSize == nil {
		return
	}
	if headErr != nil {
		logger.Warn("landingshed: read the landing commit failed", "producer", finalizeName, "cause", headErr)
		return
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
