// usagelimitwait.go holds a run's wait at a usage limit that its engine's account switch did not move it past.
// The wait holds the limited turn end uncounted until the limit's reset, capped, and then sends the turn again once.
// Each wait is kept in the run's record.
// A caller that bounds the run by a deadline of its own can thus extend it by the wait.

package shuttleengine

import (
	"bytes"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// UsageLimitFallback is how long a usage limit whose message states no reset is taken to last.
const UsageLimitFallback = 30 * time.Minute

// usageLimitWaitCap is the longest a wait lasts past the reading of its limit.
// It is the length of the provider's longest usage window.
// A stated reset is parsed with no cap, and a dated one may resolve into the next year.
const usageLimitWaitCap = 7 * 24 * time.Hour

// usageLimitResumeLine is the line a session gets once the usage limit it waited out has reset.
const usageLimitResumeLine = "[lym] Your usage limit has reset. Carry on with your task where you stopped."

// UsageLimitWait is one wait of a run at a usage limit, as the run's record keeps it.
type UsageLimitWait struct {
	// Start is when the run read the limited turn end.
	Start time.Time `json:"start"`
	// End is the limit's capped reset while the wait lasts, and the time the wait ended once it ended.
	End time.Time `json:"end"`
	// Offset is the events-file offset just past the limited turn end's line.
	Offset int64 `json:"offset"`
	// Ended is true once the turn was sent again, or the session took up another turn first.
	Ended bool `json:"ended,omitempty"`
}

// UsageLimitWaitWithin returns how long the usage-limit waits rs records cover inside the window from to.
// A wait still running counts up to to.
func (rs RunState) UsageLimitWaitWithin(from, to time.Time) time.Duration {
	return pauserecord.Excluded(rs.usageLimitIntervals(), from, to)
}

// usageLimitWaitOpenEnd is the end of an unended wait's interval, so a window clips the wait at its own end.
var usageLimitWaitOpenEnd = time.Date(9999, time.January, 1, 0, 0, 0, 0, time.UTC)

// interval returns the span wait covers: from its start to its end, or for an unended wait to no end.
func (wait UsageLimitWait) interval() pauserecord.Interval {
	if !wait.Ended {
		return pauserecord.Interval{Start: wait.Start, End: usageLimitWaitOpenEnd}
	}
	return pauserecord.Interval{Start: wait.Start, End: wait.End}
}

// usageLimitIntervals returns the span of each usage-limit wait rs records.
func (rs RunState) usageLimitIntervals() []pauserecord.Interval {
	intervals := make([]pauserecord.Interval, len(rs.UsageLimitWaits))
	for i, wait := range rs.UsageLimitWaits {
		intervals[i] = wait.interval()
	}
	return intervals
}

// usageLimitWaitAt returns the wait rs records for the turn end whose line ends at offset.
func (rs RunState) usageLimitWaitAt(offset int64) (UsageLimitWait, bool) {
	for _, wait := range rs.UsageLimitWaits {
		if wait.Offset == offset {
			return wait, true
		}
	}
	return UsageLimitWait{}, false
}

// usageLimitWaitEnd returns when the wait at the usage limit that ended turnEnd ends, the limit read at readAt.
// That is the reset the engine reads from the limit, or UsageLimitFallback after readAt when it reads none.
// It is never later than usageLimitWaitCap after readAt.
func usageLimitWaitEnd(engine Engine, turnEnd Event, readAt time.Time) time.Time {
	var end time.Time
	if reader, ok := engine.(ActivityReader); ok {
		end = reader.TurnEndActivity(turnEnd).UsageLimit.ResetsAt
	}
	if end.IsZero() {
		end = readAt.Add(UsageLimitFallback)
	}
	if limit := readAt.Add(usageLimitWaitCap); end.After(limit) {
		return limit
	}
	return end
}

// endUsageLimitWait returns waits with the wait whose turn end's line ends at offset ended at now.
func endUsageLimitWait(waits []UsageLimitWait, offset int64, now time.Time) []UsageLimitWait {
	for i := range waits {
		if waits[i].Offset == offset && !waits[i].Ended {
			waits[i].End, waits[i].Ended = now, true
		}
	}
	return waits
}

// endOrAppendUsageLimitWait returns waits with the wait at ended's offset ended.
// A list that holds none at that offset gets ended appended.
func endOrAppendUsageLimitWait(waits []UsageLimitWait, ended UsageLimitWait) []UsageLimitWait {
	for i := range waits {
		if waits[i].Offset == ended.Offset {
			return endUsageLimitWait(waits, ended.Offset, ended.End)
		}
	}
	return append(waits, ended)
}

// beginUsageLimitWait starts the run's wait at the usage limit that ended turnEnd, whose line ends at offset.
// The wait is kept in the run's record before the run holds it.
// A record that cannot be written is logged and the run still waits:
// the run's own deadline still counts the wait, and callers that read the record miss it.
func (run *Run) beginUsageLimitWait(turnEnd Event, offset int64) {
	now := run.clock.Now()
	wait := UsageLimitWait{Start: now, End: usageLimitWaitEnd(run.engine, turnEnd, now), Offset: offset}
	stopped, err := run.updateRelaunchRecord(func(rs *RunState) {
		run.foldUnrecordedUsageWaits(rs)
		rs.UsageLimitWaits = append(rs.UsageLimitWaits, wait)
	})
	if err != nil {
		logger.Warn("shuttle: record the wait at a usage limit failed; the run waits, and a caller's own deadline does not count the wait", "strandGUID", run.state.StrandGUID, "error", err)
	} else if !stopped {
		run.clearUnrecordedUsageWaits()
	}
	run.usageWait = &wait
	logger.Info("shuttle: waiting out a usage limit no account switch took", "strandGUID", run.state.StrandGUID, "until", wait.End)
}

// finishUsageLimitWait ends the run's wait at now and records its end; it returns how long the wait lasted.
// A wait the record never took is recorded as an ended wait, so the run's own deadline keeps counting it.
func (run *Run) finishUsageLimitWait() time.Duration {
	wait := run.usageWait
	run.usageWait = nil
	now := run.clock.Now()
	ended := UsageLimitWait{Start: wait.Start, End: now, Offset: wait.Offset, Ended: true}
	stopped, err := run.updateRelaunchRecord(func(rs *RunState) {
		run.foldUnrecordedUsageWaits(rs)
		rs.UsageLimitWaits = endOrAppendUsageLimitWait(rs.UsageLimitWaits, ended)
	})
	if err != nil {
		logger.Warn("shuttle: record the end of the wait at a usage limit failed", "strandGUID", run.state.StrandGUID, "error", err)
		// The handle's copy shows the wait ended, so the run's own deadline keeps counting its interval.
		// A later write reloads the handle's copy from the record, so the run keeps the ended wait apart as well.
		run.recordMu.Lock()
		run.state.UsageLimitWaits = endOrAppendUsageLimitWait(run.state.UsageLimitWaits, ended)
		run.unrecordedUsageWaits = append(run.unrecordedUsageWaits, ended)
		run.recordMu.Unlock()
	} else if !stopped {
		run.clearUnrecordedUsageWaits()
	}
	return now.Sub(wait.Start)
}

// foldUnrecordedUsageWaits ends or appends in rs each wait the run holds that the record never took.
// The caller holds run.recordMu.
func (run *Run) foldUnrecordedUsageWaits(rs *RunState) {
	for _, ended := range run.unrecordedUsageWaits {
		rs.UsageLimitWaits = endOrAppendUsageLimitWait(rs.UsageLimitWaits, ended)
	}
}

// clearUnrecordedUsageWaits drops the waits the run held apart, once a write carried them to the record.
func (run *Run) clearUnrecordedUsageWaits() {
	run.recordMu.Lock()
	run.unrecordedUsageWaits = nil
	run.recordMu.Unlock()
}

// restoreUsageLimitWait reads the run's waits at usage limits from its record, at the entry of a Wait.
// Every turn end a wait took is handled, so the API-error re-send never counts it.
// A wait the record holds unended goes on.
func (run *Run) restoreUsageLimitWait() {
	run.usageWait = nil
	run.recordMu.Lock()
	defer run.recordMu.Unlock()
	for _, wait := range run.state.UsageLimitWaits {
		run.apiErrors.handledOffset = max(run.apiErrors.handledOffset, wait.Offset)
		if !wait.Ended {
			unended := wait
			run.usageWait = &unended
		}
	}
}

// endUsageLimitWaitAtTurnStart ends the run's wait at a usage limit once a turn start was read past the limited turn end.
// The session took up a turn already, so nothing is sent.
// It reports whether it ended the wait.
func (run *Run) endUsageLimitWaitAtTurnStart() bool {
	if run.usageWait == nil || !run.turnStartRead {
		return false
	}
	waited := run.finishUsageLimitWait()
	logger.Info("shuttle: the session took up a turn during the wait at a usage limit; the wait ends", "strandGUID", run.state.StrandGUID, "waited", waited)
	return true
}

// advanceUsageLimitWait moves the run's wait at a usage limit on by one tick of Wait; it does nothing when no wait runs.
// A turn start read past the limited turn end ends the wait with no send.
// Otherwise, once the wait's end has passed and no pause covers the run, it sends the turn again.
// The send carries usageLimitResumeLine, and the wait ends.
// A send that fails is tried again on a later tick.
func (run *Run) advanceUsageLimitWait() {
	wait := run.usageWait
	if wait == nil {
		return
	}
	if run.endUsageLimitWaitAtTurnStart() {
		return
	}
	if run.covered || run.clock.Now().Before(wait.End) {
		return
	}
	if err := run.sendWithin(usageLimitResumeLine); err != nil {
		run.failures.Fail("usage-limit re-send", "shuttle: re-send after a usage limit's reset not delivered, retrying on a later tick", "strandGUID", run.state.StrandGUID, "error", err)
		return
	}
	run.failures.Recover("usage-limit re-send", "shuttle: re-send after a usage limit's reset delivered again", "strandGUID", run.state.StrandGUID)
	waited := run.finishUsageLimitWait()
	logger.Info("shuttle: re-sent the turn a usage limit ended, once its reset passed", "strandGUID", run.state.StrandGUID, "waited", waited)
}

// UsageLimitWaitWithin returns how long the run of strand guid waited at usage limits inside the window from to.
// A wait still running counts up to to.
// It is the time a caller that bounds the run by a deadline of its own extends that deadline by.
func (r *Runner) UsageLimitWaitWithin(guid string, from, to time.Time) (time.Duration, error) {
	if r.toldErr != nil {
		return 0, r.toldErr
	}
	state, _, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return 0, fmt.Errorf("shuttle: read the usage-limit waits of strand %q: %w", guid, err)
	}
	return state.UsageLimitWaitWithin(from, to), nil
}

