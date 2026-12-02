// strand_test.go drives the strand-mutation *Locked helpers directly against a fixture .lym.
// It covers guid generation and uniqueness, unknown and cyclic parent rejection, and the hidden-add no-launch path.
// It covers the launch-path decision seam, needsLaunchOnAdd and needsLaunchOnSurface.
// It covers UpdateStrand's visible-to-hidden rejection, and RemoveStrand's non-leaf guard and cascade.
// The real-tmux launch is out of hermetic reach here.
// addStrandLocked and updateStrandLocked reach tmux only through launchStrandLocked.
// Every case here either stays hidden or is a rejection that never reaches that launch.
// removeStrandLocked never touches tmux.
// The pane-targeting half of RemoveStrand and the transport ops are tmux-facing by definition.
// strand_integration_test.go drives that half against a real server.

package reedengine

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAddStrandLocked pins the hidden-add path and the engine-boundary rejections of one fresh state.
// Hidden adds mint unique 32-hex guids and store the record without launching (no PaneID).
// They keep Cmd verbatim though it is unrun.
// AddSpec.SessionID is opaque caller metadata, stamped verbatim.
// It survives a SaveState/LoadState round trip like every other carrier field (Cmd, ResumeCmd, Name).
// A known parent is accepted.
// An unknown parent, an own-window display with a negative window size, or a mistyped or empty anchor is rejected.
// The rejection happens before any pane is launched or record registered.
// Without that guard, an in-process caller such as shuttle would persist the strand and launch its pane;
// every later apply in render would then fail until the strand was removed.
func TestAddStrandLocked(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)
	st := &ReedState{}
	hidden := render.Display{Anchor: render.AnchorHidden}
	spec := AddSpec{Cmd: "claude --session-id abc", SessionID: "caller-session-abc", Provider: "claude", CreelHooks: true, Display: hidden}

	first, err := e.addStrandLocked(st, spec)
	if err != nil {
		t.Fatalf("addStrandLocked: %v", err)
	}
	second, err := e.addStrandLocked(st, spec)
	if err != nil {
		t.Fatalf("addStrandLocked: %v", err)
	}
	if len(first.GUID) != 32 || len(second.GUID) != 32 {
		t.Fatalf("guid lengths = %d, %d, want 32 hex chars each", len(first.GUID), len(second.GUID))
	}
	if first.GUID == second.GUID {
		t.Errorf("addStrandLocked produced duplicate guids: %q", first.GUID)
	}
	for _, s := range st.Strands {
		if s.PaneID != "" {
			t.Errorf("hidden-add strand %q PaneID = %q, want empty (launchStrandLocked must not run)", s.GUID, s.PaneID)
		}
		if s.Cmd != spec.Cmd {
			t.Errorf("hidden-add strand %q Cmd = %q, want %q stored verbatim though unrun", s.GUID, s.Cmd, spec.Cmd)
		}
		if s.SessionID != spec.SessionID {
			t.Errorf("hidden-add strand %q SessionID = %q, want %q", s.GUID, s.SessionID, spec.SessionID)
		}
		if s.Provider != spec.Provider {
			t.Errorf("hidden-add strand %q Provider = %q, want %q", s.GUID, s.Provider, spec.Provider)
		}
		if !s.CreelHooks {
			t.Errorf("hidden-add strand %q CreelHooks = false, want the spec's true", s.GUID)
		}
	}
	if err := SaveState(e.stateDir(), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	loaded, err := LoadState(e.stateDir())
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if got, ok := strandByGUID(loaded.Strands, first.GUID); !ok || got.SessionID != spec.SessionID {
		t.Errorf("loaded strand = %+v (found %v), want SessionID %q to survive SaveState/LoadState", got, ok, spec.SessionID)
	}
	if got, ok := strandByGUID(loaded.Strands, first.GUID); !ok || !got.CreelHooks {
		t.Errorf("loaded strand = %+v (found %v), want CreelHooks to survive SaveState/LoadState", got, ok)
	}

	child, err := e.addStrandLocked(st, AddSpec{Parent: first.GUID, Display: hidden})
	if err != nil {
		t.Fatalf("addStrandLocked(known parent): %v", err)
	}
	if child.Parent != first.GUID {
		t.Errorf("strand.Parent = %q, want %q", child.Parent, first.GUID)
	}

	rejected := []struct {
		name string
		spec AddSpec
	}{
		{"UnknownParent", AddSpec{Parent: "does-not-exist", Display: hidden}},
		{"OwnWindowNegativeWindowSize", AddSpec{Cmd: "x", Display: render.Display{Anchor: render.AnchorOwnWindow, WindowSize: -1}}},
		{"MistypedAnchor", AddSpec{Cmd: "x", Display: render.Display{Anchor: render.Anchor("sideways")}}},
		{"EmptyAnchor", AddSpec{Cmd: "x", Display: render.Display{Anchor: render.Anchor("")}}},
	}
	for _, tt := range rejected {
		t.Run(tt.name, func(t *testing.T) {
			before := len(st.Strands)
			if _, err := e.addStrandLocked(st, tt.spec); err == nil {
				t.Fatal("addStrandLocked = nil error, want rejection")
			}
			if len(st.Strands) != before {
				t.Errorf("st.Strands = %+v, want no record registered on a rejected add", st.Strands)
			}
		})
	}

	t.Run("OverviewDisplayValidation", func(t *testing.T) {
		tests := []struct {
			name    string
			display render.Display
			wantErr string
		}{
			{"WindowGroupRefused", render.Display{Anchor: render.AnchorOverview, Window: "table"}, "takes no window group"},
			{"WindowSizeRefused", render.Display{Anchor: render.AnchorOverview, WindowSize: 2}, "takes no window group"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				err := validateDisplay(tt.display)
				switch {
				case tt.wantErr == "" && err != nil:
					t.Errorf("validateDisplay = %v, want nil", err)
				case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
					t.Errorf("validateDisplay = %v, want an error containing %q", err, tt.wantErr)
				}
			})
		}
	})

	t.Run("OwnWindowEmptyNewWindowAnswerIsRefused", func(t *testing.T) {
		e := newTestEngine(t)
		fake := installFakeTmux(t, e)
		fake.answer("new-window", "\n", nil)
		own := &ReedState{}

		_, err := e.addStrandLocked(own, AddSpec{Cmd: "x", Display: render.Display{Anchor: render.AnchorOwnWindow}})
		if err == nil {
			t.Fatal("addStrandLocked = nil error, want the empty new-window answer refused")
		}
		if !strings.Contains(err.Error(), "new-window") {
			t.Errorf("error = %q, want it to name new-window", err)
		}
		if saved, err := LoadState(e.stateDir()); err != nil || saved != nil {
			t.Errorf("LoadState = %+v, %v; want nothing recorded on disk", saved, err)
		}
	})
}

