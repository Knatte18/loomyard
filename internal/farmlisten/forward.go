// forward.go keeps the SSH session whose reverse forward carries a farm's connection to the listener.
// It serves a machine that takes no inbound connection, and records whether that forward holds.

package farmlisten

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
)

// forwardWaitFirst is the wait before the session that follows one that ended.
// It doubles to farmwire.RedialBackoffCeiling while no session's forward holds, as a farm server's dial loop waits.
const forwardWaitFirst = time.Second

// forwardAttempts caps the sessions in a row whose forward never held.
// The forward is then marked given up, and its sessions go on at the ceiling wait.
const forwardAttempts = 20

// forwardHost is the farm machine's loopback address, which the forward's port listens on.
const forwardHost = "127.0.0.1"

// forwardStderrTail bounds the bytes of a session's stderr its cause keeps.
const forwardStderrTail = 2048

// forwardWaitDelay bounds the wait for a session's pipes once ssh has ended,
// so a process ssh started that holds them never holds up the listener's end.
const forwardWaitDelay = 5 * time.Second

// Forward is the SSH session that carries a farm's connection to the listener.
// It serves a machine that takes no inbound connection but reaches the farm machine over SSH.
type Forward struct {
	// Peer is the peer whose link the session carries.
	Peer string
	// Destination is the farm machine's SSH destination, as the state record names it.
	Destination string
	// Port asks the farm machine for the loopback port it pins for the hub, before each session.
	// An error is why no session could start, and is the link's cause as it stands.
	Port func(ctx context.Context) (int, error)
	// Claim takes this machine's one claim on port, and returns the function that gives it back once the session ends.
	// An error is why the port is not this hub's to forward, and is the link's cause as it stands.
	Claim func(port int) (release func(), err error)
	// Command returns the session's command for port, which ends with ctx.
	// The session forwards port on the farm machine's loopback to the listener.
	// It prints farmwire.ForwardReadyLine on its stdout once that forward holds, and it holds while its stdin stays open.
	Command func(ctx context.Context, port int) *exec.Cmd
}

// ForwardState is the SSH session that carries a farm's connection to the listener.
// A listener keeps one on a machine that takes no inbound connection.
type ForwardState struct {
	// Destination is the farm machine's SSH destination.
	Destination string `json:"destination"`
	// Port is the loopback port on the farm machine that the session forwards, 0 while none is known.
	Port int `json:"port,omitempty"`
	// Up says the session's reverse forward holds.
	Up bool `json:"up"`
	// Since is when the forward last came to hold, zero while it does not hold.
	Since time.Time `json:"since,omitzero"`
	// Cause says why the last session ended, with the way forward; empty while the forward holds or before a session ended.
	Cause string `json:"cause,omitempty"`
}

// keepForward keeps forward's session until ctx ends, starting the next one after each that ends.
// Each round asks the farm machine for the port, takes the claim on it, runs the session and gives the claim back.
// A failed ask or claim is a round whose session held no forward.
// It waits forwardWaitFirst after a session whose forward held, and doubles the wait while no session's forward holds.
// It records in the state record the port, whether the forward holds, and why the last session ended.
// After forwardAttempts rounds in a row whose forward never held it marks the forward as given up, and goes on trying.
// A session whose forward holds clears that mark.
func (h *hub) keepForward(ctx context.Context, forward Forward) {
	wait, failed, warned := forwardWaitFirst, 0, false
	for {
		port, held, cause := h.forwardRound(ctx, forward, failed == 0)
		if ctx.Err() != nil {
			return
		}
		if held {
			wait, failed, warned = forwardWaitFirst, 0, false
			h.giveUpForward(forward.Peer, "")
		} else {
			failed++
		}
		// A session that fails each wait is news only at the first failure since the forward last held.
		log := logger.Debug
		if !warned {
			log, warned = logger.Warn, true
		}
		log("farmlisten: the SSH session that carries the farm's connection ended", "destination", forward.Destination, "cause", cause)
		h.setForward(forward.Peer, port, false, cause)
		if failed >= forwardAttempts {
			h.giveUpForward(forward.Peer, fmt.Sprintf("%d SSH sessions to %s in a row ended before their forward held, the last because %s",
				failed, forward.Destination, cause))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if !held {
			wait = min(2*wait, farmwire.RedialBackoffCeiling)
		}
	}
}

// forwardRound asks forward's port, claims it and runs one session on it.
// It returns the port asked, 0 when the ask failed, whether the session's forward held, and why the round ended.
func (h *hub) forwardRound(ctx context.Context, forward Forward, lifecycle bool) (port int, held bool, cause string) {
	port, err := forward.Port(ctx)
	if err != nil {
		return 0, false, err.Error()
	}
	release, err := forward.Claim(port)
	if err != nil {
		return port, false, err.Error()
	}
	defer release()
	held, cause = h.runForward(ctx, forward, port, lifecycle)
	return port, held, cause
}

// runForward runs one session of forward on port until it ends, and returns whether its forward held and why it ended.
// lifecycle logs the session's start and end at Info, and otherwise at Debug, for a retry within a failing episode.
func (h *hub) runForward(ctx context.Context, forward Forward, port int, lifecycle bool) (held bool, cause string) {
	log := logger.Debug
	if lifecycle {
		log = logger.Info
	}
	cmd := forward.Command(ctx, port)
	cmd.WaitDelay = forwardWaitDelay
	// The session holds while its stdin stays open; Wait closes the pipe once the session has ended.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return false, forwardCause(forward.Destination, fmt.Errorf("open its stdin: %w", err), "")
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false, forwardCause(forward.Destination, fmt.Errorf("open its stdout: %w", err), "")
	}
	stderr := &tailWriter{limit: forwardStderrTail}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return false, forwardCause(forward.Destination, fmt.Errorf("start %s: %w", cmd.Path, err), "")
	}
	log("farmlisten: started the SSH session that carries the farm's connection", "destination", forward.Destination, "pid", cmd.Process.Pid)
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		if !held && lines.Text() == farmwire.ForwardReadyLine {
			held = true
			logger.Info("farmlisten: the SSH forward that carries the farm's connection holds", "destination", forward.Destination)
			h.setForward(forward.Peer, port, true, "")
		}
	}
	// A line past the scanner's bound stops it, and the rest is read away so the session never blocks on its stdout.
	if _, err := io.Copy(io.Discard, stdout); err != nil {
		logger.Debug("farmlisten: the SSH session's stdout ended in a read error", "destination", forward.Destination, "err", err)
	}
	err = cmd.Wait()
	log("farmlisten: the SSH session that carries the farm's connection exited", "destination", forward.Destination, "err", err)
	return held, forwardCause(forward.Destination, err, stderr.lines())
}

