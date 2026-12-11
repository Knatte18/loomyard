// serverlock.go holds the hub-wide server lock and the rule that decides whether to end the hub's shared tmux server.
// It also holds Down's session teardown, which applies that rule.
// Every worktree of a hub shares one server while each holds an op lock of its own,
// so the server lock is what orders one worktree's check that no session is left against another's session boot.

package reedengine

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

// serverLockFileName names the server lock file, in the hub-wide directory Geometry.LogsDir names.
const serverLockFileName = "reed-server.lock"

// acquireServerLock takes the hub-wide server lock, blocking until it is free.
// A session boot holds it from its check that the session is absent through its spawn.
// A teardown that ends the server only when no session is left holds it from its session check through its kill-server,
// so no boot lands between them.
// A caller holding an op lock takes it inside that lock, never the other way round, and it is non-reentrant.
func (e *Engine) acquireServerLock() (*lock.FileLock, error) {
	return acquireServerLockIn(e.geom.LogsDir)
}

// acquireServerLockIn takes the server lock filed in dir, the hub's logs directory, blocking until it is free.
// It creates dir when absent.
func acquireServerLockIn(dir string) (*lock.FileLock, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create %s: %w", dir, err)
	}
	l, err := lock.AcquireWriteLock(filepath.Join(dir, serverLockFileName))
	if err != nil {
		return nil, fmt.Errorf("acquire reed server lock: %w", err)
	}
	return l, nil
}

// socketScan returns the scan of the processes on this engine's socket.
// It is the test seam when one is set, else a read of the OS process table.
func (e *Engine) socketScan() func() ([]int, error) {
	if e.serverProcesses != nil {
		return e.serverProcesses
	}
	return e.socketProcesses
}

// noReedSessionLeftLocked reports whether the server on cmd's socket holds no session that counts as reed's,
// so that ending it strands no worktree's session.
// An empty listing means none is left, and so does a listing no server answers.
// Any other failed listing leaves the server up while a process holds the socket or scanSocket fails:
// the failure may be transient, and the server may still host sibling worktrees' sessions.
// The OS process table decides a failed listing rather than its error text.
// A listing that races a server's own exit after its last session fails with varied text.
// scanSocket returns the pids of the processes on the socket.
// The caller holds the server lock across the call and the kill-server it decides.
func noReedSessionLeftLocked(cmd TmuxCmd, scanSocket func() ([]int, error), socketKey, sessionName string) bool {
	out, err := cmd.output(listSessionsArgv(runtime.GOOS, "#{session_name}")...)
	if err == nil {
		return strings.TrimSpace(out) == ""
	}
	if IsNoServer(err) {
		return true
	}
	pids, scanErr := scanSocket()
	if scanErr != nil {
		logger.Warn("reed: session listing and socket scan failed, leaving the tmux server up",
			"socket", socketKey, "session", sessionName, "err", err, "scanErr", scanErr)
		return false
	}
	if len(pids) > 0 {
		logger.Warn("reed: session listing failed with a process on the socket, leaving the tmux server up",
			"socket", socketKey, "session", sessionName, "pids", pids, "err", err)
		return false
	}
	logger.Debug("reed: session listing failed with no process on the socket", "socket", socketKey, "err", err)
	return true
}

// endSessionAndEmptyServerLocked kills this worktree's session, then ends the server when no session is left on it.
// It reports whether it ended the server, and the error of a server that did not confirm gone.
// serverPID is the server's pid, read before the session was killed.
// The caller holds the server lock across the call.
func (e *Engine) endSessionAndEmptyServerLocked(serverPID int) (ended bool, err error) {
	// Ignore the error: the session may already be gone, and Down must stay idempotent either way.
	// The exact-match target is load-bearing on this ignored-error path:
	// a bare -t name prefix-matches once this session is gone,
	// so a second down would kill a sibling worktree's session whose name shares its prefix.
	// The discard is logged at Debug, so it is observable at the step-trace level without raising teardown to a Warn.
	if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
		logger.Debug("reed: best-effort kill-session failed (session may already be gone)", "socket", e.Socket(), "session", e.SessionName(), "err", err)
	}

	if !noReedSessionLeftLocked(e.tmux, e.socketScan(), e.Socket(), e.SessionName()) {
		return false, nil
	}

	logger.Info("reed: tearing down tmux server", "socket", e.Socket(), "serverPID", serverPID)
	// Written before kill-server so the stop is asked for whether or not the server then confirms gone.
	e.writeDiscoverStop()
	// kill-server is best-effort: a server that does not confirm gone is reported at Warn by the check below,
	// so a failed kill-server needs only a Debug line.
	if err := e.tmux.run("kill-server"); err != nil {
		logger.Debug("reed: best-effort kill-server failed", "socket", e.Socket(), "serverPID", serverPID, "err", err)
	}
	ensureGone := e.ensureServerGone
	if ensureGone == nil {
		ensureGone = e.ensureServerGoneLocked
	}
	if err := ensureGone(serverPID); err != nil {
		logger.Warn("reed: server did not confirm gone after kill-server", "socket", e.Socket(), "serverPID", serverPID, "err", err)
		return true, err
	}
	return true, nil
}