func TestWouldFormCycle(t *testing.T) {
	tiergate.Require(t, 0)
	strands := []Strand{
		{GUID: "root", Parent: ""},
		{GUID: "mid", Parent: "root"},
		{GUID: "leaf", Parent: "mid"},
	}

	tests := []struct {
		name   string
		guid   string
		parent string
		want   bool
	}{
		{"NoCycle_LeafParentsRoot", "new", "root", false},
		{"NoCycle_UnrelatedParent", "new", "leaf", false},
		{"Cycle_ParentIsGuidItself", "mid", "mid", true},
		{"Cycle_ParentChainWalksBackToGuid", "root", "leaf", true},
		{"NoCycle_EmptyParent", "new", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := wouldFormCycle(strands, tt.guid, tt.parent); got != tt.want {
				t.Errorf("wouldFormCycle(strands, %q, %q) = %v, want %v", tt.guid, tt.parent, got, tt.want)
			}
		})
	}
}

//testtiming:keep pins the add-time launch decision: a hidden add never launches and an own-window add does; its covering tests run this code without asserting it
func TestNeedsLaunchOnAdd(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name   string
		anchor render.Anchor
		want   bool
	}{
		{"Hidden_NoLaunch", render.AnchorHidden, false},
		{"OwnWindow_Launches", render.AnchorOwnWindow, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := needsLaunchOnAdd(render.Display{Anchor: tt.anchor})
			if got != tt.want {
				t.Errorf("needsLaunchOnAdd(anchor=%v) = %v, want %v", tt.anchor, got, tt.want)
			}
		})
	}
}

//testtiming:keep pins the surface-time launch decision: only a hidden strand turned visible launches, a hidden-to-hidden or visible-to-visible update never does; its covering tests run this code without asserting it
func TestNeedsLaunchOnSurface(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		wasHidden bool
		anchor    render.Anchor
		want      bool
	}{
		{"HiddenToVisible_Surfaces", true, render.AnchorOwnWindow, true},
		{"HiddenToHidden_NoOpNotASurface", true, render.AnchorHidden, false},
		{"VisibleToVisible_NotASurface", false, render.AnchorOwnWindow, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := needsLaunchOnSurface(tt.wasHidden, render.Display{Anchor: tt.anchor})
			if got != tt.want {
				t.Errorf("needsLaunchOnSurface(%v, anchor=%v) = %v, want %v", tt.wasHidden, tt.anchor, got, tt.want)
			}
		})
	}
}

// TestUpdateStrandLocked pins UpdateStrand's engine-boundary rules.
// A visible->hidden update, a mistyped anchor, and an unknown guid are rejected with the strand's display unchanged.
// A move into or out of the own-window anchor, or between window groups, is rejected the same way.
// A persisted display the pane does not match would poison every later apply.
// A hidden->hidden update and a focus-only change of an own-window strand are accepted and launch nothing.
// An overview strand's order change is rejected too, while a focus-only change of an overview strand is accepted.
// A window-move refusal names the way forward, lym reed remove.
func TestUpdateStrandLocked(t *testing.T) {
	tiergate.Require(t, 0)
	visible := render.Display{Anchor: render.AnchorOwnWindow}
	hidden := render.Display{Anchor: render.AnchorHidden}
	own := render.Display{Anchor: render.AnchorOwnWindow, Window: "pair", WindowSize: 2}
	overview := render.Display{Anchor: render.AnchorOverview}
	const moveWayForward = "way forward: lym reed remove"
	tests := []struct {
		name    string
		strand  Strand
		guid    string
		display render.Display
		wantErr string
	}{
		{"VisibleToHiddenRejected", Strand{GUID: "g1", PaneID: "%1", Display: visible}, "g1", hidden, "cannot move between"},
		{"MistypedAnchorRejected", Strand{GUID: "g1", PaneID: "%1", Display: visible}, "g1", render.Display{Anchor: render.Anchor("sideways")}, "invalid anchor"},
		{"UnknownGuidRejected", Strand{GUID: "g1", PaneID: "%1", Display: visible}, "does-not-exist", render.Display{}, "invalid anchor"},
		{"UngroupedToGroupedOwnWindowRejected", Strand{GUID: "g1", PaneID: "%1", Display: visible}, "g1", own, moveWayForward},
		{"GroupedToUngroupedOwnWindowRejected", Strand{GUID: "g1", PaneID: "%1", Display: own}, "g1", visible, moveWayForward},
		{"OverviewToOwnWindowRejected", Strand{GUID: "g1", PaneID: "%1", Display: overview}, "g1", render.Display{Anchor: render.AnchorOwnWindow}, moveWayForward},
		{"OwnWindowToOverviewRejected", Strand{GUID: "g1", PaneID: "%1", Display: render.Display{Anchor: render.AnchorOwnWindow}}, "g1", overview, moveWayForward},
		{"OverviewOrderChangeRejected", Strand{GUID: "g1", Name: "status", PaneID: "%1", Display: overview}, "g1", render.Display{Anchor: render.AnchorOverview, Order: 1}, moveWayForward + " --name status, then have its spawner add it again with the new order"},
		{"OverviewFocusOnlyChangeAccepted", Strand{GUID: "g1", PaneID: "%1", Display: overview}, "g1", render.Display{Anchor: render.AnchorOverview, Focus: true}, ""},
		{"HiddenToOwnWindowRejected", Strand{GUID: "g1", Display: hidden, Cmd: "claude"}, "g1", own, moveWayForward},
		{"OwnWindowGroupChangeRejected", Strand{GUID: "g1", PaneID: "%1", Display: own}, "g1", render.Display{Anchor: render.AnchorOwnWindow, Window: "other", WindowSize: 2}, moveWayForward},
		{"OwnWindowSizeChangeRejected", Strand{GUID: "g1", PaneID: "%1", Display: own}, "g1", render.Display{Anchor: render.AnchorOwnWindow, Window: "pair", WindowSize: 3}, moveWayForward},
		{"HiddenToHiddenIsANoOpWithNoLaunch", Strand{GUID: "g1", Display: hidden, Cmd: "claude"}, "g1", render.Display{Anchor: render.AnchorHidden, Focus: true}, ""},
		{"OwnWindowFocusOnlyChangeAccepted", Strand{GUID: "g1", PaneID: "%1", Display: own}, "g1", render.Display{Anchor: render.AnchorOwnWindow, Window: "pair", WindowSize: 2, Focus: true}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEngine(t)
			st := &ReedState{Strands: []Strand{tt.strand}}

			strand, err := e.updateStrandLocked(st, tt.guid, tt.display)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatal("updateStrandLocked = nil error, want rejection")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %q, want it to contain %q", err, tt.wantErr)
				}
				if st.Strands[0].Display != tt.strand.Display {
					t.Errorf("strand Display = %+v, want unchanged %+v after a rejected update", st.Strands[0].Display, tt.strand.Display)
				}
				return
			}
			if err != nil {
				t.Fatalf("updateStrandLocked: %v", err)
			}
			if strand.PaneID != tt.strand.PaneID {
				t.Errorf("strand.PaneID = %q, want %q (no launch)", strand.PaneID, tt.strand.PaneID)
			}
			if strand.Display != tt.display {
				t.Errorf("strand.Display = %+v, want %+v", strand.Display, tt.display)
			}
		})
	}
}

