// dailyjob.go runs the jobs the prime's dobby does once per UTC day.
// It decides when an attempt is due, runs it off the tick and records each changed outcome.

package dobbyengine

import (
	"context"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// dailyJobRetry is the least time between the starts of two attempts on one UTC day.
const dailyJobRetry = time.Hour

// DailyJobState is the memory of one daily job's attempts.
// It is kept across a restart, so that no attempt starts sooner than due.
type DailyJobState struct {
	// LastAttempt is when the last attempt started, zero before the first.
	LastAttempt time.Time `json:"last_attempt,omitzero"`
	// DoneDay is the UTC day, as a date, of the start of the last attempt that ended its day.
	DoneDay string `json:"done_day,omitempty"`
	// Outcome is the last attempt's outcome and OutcomeDay the UTC day, as a date, that attempt started on.
	Outcome    string `json:"outcome,omitempty"`
	OutcomeDay string `json:"outcome_day,omitempty"`
}

// dailyJob is one job the dobby runs once per UTC day.
type dailyJob struct {
	// name opens the job's event and log lines.
	name string
	// eventKind is the kind of the hub event a changed outcome records.
	eventKind string
	// flight holds the attempt in flight, nil when none is.
	flight *<-chan dailyJobResult
	// state returns the job's field of the state record.
	state func(*State) *DailyJobState
	// enabled reads the job's switch; a nil one reads as off.
	enabled func() (bool, error)
	// attempt does the job's work at now.
	attempt func(ctx context.Context, now time.Time) dailyJobResult
}

// dailyJobResult is what one attempt came to.
type dailyJobResult struct {
	// outcome names what the attempt did.
	outcome string
	// endsDay reports whether no further attempt is due on the UTC day the attempt started on.
	endsDay bool
	// detail follows the outcome in the event line, opened by its own separator.
	detail string
	err    error
	// started is when the attempt started; the runner sets it.
	started time.Time
}

// utcDay returns the UTC day of at as a date.
func utcDay(at time.Time) string {
	return at.UTC().Format(time.DateOnly)
}

// due reports whether an attempt is due at now.
// It is not due once an attempt ended now's UTC day.
// Otherwise it is due when no attempt ran yet.
// It is also due when the last attempt started on an earlier UTC day or dailyJobRetry has passed since it started.
func (s DailyJobState) due(now time.Time) bool {
	day := utcDay(now)
	if s.DoneDay == day {
		return false
	}
	return s.LastAttempt.IsZero() || utcDay(s.LastAttempt) != day || now.Sub(s.LastAttempt) >= dailyJobRetry
}

// runDailyJob finishes job's attempt in flight once it ended, and starts the next attempt once one is due.
// No attempt starts while one is in flight.
// A due attempt starts only with the job's switch on, the root not owned by another machine and no hub pause.
// The pause is read once, at the start.
// The call does not wait for the attempt, whose start is recorded before it runs.
func (d *daemon) runDailyJob(ctx context.Context, now time.Time, job dailyJob) error {
	if *job.flight != nil {
		select {
		case result := <-*job.flight:
			*job.flight = nil
			if err := d.finishDailyJob(job, result); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil || !job.state(&current).due(now) {
		return err
	}
	if job.enabled == nil {
		return nil
	}
	enabled, err := job.enabled()
	if err != nil || !enabled {
		return err
	}
	if d.deps.Owner != nil {
		_, elsewhere, err := d.deps.Owner()
		if err != nil || elsewhere {
			return err
		}
	}
	if d.deps.PauseCovers != nil {
		paused, err := d.deps.PauseCovers("")
		if err != nil || paused {
			return err
		}
	}
	if err := UpdateState(d.geom.StatePath, func(s *State) error {
		job.state(s).LastAttempt = now
		return nil
	}); err != nil {
		return err
	}
	done := make(chan dailyJobResult, 1)
	*job.flight = done
	go func() {
		result := job.attempt(ctx, now)
		result.started = now
		done <- result
	}()
	return nil
}

// finishDailyJob settles one finished attempt of job.
// It records one event when the outcome differs from the last attempt's or that one started on another day,
// and it writes one dobby log line.
func (d *daemon) finishDailyJob(job dailyJob, result dailyJobResult) error {
	day := utcDay(result.started)
	var changed bool
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		memory := job.state(s)
		if result.endsDay {
			memory.DoneDay = day
		}
		changed = memory.Outcome != result.outcome || memory.OutcomeDay != day
		memory.Outcome, memory.OutcomeDay = result.outcome, day
		return nil
	})
	line := job.name + ": " + result.outcome
	failure := ""
	if result.err != nil {
		failure = oneLine(result.err.Error())
	}
	// The attempt is already off the channel, so this is the one chance to report what it did.
	if changed || err != nil {
		what := line + result.detail
		if result.err != nil {
			what += "; error: " + failure
		}
		d.recordEvent(job.eventKind, "", what)
	}
	if result.err != nil {
		logger.Warn("dobbyengine: the "+job.name+" reported an error", "worktree", d.geom.WorktreeName, "outcome", result.outcome, "error", result.err)
		line += ": " + failure
	}
	d.logLine(result.started, line)
	return err
}
