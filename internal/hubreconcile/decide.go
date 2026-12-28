// decide.go holds the walk's decisions that do no I/O.
// They decide whether a walk leaves the build stamp stale and what a failed worktree commit leaves behind.

package hubreconcile

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/fabricengine"
)

// walkOutcome gathers the steps of one walk that were skipped.
// Any of them leaves the build stamp stale, so the next load of a reconciled config walks again.
type walkOutcome struct {
	// hubWideSkipped reports that the board could not be brought up to date, so nothing hub-wide was written.
	hubWideSkipped bool
	// carrySkipped reports that the board entries' run_settings were not carried.
	carrySkipped bool
	// worktreeSkipped reports that a worktree was mid-merge.
	worktreeSkipped bool
}

// stampStale reports whether a step was skipped, so the walk writes no build stamp.
func (o walkOutcome) stampStale() bool {
	return o.hubWideSkipped || o.carrySkipped || o.worktreeSkipped
}

// carriesRunSettings reports whether the walk carries the board entries' run_settings.
// It does only after a hub-wide write that was not skipped.
// The carry thus never runs over a board left behind its upstream.
func (o walkOutcome) carriesRunSettings() bool {
	return !o.hubWideSkipped
}

// runsMachineCarries reports whether the once-per-machine carries into the worktrees' local files run.
// They run only on a walk that skipped nothing, since each writes its marker once done and is never run again.
func (o walkOutcome) runsMachineCarries() bool {
	return !o.stampStale()
}

// commitFailure is what a worktree's failed config commit leaves behind.
type commitFailure int

const (
	// keepCommitted keeps the written files: the commit landed before a later step failed,
	// so a restore would dirty the tree against that commit. The walk fails.
	keepCommitted commitFailure = iota
	// restoreAndSkip restores the walk's own writes because a merge began before the commit.
	// The worktree is skipped, so the stamp stays stale and a later walk writes the files again.
	restoreAndSkip
	// restoreAndFail restores the walk's own writes and fails the walk.
	restoreAndFail
)

// classifyCommitFailure decides what the failed commit err of a worktree's config leaves behind.
// committed reports whether the commit landed before the failure.
func classifyCommitFailure(committed bool, err error) commitFailure {
	if committed {
		return keepCommitted
	}
	var mergeInProgress *fabricengine.ErrMergeInProgress
	var foreignMergeState *fabricengine.ErrForeignMergeState
	if errors.As(err, &mergeInProgress) || errors.As(err, &foreignMergeState) {
		return restoreAndSkip
	}
	return restoreAndFail
}