// TestRemoveStrandLocked pins the non-leaf guard and the cascade on one table:
// a non-leaf removed without recursive is refused with the table unchanged;
// the recursive remove cascades to every descendant and lists each removed strand with its name.
// Unrelated strands are left alone.
func TestRemoveStrandLocked(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)
	st := &ReedState{Strands: []Strand{
		{GUID: "root", Name: "root-name"},
		{GUID: "mid", Name: "mid-name", Parent: "root"},
		{GUID: "leaf", Name: "leaf-name", Parent: "mid"},
		{GUID: "unrelated", Name: "unrelated-name"},
	}}

	if _, _, err := e.removeStrandLocked(st, "root", false); err == nil {
		t.Fatal("removeStrandLocked(non-leaf, recursive=false) = nil error, want error")
	}
	if len(st.Strands) != 4 {
		t.Fatalf("st.Strands = %+v, want unchanged after a rejected remove", st.Strands)
	}

	removed, _, err := e.removeStrandLocked(st, "root", true)
	if err != nil {
		t.Fatalf("removeStrandLocked(recursive=true): %v", err)
	}
	wantGUIDs := map[string]string{"root": "root-name", "mid": "mid-name", "leaf": "leaf-name"}
	if len(removed.Strands) != len(wantGUIDs) {
		t.Fatalf("removed.Strands = %+v, want %d entries", removed.Strands, len(wantGUIDs))
	}
	for _, r := range removed.Strands {
		if wantGUIDs[r.GUID] != r.Name {
			t.Errorf("removed entry %+v does not match expected name %q", r, wantGUIDs[r.GUID])
		}
	}
	if len(st.Strands) != 1 || st.Strands[0].GUID != "unrelated" {
		t.Errorf("st.Strands after cascade = %+v, want only the unrelated strand left", st.Strands)
	}

	// A window group's record lives until the group's last strand is removed.
	grouped := render.Display{Anchor: render.AnchorOwnWindow, Window: "g", WindowSize: 2}
	st = &ReedState{
		Strands:      []Strand{{GUID: "a", Display: grouped}, {GUID: "b", Display: grouped}},
		WindowGroups: map[string]WindowGroup{"g": {Shared: true, Size: 2}},
	}
	if _, _, err := e.removeStrandLocked(st, "a", false); err != nil {
		t.Fatalf("removeStrandLocked(a): %v", err)
	}
	if _, kept := st.WindowGroups["g"]; !kept {
		t.Error("window group record dropped with one strand of the group left, want it kept")
	}
	if _, _, err := e.removeStrandLocked(st, "b", false); err != nil {
		t.Fatalf("removeStrandLocked(b): %v", err)
	}
	if _, kept := st.WindowGroups["g"]; kept {
		t.Error("window group record kept after the group's last strand was removed, want it dropped")
	}
}

// TestRemovalEmptiedSession pins the four-way classification removalEmptiedSession makes.
// The success-swallow in RemoveStrand may fire only when the session is confirmed gone;
// and no remaining strand that is not hidden is expected to own a live pane.
func TestRemovalEmptiedSession(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name        string
		remaining   []Strand
		sessionGone bool
		want        bool
	}{
		{
			name:        "SessionGone_EmptyRemaining_True",
			remaining:   nil,
			sessionGone: true,
			want:        true,
		},
		{
			name: "SessionGone_AllRemainingHidden_True",
			remaining: []Strand{
				{GUID: "a", Display: render.Display{Anchor: render.AnchorHidden}},
				{GUID: "b", Display: render.Display{Anchor: render.AnchorHidden}},
			},
			sessionGone: true,
			want:        true,
		},
		{
			name: "SessionGone_OneRemainingNonHidden_False",
			remaining: []Strand{
				{GUID: "a", Display: render.Display{Anchor: render.AnchorHidden}},
				{GUID: "b", Display: render.Display{Anchor: render.AnchorOwnWindow}},
			},
			sessionGone: true,
			want:        false,
		},
		{
			name: "SessionNotGone_AnyRemaining_False",
			remaining: []Strand{
				{GUID: "a", Display: render.Display{Anchor: render.AnchorHidden}},
			},
			sessionGone: false,
			want:        false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := removalEmptiedSession(tt.remaining, tt.sessionGone); got != tt.want {
				t.Errorf("removalEmptiedSession(%+v, sessionGone=%v) = %v, want %v", tt.remaining, tt.sessionGone, got, tt.want)
			}
		})
	}
}

