// parkwait.go decides the pauses of the wait `lym loom start` and `lym loom resume` make for a run's driver to park.

package loomcore

import "time"

// ParkPause returns the pause before a park wait's next attempt, and the pause after it.
// pause is the current pause, left what is left of the wait's cap, and ceiling the longest pause.
// The pause is cut to what is left of the cap, and the next one doubles up to ceiling.
func ParkPause(pause, left, ceiling time.Duration) (now, next time.Duration) {
	return min(pause, left), min(2*pause, ceiling)
}
