//go:build linux

// realtmux_pty_linux_test.go holds the pty harness the tmux suites attach their clients through,
// and the helpers that attach those clients.
//
// Linux-only: the pty harness needs a /dev/ptmx pseudo-terminal and sizes it with the TIOCSWINSZ ioctl.
// Neither has a portable equivalent.
// psmux's behaviour under a real pty is unverified anywhere in this repo.

package reedengine

import (
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/ptykit"
)

// attachGeometryPTY is a running child process attached to a real pty of a fixed initial size.
// It keeps the master file descriptor open, so a caller can drive further ioctls or reads against it.
type attachGeometryPTY struct {
	master *os.File
	cmd    *exec.Cmd

	// mu guards output, which the drain goroutine appends to.
	mu sync.Mutex
	// output is what the child wrote to the pty since the last forget.
	output strings.Builder
}

// drew reports whether the child has written text to the pty since the last forget.
func (p *attachGeometryPTY) drew(text string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Contains(p.output.String(), text)
}

// forget discards what the child has written to the pty so far, so a later drew sees only newer output.
func (p *attachGeometryPTY) forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.output.Reset()
}

// startInPTY opens a fresh pseudo-terminal sized to cols x rows.
// It starts argv[0] with the pty slave as its stdin, stdout and stderr.
// It sets Setsid and Setctty, which make the slave the controlling terminal.
// Ctty's zero value names fd 0 in the child's descriptor table, and fd 0 is the slave because stdin is wired to it.
//
// The master is drained continuously in a background goroutine, so the child never blocks writing to a full pty buffer.
// Both the master and the started process are torn down via t.Cleanup, so a failing assertion never leaks either.
func startInPTY(t *testing.T, argv []string, cols, rows int) *attachGeometryPTY {
	t.Helper()

	master, slave := ptykit.Open(t)

	// Size the pty before the child reads or writes it.
	// TIOCSWINSZ on either end of a pty pair sets the size both sides observe.
	// Setting it here makes the child's very first #{window_width} and #{window_height} match the test's size.
	size := &unix.Winsize{Col: uint16(cols), Row: uint16(rows)}
	if err := unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, size); err != nil {
		t.Fatalf("TIOCSWINSZ (%dx%d): %v", cols, rows, err)
	}

	cmd := execkit.Command(argv[0], argv[1:]...)
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.Env = append(os.Environ(), "TERM=xterm")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	startErr := cmd.Start()
	// The child keeps its own copy of the slave once started, or for good after a failed start.
	// The test needs only the master.
	slave.Close()
	if startErr != nil {
		t.Fatalf("start %v in pty: %v", argv, startErr)
	}

	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})

	pty := &attachGeometryPTY{master: master, cmd: cmd}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if err != nil {
				return
			}
			pty.mu.Lock()
			pty.output.Write(buf[:n])
			pty.mu.Unlock()
		}
	}()

	return pty
}

// waitForClientAttached polls list-clients until this session reports at least one attached client.
func waitForClientAttached(t *testing.T, e *Engine, timeout time.Duration) {
	t.Helper()
	waitUntil(t, timeout, "no tmux client ever attached to the session", func() bool {
		out, err := e.tmux.output("list-clients", "-t", exactSessionTarget(e.SessionName()))
		return err == nil && strings.TrimSpace(out) != ""
	})
}

// attachedSession is one session of a test server with one client attached to it.
type attachedSession struct {
	name   string
	paneID string
	client string
}

// attachOneClientPerSession attaches one client to each named session, in the order given, and waits for each to attach.
// It returns each session's active pane and the name of its client.
// The last session's client attaches last, so it is the server's most recently active client.
func attachOneClientPerSession(t *testing.T, e *Engine, names ...string) []attachedSession {
	t.Helper()
	sessions := make([]attachedSession, len(names))
	for i, name := range names {
		s := &sessions[i]
		s.name = name
		s.paneID = strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(name), "#{pane_id}"))
		startInPTY(t, []string{e.cfg.Tmux, "-L", e.Socket(), "attach-session", "-t", exactSessionTarget(name)}, 100, 30)
		waitUntil(t, 15*time.Second, "no client ever attached to session "+name, func() bool {
			out, err := e.tmux.output("list-clients", "-t", exactSessionTarget(name), "-F", "#{client_name}")
			s.client = strings.TrimSpace(out)
			return err == nil && s.client != ""
		})
	}
	return sessions
}
