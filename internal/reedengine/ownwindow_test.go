// ownwindow_test.go pins the own-window group placement.
// It pins the pure plan that chooses between a shared window and a window of its own.
// It pins the join of a pane into a group's shared window.
// It pins the rule deciding which window a viewer leaves for a new agent window,
// and the window an automatic switch lands on.

package reedengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPlanOwnWindowPlacement pins the placement and the group record planOwnWindowPlacement returns for each arrival in a group.
func TestPlanOwnWindowPlacement(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	group := func(name string, size int) render.Display {
		return render.Display{Anchor: render.AnchorOwnWindow, Window: name, WindowSize: size}
	}
	shared2 := WindowGroup{Shared: true, Size: 2}
	tests := []struct {
		name        string
		groups      map[string]WindowGroup
		display     render.Display
		shareMax    int
		liveCount   int
		groupWindow string
		wantPlace   ownWindowPlacement
		wantRecord  WindowGroup
		wantErr     []string
	}{
		{name: "UngroupedIsApartWithNoRecord", display: group("", 0), shareMax: 2, wantPlace: placeApart},
		{name: "FirstOfAGroupOfTwoUnderTheCapStartsTheSharedWindow", display: group("pair", 2), shareMax: 2, wantPlace: placeNewShared, wantRecord: shared2},
		{name: "SecondOfAGroupOfTwoJoins", groups: map[string]WindowGroup{"pair": shared2}, display: group("pair", 2), shareMax: 2, liveCount: 1, groupWindow: "@4", wantPlace: placeJoinShared, wantRecord: shared2},
		{name: "EitherArrivalOrderEndsShared", display: group("pair", 2), shareMax: 2, liveCount: 1, groupWindow: "@4", wantPlace: placeJoinShared, wantRecord: shared2},
		{name: "GroupOfFiveIsApart", display: group("five", 5), shareMax: 2, wantPlace: placeApart, wantRecord: WindowGroup{Shared: false, Size: 5}},
		{name: "ShareMaxZeroIsApart", display: group("pair", 2), shareMax: 0, wantPlace: placeApart, wantRecord: WindowGroup{Shared: false, Size: 2}},
		{name: "ZeroSizeReadsAsOne", display: group("solo", 0), shareMax: 2, wantPlace: placeNewShared, wantRecord: WindowGroup{Shared: true, Size: 1}},
		{name: "SizeMismatchIsRefusedNamingBothSizes", groups: map[string]WindowGroup{"pair": shared2}, display: group("pair", 3), shareMax: 2, wantErr: []string{"size 2", "size 3"}},
		{name: "RecordedChoiceBeatsAChangedCap", groups: map[string]WindowGroup{"pair": shared2}, display: group("pair", 2), shareMax: 0, liveCount: 1, groupWindow: "@4", wantPlace: placeJoinShared, wantRecord: shared2},
		{name: "OverflowPastTheRecordedSizeIsApart", groups: map[string]WindowGroup{"pair": shared2}, display: group("pair", 2), shareMax: 2, liveCount: 2, groupWindow: "@4", wantPlace: placeApart, wantRecord: shared2},
		{name: "SharedRecordWithNoLiveWindowStartsIt", groups: map[string]WindowGroup{"pair": shared2}, display: group("pair", 2), shareMax: 2, wantPlace: placeNewShared, wantRecord: shared2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			place, record, err := planOwnWindowPlacement(tt.groups, tt.display, tt.shareMax, tt.liveCount, tt.groupWindow)
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("planOwnWindowPlacement = nil error, want one containing %q", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error = %q, want it to contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("planOwnWindowPlacement: %v", err)
			}
			if place != tt.wantPlace || record != tt.wantRecord {
				t.Errorf("planOwnWindowPlacement = (%d, %+v), want (%d, %+v)", place, record, tt.wantPlace, tt.wantRecord)
			}
		})
	}
}

