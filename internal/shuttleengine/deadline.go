// deadline.go holds a run's deadline notice: once the run deadline is near, the parent gets one notice,
// and the session gets one typed line asking it to hand its work over.
// A deadline that later moves far out is warned about again.

package shuttleengine

import (
	"cmp"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// deadlineLineRetry is the least spacing between two attempts at the deadline line a session did not take.
// Each attempt may wait out the send-ready window, so a tighter spacing would hold off the wait loop's other checks.
const deadlineLineRetry = 30 * time.Second

// DeadlineNotice asks a run to warn its session and its parent before its deadline stops it.
// Its zero value is off.
type DeadlineNotice struct {
	// Lead is how long before the run deadline the warnings go out; zero turns them off.
	Lead time.Duration
	// LimitKey is the full name of the config key that sets the run's time limit, which the parent's notice names.
	// Empty names no key.
	LimitKey string
}

// deadlineWatch is the in-memory state of a run's deadline notice in one wait on the run.
type deadlineWatch struct {
	// noticed is true once the parent's notice was sent, or skipped for a runner with no notifier.
	noticed bool
	// typed is true once the session took the deadline line.
	typed bool
	// lastTry is the run clock's time the last attempt at the line ended; zero before the first.
	lastTry time.Time
	// warnedFor is the run deadline the warnings began for; zero before them.
	warnedFor time.Time
}

// deadlineParentNotice returns the single-line notice for the parent about the agent named strandName.
// The notice says that the agent is stopped in left, when its limit runs out.
// A non-empty limitKey is named as the setting that gives the fresh session of a resumed step more time.
func deadlineParentNotice(strandName string, left, limit time.Duration, limitKey string) string {
	notice := fmt.Sprintf("Shuttle notice: Agent %s reaches its %s time limit in %s and is then stopped with any work still in flight; "+
		"it is told to commit its work and write down its state now.", strandName, limit, left)
	if limitKey == "" {
		return notice
	}
	return notice + fmt.Sprintf(" The running session keeps its limit; raise %s before the stopped step is resumed to give the fresh session more time.", limitKey)
}

// deadlineSessionLine returns the one line that tells the session it is stopped at the time stopAt.
// It names a clock time, so a line the session takes late still reads true.
// The line asks the session to leave its work where a fresh session can take it over.
func deadlineSessionLine(stopAt time.Time) string {
	return fmt.Sprintf("[lym] This session is stopped at %s, when its time limit runs out, with whatever work is then still in flight. "+
		"Before then, commit the work that is done and write down the state of what still runs, such as each background shell and what it waits on, "+
		"where a fresh session that takes this work over will read it.", stopAt.Format("15:04:05 MST"))
}

// watchDeadline advances the deadline notice one tick.
// It acts once the run deadline is the spec's notice lead away or nearer.
// The parent gets one notice, and the session gets one typed line that says when it is stopped.
// A line the session does not take is tried again on a later tick, until the deadline.
// Each new attempt comes only after a minimum spacing from the end of the last one.
// It does nothing while a pause covers the run, since the pause moves the deadline out.
// A deadline moved out by more than the lead since the warnings began starts both warnings over.
// A runner with no notifier skips the parent's notice, and a notifier error is only logged.
// It never stops the session and never changes the run's outcome.
func (run *Run) watchDeadline() {
	watch := &run.deadlineNotice
	lead := run.spec.DeadlineNotice.Lead
	if lead <= 0 || run.covered {
		return
	}
	if watch.noticed && run.deadline.Sub(watch.warnedFor) > lead {
		*watch = deadlineWatch{}
	}
	if watch.typed {
		return
	}
	now := run.clock.Now()
	left := run.deadline.Sub(now)
	if left > lead || left <= 0 {
		return
	}
	// The line's clock time is counted from now with the same difference that stops the run.
	// After a machine sleep the wall reading of run.deadline can lie earlier than that stop.
	stopAt := now.Add(left)
	left = left.Round(time.Second)
	if !watch.noticed {
		watch.noticed = true
		watch.warnedFor = run.deadline
		if notify := run.runner.notifier; notify != nil {
			strandName := cmp.Or(run.record().StrandName, run.record().StrandGUID)
			if err := notify(deadlineParentNotice(strandName, left, run.spec.Timeout, run.spec.DeadlineNotice.LimitKey)); err != nil {
				logger.Warn("shuttle: deadline notice failed", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "error", err)
			}
		}
	}
	if !watch.lastTry.IsZero() && now.Sub(watch.lastTry) < deadlineLineRetry {
		return
	}
	err := run.sendWithin(deadlineSessionLine(stopAt))
	// The send can wait out the whole send-ready window, so the spacing counts from its end.
	watch.lastTry = run.clock.Now()
	if err != nil {
		logger.Info("shuttle: deadline line not sent, retrying on a later tick", "strandGUID", run.record().StrandGUID, "error", err)
		return
	}
	watch.typed = true
	logger.Info("shuttle: told the agent its deadline is near", "strandGUID", run.record().StrandGUID, "left", left)
}
