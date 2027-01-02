// restart.go holds the watcher's restarts of the orch's session.
// A usage limit moves it onto another account, and a refused resume starts it fresh.
// A session ended in its pane relaunches.

package orchengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// StrandPresence is what can be seen of the orch strand.
type StrandPresence int

const (
	// StrandDown means there is no live strand that a relaunch may replace:
	// the strand was removed, it is being removed or relaunched, or its pane left the session.
	StrandDown StrandPresence = iota
	// StrandExited means the strand's pane is present but its session ended in it, as when the operator leaves the session.
	StrandExited
	// StrandLive means the strand's pane runs its session.
	StrandLive
)

// exitRelaunchMinUptime is how long a session must have run before its end in its pane relaunches it.
// A session that ends sooner ends the watcher instead, so a session that cannot stay up never relaunches in a loop.
const exitRelaunchMinUptime = time.Minute

// ErrStopUnderWay reports that nothing was started because a stop of the hub or of the worktree is under way.
var ErrStopUnderWay = errors.New("orch: nothing is started while a stop is under way")

// OrchRestart holds the restarts a watcher may run over the orch's session.
// Each is given the watcher's current state and returns the state the watcher goes on with.
// That is the state it saved on the new strand.
// A restart whose strand was replaced or removed meanwhile launches nothing and returns the persisted state.
// After a failed restart there may be no strand to go on with.
// A restart refused with ErrStopUnderWay launched nothing and left the strand as it was, so it is asked for again.
// A resume asked for again keeps the account the usage limit already moved the run to.
// A restart of a session State.ExitRelaunch marks joins the exit note to a fresh launch's prompt and keeps the mark.
// A note that cannot be made is left out, and the restart goes on.
type OrchRestart struct {
	// Resume relaunches the orch's recorded session, under the account the worktree now resolves to.
	Resume func(State) (State, error)
	// Fresh launches the orch fresh, with no recorded session to resume.
	Fresh func(State) (State, error)
	// Exited relaunches the orch after its session ended in its pane, resuming that session where it can.
	// Its launch prompt tells the orch to tell the operator how to end the beam and the whole hub.
	Exited func(State) (State, error)

	// heldByStop reports whether the last restart asked for was refused with ErrStopUnderWay.
	heldByStop bool
}

// heldForStop reports whether err refuses a restart of the strand guid because a stop is under way.
// The first refusal in a row is logged.
func (r *OrchRestart) heldForStop(guid string, err error) bool {
	held := errors.Is(err, ErrStopUnderWay)
	if held && !r.heldByStop {
		logger.Info("orch: the orch is not started again while a stop is under way", "strandGUID", guid, "cause", err)
	}
	r.heldByStop = held
	return held
}

// WatchRestart tells the watcher the restarts it may run.
// A watcher never told one keeps the usage-limit wait, ignores a refused resume and ends when the session ends.
func (w *Watcher) WatchRestart(restart OrchRestart) {
	w.restart = &restart
}

