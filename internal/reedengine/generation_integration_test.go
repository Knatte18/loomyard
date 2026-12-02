// generation_integration_test.go proves adoptPaneGenerationLocked against a real tmux server.
// The recorded generations are compared with the stamps of that server's own sessions.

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

// TestAdoptPaneGenerationLocked guards adoption of a recorded pane generation against three wrong bindings.
// A binding from a previous session incarnation would report live:true and block resume.
// A renamed worktree or a hand-copied .lym would double-launch every strand or target another worktree's live panes.
func TestAdoptPaneGenerationLocked(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	staleStamp := func(g PaneGeneration) PaneGeneration {
		g.Created = "1787000000"
		return g
	}
	tests := []struct {
		name string
		// otherSession opens a second live session before the case runs.
		otherSession bool
		// killOwnSession ends the engine's own session, so the probe has nothing to read.
		killOwnSession bool
		// recorded builds the stamp the state carries from the live stamps of the engine's session and the other one.
		recorded        func(live, other PaneGeneration) PaneGeneration
		wantErrFragment string
		wantCleared     bool
		// wantStampKept says the state still carries its recorded stamp; otherwise it carries the engine's live one.
		wantStampKept bool
	}{
		{
			name:     "an unstamped state adopts the live generation without clearing",
			recorded: func(live, other PaneGeneration) PaneGeneration { return PaneGeneration{} },
		},
		{
			name:     "a matching stamp keeps the bindings",
			recorded: func(live, other PaneGeneration) PaneGeneration { return live },
		},
		{
			name:        "a stamp from an earlier incarnation of the same session clears the bindings",
			recorded:    func(live, other PaneGeneration) PaneGeneration { return staleStamp(live) },
			wantCleared: true,
		},
		{
			name: "a stamp naming a session that no longer exists clears the bindings",
			recorded: func(live, other PaneGeneration) PaneGeneration {
				gone := staleStamp(live)
				gone.SessionName += "-orig"
				return gone
			},
			wantCleared: true,
		},
		{
			name:            "a stamp naming a DIFFERENT session that is still live refuses the operation",
			otherSession:    true,
			recorded:        func(live, other PaneGeneration) PaneGeneration { return other },
			wantErrFragment: "STILL RUNNING",
		},
		{
			name:         "a namesake session that is a different incarnation is not mistaken for the orphan",
			otherSession: true,
			recorded:     func(live, other PaneGeneration) PaneGeneration { return staleStamp(other) },
			wantCleared:  true,
		},
		{
			name:           "a probe failure leaves the bindings exactly as loaded",
			killOwnSession: true,
			recorded:       func(live, other PaneGeneration) PaneGeneration { return staleStamp(live) },
			wantStampKept:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newSharedServerEngine(t)
			live := readSessionGeneration(t, e, e.SessionName())
			var other PaneGeneration
			if tt.otherSession {
				otherName, _ := openSecondSession(t, e)
				other = readSessionGeneration(t, e, otherName)
			}
			if tt.killOwnSession {
				if err := e.tmux.run("kill-session", "-t", exactSessionTarget(e.SessionName())); err != nil {
					t.Fatalf("kill-session: %v", err)
				}
			}
			recorded := tt.recorded(live, other)
			st := &ReedState{
				SelvagePaneID:  "%1",
				Strands:        []Strand{{GUID: "a", PaneID: "%2"}},
				PaneGeneration: recorded,
			}

			err := e.adoptPaneGenerationLocked(st)
			if tt.wantErrFragment != "" {
				if err == nil {
					t.Fatalf("adoptPaneGenerationLocked() = nil; want an error naming the still-live recorded session")
				}
				if !strings.Contains(err.Error(), tt.wantErrFragment) {
					t.Errorf("adoptPaneGenerationLocked() error = %v; want it to contain %q", err, tt.wantErrFragment)
				}
				if !strings.Contains(err.Error(), "kill-session") {
					t.Errorf("adoptPaneGenerationLocked() error = %v; want it to name the exact remedy command", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("adoptPaneGenerationLocked() = %v; want nil", err)
			}

			gotCleared := st.SelvagePaneID == "" && findStrandPaneID(st.Strands, "a") == ""
			if gotCleared != tt.wantCleared {
				t.Errorf("bindings cleared = %v (SelvagePaneID=%q, strand a=%q); want cleared = %v",
					gotCleared, st.SelvagePaneID, findStrandPaneID(st.Strands, "a"), tt.wantCleared)
			}
			wantStamp := live
			if tt.wantStampKept {
				wantStamp = recorded
			}
			if st.PaneGeneration != wantStamp {
				t.Errorf("PaneGeneration = %+v; want %+v", st.PaneGeneration, wantStamp)
			}
		})
	}
}
