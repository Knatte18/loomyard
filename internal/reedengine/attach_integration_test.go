//go:build linux

// attach_integration_test.go drives ClientAttached, ClientPIDs and AttachArgv against a real tmux.
// Its clients are real attached clients.
// It pins the client check across a session with no client, one with a client and one that is gone.
// It also pins the window the attach selects beside a client of another size.
// It also pins the exit status of a client whose session ends.
// A detached client exits 0 and leaves the session and its strand standing.
// The clients are attached through the pty harness that attachgeometry_integration_test.go defines.

package reedengine

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAttach_RealTmux walks one session through its clients, on one server.
// ClientAttached reads false with no client, and ClientPIDs lists none.
// ClientAttached reads true once a client attached through the argv of an attach with no size known.
// ClientPIDs then lists that client's process alone.
// AttachArgv reads the real window listing: it selects the agent's window with no other client.
// Beside another client it selects while follow is unset and not while follow reads off.
// DetachClients detaches that client: it exits 0, and the session and the agent's pane stay up.
// A second call with no client detaches none.
// A client attached to a session that is killed while the server lives on exits 0.
// ClientAttached then reads false for the missing session, and ClientPIDs lists none.
// A client attached to a session whose server is killed exits non-zero.
// A second session keeps the server running under tmux's exit-empty when the first is killed.
func TestAttach_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	agent, err := e.AddStrand(AddSpec{NameOverride: "agent", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}
	const otherSession = "attach-exit-status-other"
	if err := e.tmux.run("new-session", "-d", "-s", otherSession, "sleep 300"); err != nil {
		t.Fatalf("new-session %s: %v", otherSession, err)
	}
	selecting := append(wantBareAttachArgv(e), ";", "select-window", "-t", windowOfPane(t, e, agent.PaneID))
	session := exactSessionWindowTarget(e.SessionName())

	assertAttached := func(want bool, wantPIDs []int) {
		t.Helper()
		got, err := e.ClientAttached()
		if err != nil {
			t.Fatalf("ClientAttached() error = %v; want nil", err)
		}
		if got != want {
			t.Errorf("ClientAttached() = %v; want %v", got, want)
		}
		pids, err := e.ClientPIDs()
		if err != nil {
			t.Fatalf("ClientPIDs() error = %v; want nil", err)
		}
		if !slices.Equal(pids, wantPIDs) {
			t.Errorf("ClientPIDs() = %v; want %v", pids, wantPIDs)
		}
	}
	assertAttachArgv := func(cols, rows int, want []string) {
		t.Helper()
		if got := e.AttachArgv(cols, rows); !slices.Equal(got, want) {
			t.Errorf("AttachArgv(%d, %d) = %v, want %v", cols, rows, got, want)
		}
	}

	assertAttached(false, nil)
	assertAttachArgv(0, 0, selecting)

	const cols, rows = 100, 30
	detached := startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(0, 0)...), cols, rows)
	waitForClientAttached(t, e, 15*time.Second)
	if !proc.IsAlive(detached.cmd.Process.Pid) {
		t.Fatalf("attach-session process (pid %d) is not alive after attach was confirmed via list-clients", detached.cmd.Process.Pid)
	}
	assertAttached(true, []int{detached.cmd.Process.Pid})

	if err := e.tmux.run("set-option", "-u", "-t", session, followSessionOption); err != nil {
		t.Fatalf("unset follow: %v", err)
	}
	assertAttachArgv(80, 24, selecting)
	if err := e.tmux.run("set-option", "-t", session, followSessionOption, "off"); err != nil {
		t.Fatalf("set follow off: %v", err)
	}
	assertAttachArgv(80, 24, wantBareAttachArgv(e))

	exitCodeOf := func(client *attachGeometryPTY) int {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- client.cmd.Wait() }()
		select {
		case err := <-done:
			var exitErr *exec.ExitError
			switch {
			case err == nil:
				return 0
			case errors.As(err, &exitErr):
				return exitErr.ExitCode()
			default:
				t.Fatalf("wait for the attach client: %v", err)
			}
		case <-time.After(15 * time.Second):
			t.Fatal("the attach client did not exit within 15s")
		}
		return -1
	}

	if n, err := e.DetachClients(); n != 1 || err != nil {
		t.Fatalf("DetachClients() = (%d, %v); want (1, nil)", n, err)
	}
	if code := exitCodeOf(detached); code != 0 {
		t.Errorf("client exit status after it was detached = %d; want 0", code)
	}
	assertAttached(false, nil)
	if up, err := e.tmux.hasSession(e.SessionName()); err != nil || !up {
		t.Errorf("hasSession after the detach = (%v, %v); want (true, nil)", up, err)
	}
	panes, err := e.tmux.output("list-panes", "-a", "-F", "#{pane_id}")
	if err != nil || !slices.Contains(strings.Fields(panes), agent.PaneID) {
		t.Errorf("panes after the detach = %q, %v; want %s listed", panes, err, agent.PaneID)
	}
	if n, err := e.DetachClients(); n != 0 || err != nil {
		t.Errorf("DetachClients() with no client = (%d, %v); want (0, nil)", n, err)
	}

	endedSession := startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(0, 0)...), cols, rows)
	waitForClientAttached(t, e, 15*time.Second)
	assertAttached(true, []int{endedSession.cmd.Process.Pid})

	otherClient := startInPTY(t, append([]string{e.cfg.Tmux}, bareAttachArgv(e.Socket(), otherSession)...), cols, rows)
	waitUntil(t, 15*time.Second, "no tmux client ever attached to the second session", func() bool {
		out, err := e.tmux.output("list-clients", "-t", exactSessionTarget(otherSession))
		return err == nil && strings.TrimSpace(out) != ""
	})

	if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
		t.Fatalf("kill-session: %v", err)
	}
	if code := exitCodeOf(endedSession); code != 0 {
		t.Errorf("client exit status after its session was killed = %d; want 0", code)
	}
	assertAttached(false, nil)

	if err := e.tmux.run("kill-server"); err != nil {
		t.Logf("kill-server: %v", err)
	}
	if code := exitCodeOf(otherClient); code == 0 {
		t.Errorf("client exit status after the server was killed = 0; want non-zero")
	}
}
