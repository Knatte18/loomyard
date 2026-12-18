// recur.go runs the prime's dobby's recurring filing, which has the board file the tasks its recurring notes owe.

package dobbyengine

import "time"

// recurCheckInterval is the shortest gap between two recurring filings, each of which reads the whole board.
const recurCheckInterval = time.Minute

// fileRecurring has Deps.FileRecurring file the board's recurring tasks, at most once per recurCheckInterval.
// It files at every autonomy level.
// It logs one dobby line for each task filed and returns the filing's error.
func (d *daemon) fileRecurring(now time.Time) error {
	if d.deps.FileRecurring == nil || (!d.lastRecurCheck.IsZero() && now.Sub(d.lastRecurCheck) < recurCheckInterval) {
		return nil
	}
	d.lastRecurCheck = now
	filed, err := d.deps.FileRecurring(now)
	for _, slug := range filed {
		d.logLine(now, "recurring task "+slug+" filed")
	}
	return err
}
