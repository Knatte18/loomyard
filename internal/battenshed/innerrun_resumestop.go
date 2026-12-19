// innerrun_resumestop.go implements the halted arm's resume re-step:
// a failed child whose loop lym ended for the run's next driver is re-stepped once per stop through its bootstrap.
// A caller outside a Go driver that reports such a dead loop first leaves the child failed, with no driver to re-step it.

package battenshed

import (
	"context"
	"errors"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// resumeRestepAttemptCap caps the refused or failed spawns of one stop before the resume re-step gives up.
const resumeRestepAttemptCap = 5

// resumeRestepWatch is the resume re-step's state across the checks and Calls of one producer.
type resumeRestepWatch struct {
	// stop is the stop key of the failed halt the re-step is for, empty while the child stands at no such halt.
	stop string
	// written is the child status file's modification time at that halt.
	// It tells apart two stops that leave the same stop key.
	written time.Time
	// spawned reports that a spawn for this stop returned success.
	spawned bool
	// attempts counts this stop's refused or failed spawns that count toward the cap.
	attempts int
	// interval is the wait after the next check, and nextAt is when that check is due.
	interval time.Duration
	nextAt   time.Time
}

// resumeRestepOwed reports whether a stop the resume re-step is for still owes a spawn:
// none returned success yet and the attempts are below resumeRestepAttemptCap.
func resumeRestepOwed(spawned bool, attempts int) bool {
	return !spawned && attempts < resumeRestepAttemptCap
}

// resumeRestep re-steps a failed child once per stop when deps.ResumeStop marks its status.
// Such a status records a loop lym ended for the run's next driver.
// A status file written again at the same halt is a new stop.
// It spawns unless the child's run lock or driver lock is held.
// A driver strand never holds it back: the bootstrap starts a driver or resumes a parked one, and refuses a working one.
// It spawns nothing while another machine owns the run,
// and a spawn refused as owned elsewhere holds the run for the owner.
// The interval between checks starts at the notice probe and doubles up to binaryRestepCeiling.
// A refused or failed spawn is retried at the next due check, at most resumeRestepAttemptCap times.
// A refusal because the driver has not parked or is busy is retried with no limit, since that driver clears on its own.
// It never fails the row.
// It reports whether a spawn returned success in this check, so the halted arm leaves the child to the driver it started.
// A nil deps.ResumeStop switches the re-step off.
func (p *innerRunProducer) resumeRestep(ctx context.Context, w *childWait) (bool, *waitEnd) {
	status := w.status
	if status.State != shedengine.StateFailed || p.deps.ResumeStop == nil || !p.deps.ResumeStop(status) {
		p.resume = resumeRestepWatch{}
		return false, nil
	}
	if stop := restepStopKey(status); stop != p.resume.stop || !w.baseline.Equal(p.resume.written) {
		p.resume = resumeRestepWatch{stop: stop, written: w.baseline, interval: p.noticeProbe}
	}
	now := p.deps.Now()
	if !resumeRestepOwed(p.resume.spawned, p.resume.attempts) || p.ownedBy != "" || now.Before(p.resume.nextAt) {
		return false, nil
	}
	p.resume.nextAt = now.Add(p.resume.interval)
	p.resume.interval = min(2*p.resume.interval, binaryRestepCeiling)

	if p.driverLocksHeld(ctx) {
		return false, nil
	}

	logger.Info("battenshed: re-stepping the failed child whose loop lym ended for its next driver", "producer", p.name, "slug", p.slug, "stop", p.resume.stop)
	spawnErr := p.deps.Spawn(ctx)
	logger.Info("battenshed: inner shed run wait complete", "producer", p.name, "slug", p.slug)
	if spawnErr != nil {
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return false, hardEnd(cerr)
		}
		if owner, owned := spawnOwnedElsewhere(spawnErr); owned {
			p.ownedElsewhere(ctx, w, owner, "")
			return false, nil
		}
		notParked, busy := errors.Is(spawnErr, ErrChildNotParked), errors.Is(spawnErr, ErrChildDriverBusy)
		if !notParked && !busy {
			p.resume.attempts++
		}
		logger.Warn("battenshed: the failed child's resume re-step was refused; retrying at the next due check", "producer", p.name, "slug", p.slug, "attempt", p.resume.attempts, "cap", resumeRestepAttemptCap, "refused_as_not_parked", notParked, "refused_as_busy", busy, "error", spawnErr)
		return false, nil
	}
	p.resume.spawned = true
	recordSpawnConfirmed(p.name, p.slug, p.scratchDir, SpawnConfirmedFile(p.scratchDir, p.name))
	p.reportState(w, "inner shed run failed where lym ended its loop for the run's next driver; it was re-stepped and this run keeps watching")
	return true, nil
}
