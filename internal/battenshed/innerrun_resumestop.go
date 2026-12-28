// innerrun_resumestop.go implements the halted arm's resume re-step:
// a failed child whose loop lym ended for the run's next driver is re-stepped once per stop.
// Such a child may have no driver left to re-step it.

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
// It is stored between passes, so a changed JSON name loses it for a run in flight.
type resumeRestepWatch struct {
	// Stop is the stop key of the failed halt the re-step is for, empty while the child stands at no such halt.
	Stop string `json:"stop"`
	// Written is the child status file's modification time at that halt.
	// It tells apart two stops that leave the same stop key.
	Written time.Time `json:"written"`
	// Spawned reports that a spawn for this stop returned success.
	Spawned bool `json:"spawned"`
	// Attempts counts this stop's refused or failed spawns that count toward the cap.
	Attempts int `json:"attempts"`
	// Interval is the wait after the next check,
	// and NextAt is when that check is due.
	Interval time.Duration `json:"interval"`
	NextAt   time.Time     `json:"next_at"`
}

// resumeRestepOwed reports whether a stop the resume re-step is for still owes a spawn:
// none returned success yet and the attempts are below the cap.
func resumeRestepOwed(spawned bool, attempts int) bool {
	return !spawned && attempts < resumeRestepAttemptCap
}

// resumeRestep re-steps a failed child once per stop when deps.ResumeStop marks its status.
// Such a status records a loop lym ended for the run's next driver.
// A status file written again at the same halt is a new stop.
// It spawns unless the child's run lock or driver lock is held; a driver strand alone never holds it back.
// It spawns nothing while another machine owns the run,
// and a spawn refused as owned elsewhere holds the run for the owner.
// A refused or failed spawn is retried up to a cap, at intervals that double from the notice probe to a ceiling.
// A refusal because the driver has not parked or is busy is retried with no limit, since that driver clears on its own.
// It never fails the row.
// It reports whether a spawn returned success in this check, which leaves the child to the driver that spawn started.
// A nil deps.ResumeStop switches the re-step off.
func (p *innerRunProducer) resumeRestep(ctx context.Context, w *childWait) (bool, *waitEnd) {
	status := w.status
	if status.State != shedengine.StateFailed || p.deps.ResumeStop == nil || !p.deps.ResumeStop(status) {
		p.resume = resumeRestepWatch{}
		return false, nil
	}
	if stop := restepStopKey(status); stop != p.resume.Stop || !w.baseline.Equal(p.resume.Written) {
		p.resume = resumeRestepWatch{Stop: stop, Written: w.baseline, Interval: p.noticeProbe}
	}
	now := p.deps.Now()
	if !resumeRestepOwed(p.resume.Spawned, p.resume.Attempts) || p.ownedBy != "" || now.Before(p.resume.NextAt) {
		return false, nil
	}
	p.resume.NextAt = now.Add(p.resume.Interval)
	p.resume.Interval = min(2*p.resume.Interval, binaryRestepCeiling)

	if p.driverLocksHeld(ctx) {
		return false, nil
	}

	logger.Info("battenshed: re-stepping the failed child whose loop lym ended for its next driver", "producer", p.name, "slug", p.slug, "stop", p.resume.Stop)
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
			p.resume.Attempts++
		}
		logger.Warn("battenshed: the failed child's resume re-step was refused; retrying at the next due check", "producer", p.name, "slug", p.slug, "attempt", p.resume.Attempts, "cap", resumeRestepAttemptCap, "refused_as_not_parked", notParked, "refused_as_busy", busy, "error", spawnErr)
		return false, nil
	}
	p.resume.Spawned = true
	recordSpawnConfirmed(p.name, p.slug, p.scratchDir, SpawnConfirmedFile(p.scratchDir, p.name))
	p.reportState(w, "inner shed run failed where lym ended its loop for the run's next driver; it was re-stepped and this run keeps watching")
	return true, nil
}
