// tentingrestart.go restarts a running session when the tenting switch changed since its launch.
// A session that runs without tenter is resumed inside it once the switch turns on, and the other way once it turns off.
// A change between off and shim restarts no session: the git shim reaches a session at its next launch or revival.
// A session is restarted only while it is idle, so a turn in progress ends first.
// A restart for the switch first passes the check of the launch it would get, so that check's refusal ends no session.

package shuttleengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// tentingCheckEvery is how often a waiting run compares its session's confinement with the tenting switch.
const tentingCheckEvery = 30 * time.Second

// tentingWatch is a waiting run's comparison of its session's confinement with the tenting switch.
type tentingWatch struct {
	// nextCheck is when the next comparison is due; zero before the first.
	nextCheck time.Time
	// failures is the episode of failed reads of the switch, logged once per episode.
	failures logger.Episode
	// refusals is the episode of restarts that the check of the next launch refused, logged once per episode.
	refusals logger.Episode
	// refusalNoticed is whether the refusal episode under way was already noticed to the run's parent.
	refusalNoticed bool
	// unresumableLogged is whether the run was already logged as one whose session cannot be resumed.
	unresumableLogged bool
}

// tentingRestartLine returns the first turn of a session restarted to apply a change of the tenting switch.
func tentingRestartLine() string {
	return "[lym] Your session was restarted to apply a change of " + keyName(TentingKey) +
		", which starts sessions inside or outside tenter's confinement. Nothing else changed: " +
		"carry on with your task where you stopped, and keep waiting for anything you were waiting for."
}

// tentingTenter answers the path of the tenter a session launched now would run inside, "" when it would run outside:
// tenting is on, with the switch as the config's layers hold it now, and a tenter is found.
func (r *Runner) tentingTenter() (string, error) {
	on, err := r.cfg.tentingNow()
	if err != nil || r.tenter.state(on) != TentingOn {
		return "", err
	}
	return r.tenter.look(), nil
}

// TentingChanged reports whether the session of the strand guid runs inside tenter where a launch now would not.
// It also reports a session outside tenter where a launch now would run inside.
// It reads the run's record and the tenting switch as the config's layers hold it now.
// A launch of a run whose record keeps it outside tenter would run outside, whatever the switch says.
// A session that would move inside tenter first gets a check start of tenter.
// It probes the paths lym guards, with the engine's paths the session's latest launch recorded.
// A session inside tenter that a launch at shim would move out first gets that launch's check, of the host git policy.
// A refusal, or a guarded path the session could write or redirect, is returned as the error.
// Nothing is stopped for it.
// An account the record does not name is first probed at the restart's launch:
// one the worktree resolves to since the latest launch, or any account when the record holds no paths.
func (r *Runner) TentingChanged(guid string) (bool, error) {
	if r.toldErr != nil {
		return false, r.toldErr
	}
	state, runDir, err := FindRun(r.cfg, r.anchorPath, guid)
	if err != nil {
		return false, fmt.Errorf("shuttle: %q is not a shuttle strand: %w", guid, err)
	}
	tenterPath, err := r.tentingTenter()
	if err != nil {
		return false, fmt.Errorf("shuttle: read %s: %w", keyName(TentingKey), err)
	}
	want := tenterPath != "" && !state.OutsideTenter
	if want == state.Tented {
		return false, nil
	}
	if want {
		engine, _, err := r.engineFor(state)
		if err != nil {
			return false, fmt.Errorf("shuttle: resolve the engine of strand %q for its tenter check: %w", guid, err)
		}
		if _, _, err := r.checkSessionStart(tenterPath, Launch{GuardedPaths: state.GuardedPaths, GuardedLinks: state.GuardedLinks}, engine, runDir); err != nil {
			return false, err
		}
	} else if !state.OutsideTenter && r.tentingStateNow(false) == TentingShim {
		if err := r.checkShimStart(); err != nil {
			return false, err
		}
	}
	return true, nil
}

// checkShimStart makes the check a launch with the git shim makes now.
// A runner that finds no lym binary has no check to make, unless it requires one, which is the error.
func (r *Runner) checkShimStart() error {
	lymBinary := r.tenter.look()
	if lymBinary == "" {
		if r.tenter.required {
			return tenterRequiredError(TentingSwitchShim, "the session is not restarted")
		}
		return nil
	}
	_, err := shimWrapper(r.cfg, r.worktreeRoot, lymBinary, r.tenter)
	return err
}

