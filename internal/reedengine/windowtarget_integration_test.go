// windowtarget_integration_test.go proves the strand-window seam against a real tmux.
// The seam resolves a window from recorded state and the session's own pane and window listings.
// Each shape of state is built from the panes and windows tmux itself reports.

package reedengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// otherSessionPane opens a second session next to e's on the shared server and returns its pane id.
func otherSessionPane(t *testing.T, e *Engine) string {
	t.Helper()
	other := e.SessionName() + "-other"
	paneID := mustTmuxOutput(t, e, "new-session", "-d", "-s", other, "-P", "-F", "#{pane_id}")
	t.Cleanup(func() { _ = e.tmux.run("kill-session", "-t", exactSessionTarget(other)) })
	return strings.TrimSpace(paneID)
}

func TestStrandWindowTarget_RealTmux(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	type shape struct {
		state *ReedState
		// want is the target the seam returns; empty when it returns an error.
		want string
	}
	tests := []struct {
		name  string
		setup func(t *testing.T, e *Engine, current string) shape
		// wantLists counts the session-wide pane listings, wantMarkLists the marker window listings.
		wantLists     int
		wantMarkLists int
		wantErr       bool
	}{
		{
			name: "SelvageWindowWins",
			setup: func(t *testing.T, e *Engine, current string) shape {
				_, strandPane := openRawWindow(t, e, "")
				selvage := firstPaneOf(t, e)
				return shape{&ReedState{SelvagePaneID: selvage, Strands: []Strand{{PaneID: strandPane}}}, windowOfPane(t, e, selvage)}
			},
			wantLists: 1,
		},
		{
			name: "DeadSelvageCorpseStillResolves",
			setup: func(t *testing.T, e *Engine, current string) shape {
				window, pane := openRawWindow(t, e, "")
				leaveCorpse(t, e, window, pane)
				return shape{&ReedState{SelvagePaneID: pane}, window}
			},
			wantLists: 1,
		},
		{
			name: "OwnWindowStrandPaneIsNotTheStrandsWindowAndReadsTheMarker",
			setup: func(t *testing.T, e *Engine, current string) shape {
				_, pane := openRawWindow(t, e, "")
				return shape{&ReedState{Strands: []Strand{ownWindowTestStrand("o", pane)}}, current}
			},
			wantMarkLists: 1,
		},
		{
			name: "SelvageWindowWinsOverAnOwnWindowStrand",
			setup: func(t *testing.T, e *Engine, current string) shape {
				_, pane := openRawWindow(t, e, "")
				selvage := firstPaneOf(t, e)
				return shape{&ReedState{SelvagePaneID: selvage, Strands: []Strand{ownWindowTestStrand("o", pane)}}, windowOfPane(t, e, selvage)}
			},
			wantLists: 1,
		},
		{
			name: "NothingRecordedReadsTheMarkerAndFallsBackToTheCurrentWindow",
			setup: func(t *testing.T, e *Engine, current string) shape {
				return shape{&ReedState{Strands: []Strand{{PaneID: ""}}}, current}
			},
			wantMarkLists: 1,
		},
		{
			name: "RecordedPaneOfAnotherSessionCountsAsAbsent",
			setup: func(t *testing.T, e *Engine, current string) shape {
				foreign := otherSessionPane(t, e)
				return shape{&ReedState{SelvagePaneID: foreign, Strands: []Strand{{PaneID: foreign}}}, current}
			},
			wantLists:     1,
			wantMarkLists: 1,
		},
		{
			name: "NoSelvageRecordedResolvesTheFirstMarkedWindow",
			setup: func(t *testing.T, e *Engine, current string) shape {
				first, pane := openRawWindow(t, e, "")
				second, _ := openRawWindow(t, e, "")
				mustTmuxOutput(t, e, "set-option", "-w", "-t", first, "@lym_strands", "1")
				mustTmuxOutput(t, e, "set-option", "-w", "-t", second, "@lym_strands", "1")
				return shape{&ReedState{Strands: []Strand{ownWindowTestStrand("o", pane)}}, first}
			},
			wantMarkLists: 1,
		},
		{
			name: "UnlistedSelvageResolvesTheMarkedWindow",
			setup: func(t *testing.T, e *Engine, current string) shape {
				marked, _ := openRawWindow(t, e, "")
				mustTmuxOutput(t, e, "set-option", "-w", "-t", marked, "@lym_strands", "1")
				return shape{&ReedState{SelvagePaneID: otherSessionPane(t, e)}, marked}
			},
			wantLists:     1,
			wantMarkLists: 1,
		},
		{
			name: "NoMarkedWindowFallsBackToTheCurrentWindow",
			setup: func(t *testing.T, e *Engine, current string) shape {
				openRawWindow(t, e, "")
				return shape{&ReedState{}, current}
			},
			wantMarkLists: 1,
		},
		{
			name: "MarkerListingFailureIsReturned",
			setup: func(t *testing.T, e *Engine, current string) shape {
				mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
				return shape{state: &ReedState{}}
			},
			wantErr:       true,
			wantMarkLists: 1,
		},
		{
			name: "ListingFailureIsReturned",
			setup: func(t *testing.T, e *Engine, current string) shape {
				selvage := firstPaneOf(t, e)
				mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
				return shape{state: &ReedState{SelvagePaneID: selvage}}
			},
			wantErr:   true,
			wantLists: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			current := exactSessionWindowTarget(e.SessionName())
			s := tt.setup(t, e, current)
			calls := recordTmuxCalls(t, e)

			got, err := e.tmux.strandWindowTarget(e.SessionName(), s.state)

			if (err != nil) != tt.wantErr {
				t.Fatalf("strandWindowTarget() error = %v, wantErr %v", err, tt.wantErr)
			}
			if got != s.want {
				t.Errorf("strandWindowTarget() = %q, want %q", got, s.want)
			}
			if lists := calls.Count(sessionListVerb); lists != tt.wantLists {
				t.Errorf("session listings = %d, want %d", lists, tt.wantLists)
			}
			if lists := calls.Count(markerListVerb); lists != tt.wantMarkLists {
				t.Errorf("marker listings = %d, want %d", lists, tt.wantMarkLists)
			}
			if tt.wantMarkLists > 0 {
				want := []string{"list-windows", "-t", exactSessionTarget(e.SessionName()), "-F", strandsMarkerFormat}
				if argv := calls.LastArgv(markerListVerb); !slices.Equal(argv, want) {
					t.Errorf("marker listing argv = %v, want %v", argv, want)
				}
			}
			if tt.wantLists > 0 {
				want := []string{"list-panes", "-s", "-t", exactSessionTarget(e.SessionName()), "-F", sessionPaneWindowFormat}
				if argv := calls.LastArgv(sessionListVerb); !slices.Equal(argv, want) {
					t.Errorf("listing argv = %v, want %v", argv, want)
				}
			}
		})
	}
}