// TestNewAgentWindowSelected pins whether a new agent window takes the viewer.
// A Focus strand always does, and a KeepViewer strand never does.
// Any other strand does exactly when the session's follow state reads on.
// It captures the process-global logger output, so it does not run in parallel.
func TestRelevantWindow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	own := render.Display{Anchor: render.AnchorOwnWindow}
	overview := render.Display{Anchor: render.AnchorOverview}
	st := &ReedState{Strands: []Strand{
		{GUID: "alpha", PaneID: "%10", Display: own},
		{GUID: "beta", PaneID: "%11", Display: own},
		{GUID: "status", PaneID: "%12", Display: overview},
		{GUID: "runs", PaneID: "%13", Display: overview},
	}}
	windows := []sessionWindow{{ID: "@4", Index: 0}, {ID: "@3", Index: 1}, {ID: "@1", Index: 2}, {ID: "@2", Index: 3}}
	tests := []struct {
		name string
		// dead names the panes listed as dead.
		dead []string
		// absent drops the overview panes from the listing.
		absent bool
		want   string
	}{
		{name: "NewestLiveAgent", want: "@2"},
		{name: "DeadNewestAgentFallsBackToTheOlderLiveAgent", dead: []string{"%11"}, want: "@1"},
		{name: "NoLiveAgentFallsBackToTheLowestIndexOverview", dead: []string{"%10", "%11"}, want: "@4"},
		{name: "NeitherLiveAgentNorOverview", dead: []string{"%10", "%11"}, absent: true, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			panes := []windowPane{{WindowID: "@1", PaneID: "%10"}, {WindowID: "@2", PaneID: "%11"}}
			if !tt.absent {
				panes = append(panes, windowPane{WindowID: "@3", PaneID: "%12"}, windowPane{WindowID: "@4", PaneID: "%13"})
			}
			for i := range panes {
				panes[i].Dead = slices.Contains(tt.dead, panes[i].PaneID)
			}

			if got := relevantWindow(st, windows, panes, nil); got != tt.want {
				t.Errorf("relevantWindow() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewAgentWindowSelected(t *testing.T) {
	tiergate.Require(t, 0)
	own := render.Display{Anchor: render.AnchorOwnWindow}
	focus := render.Display{Anchor: render.AnchorOwnWindow, Focus: true}
	keep := render.Display{Anchor: render.AnchorOwnWindow, KeepViewer: true}
	tests := []struct {
		name       string
		display    render.Display
		follow     string
		followErr  error
		want       bool
		wantRead   bool
		wantWarned bool
	}{
		{name: "an unset follow option reads on", display: own, follow: "", want: true, wantRead: true},
		{name: "follow on takes the viewer", display: own, follow: "on", want: true, wantRead: true},
		{name: "follow off keeps the viewer", display: own, follow: "off", want: false, wantRead: true},
		{name: "a failed follow read keeps the viewer and warns", display: own, followErr: errors.New("no server"), want: false, wantRead: true, wantWarned: true},
		{name: "a focus strand takes the viewer with follow off", display: focus, follow: "off", want: true},
		{name: "a keep-viewer strand leaves the viewer with follow on", display: keep, follow: "on", want: false},
		{name: "focus wins over keep-viewer", display: render.Display{Anchor: render.AnchorOwnWindow, Focus: true, KeepViewer: true}, follow: "off", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, fake := newAttachTestEngine(t, goodAttachStrands())
			fake.answerFormat("#{@lym_follow}", tt.follow, tt.followErr)
			buf := logcapture.CaptureVerbose(t)

			if got := e.newAgentWindowTakesViewerLocked(tt.display); got != tt.want {
				t.Errorf("newAgentWindowTakesViewerLocked(%+v) with follow %q, err %v = %v, want %v", tt.display, tt.follow, tt.followErr, got, tt.want)
			}
			reads := 0
			for _, argv := range fake.ArgvFor("display-message") {
				if argv[len(argv)-1] == "#{@lym_follow}" {
					reads++
				}
			}
			if (reads == 1) != tt.wantRead || reads > 1 {
				t.Errorf("follow reads = %d, want read = %v", reads, tt.wantRead)
			}
			if warned := strings.Contains(buf.String(), "could not read the follow state"); warned != tt.wantWarned {
				t.Errorf("follow-read Warn logged = %v, want %v (log %q)", warned, tt.wantWarned, buf.String())
			}
		})
	}
}

// TestJoinGroupWindowLocked_RefusesASilentlyReusedPane pins a refused split of the group window's own pane.
// A refused split runs no layout.
// The answer a genuine join gets from a real tmux is proven by ownwindow_integration_test.go.
func TestJoinGroupWindowLocked_RefusesASilentlyReusedPane(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	windows := []windowPane{{WindowID: "@4", Own: true, Group: "pair", PaneID: "%5"}, {WindowID: "@0", PaneID: "%1"}}

	t.Run("ReusedPaneIsRefused", func(t *testing.T) {
		t.Parallel()
		e := newTestEngine(t)
		fake := installFakeTmux(t, e)
		fake.answer("split-window", "%5\n", nil)
		fake.mustNotCall("select-layout")

		if got, err := e.joinGroupWindowLocked("@4", windows, "-h"); err == nil {
			t.Errorf("joinGroupWindowLocked = %q, nil; want the split-guard error", got)
		}
	})
}
