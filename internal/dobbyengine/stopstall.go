// stopstall.go reads the two stalls a halted stop of a run stands in when nothing works to settle it:
// an arbiter attempt left without a driver, and a halt no hand-back stamped with who settles it.
// It reads a batten run halted at one of its own rows as its own stop, and any other run as its child.

package dobbyengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// ArbiterAttemptReading is one arbiter attempt of a run, as the stall chase reads it.
type ArbiterAttemptReading struct {
	// Number is the attempt's number within its run.
	Number int
	// Row, HistoryLen and State are the stop the attempt arbitrates: the status's producer, history length and state.
	Row        string
	HistoryLen int
	State      string
	// Settled reports whether the attempt's envelope is written.
	Settled bool
	// StrandGUID is the arbiter strand the attempt recorded, empty while no spawn recorded one.
	StrandGUID string
	// Deadline is when the attempt's arbiter is due to have settled the stop.
	Deadline time.Time
}

// knockOffStop is the stop the knock-off posts and the stall chase read for one run.
type knockOffStop struct {
	// reading is the stop's status and halt facts: the child's, or the batten run's own at one of its rows.
	reading ChildReading
	// battenRun reports whether the stop is the batten run's own.
	battenRun bool
	// driverLocked reports whether the batten run's driver lock is held; it is read for a batten run's own stop only.
	driverLocked bool
}

// haltedState reports whether a shed status state, batten's or a child's, is a halt: blocked, failed or awaiting.
func haltedState(state string) bool {
	return state == runStateBlocked || state == runStateFailed || state == runStateAwaiting
}

// readKnockOffStop returns the stop the knock-off posts and the stall chase read for run, and whether it read.
// A run halted at one of its own batten rows reads as its own stop, its halt facts read through KnockOff.BattenHalt;
// any other run reads as its child.
// An absent child reads false, and so does a child, a stop record or a batten halt that does not read.
func (d *daemon) readKnockOffStop(slug string, run RunView) (knockOffStop, bool) {
	if haltedState(run.State) {
		halt, err := d.deps.KnockOff.BattenHalt(slug)
		if err != nil {
			d.knockOffFailures.Fail(slug+"|batten", "dobbyengine: the batten run's stop record is unreadable; no knock-off post or chase", "slug", slug, "error", err)
			return knockOffStop{}, false
		}
		d.knockOffFailures.Recover(slug+"|batten", "dobbyengine: the batten run's stop record reads again for the knock-off posts", "slug", slug)
		reading := ChildReading{
			State: run.State, CurrentProducer: run.Producer, Error: run.Error, HistoryLen: run.HistoryLen,
			LastRepeats: run.LastRepeats, Modified: run.StatusModified, Halt: halt,
		}
		d.noteHalt(slug, reading)
		return knockOffStop{reading: reading, battenRun: true, driverLocked: run.DriverLockHeld}, true
	}
	child, found, err := d.deps.RunNotices.ReadChild(slug)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|child", "dobbyengine: the child is unreadable; no knock-off post or chase", "slug", slug, "error", err)
		return knockOffStop{}, false
	}
	d.knockOffFailures.Recover(slug+"|child", "dobbyengine: the child reads again for the knock-off posts", "slug", slug)
	if !found {
		return knockOffStop{}, false
	}
	if child.HaltUnread {
		d.knockOffFailures.Fail(slug+"|halt", "dobbyengine: the child's stop record is unreadable; no knock-off post or chase", "slug", slug)
		return knockOffStop{}, false
	}
	d.knockOffFailures.Recover(slug+"|halt", "dobbyengine: the child's stop record reads again for the knock-off posts", "slug", slug)
	d.noteHalt(slug, child)
	return knockOffStop{reading: child}, true
}

