// finalize_record.go records a landing Finalize made: the cost baselines it settles, the landing commit and its size.

package landingshed

import (
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
)

// recordLanding hands commit, the landing commit on the parent, to `Deps.RecordLanding`.
// base is the commit the landed diff is read from, empty when none is known.
// With the commit goes whether the landed diff is empty.
// It then hands the landed diff's size to `Deps.RecordLandedSize`.
// A non-nil headErr is the failed read of that commit.
// It is logged and records nothing; a failed record is logged too, and neither changes the verdict.
// Before any of that it hands commit and members, the other tasks that landed with the run, to `Deps.SettleBaselines`.
// It hands "" for the commit when its read failed.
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
// It reports false when base is empty or the path read fails, which is logged too.
func (fz *Finalize) landedDiffEmpty(base, landing string) bool {
	facts := landingcore.PassFacts{Last: landingcore.StepRecordLanding, LandedBaseKnown: base != "", PathsWired: fz.deps.ChangedPaths != nil}
	if landingcore.NextPassStep(facts) != landingcore.StepReadLandedPaths {
		return false
	}
	paths, err := fz.deps.ChangedPaths(base, landing)
	switch landingcore.NextPassStep(landingcore.PassFacts{Last: landingcore.StepReadLandedPaths, PathsFailed: err != nil, PathsEmpty: len(paths) == 0}) {
	case landingcore.StepWarnPathsFailed:
		logger.Warn("landingshed: read the landed diff's paths failed, so the landing is recorded as not empty", "producer", finalizeName, "cause", err)
	case landingcore.StepLandedEmpty:
		logger.Warn("landingshed: the landing changed no code path on the parent branch", "producer", finalizeName, "landing", landing)
		return true
	}
	return false
}