// TestClassifyIfAbsent drives every branch of classifyIfAbsent and the edge cases around it.
// An empty-PaneID candidate is one edge case.
// A candidate bound to a pane that is present but not alive is another.
// A hidden strand sharing a name with a visible strand that is not alive is the last.
func TestClassifyIfAbsent(t *testing.T) {
	tiergate.Require(t, 0)
	visible := render.Display{Anchor: render.AnchorOwnWindow}
	hidden := render.Display{Anchor: render.AnchorHidden}

	tests := []struct {
		name       string
		strands    []Strand
		targetName string
		aliveIDs   map[string]bool
		wantDec    ifAbsentDecision
		wantIdx    int
	}{
		{
			name:       "NoMatch_Add",
			strands:    []Strand{{GUID: "a", Name: "other", Display: visible}},
			targetName: "claude",
			wantDec:    ifAbsentAdd,
			wantIdx:    -1,
		},
		{
			name:       "MatchedAlive_NoOp",
			strands:    []Strand{{GUID: "a", Name: "claude", PaneID: "%1", Display: visible}},
			targetName: "claude",
			aliveIDs:   map[string]bool{"%1": true},
			wantDec:    ifAbsentNoOpAlive,
			wantIdx:    0,
		},
		{
			name:       "MatchedNotAlive_Relaunch",
			strands:    []Strand{{GUID: "a", Name: "claude", PaneID: "%1", Display: visible}},
			targetName: "claude",
			aliveIDs:   map[string]bool{},
			wantDec:    ifAbsentRelaunch,
			wantIdx:    0,
		},
		{
			name:       "MatchedHiddenOnly_NoOpHidden",
			strands:    []Strand{{GUID: "a", Name: "claude", Display: hidden}},
			targetName: "claude",
			aliveIDs:   map[string]bool{},
			wantDec:    ifAbsentNoOpHidden,
			wantIdx:    0,
		},
		{
			name:       "EmptyPaneID_NotAlive_Relaunch",
			strands:    []Strand{{GUID: "a", Name: "claude", PaneID: "", Display: visible}},
			targetName: "claude",
			aliveIDs:   map[string]bool{"": true},
			wantDec:    ifAbsentRelaunch,
			wantIdx:    0,
		},
		{
			name:       "PanePresentButNotInAliveSet_Relaunch",
			strands:    []Strand{{GUID: "a", Name: "claude", PaneID: "%1", Display: visible}},
			targetName: "claude",
			aliveIDs:   map[string]bool{"%1": false},
			wantDec:    ifAbsentRelaunch,
			wantIdx:    0,
		},
		{
			name: "TwoCandidates_SecondAlive_SelectsSecond",
			strands: []Strand{
				{GUID: "a", Name: "claude", PaneID: "%1", Display: visible},
				{GUID: "b", Name: "claude", PaneID: "%2", Display: visible},
			},
			targetName: "claude",
			aliveIDs:   map[string]bool{"%2": true},
			wantDec:    ifAbsentNoOpAlive,
			wantIdx:    1,
		},
		{
			name: "TwoCandidates_NeitherAlive_SelectsFirst",
			strands: []Strand{
				{GUID: "a", Name: "claude", PaneID: "%1", Display: visible},
				{GUID: "b", Name: "claude", PaneID: "%2", Display: visible},
			},
			targetName: "claude",
			aliveIDs:   map[string]bool{},
			wantDec:    ifAbsentRelaunch,
			wantIdx:    0,
		},
		{
			name: "HiddenSharesNameWithNotAliveVisible_RelaunchAgainstVisible",
			strands: []Strand{
				{GUID: "a", Name: "claude", Display: hidden},
				{GUID: "b", Name: "claude", PaneID: "%1", Display: visible},
			},
			targetName: "claude",
			aliveIDs:   map[string]bool{},
			wantDec:    ifAbsentRelaunch,
			wantIdx:    1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotDec, gotIdx := classifyIfAbsent(tt.strands, tt.targetName, tt.aliveIDs)
			if gotDec != tt.wantDec || gotIdx != tt.wantIdx {
				t.Errorf("classifyIfAbsent() = (%v, %d), want (%v, %d)", gotDec, gotIdx, tt.wantDec, tt.wantIdx)
			}
		})
	}
}

// TestValidateIfAbsent pins the one requirement --if-absent adds.
// A spec with IfAbsent set and no NameOverride is rejected, with an error naming --name.
// Every other spec is accepted, including an IfAbsent-false spec with no name at all.
//
//testtiming:keep pins --if-absent requiring a name: rejected naming --name when IfAbsent is set without one, accepted otherwise; its covering tests run this code without asserting it
func TestValidateIfAbsent(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		spec    AddSpec
		wantErr bool
	}{
		{"IfAbsentTrue_NoName_Rejected", AddSpec{IfAbsent: true}, true},
		{"IfAbsentTrue_WithName_Accepted", AddSpec{IfAbsent: true, NameOverride: "claude"}, false},
		{"IfAbsentFalse_NoName_Accepted", AddSpec{}, false},
		{"IfAbsentFalse_WithName_Accepted", AddSpec{NameOverride: "claude"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateIfAbsent(tt.spec)
			if (err != nil) != tt.wantErr {
				t.Fatalf("validateIfAbsent(%+v) error = %v, wantErr %v", tt.spec, err, tt.wantErr)
			}
			if err != nil && !strings.Contains(err.Error(), "--name") {
				t.Errorf("validateIfAbsent(%+v) error = %v, want it to name the --name requirement", tt.spec, err)
			}
		})
	}
}

