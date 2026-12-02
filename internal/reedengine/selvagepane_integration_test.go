// selvagepane_integration_test.go proves the Selvage pane's create path against a real tmux.
// The pane is split below the bottommost pane of a window of stacked panes and spans the window's width.
// It starts in the pane directory with the configured shell and is recorded as the console pane.

package reedengine

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// paneGeometry is the top row and width tmux reports for a pane.
type paneGeometry struct{ top, width int }

// paneGeometries reads the top row and width of every pane of window from tmux, by pane id.
func paneGeometries(t *testing.T, e *Engine, window string) map[string]paneGeometry {
	t.Helper()
	out := mustTmuxOutput(t, e, "list-panes", "-t", window, "-F", "#{pane_id} #{pane_top} #{pane_width}")
	geometries := map[string]paneGeometry{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			t.Fatalf("list-panes line %q, want a pane id, a top and a width", line)
		}
		top, topErr := strconv.Atoi(fields[1])
		width, widthErr := strconv.Atoi(fields[2])
		if topErr != nil || widthErr != nil {
			t.Fatalf("list-panes line %q holds a non-numeric field", line)
		}
		geometries[fields[0]] = paneGeometry{top: top, width: width}
	}
	return geometries
}

// TestEnsureSelvagePaneLocked_SplitsOnceBelowTheBottommostPane pins the Selvage create path on two stacked panes:
//   - the split targets the bottommost pane, with -f and without -b,
//     so the new pane lands below every other pane and spans the whole window's width;
//   - the pane starts in Geometry.PaneCwd, not AnchorPath, which the test makes differ;
//   - the shell is the trailing shell-command argument of split-window, never typed with send-keys;
//   - the new pane's id is recorded onto the state and persisted, and the pane carries the console marker.
func TestEnsureSelvagePaneLocked_SplitsOnceBelowTheBottommostPane(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	e.geom.PaneCwd = t.TempDir()
	topPane := firstPaneOf(t, e)
	bottomPane := strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-v", "-t", topPane, "-P", "-F", "#{pane_id}"))
	window := windowOfPane(t, e, topPane)
	before := paneGeometries(t, e, window)
	windowWidth, err := strconv.Atoi(strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", window, "#{window_width}")))
	if err != nil {
		t.Fatalf("window_width: %v", err)
	}
	calls := recordTmuxCalls(t, e)

	st := &ReedState{Socket: e.Socket(), Session: e.SessionName()}
	if err := e.ensureSelvagePaneLocked(st); err != nil {
		t.Fatalf("ensureSelvagePaneLocked: %v", err)
	}

	after := paneGeometries(t, e, window)
	created, listed := after[st.SelvagePaneID]
	if !listed || before[st.SelvagePaneID] != (paneGeometry{}) || len(after) != len(before)+1 {
		t.Fatalf("panes after = %v, want %s added to %v", after, st.SelvagePaneID, before)
	}
	// The split shrinks the panes above it, so the new pane is compared with where they sit afterwards.
	for paneID, other := range after {
		if paneID != st.SelvagePaneID && created.top <= other.top {
			t.Errorf("Selvage pane top = %d, want it below pane %s at %d", created.top, paneID, other.top)
		}
	}
	if created.width != windowWidth {
		t.Errorf("Selvage pane width = %d, want the window's width %d", created.width, windowWidth)
	}

	splitArgs := calls.LastArgv("split-window")
	flagValue := func(flag string) string {
		t.Helper()
		at := slices.Index(splitArgs, flag)
		if at < 0 || at+1 >= len(splitArgs) {
			t.Fatalf("split-window argv %v has no %s with a value", splitArgs, flag)
		}
		return splitArgs[at+1]
	}
	if slices.Contains(splitArgs, "-b") {
		t.Errorf("split-window argv %v carries -b; want no -b (Selvage splits below, not above)", splitArgs)
	}
	if !slices.Contains(splitArgs, "-f") {
		t.Errorf("split-window argv %v carries no -f; want a split taking its rows from the whole window", splitArgs)
	}
	if got := flagValue("-t"); got != bottomPane {
		t.Errorf("split-window -t value = %q, want %q (the bottommost pane)", got, bottomPane)
	}
	if got := flagValue("-c"); got != e.geom.PaneCwd || got == e.geom.AnchorPath {
		t.Errorf("split-window -c value = %q, want Geometry.PaneCwd %q and not AnchorPath %q", got, e.geom.PaneCwd, e.geom.AnchorPath)
	}
	// The value after -F is the format; the launch line is the one argument after it.
	if at := slices.Index(splitArgs, "-F"); at < 0 || at+2 != len(splitArgs)-1 || splitArgs[at+2] != e.cfg.Shell {
		t.Errorf("split-window argv %v, want %q as its trailing shell-command argument", splitArgs, e.cfg.Shell)
	}
	if n := calls.Count("send-keys"); n != 0 {
		t.Errorf("send-keys calls = %d, want 0 (Selvage launches its own command on the split)", n)
	}

	wantPath, err := filepath.EvalSymlinks(e.geom.PaneCwd)
	if err != nil {
		t.Fatalf("resolve %s: %v", e.geom.PaneCwd, err)
	}
	waitUntil(t, 10*time.Second, "the Selvage pane never reported "+wantPath, func() bool {
		out, err := e.tmux.output("display-message", "-p", "-t", st.SelvagePaneID, "#{pane_current_path}")
		return err == nil && strings.TrimSpace(out) == wantPath
	})
	if got := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", st.SelvagePaneID, "#{"+consolePaneOption+"}")); got != "1" {
		t.Errorf("Selvage pane %s = %q, want the console marker 1", consolePaneOption, got)
	}
	persisted, err := LoadState(e.stateDir())
	if err != nil || persisted == nil || persisted.SelvagePaneID != st.SelvagePaneID {
		t.Errorf("persisted state = (%+v, %v), want SelvagePaneID %q", persisted, err, st.SelvagePaneID)
	}
}
