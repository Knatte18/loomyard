// ownwindowplan_test.go pins the own-window decisions that read the session's pane listing.
// It pins which own windows end with a removal and how many members of a group hold a pane.
// It also pins which panes read present to a liveness check and which window of a name an open window adopts.
// The unexported test function is a subtest of a verb-family test in verbfamilies_test.go.

package reedengine

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOwnWindowsLosingPanes pins which own windows end with a kill and which only lose panes.
func TestOwnWindowsLosingPanes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	own := func(window, pane string) windowPane { return windowPane{WindowID: window, Own: true, PaneID: pane} }
	tests := []struct {
		name       string
		windows    []windowPane
		kill       []string
		wantEnding []string
		wantLeft   []string
	}{
		{"WindowLosingItsOnlyPaneEnds", []windowPane{own("@3", "%5"), own("@4", "%6")}, []string{"%5"}, []string{"@3"}, nil},
		{"SharedWindowKeepingAPaneIsLeft", []windowPane{own("@3", "%5"), own("@3", "%6")}, []string{"%6"}, nil, []string{"@3"}},
		{"SharedWindowLosingEveryPaneEnds", []windowPane{own("@3", "%5"), own("@3", "%6")}, []string{"%5", "%6"}, []string{"@3"}, nil},
		{
			"DeadPaneStillKeepsItsWindowOpen",
			[]windowPane{own("@3", "%5"), {WindowID: "@3", Own: true, PaneID: "%6", Dead: true}},
			[]string{"%5"},
			nil,
			[]string{"@3"},
		},
		{"WindowWithoutTheOwnMarkerIsInNeitherList", []windowPane{{WindowID: "@0", PaneID: "%1"}}, []string{"%1"}, nil, nil},
		{"WindowWithNoKilledPaneIsInNeitherList", []windowPane{own("@3", "%5")}, []string{"%9"}, nil, nil},
		{
			"ListingOrderIsKeptAndEachWindowCountsOnce",
			[]windowPane{own("@9", "%1"), own("@2", "%2"), own("@9", "%3"), own("@7", "%4"), own("@7", "%8")},
			[]string{"%1", "%2", "%3", "%4"},
			[]string{"@9", "@2"},
			[]string{"@7"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ending, left := ownWindowsLosingPanes(tt.windows, tt.kill)

			if !slices.Equal(ending, tt.wantEnding) || !slices.Equal(left, tt.wantLeft) {
				t.Errorf("ownWindowsLosingPanes() = (%v, %v), want (%v, %v)", ending, left, tt.wantEnding, tt.wantLeft)
			}
		})
	}
}

// TestGroupLiveCount pins which strands count toward a group's size and which window holds the group.
func TestGroupLiveCount(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	member := func(guid, group, pane string) Strand {
		return Strand{GUID: guid, PaneID: pane, Display: render.Display{Anchor: render.AnchorOwnWindow, Window: group}}
	}
	strands := []Strand{
		member("a", "pair", "%5"),
		member("b", "pair", "%6"),
		member("c", "pair", "%99"),
		member("d", "other", "%9"),
		member("e", "pair", ""),
	}
	windows := []windowPane{
		{WindowID: "@4", Own: true, Group: "pair", PaneID: "%5", Dead: true},
		{WindowID: "@4", Own: true, Group: "pair", PaneID: "%6"},
		{WindowID: "@7", Own: true, Group: "other", PaneID: "%9"},
	}
	tests := []struct {
		name        string
		group, self string
		windows     []windowPane
		wantCount   int
		wantWindow  string
	}{
		{"DeadMemberStillCountsAndUnlistedOrUnboundDoNot", "pair", "newcomer", windows, 2, "@4"},
		{"TheStrandItselfIsLeftOut", "pair", "a", windows, 1, "@4"},
		{"AnotherGroupIsLeftOut", "other", "newcomer", windows, 1, "@7"},
		{"GroupWithNoStrandHasNoCountAndNoWindow", "ghost", "newcomer", windows, 0, ""},
		{
			"WindowWithoutTheOwnMarkerIsNotTheGroupWindow",
			"pair", "newcomer",
			[]windowPane{{WindowID: "@0", Group: "pair", PaneID: "%5"}},
			1, "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			count, window := groupLiveCount(strands, tt.group, tt.self, tt.windows)

			if count != tt.wantCount || window != tt.wantWindow {
				t.Errorf("groupLiveCount(%q, %q) = (%d, %q), want (%d, %q)", tt.group, tt.self, count, window, tt.wantCount, tt.wantWindow)
			}
		})
	}
}

