// ownwindow_test.go pins the own-window group placement.
// It pins the pure plan that chooses between a shared window and a window of its own.
// It pins the join of a pane into a group's shared window.
// It pins the rule deciding which window a viewer leaves for a new agent window,
// and the window an automatic switch lands on.
// It pins the tmux calls of a removal that ends or leaves a window against the scripted tmux fake.
// It pins the calls for a shared window's layout the same way.
// The unexported test functions are subtests of the verb-family tests in verbfamilies_test.go.

package reedengine

import (
	"errors"
	"maps"
	"runtime"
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

// TestRelevantWindow pins which window an automatic switch lands on.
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

// testNewAgentWindowSelected pins whether a new agent window takes the viewer.
// A Focus strand always does, and a KeepViewer strand never does.
// Any other strand does exactly when the session's follow state reads on.
// It captures the process-global logger output, so it does not run in parallel.
func testNewAgentWindowSelected(t *testing.T) {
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

// newOwnWindowFakeEngine returns an engine whose tmux calls the returned fake records and answers from its scripts.
func newOwnWindowFakeEngine(t *testing.T) (*Engine, *fakeTmux) {
	t.Helper()
	e := newTestEngine(t)
	return e, installFakeTmux(t, e)
}

// testJoinGroupWindowLocked pins the split a join sends and the refusal of a split that answers with a reused pane.
// It splits the first pane of the group window, detached, in the told direction, in the engine's pane directory.
// A group window that lists no pane sends no split.
// A split that answers with the first pane's own id is refused and runs no layout.
// The answer a genuine join gets from a real tmux is proven by windowflow_integration_test.go.
func testJoinGroupWindowLocked(t *testing.T) {
	windows := []windowPane{
		{WindowID: "@0", PaneID: "%1"},
		{WindowID: "@4", Own: true, Group: "pair", PaneID: "%5"},
		{WindowID: "@4", Own: true, Group: "pair", PaneID: "%6"},
	}
	tests := []struct {
		name        string
		groupWindow string
		splitFlag   string
		// splitAnswer is the pane id the scripted split-window prints.
		splitAnswer string
		wantPane    string
		// wantTarget is the pane the split must target; empty when no split is sent.
		wantTarget string
		wantErr    bool
	}{
		{"WidthSplitsTheFirstPaneOfTheGroupWindow", "@4", "-h", "%9", "%9", "%5", false},
		{"HeightSplitsTheFirstPaneOfTheGroupWindow", "@4", "-v", "%9", "%9", "%5", false},
		{"GroupWindowListingNoPaneSendsNoSplit", "@8", "-h", "%9", "", "", true},
		{"ReusedPaneIsRefused", "@4", "-h", "%5", "", "%5", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, fake := newOwnWindowFakeEngine(t)
			fake.answer("split-window", tt.splitAnswer+"\n", nil)
			if tt.wantErr {
				fake.mustNotCall("select-layout")
			}

			got, err := e.joinGroupWindowLocked(tt.groupWindow, windows, tt.splitFlag)

			wantSplits := 0
			if tt.wantTarget != "" {
				wantSplits = 1
			}
			if splits := fake.Count("split-window"); splits != wantSplits {
				t.Errorf("split-window calls = %d, want %d", splits, wantSplits)
			}
			if tt.wantErr {
				if err == nil {
					t.Errorf("joinGroupWindowLocked = (%q, nil), want an error", got)
				}
				return
			}
			if err != nil || got != tt.wantPane {
				t.Fatalf("joinGroupWindowLocked = (%q, %v), want (%q, nil)", got, err, tt.wantPane)
			}
			want := []string{"split-window", "-d", tt.splitFlag, "-t", tt.wantTarget, "-c", e.geom.PaneCwd, "-P", "-F", "#{pane_id}"}
			if argv := fake.LastArgv("split-window"); !slices.Equal(argv, want) {
				t.Errorf("split-window argv = %v, want %v", argv, want)
			}
		})
	}
}

// testCreateOwnWindowPaneSizeMismatch pins the refusal of a strand declaring another size.
// The refusal comes before tmux creates a window or a pane, and leaves the group's record as it was.
func testCreateOwnWindowPaneSizeMismatch(t *testing.T) {
	e, fake := newOwnWindowFakeEngine(t)
	fake.answerWindowPanes("", nil)
	fake.mustNotCall("new-window", "split-window")
	shared := WindowGroup{Shared: true, Size: 2}
	st := &ReedState{WindowGroups: map[string]WindowGroup{"pair": shared}}
	s := &Strand{GUID: "x", Display: render.Display{Anchor: render.AnchorOwnWindow, Window: "pair", WindowSize: 3}}

	paneID, err := e.createOwnWindowPaneLocked(st, s)

	if err == nil || !strings.Contains(err.Error(), "size 2") || !strings.Contains(err.Error(), "size 3") {
		t.Fatalf("createOwnWindowPaneLocked = (%q, %v), want a refusal naming size 2 and size 3", paneID, err)
	}
	if st.WindowGroups["pair"] != shared {
		t.Errorf("group record = %+v after the refusal, want it kept as %+v", st.WindowGroups["pair"], shared)
	}
}

// testKillStrandPanes pins what a removal does to the windows of the panes it kills.
// A viewer on a window that ends moves first, to the newest live agent window and never to the shell window.
// A viewer elsewhere stays, and a window that keeps a pane ends nothing and moves nobody.
func testKillStrandPanes(t *testing.T) {
	const (
		shellPane = "@0 0 - %1 0 0 shell\n"
		agentA    = "@1 1 - %10 0 0 a\n"
		agentB    = "@2 1 - %11 0 0 b\n"
		sharedC   = "@5 1 pair %20 0 0 c\n"
		sharedD   = "@5 1 pair %21 0 0 d\n"
		// The shell window has the highest index, so a switch that falls back on it would show.
		windowList = "@1 1 0 0 a\n@2 2 0 0 b\n@5 3 0 0 pair\n@0 9 0 0 shell\n"
	)
	own := render.Display{Anchor: render.AnchorOwnWindow}
	shared := render.Display{Anchor: render.AnchorOwnWindow, Window: "pair", WindowSize: 2}
	st := &ReedState{Strands: []Strand{
		{GUID: "a", PaneID: "%10", Display: own},
		{GUID: "b", PaneID: "%11", Display: own},
		{GUID: "c", PaneID: "%20", Display: shared},
		{GUID: "d", PaneID: "%21", Display: shared},
	}}
	tests := []struct {
		name         string
		panes        string
		kill         []string
		current      string
		selectOnEnd  bool
		wantSequence []string
		wantSelect   string
		wantKilled   []string
		wantLeft     []string
		wantEnded    bool
		// wantCurrentReads is how many times the removal reads the session's current window.
		wantCurrentReads int
	}{
		{
			name:  "ViewerOnTheEndingWindowMovesToTheNewestLiveAgentBeforeTheKill",
			panes: shellPane + agentA + agentB, kill: []string{"%11"}, current: "@2", selectOnEnd: true,
			wantSequence: []string{"select-window", "kill-pane"}, wantSelect: "@1",
			wantKilled: []string{"%11"}, wantEnded: true, wantCurrentReads: 1,
		},
		{
			name:  "ViewerOnAnotherWindowStays",
			panes: shellPane + agentA + agentB, kill: []string{"%11"}, current: "@1", selectOnEnd: true,
			wantSequence: []string{"kill-pane"}, wantKilled: []string{"%11"}, wantCurrentReads: 1,
		},
		{
			name:  "ViewerStaysWhenTheCallerSelectsNothing",
			panes: shellPane + agentA + agentB, kill: []string{"%11"}, current: "@2", selectOnEnd: false,
			wantSequence: []string{"kill-pane"}, wantKilled: []string{"%11"}, wantEnded: true, wantCurrentReads: 1,
		},
		{
			name:  "LastAgentWindowLeavesTheViewerToTmux",
			panes: shellPane + agentA, kill: []string{"%10"}, current: "@1", selectOnEnd: true,
			wantSequence: []string{"kill-pane"}, wantKilled: []string{"%10"}, wantEnded: true, wantCurrentReads: 1,
		},
		{
			name:  "StrandLeavingASharedWindowEndsNothingAndMovesNobody",
			panes: shellPane + sharedC + sharedD, kill: []string{"%21"}, current: "@5", selectOnEnd: true,
			wantSequence: []string{"kill-pane"}, wantKilled: []string{"%21"}, wantLeft: []string{"@5"},
		},
		{
			name:  "PaneOutsideTheSessionIsNotKilled",
			panes: shellPane + agentA, kill: []string{"%99"}, current: "@1", selectOnEnd: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, fake := newOwnWindowFakeEngine(t)
			fake.answerWindowPanes(tt.panes, nil)
			fake.answer("list-windows", windowList, nil)
			fake.answerFormat("#{window_id}", tt.current+"\n", nil)

			_, left, ended := e.killStrandPanes(st, tt.kill, tt.selectOnEnd)

			if got := fake.Sequence("select-window", "kill-pane"); !slices.Equal(got, tt.wantSequence) {
				t.Errorf("select and kill calls = %v, want %v", got, tt.wantSequence)
			}
			if tt.wantSelect != "" {
				if argv := fake.LastArgv("select-window"); !slices.Equal(argv, []string{"select-window", "-t", tt.wantSelect}) {
					t.Errorf("select-window argv = %v, want a select of %s", argv, tt.wantSelect)
				}
			}
			var killed []string
			for _, argv := range fake.ArgvFor("kill-pane") {
				killed = append(killed, argv[len(argv)-1])
			}
			if !slices.Equal(killed, tt.wantKilled) {
				t.Errorf("kill-pane targets = %v, want %v", killed, tt.wantKilled)
			}
			if !slices.Equal(left, tt.wantLeft) || ended != tt.wantEnded {
				t.Errorf("killStrandPanes left = %v, ended current = %v, want %v, %v", left, ended, tt.wantLeft, tt.wantEnded)
			}
			if got := fake.Count("set-option"); got != 0 {
				t.Errorf("set-option calls = %d, want the follow state left alone", got)
			}
			if got := fake.Count("display-message"); got != tt.wantCurrentReads {
				t.Errorf("display-message calls = %d, want %d", got, tt.wantCurrentReads)
			}
		})
	}
}

