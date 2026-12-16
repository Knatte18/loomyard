// runstall.go reads the stalls a running run stands in while its driver works:
// every agent idle with no recorded wait, a gate hold or a verify past its budget, and a row past its usual time.
// It also holds the declared wait that keeps the slow stalls off, and the timing medians the row bound comes from.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
)

// The row-overrun bound is overrunFactor times the median per-run time of the phase holding the row.
// It is never under overrunFloor.
// A phase with fewer than overrunSampleMin landed runs in the timingWindow takes overrunFallback.
// So do a recipe with no phases and a row no phase holds.
const (
	overrunFactor    = 3
	overrunFloor     = 60 * time.Minute
	overrunSampleMin = 5
	overrunFallback  = 180 * time.Minute
)

// timingWindow is how far back from its computation the timing medians reach over the landed runs.
const timingWindow = 30 * 24 * time.Hour

// timingMediansMaxAge is the age at which the kept timing medians are computed again.
const timingMediansMaxAge = 6 * time.Hour

// timingMediansRetry is the shortest gap after a failed computation of the timing medians before the next try.
// The computation reads the hub's whole run archive.
const timingMediansRetry = 30 * time.Minute

// VerifyReading is the running verify of a run's task worktree, read from its verify marker.
type VerifyReading struct {
	// Started is when the verify started.
	Started time.Time
	// PID is the process that holds the marker.
	PID int
}

// PhaseMedianReading is the median per-run time of one phase of a recipe, over the landed runs of a window.
type PhaseMedianReading struct {
	// Seconds is the median per-run seconds of the phase, machine sleep removed; zero when no run holds the phase.
	Seconds int64 `json:"seconds"`
	// Runs is the count of landed runs the median is taken over.
	Runs int `json:"runs"`
}

// TimingMediansState is the timing medians the dobby computed last, kept in the state record,
// so a restarted dobby reads no run archive until they are timingMediansMaxAge old.
type TimingMediansState struct {
	// ComputedAt is when they were computed.
	ComputedAt time.Time `json:"computed_at"`
	// Phases maps each recipe, then each of its phases, to its median.
	Phases map[string]map[string]PhaseMedianReading `json:"phases,omitempty"`
}

// RowSight is the row a running run's child stood at when the dobby first saw it there.
// The row-overrun stall measures how long the child has stood at it.
type RowSight struct {
	// Row and HistoryLen are the child's current producer and status history length.
	Row        string `json:"row,omitempty"`
	HistoryLen int    `json:"history_len,omitempty"`
	// Since is the child status's write time at that first sight.
	Since time.Time `json:"since,omitzero"`
}

// stallTick is what one probe tick's knock-off step reads once for every run.
type stallTick struct {
	config Config
	// sleeps are the machine sleeps the state record holds.
	sleeps []pauserecord.Interval
	// holds are the live gate holds by hold key, and holdsRead whether they read.
	holds     map[string][]GateHolder
	holdsRead bool
	// medians are the timing medians the state record keeps, nil when it keeps none.
	medians *TimingMediansState
}

// readStallHolds returns the live gate holds by hold key, and whether they read.
// A nil GateHolds.Holders or a beam.gate_hold_factor of 0 reads none and counts as read.
// A failed read is logged once per episode.
func (d *daemon) readStallHolds(config Config) (map[string][]GateHolder, bool) {
	if d.deps.GateHolds.Holders == nil || config.GateHoldFactor == 0 {
		return nil, true
	}
	holders, err := d.deps.GateHolds.Holders()
	if err != nil {
		d.knockOffFailures.Fail("|holders", "dobbyengine: the gate slot holders are unreadable; no gate stall this tick", "error", err)
		return nil, false
	}
	d.knockOffFailures.Recover("|holders", "dobbyengine: the gate slot holders read again for the gate stall")
	return holdsByKey(holders), true
}