// forwardCause returns why the SSH session to destination ended, with err, the last lines it printed and the way forward.
func forwardCause(destination string, err error, printed string) string {
	if err == nil {
		err = fmt.Errorf("it exited")
	}
	if printed != "" {
		printed = ": " + printed
	}
	return fmt.Sprintf("the SSH session to %s that carries the farm's connection ended: %v%s; "+
		"way forward: when ssh names a remote port forwarding that failed or was refused, "+
		"run the serving machine's peer setup script, as root outside any lym session, if it has not run since that machine accepted this hub; "+
		"when it has, end the process there that holds the port the cause names; "+
		"otherwise check that the farm machine answers over SSH", destination, err, printed)
}

// setForward records the port of peer's forward, whether it holds, and cause, why its last session ended.
// A port of 0 says the ask for it failed, and leaves the port last recorded.
func (h *hub) setForward(peer string, port int, held bool, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.linkOf(peer).record.Forward
	if port > 0 {
		state.Port = port
	}
	state.Up, state.Cause, state.Since = held, cause, time.Time{}
	if held {
		state.Since = time.Now().UTC()
	}
	h.writeRecord()
}

// giveUpForward marks peer's forward as given up with cause, which an empty cause clears.
func (h *hub) giveUpForward(peer, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.linkOf(peer).gaveUp = cause
}

// forwardCandidates returns the address a farm of peer is told to dial when its link keeps a forward with a known port.
// It returns nil for a link that keeps none, or none whose port is known yet.
func (h *hub) forwardCandidates(peer string) []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	link := h.linkOf(peer)
	if link == nil || link.record.Forward == nil || link.record.Forward.Port <= 0 {
		return nil
	}
	return []string{net.JoinHostPort(forwardHost, strconv.Itoa(link.record.Forward.Port))}
}

// forwardsGivenUp returns why the listener drains for its forwards, empty while it does not.
// It drains only while it holds no farm, every peer's forward is one it keeps and has given up,
// and no link is redialing or awaiting its first dial.
// A peer that dials in by itself keeps no forward, so the listener never drains for the forwards of the others.
func (h *hub) forwardsGivenUp(now time.Time) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var causes []string
	for _, link := range h.links {
		farm := State{Farms: link.record.Farms, Lost: link.record.Lost, Started: h.record.Started}
		if link.held != nil || link.record.Forward == nil || link.gaveUp == "" || farm.Redialing(now) || farm.AwaitsFirstDial(now) {
			return ""
		}
		causes = append(causes, link.gaveUp)
	}
	return strings.Join(causes, "; ")
}

// drainingWithForward returns draining that also drains once every forward the listener keeps was given up.
// A nil draining drains for that alone.
func (h *hub) drainingWithForward(draining func() (bool, string)) func() (bool, string) {
	return func() (bool, string) {
		if gaveUp := h.forwardsGivenUp(time.Now()); gaveUp != "" {
			return true, gaveUp
		}
		if draining == nil {
			return false, ""
		}
		return draining()
	}
}

// tailWriter keeps the last limit bytes written to it.
// One writer writes it, and it is read once that writer has ended.
type tailWriter struct {
	limit int
	data  []byte
}

// Write implements io.Writer by keeping the last limit bytes.
func (w *tailWriter) Write(p []byte) (int, error) {
	w.data = append(w.data, p...)
	if len(w.data) > w.limit {
		w.data = w.data[len(w.data)-w.limit:]
	}
	return len(p), nil
}

// lines returns the non-blank lines kept, trimmed and joined by "; ".
func (w *tailWriter) lines() string {
	var kept []string
	for line := range strings.Lines(string(w.data)) {
		if line = strings.TrimSpace(line); line != "" {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "; ")
}
