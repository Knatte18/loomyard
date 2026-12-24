// finalize_record.go records a landing Finalize made: the cost baselines it settles, the landing commit and its size.

package landingshed

import "github.com/Knatte18/loomyard/internal/logger"

// recordLanding records commit, the landing commit on the parent, with whether the landed diff is empty,
// and records the landed diff's size.
// base is the commit the landed diff is read from, empty when none is known.
// It also settles the cost baselines with commit and members, the other tasks that landed with the run.
// A non-nil headErr is the failed read of commit:
// then no landing or size is recorded, and the baselines are settled with "" for the commit.
// A failure is only logged and leaves the verdict unchanged.
func (fz *Finalize) recordLanding(commit, base string, headErr error, members ...string) {
	if fz.deps.SettleBaselines != nil {
		settled := commit
		if headErr != nil {
			settled = ""
		}
		if err := fz.deps.SettleBaselines(settled, members); err != nil {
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
