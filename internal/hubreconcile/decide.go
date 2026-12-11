// decide.go holds the walk's decisions that do no I/O.
// They take what the walk read from disk and git and say what it does next.
// They decide whether a walk leaves the build stamp stale and what a failed worktree commit leaves behind.
// They also find the letters the hub's account letter list lacks and plan the fold of the prime's config files.

package hubreconcile

import (
	"errors"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
)

// walkOutcome gathers the steps of one walk that were skipped or held back.
// Any of them leaves the build stamp stale, so the next verb that loads a reconciled config walks again.
type walkOutcome struct {
	// hubWideSkipped reports that the board could not be brought up to date, so nothing hub-wide was written.
	hubWideSkipped bool
	// foldDeferred reports that a prime config file waits to be folded into the board's:
	// uncommitted changes, a parse failure or an account number that waits for its letter held it back,
	// or the commit of its removal failed.
	foldDeferred bool
	// carrySkipped reports that the board entries' run_settings were not carried,
	// or that an entry's account number waits for its letter in the hub's list.
	carrySkipped bool
	// worktreeSkipped reports that a worktree was mid-merge,
	// or that its beam.yaml keeps an account number until the hub's committed list holds its letter.
	worktreeSkipped bool
}

// stampStale reports whether a step was skipped or held back, so the walk writes no build stamp.
func (o walkOutcome) stampStale() bool {
	return o.hubWideSkipped || o.foldDeferred || o.carrySkipped || o.worktreeSkipped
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

// missingAccountLetters returns each letter of renamed that the hub's account letter list lacks, in order.
// renamed are the letters the walk's renames of an older build's account numbers write.
func missingAccountLetters(list dobbyengine.AccountLetterList, renamed []string) []string {
	var missing []string
	for _, letter := range renamed {
		if !list.Holds(letter) {
			missing = append(missing, letter)
		}
	}
	return missing
}

// primeConfigFile is what the walk read of one module's config file in the prime's anchor.
type primeConfigFile struct {
	// module is the module's name.
	module string
	// rel is the file's path relative to the prime's records checkout.
	rel string
	// present reports that the file is on disk.
	present bool
	// uncommitted reports that git holds a change of the file not committed: an edit, an untracked file or a removal.
	uncommitted bool
}

// primeFoldPlan is what the walk does with the prime's config files.
type primeFoldPlan struct {
	// fold are the files laid over the board's and removed.
	fold []primeConfigFile
	// commitOnly are the files an earlier walk removed and left uncommitted, whose removal this walk commits.
	commitOnly []string
	// held are the files kept as they are because they hold an uncommitted change.
	held []string
}

// planPrimeFold plans the fold of the prime's config files into the board's.
// A prime mid-merge folds and commits nothing, and its worktree step leaves the build stamp stale.
// A present file with an uncommitted change is held, so the removal commit never takes in an edit of the operator's.
// An absent file with an uncommitted change is a removal left uncommitted.
func planPrimeFold(midMerge bool, files []primeConfigFile) primeFoldPlan {
	var plan primeFoldPlan
	if midMerge {
		return plan
	}
	for _, file := range files {
		switch {
		case file.present && file.uncommitted:
			plan.held = append(plan.held, file.rel)
		case file.present:
			plan.fold = append(plan.fold, file)
		case file.uncommitted:
			plan.commitOnly = append(plan.commitOnly, file.rel)
		}
	}
	return plan
}
