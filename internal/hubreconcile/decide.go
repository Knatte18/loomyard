// decide.go holds the walk's decisions that do no I/O.
// They take what the walk read from disk and git and say what it does next.
// They decide whether a walk leaves the build stamp stale and what a failed worktree commit leaves behind.
// They also find the letters the hub's account letter list lacks and plan how the prime takes the hub's beam settings.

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
	// beamDeferred reports that the hub's beam settings wait for the prime: uncommitted changes held the move back,
	// or the board's file keeps a setting until the prime's upstream branch holds it.
	beamDeferred bool
	// carrySkipped reports that the board entries' run_settings were not carried,
	// or that an entry's account number waits for its letter in the hub's list.
	carrySkipped bool
	// worktreeSkipped reports that a worktree was mid-merge,
	// or that its beam.yaml keeps an account number until the hub's committed list holds its letter.
	worktreeSkipped bool
}

// stampStale reports whether a step was skipped or held back, so the walk writes no build stamp.
func (o walkOutcome) stampStale() bool {
	return o.hubWideSkipped || o.beamDeferred || o.carrySkipped || o.worktreeSkipped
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

// primeTakesBeamMove decides whether the prime can take the hub's beam settings now.
// A prime mid-merge takes none, and its worktree step leaves the build stamp stale.
// A prime beam.yaml with uncommitted changes takes none either.
// The move commit thus never takes in an edit of the operator's.
// deferred then reports that the walk leaves the stamp stale for it.
func primeTakesBeamMove(midMerge, uncommitted bool) (takes, deferred bool) {
	switch {
	case midMerge:
		return false, false
	case uncommitted:
		return false, true
	}
	return true, false
}

// beamMovePlan is what the walk does with the hub's beam settings once it knows which ones the prime's upstream holds.
type beamMovePlan struct {
	// dropsFromBoard reports that a setting leaves the board's beam.yaml.
	dropsFromBoard bool
	// waiting lists the keys the board's beam.yaml keeps until the prime's upstream branch holds them.
	waiting []string
	// reported are the settings whose line the walk's reconcile notice carries.
	reported []dobbyengine.HubDefaultSetting
}

// planBeamMove plans the move of settings, the per-task beam settings the board's beam.yaml holds.
// A setting the prime already sets that still waits is not reported, since every walk until it leaves finds it again.
// While any setting waits, a refused value is not reported either,
// and its line goes out on the walk where nothing waits.
func planBeamMove(settings []dobbyengine.HubDefaultSetting) beamMovePlan {
	var plan beamMovePlan
	for _, setting := range settings {
		if setting.Leaves() {
			plan.dropsFromBoard = true
		}
		if setting.Waits() {
			plan.waiting = append(plan.waiting, setting.Key)
		}
	}
	for _, setting := range settings {
		if setting.Reported() && (len(plan.waiting) == 0 || !setting.Refused) {
			plan.reported = append(plan.reported, setting)
		}
	}
	return plan
}