// restartOnTentingChange resumes the run's session in its strand when the tenting switch changed since its launch.
// It compares at most once per tentingCheckEvery and leaves a run a pause covers, or one at a gated boundary, alone.
// It restarts only an idle session, so a session in a turn is compared again once the turn ended.
// A session the run cannot resume, with no recorded session or on an engine that resumes none, is never restarted.
// A failed read of the switch or of the session's idleness restarts nothing; the read failure is logged once per episode.
// A restart into tenter first gets a check start of tenter, before anything is stopped,
// and a restart out of tenter at shim gets the check of a launch with the git shim.
// A refusal, or a guarded path the session could write or redirect, leaves the session running as it is,
// and the comparison runs again after tentingCheckEvery.
// The restart's first turn tells the session that nothing else changed.
// finished is true when the restart ended the run, and the Result and error are Wait's own.
func (run *Run) restartOnTentingChange() (Result, bool, error) {
	watch := &run.tentingWatch
	now := run.clock.Now()
	if now.Before(watch.nextCheck) || run.covered || run.gateAtBoundary {
		return Result{}, false, nil
	}
	watch.nextCheck = now.Add(tentingCheckEvery)
	tenterPath, err := run.runner.tentingTenter()
	if err != nil {
		watch.failures.Fail("shuttle: reading "+keyName(TentingKey)+" for a restart of the session failed", "strandGUID", run.state.StrandGUID, "error", err)
		return Result{}, false, nil
	}
	watch.failures.Recover("shuttle: "+keyName(TentingKey)+" reads again", "strandGUID", run.state.StrandGUID)
	run.recordMu.Lock()
	tented, sessionID, outside := run.state.Tented, run.state.SessionID, run.state.OutsideTenter
	run.recordMu.Unlock()
	want := tenterPath != "" && !outside
	toShim := tented && !outside && run.runner.tentingStateNow(false) == TentingShim
	if (!want || tented) && !toShim {
		// No restart that a check can refuse is wanted now, so a refusal episode under way is over.
		watch.refusals.Recover("shuttle: no restart a check refused is wanted any more", "strandGUID", run.state.StrandGUID)
		watch.refusalNoticed = false
	}
	if want == tented || !run.resumable(sessionID) {
		return Result{}, false, nil
	}
	probe, err := run.runner.SessionIdle(run.state.StrandGUID)
	if err != nil || !probe.Idle {
		logger.Debug("shuttle: the restart for the tenting switch waits for an idle session", "strandGUID", run.state.StrandGUID, "error", err)
		return Result{}, false, nil
	}
	if want && !run.tenterAcceptsRestart(tenterPath) {
		return Result{}, false, nil
	}
	if toShim && !run.shimAcceptsRestart() {
		return Result{}, false, nil
	}
	logger.Info("shuttle: restarting the session to apply a change of the tenting switch", "strandGUID", run.state.StrandGUID, "sessionID", sessionID, "tented", want)
	result, finished, err := run.relaunchUnderAccount(relaunchTenting, false)
	if errors.Is(err, errRelaunchDeclined) {
		logger.Warn("shuttle: the restart for the tenting switch did not begin; it is tried again later", "strandGUID", run.state.StrandGUID, "error", err)
		return Result{}, false, nil
	}
	if err == nil && !finished {
		run.reseedAfterRelaunch()
	}
	return result, finished, err
}

// resumable reports whether the run's session, recorded as sessionID, can be resumed in its strand.
// It needs a recorded session and an engine that resumes sessions.
// A run that cannot is logged once, at Warn, since its session keeps running against the switch.
func (run *Run) resumable(sessionID string) bool {
	if _, ok := run.engine.(SessionResumer); ok && sessionID != "" {
		return true
	}
	if !run.tentingWatch.unresumableLogged {
		run.tentingWatch.unresumableLogged = true
		logger.Warn("shuttle: the session cannot be resumed, so a change of the tenting switch does not restart it", "strandGUID", run.state.StrandGUID, "sessionID", sessionID)
	}
	return false
}

// tenterAcceptsRestart reports whether the tenter at tenterPath lets the restarted session start, through a check start.
// The check probes the paths lym guards, with the engine's paths the session's latest launch recorded.
// A refusal, or a guarded path the session could write or redirect, is logged once per episode.
// It is noticed through the runner's notifier once per episode too.
// A notice that fails to send is logged.
func (run *Run) tenterAcceptsRestart(tenterPath string) bool {
	run.recordMu.Lock()
	guarded := Launch{GuardedPaths: run.state.GuardedPaths, GuardedLinks: run.state.GuardedLinks}
	run.recordMu.Unlock()
	_, _, err := run.runner.checkSessionStart(tenterPath, guarded, run.engine, run.runDir)
	return run.acceptsRestart(err, "outside", "into tenter")
}

// shimAcceptsRestart reports whether a launch with the git shim would start the session a restart takes out of tenter.
// A refusal is logged and noticed once per episode.
func (run *Run) shimAcceptsRestart() bool {
	return run.acceptsRestart(run.runner.checkShimStart(), "inside", "out of tenter at shim")
}

// acceptsRestart reports whether checkErr, the outcome of the check of a restart, lets the restart go on.
// A refusal is logged once per episode and noticed through the runner's notifier once per episode too.
// runs says where the session keeps running, and restart names the restart held.
func (run *Run) acceptsRestart(checkErr error, runs, restart string) bool {
	watch := &run.tentingWatch
	if checkErr == nil {
		watch.refusals.Recover("shuttle: the check accepts the restart of the session again", "strandGUID", run.state.StrandGUID)
		watch.refusalNoticed = false
		return true
	}
	watch.refusals.Fail("shuttle: the restart of the session is held", "strandGUID", run.state.StrandGUID, "restart", restart, "error", checkErr)
	if watch.refusalNoticed || run.runner.notifier == nil {
		return false
	}
	watch.refusalNoticed = true
	line := fmt.Sprintf("[tenter] the session of strand %q keeps running %s tenter, since its restart %s is refused: %v", run.state.StrandGUID, runs, restart, checkErr)
	if notifyErr := run.runner.notifier(line); notifyErr != nil {
		logger.Warn("shuttle: the notice of a refused restart failed to send", "strandGUID", run.state.StrandGUID, "error", notifyErr)
	}
	return false
}
