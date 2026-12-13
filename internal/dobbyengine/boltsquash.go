// boltsquash.go implements the prime dobby's daily squash of the board branch's history.
// It decides when an attempt is due, runs the fabric verb off the tick and records each changed outcome.

package dobbyengine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
)

// The outcomes of one squash attempt, as the fabric verb reports them.
const (
	// BoltSquashSquashed is an attempt that rewrote the branch and pushed it.
	BoltSquashSquashed = "squashed"
	// BoltSquashNothing is an attempt that found no day to fold.
	BoltSquashNothing = "nothing to fold"
	// BoltSquashLeaseRefused is an attempt whose push the remote refused because the branch tip had moved.
	BoltSquashLeaseRefused = "lease refused"
	// BoltSquashRefused is an attempt whose push the remote refused for any reason other than a moved tip.
	BoltSquashRefused = "refused"
	// BoltSquashFailed is an attempt that stopped before its push, such as on a branch that differs from origin,
	// and the reading of a report that names no outcome.
	BoltSquashFailed = "failed"
)

// boltSquashRetry is the least time between the starts of two attempts on one UTC day.
const boltSquashRetry = time.Hour

// BoltSquashDeps are the seams of the daily squash of the board branch.
type BoltSquashDeps struct {
	// Enabled reads the hub's squash switch.
	Enabled func() (bool, error)
	// Squash runs the fabric verb at now and returns what it did.
	// A nil Squash runs no job.
	Squash func(ctx context.Context, now time.Time) (BoltSquashReport, error)
}

// BoltSquashReport is what one run of the fabric verb returns.
type BoltSquashReport struct {
	// Outcome is one of the BoltSquash outcome constants; an empty one reads as BoltSquashFailed.
	Outcome string
	// Folds are the groups folded, each with the commits it held.
	Folds []BoltSquashFold
	// OldTip and NewTip are the branch tips before and after the rewrite, empty when none applies.
	OldTip, NewTip string
}

// BoltSquashFold is one group of commits the squash folded into one.
type BoltSquashFold struct {
	// Value names the group, such as the day it covers.
	Value string
	// Commits is how many commits the group held.
	Commits int
}

// BoltSquashState is the memory of the squash attempts, which a restarted dobby reads so it attempts no sooner than due.
type BoltSquashState struct {
	// LastAttempt is when the last attempt started, zero before the first.
	LastAttempt time.Time `json:"last_attempt,omitzero"`
	// DoneDay is the UTC day, as a date, of the start of the last attempt that pushed a squash or found nothing to fold.
	DoneDay string `json:"done_day,omitempty"`
	// Outcome is the last attempt's outcome and OutcomeDay the UTC day, as a date, that attempt started on.
	Outcome    string `json:"outcome,omitempty"`
	OutcomeDay string `json:"outcome_day,omitempty"`
}

// boltSquashOutcome is what one attempt returned, with the time it started.
type boltSquashOutcome struct {
	report  BoltSquashReport
	err     error
	started time.Time
}

// boltSquashDay returns the UTC day of at as a date.
func boltSquashDay(at time.Time) string {
	return at.UTC().Format(time.DateOnly)
}

// boltSquashDue reports whether an attempt is due at now.
// It is not due once an attempt pushed a squash or found nothing to fold on now's UTC day.
// Otherwise it is due when no attempt ran yet.
// It is also due when the last attempt started on an earlier UTC day or boltSquashRetry has passed since it started.
func boltSquashDue(squash BoltSquashState, now time.Time) bool {
	day := boltSquashDay(now)
	if squash.DoneDay == day {
		return false
	}
	return squash.LastAttempt.IsZero() || boltSquashDay(squash.LastAttempt) != day || now.Sub(squash.LastAttempt) >= boltSquashRetry
}

// squashBoard finishes the attempt in flight once it ended, and starts the next attempt once one is due.
// It runs only on the dobby wired with Deps.BoltSquash.Squash, and never while an attempt is in flight.
// A due attempt starts only with the squash switch on, the root not owned by another machine and no hub pause.
// The pause is read once, at the start.
// The start is recorded before the verb runs on its own goroutine, so its network steps hold no tick.
// The loop's binary check waits for an attempt in flight, so a re-exec onto a changed binary never cuts one short.
// An error reading or writing the state record, or reading a seam, starts no attempt.
func (d *daemon) squashBoard(ctx context.Context, now time.Time) error {
	deps := d.deps.BoltSquash
	if deps.Squash == nil {
		return nil
	}
	if d.boltSquash != nil {
		select {
		case outcome := <-d.boltSquash:
			d.boltSquash = nil
			if err := d.finishBoltSquash(outcome); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil || !boltSquashDue(current.BoltSquash, now) {
		return err
	}
	if deps.Enabled == nil {
		return nil
	}
	enabled, err := deps.Enabled()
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
		s.BoltSquash.LastAttempt = now
		return nil
	}); err != nil {
		return err
	}
	done := make(chan boltSquashOutcome, 1)
	d.boltSquash = done
	go func() {
		report, err := deps.Squash(ctx, now)
		done <- boltSquashOutcome{report: report, err: err, started: now}
	}()
	return nil
}

// finishBoltSquash settles one finished attempt.
// A pushed squash or nothing to fold ends the attempt's UTC day, and any other outcome leaves it open to a retry.
// It records one event when the outcome differs from the last attempt's or that one started on another day,
// and it writes one dobby log line.
// A failed state write still records the event and writes the line, then returns the error.
func (d *daemon) finishBoltSquash(outcome boltSquashOutcome) error {
	report := outcome.report
	if report.Outcome == "" {
		report.Outcome = BoltSquashFailed
	}
	day := boltSquashDay(outcome.started)
	var changed bool
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		squash := &s.BoltSquash
		if report.Outcome == BoltSquashSquashed || report.Outcome == BoltSquashNothing {
			squash.DoneDay = day
		}
		changed = squash.Outcome != report.Outcome || squash.OutcomeDay != day
		squash.Outcome, squash.OutcomeDay = report.Outcome, day
		return nil
	})
	// The attempt is already off the channel, so this is the one chance to report a squash it pushed.
	if changed || err != nil {
		d.recordEvent(hubevents.KindBoltSquash, "", boltSquashWhat(report, outcome.err))
	}
	line := "board squash: " + report.Outcome
	if outcome.err != nil {
		logger.Warn("dobbyengine: the board squash reported an error", "worktree", d.geom.WorktreeName, "outcome", report.Outcome, "error", outcome.err)
		line += ": " + oneLine(outcome.err.Error())
	}
	d.logLine(outcome.started, line)
	return err
}

// boltSquashWhat renders the event line of one attempt: its outcome, the folds, the tips and the error's text.
func boltSquashWhat(report BoltSquashReport, err error) string {
	what := "board squash: " + report.Outcome
	if len(report.Folds) > 0 {
		folds := make([]string, len(report.Folds))
		for i, fold := range report.Folds {
			folds[i] = fmt.Sprintf("%s (%d commits)", fold.Value, fold.Commits)
		}
		what += "; folded " + strings.Join(folds, ", ")
	}
	if report.OldTip != "" {
		what += "; old tip " + report.OldTip
	}
	if report.NewTip != "" {
		what += "; new tip " + report.NewTip
	}
	if err != nil {
		what += "; error: " + oneLine(err.Error())
	}
	return what
}
