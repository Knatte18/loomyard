// wakerestart.go decides whether a row's completed wake restarts a stop key's repair count.

package sheddriver

import "time"

// wakeFacts carries what decides whether a completed wake restarts a stop key's repair count.
type wakeFacts struct {
	// repairCount is the number of re-steps already made at the stop key.
	repairCount int
	// found is true when a completed-wake stamp is recorded,
	// and stamp is that stamp.
	found bool
	stamp time.Time
	// stampErr is the error reading the stamp failed with.
	stampErr error
	// restepped is true when the key has a counted re-step,
	// and lastRestep is when the latest was made.
	restepped  bool
	lastRestep time.Time
}

// wakeRestarts reports whether a completed wake restarts the repair count:
// a readable stamp at least the wake restart gap past the key's last counted re-step, at a count above zero.
func wakeRestarts(facts wakeFacts) bool {
	return facts.repairCount > 0 && facts.stampErr == nil && facts.found && facts.restepped && facts.stamp.Sub(facts.lastRestep) >= wakeRestartGap
}
