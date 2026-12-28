//go:build !windows

// serverflow_integration_unix_test.go holds the serial real-server scenarios.
// Each rests on a POSIX shell, HOME or socket directory.

package reedengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestServerSerial_RealTmux holds the server scenarios that read or set process-wide state, so nothing here is parallel.
// One boots under a HOME of its own, and one boots under another TMUX_TMPDIR.
// One probes capabilities by scanning the socket directory every server of the binary shares.
// One replaces the tmux version probe and its floor cache.
// The scenario in its own body needs no process-wide state: it stops a server of its own and reads that server's status.
func TestServerSerial_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)

	t.Run("BootReadsNoOperatorConfig", bootReadsNoOperatorConfig)
	t.Run("BootSparesUnreachableServer", bootSparesAServerItCannotReach)
	t.Run("ProbeCapability", capabilityProbeLeavesNoSocket)
	t.Run("ShowToggleOutcome", toggleOutcomeShowsOnTheClickingClient)

	statusEndsWhenTheServerStopsAnswering(t)
}

// statusEndsWhenTheServerStopsAnswering pins that a status read of a server that is alive but stopped ends.
// Its error names the server, and the next read succeeds once the server runs again.
func statusEndsWhenTheServerStopsAnswering(t *testing.T) {
	t.Helper()
	e := newOwnServerEngine(t)
	pid, err := strconv.Atoi(paneField(t, e, exactSessionWindowTarget(e.SessionName()), "#{pid}"))
	if err != nil {
		t.Fatalf("parse the server's pid: %v", err)
	}
	resume := func() { _ = syscall.Kill(pid, syscall.SIGCONT) }
	t.Cleanup(resume)
	e.tmux.answerTimeout = 500 * time.Millisecond
	e.tmux.waitDelay = 100 * time.Millisecond
	if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
		t.Fatalf("stop the server: %v", err)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := e.Status()
		ended <- err
	}()
	if !pollkit.Until(time.Minute, tmuxPollInterval, func() bool { return len(ended) > 0 }) {
		t.Error("Status() still waits after a minute for a stopped tmux server; want an error, since it holds the op lock")
		resume()
	}
	if err := <-ended; !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), e.Socket()) {
		t.Errorf("Status() on a stopped tmux server error = %v; want a passed deadline that names the server %s", err, e.Socket())
	}
	resume()
	e.tmux.answerTimeout = tmuxAnswerTimeout
	e.tmux.waitDelay = tmuxWaitDelay
	if _, err := e.Status(); err != nil {
		t.Errorf("Status() once the tmux server runs again = %v; want nil", err)
	}
}

// bootSparesAServerItCannotReach pins that a worktree's boot never ends a live server it gets no answer from.
// With the server's socket file removed, the boot has the server make it again and joins it.
// Under another TMUX_TMPDIR it refuses, naming the server's pid, both socket paths and the variable to set.
// In both cases the sibling worktree's session lives on in the same server.
func bootSparesAServerItCannotReach(t *testing.T) {
	serverDir := os.Getenv("TMUX_TMPDIR")
	otherDir, err := os.MkdirTemp(serverDir, "o")
	if err != nil {
		t.Fatalf("make another socket base: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(otherDir) })
	socketUnder := func(base, key string) string {
		return filepath.Join(base, "tmux-"+strconv.Itoa(os.Getuid()), key)
	}

	hubDir := t.TempDir()
	first, second := newHubEngine(t, hubDir, "first", nil), newHubEngine(t, hubDir, "second", nil)
	shortenWaits(first)
	shortenWaits(second)
	if err := bootOwnServer(t, first); err != nil {
		t.Fatalf("Up() of the first worktree: %v", err)
	}
	// Without the kit's marker the server is judged as reed's own is.
	mustTmuxOutput(t, first, "set-option", "-gu", "@lym_test_server")
	serverPID := paneField(t, first, exactSessionWindowTarget(first.SessionName()), "#{pid}")
	assertFirstLives := func(when string) {
		t.Helper()
		if got := paneField(t, first, exactSessionWindowTarget(first.SessionName()), "#{pid}"); got != serverPID {
			t.Errorf("server pid of the first session after %s = %q, want %q", when, got, serverPID)
		}
	}

	t.Setenv("TMUX_TMPDIR", otherDir)
	_, err = second.Up()
	t.Setenv("TMUX_TMPDIR", serverDir)
	if err == nil {
		t.Fatal("Up() under another TMUX_TMPDIR = nil, want a refusal")
	}
	for _, want := range []string{"pid " + serverPID, socketUnder(serverDir, first.Socket()), socketUnder(otherDir, first.Socket()), "TMUX_TMPDIR=" + serverDir} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Up() under another TMUX_TMPDIR error = %q, want it to name %q", err, want)
		}
	}
	assertFirstLives("a boot under another TMUX_TMPDIR")

	if err := os.Remove(socketUnder(serverDir, first.Socket())); err != nil {
		t.Fatalf("remove the socket file: %v", err)
	}
	if _, err := second.Up(); err != nil {
		t.Fatalf("Up() with the socket file removed = %v, want the server to make it again", err)
	}
	assertFirstLives("a boot with the socket file removed")
	if got := paneField(t, second, exactSessionWindowTarget(second.SessionName()), "#{pid}"); got != serverPID {
		t.Errorf("server pid of the second session = %q, want the first session's %q", got, serverPID)
	}
}
