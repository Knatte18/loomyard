// loginrestart.go restarts a tented session whose provider login failed, once the login is renewed.
// A tented session cannot store a login it renews, so its turns end on a failed login once the login it holds lapses.
// The run renews the login through the engine, which renews only from a process outside every tent.
// It then resumes the session in its strand.

package shuttleengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// LoginRenewer is an optional capability of an engine whose sessions hold a provider login with an expiring token.
// Without it, a tented session's failed login is handled as any other API error.
type LoginRenewer interface {
	// RenewLogin renews the login of the account the run in runDir launched under.
	// It renews only from a process outside every tent, since a login renewed inside one cannot be stored;
	// inside one it returns nil only for a login some other process renewed.
	// again says the session failed its login again since its last restart after a renewal,
	// so a login that looks unexpired does not count as renewed.
	// It returns nil once the login holds a token the session can resume on,
	// and an error naming the operator's way forward when it does not.
	RenewLogin(runDir string, again bool) error
}

// loginRestartLine is the first turn of a session restarted after its login was renewed.
const loginRestartLine = "[lym] Your session was restarted after its login expired, " +
	"since a session inside tenter cannot store a renewed login. Nothing else changed: " +
	"carry on with your task where you stopped, and keep waiting for anything you were waiting for."

// errLoginFailedAtStart is the cause a tented session's failed login during its start is noticed with.
var errLoginFailedAtStart = errors.New("the session failed its login during its start, and a start renews no login")

// loginWatch is a waiting run's state for restarting its tented session after a failed login.
// Its restarted and noticed facts are kept in the run's record as well.
type loginWatch struct {
	// restarted is whether the session was restarted after a renewal and has ended no turn without an error since.
	// A failed login then means the provider refused the renewed login too.
	restarted bool
	// noticed is whether the failed renewal under way was already noticed to the run's parent.
	noticed bool
	// failedAt is when the latest renewal failed or its restart did not begin.
	// It is zero when none failed since the last restart.
	failedAt time.Time
}

// renewalDue reports whether a renewal may run at now.
// It may when none failed since the last restart, or once tentingCheckEvery has passed since the latest failure.
func (w loginWatch) renewalDue(now time.Time) bool {
	return w.failedAt.IsZero() || !now.Before(w.failedAt.Add(tentingCheckEvery))
}

// restartAfterLoginFailure renews the login of the run's tented session and resumes the session in its strand.
// The caller read a pending turn end the engine marked AuthFailed, while no pause covers the run.
// It acts only for a session the record reads inside tenter and names by id.
// The engine must renew logins and resume sessions.
// A login the engine does not renew is logged and noticed once per episode, and the session keeps running.
// The time of that failure, or of a restart that did not begin, is kept.
// The caller then tries again only after tentingCheckEvery.
// handled is true when the session was relaunched or the relaunch ended the run;
// finished is then true when it ended the run, and the Result and error are Wait's own.
// A login not renewed, or a relaunch that never began, reports it unhandled.
// The turn end is then handled as any other API error.
func (run *Run) restartAfterLoginFailure() (result Result, finished, handled bool, err error) {
	renewer, renews := run.engine.(LoginRenewer)
	_, resumes := run.engine.(SessionResumer)
	run.recordMu.Lock()
	tented, sessionID := run.state.Tented, run.state.SessionID
	run.recordMu.Unlock()
	if !renews || !resumes || !tented || sessionID == "" {
		return Result{}, false, false, nil
	}
	watch := &run.apiErrors.login
	if renewErr := renewer.RenewLogin(run.runDir, watch.restarted); renewErr != nil {
		watch.failedAt = run.clock.Now()
		run.noticeLoginNotRenewed(renewErr)
		return Result{}, false, false, nil
	}
	watch.noticed, watch.failedAt = false, time.Time{}
	logger.Info("shuttle: restarting a tented session whose login was renewed", "strandGUID", run.state.StrandGUID, "sessionID", sessionID)
	result, finished, err = run.relaunchUnderAccount(relaunchLogin, false)
	if errors.Is(err, errRelaunchDeclined) {
		logger.Warn("shuttle: the restart after a login renewal did not begin; the API error is handled as any other", "strandGUID", run.state.StrandGUID, "error", err)
		watch.failedAt = run.clock.Now()
		run.recordLoginWatch()
		return Result{}, false, false, nil
	}
	watch.restarted = true
	if err == nil && !finished {
		run.recordLoginWatch()
		run.reseedAfterRelaunch()
	}
	return result, finished, true, err
}

// noticeLoginNotRenewed logs that the login of the run's tented session was not renewed, for cause.
// It notices that through the runner's notifier once per episode, which a renewal ends.
// The notice is recorded in the run's record before it is sent, and a notice that fails to send is logged.
func (run *Run) noticeLoginNotRenewed(cause error) {
	logger.Warn("shuttle: the login of a tented session was not renewed, so the session is not restarted", "strandGUID", run.state.StrandGUID, "error", cause)
	watch := &run.apiErrors.login
	if watch.noticed || run.runner.notifier == nil {
		return
	}
	watch.noticed = true
	run.recordLoginWatch()
	line := fmt.Sprintf("[tenter] the session of strand %q inside tenter failed its login, which was not renewed, so the session is not restarted: %v", run.state.StrandGUID, cause)
	if err := run.runner.notifier(line); err != nil {
		logger.Warn("shuttle: the notice of a login not renewed failed to send", "strandGUID", run.state.StrandGUID, "error", err)
	}
}

// recordLoginWatch writes the login watch's restarted and noticed facts to the run's record.
// A fact that turns true is stamped with the clock's time, and one that stays true keeps its stamp.
// A false one is cleared.
// The record is read and written in one hold of its lock, and a record a stop made terminal is left as it is.
// A failed write is logged at Warn and leaves the record as it was.
func (run *Run) recordLoginWatch() {
	now := run.clock.Now().UTC().Format(time.RFC3339)
	restarted, noticed := run.apiErrors.login.restarted, run.apiErrors.login.noticed
	_, err := run.updateRelaunchRecord(func(rs *RunState) {
		rs.LoginRestartedAt = loginWatchStamp(restarted, rs.LoginRestartedAt, now)
		rs.LoginNoticedAt = loginWatchStamp(noticed, rs.LoginNoticedAt, now)
	})
	if err != nil {
		logger.Warn("shuttle: persist the login watch failed", "runDir", run.runDir, "strandGUID", run.state.StrandGUID, "error", err)
	}
}

// loginWatchStamp returns the record stamp of a login watch fact.
// It is "" for a false fact, stamp when that was already set, and now otherwise.
func loginWatchStamp(fact bool, stamp, now string) string {
	switch {
	case !fact:
		return ""
	case stamp != "":
		return stamp
	default:
		return now
	}
}
