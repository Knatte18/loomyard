// restart.go holds the watcher's restarts of the orch's session.
// A usage limit moves it onto another account, and a refused resume starts it fresh.
// A session ended in its pane relaunches.

package orchengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// StrandPresence is what reed shows of the orch strand.
type StrandPresence int

const (
	// StrandDown means reed shows no live strand that a relaunch may replace:
	// the strand was removed, a caller is removing or relaunching it, or its pane left the session.
	StrandDown StrandPresence = iota
	// StrandExited means the strand's pane is present but its session ended in it, as when the operator leaves the session.
	StrandExited
	// StrandLive means the strand's pane runs its session.
	StrandLive
)

// exitRelaunchMinUptime is how long a session must have run before its end in its pane relaunches it.
// A session that ends sooner ends the watcher instead, so a session that cannot stay up never relaunches in a loop.
const exitRelaunchMinUptime = time.Minute

// OrchRestart holds the restarts a watcher may run over the orch's session.
// Each is given the watcher's current state and returns the state the watcher goes on with.
// That is the state it saved on the new strand.
// A restart whose strand was replaced or removed meanwhile launches nothing and returns the persisted state.
// A restart removes the old strand before it launches, so after a failed one there may be no strand to go on with.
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
}

// WatchRestart tells the watcher the restarts it may run.
// A watcher never told one keeps the usage-limit wait, ignores a refused resume and ends when the session ends.
func (w *Watcher) WatchRestart(restart OrchRestart) {
	w.restart = &restart
}

// restartOnTurnEnd restarts the orch's session when its newest turn end calls for it.
// A usage-limited turn end restarts through Resume when the session's worktree switched to another account.
// Any other turn end restarts through Fresh when the session reads it as a refused resume's.
// A failed answer from the session is logged and restarts nothing.
// It reports whether a restart ran, and whether the watcher ends because the restart failed.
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
	if limit.Limited {
		wanted, askErr = w.session.SwitchAccountOnLimit(st.Strand, turnEnd)
	} else {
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

// tentingCheckEvery is how often the watcher of an idle orch compares the session's confinement with the tenting switch.
const tentingCheckEvery = 30 * time.Second

// tentingCheck is the watcher's comparison of the orch's confinement with the tenting switch.
type tentingCheck struct {
	// next is when the next comparison is due; zero before the first.
	next time.Time
	// failures is the episode of failed comparisons, logged once per episode.
	failures logger.Episode
}

// restartOnTentingChange restarts the orch's session through Resume when the tenting switch changed since its launch.
// A session that runs without tenter so comes back inside it once the switch turns on, and the other way round.
// It compares at most once per tentingCheckEvery, and restarts only an idle session:
// a session in a turn is compared again once the turn ended.
// A failed comparison is logged once per episode, and it and a failed idle probe restart nothing.
// It reports whether a restart ran, and whether the watcher ends because the restart failed.
// A failed restart records the exit reason in st, which it saves.
func (w *Watcher) restartOnTentingChange(st State, now time.Time) (restarted, ended bool, err error) {
	if w.restart == nil || w.restart.Resume == nil || now.Before(w.tenting.next) {
		return false, false, nil
	}
	w.tenting.next = now.Add(tentingCheckEvery)
	changed, err := w.session.TentingChanged(st.Strand)
	if err != nil {
		w.tenting.failures.Fail("orch: comparing the orch's confinement with the tenting switch failed", "strandGUID", st.Strand, "cause", err)
		return false, false, nil
	}
	w.tenting.failures.Recover("orch: the orch's confinement compares with the tenting switch again", "strandGUID", st.Strand)
	if !changed {
		return false, false, nil
	}
	probe, err := w.session.SessionIdle(st.Strand)
	if err != nil || !probe.Idle {
		logger.Debug("orch: the restart for the tenting switch waits for an idle orch", "strandGUID", st.Strand, "cause", err)
		return false, false, nil
	}
	logger.Info("orch: restarting the orch's session to apply a change of the tenting switch", "strandGUID", st.Strand)
	next, err := w.restart.Resume(st)
	if err != nil {
		logger.Warn("orch: restarting the orch's session for the tenting switch failed; the watcher ends; way forward: run `lym beam start`",
			"strandGUID", st.Strand, "cause", err)
		st.WatcherExit = fmt.Sprintf("restart for the tenting switch failed: %v", err)
		return true, true, w.save(st)
	}
	if next.Strand == st.Strand {
		logger.Info("orch: the restart for the tenting switch was dropped since its strand was replaced or removed", "strandGUID", st.Strand)
	}
	return true, false, nil
}

// strandNotLive handles a tick whose strand is not live, and reports whether the watcher ends.
// A strand that is down ends the watcher, as does an exited one when the watcher was told no Exited restart.
// An exited strand first gets the owner check, which stops a beam another machine now owns instead.
// It is then relaunched through OrchRestart.Exited, and the next tick follows the new strand.
// A session that ended within exitRelaunchMinUptime of its launch, or a failed relaunch, ends the watcher.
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
