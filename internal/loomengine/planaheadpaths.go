// planaheadpaths.go declares the paths of a run's plan-ahead files under loom's durable directory.
// They are the plan-ahead record and its lock, the snapshot directory and the check's verdict file.
// The snapshot directory holds one subdirectory per dependency.

package loomengine

import (
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// The names of the plan-ahead files within loom's durable directory.
const (
	planAheadRecordFileName = "plan-ahead.json"
	planAheadLockSuffix     = ".lock"
	aheadSnapshotsDirName   = "ahead"
	aheadVerdictFileName    = "ahead-verdict.yaml"
)

// PlanAheadRecordRel returns the worktree-anchor-relative path of the plan-ahead record.
func PlanAheadRecordRel() string {
	return filepath.Join(LoomDurableDirRel(), planAheadRecordFileName)
}

// PlanAheadRecordPath returns the path of the plan-ahead record in the worktree at l.
// The record says whether the run plans ahead of its unlanded dependencies.
func PlanAheadRecordPath(l *lymcwd.Location) string {
	return PlanAheadRecordAt(l.AnchorPath())
}

// PlanAheadRecordAt returns the path of the plan-ahead record in the worktree whose anchor is anchorPath.
func PlanAheadRecordAt(anchorPath string) string {
	return filepath.Join(anchorPath, PlanAheadRecordRel())
}

// PlanAheadRecordLockPath returns the path of the lock that guards the plan-ahead record of the worktree at l.
// The lock sits in the never-tracked lock directory, mirroring the record's path.
func PlanAheadRecordLockPath(l *lymcwd.Location) string {
	return PlanAheadRecordLockAt(l.AnchorPath())
}

// PlanAheadRecordLockAt returns the plan-ahead record's lock path in the worktree whose anchor is anchorPath.
func PlanAheadRecordLockAt(anchorPath string) string {
	return lock.TrackedFileLockPath(PlanAheadRecordAt(anchorPath), planAheadLockSuffix)
}

// AheadSnapshotsRel returns the worktree-anchor-relative path of the directory holding the dependencies' snapshots.
func AheadSnapshotsRel() string {
	return filepath.Join(LoomDurableDirRel(), aheadSnapshotsDirName)
}

// AheadSnapshotsDir returns the directory holding one snapshot directory per dependency, in the worktree at l.
func AheadSnapshotsDir(l *lymcwd.Location) string {
	return AheadSnapshotsAt(l.AnchorPath())
}

// AheadSnapshotsAt returns the directory of the per-dependency snapshots in the worktree whose anchor is anchorPath.
func AheadSnapshotsAt(anchorPath string) string {
	return filepath.Join(anchorPath, AheadSnapshotsRel())
}

// AheadSnapshotDir returns the snapshot directory of the dependency slug within snapshotsDir.
func AheadSnapshotDir(snapshotsDir, slug string) string {
	return filepath.Join(snapshotsDir, slug)
}

// AheadSnapshotRecord returns the path of the dependency's decision record within its snapshot directory.
// It carries the record's own file name.
func AheadSnapshotRecord(snapshotDir string) string {
	return filepath.Join(snapshotDir, filepath.Base(DiscussionDecisionRecordRel()))
}

// AheadSnapshotPlanDir returns the path of the dependency's plan directory within its snapshot directory.
// It carries the plan directory's own name, so it parses as a run's plan does.
func AheadSnapshotPlanDir(snapshotDir string) string {
	return filepath.Join(snapshotDir, filepath.Base(planparser.PlanDirRel()))
}

// AheadVerdictRel returns the worktree-anchor-relative path of the verdict file the plan-ahead check session writes.
func AheadVerdictRel() string {
	return filepath.Join(agentdirs.AheadCheck(LoomDurableDirRel()), aheadVerdictFileName)
}

// AheadVerdictPath returns the path of the plan-ahead check's verdict file in the worktree at l.
func AheadVerdictPath(l *lymcwd.Location) string {
	return filepath.Join(l.AnchorPath(), AheadVerdictRel())
}
