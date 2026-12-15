// loginreplaced.go tells why a died run's session ended.
// tenter ended a session under a policy that held its login file read-only, once a process outside it replaced that file.
// Any other session on the same account replaced it when it renewed the login.
// Such a death is told apart from an API-error stall, so the run halts with that cause and its way forward.

package shuttleengine

import (
	"errors"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// DeathCauseLoginReplaced is Result.DeathCause on a died run whose tented session tenter ended.
// tenter ended it because a process outside the session replaced the login file a policy held read-only for it.
const DeathCauseLoginReplaced = "login-replaced"

// ErrAgentDiedOnLoginReplaced reports that tenter ended a run's session over its login renewed from outside.
// A caller that turns such a died result into an error wraps it, beside ErrAgentDied.
var ErrAgentDiedOnLoginReplaced = errors.New("shuttle: tenter ended the session, " +
	"since another session on the same account renewed the login this session holds read-only; " +
	"way forward: run lym loom resume, which starts a fresh session on the renewed login")

// LoginFileReader is an optional capability of an engine whose sessions read their provider login from a file.
// Without it, no death is told to come from a login replaced outside the session.
type LoginFileReader interface {
	// LoginFile returns the file holding the login of the account the run in runDir launched under.
	// found is false for a run that records no account.
	LoginFile(runDir string) (path string, found bool)
}

// deathCause returns the cause and detail of a died run that no Stop of its own ended.
// A tented session that tenter ended over its login replaced from outside is DeathCauseLoginReplaced, with no detail.
// That wins over an API-error stall, since a renewal elsewhere can fail the session's login before tenter ends it.
// A session that stood stalled on an API error is SessionCauseAPIError, with the error's text.
// Any other death has no cause.
func (run *Run) deathCause() (cause, detail string) {
	if run.endedOnLoginReplaced() {
		return DeathCauseLoginReplaced, ""
	}
	if stall, ok := apiErrorStallBeforeDeath(run.shadow.states); ok {
		return stall.Cause, stall.Detail
	}
	return "", ""
}

// endedOnLoginReplaced reports whether the run's pane shows tenter ending its session over the session's login file.
// A process outside the session replaced, removed or renamed that file.
// It reads only a session the record reads inside tenter, of an engine that names its login file.
// The file is matched as named and with its links resolved, since tenter names the path it mounted.
// A pane that cannot be captured reports false.
func (run *Run) endedOnLoginReplaced() bool {
	reader, reads := run.engine.(LoginFileReader)
	run.recordMu.Lock()
	tented, guid := run.state.Tented, run.state.StrandGUID
	run.recordMu.Unlock()
	if !reads || !tented {
		return false
	}
	loginFile, found := reader.LoginFile(run.runDir)
	if !found {
		return false
	}
	screen, err := run.runner.reed.CapturePane(guid)
	if err != nil {
		logger.Warn("shuttle: capture a died tented session's pane for tenter's end line failed", "strandGUID", guid, "error", err)
		return false
	}
	ended := tenting.EndedOnReplacedPath(screen, loginFile)
	if resolved, err := filepath.EvalSymlinks(loginFile); !ended && err == nil && resolved != loginFile {
		ended = tenting.EndedOnReplacedPath(screen, resolved)
	}
	if ended {
		logger.Warn("shuttle: tenter ended a session whose login a process outside it replaced", "strandGUID", guid, "loginFile", loginFile)
	}
	return ended
}
