// serverprobe.go holds the one rule for whether a socket key's tmux server hosts a session.
// It also holds what a boot does with a server that is empty or does not answer.

package reedengine

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

const (
	// serverProbePoll is the pause between two readings of a server that has not settled.
	serverProbePoll = 100 * time.Millisecond
	// socketRemakeWait bounds how long a server asked to make its socket again gets to answer on it.
	socketRemakeWait = 10 * time.Second
)

// serverState is what one reading proves about the sessions of a socket key's server.
type serverState int

const (
	// serverUnproven means a server may live and host sessions, so nothing may be ended.
	serverUnproven serverState = iota
	// serverGone means no process serves the key.
	serverGone
	// serverEmpty means the key's server runs and is proven to host no session.
	serverEmpty
	// serverOccupied means the server answered and listed a session.
	serverOccupied
)

// serverReading is one reading of a socket key's server.
type serverReading struct {
	state serverState
	// servers are the key's server processes, none for an occupied server.
	servers []socketServer
	// err is why the listing or the process scan failed, nil when both answered.
	err error
}

// serverProbe reads the server of one socket key.
type serverProbe struct {
	cmd TmuxCmd
	// scan returns the server processes of the key, whatever directory their sockets lie in.
	scan func() ([]socketServer, error)
	// socketPath is where cmd looks for the server's socket.
	socketPath string
	// grace is how long a server gets to settle before its reading counts.
	grace time.Duration
}

// serverProbe returns the probe of this engine's server.
func (e *Engine) serverProbe() serverProbe {
	scan := e.serverProcesses
	if scan == nil {
		scan = e.socketServers
	}
	return serverProbe{cmd: e.tmux, scan: scan, socketPath: resolvedSocketPath(e.Socket()), grace: e.serverGrace}
}

// read takes one reading of the server.
// A failed listing never counts as an empty one, whatever its error says:
// tmux reports no server also for a live one whose socket file is gone or lies in another directory.
func (p serverProbe) read() serverReading {
	out, listErr := p.cmd.output(listSessionsArgv(runtime.GOOS, "#{session_name}")...)
	if listErr == nil && strings.TrimSpace(out) != "" {
		return serverReading{state: serverOccupied}
	}
	servers, scanErr := p.scan()
	if scanErr != nil {
		return serverReading{state: serverUnproven, err: errors.Join(listErr, scanErr)}
	}
	reading := serverReading{state: serverUnproven, servers: servers, err: listErr}
	// psmux exits 0 with no output also when no server answers, so on Windows an empty listing proves nothing.
	answered := listErr == nil && runtime.GOOS != "windows"
	switch {
	case len(servers) == 0:
		reading.state = serverGone
	case !slices.ContainsFunc(servers, func(s socketServer) bool { return !s.HostsNone }):
		reading.state = serverEmpty
	case answered && len(servers) == 1 && servers[0].SocketPath == p.socketPath:
		reading.state = serverEmpty
	}
	return reading
}

// await reads the server until its state is none of unsettled, or until grace has passed, and returns the last reading.
func (p serverProbe) await(grace time.Duration, unsettled ...serverState) serverReading {
	for deadline := time.Now().Add(grace); ; time.Sleep(serverProbePoll) {
		reading := p.read()
		if !slices.Contains(unsettled, reading.state) || !time.Now().Before(deadline) {
			return reading
		}
	}
}

// reachedSubstrateLocked reports whether this worktree's session exists (up) and also holds a pane (usable).
// When the session does not answer, it first readies the server for a boot, which may bring the session back in reach.
// It refuses a recorded session that lives under another name.
func (e *Engine) reachedSubstrateLocked() (up, usable bool, err error) {
	read := func() (bool, bool, error) {
		// A recorded-session collision must be refused before anything is created:
		// a refusal must not leave a bare session on the shared per-hub server as its residue.
		if err := e.refuseRecordedForeignSessionBeforeBootLocked(); err != nil {
			return false, false, err
		}
		return e.sessionSubstrateLocked()
	}
	up, usable, err = read()
	if err != nil || up {
		return up, usable, err
	}
	// A server that answers now may hold the session the first reading missed.
	state, err := e.readyServerForBootLocked()
	if err != nil || state != serverOccupied {
		return false, false, err
	}
	return read()
}

// readyServerForBootLocked makes the socket fit for a new session, and ends no server that may host one.
// It ends a server proven empty past the grace window, which would wedge a boot.
// It asks a live server whose socket is gone to make the socket again.
// It refuses when a server lives that it cannot reach.
// The state it returns is serverOccupied, or serverGone when no server is left.
// A server whose global user option @lym_test_server answers "on" counts as occupied.
// That option is for test servers kept alive with no session, and reed's own boots must never set it.
// Bound: an operator config that sets the option keeps its own servers from being ended here.
func (e *Engine) readyServerForBootLocked() (serverState, error) {
	if out, err := e.tmux.output("show-options", "-gqv", "@lym_test_server"); err == nil && strings.TrimSpace(out) == "on" {
		return serverOccupied, nil
	}
	probe := e.serverProbe()
	reading := probe.await(probe.grace, serverEmpty, serverUnproven)
	if reading.state == serverUnproven {
		var err error
		reading, err = e.remakeSocketLocked(probe, reading)
		if err != nil {
			logger.Warn("reed: boot refused, a tmux server may live that was not reached", "socket", e.Socket(), "servers", reading.servers, "err", reading.err)
			return serverUnproven, err
		}
	}
	if reading.state == serverEmpty {
		logger.Info("reed: ending a tmux server that hosts no session", "socket", e.Socket(), "servers", reading.servers)
		if err := e.reapSocketServers(); err != nil {
			logger.Warn("reed: failed to reap stale tmux socket-holder", "socket", e.Socket(), "err", err)
			return serverUnproven, fmt.Errorf("stale tmux socket-holder: %w", err)
		}
		return serverGone, nil
	}
	return reading.state, nil
}

