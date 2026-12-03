// selvagepane_test.go tests the seam helpers that selvagepane.go owns.
// They cover bottommostPaneID and the choice of panes to move out of the shell window.
// They also cover the heal path of ensureSelvagePaneLocked.
// Each test is pure or drives the e.tmux.execHook fake, so none needs a live tmux.

package reedengine

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPlanShellWindowMoves pins which panes of the shell window move out of it.
// A pane a strand is bound to moves, alive or dead.
// The recorded Selvage pane and an unbound pane stay.
// So does the last bound pane of a window without the Selvage pane.
func TestPlanShellWindowMoves(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bound := func(paneIDs ...string) []Strand {
		var strands []Strand
		for _, id := range paneIDs {
			strands = append(strands, Strand{GUID: id, PaneID: id})
		}
		return strands
	}
	tests := []struct {
		name    string
		selvage string
		strands []Strand
		panes   []LivePane
		want    []string
	}{
		{"SelvagePlusTwoBoundPanesMovesBoth", "%1", bound("%2", "%3"), []LivePane{{ID: "%1"}, {ID: "%2"}, {ID: "%3"}}, []string{"%2", "%3"}},
		{"UnboundPaneBesideSelvageMovesNothing", "%1", bound("%9"), []LivePane{{ID: "%1"}, {ID: "%2"}}, nil},
		{"DeadBoundPaneBesideSelvageMoves", "%1", bound("%2"), []LivePane{{ID: "%1"}, {ID: "%2", Dead: true}}, []string{"%2"}},
		{"SoleBoundPaneWithoutSelvageStays", "", bound("%1"), []LivePane{{ID: "%1"}}, nil},
		{"TwoBoundPanesWithoutSelvageMoveTheFirstOnly", "", bound("%1", "%2"), []LivePane{{ID: "%1"}, {ID: "%2"}}, []string{"%1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := planShellWindowMoves(&ReedState{SelvagePaneID: tt.selvage, Strands: tt.strands}, tt.panes)

			if !slices.Equal(got, tt.want) {
				t.Errorf("planShellWindowMoves() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestNewReapPolicy_ThreeQuestionsAssertedIndependently asserts each of newReapPolicy's three questions on its own.
// A fold of them into one combined predicate fails here.
// The corpse case pins the distinction: it is exempt from both kills and authorizes neither reap.
//
//testtiming:keep pins the reap policy's three questions apart: an alive Selvage is exempt from both kills and authorizes the reap, a present corpse is exempt from both but authorizes none, and an unrelated pane is never exempt; its covering tests run this code without asserting it
func TestNewReapPolicy_ThreeQuestionsAssertedIndependently(t *testing.T) {
	tiergate.Require(t, 0)
	const selvagePane = "%selvage"
	const otherPane = "%other"

	tests := []struct {
		name                        string
		st                          *ReedState
		live                        []LivePane
		wantExemptFromDeadKill      bool
		wantExemptFromUntrackedReap bool
		wantAuthorizesReap          bool
	}{
		{
			name:                        "AliveSelvage",
			st:                          &ReedState{SelvagePaneID: selvagePane},
			live:                        []LivePane{{ID: selvagePane, Dead: false}},
			wantExemptFromDeadKill:      true,
			wantExemptFromUntrackedReap: true,
			wantAuthorizesReap:          true,
		},
		{
			name:                        "DeadButPresentSelvageCorpse",
			st:                          &ReedState{SelvagePaneID: selvagePane},
			live:                        []LivePane{{ID: selvagePane, Dead: true}},
			wantExemptFromDeadKill:      true,
			wantExemptFromUntrackedReap: true,
			wantAuthorizesReap:          false,
		},
		{
			name:                        "SelvagePaneIDNamingAnAbsentPane",
			st:                          &ReedState{SelvagePaneID: selvagePane},
			live:                        []LivePane{{ID: otherPane, Dead: false}},
			wantExemptFromDeadKill:      true,
			wantExemptFromUntrackedReap: true,
			wantAuthorizesReap:          false,
		},
		{
			name:                        "EmptySelvagePaneID",
			st:                          &ReedState{},
			live:                        []LivePane{{ID: otherPane, Dead: false}},
			wantExemptFromDeadKill:      false,
			wantExemptFromUntrackedReap: false,
			wantAuthorizesReap:          false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := newReapPolicy(tt.st, tt.live)

			if got := policy.exemptFromDeadKill(selvagePane); got != tt.wantExemptFromDeadKill {
				t.Errorf("exemptFromDeadKill(selvagePane) = %v, want %v", got, tt.wantExemptFromDeadKill)
			}
			if got := policy.exemptFromDeadKill(otherPane); got {
				t.Errorf("exemptFromDeadKill(otherPane) = %v, want false (never exempts an unrelated pane)", got)
			}
			if got := policy.exemptFromUntrackedReap(selvagePane); got != tt.wantExemptFromUntrackedReap {
				t.Errorf("exemptFromUntrackedReap(selvagePane) = %v, want %v", got, tt.wantExemptFromUntrackedReap)
			}
			if got := policy.exemptFromUntrackedReap(otherPane); got {
				t.Errorf("exemptFromUntrackedReap(otherPane) = %v, want false (never exempts an unrelated pane)", got)
			}
			if got := policy.authorizesReap(); got != tt.wantAuthorizesReap {
				t.Errorf("authorizesReap() = %v, want %v", got, tt.wantAuthorizesReap)
			}
		})
	}
}

// TestSeedSelvageClaim asserts it adds the id when non-empty and leaves the map untouched when empty.
//
//testtiming:keep pins the seeded claim: the Selvage pane id is added to the claimed set when set and an absent Selvage claims nothing; its covering tests run this code without asserting it
func TestSeedSelvageClaim(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("NonEmptyID_Added", func(t *testing.T) {
		st := &ReedState{SelvagePaneID: "%selvage"}
		claimed := map[string]bool{}
		seedSelvageClaim(st, claimed)
		if !claimed["%selvage"] {
			t.Errorf("claimed = %v, want it to contain %q", claimed, "%selvage")
		}
	})

	t.Run("EmptyID_MapUntouched", func(t *testing.T) {
		st := &ReedState{}
		claimed := map[string]bool{}
		seedSelvageClaim(st, claimed)
		if len(claimed) != 0 {
			t.Errorf("claimed = %v, want empty (an absent Selvage claims nothing)", claimed)
		}
	})
}

// TestClearSelvagePaneBinding asserts it empties a set id and is a no-op on an already-empty one.
//
//testtiming:keep pins the Selvage binding being emptied when set and left empty when already empty; its covering tests run this code without asserting it
func TestClearSelvagePaneBinding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("SetID_Cleared", func(t *testing.T) {
		st := &ReedState{SelvagePaneID: "%selvage"}
		clearSelvagePaneBinding(st)
		if st.SelvagePaneID != "" {
			t.Errorf("SelvagePaneID = %q, want empty", st.SelvagePaneID)
		}
	})

	t.Run("AlreadyEmpty_NoOp", func(t *testing.T) {
		st := &ReedState{}
		clearSelvagePaneBinding(st)
		if st.SelvagePaneID != "" {
			t.Errorf("SelvagePaneID = %q, want empty", st.SelvagePaneID)
		}
	})
}

// TestBottommostPaneID asserts the Selvage split target is chosen by pane_top, not by list-panes order.
// tmux does not guarantee that list-panes order is top-to-bottom.
//
//testtiming:keep pins the split target being chosen by pane_top rather than list-panes order, which tmux does not guarantee is top to bottom; its covering tests run this code without asserting it
func TestBottommostPaneID(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		live []LivePane
		want string
	}{
		{"sole pane", []LivePane{{ID: "%0", Top: 0}}, "%0"},
		{"already last", []LivePane{{ID: "%0", Top: 0}, {ID: "%1", Top: 2}}, "%1"},
		{"not last in list order", []LivePane{{ID: "%1", Top: 26}, {ID: "%0", Top: 0}}, "%1"},
		{"three panes, tallest-top listed first", []LivePane{{ID: "%2", Top: 30}, {ID: "%0", Top: 10}, {ID: "%1", Top: 0}}, "%2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := bottommostPaneID(tt.live); got != tt.want {
				t.Errorf("bottommostPaneID(%v) = %q; want %q", tt.live, got, tt.want)
			}
		})
	}
}

// TestEnsureSelvagePaneLocked_RebuildRejectsSilentSplitFailure checks the validateSplitCreatedNewPane guard.
func TestEnsureSelvagePaneLocked_RebuildRejectsSilentSplitFailure(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)

	// The one live pane, %0, is the new-session initial pane a fresh boot leaves before Selvage exists.
	// It is the only pane, so it is both the bottommost split target and the id that psmux's silent-split shape re-prints.
	const existingPaneID = "%0"
	listPanesOut := existingPaneID + " 0 0 100 20 4321\n"

	// Other verbs (send-keys, kill-pane) are reached only if the guard is bypassed.
	// The fake answers them empty, so a missing guard returns nil and this test's error assertion catches it.
	fake := installFakeTmux(t, e)
	fake.answer("list-panes", listPanesOut, nil)
	// psmux silent failure: exit 0, no new pane, an EXISTING pane's id
	// printed on stdout. Trusting it would bind Selvage to %0.
	fake.answer("split-window", existingPaneID+"\n", nil)

	st := &ReedState{Socket: e.Socket(), Session: e.SessionName()}
	err := e.ensureSelvagePaneLocked(st)
	if err == nil {
		t.Fatalf("ensureSelvagePaneLocked accepted a silent-split failure (bound Selvage to pre-existing pane %q); the validateSplitCreatedNewPane guard at this call site is missing or bypassed", existingPaneID)
	}
	if !strings.Contains(err.Error(), "split Selvage pane") {
		t.Errorf("error = %v, want it to name the Selvage split failure", err)
	}
	if st.SelvagePaneID != "" {
		t.Errorf("SelvagePaneID = %q, want unchanged (never bound to the pre-existing strand pane on a rejected rebuild)", st.SelvagePaneID)
	}
}
