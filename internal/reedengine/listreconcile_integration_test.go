// listreconcile_integration_test.go proves the reconcile listing that moves strand panes left in the shell window.
// Those panes move into windows of their own, and the tests read what tmux lists for a real session before and after.

package reedengine

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// shellPaneKind names what one pane of the shell window, or one strand binding, is in a row of the listing test.
type shellPaneKind int

const (
	// shellSelvage is the window's first pane, recorded as the Selvage pane and bound to no strand.
	shellSelvage shellPaneKind = iota
	// shellBound is a live pane in the shell window with a strand bound to it.
	shellBound
	// shellBoundDead is a dead pane kept by remain-on-exit in the shell window with a strand bound to it.
	shellBoundDead
	// shellUnbound is a live pane in the shell window that no strand holds.
	shellUnbound
	// boundToAbsentPane is a strand bound to a pane tmux no longer lists; it adds no pane to the window.
	boundToAbsentPane
)

// TestListReconcilePanesLocked_MovesShellWindowStrandsOnRealTmux drives the shared reconcile listing.
// It runs against a real session: the strand panes left in the shell window move out into windows of their own,
// and the listings returned are the ones tmux gives after the move.
// A row's panes are listed in window order, the first being the session's own pane.
func TestListReconcilePanesLocked_MovesShellWindowStrandsOnRealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name        string
		marked      bool
		panes       []shellPaneKind
		sessionGone bool
		wantMoved   []int
		wantLive    []int
	}{
		{
			name:      "SelvagePlusTwoBoundPanesMovesBoth",
			panes:     []shellPaneKind{shellSelvage, shellBound, shellBound},
			wantMoved: []int{1, 2},
			wantLive:  []int{0},
		},
		{
			name:     "UnboundPaneBesideSelvageMovesNothing",
			panes:    []shellPaneKind{shellSelvage, shellUnbound, boundToAbsentPane},
			wantLive: []int{0, 1},
		},
		{
			name:      "DeadBoundPaneBesideSelvageMoves",
			panes:     []shellPaneKind{shellSelvage, shellBoundDead},
			wantMoved: []int{1},
			wantLive:  []int{0},
		},
		{
			name:     "SoleBoundPaneWithoutSelvageStays",
			marked:   true,
			panes:    []shellPaneKind{shellBound},
			wantLive: []int{0},
		},
		{
			name:      "TwoBoundPanesWithoutSelvageMoveTheFirstOnly",
			marked:    true,
			panes:     []shellPaneKind{shellBound, shellBound},
			wantMoved: []int{0},
			wantLive:  []int{1},
		},
		{
			name:     "NoSelvageAndNoMarkedWindowMovesNothing",
			panes:    []shellPaneKind{shellBound, shellBound},
			wantLive: []int{0, 1},
		},
		{
			name:        "FailedFirstListingIsReturned",
			panes:       []shellPaneKind{shellSelvage, shellBound},
			sessionGone: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			first := strings.Fields(mustTmuxOutput(t, e, "display-message", "-p", "-t", exactSessionWindowTarget(e.SessionName()), "#{pane_id} #{window_id}"))
			shellWindow := first[1]
			if tt.marked {
				mustTmuxOutput(t, e, "set-option", "-w", "-t", shellWindow, "@lym_strands", "1")
			}
			if slices.Contains(tt.panes, shellBoundDead) {
				mustTmuxOutput(t, e, "set-option", "-w", "-t", shellWindow, "remain-on-exit", "on")
			}
			st := &ReedState{}
			ids := make([]string, len(tt.panes))
			for i, kind := range tt.panes {
				switch {
				case i == 0:
					ids[i] = first[0]
				case kind == boundToAbsentPane:
					ids[i] = openPane(t, e, paneAbsent)
				case kind == shellBoundDead:
					ids[i] = strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", shellWindow, "true"))
					paneID := ids[i]
					waitUntil(t, 10*time.Second, "pane "+paneID+" never died", func() bool {
						out, err := e.tmux.output("display-message", "-p", "-t", paneID, "#{pane_dead}")
						return err == nil && strings.TrimSpace(out) == "1"
					})
				default:
					ids[i] = strings.TrimSpace(mustTmuxOutput(t, e, "split-window", "-d", "-P", "-F", "#{pane_id}", "-t", shellWindow))
				}
				switch kind {
				case shellSelvage:
					st.SelvagePaneID = ids[i]
				case shellBound, shellBoundDead, boundToAbsentPane:
					guid := "s" + strconv.Itoa(i)
					// The anchor and group an older binary left; a moved strand reads own-window with no group afterwards.
					st.Strands = append(st.Strands, Strand{GUID: guid, Name: guid, PaneID: ids[i], Display: render.Display{Anchor: render.Anchor("legacy"), Window: "g"}})
				}
			}
			shellWindowOrder := strings.Fields(mustTmuxOutput(t, e, "list-panes", "-t", shellWindow, "-F", "#{pane_id}"))
			if tt.sessionGone {
				mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
			}
			calls := recordTmuxCalls(t, e)

			live, windows, err := e.listReconcilePanesLocked(st)
			if tt.sessionGone {
				if err == nil {
					t.Fatal("listReconcilePanesLocked() = nil error, want the failed first listing returned")
				}
				return
			}
			if err != nil {
				t.Fatalf("listReconcilePanesLocked() error = %v", err)
			}

			var movedIDs []string
			for _, i := range tt.wantMoved {
				movedIDs = append(movedIDs, ids[i])
			}
			var wantBreaks []string
			for _, id := range shellWindowOrder {
				if slices.Contains(movedIDs, id) {
					wantBreaks = append(wantBreaks, id)
				}
			}
			var breaks []string
			for _, argv := range calls.ArgvFor("break-pane") {
				breaks = append(breaks, argv[slices.Index(argv, "-s")+1])
				if target := argv[slices.Index(argv, "-t")+1]; target != shellWindow {
					t.Errorf("break-pane target = %q, want the shell window %q", target, shellWindow)
				}
			}
			if !slices.Equal(breaks, wantBreaks) {
				t.Errorf("break-pane sources = %v, want %v", breaks, wantBreaks)
			}
			for _, strand := range st.Strands {
				moved := strand.Display.Anchor == render.AnchorOwnWindow && strand.Display.Window == ""
				if wantMoved := slices.Contains(wantBreaks, strand.PaneID); moved != wantMoved {
					t.Errorf("strand %s display = %+v, moved = %v, want moved = %v", strand.GUID, strand.Display, moved, wantMoved)
				}
			}
			for _, paneID := range wantBreaks {
				window := windowOfPane(t, e, paneID)
				if window == shellWindow {
					t.Errorf("moved pane %s is still in the shell window %s", paneID, shellWindow)
				}
				if own := strings.TrimSpace(mustTmuxOutput(t, e, "display-message", "-p", "-t", window, "#{@lym_own}")); own != "1" {
					t.Errorf("moved pane %s window %s @lym_own = %q, want 1", paneID, window, own)
				}
			}

			var gotLive, wantLive []string
			for _, p := range live {
				gotLive = append(gotLive, p.ID)
			}
			for _, i := range tt.wantLive {
				wantLive = append(wantLive, ids[i])
			}
			if !slices.Equal(gotLive, wantLive) {
				t.Errorf("returned panes = %v, want %v", gotLive, wantLive)
			}
			var gotWindowPanes []string
			for _, w := range windows {
				gotWindowPanes = append(gotWindowPanes, w.PaneID)
			}
			sessionPanes := sessionPaneIDs(t, e)
			slices.Sort(gotWindowPanes)
			slices.Sort(sessionPanes)
			if !slices.Equal(gotWindowPanes, sessionPanes) {
				t.Errorf("returned window panes = %v, want every pane tmux lists for the session %v", gotWindowPanes, sessionPanes)
			}
		})
	}
}