// remakeSocketLocked asks the one live server of an unproven reading to make its socket again.
// It returns the settled reading that follows, or the refusal that names the server.
func (e *Engine) remakeSocketLocked(probe serverProbe, reading serverReading) (serverReading, error) {
	// The server removes whatever lies at its socket path before it binds, so the path must be one nothing answers on.
	remakes := len(reading.servers) == 1 && reading.servers[0].SocketPath == probe.socketPath && IsNoServer(reading.err)
	if remakes {
		server := reading.servers[0]
		err := askForNewSocket(server)
		logger.Info("reed: asked the tmux server to make its socket again", "socket", e.Socket(), "pid", server.PID, "path", server.SocketPath, "err", err)
		if err == nil {
			reading = probe.await(socketRemakeWait, serverUnproven)
		} else {
			// The server may have exited since the reading.
			reading = probe.read()
		}
		if reading.state != serverUnproven {
			return reading, nil
		}
	}
	return reading, unreachableServerError(reading, probe.socketPath)
}

// unreachableServerError returns the refusal for a server that may host sessions but was not judged at socketPath.
func unreachableServerError(reading serverReading, socketPath string) error {
	if len(reading.servers) == 0 {
		return fmt.Errorf("reed: cannot tell whether a tmux server of this hub is running, so none is started or ended; run the command again once the process table can be read: %w", reading.err)
	}
	found := make([]string, len(reading.servers))
	for i, server := range reading.servers {
		found[i] = fmt.Sprintf("pid %d with its socket at %s", server.PID, server.SocketPath)
	}
	server := reading.servers[0]
	for _, candidate := range reading.servers {
		if candidate.SocketPath != socketPath {
			server = candidate
		}
	}
	var problem string
	switch {
	case len(reading.servers) > 1:
		problem = "more than one tmux server of this hub is running"
	case reading.err == nil:
		problem = "a tmux server of this hub is running and is not proven to host no session"
	case IsNoServer(reading.err):
		problem = "a tmux server of this hub is running but does not answer"
	default:
		problem = "a tmux server of this hub is running and listing its sessions failed"
	}
	var wayForward string
	switch {
	case runtime.GOOS != "windows" && server.SocketPath != socketPath:
		base := filepath.Dir(filepath.Dir(server.SocketPath))
		wayForward = fmt.Sprintf("run the command again with TMUX_TMPDIR=%s, or end process %d first if none of its sessions is needed", base, server.PID)
	case len(reading.servers) > 1:
		wayForward = "end by pid the servers whose sessions are not needed, then run the command again"
	case runtime.GOOS == "windows":
		wayForward = fmt.Sprintf("end process %d once none of its sessions is needed, then run the command again", server.PID)
	case IsNoServer(reading.err):
		wayForward = fmt.Sprintf("make sure the directory %s exists, run `kill -USR1 %d` so that the server makes its socket again, then run the command again", filepath.Dir(server.SocketPath), server.PID)
	default:
		wayForward = fmt.Sprintf("clear the listing's own error, given at the end of this message, or end process %d once none of its sessions is needed, then run the command again", server.PID)
	}
	message := fmt.Sprintf("reed: %s, so none is started or ended: looked for its socket at %s, found %s; way forward: %s",
		problem, socketPath, strings.Join(found, ", "), wayForward)
	if reading.err == nil {
		return errors.New(message)
	}
	return fmt.Errorf("%s: %w", message, reading.err)
}

// serversOnSocket returns the server processes whose socket lies where this engine looks for it.
func (e *Engine) serversOnSocket() ([]socketServer, error) {
	probe := e.serverProbe()
	servers, err := probe.scan()
	return slices.DeleteFunc(slices.Clone(servers), func(s socketServer) bool { return s.SocketPath != probe.socketPath }), err
}

// reapSocketServers force-terminates every server on this engine's socket and confirms they are gone.
// The caller has proven that the servers host no session.
// A server of the same key whose socket lies in another directory is left alone.
func (e *Engine) reapSocketServers() error {
	_ = e.tmux.run("kill-server")
	servers, err := e.serversOnSocket()
	if err != nil {
		return err
	}
	for _, server := range servers {
		// Best-effort per pid: a server that exited between the scan and this kill is what the reap wants.
		if err := proc.KillPID(server.PID); err != nil {
			logger.Debug("reed: best-effort kill of socket holder failed", "socket", e.Socket(), "pid", server.PID, "err", err)
		}
	}
	for deadline := time.Now().Add(e.reapTimeout); ; time.Sleep(serverProbePoll) {
		servers, err := e.serversOnSocket()
		if err != nil {
			return err
		}
		if len(servers) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("tmux servers %v still on socket %s after %s", servers, e.Socket(), e.reapTimeout)
		}
	}
}

// ensureServerGoneLocked guarantees no server remains on this engine's socket after kill-server.
// It force-reaps any that outlives the asynchronous teardown.
// Once none remains, it removes that server's socket file.
func (e *Engine) ensureServerGoneLocked(server reapTarget) error {
	reapBy([]reapTarget{server}, time.Now().Add(e.reapTimeout))
	servers, err := e.serversOnSocket()
	if err != nil {
		return err
	}
	if len(servers) > 0 {
		if err := e.reapSocketServers(); err != nil {
			return err
		}
	}
	if err := removeStaleSocket(filepath.Dir(resolvedSocketPath(e.Socket())), e.Socket()); err != nil {
		logger.Debug("reed: could not remove the torn-down server's socket file", "socket", e.Socket(), "err", err)
	}
	return nil
}