// declaredWait reports whether the running run stands in a declared wait.
// A declared wait holds the idle and row-overrun stalls off.
// A wait is declared when the run is parked or its child runs at a wait-reminder row.
// A child running at one of KnockOff.AwaitRows declares one too.
// So does a child running at a row whose own records KnockOff.DeclaredWait reads as waiting.
// ok is false when KnockOff.DeclaredWait fails.
func (d *daemon) declaredWait(slug string, run RunView, child ChildReading) (waiting, ok bool) {
	if run.Run == runfsm.Parked {
		return true, true
	}
	if child.State != childStateRunning {
		return false, true
	}
	row := child.CurrentProducer
	if slices.Contains(d.deps.WaitReminders.Rows, row) || slices.Contains(d.deps.KnockOff.AwaitRows, row) {
		return true, true
	}
	if d.deps.KnockOff.DeclaredWait == nil {
		return false, true
	}
	waiting, err := d.deps.KnockOff.DeclaredWait(slug, row)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|declared-wait", "dobbyengine: the run's declared wait is unreadable; no idle or row-overrun chase", "slug", slug, "error", err)
		return false, false
	}
	d.knockOffFailures.Recover(slug+"|declared-wait", "dobbyengine: the run's declared wait reads again", "slug", slug)
	return waiting, true
}

// readRunningStalls returns the stalls the running child of run stands in at now, and the row sight it measures from.
// An idle stall opens when the quiet notice's condition holds this tick.
// A row-overrun stall opens when the row has stood past its bound and the run notices found the run not at work.
// A run is at work while a verify or gate process of the run is live, or while an agent is mid-turn.
// The time at the row still counts while the run is at work, so the stall opens on the first tick the work has ended.
// A row-overrun stall of the current row that was already chased is kept while the run is at work.
// Its kind is then returned as unread, so it is neither chased nor posted.
// A driver that reads dead leaves the work unjudged, which keeps the recorded row-overrun stall as a failed read does.
// A gate stall opens for each hold of the run past its bound.
// A verify stall opens for a running verify past beam.gate_hold_min.
// A declared wait holds the idle and row-overrun stalls off.
// A read that fails keeps the recorded stalls of the kinds it decides, and those kinds are returned as unread.
// A kept stall carries no detail, so the caller chases no stall of an unread kind.
// Each stall carries over the recorded one of its key.
// One with no record takes the child's row as its place, and counts from lifted when it began before lifted.
func (d *daemon) readRunningStalls(ctx context.Context, now time.Time, run RunView, child ChildReading, paused []pauserecord.Interval, recorded KnockOffState, tick stallTick, lifted time.Time) (stalls []StallState, sight RowSight, unread []string) {
	slug := run.Slug
	sight = recorded.Row
	if sight.Row != child.CurrentProducer || sight.HistoryLen != child.HistoryLen || sight.Since.IsZero() {
		sight = RowSight{Row: child.CurrentProducer, HistoryLen: child.HistoryLen, Since: child.Modified}
		if sight.Since.IsZero() {
			sight.Since = now
		}
	}
	var found []StallState
	keep := func(kinds ...string) {
		unread = append(unread, kinds...)
		for _, stall := range recorded.Stalls {
			if slices.Contains(kinds, stall.Kind) {
				found = append(found, liftStall(stall, now))
			}
		}
	}
	add := func(stall StallState) {
		detail := stall.detail
		if i := slices.IndexFunc(recorded.Stalls, func(held StallState) bool { return held.Kind == stall.Kind && held.Key == stall.Key }); i >= 0 {
			stall = liftStall(recorded.Stalls[i], now)
		} else {
			stall.Place = stallPlace(child)
			if lifted.After(stall.Since) {
				stall.LiftedAt = lifted
			}
		}
		stall.detail = detail
		found = append(found, stall)
	}

	if waiting, ok := d.declaredWait(slug, run, child); !ok {
		keep(stallKindIdle, stallKindOverrun)
	} else if !waiting {
		if idleSince, quiet := d.quietRuns[slug]; quiet {
			add(StallState{
				Key: fmt.Sprintf("idle-%s-%d", child.CurrentProducer, idleSince.Unix()), Kind: stallKindIdle, Row: child.CurrentProducer, Since: now,
				detail: idleSince.UTC().Format(time.RFC3339),
			})
		} else if d.unreadQuiet[slug] {
			keep(stallKindIdle)
		}
		stood := pauserecord.AwakeSince(sight.Since, now, tick.sleeps, paused)
		key := fmt.Sprintf("overrun-%s-%d", child.CurrentProducer, child.HistoryLen)
		switch {
		case d.unreadQuiet[slug] || d.unjudgedWork[slug]:
			keep(stallKindOverrun)
		case d.atWorkRuns[slug]:
			// Dropping a chased stall here would reopen it unchased once the work ends.
			// One not yet chased is dropped, so its chase interval counts anew.
			// A kept one is neither chased again nor posted while the run is at work.
			if i := slices.IndexFunc(recorded.Stalls, func(held StallState) bool { return held.Key == key && !held.ChasedAt.IsZero() }); i >= 0 {
				found = append(found, liftStall(recorded.Stalls[i], now))
				unread = append(unread, stallKindOverrun)
			}
		case stood >= overrunFloor:
			if bound := d.overrunBound(ctx, now, child.Recipe, child.CurrentProducer, tick.medians); stood >= bound {
				add(StallState{
					Key: key, Kind: stallKindOverrun, Row: child.CurrentProducer, Since: now,
					detail: fmt.Sprintf("since %s, %d minutes of awake time, past its bound of %d minutes", sight.Since.UTC().Format(time.RFC3339), int(stood.Minutes()), int(bound.Minutes())),
				})
			}
		}
	}

	if !tick.holdsRead {
		keep(stallKindGate)
	} else if len(tick.holds) > 0 {
		d.readGateStalls(now, slug, child, tick, add, keep)
	}
	d.readVerifyStall(now, slug, child, tick, add, keep)
	return found, sight, unread
}

