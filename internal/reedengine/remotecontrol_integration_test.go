//go:build linux

// remotecontrol_integration_test.go drives ClientAgentPane against a real tmux server with two clients in two sessions.
// It also drives the remote-control mark read, markPaneRemoteControlOnVia and MarkRemoteControlOn.
// It holds the helper that attaches one client to each of several sessions.
// The helper uses the pty harness that attachgeometry_integration_test.go defines.

package reedengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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

// TestClientAgentPane_ReadsEachClientsOwnSession pins that each client's read names the active pane of its own session.
// The result does not depend on which client was active last.
func TestClientAgentPane_ReadsEachClientsOwnSession(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	const otherSession = "other"
	if err := e.tmux.run("new-session", "-d", "-s", otherSession); err != nil {
		t.Fatalf("new-session %s: %v", otherSession, err)
	}
	socketPath := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "#{socket_path}"))

	strandNames := map[string]string{e.SessionName(): "tc:orch", otherSession: "tc:a-task:agent"}
	sessions := attachOneClientPerSession(t, e, e.SessionName(), otherSession)
	for _, s := range sessions {
		if err := e.tmux.run("set-option", "-p", "-t", s.paneID, strandNamePaneOption, strandNames[s.name]); err != nil {
			t.Fatalf("set the strand name on %s: %v", s.paneID, err)
		}
	}

	for _, s := range sessions {
		got, err := ClientAgentPane(e.cfg.Tmux, socketPath, s.client)
		if err != nil {
			t.Errorf("ClientAgentPane(%q): %v", s.client, err)
			continue
		}
		if want := (AgentPane{PaneID: s.paneID, StrandName: strandNames[s.name]}); got != want {
			t.Errorf("ClientAgentPane(%q) in session %s = %+v; want %+v", s.client, s.name, got, want)
		}
	}
}

// TestClientAgentPane_ReadsTheMarkAndReportsWhatItCannotRead pins the RC mark read and what it cannot read:
// a pane with no strand name, a client that is not attached and a server that does not answer.
// The rows share one attached client and change its pane's options in turn, so the subtests run in order.
func TestClientAgentPane_ReadsTheMarkAndReportsWhatItCannotRead(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	s := attachOneClientPerSession(t, e, e.SessionName())[0]
	socketPath := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", s.paneID, "#{socket_path}"))
	setPaneOption := func(option, value string) {
		t.Helper()
		if value == "" {
			mustTmuxOutput(t, e, "set-option", "-p", "-u", "-t", s.paneID, option)
			return
		}
		mustTmuxOutput(t, e, "set-option", "-p", "-t", s.paneID, option, value)
	}

	t.Run("AgentPaneWithTheMark", func(t *testing.T) {
		setPaneOption(strandNamePaneOption, "scout")
		setPaneOption(remoteControlPaneOption, "1")

		got, err := ClientAgentPane(e.cfg.Tmux, socketPath, s.client)

		if err != nil {
			t.Fatalf("ClientAgentPane(%q): %v", s.client, err)
		}
		if want := (AgentPane{PaneID: s.paneID, StrandName: "scout", RemoteControlOn: true}); got != want {
			t.Errorf("ClientAgentPane(%q) = %+v; want %+v", s.client, got, want)
		}
	})

	t.Run("PaneWithNoStrandName", func(t *testing.T) {
		setPaneOption(strandNamePaneOption, "")
		setPaneOption(remoteControlPaneOption, "")

		got, err := ClientAgentPane(e.cfg.Tmux, socketPath, s.client)

		if err != nil {
			t.Fatalf("ClientAgentPane(%q): %v", s.client, err)
		}
		if want := (AgentPane{PaneID: s.paneID}); got != want {
			t.Errorf("ClientAgentPane(%q) = %+v; want %+v", s.client, got, want)
		}
	})

	t.Run("ClientNotListed", func(t *testing.T) {
		const client = "/dev/pts/no-such-client"

		_, err := ClientAgentPane(e.cfg.Tmux, socketPath, client)

		if want := `no client "` + client + `" is attached`; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ClientAgentPane(%q) error = %v; want it to contain %q", client, err, want)
		}
	})

	t.Run("TmuxError", func(t *testing.T) {
		_, err := ClientAgentPane(e.cfg.Tmux, filepath.Join(t.TempDir(), "no-server.sock"), s.client)

		if want := `read the active pane of client "` + s.client + `"`; err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ClientAgentPane on a socket nothing listens on error = %v; want it to contain %q", err, want)
		}
	})
}

// TestMarkPaneRemoteControlOn_AnUnknownPaneIsAnErrorNamingThePane pins an error that names the pane.
// The error is tmux's refusal of a pane that no longer exists, returned with the pane named.
func TestMarkPaneRemoteControlOn_AnUnknownPaneIsAnErrorNamingThePane(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	opened := strings.Fields(mustTmuxOutput(t, e, "new-window", "-d", "-P", "-F", "#{window_id} #{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())))
	window, pane := opened[0], opened[1]
	mustTmuxOutput(t, e, "kill-window", "-t", window)

	err := markPaneRemoteControlOnVia(e.tmux, pane)

	// tmux's own wording of the refusal differs between versions, so only reed's part is pinned.
	if want := "set the RC mark on pane " + pane; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("markPaneRemoteControlOnVia(%s) error = %v; want it to contain %q", pane, err, want)
	}
}

// TestMarkRemoteControlOn_MarksTheStrandsPane pins that the mark lands on the pane the strand is bound to.
// The test reads the mark back from tmux.
func TestMarkRemoteControlOn_MarksTheStrandsPane(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	pane := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{pane_id}"))
	if err := os.MkdirAll(e.stateDir(), 0o755); err != nil {
		t.Fatalf("mkdir state dir: %v", err)
	}
	st := &ReedState{Strands: []Strand{{GUID: "a", PaneID: pane, Display: render.Display{Anchor: render.AnchorOwnWindow}}}}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	if err := e.MarkRemoteControlOn("a"); err != nil {
		t.Fatalf("MarkRemoteControlOn: %v", err)
	}

	got := strings.TrimSpace(mustTmuxOutput(t, e, "show-options", "-p", "-v", "-t", pane, remoteControlPaneOption))
	if got != remoteControlPaneMark {
		t.Errorf("%s on pane %s = %q; want %q", remoteControlPaneOption, pane, got, remoteControlPaneMark)
	}
}
