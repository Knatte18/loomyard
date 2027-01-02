// recur.go runs the prime's dobby's recurring filing, which has the board file the tasks its recurring notes owe.
//
// The recurring filing:
//
//   - Only the dobby wired with Deps.FileRecurring, the prime's, runs it, before the start step of a scheduling tick.
//     At most once per recurring check interval, at every autonomy level,
//     the board files each due note's task and the dobby logs it.
//     The reminders that chores send by mail go in the same step.
//   - A note whose task could not be filed, or whose reminder has no live receiver,
//     owes the orch one line through Deps.Notice for each reason.
//     State.ChoresTold remembers the reason told until a check finds nothing in the note's way,
//     so a later stop is told again.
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

// choreStop is what keeps a chore that is due from acting, and the line the orch is told it in.
type choreStop struct {
	chore string
	// reason reads the same at every check while the cause stands.
	reason string
	line   string
}

// fileRecurring files the board's recurring tasks and sends its reminders, at most once per recurring check interval.
// It does so at every autonomy level.
// It logs one dobby line for each task filed and tells the orch of each chore that could not act.
// It returns the error of the filing, every refusal included.
func (d *daemon) fileRecurring(ctx context.Context, now time.Time) error {
	if d.deps.FileRecurring == nil || (!d.lastRecurCheck.IsZero() && now.Sub(d.lastRecurCheck) < boardengine.RecurCheckInterval) {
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
	stops, unjudged, err := d.sendReminders(now)
	failures := []error{err}
	for _, refusal := range refused {
		stops = append(stops, choreStop{chore: refusal.Note, reason: refusal.Reason(), line: refusedChoreLine(refusal)})
		failures = append(failures, fmt.Errorf("recurring note %q: %w", refusal.Note, refusal.Err))
	}
	return errors.Join(append(failures, d.tellStoppedChores(ctx, stops, unjudged))...)
}

// tellStoppedChores tells the orch of each chore of stops whose reason it was not told of yet.
// unjudged maps a chore that could not be judged to the reason already told, which stays remembered.
// It forgets each chore that neither stops nor unjudged names.
func (d *daemon) tellStoppedChores(ctx context.Context, stops []choreStop, unjudged map[string]string) error {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return fmt.Errorf("read which stopped chores the orch was told of: %w", err)
	}
	told := map[string]string{}
	maps.Copy(told, unjudged)
	var failures []error
	for _, stop := range stops {
		before, known := current.ChoresTold[stop.chore]
		if before != stop.reason {
			if err := d.deps.Notice(ctx, stop.line); err != nil {
				failures = append(failures, fmt.Errorf("tell the orch of the stopped chore %q: %w", stop.chore, err))
				if known {
					told[stop.chore] = before
				}
				continue
			}
		}
		told[stop.chore] = stop.reason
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
