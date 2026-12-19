// turnendrule.go holds the choice for a turn end that waits on background work, as a pure function.

package shuttleengine

// turnEndChoice is what a run does with a waiting turn end.
type turnEndChoice int

const (
	// turnEndKeepWaiting leaves the turn end waiting.
	turnEndKeepWaiting turnEndChoice = iota
	// turnEndCountDone counts the turn end as a Done.
	turnEndCountDone
	// turnEndHold turns the turn end into a held one.
	turnEndHold
)

// turnEndFacts is what decides a waiting turn end.
type turnEndFacts struct {
	// gated reports that the run has gate entries.
	gated bool
	// filesExist reports that every output file exists.
	filesExist bool
	// turnEndRecorded reports that the waiting turn end is on record, so that it can be held.
	turnEndRecorded bool
	// shellsPastBound reports that every outstanding task is a non-awaited shell outstanding for the shell wait bound.
	shellsPastBound bool
}

// chooseTurnEnd returns what to do with a waiting turn end.
// An ungated run counts it as a Done at once whenever every output file exists, whatever is outstanding.
// Otherwise it expires only once every outstanding task is a non-awaited shell past the bound:
// an ungated run with an output file missing then holds a recorded turn end,
// and a gated run with every output file present then counts it as a Done.
// Any other gated turn end is never an arrival.
// Its output files may be left over from an earlier arrival while the session works on in the background.
func chooseTurnEnd(f turnEndFacts) turnEndChoice {
	switch {
	case f.filesExist && (!f.gated || f.shellsPastBound):
		return turnEndCountDone
	case !f.filesExist && !f.gated && f.turnEndRecorded && f.shellsPastBound:
		return turnEndHold
	}
	return turnEndKeepWaiting
}
