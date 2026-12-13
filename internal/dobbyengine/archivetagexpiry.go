// archivetagexpiry.go implements the prime dobby's daily expiry of the records store's archive tags on origin.
// It decides when an attempt is due, runs the fabric verb off the tick and records each changed outcome.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
)

// The outcomes of one archive tag expiry attempt.
const (
	// ArchiveTagExpiryListed is an attempt that listed origin's archive tags and records branches.
	// It ends the UTC day whatever the outcomes of its deletes.
	ArchiveTagExpiryListed = "listed"
	// ArchiveTagExpiryFailed is an attempt that could not list them.
	// It is also one that a hub pause or a shutdown stopped before its deletes.
	// It is retried at most hourly that day.
	ArchiveTagExpiryFailed = "failed"
)

// ArchiveTagExpiryDeps are the seams of the daily expiry of the records store's archive tags on origin.
type ArchiveTagExpiryDeps struct {
	// Enabled reads whether the hub's origin retention is on.
	Enabled func() (bool, error)
	// Expire runs the fabric verb at now and returns what it did.
	// It calls proceed before its deletes, and a non-nil answer stops it.
	// A nil Expire runs no job.
	Expire func(ctx context.Context, now time.Time, proceed func() error) (ArchiveTagExpiryReport, error)
}

// ArchiveTagExpiryReport is what one run of the fabric verb returns.
type ArchiveTagExpiryReport struct {
	// Listed reports whether origin's archive tags and records branches were listed.
	Listed bool
	// Stopped reports whether proceed stopped the run before its deletes.
	Stopped bool
	// Deleted counts the tags deleted.
	// Kept counts the tags kept, those whose date could not be read included.
	// Refused counts the tags whose delete was refused or failed.
	Deleted, Kept, Refused int
}

// ArchiveTagExpiryState is the memory of the expiry attempts.
// A restarted dobby reads it, so it attempts no sooner than due.
type ArchiveTagExpiryState struct {
	// LastAttempt is when the last attempt started, zero before the first.
	LastAttempt time.Time `json:"last_attempt,omitzero"`
	// DoneDay is the UTC day, as a date, of the start of the last attempt that listed origin's tags and branches.
	DoneDay string `json:"done_day,omitempty"`
	// Outcome is the last attempt's outcome and OutcomeDay the UTC day, as a date, that attempt started on.
	Outcome    string `json:"outcome,omitempty"`
	OutcomeDay string `json:"outcome_day,omitempty"`
}

// archiveTagExpiryOutcome is what one attempt returned, with the time it started.
type archiveTagExpiryOutcome struct {
	report  ArchiveTagExpiryReport
	err     error
	started time.Time
}

// archiveTagExpiryDue reports whether an attempt is due at now.
// It is not due once an attempt listed origin's tags and branches on now's UTC day.
// Otherwise it is due when no attempt ran yet.
// It is also due when the last attempt started on an earlier UTC day or boltSquashRetry has passed since it started.
func archiveTagExpiryDue(expiry ArchiveTagExpiryState, now time.Time) bool {
	day := boltSquashDay(now)
	if expiry.DoneDay == day {
		return false
	}
	return expiry.LastAttempt.IsZero() || boltSquashDay(expiry.LastAttempt) != day || now.Sub(expiry.LastAttempt) >= boltSquashRetry
}

// expireArchiveTags finishes the attempt in flight once it ended, and starts the next attempt once one is due.
// It runs only on the dobby wired with Deps.ArchiveTagExpiry.Expire, and never while an attempt is in flight.
// A due attempt starts only with the origin retention on, the root not owned by another machine and no hub pause.
// The start is recorded before the verb runs on its own goroutine, so its network steps hold no tick.
// The verb asks the hub pause again before its deletes, so a pause that begins mid-attempt stops them.
// The loop's binary check waits for an attempt in flight, so a re-exec onto a changed binary never cuts one short.
// An error reading or writing the state record, or reading a seam, starts no attempt.
func (d *daemon) expireArchiveTags(ctx context.Context, now time.Time) error {
	deps := d.deps.ArchiveTagExpiry
	if deps.Expire == nil {
		return nil
	}
	if d.archiveTagExpiry != nil {
		select {
		case outcome := <-d.archiveTagExpiry:
			d.archiveTagExpiry = nil
			if err := d.finishArchiveTagExpiry(outcome); err != nil {
				return err
			}
		default:
			return nil
		}
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil || !archiveTagExpiryDue(current.ArchiveTagExpiry, now) {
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
		s.ArchiveTagExpiry.LastAttempt = now
		return nil
	}); err != nil {
		return err
	}
	done := make(chan archiveTagExpiryOutcome, 1)
	d.archiveTagExpiry = done
	go func() {
		report, err := deps.Expire(ctx, now, func() error { return d.proceedWithArchiveTagDeletes(ctx) })
		done <- archiveTagExpiryOutcome{report: report, err: err, started: now}
	}()
	return nil
}

// proceedWithArchiveTagDeletes answers whether an attempt may delete tags now.
// It returns the context's error once the context ended, and an error naming the hub pause while one covers the hub.
func (d *daemon) proceedWithArchiveTagDeletes(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.deps.PauseCovers == nil {
		return nil
	}
	paused, err := d.deps.PauseCovers("")
	if err != nil {
		return fmt.Errorf("read the hub pause: %w", err)
	}
	if paused {
		return errors.New("a hub pause is standing")
	}
	return nil
}

// finishArchiveTagExpiry settles one finished attempt.
// An attempt that listed origin's tags and branches and was not stopped ends the UTC day.
// Any other leaves the day open to a retry.
// It records one event when the outcome differs from the last attempt's or that one started on another day,
// and it writes one dobby log line.
// A failed state write still records the event and writes the line, then returns the error.
func (d *daemon) finishArchiveTagExpiry(outcome archiveTagExpiryOutcome) error {
	report := outcome.report
	result := ArchiveTagExpiryFailed
	if report.Listed && !report.Stopped {
		result = ArchiveTagExpiryListed
	}
	day := boltSquashDay(outcome.started)
	var changed bool
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		expiry := &s.ArchiveTagExpiry
		if result == ArchiveTagExpiryListed {
			expiry.DoneDay = day
		}
		changed = expiry.Outcome != result || expiry.OutcomeDay != day
		expiry.Outcome, expiry.OutcomeDay = result, day
		return nil
	})
	if changed || err != nil {
		d.recordEvent(hubevents.KindArchiveTagExpiry, "", archiveTagExpiryWhat(result, report, outcome.err))
	}
	line := "archive tag expiry: " + result
	if outcome.err != nil {
		logger.Warn("dobbyengine: the archive tag expiry reported an error", "worktree", d.geom.WorktreeName, "outcome", result, "error", outcome.err)
		line += ": " + oneLine(outcome.err.Error())
	}
	d.logLine(outcome.started, line)
	return err
}

// archiveTagExpiryWhat renders the event line of one attempt: its outcome, the tag counts and the error's text.
func archiveTagExpiryWhat(result string, report ArchiveTagExpiryReport, err error) string {
	what := fmt.Sprintf("archive tag expiry: %s; deleted %d, kept %d, refused %d", result, report.Deleted, report.Kept, report.Refused)
	if err != nil {
		what += "; error: " + oneLine(err.Error())
	}
	return what
}