// installIfAbsentTmux installs a fakeTmux that answers the round trips AddStrand's --if-absent path makes.
// Those run before the path reaches a no-op return.
// has-session reports that the session is up.
// display-message reports a stable pane generation, so adoptPaneGenerationLocked never clears the fixture's bindings.
// list-panes answers with paneLines for two reads at once.
// One is the substrate snapshot that sessionSubstrateLocked reads to decide the session is already usable.
// The other is the alive-pane snapshot that classifyIfAbsent decides against.
// Both run against the identical fixture session.
// A case where AddStrand should skip the boot path needs at least one pane line in paneLines.
// That pane need not be any strand's own PaneID.
func installIfAbsentTmux(t *testing.T, e *Engine, paneLines string) *fakeTmux {
	t.Helper()
	fake := installFakeTmux(t, e)
	fake.answer("display-message", "$0|4321|1787000000", nil)
	fake.answer("list-panes", paneLines, nil)
	return fake
}

// TestAddStrandUnless_NamedStrandSkips pins that a named strand skips the add whether it is live or hidden.
// A skip saves, launches and moves nothing.
func TestAddStrandUnless_NamedStrandSkips(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		before []Strand
		orch   Strand
	}{
		{"Live", nil, Strand{GUID: "orch-guid", Name: "tc:tslug:orch", PaneID: "%1", Display: render.Display{Anchor: render.AnchorOwnWindow}}},
		{"AfterAnotherStrand", []Strand{{GUID: "other-guid", Name: "tc:tslug:other", Display: render.Display{Anchor: render.AnchorOwnWindow}}}, Strand{GUID: "orch-guid", Name: "tc:tslug:orch", PaneID: "%1", Display: render.Display{Anchor: render.AnchorOwnWindow}}},
		{"Hidden", nil, Strand{GUID: "orch-guid", Name: "tc:tslug:orch", Display: render.Display{Anchor: render.AnchorHidden}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newTestEngine(t)
			fake := installIfAbsentTmux(t, e, "%1 0 0 100 20 4321\n")

			if err := SaveState(e.stateDir(), &ReedState{Strands: append(slices.Clone(tt.before), tt.orch)}); err != nil {
				t.Fatalf("SaveState: %v", err)
			}
			// The seeded state carries no socket, session or pane-generation stamp.
			// Every load stamps them in memory.
			// So a SaveState on the skip path would change these bytes.
			statePath := filepath.Join(e.stateDir(), reedStateFileName)
			stateBefore, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatalf("read state: %v", err)
			}

			got, skipped, err := e.AddStrandUnless(AddSpec{NameOverride: "claude", Display: render.Display{Anchor: render.AnchorOwnWindow, Focus: true}}, "orch")
			if err != nil {
				t.Fatalf("AddStrandUnless: %v", err)
			}
			if !skipped || !reflect.DeepEqual(got, tt.orch) {
				t.Errorf("AddStrandUnless = (%+v, %v), want (%+v, true)", got, skipped, tt.orch)
			}
			for _, c := range fake.Sequence() {
				if c == "new-window" || c == "select-layout" || c == "select-pane" || c == "kill-pane" {
					t.Errorf("tmux %s issued by a skipped add", c)
				}
			}
			stateAfter, err := os.ReadFile(statePath)
			if err != nil {
				t.Fatalf("read state: %v", err)
			}
			if string(stateAfter) != string(stateBefore) {
				t.Errorf("persisted state after skip = %s, want unchanged %s", stateAfter, stateBefore)
			}
		})
	}
}

//testtiming:keep pins the add going ahead when no strand carries the named name, with the new strand named from the told geometry and persisted after the existing ones; its covering tests run this code without asserting it
func TestAddStrandUnless_NoNamedStrandAdds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		persisted []Strand
	}{
		{"OtherStrandOnly", []Strand{{GUID: "other-guid", Name: "tc:tslug:other", PaneID: "%1", Display: render.Display{Anchor: render.AnchorOwnWindow}}}},
		{"NoOrch", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newTestEngine(t)
			installIfAbsentTmux(t, e, "%1 0 0 100 20 4321\n")
			if err := SaveState(e.stateDir(), &ReedState{Strands: tt.persisted}); err != nil {
				t.Fatalf("SaveState: %v", err)
			}

			got, skipped, err := e.AddStrandUnless(AddSpec{NameOverride: "claude", Segment: "review", Display: render.Display{Anchor: render.AnchorHidden}}, "orch")
			if err != nil {
				t.Fatalf("AddStrandUnless: %v", err)
			}
			if skipped {
				t.Error("AddStrandUnless skipped, want an add")
			}
			if got.Name != "tc:tslug:claude" {
				t.Errorf("added strand name = %q, want tc:tslug:claude", got.Name)
			}
			if got.Segment != "review" || got.Color != segmentcolor.Orange {
				t.Errorf("added strand segment/color = %q/%q, want review/orange", got.Segment, got.Color)
			}
			loaded, err := LoadState(e.stateDir())
			if err != nil {
				t.Fatalf("LoadState: %v", err)
			}
			if saved, ok := strandByGUID(loaded.Strands, got.GUID); !ok || saved.Segment != "review" || saved.Color != "" {
				t.Errorf("persisted strand = %+v (found %v), want Segment review persisted and Color never persisted", saved, ok)
			}
			if len(loaded.Strands) != len(tt.persisted)+1 {
				t.Errorf("strand count = %d, want %d", len(loaded.Strands), len(tt.persisted)+1)
			}
		})
	}
}

