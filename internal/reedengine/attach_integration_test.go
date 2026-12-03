//go:build linux

// attach_integration_test.go drives ClientAttached and AttachArgv against a real tmux with a real attached client.
// It pins the client check across a session with no client, one with a client and one that is gone.
// It pins the window the attach selects and the warning for a client of another size.
// The client is attached through the pty harness that attachgeometry_integration_test.go defines.

package reedengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAttachArgv_RealTmux pins what AttachArgv reads of a real session.
// With no other client it selects the agent's window and reads no follow state.
// Beside a client of another size it warns once, and it selects while follow is unset and not while it reads off.
// It never writes the follow state.
// The steps run in order on one session and the logger is captured process-wide, so it does not call t.Parallel.
func TestAttachArgv_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	agent, err := e.AddStrand(AddSpec{NameOverride: "agent", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}
	selecting := append(wantBareAttachArgv(e), ";", "select-window", "-t", windowOfPane(t, e, agent.PaneID))
	session := exactSessionWindowTarget(e.SessionName())
	calls := recordTmuxCalls(t, e)
	buf := logcapture.CaptureVerbose(t)
	attach := func(t *testing.T, cols, rows int, want []string, wantFollowReads int) (warnings []string) {
		t.Helper()
		before := len(calls.Calls())
		buf.Reset()
		if got := e.AttachArgv(cols, rows); !slices.Equal(got, want) {
			t.Errorf("AttachArgv(%d, %d) = %v, want %v", cols, rows, got, want)
		}
		followReads := 0
		for _, call := range calls.Calls()[before:] {
			if call[0] == "set-option" && slices.Contains(call, followSessionOption) {
				t.Errorf("attach issued %v, want it never to write the follow state", call)
			}
			if call[0] == "display-message" && call[len(call)-1] == "#{"+followSessionOption+"}" {
				followReads++
			}
		}
		if followReads != wantFollowReads {
			t.Errorf("follow reads = %d, want %d", followReads, wantFollowReads)
		}
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.Contains(line, "reed: another client is attached") {
				warnings = append(warnings, line)
			}
		}
		return warnings
	}

	t.Run("NoOtherClientSelectsTheAgent", func(t *testing.T) {
		if warnings := attach(t, 80, 24, selecting, 0); len(warnings) != 0 {
			t.Errorf("warnings = %q, want none with no other client", warnings)
		}
	})

	client := attachOneClientPerSession(t, e, e.SessionName())[0].client

	t.Run("AnotherClientWithFollowUnsetSelectsTheAgentAndWarnsOfItsSize", func(t *testing.T) {
		mustTmuxOutput(t, e, "set-option", "-u", "-t", session, followSessionOption)
		warnings := attach(t, 80, 24, selecting, 1)
		if len(warnings) != 1 {
			t.Fatalf("warnings = %q, want one", warnings)
		}
		for _, want := range []string{"client=" + client, "clientWidth=100", "clientHeight=30"} {
			if !strings.Contains(warnings[0], want) {
				t.Errorf("warning = %q, want it to contain %q", warnings[0], want)
			}
		}
	})

	t.Run("AnotherClientOfTheToldSizeWithFollowOffAppendsNothing", func(t *testing.T) {
		mustTmuxOutput(t, e, "set-option", "-t", session, followSessionOption, "off")
		if warnings := attach(t, 100, 30, wantBareAttachArgv(e), 1); len(warnings) != 0 {
			t.Errorf("warnings = %q, want none for a client of the told size", warnings)
		}
	})
}

// TestClientAttached_RealTmux pins that ClientAttached reports a session with no client, a real attached client,
// and a session that is gone.
// The steps run in order on one session of the shared server.
func TestClientAttached_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	assertAttached := func(t *testing.T, want bool) {
		t.Helper()
		got, err := e.ClientAttached()
		if err != nil {
			t.Fatalf("ClientAttached() error = %v; want nil", err)
		}
		if got != want {
			t.Errorf("ClientAttached() = %v; want %v", got, want)
		}
	}

	t.Run("NoClients", func(t *testing.T) {
		assertAttached(t, false)
	})
	t.Run("OneClientAttached", func(t *testing.T) {
		attachOneClientPerSession(t, e, e.SessionName())
		assertAttached(t, true)
	})
	t.Run("MissingSession", func(t *testing.T) {
		mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
		assertAttached(t, false)
	})
}
