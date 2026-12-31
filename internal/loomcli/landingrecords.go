// landingrecords.go builds the landing seams that write a run's measurements of its landed work.
// It also commits the change description of the landing directory.

package loomcli

import (
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// settleBaselines returns the seam that folds what l's gate measured on the landed tree into the hub's cost baselines.
// Each baseline it sets or lowers names the landing commit.
// With a commit whose tree does not read, it only drops what the gate measured and ends the landed rises.
func settleBaselines(l *lymcwd.Location) func(commit string, landed []string) error {
	return func(commit string, landed []string) error {
		landing := gateslot.Landing{Commit: commit}
		tree, err := fabricengine.CommitTreeAt(l.WorktreePath(), commit)
		if err != nil {
			logger.Warn("loom: could not read the landed tree, so the landing sets no cost baseline", "commit", commit, "cause", err)
		}
		landing.Tree = tree
		return gateslot.SettleMeasurement(gateslot.BaselinesPath(hubgeom.GateDir(l)), l.WorktreeName, landing, landed, time.Now())
	}
}

// recordLandedSize returns the seam that writes the size of the landed diff into l's usage directory.
// The landed record rides the run's last status commit.
func recordLandedSize(l *lymcwd.Location) func(from, to string) error {
	return func(from, to string) error {
		f, err := fabricengine.Open(l)
		if err != nil {
			return err
		}
		size, err := f.DiffSize(from, to)
		if err != nil {
			return err
		}
		return shedrun.WriteLandedSize(shedrun.UsageDir(l), shedrun.LandedSizeRecord{LinesAdded: size.LinesAdded, LinesDeleted: size.LinesDeleted, FilesChanged: size.FilesChanged})
	}
}

// commitDescription commits the landing directory of location's worktree through the fabric.
// It uses the change-description subject, and a repeat commit over an unchanged directory is a no-op.
func commitDescription(location *lymcwd.Location) error {
	_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, []string{loomengine.LandingDirRel()}, loomcore.RunCommitSubject(loomcore.RunCommitDescription, seedSlug(location.WorktreeName)), fabricengine.EnvSyncOptions())
	return err
}
