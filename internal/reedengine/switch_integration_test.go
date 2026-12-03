//go:build linux

// switch_integration_test.go drives SwitchClient against a real tmux server with real attached clients.
// It steps one client across three sessions in id order from its own session and wraps at the end.
// It also expects an error for an unknown client and for a socket nothing listens on.
// The clients are attached through the pty harness that attachgeometry_integration_test.go defines.

package reedengine

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSwitchClient_StepsAClientFromItsOwnSessionInIDOrderAndWraps pins that a switch steps the client it moves.
// The step starts from that client's own session, whichever client attached last.
// A second client sits in the last session and stays there while the first steps through all three and wraps.
func TestSwitchClient_StepsAClientFromItsOwnSessionInIDOrderAndWraps(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newIntegrationEngine(t, "off")
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	// The booted session holds the lowest id; these two follow it.
	for _, name := range []string{"second", "third"} {
		if err := e.tmux.run("new-session", "-d", "-s", name); err != nil {
			t.Fatalf("new-session %s: %v", name, err)
		}
	}
	socketPath := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "#{socket_path}"))
	attached := attachOneClientPerSession(t, e, e.SessionName(), "third")
	mover, bystander := attached[0].client, attached[1].client
	sessionOf := func(client string) string {
		return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-c", client, "#{session_name}"))
	}

	steps := []struct {
		next bool
		want string
	}{
		{true, "second"},
		{true, "third"},
		{true, filepath.Base(e.geom.WorktreeRoot)},
		{false, "third"},
	}
	for _, step := range steps {
		if err := SwitchClient(e.cfg.Tmux, socketPath, mover, step.next); err != nil {
			t.Fatalf("SwitchClient(%q, next=%v): %v", mover, step.next, err)
		}
		waitUntil(t, 5*time.Second, "the client never reached session "+step.want, func() bool {
			return sessionOf(mover) == step.want
		})
	}
	if got := sessionOf(bystander); got != "third" {
		t.Errorf("the other client is in session %q after the steps, want it left in third", got)
	}

	if err := SwitchClient(e.cfg.Tmux, socketPath, "/dev/pts/no-such-client", true); err == nil {
		t.Error("SwitchClient with an unknown client = nil error, want one")
	}
	if err := SwitchClient(e.cfg.Tmux, filepath.Join(t.TempDir(), "no-server.sock"), mover, true); err == nil {
		t.Error("SwitchClient on a socket nothing listens on = nil error, want one")
	}
}

// mustTmuxOutput runs one tmux command on the engine's server and fails the test on error.
func mustTmuxOutput(t *testing.T, e *Engine, args ...string) string {
	t.Helper()
	out, err := e.tmux.output(args...)
	if err != nil {
		t.Fatalf("tmux %v: %v", args, err)
	}
	return out
}
