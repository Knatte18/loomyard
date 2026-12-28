// serverlock.go holds the hub-wide server lock, the session teardown and the rule for ending the shared tmux server.
// Every worktree of a hub shares that server while each holds an op lock of its own,
// so the server lock orders one worktree's check that no session is left against another's session boot.

package reedengine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

// serverLockFileName names the server lock file, which lies in the hub-wide logs directory.
const serverLockFileName = "reed-server.lock"

// acquireServerLock takes the hub-wide server lock, blocking until it is free.
// A session boot must hold it from its check that the session is absent through its spawn.
// A teardown that ends the server only when no session is left must hold it from its session check
// through its kill-server, so no boot lands between them.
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

// noReedSessionLeftLocked reports whether the server that probe reads holds no session,
// so that ending it strands no worktree's session.
// It also returns the reading that says so.
// A server that may still host one is left up, with a warning.
// The caller holds the server lock across the call and the kill-server it decides.
func noReedSessionLeftLocked(probe serverProbe, socketKey, sessionName string) (reading serverReading, none bool) {
	// A server that exits by itself after its last session fails the listing for a moment.
	reading = probe.await(probe.grace, serverUnproven)
	switch reading.state {
	case serverGone, serverEmpty:
		return reading, true
	case serverUnproven:
		logger.Warn("reed: the tmux server may still host sessions, leaving it up",
			"socket", socketKey, "session", sessionName, "servers", reading.servers, "err", reading.err)
	}
	return reading, false
}

// endSessionAndEmptyServerLocked kills this worktree's session, then ends the server when no session is left on it.
// It reports whether it ended the server.
// It returns an error when the server did not confirm gone.
// It also returns one when nothing answered the session kill and a server may still run the session.
// server is the server's process, read before the session was killed.
// The caller holds the server lock across the call.
func (e *Engine) endSessionAndEmptyServerLocked(server reapTarget) (ended bool, err error) {
	// A failed kill is no error by itself: the session may already be gone, and Down must stay idempotent.
	// The exact-match target is load-bearing on this tolerated-error path:
	// a bare -t name prefix-matches once this session is gone,
	// so a second down would kill a sibling worktree's session whose name shares its prefix.
	// The failure is logged at Debug, so it is observable at the step-trace level without raising teardown to a Warn.
	killErr := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName()))
	if killErr != nil {
		logger.Debug("reed: best-effort kill-session failed (session may already be gone)", "socket", e.Socket(), "session", e.SessionName(), "err", killErr)
	}

	probe := e.serverProbe()
	reading, none := noReedSessionLeftLocked(probe, e.Socket(), e.SessionName())
	if !none {
		if errors.Is(killErr, context.DeadlineExceeded) {
			return false, fmt.Errorf("the session may still run; run the command again once the tmux server answers: %w", killErr)
		}
		if IsNoServer(killErr) && reading.state == serverUnproven {
			return false, unreachableServerError(reading, probe.socketPath)
		}
		return false, nil
	}

	logger.Info("reed: tearing down tmux server", "socket", e.Socket(), "serverPID", server.pid)
	// Written before kill-server so the stop is asked for whether or not the server then confirms gone.
	e.writeDiscoverStop()
	// kill-server is best-effort: a server that does not confirm gone is reported at Warn by the check below,
	// so a failed kill-server needs only a Debug line.
	if err := e.tmux.run("kill-server"); err != nil {
		logger.Debug("reed: best-effort kill-server failed", "socket", e.Socket(), "serverPID", server.pid, "err", err)
	}
	ensureGone := e.ensureServerGone
	if ensureGone == nil {
		ensureGone = e.ensureServerGoneLocked
	}
	if err := ensureGone(server); err != nil {
		logger.Warn("reed: server did not confirm gone after kill-server", "socket", e.Socket(), "serverPID", server.pid, "err", err)
		return true, err
	}
	return true, nil
}