// TestAddStrand_FailedHolderListingIsTheAddsErrorAndTheHolderStays pins that a failed pane listing fails the add.
// The listing is read to decide whether a name's holder is dead, and the holder stays in place.
func TestAddStrand_FailedHolderListingIsTheAddsErrorAndTheHolderStays(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)
	fake := installIfAbsentTmux(t, e, "%1 0 0 100 20 4321\n")
	fake.answerWindowPanes("", errors.New("list-panes failed"))
	holder := Strand{GUID: "holder-guid", Name: "tc:tslug:fix", PaneID: "%9", Display: render.Display{Anchor: render.AnchorOwnWindow}}
	if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{holder}}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	_, err := e.AddStrand(hiddenSpec("fix", ""))
	if err == nil || !strings.Contains(err.Error(), "list-panes failed") {
		t.Fatalf("AddStrand error = %v, want it to contain %q", err, "list-panes failed")
	}

	loaded, err := LoadState(e.stateDir())
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, held := strandByGUID(loaded.Strands, holder.GUID); !held {
		t.Error("holder is gone from state, want it kept")
	}
	if kills := fake.Count("kill-pane"); kills != 0 {
		t.Errorf("kill-pane calls = %d, want 0", kills)
	}
}

func TestAddStrandUnless_UnformableNameRefusesBeforeTmux(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)
	fake := installIfAbsentTmux(t, e, "%1 0 0 100 20 4321\n")

	if _, _, err := e.AddStrandUnless(AddSpec{Display: render.Display{Anchor: render.AnchorHidden}}, "Bad Name"); err == nil {
		t.Fatal("AddStrandUnless(unformable name) = nil error, want a refusal")
	}
	if cmds := fake.Sequence(); len(cmds) != 0 {
		t.Errorf("tmux commands issued before refusal: %v", cmds)
	}
}

// TestAddStrand_IfAbsentWithoutName_FailsBeforeAnyTmuxContact pins that validateIfAbsent runs before any tmux contact.
// AddStrand's pre-flight is ensureSessionLocked.
// A --if-absent call with no name override must fail with validateIfAbsent's own error.
// It must not fail with the error of the nonexistent multiplexer binary.
func TestAddStrand_IfAbsentWithoutName_FailsBeforeAnyTmuxContact(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)

	_, err := e.AddStrand(AddSpec{IfAbsent: true, Display: render.Display{Anchor: render.AnchorHidden}})
	if err == nil {
		t.Fatal("AddStrand(--if-absent, no name) = nil error, want validateIfAbsent's rejection")
	}
	if !strings.Contains(err.Error(), "--name") {
		t.Errorf("AddStrand(--if-absent, no name) error = %q, want it to name the --name requirement (validateIfAbsent must run before any tmux contact)", err)
	}
}

// TestAddStrand_ColdEngine_NoLongerReturnsNoSessionMessage pins that AddStrand self-heals a cold engine.
// A cold engine has no live session and has booted nothing.
// The returned error is still non-nil.
// The fixture's tmux and shell binaries do not exist on disk.
// So ensureSessionLocked's sessionSubstrateLocked probe fails with that exec error before anything else runs.
// Asserting the exact text of that error would pin an OS-specific string.
// So the test asserts only that the error lacks the no-session phrase and the `lym reed up` remedy.
func TestAddStrand_ColdEngine_NoLongerReturnsNoSessionMessage(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)

	_, err := e.AddStrand(AddSpec{NameOverride: "claude", Display: render.Display{Anchor: render.AnchorHidden}})
	if err == nil {
		t.Fatal("AddStrand against a cold engine = nil error, want the nonexistent tmux binary's error")
	}
	if strings.Contains(err.Error(), "no reed session") {
		t.Errorf("AddStrand against a cold engine error = %q, want it to no longer carry noSessionMessage's no-session phrase", err)
	}
	if strings.Contains(err.Error(), "lym reed up") {
		t.Errorf("AddStrand against a cold engine error = %q, want it to no longer name the `lym reed up` remedy", err)
	}
}

// No hermetic test pins that a config error, such as a bad header template, fails AddStrand before any tmux contact.
// ensureSessionLocked's first act is sessionSubstrateLocked's session probe.
// Up runs its pre-tmux validation block ahead of any session check.
// AddStrand's cold path contacts tmux first.
// The config validation inside upLocked's delegate runs, if at all, only after that probe.
// That ordering is intended.
// A warm AddStrand adds only probe round trips and performs no config validation it did not already perform.
// Cold-path validation ordering for AddStrand is covered by the smoke tier.

// hiddenSpec is a hidden add, which never launches a pane, so addStrandLocked reaches no tmux.
func hiddenSpec(role, nameOverride string) AddSpec {
	return AddSpec{Role: role, NameOverride: nameOverride, Display: render.Display{Anchor: render.AnchorHidden}}
}

