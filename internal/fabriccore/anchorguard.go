// anchorguard.go holds the rules of who may move a worktree's anchor and of what a failed move leaves to do.

package fabriccore

import (
	"fmt"
	"path/filepath"
)

// AnchorCheckStep is one check or read on the way to moving a worktree's anchor.
type AnchorCheckStep int

// The checks of an anchor move, in the order they are made.
const (
	// AnchorCheckStart is the state before any check, with the move record and the board's owner read.
	AnchorCheckStart AnchorCheckStep = iota
	// AnchorCheckForeignOwner reads the anchor at the fetched upstream tip of a worktree another machine owns.
	AnchorCheckForeignOwner
	// AnchorCheckAdoptSubject reads what an adopt of a pair takes.
	AnchorCheckAdoptSubject
	// AnchorCheckReed checks that reed holds nothing of the worktree.
	AnchorCheckReed
	// AnchorCheckDriverLock reads whether the run driver lock is held.
	AnchorCheckDriverLock
	// AnchorCheckBatten checks that no batten run of the worktree is live.
	AnchorCheckBatten
	// AnchorCheckRunStatus reads the run status the worktree has checked out.
	AnchorCheckRunStatus
	// AnchorCheckUpstreamRunStatus reads the run status at the fetched upstream tip.
	AnchorCheckUpstreamRunStatus
	// AnchorCheckPrimeRun reads the prime's batten status of the pair.
	AnchorCheckPrimeRun
	// AnchorCheckPassed says every check of this rule passed.
	AnchorCheckPassed
)

// AnchorOwnerFacts is what has been read about a requested anchor move.
// A field is read only once Last has reached the step that reads it.
type AnchorOwnerFacts struct {
	// Last is the latest step made.
	Last AnchorCheckStep
	// Slug names the worktree, and Prime says it is the hub's prime.
	Slug  string
	Prime bool
	// Target is the requested anchor, and Anchor the one checked out.
	Target, Anchor string
	// Owner is the machine other than this one that owns the worktree, empty when none does.
	Owner string
	// Standing says a move record of the worktree stands.
	Standing bool
	// Upstream is the anchor at the fetched upstream tip, and HasUpstream says there is one.
	Upstream    string
	HasUpstream bool
	// AdoptSubject is what an adopt of the pair takes.
	AdoptSubject string
	// DriverLocked says the run driver lock is held.
	DriverLocked bool
	// RunUnfinished says the run status read names an unfinished run.
	RunUnfinished bool
	// PrimeRunUnfinished says the prime's batten status names an unfinished run.
	PrimeRunUnfinished bool
}

