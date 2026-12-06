//go:build !windows

// sharedwindowresize_integration_test.go checks the window-resized hook of a shared window against a real tmux.

package reedengine

import (
	"strconv"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSharedWindowResizeHook_RealTmux pins the window-resized hook that a shared window's layout installs.
// A resize lays the panes out evenly again in the configured split, and a zoomed window stays zoomed.
// psmux lacks set-hook, so the file is not built on Windows.
func TestSharedWindowResizeHook_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	// sharedPair opens a window of two joined panes laid out as production lays a shared window out.
	sharedPair := func(t *testing.T, e *Engine) (window, first, second string) {
		t.Helper()
		window, first = openRawWindow(t, e, "pair")
		splitFlag, _, err := windowSplitLayout(e.cfg.WindowSplit)
		if err != nil {
			t.Fatalf("windowSplitLayout: %v", err)
		}
		second, err = e.joinGroupWindowLocked(window, []windowPane{{WindowID: window, Own: true, Group: "pair", PaneID: first}}, splitFlag)
		if err != nil {
			t.Fatalf("joinGroupWindowLocked: %v", err)
		}
		if warning := e.relayoutSharedWindowsLocked([]string{window}); warning != "" {
			t.Fatalf("relayoutSharedWindowsLocked = %q, want no warning", warning)
		}
		return window, first, second
	}
	grow := func(t *testing.T, e *Engine, window string) {
		t.Helper()
		grown := strconv.Itoa(ownWindowNumber(t, e, window, "#{window_width}") + 40)
		if err := e.tmux.run("resize-window", "-t", window, "-x", grown); err != nil {
			t.Fatalf("resize-window -x %s: %v", grown, err)
		}
	}

	t.Run("ResizeKeepsTheConfiguredSplitAndLeavesAZoomedWindowZoomed", func(t *testing.T) {
		t.Parallel()
		e := newSharedServerEngine(t)
		zoomed, zoomedFirst, _ := sharedPair(t, e)
		control, controlFirst, controlSecond := sharedPair(t, e)
		if err := e.tmux.run("resize-pane", "-t", controlFirst, "-x", "10"); err != nil {
			t.Fatalf("resize-pane: %v", err)
		}
		if err := e.tmux.run("resize-pane", "-Z", "-t", zoomedFirst); err != nil {
			t.Fatalf("resize-pane -Z: %v", err)
		}

		// The control window's hook fires after the zoomed window's, so its even layout shows the zoomed hook has run.
		grow(t, e, zoomed)
		grow(t, e, control)
		waitUntil(t, 10*time.Second, "the control window's panes never took equal widths", func() bool {
			difference := ownWindowNumber(t, e, controlFirst, "#{pane_width}") - ownWindowNumber(t, e, controlSecond, "#{pane_width}")
			return difference >= -1 && difference <= 1
		})

		if got := ownWindowDisplay(t, e, zoomed, "#{window_zoomed_flag}"); got != "1" {
			t.Errorf("window_zoomed_flag = %q after the resize, want the window left zoomed", got)
		}
	})

	t.Run("ResizeKeepsAHeightSplitStacked", func(t *testing.T) {
		t.Parallel()
		e := newSharedServerEngine(t)
		e.cfg.WindowSplit = "height"
		window, first, second := sharedPair(t, e)

		grow(t, e, window)

		waitUntil(t, 10*time.Second, "the shared window never kept the height split after a resize", func() bool {
			firstLeft, firstTop := ownWindowPaneOrigin(t, e, first)
			secondLeft, secondTop := ownWindowPaneOrigin(t, e, second)
			return firstLeft == secondLeft && firstTop != secondTop &&
				ownWindowNumber(t, e, first, "#{pane_width}") == ownWindowNumber(t, e, window, "#{window_width}")
		})
	})
}
