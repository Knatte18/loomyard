// archivetagexpiry.go implements the prime dobby's daily expiry of the records store's archive tags on origin.
// It names the outcomes of an attempt and answers whether one may still delete.
//
//   - Only the dobby wired with Deps.ArchiveTagExpiry.Expire, the prime's, runs it, right after the board squash.
//   - An attempt is due once per UTC day, and State.ArchiveTagExpiry keeps the last start, the day that ended
//     and the last outcome with its day.
//   - A due attempt starts only with the origin retention on, which Deps.ArchiveTagExpiry.Enabled reads,
//     the root not read as owned by another machine through Deps.Owner, and no hub pause.
//   - An attempt that listed origin's tags and branches ends the day whatever the outcomes of its deletes.
//     One that could not list them, or a pause or a shutdown stopped before its deletes, is tried again at most hourly.
//   - The verb runs in the background, one attempt at a time, and its outcome is finished at a later tick.
//     The binary check waits for an attempt in flight, so a re-exec never cuts one short.
//   - A finished attempt writes one dobby log line naming its outcome.
//     It records one event when its outcome differs from the last attempt's or that one started on another UTC day.
//     The event names the outcome and the counts of tags deleted, kept and refused.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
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

// expireArchiveTags runs the daily expiry of origin's archive tags as due at now; without a verb to run it does nothing.
// An attempt that listed origin's tags and branches and was not stopped ends the UTC day.
// A hub pause that begins mid-attempt stops its deletes.
func (d *daemon) expireArchiveTags(ctx context.Context, now time.Time) error {
	deps := d.deps.ArchiveTagExpiry
	if deps.Expire == nil {
		return nil
	}
	return d.runDailyJob(ctx, now, dailyJob{
		name:      "archive tag expiry",
		eventKind: hubevents.KindArchiveTagExpiry,
		flight:    &d.archiveTagExpiry,
		state:     func(s *State) *DailyJobState { return &s.ArchiveTagExpiry },
		enabled:   deps.Enabled,
		attempt: func(ctx context.Context, now time.Time) dailyJobResult {
			report, err := deps.Expire(ctx, now, func() error { return d.proceedWithArchiveTagDeletes(ctx) })
			listed := report.Listed && !report.Stopped
			outcome := ArchiveTagExpiryFailed
			if listed {
				outcome = ArchiveTagExpiryListed
			}
			return dailyJobResult{
				outcome: outcome,
				endsDay: listed,
				detail:  fmt.Sprintf("; deleted %d, kept %d, refused %d", report.Deleted, report.Kept, report.Refused),
				err:     err,
			}
		},
	})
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