// readGateStalls adds a gate stall for each hold under the task worktree of slug that is past its bound.
// The stall begins at the hold's start, and its detail names the hold and its processes as the gate-hold notice does.
// A task worktree that does not resolve adds none and keeps the recorded gate stalls.
func (d *daemon) readGateStalls(now time.Time, slug string, child ChildReading, tick stallTick, add func(StallState), keep func(kinds ...string)) {
	worktree, err := d.deps.GateHolds.TaskWorktree(slug)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|worktree", "dobbyengine: the run's task worktree does not resolve; no gate stall for it", "slug", slug, "error", err)
		keep(stallKindGate)
		return
	}
	d.knockOffFailures.Recover(slug+"|worktree", "dobbyengine: the run's task worktree resolves again for the gate stall", "slug", slug)
	for _, key := range slices.Sorted(maps.Keys(tick.holds)) {
		hold := tick.holds[key]
		if !underWorktree(hold[0].Worktree, worktree) {
			continue
		}
		bound := gateHoldBound(tick.config, hold)
		if pauserecord.AwakeSince(gateHoldStart(hold), now, tick.sleeps) < bound {
			continue
		}
		tree, marked := d.gateHoldProcesses(slug, hold)
		add(StallState{
			Key: gateStallKey(key), Kind: stallKindGate, Row: child.CurrentProducer, Since: gateHoldStart(hold),
			detail: gateHoldFacts(hold, bound, tree, marked),
		})
	}
}

