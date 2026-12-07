// gatewaits.go lets a run's deadline leave out the time its session spent waiting on gate calls of its own.

package shuttleengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// gateWaitReader returns the spans inside the window from to in which a session waited on a gate call of its own.
// Its strand argument names the session's strand.
type gateWaitReader func(strand string, from, to time.Time) []pauserecord.Interval

// SetGateWaits sets how a run reads the spans in which its session waited on a gate call of its own.
// Wait leaves those spans out of the run deadline as it leaves out paused time,
// so a session whose turns go to waiting on long gate runs is not stopped for the wait.
// read gets the run's strand name and the window from the run's creation to now.
// A nil read, the default, leaves no span out.
func (r *Runner) SetGateWaits(read func(strand string, from, to time.Time) []pauserecord.Interval) {
	r.gateWaits = read
}

// HasGateWaits reports whether the runner was told how to read gate waits.
func (r *Runner) HasGateWaits() bool {
	return r.gateWaits != nil
}

// WaitedWithin returns how long the run recorded in rs waited inside the window from to.
// It counts waits at usage limits and on gate calls of the run's session, and overlapping waits once.
// A caller that bounds a run by a timeout of its own leaves this time out of it.
func (r *Runner) WaitedWithin(rs RunState, from, to time.Time) time.Duration {
	waits := rs.usageLimitIntervals()
	if r.gateWaits != nil {
		waits = append(waits, r.gateWaits(rs.StrandName, from, to)...)
	}
	return pauserecord.Excluded(waits, from, to)
}

// gateWaitSpans returns the spans the runner's reader reports for the run's strand from the run's creation to now.
// It returns none when the runner has no reader.
func (run *Run) gateWaitSpans(now time.Time) []pauserecord.Interval {
	if run.runner.gateWaits == nil {
		return nil
	}
	run.recordMu.Lock()
	strand := run.state.StrandName
	run.recordMu.Unlock()
	return run.runner.gateWaits(strand, run.createdAt, now)
}