// TestStrandNameLocked_Names pins how an add forms its strand name.
// The role is numbered by how many strands already hold it, and a dormant strand still holds its role.
// A legacy-shaped name holds nothing, an empty slug gives two segments, and an empty role defaults to "strand".
//
//testtiming:keep pins how an add forms its strand name: the role numbered by the strands holding it, a dormant strand still counting, a legacy name holding nothing, an empty slug giving two segments and an empty role defaulting to strand; its covering tests run this code without asserting it
func TestStrandNameLocked_Names(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		existing  []Strand
		emptySlug bool
		roles     []string
		want      []string
	}{
		{
			name:  "FormsAndNumbersRoles",
			roles: []string{"worker", "worker", "reviewer"},
			want:  []string{"tc:tslug:worker", "tc:tslug:worker-2", "tc:tslug:reviewer"},
		},
		{
			name:     "DormantStrandStillCounts",
			existing: []Strand{{GUID: "g1", Name: "tc:tslug:worker", Display: render.Display{Anchor: render.AnchorHidden}}},
			roles:    []string{"worker"},
			want:     []string{"tc:tslug:worker-2"},
		},
		{
			name:     "LegacyNameHoldsNothing",
			existing: []Strand{{GUID: "g1", Name: "worker:1:abc12345"}},
			roles:    []string{"worker"},
			want:     []string{"tc:tslug:worker"},
		},
		{
			name:      "EmptySlugGivesTwoSegments",
			emptySlug: true,
			roles:     []string{"orch"},
			want:      []string{"tc:orch"},
		},
		{
			name:  "DefaultRole",
			roles: []string{"", ""},
			want:  []string{"tc:tslug:strand", "tc:tslug:strand-2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEngine(t)
			if tt.emptySlug {
				e.geom.NameSlug = ""
			}
			st := &ReedState{Strands: append([]Strand(nil), tt.existing...)}

			var got []string
			for _, role := range tt.roles {
				s, err := e.addStrandLocked(st, hiddenSpec(role, ""))
				if err != nil {
					t.Fatalf("addStrandLocked(role=%q): %v", role, err)
				}
				got = append(got, s.Name)
			}

			if !slices.Equal(got, tt.want) {
				t.Errorf("names = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestStrandNameLocked_ExplicitNameHeldRefuses(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)
	st := &ReedState{}
	held, err := e.addStrandLocked(st, hiddenSpec("", "driver"))
	if err != nil {
		t.Fatalf("addStrandLocked(explicit driver): %v", err)
	}
	if held.Name != "tc:tslug:driver" {
		t.Fatalf("explicit role segment Name = %q, want tc:tslug:driver", held.Name)
	}

	for _, override := range []string{"driver", "tc:tslug:driver"} {
		_, err := e.addStrandLocked(st, hiddenSpec("", override))
		if err == nil {
			t.Fatalf("addStrandLocked(NameOverride=%q) = nil error, want the held-name refusal", override)
		}
		for _, want := range []string{held.GUID, "lym reed remove --name driver frees it, or pass another role"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("NameOverride=%q error = %q, want it to contain %q", override, err, want)
			}
		}
	}
	if len(st.Strands) != 1 {
		t.Errorf("strands = %d, want 1 (a refused add registers nothing)", len(st.Strands))
	}
}

func TestStrandNameLocked_ForeignPrefixRefuses(t *testing.T) {
	tiergate.Require(t, 0)
	e := newTestEngine(t)

	for _, override := range []string{"other:tslug:driver", "tc:otherslug:driver"} {
		if _, err := e.addStrandLocked(&ReedState{}, hiddenSpec("", override)); err == nil {
			t.Errorf("addStrandLocked(NameOverride=%q) = nil error, want a foreign-prefix refusal", override)
		}
	}
}

// TestAddStrand_UnformableName_RefusesBeforeAnyTmuxCommand pins every up-front refusal of add and replace:
// the exact way-forward text or the named config key, and no tmux command issued.
func TestAddStrand_UnformableName_RefusesBeforeAnyTmuxCommand(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name      string
		shortname string
		slug      string
		configure func(cfg *Config)
		wantText  string
	}{
		{"MissingShortname", "", "tslug", nil, "no strand name can be formed: this hub records no shortname; way forward: lym fabric shortname <shortname> records it, then retry; a session lym refuses the verb from reports status: FAILED and the orch runs it"},
		{"BadSlug", "tc", "Bad_Slug", nil, "way forward: lym fabric add <slug> creates the task under a slug that fits; a session lym refuses the verb from reports status: FAILED and the orch runs it"},
		{"BadShortname", "T-C", "tslug", nil, `"T-C"`},
		{"InvalidWindowSplit", "tc", "tslug", func(cfg *Config) { cfg.WindowSplit = "diagonal" }, "window_split"},
		{"NegativeWindowShareMax", "tc", "tslug", func(cfg *Config) { cfg.WindowShareMax = -1 }, "window_share_max"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEngine(t)
			e.geom.NameShortname, e.geom.NameSlug = tt.shortname, tt.slug
			if tt.configure != nil {
				tt.configure(&e.cfg)
			}
			fake := installFakeTmux(t, e)

			spec := hiddenSpec("worker", "")
			_, addErr := e.AddStrand(spec)
			_, replaceErr := e.ReplaceStrand("any-guid", spec)
			for op, err := range map[string]error{"AddStrand": addErr, "ReplaceStrand": replaceErr} {
				if err == nil || !strings.Contains(err.Error(), tt.wantText) {
					t.Errorf("%s error = %v, want it to contain %q", op, err, tt.wantText)
				}
			}
			if calls := len(fake.Calls()); calls != 0 {
				t.Errorf("tmux commands issued = %d, want 0 (a refused call never boots tmux)", calls)
			}
		})
	}
}

// TestAlivePanePIDs pins the reap-root selection: only a requested, present, alive pane contributes its pid.
// A dead pane's recorded pid may already have been reused by an unrelated process,
// so it must never seed the descendant closure that the reap force-kills.
//
//testtiming:keep pins the reap-root selection: only a pane that is requested, present and alive contributes its pid, a dead, pid-less or absent one never does since a dead pane's recorded pid may have been reused; its covering tests run this code without asserting it
func TestAlivePanePIDs(t *testing.T) {
	tiergate.Require(t, 0)
	live := []LivePane{
		{ID: "%1", Dead: false, PID: 100},
		{ID: "%2", Dead: true, PID: 200},
		{ID: "%3", Dead: false, PID: 300},
		{ID: "%4", Dead: false, PID: 0},
	}

	got := alivePanePIDs([]string{"%1", "%2", "%4", "%9"}, live)
	if len(got) != 1 || got[0] != 100 {
		t.Fatalf("alivePanePIDs = %v, want [100] (alive+requested only; dead %%2 excluded, pid-less %%4 excluded, absent %%9 excluded)", got)
	}

	if got := alivePanePIDs(nil, live); got != nil {
		t.Errorf("alivePanePIDs(no panes) = %v, want nil", got)
	}
}

// TestSessionReapRoots pins that Down's reap roots exclude a dead pane's recorded pid.
// tmux keeps reporting a dead pane's #{pane_pid} indefinitely:
// remain-on-exit is on for every reed session, and reconcile keeps the last dead pane and any dead Selvage corpse.
// Once the OS recycles that pid, the root from the dead pane would expand an unrelated process's subtree:
// Down would block on it for the full reapExitTimeout, and then SIGKILL it.
// The dead-pane row is the assertion that matters;
// the pid-less row pins that the two forms share one predicate rather than each re-deriving it.
//
//testtiming:keep pins that Down's reap roots exclude a dead pane's recorded pid, a pid-less pane and a corpse-only session; its covering tests run this code without asserting it
func TestSessionReapRoots(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		live []LivePane
		want []int
	}{
		{
			name: "dead pane's recorded pid is never a reap root",
			live: []LivePane{
				{ID: "%1", Dead: false, PID: 100},
				{ID: "%2", Dead: true, PID: 200},
				{ID: "%3", Dead: false, PID: 300},
			},
			want: []int{100, 300},
		},
		{
			name: "pid-less pane contributes nothing",
			live: []LivePane{{ID: "%1", Dead: false, PID: 0}},
			want: nil,
		},
		{
			name: "every pane dead (the kept-corpse session shape)",
			live: []LivePane{
				{ID: "%1", Dead: true, PID: 100},
				{ID: "%2", Dead: true, PID: 200},
			},
			want: nil,
		},
		{
			name: "no panes at all",
			live: nil,
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sessionReapRoots(tt.live)
			if !slices.Equal(got, tt.want) {
				t.Errorf("sessionReapRoots(%v) = %v; want %v", tt.live, got, tt.want)
			}
		})
	}
}

