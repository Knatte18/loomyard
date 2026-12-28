// pushlock.go holds the rule of what the holder loop of the records push lock does after an acquire.

package fabriccore

// FlaggedLoopNext decides what the holder loop of the push lock does after trying to acquire it.
// stepRan reports whether a step ran on an earlier turn, and acquired whether this turn took the lock and ran its step.
// ownedFlagSet reports whether, after the release, a pending flag of a side the holder owes is set again.
// again reports whether the loop goes back to acquiring.
// reportAcquired is what the loop reports once it ends:
// a missed first acquire reports false, which leaves the flags to the current holder,
// and a missed re-acquire reports true, since an earlier step ran.
func FlaggedLoopNext(stepRan, acquired, ownedFlagSet bool) (again, reportAcquired bool) {
	if !acquired {
		return false, stepRan
	}
	return ownedFlagSet, true
}