// testRelayoutSharedWindowsLocked pins the layout and the resize hook each shared window gets in the configured split,
// and that an invalid window config skips every layout and names its key.
func testRelayoutSharedWindowsLocked(t *testing.T) {
	const (
		widthHook  = "if-shell -F '#{?window_zoomed_flag,0,1}' 'select-layout even-horizontal'"
		heightHook = "if-shell -F '#{?window_zoomed_flag,0,1}' 'select-layout even-vertical'"
	)
	tests := []struct {
		name        string
		split       string
		shareMax    int
		windows     []string
		wantWarning string
		wantLayout  string
		wantHook    string
	}{
		{name: "UnsetSplitLaysOutSideBySide", split: "", windows: []string{"@4"}, wantLayout: "even-horizontal", wantHook: widthHook},
		{name: "WidthSplitLaysOutSideBySide", split: "width", windows: []string{"@4"}, wantLayout: "even-horizontal", wantHook: widthHook},
		{name: "HeightSplitLaysEveryWindowOutStacked", split: "height", windows: []string{"@4", "@5"}, wantLayout: "even-vertical", wantHook: heightHook},
		{name: "InvalidSplitSkipsEveryLayoutAndNamesTheKey", split: "diagonal", windows: []string{"@4"}, wantWarning: "window_split"},
		{
			name:  "NegativeShareMaxSkipsEveryLayoutAndNamesTheKey",
			split: "width", shareMax: -1, windows: []string{"@4"}, wantWarning: "window_share_max",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, fake := newOwnWindowFakeEngine(t)
			e.cfg.WindowSplit, e.cfg.WindowShareMax = tt.split, tt.shareMax

			warning := e.relayoutSharedWindowsLocked(tt.windows)

			if tt.wantWarning != "" {
				if !strings.Contains(warning, tt.wantWarning) {
					t.Errorf("warning = %q, want it to name %s", warning, tt.wantWarning)
				}
				if calls := fake.Calls(); len(calls) != 0 {
					t.Errorf("tmux calls = %v after an invalid config, want none", calls)
				}
				return
			}
			if warning != "" {
				t.Errorf("warning = %q, want none", warning)
			}
			var wantLayouts [][]string
			for _, window := range tt.windows {
				wantLayouts = append(wantLayouts, []string{"select-layout", "-t", window, tt.wantLayout})
			}
			if got := fake.ArgvFor("select-layout"); !slices.EqualFunc(got, wantLayouts, slices.Equal) {
				t.Errorf("select-layout calls = %v, want %v", got, wantLayouts)
			}
			wantHooks := len(tt.windows)
			if runtime.GOOS == "windows" {
				wantHooks = 0
			}
			hooks := fake.SetHookCalls(windowResizedHookName)
			if len(hooks) != wantHooks {
				t.Fatalf("window-resized set-hook calls = %v, want %d", hooks, wantHooks)
			}
			for i, hook := range hooks {
				wantHook := []string{"set-hook", "-w", "-t", tt.windows[i], windowResizedHookName, tt.wantHook}
				if !slices.Equal(hook, wantHook) {
					t.Errorf("set-hook argv = %v, want %v", hook, wantHook)
				}
			}
		})
	}
}

