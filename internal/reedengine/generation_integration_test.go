// generation_integration_test.go proves adoptPaneGenerationLocked against a real tmux server.
// The recorded generations are compared with the stamps of that server's own sessions.
// The comparison predicates themselves are pinned in generation_test.go.

package reedengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readSessionGeneration reads session's stamp from tmux through the generation probe's format.
func readSessionGeneration(t *testing.T, e *Engine, session string) PaneGeneration {
	t.Helper()
	fields := strings.Split(paneField(t, e, exactSessionWindowTarget(session), paneGenerationFormat), "|")
	if len(fields) != 3 {
		t.Fatalf("generation of session %q = %v; want three fields", session, fields)
	}
	return PaneGeneration{SessionName: session, TmuxSessionID: fields[0], ServerPID: fields[1], Created: fields[2]}
}

// TestAdoptPaneGenerationLocked_ReadsTheStampsOfRealSessions guards adoption of a recorded pane generation.
// It uses the stamps of real sessions to keep wrong bindings out.
// A binding from a previous session incarnation would report live:true and block resume.
// A renamed worktree or a hand-copied .lym would double-launch every strand or target another worktree's live panes.
// The steps run in order on one session beside a second one, and the last ends the engine's own session,
// so the subtests do not run in parallel.
func TestAdoptPaneGenerationLocked_ReadsTheStampsOfRealSessions(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	e := newSharedServerEngine(t)
	live := readSessionGeneration(t, e, e.SessionName())
	otherName, _ := openSecondSession(t, e)
	other := readSessionGeneration(t, e, otherName)
	staleStamp := func(g PaneGeneration) PaneGeneration {
		g.Created = "1787000000"
		return g
	}
	gone := staleStamp(live)
	gone.SessionName += "-orig"

	tests := []struct {
		name     string
		recorded PaneGeneration
		// killOwnSession ends the engine's own session, so the probe has nothing to read.
		killOwnSession bool
		wantErr        bool
		wantCleared    bool
		// wantStampKept says the state still carries its recorded stamp; otherwise it carries the engine's live one.
		wantStampKept bool
	}{
		{name: "AnUnstampedStateAdoptsTheLiveGenerationWithoutClearing"},
		{name: "AMatchingStampKeepsTheBindings", recorded: live},
		{name: "AStampFromAnEarlierIncarnationOfTheSameSessionClearsTheBindings", recorded: staleStamp(live), wantCleared: true},
		{name: "AStampNamingASessionThatNoLongerExistsClearsTheBindings", recorded: gone, wantCleared: true},
		{name: "AStampNamingADifferentSessionThatIsStillLiveRefusesTheOperation", recorded: other, wantErr: true},
		{name: "ANamesakeSessionOfAnotherIncarnationIsNotMistakenForTheOrphan", recorded: staleStamp(other), wantCleared: true},
		{name: "AProbeFailureLeavesTheBindingsAsLoaded", recorded: staleStamp(live), killOwnSession: true, wantStampKept: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.killOwnSession {
				mustTmuxOutput(t, e, "kill-session", "-t", exactSessionTarget(e.SessionName()))
			}
			st := &ReedState{
				SelvagePaneID:  "%1",
				Strands:        []Strand{{GUID: "a", PaneID: "%2"}},
				PaneGeneration: tt.recorded,
			}

			err := e.adoptPaneGenerationLocked(st)

			if tt.wantErr {
				if err == nil {
					t.Fatal("adoptPaneGenerationLocked() = nil; want an error naming the still-live recorded session")
				}
				for _, want := range []string{"STILL RUNNING", "kill-session"} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("adoptPaneGenerationLocked() error = %v; want it to contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("adoptPaneGenerationLocked() = %v; want nil", err)
			}
			wantSelvage, wantStrandPane := "%1", "%2"
			if tt.wantCleared {
				wantSelvage, wantStrandPane = "", ""
			}
			if st.SelvagePaneID != wantSelvage || findStrandPaneID(st.Strands, "a") != wantStrandPane {
				t.Errorf("bindings = (SelvagePaneID=%q, strand a=%q); want (%q, %q)",
					st.SelvagePaneID, findStrandPaneID(st.Strands, "a"), wantSelvage, wantStrandPane)
			}
			wantStamp := live
			if tt.wantStampKept {
				wantStamp = tt.recorded
			}
			if st.PaneGeneration != wantStamp {
				t.Errorf("PaneGeneration = %+v; want %+v", st.PaneGeneration, wantStamp)
			}
		})
	}
}