// AnchorOwnerRefusal answers the check due after f.Last, or the refusal that stops the move.
// The refusal is empty while the move may go on, and names its way forward when it is not.
func AnchorOwnerRefusal(f AnchorOwnerFacts) (AnchorCheckStep, string) {
	again := fmt.Sprintf("`lym fabric anchor %s --set %s`", f.Slug, f.Target)
	switch f.Last {
	case AnchorCheckStart:
		if f.Owner != "" && !f.Standing {
			return AnchorCheckForeignOwner, ""
		}
		return AnchorCheckReed, ""
	case AnchorCheckForeignOwner:
		if f.HasUpstream && filepath.Clean(f.Upstream) == filepath.Clean(f.Target) {
			return AnchorCheckReed, ""
		}
		if f.Prime {
			return f.Last, foreignOwnerRefusal(f, "`lym adopt root` here, which records this machine as the owner, and whose refusal over a prime weft stopped by an anchor change names the `--set` to its upstream tip's marker")
		}
		return AnchorCheckAdoptSubject, ""
	case AnchorCheckAdoptSubject:
		return f.Last, foreignOwnerRefusal(f, fmt.Sprintf("`lym adopt %s` here, which records this machine as the owner and resets a weft stopped by an anchor change to origin's tip", f.AdoptSubject))
	case AnchorCheckReed:
		return AnchorCheckDriverLock, ""
	case AnchorCheckDriverLock:
		if f.DriverLocked {
			return f.Last, fmt.Sprintf("the run driver of %s is live, its driver lock being held; wait for it, or run `lym batten cancel %s`, then run %s again", f.Slug, f.Slug, again)
		}
		return AnchorCheckBatten, ""
	case AnchorCheckBatten:
		if f.Owner != "" {
			return AnchorCheckUpstreamRunStatus, ""
		}
		return AnchorCheckRunStatus, ""
	case AnchorCheckRunStatus:
		if f.RunUnfinished {
			return f.Last, fmt.Sprintf("%s has an unfinished run; wait for it to finish, or run `lym batten cancel %s`, which an entry stopped only by this change lets through, then run %s again", f.Slug, f.Slug, again)
		}
	case AnchorCheckUpstreamRunStatus:
		if f.RunUnfinished {
			return f.Last, fmt.Sprintf("the run of %s reads unfinished at the fetched upstream tip of its weft, and %s owns it; run `lym batten cancel %s` on %s, which accepts it, then, once the cancel's push has reached origin, run `lym fabric pull` in the worktree, which fetches before it stops and so moves the fetched tip, then run %s with the marker at that tip",
				f.Slug, f.Owner, f.Slug, f.Owner, again)
		}
	case AnchorCheckPrimeRun:
		if f.PrimeRunUnfinished {
			return f.Last, fmt.Sprintf("the batten run of %s reads unfinished in the prime; wait for it to finish, or run `lym batten cancel %s`, then run %s again", f.Slug, f.Slug, again)
		}
		return AnchorCheckPassed, ""
	}
	if f.Prime {
		return AnchorCheckPassed, ""
	}
	return AnchorCheckPrimeRun, ""
}

// foreignOwnerRefusal words the refusal of a move of a worktree another machine owns.
// The first way forward it names is adopt.
func foreignOwnerRefusal(f AnchorOwnerFacts, adopt string) string {
	message := fmt.Sprintf("the board names %s as the owner of %s, so this machine does not change its anchor; run %s; or run `lym fabric anchor %s --set %s` on %s", f.Owner, f.Slug, adopt, f.Slug, f.Target, f.Owner)
	if f.HasUpstream && filepath.Clean(f.Upstream) != filepath.Clean(f.Anchor) {
		message += fmt.Sprintf("; or run `lym fabric anchor %s --set %s`, the marker at the fetched upstream tip of its weft, which this refusal lets through", f.Slug, f.Upstream)
	}
	return message
}

// AnchorFailFacts is what a failed step of an anchor move reads of the move record it leaves.
type AnchorFailFacts struct {
	// Finishing says the failed step is the one after the records commit landed.
	Finishing bool
	// Unreadable says whether the move record stands could not be read.
	Unreadable bool
	// Standing says the move record stands.
	Standing bool
}

// AnchorFailOutcome is what a failed anchor move does about the dobbies it ended.
type AnchorFailOutcome int

// The outcomes of a failed anchor move.
const (
	// AnchorFailUnreadRecord starts no dobby, since the record could not be read.
	AnchorFailUnreadRecord AnchorFailOutcome = iota
	// AnchorFailStandingRecord starts no dobby, since the standing record awaits a re-run.
	AnchorFailStandingRecord
	// AnchorFailRestartDobbies starts the ended dobbies again.
	AnchorFailRestartDobbies
	// AnchorFailPushError finishes the move and reports the failure as its push's.
	AnchorFailPushError
)

// AnchorFailChoice answers what a failed step of an anchor move leads to.
// A failure to finish with no record left is a failed push of a finished move.
func AnchorFailChoice(f AnchorFailFacts) AnchorFailOutcome {
	switch {
	case f.Unreadable:
		return AnchorFailUnreadRecord
	case f.Standing:
		return AnchorFailStandingRecord
	case f.Finishing:
		return AnchorFailPushError
	}
	return AnchorFailRestartDobbies
}