// readStopStall returns the arbiter and unsettled-halt stalls the halted stop of slug stands in at now.
// The arbiter stall comes first.
// An arbiter stall is a newest attempt at the stop left without its arbiter, with nothing at work to settle the stop.
// An unsettled-halt stall is a stop whose halt carries no settle stamp, with nothing at work to settle it.
// Each new stall begins now, so its interval counts only the time it was seen standing.
// ok is false when a read it needs failed; a nil Arbiters, ArbiterLive or ChildDriverLock reads no stall.
func (d *daemon) readStopStall(ctx context.Context, now time.Time, slug string, stop knockOffStop) ([]StallState, bool) {
	seams := d.deps.KnockOff
	if seams.Arbiters == nil || seams.ArbiterLive == nil || seams.ChildDriverLock == nil {
		return nil, true
	}
	reading := stop.reading
	attempts, err := seams.Arbiters(slug, stop.battenRun)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|arbiters", "dobbyengine: the run's arbiter attempts are unreadable; no arbiter or unsettled-halt chase", "slug", slug, "error", err)
		return nil, false
	}
	d.knockOffFailures.Recover(slug+"|arbiters", "dobbyengine: the run's arbiter attempts read again", "slug", slug)
	attempt, orphaned := orphanedAttempt(attempts, reading, now)
	unstamped := reading.Halt.Settle == ""
	if !orphaned && !unstamped {
		return nil, true
	}
	settling, ok := d.settlingLive(ctx, slug, stop)
	if !ok || settling {
		return nil, ok
	}
	var stalls []StallState
	if orphaned {
		key := fmt.Sprintf("arbiter-%s-%d", reading.CurrentProducer, attempt.Number)
		stalls = append(stalls, StallState{Key: key, Kind: stallKindArbiter, Row: reading.CurrentProducer, Since: now})
	}
	if unstamped {
		key := fmt.Sprintf("unsettled-%s-%d-%d", reading.CurrentProducer, reading.HistoryLen, reading.LastRepeats)
		stalls = append(stalls, StallState{Key: key, Kind: stallKindUnsettled, Row: reading.CurrentProducer, Since: now})
	}
	return stalls, true
}

// orphanedAttempt returns the newest of attempts at the stop of reading; attempts are sorted by number.
// It reports whether that attempt is left without its arbiter at now:
// no envelope is written, and its strand was never recorded or its deadline has passed.
func orphanedAttempt(attempts []ArbiterAttemptReading, reading ChildReading, now time.Time) (ArbiterAttemptReading, bool) {
	for i := len(attempts) - 1; i >= 0; i-- {
		attempt := attempts[i]
		if attempt.Row != reading.CurrentProducer || attempt.HistoryLen != reading.HistoryLen || attempt.State != reading.State {
			continue
		}
		return attempt, !attempt.Settled && (attempt.StrandGUID == "" || now.After(attempt.Deadline))
	}
	return ArbiterAttemptReading{}, false
}

// settlingLive reports whether something works to settle the stop of slug:
// a driver holding its driver lock, or a live strand of the run's arbiter role.
// The lock of a batten run's own stop is its batten driver lock, and any other is its child's.
// ok is false when either does not read.
func (d *daemon) settlingLive(ctx context.Context, slug string, stop knockOffStop) (live, ok bool) {
	seams := d.deps.KnockOff
	locked := stop.driverLocked
	if !stop.battenRun {
		held, err := seams.ChildDriverLock(slug)
		if err != nil {
			d.knockOffFailures.Fail(slug+"|driver-lock", "dobbyengine: the child's driver lock is unreadable; no arbiter or unsettled-halt chase", "slug", slug, "error", err)
			return false, false
		}
		d.knockOffFailures.Recover(slug+"|driver-lock", "dobbyengine: the child's driver lock reads again", "slug", slug)
		locked = held
	}
	if locked {
		return true, true
	}
	live, err := seams.ArbiterLive(ctx, slug, stop.battenRun)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|arbiter-live", "dobbyengine: the run's arbiter strands are unreadable; no arbiter or unsettled-halt chase", "slug", slug, "error", err)
		return false, false
	}
	d.knockOffFailures.Recover(slug+"|arbiter-live", "dobbyengine: the run's arbiter strands read again", "slug", slug)
	return live, true
}

// stallElapsed returns the time from from to now a stall of kind counts toward its chase and its knock-off post:
// wall time for a halt, driver or question stall, and awake time net of the machine sleeps in sleeps for any other.
func stallElapsed(kind string, from, now time.Time, sleeps []pauserecord.Interval) time.Duration {
	switch kind {
	case stallKindHalt, stallKindDriver, stallKindQuestion:
		return now.Sub(from)
	}
	return pauserecord.AwakeSince(from, now, sleeps)
}

// chaseDue returns how long a stall of kind stands before its chase.
// An arbiter stall waits driverStartGrace.
// A gate or verify stall waits nothing past the bound that opened it.
// Any other stall waits chaseAfter.
// The grace is the gap between an arbiter's spawn and its strand's record.
// The strand may not yet read live in it.
func chaseDue(kind string, chaseAfter time.Duration) time.Duration {
	switch kind {
	case stallKindArbiter:
		return driverStartGrace
	case stallKindGate, stallKindVerify:
		return 0
	}
	return chaseAfter
}
