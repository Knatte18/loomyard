//go:build !windows

// serverflow_integration_unix_test.go holds the serial real-server scenarios.
// Each rests on a POSIX shell, HOME or socket directory.

package reedengine

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestServerSerial_RealTmux holds the server scenarios that read or set process-wide state, so nothing here is parallel.
// One boots under a HOME of its own, and one boots under another TMUX_TMPDIR.
// One probes capabilities by scanning the socket directory every server of the binary shares.
// One replaces the tmux version probe and its floor cache.
func TestServerSerial_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)

	t.Run("BootReadsNoOperatorConfig", bootReadsNoOperatorConfig)
	t.Run("BootSparesUnreachableServer", bootSparesAServerItCannotReach)
	t.Run("ProbeCapability", capabilityProbeLeavesNoSocket)
	t.Run("ShowToggleOutcome", toggleOutcomeShowsOnTheClickingClient)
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