// TestPruneWindowGroups pins which window group records stay: those a strand names.
func TestPruneWindowGroups(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	named := func(window string) Strand {
		return Strand{Display: render.Display{Anchor: render.AnchorOwnWindow, Window: window}}
	}
	tests := []struct {
		name    string
		strands []Strand
		groups  []string
		want    []string
	}{
		{"a group a strand names stays", []Strand{named("review")}, []string{"review"}, []string{"review"}},
		{"a group no strand names is deleted", []Strand{named("review")}, []string{"plan", "review"}, []string{"review"}},
		{"a strand with no window keeps no group", []Strand{named("")}, []string{"", "plan"}, nil},
		{"a state with no groups stays empty", []Strand{named("review")}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			st := &ReedState{Strands: tt.strands, WindowGroups: map[string]WindowGroup{}}
			for _, group := range tt.groups {
				st.WindowGroups[group] = WindowGroup{}
			}

			pruneWindowGroups(st)

			if got := slices.Sorted(maps.Keys(st.WindowGroups)); !slices.Equal(got, tt.want) {
				t.Errorf("window groups after the prune = %q, want %q", got, tt.want)
			}
		})
	}
}

// testKillReplacedOwnWindowPaneLocked pins when a relaunch kills the old pane.
// It kills it only when the session lists the pane in an own window, so a relaunched pane never leaves a second copy.
func testKillReplacedOwnWindowPaneLocked(t *testing.T) {
	tests := []struct {
		name       string
		previous   string
		listing    string
		wantKilled []string
	}{
		{"ReplacedPaneInAnOwnWindowIsKilled", "%5", "@4 1 - %5 0 0 t\n@4 1 - %9 0 0 t\n", []string{"%5"}},
		{"ReplacedPaneNoLongerListedIsLeftAlone", "%5", "@4 1 - %9 0 0 t\n", nil},
		{"ReplacedPaneInAWindowWithoutTheOwnMarkerIsLeftAlone", "%5", "@0 0 - %5 0 0 t\n@4 1 - %9 0 0 t\n", nil},
		{"NoPreviousPaneKillsNothing", "", "@4 1 - %9 0 0 t\n", nil},
		{"UnchangedPaneKillsNothing", "%9", "@4 1 - %9 0 0 t\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e, fake := newOwnWindowFakeEngine(t)
			fake.answerWindowPanes(tt.listing, nil)

			e.killReplacedOwnWindowPaneLocked(tt.previous, "%9")

			var killed []string
			for _, argv := range fake.ArgvFor("kill-pane") {
				killed = append(killed, argv[len(argv)-1])
			}
			if !slices.Equal(killed, tt.wantKilled) {
				t.Errorf("kill-pane targets = %v, want %v", killed, tt.wantKilled)
			}
		})
	}
}
