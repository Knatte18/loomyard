//go:build linux

// follow_integration_test.go proves the follow state against a real tmux with a real attached client.
// A select-window moves the attached client.
// A run start, FollowRun and FollowSession each land it on the agent window.
// A session name with a space and a hash, and an unknown session, behave as real tmux targets;
// a resume of a live session changes no follow state.
// The decisions behind the moves are pinned by follow_test.go and windoworderplan_test.go.

package reedengine

import (
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFollow_RealTmux runs its steps in order on one cold session with one attached client.
func TestFollow_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newColdScratchEngine(t)
	shortenWaits(e)
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	session := exactSessionWindowTarget(e.SessionName())
	display := func(target, format string) string {
		t.Helper()
		return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", target, format))
	}
	currentWindow := func() string {
		t.Helper()
		return display(session, "#{window_id}")
	}
	selectWindow := func(window string) {
		t.Helper()
		mustTmuxOutput(t, e, "select-window", "-t", window)
	}
	setFollow := func(value string) {
		t.Helper()
		mustTmuxOutput(t, e, "set-option", "-t", session, followSessionOption, value)
	}
	assertFollow := func(want string) {
		t.Helper()
		if got := display(session, "#{"+followSessionOption+"}"); got != want {
			t.Errorf("%s = %q, want %q", followSessionOption, got, want)
		}
	}
	clientNames := func() []string {
		t.Helper()
		return strings.Fields(mustTmuxOutput(t, e, "list-clients", "-t", exactSessionTarget(e.SessionName()), "-F", "#{client_name}"))
	}
	// assertClientOn asserts the one attached client shows window right now.
	assertClientOn := func(window, what string) {
		t.Helper()
		clients := clientNames()
		if len(clients) != 1 {
			t.Fatalf("%s: attached clients = %v, want one", what, clients)
		}
		if got := display(clients[0], "#{window_id}"); got != window {
			t.Errorf("%s: client %s shows window %s, want %s", what, clients[0], got, window)
		}
	}
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil || st.SelvagePaneID == "" {
		t.Fatalf("LoadState = (%+v, %v), want a persisted SelvagePaneID", st, err)
	}
	shell := windowOfPane(t, e, st.SelvagePaneID)
	startInPTY(t, append([]string{e.cfg.Tmux}, e.AttachArgv(120, 30)...), 120, 30)
	waitUntil(t, 15*time.Second, "the attached client never showed the shell window", func() bool {
		clients := clientNames()
		return len(clients) == 1 && display(clients[0], "#{window_id}") == shell
	})
	socketPath := display(session, "#{socket_path}")

	var agentWindow string
	t.Run("ABootedSessionFollowsAndANewAgentMovesTheAttachedClient", func(t *testing.T) {
		assertFollow("on")
		agent, err := e.AddStrand(AddSpec{NameOverride: "agent", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
		if err != nil {
			t.Fatalf("AddStrand(agent): %v", err)
		}
		agentWindow = windowOfPane(t, e, agent.PaneID)
		assertClientOn(agentWindow, "after the agent add")
	})

	t.Run("FollowRunTurnsFollowOnAndMovesTheClient", func(t *testing.T) {
		setFollow("off")
		selectWindow(shell)
		assertClientOn(shell, "after select-window")

		if err := e.FollowRun(); err != nil {
			t.Fatalf("FollowRun: %v", err)
		}

		assertFollow("on")
		assertClientOn(agentWindow, "after FollowRun")
	})

	t.Run("FollowSessionTurnsFollowOnAndMovesTheClient", func(t *testing.T) {
		setFollow("off")
		selectWindow(shell)

		if err := FollowSession(e.cfg.Tmux, socketPath, e.SessionName()); err != nil {
			t.Fatalf("FollowSession: %v", err)
		}

		assertFollow("on")
		assertClientOn(agentWindow, "after FollowSession")
	})

	t.Run("FollowSessionTakesASessionNameWithASpaceAndAHashAndRefusesAnUnknownOne", func(t *testing.T) {
		odd := e.SessionName() + " my sess #1"
		mustTmuxOutput(t, e, "new-session", "-d", "-s", odd)
		t.Cleanup(func() { _ = e.tmux.run("kill-session", "-t", exactSessionTarget(odd)) })
		oddTarget := exactSessionWindowTarget(odd)
		window := strings.TrimSpace(mustTmuxOutput(t, e, "new-window", "-d", "-P", "-F", "#{window_id}", "-t", oddTarget))
		mustTmuxOutput(t, e, "set-option", "-w", "-t", window, ownWindowOption, "1")

		if err := FollowSession(e.cfg.Tmux, socketPath, odd); err != nil {
			t.Fatalf("FollowSession(%q): %v", odd, err)
		}
		if got := display(oddTarget, "#{window_id}"); got != window {
			t.Errorf("current window of %q = %s, want %s", odd, got, window)
		}
		if got := display(oddTarget, "#{"+followSessionOption+"}"); got != "on" {
			t.Errorf("%s of %q = %q, want on", followSessionOption, odd, got)
		}

		if err := FollowSession(e.cfg.Tmux, socketPath, "no-such-session"); err == nil {
			t.Error("FollowSession on an unknown session = nil, want an error")
		} else if !strings.Contains(err.Error(), `session "no-such-session"`) {
			t.Errorf("FollowSession on an unknown session error = %q, want it to name the session", err)
		}
	})

	t.Run("AResumeOfALiveSessionChangesNoFollowState", func(t *testing.T) {
		setFollow("off")
		selectWindow(shell)

		if _, err := e.Resume(); err != nil {
			t.Fatalf("Resume: %v", err)
		}

		assertFollow("off")
		if got := currentWindow(); got != shell {
			t.Errorf("current window = %s after Resume, want the viewer left on the shell %s", got, shell)
		}
	})
}
