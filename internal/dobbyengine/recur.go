// recur.go runs the prime's dobby's recurring filing, which has the board file the tasks its recurring notes owe.
//
// The recurring filing:
//
//   - Only the dobby wired with Deps.FileRecurring, the prime's, runs it, before the start step of a scheduling tick.
//     At most once a minute, at every autonomy level, the board files each due note's task and logs it.
//   - A note whose task could not be filed owes the orch one line through Deps.Notice for each reason.
//     State.ChoresTold remembers the reason told until a check finds the note refused no longer,
//     so a later refusal is told again.
//     A post that fails goes again at the next check.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// recurCheckInterval is the shortest gap between two recurring filings, each of which reads the whole board.
const recurCheckInterval = time.Minute

// fileRecurring files the board's recurring tasks, at most once per recurring check interval.
// It files at every autonomy level.
// It logs one dobby line for each task filed and tells the orch of each note whose task could not be filed.
// It returns the error of the filing, every refusal included.
func (d *daemon) fileRecurring(ctx context.Context, now time.Time) error {
	if d.deps.FileRecurring == nil || (!d.lastRecurCheck.IsZero() && now.Sub(d.lastRecurCheck) < recurCheckInterval) {
		return nil
	}
	d.lastRecurCheck = now
	filed, refused, err := d.deps.FileRecurring(now)
	for _, slug := range filed {
		d.logLine(now, "recurring task "+slug+" filed")
	}
	if err != nil {
		return err
	}
	failures := []error{d.tellRefusedChores(ctx, refused)}
	for _, refusal := range refused {
		failures = append(failures, fmt.Errorf("recurring note %q: %w", refusal.Note, refusal.Err))
	}
	return errors.Join(failures...)
}

// tellRefusedChores tells the orch of each note of refused whose reason it was not told of yet.
// It forgets each note that refused no longer names.
func (d *daemon) tellRefusedChores(ctx context.Context, refused []boardengine.RefusedFiling) error {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return fmt.Errorf("read which refused chores the orch was told of: %w", err)
	}
	told := map[string]string{}
	var failures []error
	for _, refusal := range refused {
		reason := refusal.Reason()
		before, known := current.ChoresTold[refusal.Note]
		if before != reason {
			if err := d.deps.Notice(ctx, refusedChoreLine(refusal)); err != nil {
				failures = append(failures, fmt.Errorf("tell the orch of the refused chore %q: %w", refusal.Note, err))
				if known {
					told[refusal.Note] = before
				}
				continue
			}
		}
		told[refusal.Note] = reason
	}
	if !maps.Equal(told, current.ChoresTold) {
		failures = append(failures, UpdateState(d.geom.StatePath, func(s *State) error { s.ChoresTold = told; return nil }))
	}
	return errors.Join(failures...)
}

// refusedChoreLine renders the orch's line about a chore whose task could not be filed.
func refusedChoreLine(refusal boardengine.RefusedFiling) string {
	return fmt.Sprintf("%s the chore %s could not file the task it owes: %v; "+
		"the dobby tries again each minute and files the task once the cause is gone", runNoticePrefix, refusal.Note, refusal.Err)
}
