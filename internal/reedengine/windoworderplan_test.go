// windoworderplan_test.go pins where a new own window opens.
// It also pins which window the viewer lands on after an open or a replace.
// It drives the engine against the scripted multiplexer fake and asserts the tmux calls the engine sends.
// What a real tmux does with the shell window's rename and move is proven by windowflow_integration_test.go.
// The unexported test functions are subtests of the verb-family tests in verbfamilies_test.go.

package reedengine

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine/render"
)

// testOpenOwnWindowLocked pins the new-window placement, the viewer decision and the marks of an own-window open.
// An agent window opens after its previous window, else before the shell window.
// It takes the viewer for a Focus display or, unless KeepViewer is set, while follow reads on.
// On Linux it also takes a viewer who stands on the shell window and typed nothing there.
// An agent window that does not take the viewer is marked unseen.
// An overview window opens by its order key, is never selected and carries no unseen mark.
// A window of a strand with a segment carries the segment's color, and a group is recorded on the window.
// The unseen mark is never set on Windows, so the rows drop it there.
func testOpenOwnWindowLocked(t *testing.T) {
	own := render.Display{Anchor: render.AnchorOwnWindow}
	overview := render.Display{Anchor: render.AnchorOverview}
	const (
		shellLast       = "@1 0 0 0 alpha\n@0 1 0 0 shell\n"
		shellPaneInZero = "%1 @0\n"
	)
	tests := []struct {
		name    string
		display render.Display
		// previousPane is the pane the strand held before a relaunch; empty for a first launch.
		previousPane string
		// panes is the session's pane-to-window listing; empty reads as shellPaneInZero.
		panes string
		// windows is the session's window listing; empty reads as shellLast.
		windows string
		// strands are the other strands of the table.
		strands []Strand
		// noShell records no console pane.
		noShell bool
		follow  string
		// segment is the strand's segment, which colors its window; empty for none.
		segment string
		// group is the shared window's group; empty for a window of its own.
		group string
		// current is the window the viewer is on; empty reads as no answer.
		current string
		// shellRead is the shell terminal's last input read, relative to now; the terminal was made now.
		shellRead time.Duration
		// linuxOnly marks a row whose viewer moves on Linux alone.
		linuxOnly bool

		wantPlacement []string
		wantName      string
		wantSelect    bool
		wantOptions   []string
	}{
		{
			name: "an agent opens before the shell window and takes the viewer while follow reads on", display: own, follow: "on",
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantSelect: true, wantOptions: []string{"@lym_own=1"},
		},
		{
			name: "an agent opens unselected and marked unseen while follow reads off", display: own, follow: "off",
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantOptions: []string{"@lym_own=1", "@lym_unseen=1"},
		},
		{
			name: "a focus agent takes the viewer with follow off", display: render.Display{Anchor: render.AnchorOwnWindow, Focus: true}, follow: "off",
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantSelect: true, wantOptions: []string{"@lym_own=1"},
		},
		{
			name:    "a keep-viewer agent leaves the viewer with follow on and is marked unseen",
			display: render.Display{Anchor: render.AnchorOwnWindow, KeepViewer: true}, follow: "on",
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantOptions: []string{"@lym_own=1", "@lym_unseen=1"},
		},
		{
			name:    "a keep-viewer agent takes a viewer off the untouched shell window",
			display: render.Display{Anchor: render.AnchorOwnWindow, KeepViewer: true}, follow: "on", current: "@0", shellRead: -time.Hour, linuxOnly: true,
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantSelect: true, wantOptions: []string{"@lym_own=1"},
		},
		{
			name: "an agent takes a viewer off the untouched shell window with follow off", display: own, follow: "off",
			current: "@0", shellRead: -time.Hour, linuxOnly: true,
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantSelect: true, wantOptions: []string{"@lym_own=1"},
		},
		{
			name:    "a keep-viewer agent leaves a viewer who typed in the shell window",
			display: render.Display{Anchor: render.AnchorOwnWindow, KeepViewer: true}, follow: "on", current: "@0", shellRead: time.Hour,
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantOptions: []string{"@lym_own=1", "@lym_unseen=1"},
		},
		{
			name:    "a keep-viewer agent leaves a viewer on another agent's window",
			display: render.Display{Anchor: render.AnchorOwnWindow, KeepViewer: true}, follow: "on", current: "@1", shellRead: -time.Hour,
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantOptions: []string{"@lym_own=1", "@lym_unseen=1"},
		},
		{
			name: "a segment agent that stays unselected takes its segment color and is marked unseen", display: own, follow: "off", segment: "review",
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantOptions: []string{"@lym_own=1", "@strand_color=colour208", "@lym_unseen=1"},
		},
		{
			name: "a segment agent that takes the viewer takes its segment color and carries no unseen mark", display: own, follow: "on", segment: "review",
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantSelect: true, wantOptions: []string{"@lym_own=1", "@strand_color=colour208"},
		},
		{
			name: "a group agent records its group on the window", display: own, follow: "on", group: "pair",
			wantPlacement: []string{"-b", "-t", "@0"}, wantName: "agent", wantSelect: true, wantOptions: []string{"@lym_own=1", "@lym_group=pair"},
		},
		{
			name: "a relaunch opens right after the window its old pane was in", display: own, follow: "off", previousPane: "%5",
			panes: "%1 @0\n%5 @1\n", wantPlacement: []string{"-a", "-t", "@1"}, wantName: "agent", wantOptions: []string{"@lym_own=1", "@lym_unseen=1"},
		},
		{
			name: "with no console pane recorded an agent opens after the highest visible window", display: own, follow: "off", noShell: true,
			windows: "@1 0 0 0 alpha\n@2 1 0 0 beta\n", wantPlacement: []string{"-a", "-t", "@2"}, wantName: "agent",
			wantOptions: []string{"@lym_own=1", "@lym_unseen=1"},
		},
		{
			name:    "an untitled overview opens before the lowest window, unselected, named overview and without an unseen mark or color",
			display: overview, follow: "on", segment: "review",
			wantPlacement: []string{"-b", "-t", "@1"}, wantName: overviewWindowName, wantOptions: []string{"@lym_own=1", "@lym_overview=1"},
		},
		{
			name:    "a titled overview with a higher key opens after the overview before it",
			display: render.Display{Anchor: render.AnchorOverview, Title: "pawl", Order: 1},
			follow:  "on", panes: "%1 @0\n%4 @4\n", windows: "@4 0 0 0 beam: prime\n@1 1 0 0 alpha\n@0 2 0 0 shell\n",
			strands:       []Strand{{GUID: "prime", PaneID: "%4", Display: render.Display{Anchor: render.AnchorOverview, Title: "beam: prime"}}},
			wantPlacement: []string{"-a", "-t", "@4"}, wantName: "pawl", wantOptions: []string{"@lym_own=1", "@lym_overview=1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.linuxOnly && runtime.GOOS != "linux" {
				t.Skip("only Linux tells whether a terminal's input was read")
			}
			terminal := filepath.Join(t.TempDir(), "terminal")
			if err := os.WriteFile(terminal, nil, 0o600); err != nil {
				t.Fatalf("write the terminal stand-in: %v", err)
			}
			read := time.Now().Add(tt.shellRead)
			if err := os.Chtimes(terminal, read, read); err != nil {
				t.Fatalf("set the terminal stand-in's read time: %v", err)
			}
			e := newTestEngine(t)
			st := &ReedState{Strands: tt.strands}
			if !tt.noShell {
				st.SelvagePaneID = "%1"
			}
			panes, windows := tt.panes, tt.windows
			if panes == "" {
				panes = shellPaneInZero
			}
			if windows == "" {
				windows = shellLast
			}
			fake := installFakeTmux(t, e)
			fake.answer(sessionListVerb, panes, nil)
			fake.answer("list-windows", windows, nil)
			fake.answerFormat("#{@lym_follow}", tt.follow, nil)
			fake.answerFormat("#{window_id}", tt.current+"\n", nil)
			fake.answerFormat("#{pane_tty}", terminal+"\n", nil)
			fake.answer("new-window", "%9 @9\n", nil)
			s := Strand{GUID: "agent", Name: "agent", PaneID: tt.previousPane, Segment: tt.segment, Display: tt.display}

			paneID, err := e.openOwnWindowLocked(st, &s, "agent", tt.group)

			if err != nil {
				t.Fatalf("openOwnWindowLocked: %v", err)
			}
			if paneID != "%9" {
				t.Errorf("openOwnWindowLocked pane = %q, want %%9", paneID)
			}
			wantNewWindow := append([]string{"new-window", "-d"}, tt.wantPlacement...)
			wantNewWindow = append(wantNewWindow, "-P", "-F", "#{pane_id} #{window_id}", "-n", tt.wantName, "-c", e.geom.PaneCwd)
			if got := fake.ArgvFor("new-window"); len(got) != 1 || !slices.Equal(got[0], wantNewWindow) {
				t.Errorf("new-window calls = %v, want one %v", got, wantNewWindow)
			}
			var wantSelects [][]string
			if tt.wantSelect {
				wantSelects = [][]string{{"select-window", "-t", "@9"}}
			}
			if got := fake.ArgvFor("select-window"); !slices.EqualFunc(got, wantSelects, slices.Equal[[]string]) {
				t.Errorf("select-window calls = %v, want %v", got, wantSelects)
			}
			var options []string
			for _, argv := range fake.ArgvFor("set-option") {
				if len(argv) == 6 && argv[1] == "-w" && argv[2] == "-t" && argv[3] == "@9" {
					options = append(options, argv[4]+"="+argv[5])
				}
			}
			wantOptions := tt.wantOptions
			if runtime.GOOS == "windows" {
				wantOptions = slices.DeleteFunc(slices.Clone(wantOptions), func(option string) bool { return option == "@lym_unseen=1" })
			}
			if !slices.Equal(options, wantOptions) {
				t.Errorf("window options set on @9 = %v, want %v", options, wantOptions)
			}
		})
	}
}

// testSelectStrandWindowLocked pins that the window holding a pane is selected.
// An unlisted pane selects nothing.
func testSelectStrandWindowLocked(t *testing.T) {
	tests := []struct {
		name       string
		pane       string
		wantSelect []string
	}{
		{name: "a listed pane selects its window", pane: "%9", wantSelect: []string{"select-window", "-t", "@9"}},
		{name: "an unlisted pane selects nothing", pane: "%8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newTestEngine(t)
			fake := installFakeTmux(t, e)
			fake.answer(sessionListVerb, "%1 @0\n%9 @9\n", nil)

			e.selectStrandWindowLocked(tt.pane)

			var want [][]string
			if tt.wantSelect != nil {
				want = [][]string{tt.wantSelect}
			}
			if got := fake.ArgvFor("select-window"); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
				t.Errorf("select-window calls = %v, want %v", got, want)
			}
		})
	}
}
