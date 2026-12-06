//go:build linux

// attachgeometry_integration_test.go holds the pty harness the tmux-tier suites attach their clients through.
// It holds no test function: the attach handover itself is driven by attach_integration_test.go.
//
// Linux-only: the pty harness below is built directly on golang.org/x/sys/unix's /dev/ptmx ioctls:
// TIOCSPTLCK, TIOCGPTN and TIOCSWINSZ, which have no portable equivalent.
// psmux's behaviour under a real pty is unverified anywhere in this repo.
// This file must not attempt to compile off Linux.

package reedengine

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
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

// startInPTY opens a fresh /dev/ptmx master sized to cols x rows and starts argv[0] with the pty
// slave as its stdin, stdout and stderr.
// It sets Setsid and Setctty, which make the slave the controlling terminal.
// Ctty's zero value names fd 0 in the child's descriptor table, and fd 0 is the slave because stdin is wired to it.
//
// The master is drained continuously in a background goroutine, so the child never blocks writing to
// a full pty buffer.
// Both the master and the started process are torn down via t.Cleanup, so a failing assertion never leaks either.
func startInPTY(t *testing.T, argv []string, cols, rows int) *attachGeometryPTY {
	t.Helper()

	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open /dev/ptmx: %v", err)
	}
	fd := int(master.Fd())

	// Clear the slave's lock before it can be opened: /dev/ptmx starts every new pty locked.
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		master.Close()
		t.Fatalf("TIOCSPTLCK (clear pty lock): %v", err)
	}
	slaveNum, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		master.Close()
		t.Fatalf("TIOCGPTN (resolve slave number): %v", err)
	}
	// Size the pty before the child reads or writes it: TIOCSWINSZ on either end of a pty pair sets
	// the size both sides observe.
	// Setting it here makes the child's very first #{window_width} and #{window_height} match the test's size.
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: uint16(cols), Row: uint16(rows)}); err != nil {
		master.Close()
		t.Fatalf("TIOCSWINSZ (%dx%d): %v", cols, rows, err)
	}

	slavePath := "/dev/pts/" + strconv.Itoa(slaveNum)
	slave, err := os.OpenFile(slavePath, os.O_RDWR, 0)
	if err != nil {
		master.Close()
		t.Fatalf("open pty slave %s: %v", slavePath, err)
	}

	cmd := exec.Command(argv[0], argv[1:]...)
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
		master.Close()
		t.Fatalf("start %v in pty: %v", argv, startErr)
	}

	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = master.Close()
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