// HoldAtUsageLimit waits out the usage limit that ended turnEnd, for a run of strand guid that no Wait awaits.
// It reports whether the run is held: the caller then reads its turn end as no end of the run's work.
// The first call for a turn end asks the engine's account switch.
// When the switch answers false, the run's record keeps a wait that ends at the limit's capped reset, as a Wait's would.
// Later calls for that turn end ask nothing.
// Once the wait's end has passed, the first of them sends the turn again and ends the wait.
// A send that fails is logged and tried again on the next call.
// The turn end stays held after the send, as the session's next turn is awaited.
// It reports false, and holds nothing, for a turn end the engine reads as no usage limit.
// It does the same for a turn end whose line the events file lacks.
// It reports false too for an engine with no account switch, and for a switch that moved the worktree or failed;
// a failed switch also returns its error, and so does a wait the record cannot take.
// A record that cannot take the end of a wait the send ended leaves the turn end held, and the next call sends again.
func (r *Runner) HoldAtUsageLimit(guid string, turnEnd Event) (bool, error) {
	if r.toldErr != nil {
		return false, r.toldErr
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return false, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	engine, _, err := r.engineFor(state)
	if err != nil {
		return false, err
	}
	reader, reads := engine.(UsageLimitReader)
	if !reads || !reader.TurnEndUsageLimited(turnEnd) {
		return false, nil
	}
	offset, found, err := turnEndLineEnd(state.EventsPath, turnEnd.Raw)
	if err != nil || !found {
		return false, err
	}
	now := r.clock.Now()
	wait, recorded := state.usageLimitWaitAt(offset)
	if !recorded {
		switcher, switches := engine.(AccountSwitcher)
		if !switches {
			return false, nil
		}
		relaunch, err := switcher.SwitchAccount(runDir, turnEnd)
		if err != nil || relaunch {
			return false, err
		}
		wait = UsageLimitWait{Start: now, End: usageLimitWaitEnd(engine, turnEnd, now), Offset: offset}
		if err := updateUsageLimitWaits(runDir, func(waits []UsageLimitWait) []UsageLimitWait { return append(waits, wait) }); err != nil {
			return false, fmt.Errorf("shuttle: record the wait at a usage limit of strand %q: %w", guid, err)
		}
		logger.Info("shuttle: waiting out a usage limit no account switch took", "strandGUID", guid, "until", wait.End)
		return true, nil
	}
	if wait.Ended || now.Before(wait.End) {
		return true, nil
	}
	if err := r.Send(guid, usageLimitResumeLine); err != nil {
		logger.Warn("shuttle: re-send after a usage limit's reset not delivered, retrying on the next call", "strandGUID", guid, "error", err)
		return true, nil
	}
	logger.Info("shuttle: re-sent the turn a usage limit ended, once its reset passed", "strandGUID", guid, "waited", now.Sub(wait.Start))
	if err := updateUsageLimitWaits(runDir, func(waits []UsageLimitWait) []UsageLimitWait { return endUsageLimitWait(waits, offset, now) }); err != nil {
		logger.Warn("shuttle: record the end of the wait at a usage limit failed; the next call finds it unended", "strandGUID", guid, "error", err)
	}
	return true, nil
}

// updateUsageLimitWaits rewrites the usage-limit waits of the record in runDir through change, under the record's lock.
// A terminal record is left as it is.
func updateUsageLimitWaits(runDir string, change func([]UsageLimitWait) []UsageLimitWait) error {
	return updateRunState(runDir, func(rs RunState, found bool) (RunState, error) {
		if !found || isTerminalOutcome(rs.Outcome) {
			return rs, errLeaveRunRecord
		}
		rs.UsageLimitWaits = change(rs.UsageLimitWaits)
		return rs, nil
	})
}

// turnEndLineEnd returns the offset just past the newest line of the events file at path that holds raw.
// found is false when no line holds it.
func turnEndLineEnd(path string, raw []byte) (offset int64, found bool, err error) {
	if len(raw) == 0 {
		return 0, false, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false, fmt.Errorf("shuttle: read the events file %s: %w", path, err)
	}
	at := bytes.LastIndex(data, raw)
	if at < 0 {
		return 0, false, nil
	}
	end := at + len(raw)
	if newline := bytes.IndexByte(data[end:], '\n'); newline >= 0 {
		end += newline + 1
	}
	return int64(end), true, nil
}
