// forward.go keeps the SSH session whose reverse forward carries a farm's connection to the listener.
// It serves a machine that takes no inbound connection, and records whether that forward holds.

package farmlisten

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ForwardReadyLine is the line a forward's session prints on its stdout once its reverse forward holds.
const ForwardReadyLine = "lymfarm-forward-ready"

// forwardWaitFirst is the wait before the session that follows one that ended.
// It doubles to farmwire.RedialBackoffCeiling while no session's forward holds, as a farm server's dial loop waits.
const forwardWaitFirst = time.Second

// forwardAttempts caps the sessions in a row whose forward never held.
// The listener then drains, so a later gate call starts one that tries again.
const forwardAttempts = 20

// forwardStderrTail bounds the bytes of a session's stderr its cause keeps.
const forwardStderrTail = 2048

// forwardWaitDelay bounds the wait for a session's pipes once ssh has ended,
// so a process ssh started that holds them never holds up the listener's end.
const forwardWaitDelay = 5 * time.Second

// Forward is the SSH session that carries a farm's connection to the listener.
// It serves a machine that takes no inbound connection but reaches the farm machine over SSH.
type Forward struct {
	// Destination is the farm machine's SSH destination, as the state record names it.
	Destination string
	// Command returns the session's command, which ends with ctx.
	// The session forwards a port on the farm machine's loopback to the listener.
	// It prints ForwardReadyLine on its stdout once that forward holds, and it holds while its stdin stays open.
	Command func(ctx context.Context) *exec.Cmd
}

// ForwardState is the SSH session that carries a farm's connection to the listener.
// A listener keeps one on a machine that takes no inbound connection.
type ForwardState struct {
	// Destination is the farm machine's SSH destination.
	Destination string `json:"destination"`
	// Up says the session's reverse forward holds.
	Up bool `json:"up"`
	// Since is when the forward last came to hold, zero while it does not hold.
	Since time.Time `json:"since,omitzero"`
	// Cause says why the last session ended, with the way forward; empty while the forward holds or before a session ended.
	Cause string `json:"cause,omitempty"`
}

// keepForward keeps forward's session until ctx ends, starting the next one after each that ends.
// It waits forwardWaitFirst after a session whose forward held, and doubles the wait while no session's forward holds.
// It records in the state record whether the forward holds, and why the last session ended.
// After forwardAttempts sessions in a row whose forward never held it returns the cause it gave up on;
// it returns "" once ctx ends.
func (h *hub) keepForward(ctx context.Context, forward Forward) (gaveUp string) {
	wait, failed, warned := forwardWaitFirst, 0, false
	for {
		held, cause := h.runForward(ctx, forward, failed == 0)
		if ctx.Err() != nil {
			return ""
		}
		if held {
			wait, failed, warned = forwardWaitFirst, 0, false
		} else {
			failed++
		}
		// A session that fails each wait is news only at the first failure since the forward last held.
		log := logger.Debug
		if !warned {
			log, warned = logger.Warn, true
		}
		log("farmlisten: the SSH session that carries the farm's connection ended", "destination", forward.Destination, "cause", cause)
		h.setForward(false, cause)
		if failed >= forwardAttempts {
			return fmt.Sprintf("%d SSH sessions to %s in a row ended before their forward held, the last because %s", failed, forward.Destination, cause)
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(wait):
		}
		if !held {
			wait = min(2*wait, farmwire.RedialBackoffCeiling)
		}
	}
}

// runForward runs one session of forward until it ends, and returns whether its forward held and why it ended.
// lifecycle logs the session's start and end at Info, and otherwise at Debug, for a retry within a failing episode.
func (h *hub) runForward(ctx context.Context, forward Forward, lifecycle bool) (held bool, cause string) {
	log := logger.Debug
	if lifecycle {
		log = logger.Info
	}
	cmd := forward.Command(ctx)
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
		if !held && lines.Text() == ForwardReadyLine {
			held = true
			logger.Info("farmlisten: the SSH forward that carries the farm's connection holds", "destination", forward.Destination)
			h.setForward(true, "")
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
	listen := configengine.KeyName(gaterun.ConfigModule, gateslot.FarmListenKey)
	return fmt.Sprintf("the SSH session to %s that carries the farm's connection ended: %v%s; "+
		"way forward: when ssh names a remote port forwarding that failed or was refused, run the farm machine's setup script, which `lym gate farm pair` writes, once more there, which allows the forward, "+
		"or, when another process on the farm machine holds the port of %s, run `lym config gate --layer machine --unset %s` and then `lym gate farm pair`, which picks another port; "+
		"otherwise check that the farm machine answers over SSH", destination, err, printed, listen, gateslot.FarmListenKey)
}

// setForward records whether the forward holds, and cause, why its last session ended.
func (h *hub) setForward(held bool, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.record.Forward
	state.Up, state.Cause, state.Since = held, cause, time.Time{}
	if held {
		state.Since = time.Now().UTC()
	}
	h.writeRecord()
}

// giveUpForward keeps cause, which makes the listener drain.
func (h *hub) giveUpForward(cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.forwardGaveUp = cause
}

// drainingWithForward returns draining that also drains once the forward was given up.
// A nil draining drains for that alone.
func (h *hub) drainingWithForward(draining func() (bool, string)) func() (bool, string) {
	return func() (bool, string) {
		h.mu.Lock()
		gaveUp := h.forwardGaveUp
		h.mu.Unlock()
		if gaveUp != "" {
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