// restartOnTurnEnd restarts the orch's session when its newest turn end calls for it.
// A usage-limited turn end resumes the session when its worktree switched to another account.
// Any other turn end starts the orch fresh when it is a refused resume's.
// A failure to tell whether a restart is called for is only logged, and restarts nothing.
// It reports whether a restart was asked for, and whether the watcher ends because the restart failed.
// A restart refused because a stop is under way does not end the watcher.
// A resume refused so records the account switch in st, which it saves, so no later limit of that session switches again.
// A failed restart records the exit reason in st, which it saves.
func (w *Watcher) restartOnTurnEnd(st State, limit shuttleengine.UsageLimit, turnEnd shuttleengine.Event) (restarted, ended bool, err error) {
	run, mode := w.restart.Fresh, "fresh"
	if limit.Limited {
		run, mode = w.restart.Resume, "resume"
	}
	if run == nil {
		return false, false, nil
	}
	var wanted bool
	var askErr error
	switch {
	case limit.Limited && st.LimitSwitched:
		wanted = true
	case limit.Limited:
		wanted, askErr = w.session.SwitchAccountOnLimit(st.Strand, turnEnd)
	default:
		wanted, askErr = w.session.RefusedResume(st.Strand, turnEnd)
	}
	if askErr != nil {
		logger.Warn("orch: asking whether the orch's session must restart failed", "strandGUID", st.Strand, "mode", mode, "cause", askErr)
		return false, false, nil
	}
	if !wanted {
		return false, false, nil
	}
	next, err := run(st)
	if w.restart.heldForStop(st.Strand, err) {
		if !limit.Limited {
			return true, false, nil
		}
		// The run's record names the next account by now, so a second switch would block that one.
		st.LimitSwitched = true
		return true, false, w.save(st)
	}
	if err != nil {
		logger.Warn("orch: restarting the orch's session failed; the watcher ends; way forward: run `lym beam start`",
			"strandGUID", st.Strand, "mode", mode, "cause", err)
		st.WatcherExit = fmt.Sprintf("restart failed: %v", err)
		return true, true, w.save(st)
	}
	if next.Strand == st.Strand {
		logger.Info("orch: the restart of the orch's session was dropped since its strand was replaced or removed", "mode", mode, "strandGUID", st.Strand)
		return true, false, nil
	}
	logger.Info("orch: the watcher follows the orch's strand after the restart", "mode", mode, "previousStrandGUID", st.Strand, "strandGUID", next.Strand)
	return true, false, nil
}

// strandNotLive handles a tick whose strand is not live, and reports whether the watcher ends.
// A strand that is down ends the watcher, as does an exited one when the watcher was told no Exited restart.
// An exited strand of a beam another machine now owns is not relaunched: the beam is stopped instead.
// Any other exited strand is relaunched, and the watcher follows the new strand.
// While a stop is under way nothing is relaunched and the watcher goes on.
// It asks again at its next tick, so the orch comes back when the stop dies.
// A session that ended too soon after its launch to be relaunched, or a failed relaunch, ends the watcher.
// Either records the exit reason in st, which it saves.
func (w *Watcher) strandNotLive(st State, presence StrandPresence) (done bool, err error) {
	if presence == StrandDown || w.restart == nil || w.restart.Exited == nil {
		st.WatcherExit = "strand gone"
		return true, w.save(st)
	}
	if done, err := w.ownerTick(st); done || err != nil {
		return done, err
	}
	if uptime := w.clock.Now().Sub(st.LaunchedAt); !st.LaunchedAt.IsZero() && uptime < exitRelaunchMinUptime {
		logger.Warn("orch: the orch's session ended too soon after its launch to relaunch it; the watcher ends; way forward: run `lym beam start`",
			"strandGUID", st.Strand, "uptime", uptime, "minUptime", exitRelaunchMinUptime)
		st.WatcherExit = fmt.Sprintf("session ended %s after its launch, too soon to relaunch", uptime.Round(time.Second))
		return true, w.save(st)
	}
	next, err := w.restart.Exited(st)
	if w.restart.heldForStop(st.Strand, err) {
		return false, nil
	}
	if err != nil {
		logger.Warn("orch: relaunching the orch after its session ended failed; the watcher ends; way forward: run `lym beam start`",
			"strandGUID", st.Strand, "cause", err)
		st.WatcherExit = fmt.Sprintf("relaunch after the session ended failed: %v", err)
		return true, w.save(st)
	}
	if next.Strand == st.Strand {
		logger.Info("orch: the relaunch of the orch's session was dropped since its strand was replaced or removed", "strandGUID", st.Strand)
		return false, nil
	}
	logger.Info("orch: the watcher follows the orch's strand after its session ended in its pane", "previousStrandGUID", st.Strand, "strandGUID", next.Strand)
	return false, nil
}
