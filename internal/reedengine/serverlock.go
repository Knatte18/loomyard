// serverlock.go holds the hub-wide server lock and Down's session teardown, which may end the hub's shared tmux server.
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
// Down holds it from killing its session through the server teardown.
// No boot therefore lands between Down's check that no session is left and the kill-server that check decides.
// It is taken only while the op lock is held, never the other way round, and it is non-reentrant.
func (e *Engine) acquireServerLock() (*lock.FileLock, error) {
	dir := e.geom.LogsDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create %s: %w", dir, err)
	}
	l, err := lock.AcquireWriteLock(filepath.Join(dir, serverLockFileName))
	if err != nil {
		return nil, fmt.Errorf("acquire reed server lock: %w", err)
	}
	return l, nil
}

// endSessionAndEmptyServerLocked kills this worktree's session, then ends the server when no session is left on it.
// It reports whether it ended the server, and the error of a server that did not confirm gone.
// serverPID is the server's pid, read before the session was killed.
// A failed session listing leaves the server up while a process holds the socket or the process table cannot be read.
// The failure may be transient, and the server may still host sibling worktrees' sessions.
// The OS process table decides a failed listing rather than its error text.
// A server exits by itself once its last session is killed, and a listing that races the exit fails with varied text.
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

	// An empty listing means no session is left.
	// A no-server error, or a failed listing while no process holds the socket, means nothing answers on it.
	// kill-server is harmless in each case, and a socket holder that does not answer hosts no sibling session.
	out, err := e.tmux.output(listSessionsArgv(runtime.GOOS, "#{session_name}")...)
	if err != nil && !IsNoServer(err) {
		scanSocket := e.serverProcesses
		if scanSocket == nil {
			scanSocket = e.socketProcesses
		}
		pids, scanErr := scanSocket()
		if scanErr != nil {
			logger.Warn("reed: session listing and socket scan failed, leaving the tmux server up",
				"socket", e.Socket(), "session", e.SessionName(), "err", err, "scanErr", scanErr)
			return false, nil
		}
		if len(pids) > 0 {
			logger.Warn("reed: session listing failed with a process on the socket, leaving the tmux server up",
				"socket", e.Socket(), "session", e.SessionName(), "pids", pids, "err", err)
			return false, nil
		}
		logger.Debug("reed: session listing failed with no process on the socket", "socket", e.Socket(), "err", err)
	}
	if err == nil && strings.TrimSpace(out) != "" {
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
