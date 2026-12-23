// pausedruns.go gives each run paused before the dobby process started its session and window back.
// The panes of such a run are gone when the machine or its tmux server restarted.
// No pass runs before the pause lifts.

package dobbyengine

import (
	"context"
	"time"
)

// awaitsLift reports whether run is a paused run of this machine that nothing drives and that has its pair here.
// A parked run, one an adopt hold holds and one that ended are none.
func awaitsLift(run RunView, inFlight bool) bool {
	if !run.Covered || !run.PairPresent || run.EntryEnded || run.CancelMarker || parked(run) || drivenNoFurther(run) {
		return false
	}
	if run.OwnedElsewhere || run.HandOverMarked || run.BoltHeld {
		return false
	}
	return !resuming(run, inFlight)
}

// restorePausedRuns gives each run paused before this process started its session and window back, once each.
// A run whose pause began later is left out, and so is one that is no paused run awaiting its lift.
// A failed restore is logged once per episode and tried again on the next call.
// A nil Deps.RestorePaused restores nothing.
func (d *daemon) restorePausedRuns(ctx context.Context, now time.Time) {
	if d.deps.RestorePaused == nil {
		return
	}
	for _, run := range d.runs {
		_, inFlight := d.flights[run.Slug]
		pausedBeforeStart := !run.PausedSince.IsZero() && run.PausedSince.Before(d.started)
		if d.pausedSettled[run.Slug] || !pausedBeforeStart || !awaitsLift(run, inFlight) {
			continue
		}
		restored, err := d.deps.RestorePaused(ctx, run.Slug)
		if err != nil {
			d.pausedRestores.Fail(run.Slug, "dobbyengine: a paused run's session could not be restored; the next tick tries again", "slug", run.Slug, "error", err)
			continue
		}
		d.pausedRestores.Recover(run.Slug, "dobbyengine: a paused run's session is restored", "slug", run.Slug)
		d.pausedSettled[run.Slug] = true
		if restored {
			d.logLine(now, "restore paused "+run.Slug)
		}
	}
}
