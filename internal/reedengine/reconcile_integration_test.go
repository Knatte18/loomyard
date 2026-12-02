// reconcile_integration_test.go proves how reconcileLocked looks up an own-window strand's pane on a real tmux.

package reedengine

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReconcileLocked_KeepsABindingFoundInAnotherSession pins that reconcile keeps a strand's binding.
// When the server-wide listing finds an own-window strand's pane in another session, reconcile kills nothing.
// It clears the binding when that lookup fails.
func TestReconcileLocked_KeepsABindingFoundInAnotherSession(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	tests := []struct {
		name string
		// arrange returns the engine to reconcile on and the pane id the strand binds.
		arrange  func(t *testing.T) (*Engine, string)
		wantKept bool
	}{
		{
			name: "FoundInAnotherSession",
			arrange: func(t *testing.T) (*Engine, string) {
				e := newSharedServerEngine(t)
				_, otherPane := openSecondSession(t, e)
				return e, otherPane
			},
			wantKept: true,
		},
		{
			name: "LookupFails",
			arrange: func(t *testing.T) (*Engine, string) {
				base := newSharedServerEngine(t)
				return engineOnSocket(base, base.geom.SocketKey+"-absent"), "%5"
			},
			wantKept: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, paneID := tt.arrange(t)
			fake := recordTmuxCalls(t, e)
			wantPaneID := ""
			if tt.wantKept {
				wantPaneID = paneID
			}

			st := &ReedState{Strands: []Strand{ownWindowTestStrand("o", paneID)}}
			killed, err := e.reconcileLocked(st, nil, nil)
			if err != nil {
				t.Fatalf("reconcileLocked: %v", err)
			}
			if len(killed) != 0 {
				t.Errorf("killed = %v, want none", killed)
			}
			if got := findStrandPaneID(st.Strands, "o"); got != wantPaneID {
				t.Errorf("strand PaneID = %q, want %q", got, wantPaneID)
			}
			if got := fake.Count(serverListVerb); got != 1 {
				t.Errorf("server-wide lookups = %d, want 1", got)
			}
			if got := fake.Count("kill-pane"); got != 0 {
				t.Errorf("kill-pane calls = %d, want none", got)
			}
		})
	}
}
