// resolve.go declares how a run-id becomes a run identity and a directory segment:
// SelfRunID is an alias for the worktree's own slug,
// and only this file interprets it, per the Shed Run-Directory Invariant.

package shedrun

import (
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// ResolveRunID returns the run's identity, which is also the directory segment a run's paths join:
// SelfRunID maps to l.WorktreeName unconditionally, and any other run-id passes through unchanged.
// It validates nothing: the result still has to pass ValidateRunID.
func ResolveRunID(l *lymcwd.Location, runID string) string {
	if runID == SelfRunID {
		return l.WorktreeName
	}
	return runID
}

// runSegment returns the directory segment a run's paths join under l, which is the run's identity.
func runSegment(l *lymcwd.Location, runID string) string {
	return ResolveRunID(l, runID)
}