// TestPresentPanes pins which panes a liveness read sees.
// An own-window pane is present alive or dead, and a pane the operator killed by hand reads absent.
func TestPresentPanes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bound := func(guid, pane string, d render.Display) Strand { return Strand{GUID: guid, PaneID: pane, Display: d} }
	ownDisplay := render.Display{Anchor: render.AnchorOwnWindow}
	tests := []struct {
		name    string
		strands []Strand
		live    []LivePane
		windows []windowPane
		want    []LivePane
	}{
		{
			"DeadOwnWindowPaneIsPresentAndStaysDead",
			[]Strand{bound("o", "%5", ownDisplay)},
			nil,
			[]windowPane{{WindowID: "@4", Own: true, PaneID: "%5", Dead: true}},
			[]LivePane{{ID: "%5", Dead: true}},
		},
		{"PaneTheOperatorKilledReadsAbsent", []Strand{bound("o", "%5", ownDisplay)}, nil, nil, nil},
		{
			"PaneAlreadyHeldIsNotListedTwice",
			[]Strand{bound("o", "%5", ownDisplay)},
			[]LivePane{{ID: "%5", PID: 7}},
			[]windowPane{{WindowID: "@4", Own: true, PaneID: "%5", PID: 8}},
			[]LivePane{{ID: "%5", PID: 7}},
		},
		{
			"WindowPaneBoundToNoStrandIsNotPresent",
			nil,
			[]LivePane{{ID: "%1"}},
			[]windowPane{{WindowID: "@4", Own: true, PaneID: "%5"}},
			[]LivePane{{ID: "%1"}},
		},
		{
			"OverviewStrandPaneIsPresent",
			[]Strand{bound("v", "%6", render.Display{Anchor: render.AnchorOverview})},
			nil,
			[]windowPane{{WindowID: "@2", Own: true, PaneID: "%6"}},
			[]LivePane{{ID: "%6"}},
		},
		{
			"HiddenStrandPaneInAWindowIsNotPresent",
			[]Strand{bound("h", "%7", render.Display{Anchor: render.AnchorHidden})},
			[]LivePane{{ID: "%1"}},
			[]windowPane{{WindowID: "@3", PaneID: "%7"}},
			[]LivePane{{ID: "%1"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := presentPanes(tt.strands, tt.live, tt.windows)

			if !slices.Equal(got, tt.want) {
				t.Errorf("presentPanes() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// testFindWindowAdoptsOnlyHidden pins which window of a name an open adopts.
// An own window or a hand-made window of the same name is never the one it adopts, kills or replaces.
func testFindWindowAdoptsOnlyHidden(t *testing.T) {
	tests := []struct {
		name    string
		listing string
		want    *namedWindow
	}{
		{"OwnWindowOfTheSameNameIsNotAdopted", "@2 %5 0 0 explore\n", nil},
		{"HiddenWindowOfTheSameNameIsFound", "@3 %6 0 1 explore\n", &namedWindow{windowID: "@3", paneID: "%6"}},
		{"DeadHiddenWindowIsFoundDead", "@3 %6 1 1 explore\n", &namedWindow{windowID: "@3", paneID: "%6", paneDead: true}},
		{"HiddenWindowOfAnotherNameIsNotFound", "@3 %6 0 1 other\n", nil},
		{"HiddenWindowIsFoundBesideAnOwnWindowOfTheName", "@2 %5 0 0 explore\n@3 %6 0 1 explore\n", &namedWindow{windowID: "@3", paneID: "%6"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answer(sessionListVerb, tt.listing, nil)

			got, err := e.findWindowLocked("explore")

			if err != nil {
				t.Fatalf("findWindowLocked: %v", err)
			}
			if (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
				t.Errorf("findWindowLocked() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
