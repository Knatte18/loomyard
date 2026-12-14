// recur.go runs the prime's dobby's recurring filing, which has the board file the tasks its recurring notes owe.

package dobbyengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

// recurCheckInterval is the shortest gap between two recurring filings, each of which reads the whole board.
const recurCheckInterval = time.Minute

// fileRecurring has Deps.FileRecurring file the board's recurring tasks, at most once per recurCheckInterval.
// It files only while the settlement table gives the filing to lym at the level Deps.FileRecurringLevel reads.
// It logs one dobby line for each task filed and returns the filing's error.
func (d *daemon) fileRecurring(now time.Time) error {
	if d.deps.FileRecurring == nil || (!d.lastRecurCheck.IsZero() && now.Sub(d.lastRecurCheck) < recurCheckInterval) {
		return nil
	}
	d.lastRecurCheck = now
	level, levelErr := d.deps.FileRecurringLevel()
	// A level that does not read answers the row's unread verdict, so its error fails no step.
	if stopclass.Decide(stopclass.ActionFileRecurring, stopclass.Reading{Level: level, Read: levelErr == nil}) != stopclass.VerdictLym {
		return nil
	}
	filed, err := d.deps.FileRecurring(now)
	for _, slug := range filed {
		d.logLine(now, "recurring task "+slug+" filed")
	}
	return err
}