// readVerifyStall adds a verify stall when the task worktree of slug runs a verify past beam.gate_hold_min of awake time.
// A nil KnockOff.VerifyMarker reads none; a failed read keeps the recorded verify stall.
func (d *daemon) readVerifyStall(now time.Time, slug string, child ChildReading, tick stallTick, add func(StallState), keep func(kinds ...string)) {
	if d.deps.KnockOff.VerifyMarker == nil {
		return
	}
	verify, running, err := d.deps.KnockOff.VerifyMarker(slug)
	if err != nil {
		d.knockOffFailures.Fail(slug+"|verify", "dobbyengine: the run's verify marker is unreadable; no verify chase", "slug", slug, "error", err)
		keep(stallKindVerify)
		return
	}
	d.knockOffFailures.Recover(slug+"|verify", "dobbyengine: the run's verify marker reads again", "slug", slug)
	bound := time.Duration(tick.config.GateHoldMin) * time.Minute
	if !running || pauserecord.AwakeSince(verify.Started, now, tick.sleeps) < bound {
		return
	}
	add(StallState{
		Key: fmt.Sprintf("verify-%d-%d", verify.PID, verify.Started.Unix()), Kind: stallKindVerify, Row: child.CurrentProducer, Since: verify.Started,
		detail: fmt.Sprintf("the verify of the run's tree has run since %s, past %s of %d minutes; holder pid %d",
			verify.Started.UTC().Format(time.RFC3339), keyName(gateHoldMinKey), tick.config.GateHoldMin, verify.PID),
	})
}

// overrunBound returns how long a child of recipe may stand at row before its row-overrun stall.
// It is overrunFactor times the median of the phase holding the row, never under overrunFloor.
// It is overrunFallback when no median of enough landed runs reads.
func (d *daemon) overrunBound(ctx context.Context, now time.Time, recipe, row string, kept *TimingMediansState) time.Duration {
	if d.deps.KnockOff.RowPhase == nil {
		return overrunFallback
	}
	phase, held := d.deps.KnockOff.RowPhase(recipe, row)
	if !held {
		return overrunFallback
	}
	median, found := d.timingMedians(ctx, now, kept)[recipe][phase]
	if !found || median.Runs < overrunSampleMin {
		return overrunFallback
	}
	return max(overrunFactor*time.Duration(median.Seconds)*time.Second, overrunFloor)
}

// timingMedians returns the timing medians to bound a row with at now, nil when none reads.
// It uses the medians this process holds, else the ones the state record keeps, while they are under timingMediansMaxAge.
// Older ones are computed again through KnockOff.TimingMedians over timingWindow and written to the state record.
// A failed computation keeps the older medians and waits timingMediansRetry before the next try.
func (d *daemon) timingMedians(ctx context.Context, now time.Time, kept *TimingMediansState) map[string]map[string]PhaseMedianReading {
	current := d.medians
	if current == nil {
		current = kept
	}
	var phases map[string]map[string]PhaseMedianReading
	if current != nil {
		phases = current.Phases
		if now.Sub(current.ComputedAt) < timingMediansMaxAge {
			return phases
		}
	}
	if d.deps.KnockOff.TimingMedians == nil || (!d.mediansTried.IsZero() && now.Sub(d.mediansTried) < timingMediansRetry) {
		return phases
	}
	d.mediansTried = now
	computed, err := d.deps.KnockOff.TimingMedians(ctx, now.Add(-timingWindow))
	if err != nil {
		d.knockOffFailures.Fail("|medians", "dobbyengine: the timing medians did not compute; the row bound keeps the earlier ones", "error", err)
		return phases
	}
	d.knockOffFailures.Recover("|medians", "dobbyengine: the timing medians compute again")
	d.medians = &TimingMediansState{ComputedAt: now, Phases: computed}
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		s.TimingMedians = d.medians
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the timing medians could not be recorded", "error", err)
	}
	return computed
}

// gateStallKey returns the key of the gate stall of the hold whose key is holdKey.
func gateStallKey(holdKey string) string {
	return "gate-" + holdKey
}

// slowKind reports whether a stall of kind is slowness alone: an idle or a row-overrun stall.
// A chased one covers only another such stall.
func slowKind(kind string) bool {
	return kind == stallKindIdle || kind == stallKindOverrun
}
