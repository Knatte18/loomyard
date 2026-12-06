// window_integration_test.go proves OpenWindow against a real tmux.
// The window opens detached without moving the current window.
// It carries @lym_hidden and reads remain-on-exit off while the session's other windows keep their value.
// It closes when its command exits, also when it exits at once.
// A second call while it is live starts nothing.
// A dead hidden window of its name is killed and replaced, and the new window starts in the told directory.
// The decisions behind those outcomes are pinned by window_test.go.

package reedengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOpenWindow_RealTmux runs its steps in order on one session of the shared server.
// It overrides the executable path so the window's `lym` is a stub that sleeps for its first argument's seconds.
func TestOpenWindow_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	stub := lymSleepStub(t)
	e.executablePath = func() (string, error) { return stub, nil }
	strandWindow := windowOfPane(t, e, firstPaneOf(t, e))
	mustTmuxOutput(t, e, "set-option", "-w", "-t", strandWindow, "remain-on-exit", "on")
	currentWindow := func() string {
		t.Helper()
		return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{window_id}"))
	}
	remainOnExit := func(window string) string {
		t.Helper()
		return strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", window, "#{remain-on-exit}"))
	}

	var opened WindowResult
	t.Run("OpensDetachedWithRemainOnExitOffAndLeavesTheOtherWindowAlone", func(t *testing.T) {
		var err error
		opened, err = e.OpenWindow("batten:one", []string{"300"})
		if err != nil {
			t.Fatalf("OpenWindow = %v, want nil", err)
		}
		if opened.Existing || opened.Name != "batten:one" || !strings.HasPrefix(opened.WindowID, "@") {
			t.Fatalf("OpenWindow = %+v, want a started window named batten:one with a window id", opened)
		}
		if got := currentWindow(); got != strandWindow {
			t.Errorf("current window = %q after opening, want it left on the first window %q", got, strandWindow)
		}
		if got := remainOnExit(opened.WindowID); got != "off" {
			t.Errorf("new window remain-on-exit = %q, want off", got)
		}
		if got := remainOnExit(strandWindow); got != "on" {
			t.Errorf("first window remain-on-exit = %q, want on", got)
		}
		if got := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", opened.WindowID, "#{@lym_hidden}")); got != "1" {
			t.Errorf("new window @lym_hidden = %q, want 1", got)
		}
	})

	t.Run("ASecondCallWhileLiveStartsNothing", func(t *testing.T) {
		again, err := e.OpenWindow("batten:one", []string{"300"})
		if err != nil {
			t.Fatalf("OpenWindow (second) = %v, want nil", err)
		}
		if !again.Existing || again.WindowID != opened.WindowID {
			t.Errorf("OpenWindow (second) = %+v, want the existing window %q", again, opened.WindowID)
		}
	})

	t.Run("ADeadHiddenWindowOfThatNameIsKilledAndReplacedInTheToldDirectory", func(t *testing.T) {
		const name = "batten:dead"
		deadWindow, deadPane := openRawWindow(t, e, name)
		mustTmuxOutput(t, e, "set-option", "-w", "-t", deadWindow, "@lym_hidden", "1")
		leaveCorpse(t, e, deadWindow, deadPane)
		dir := t.TempDir()

		got, err := e.OpenWindowIn(name, dir, []string{"300"})

		if err != nil {
			t.Fatalf("OpenWindowIn = %v, want nil", err)
		}
		if got.Existing || got.WindowID == deadWindow || !strings.HasPrefix(got.WindowID, "@") {
			t.Fatalf("OpenWindowIn = %+v, want a started window other than the dead one %q", got, deadWindow)
		}
		listed := sessionWindowIDs(t, e)
		if slices.Contains(listed, deadWindow) || !slices.Contains(listed, got.WindowID) {
			t.Errorf("windows = %v, want the dead window %s gone and the new window %s listed", listed, deadWindow, got.WindowID)
		}
		wantPath, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatalf("resolve %s: %v", dir, err)
		}
		waitUntil(t, 10*time.Second, "the new window's pane never reported "+wantPath, func() bool {
			out, err := e.tmux.output("display-message", "-p", "-t", got.WindowID, "#{pane_current_path}")
			return err == nil && strings.TrimSpace(out) == wantPath
		})
	})

	for _, tt := range []struct{ name, seconds string }{{"ClosesWhenItsCommandExits", "1"}, {"ClosesWhenItsCommandExitsAtOnce", "0"}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			res, err := e.OpenWindow("batten:"+tt.seconds, []string{tt.seconds})
			if err != nil {
				t.Fatalf("OpenWindow = %v, want nil", err)
			}
			waitUntil(t, 10*time.Second, "window "+res.WindowID+" never closed after its command exited", func() bool {
				return !slices.Contains(sessionWindowIDs(t, e), res.WindowID)
			})
		})
	}
}

// lymSleepStub writes a `lym` stub that sleeps for its first argument's seconds and returns its path.
func lymSleepStub(t *testing.T) string {
	t.Helper()
	stub := filepath.Join(t.TempDir(), "lym")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nsleep \"$1\"\n"), 0o755); err != nil {
		t.Fatalf("write lym stub: %v", err)
	}
	return stub
}

// openRawWindow opens a detached window in e's session through tmux directly, named name when it is not empty.
// It returns the window id and the id of its one pane.
func openRawWindow(t *testing.T, e *Engine, name string) (windowID, paneID string) {
	t.Helper()
	args := []string{"new-window", "-d", "-P", "-F", "#{window_id} #{pane_id}", "-t", exactSessionWindowTarget(e.SessionName())}
	if name != "" {
		args = append(args, "-n", name)
	}
	args = append(args, "sleep 300")
	fields := strings.Fields(mustTmuxOutput(t, e, args...))
	if len(fields) != 2 {
		t.Fatalf("new-window printed %q, want a window id and a pane id", fields)
	}
	return fields[0], fields[1]
}

// leaveCorpse ends the command of the pane paneID in the window windowID and keeps the dead pane in its window.
func leaveCorpse(t *testing.T, e *Engine, windowID, paneID string) {
	t.Helper()
	mustTmuxOutput(t, e, "set-option", "-w", "-t", windowID, "remain-on-exit", "on")
	mustTmuxOutput(t, e, "respawn-pane", "-k", "-t", paneID, "true")
	waitUntil(t, 10*time.Second, "pane "+paneID+" never died", func() bool {
		out, err := e.tmux.output("display-message", "-p", "-t", paneID, "#{pane_dead}")
		return err == nil && strings.TrimSpace(out) == "1"
	})
}

// sessionWindowIDs returns the ids of the windows of e's session.
func sessionWindowIDs(t *testing.T, e *Engine) []string {
	t.Helper()
	return strings.Fields(mustTmuxOutput(t, e, "list-windows", "-t", exactSessionTarget(e.SessionName()), "-F", "#{window_id}"))
}
