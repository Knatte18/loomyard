// window_integration_test.go proves OpenWindow against a real tmux.
// The window opens detached without moving the current window.
// It carries @lym_hidden and reads remain-on-exit off while the strands' window still reads on.
// It closes when its command exits, also when it exits at once.
// A second call while it is live starts nothing.
// One cold session serves every step.
// Against windows a session already holds, it leaves a visible window of its name alone and replaces a dead hidden one.
// It starts its command in the told directory, and with no session it creates nothing.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOpenWindow_RealTmux runs its steps in order on one cold session.
// It overrides the executable path so the window's `lym` is a stub that sleeps for its first argument's seconds.
func TestOpenWindow_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	stubDir := t.TempDir()
	stub := filepath.Join(stubDir, "lym")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nsleep \"$1\"\n"), 0o755); err != nil {
		t.Fatalf("write lym stub: %v", err)
	}

	e := newColdScratchEngine(t)
	e.executablePath = func() (string, error) { return stub, nil }
	if _, err := e.Up(); err != nil {
		t.Fatalf("Up: %v", err)
	}
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil || st.SelvagePaneID == "" {
		t.Fatalf("LoadState after Up = (%+v, %v), want a persisted SelvagePaneID", st, err)
	}
	strandWindow := windowOfPane(t, e, st.SelvagePaneID)
	currentWindow := func() string {
		t.Helper()
		out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{window_id}")
		if err != nil {
			t.Fatalf("current window: %v", err)
		}
		return strings.TrimSpace(out)
	}
	remainOnExit := func(window string) string {
		t.Helper()
		out, err := e.tmux.output("display-message", "-p", "-t", window, "#{remain-on-exit}")
		if err != nil {
			t.Fatalf("remain-on-exit of %s: %v", window, err)
		}
		return strings.TrimSpace(out)
	}
	windowListed := func(window string) bool {
		t.Helper()
		out, err := e.tmux.output("list-panes", "-s", "-t", exactSessionTarget(e.SessionName()), "-F", "#{window_id}")
		if err != nil {
			t.Fatalf("list windows: %v", err)
		}
		return slices.Contains(strings.Fields(out), window)
	}

	var opened WindowResult
	t.Run("OpensDetachedWithRemainOnExitOffAndLeavesTheStrandWindowOn", func(t *testing.T) {
		opened, err = e.OpenWindow("batten:one", []string{"300"})
		if err != nil {
			t.Fatalf("OpenWindow = %v, want nil", err)
		}
		if opened.Existing || opened.Name != "batten:one" || !strings.HasPrefix(opened.WindowID, "@") {
			t.Fatalf("OpenWindow = %+v, want a started window named batten:one with a window id", opened)
		}
		if got := currentWindow(); got != strandWindow {
			t.Errorf("current window = %q after opening, want it left on the strand window %q", got, strandWindow)
		}
		if got := remainOnExit(opened.WindowID); got != "off" {
			t.Errorf("new window remain-on-exit = %q, want off", got)
		}
		if got := remainOnExit(strandWindow); got != "on" {
			t.Errorf("strand window remain-on-exit = %q, want on", got)
		}
		hidden, err := e.tmux.output("display-message", "-p", "-t", opened.WindowID, "#{@lym_hidden}")
		if err != nil || strings.TrimSpace(hidden) != "1" {
			t.Errorf("new window @lym_hidden = (%q, %v), want 1", strings.TrimSpace(hidden), err)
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

	for _, tt := range []struct{ name, seconds string }{{"ClosesWhenItsCommandExits", "1"}, {"ClosesWhenItsCommandExitsAtOnce", "0"}} {
		t.Run(tt.name, func(t *testing.T) {
			res, err := e.OpenWindow("batten:"+tt.seconds, []string{tt.seconds})
			if err != nil {
				t.Fatalf("OpenWindow = %v, want nil", err)
			}
			waitUntil(t, 10*time.Second, "window "+res.WindowID+" never closed after its command exited", func() bool {
				return !windowListed(res.WindowID)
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

// TestOpenWindow_AgainstTheWindowsASessionHolds pins what OpenWindow reads from the session's windows.
// A window of the requested name that is not hidden is never returned or killed;
// a dead hidden one is killed by pane id and replaced.
// The told directory reaches the new window.
// A session that is gone gets ErrNoSession and no window.
func TestOpenWindow_AgainstTheWindowsASessionHolds(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	const name = "batten:slug"
	type priorWindow struct{ hidden, dead bool }
	tests := []struct {
		name string
		// prior is the window of the requested name the session already holds; nil holds none.
		prior   *priorWindow
		withDir bool
		// noSession ends the session before the call.
		noSession bool
		// seconds is the stub command's lifetime.
		seconds         string
		wantPriorKilled bool
	}{
		{name: "ALiveUnhiddenWindowOfThatNameIsNeitherReturnedNorKilledAndANewWindowOpens", prior: &priorWindow{}, seconds: "300"},
		{name: "ADeadUnhiddenWindowOfThatNameStaysAndANewWindowOpens", prior: &priorWindow{dead: true}, seconds: "300"},
		{name: "ADeadWindowOfThatNameIsKilledAndReplaced", prior: &priorWindow{hidden: true, dead: true}, seconds: "300", wantPriorKilled: true},
		{name: "AWorkingDirectoryReachesTheNewWindowCall", withDir: true, seconds: "300"},
		{name: "ASessionThatIsGoneGetsErrNoSessionAndNoWindow", noSession: true, seconds: "300"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			stub := lymSleepStub(t)
			e.executablePath = func() (string, error) { return stub, nil }
			var priorWindowID, priorPaneID string
			if tt.prior != nil {
				priorWindowID, priorPaneID = openRawWindow(t, e, name)
				if tt.prior.hidden {
					mustTmuxOutput(t, e, "set-option", "-w", "-t", priorWindowID, "@lym_hidden", "1")
				}
				if tt.prior.dead {
					leaveCorpse(t, e, priorWindowID, priorPaneID)
				}
			}
			dir := ""
			if tt.withDir {
				dir = t.TempDir()
			}
			if tt.noSession {
				mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
			}
			calls := recordTmuxCalls(t, e)

			got, err := e.OpenWindowIn(name, dir, []string{tt.seconds})

			if tt.noSession {
				if !errors.Is(err, ErrNoSession) {
					t.Fatalf("OpenWindowIn error = %v, want it to wrap %v", err, ErrNoSession)
				}
				if n := calls.Count("new-window"); n != 0 {
					t.Errorf("new-window calls = %d, want 0", n)
				}
				return
			}
			if err != nil {
				t.Fatalf("OpenWindowIn = %v, want nil", err)
			}
			if got.Existing || got.Name != name || !strings.HasPrefix(got.WindowID, "@") || got.WindowID == priorWindowID {
				t.Fatalf("OpenWindowIn = %+v, want a started window named %s, not the prior window %q", got, name, priorWindowID)
			}
			var killed []string
			for _, argv := range calls.ArgvFor("kill-pane") {
				killed = append(killed, argv[len(argv)-1])
			}
			var wantKilled []string
			if tt.wantPriorKilled {
				wantKilled = []string{priorPaneID}
			}
			if !slices.Equal(killed, wantKilled) {
				t.Errorf("kill-pane targets = %v, want %v", killed, wantKilled)
			}
			listed := sessionWindowIDs(t, e)
			if tt.prior != nil && slices.Contains(listed, priorWindowID) == tt.wantPriorKilled {
				t.Errorf("prior window %s listed = %v, want %v; windows %v", priorWindowID, tt.wantPriorKilled, !tt.wantPriorKilled, listed)
			}
			if !slices.Contains(listed, got.WindowID) {
				t.Errorf("new window %s is not listed; windows %v", got.WindowID, listed)
			}
			if !tt.withDir {
				return
			}
			newWindowArgv := calls.ArgvFor("new-window")[0]
			if at := slices.Index(newWindowArgv, "-c"); at < 0 || newWindowArgv[at+1] != dir {
				t.Errorf("new-window argv = %v, want -c %s", newWindowArgv, dir)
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
	}
}