// TestPaneIDsInSession pins the filter that keeps only this worktree's session panes among persisted pane ids.
// The -L socket is per hub and tmux pane ids are server-global,
// so a stale or copied reed.json can carry a valid id belonging to a sibling worktree's live session.
// Without the filter, a remove kills a sibling worktree's strand pane and its process while reporting ok:true.
//
//testtiming:keep pins the kill-pane targets being filtered to panes of this worktree's session, a dead but present pane kept and a sibling worktree's pane id dropped; its covering tests run this code without asserting it
func TestPaneIDsInSession(t *testing.T) {
	tiergate.Require(t, 0)
	live := []LivePane{
		{ID: "%1", Dead: false},
		{ID: "%2", Dead: true},
	}

	tests := []struct {
		name    string
		paneIDs []string
		want    []string
	}{
		{
			name:    "every id is a pane of this session",
			paneIDs: []string{"%1", "%2"},
			want:    []string{"%1", "%2"},
		},
		{
			name:    "a sibling worktree's live pane id is dropped",
			paneIDs: []string{"%1", "%7"},
			want:    []string{"%1"},
		},
		{
			name:    "a dead-but-present pane is kept, since membership and not aliveness is the filter",
			paneIDs: []string{"%2"},
			want:    []string{"%2"},
		},
		{
			name:    "no id belongs to this session",
			paneIDs: []string{"%7", "%8"},
			want:    []string{},
		},
		{
			name:    "an empty request stays empty",
			paneIDs: nil,
			want:    []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := paneIDsInSession(tt.paneIDs, live)
			if !slices.Equal(got, tt.want) {
				t.Errorf("paneIDsInSession(%v, live) = %v; want %v", tt.paneIDs, got, tt.want)
			}
		})
	}
}

// TestWriteOps_RefuseARetiredAnchor pins that each write op refuses a Go-built display naming a retired anchor.
// The refusal comes before any pane or state changes.
// ReplaceStrand removes the old strand and kills its pane before it adds,
// so its refusal has to come at its head, which the replace rows pin.
func TestWriteOps_RefuseARetiredAnchor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const persistedGUID = "persisted-guid"
	ops := []struct {
		name string
		run  func(e *Engine, display render.Display) error
	}{
		{"AddStrand", func(e *Engine, display render.Display) error {
			_, err := e.AddStrand(AddSpec{NameOverride: "fresh", Cmd: "x", Display: display})
			return err
		}},
		{"AddStrandUnless", func(e *Engine, display render.Display) error {
			_, _, err := e.AddStrandUnless(AddSpec{NameOverride: "fresh", Cmd: "x", Display: display}, "absent")
			return err
		}},
		{"UpdateStrand", func(e *Engine, display render.Display) error {
			_, err := e.UpdateStrand(persistedGUID, display)
			return err
		}},
		{"ReplaceStrand", func(e *Engine, display render.Display) error {
			_, err := e.ReplaceStrand(persistedGUID, AddSpec{NameOverride: "fresh", Cmd: "x", Display: display})
			return err
		}},
	}
	for _, op := range ops {
		for _, anchor := range []render.Anchor{"below-parent", "top"} {
			t.Run(op.name+"_"+string(anchor), func(t *testing.T) {
				t.Parallel()

				e := newTestEngine(t)
				fake := installIfAbsentTmux(t, e, "%1 0 0 100 20 4321\n")
				fake.mustNotCall("split-window", "new-window", "kill-pane")
				persisted := Strand{GUID: persistedGUID, Name: "tc:tslug:keep", PaneID: "%1", Display: render.Display{Anchor: render.AnchorOwnWindow}}
				if err := SaveState(e.stateDir(), &ReedState{Strands: []Strand{persisted}}); err != nil {
					t.Fatalf("SaveState: %v", err)
				}
				statePath := filepath.Join(e.stateDir(), reedStateFileName)
				stateBefore, err := os.ReadFile(statePath)
				if err != nil {
					t.Fatalf("read state: %v", err)
				}

				err = op.run(e, render.Display{Anchor: anchor})
				if err == nil {
					t.Fatalf("%s = nil error, want the retired anchor %q refused", op.name, anchor)
				}
				for _, want := range []string{string(anchor), "retired", string(render.AnchorOwnWindow)} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("%s error = %q, want it to contain %q", op.name, err, want)
					}
				}
				stateAfter, err := os.ReadFile(statePath)
				if err != nil {
					t.Fatalf("read state: %v", err)
				}
				if string(stateAfter) != string(stateBefore) {
					t.Errorf("persisted state after the refusal = %s, want unchanged %s", stateAfter, stateBefore)
				}
			})
		}
	}
}
